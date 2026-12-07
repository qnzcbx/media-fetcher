package desktop

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"media-fetcher/core/downloader"
	"media-fetcher/core/extractor"
	mediacore "media-fetcher/core/media"
	"media-fetcher/pkg/fsutil"
)

type DownloadSettings struct {
	ParallelTasks      int   `json:"parallelTasks"`
	Connections        int   `json:"connections"`
	Adaptive           bool  `json:"adaptive"`
	SpeedLimit         int64 `json:"speedLimit"`
	AutoResume         bool  `json:"autoResume"`
	AllowBookSourceTun bool  `json:"allowBookSourceTun"`
	CloudTempTransfer  bool  `json:"cloudTempTransfer"`
}

func defaultDownloadSettings() DownloadSettings {
	return DownloadSettings{
		ParallelTasks:     3,
		Connections:       downloader.MaxTaskConnections,
		Adaptive:          true,
		CloudTempTransfer: true,
	}
}

type DownloadTask struct {
	TaskID       string       `json:"taskId"`
	SiteID       string       `json:"siteId"`
	Title        string       `json:"title"`
	SourceURL    string       `json:"sourceUrl"`
	Kind         string       `json:"kind"`
	CoverPreview string       `json:"coverPreview,omitempty"`
	CreatedAt    time.Time    `json:"createdAt"`
	Stage        string       `json:"stage"`
	Progress     ProgressInfo `json:"progress"`
}

type queuedDownload struct {
	Task           DownloadTask
	Intent         DownloadParams
	Held           bool
	Owner          string
	Cleanup        bool
	RecoverHistory bool
	cancel         context.CancelFunc
	done           chan struct{}
	release        func()
	latest         map[string]ProgressInfo
	last           time.Time
	ctx            context.Context
	speed          int64
	retrying       bool
}

const maxQueueBytes = 8 << 20

type downloadQueueFile struct {
	Version  int
	Settings DownloadSettings
	Tasks    []*queuedDownload
}

func (s *DesktopService) settingsLocked() DownloadSettings {
	if s.downloadSettings.ParallelTasks == 0 {
		s.downloadSettings = defaultDownloadSettings()
	}
	return s.downloadSettings
}

func (s *DesktopService) GetDownloadSettings() DownloadSettings {
	s.downloadMu.Lock()
	defer s.downloadMu.Unlock()
	return s.settingsLocked()
}

func validDownloadSettings(v DownloadSettings) bool {
	return v.ParallelTasks >= 1 && v.ParallelTasks <= 4 && v.Connections >= 1 && v.Connections <= downloader.MaxTaskConnections &&
		v.SpeedLimit >= 0 && v.SpeedLimit <= 1<<30
}

func (s *DesktopService) SetDownloadSettings(v DownloadSettings) error {
	if !validDownloadSettings(v) {
		return errors.New("下载引擎设置超出可用范围")
	}
	s.downloadMu.Lock()
	defer s.downloadMu.Unlock()
	old := s.settingsLocked()
	s.downloadSettings = v
	if err := s.saveDownloadQueueLocked(); err != nil {
		s.downloadSettings = old
		return err
	}
	if s.budget != nil {
		s.budget.SetLimit(v.SpeedLimit)
	}
	s.scheduleDownloadsLocked()
	return nil
}

func (s *DesktopService) loadDownloadQueue() error {
	if s.historyDir == "" {
		return nil
	}
	path := filepath.Join(s.historyDir, "queue.json")
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		s.queueReadOnly = true
		return err
	}
	b, err := io.ReadAll(io.LimitReader(f, maxQueueBytes+1))
	err = errors.Join(err, f.Close())
	if err != nil {
		s.queueReadOnly = true
		return err
	}
	data := downloadQueueFile{Settings: defaultDownloadSettings()}
	parseErr := json.Unmarshal(b, &data)
	// 保存过的偏好受当前预算约束，调整连接上限时保留原有任务。
	data.Settings.Connections = min(data.Settings.Connections, downloader.MaxTaskConnections)
	if len(b) > maxQueueBytes || parseErr != nil || data.Version != 1 || !validDownloadSettings(data.Settings) {
		invalid := filepath.Join(s.historyDir, "queue-invalid-"+newDownloadID()+".json")
		if err := fsutil.PublishFile(path, invalid, fsutil.StrategyCreateNew); err != nil {
			s.queueReadOnly = true
			return fmt.Errorf("无法隔离损坏的下载队列: %w", err)
		}
		return errors.New("下载队列检查点格式无效，原文件已隔离")
	}
	s.downloadSettings = data.Settings
	seen := make(map[string]bool)
	invalidTasks := 0
	retiredTasks := 0
	for _, t := range data.Tasks {
		if t == nil || !taskIDPattern.MatchString(t.Intent.TaskID) || !taskIDPattern.MatchString(t.Owner) || t.Task.TaskID != t.Intent.TaskID ||
			seen[t.Task.TaskID] || !filepath.IsAbs(t.Intent.OutputDir) || t.Task.SourceURL != t.Intent.URL ||
			t.Intent.SpeedLimit < 0 || t.Intent.SpeedLimit > 1<<30 || mediacore.CleanSource(t.Intent.URL) != t.Intent.URL ||
			!validStoredTaskStage(t) {
			invalidTasks++
			continue
		}
		ext, err := s.registry.Find(t.Intent.URL)
		missingSource := err != nil && t.Task.SiteID == mediacore.BookSourceSite && t.Intent.BookArchive != nil &&
			validateDownload(t.Intent, mediacore.BookSourceSite) == nil
		if missingSource && !terminalDownload(t.Task.Stage) && t.Task.Stage != "cancelling" {
			t.Held = true
			t.Task.Stage = "paused"
			t.Task.Progress = ProgressInfo{TaskID: t.Task.TaskID, Stage: "paused", Message: "本地书源当前不可用"}
			seen[t.Task.TaskID] = true
			s.downloadTasks = append(s.downloadTasks, t)
			continue
		}
		intent := t.Intent
		retiredHTML := intent.LofterArchive != nil && intent.LofterArchive.Format == "html"
		if retiredHTML {
			// 旧导出任务退役前仍回收已发布文件的回执，不修改原任务格式或重新下载。
			archive := *intent.LofterArchive
			archive.Format = "md"
			intent.LofterArchive = &archive
		}
		if !missingSource && (err != nil || ext.SiteID() != t.Task.SiteID || validateDownload(intent, ext.SiteID()) != nil) {
			invalidTasks++
			continue
		}
		seen[t.Task.TaskID] = true
		if retiredHTML {
			t.Task.Stage = "cancelled"
			t.Cleanup = true
			retiredTasks++
		}
		if retiredHTML || t.RecoverHistory || t.Task.Stage == "cancelling" {
			work := filepath.Join(s.historyDir, "queue-work", t.Task.TaskID)
			check, err := openOwnedWorkspace(work, t.Owner)
			if err == nil {
				check.Close()
				t.Intent.workDir = work
				_ = s.completedTaskItems(t.Intent)
				t.RecoverHistory = hasTaskReceipts(work)
				t.Intent.workDir = ""
			}
			if t.RecoverHistory {
				if t.Task.Stage == "cancelling" {
					t.Task.Stage = "cancelled"
				}
				s.downloadTasks = append(s.downloadTasks, t)
				continue
			}
			t.Cleanup = true
		}
		if t.Task.Stage == "cancelling" || t.Cleanup {
			if err := s.clearTaskWork(t); err != nil {
				t.Cleanup = true
				t.Task.Stage = "cancelled"
				s.downloadTasks = append(s.downloadTasks, t)
			}
			continue
		}
		prevProg := t.Task.Progress
		t.Task.Stage = "paused"
		// 剩余章节已确认为不可恢复限制时，即使开启 AutoResume 也不自动重启空打请求。
		if data.Settings.AutoResume && !t.Held && prevProg.PauseReason != "partial_blocked" {
			t.Task.Stage = "queued"
		}
		if prevProg.PauseReason == "partial_blocked" {
			t.Held = true
		}
		t.Task.Progress = ProgressInfo{
			TaskID:           t.Task.TaskID,
			Stage:            t.Task.Stage,
			Message:          prevProg.Message,
			ErrorCode:        prevProg.ErrorCode,
			ErrorDetail:      prevProg.ErrorDetail,
			PauseReason:      prevProg.PauseReason,
			ArchiveReady:     prevProg.ArchiveReady,
			ArchiveTotal:     prevProg.ArchiveTotal,
			ArchiveFailed:    prevProg.ArchiveFailed,
			ArchiveSkipped:   prevProg.ArchiveSkipped,
			CanResume:        prevProg.CanResume,
			CanExportPartial: prevProg.CanExportPartial,
		}
		if t.Task.Stage == "queued" {
			t.Task.Progress.Message = ""
			t.Task.Progress.ErrorCode = ""
			t.Task.Progress.ErrorDetail = ""
			t.Task.Progress.PauseReason = ""
		}
		s.downloadTasks = append(s.downloadTasks, t)
	}
	var report error
	if invalidTasks > 0 {
		report = fmt.Errorf("下载队列有 %d 条无效任务，未启动这些任务", invalidTasks)
	}
	if retiredTasks > 0 {
		report = errors.Join(report, fmt.Errorf("已停止 %d 条旧 HTML 导出任务，已发布文件继续保留", retiredTasks))
	}
	return report
}

func validStoredTaskStage(t *queuedDownload) bool {
	switch t.Task.Stage {
	case "queued", "running", "processing", "paused", "pausing":
		return !t.Cleanup && !t.RecoverHistory
	case "cancelling":
		return true
	default:
		return terminalDownload(t.Task.Stage) && (t.Cleanup || t.RecoverHistory)
	}
}

func (s *DesktopService) saveDownloadQueueLocked() error {
	return s.persistDownloadQueueLocked(false)
}

func (s *DesktopService) persistDownloadQueueLocked(adding bool) error {
	if s.queueReadOnly {
		return errors.New("无法写入下载队列，请检查本地数据目录")
	}
	if s.historyDir == "" {
		return nil
	}
	data := downloadQueueFile{Version: 1, Settings: s.settingsLocked()}
	for _, t := range s.downloadTasks {
		if t.Task.SourceURL == "" || terminalDownload(t.Task.Stage) && !t.Cleanup && !t.RecoverHistory {
			continue
		}
		intent := t.Intent
		intent.URL = t.Task.SourceURL
		intent.PreviewURLs, intent.CoverPreview = nil, ""
		if intent.FileDownload != nil {
			// 严禁将明文提取码持久化到磁盘队列检查点。
			fd := *intent.FileDownload
			fd.Passcode = ""
			intent.FileDownload = &fd
		}
		task := t.Task
		task.Progress = ProgressInfo{
			Stage:            task.Stage,
			Message:          task.Progress.Message,
			ErrorCode:        task.Progress.ErrorCode,
			ErrorDetail:      task.Progress.ErrorDetail,
			PauseReason:      task.Progress.PauseReason,
			ArchiveReady:     task.Progress.ArchiveReady,
			ArchiveTotal:     task.Progress.ArchiveTotal,
			ArchiveFailed:    task.Progress.ArchiveFailed,
			ArchiveSkipped:   task.Progress.ArchiveSkipped,
			CanResume:        task.Progress.CanResume,
			CanExportPartial: task.Progress.CanExportPartial,
		}
		data.Tasks = append(data.Tasks, &queuedDownload{Task: task, Intent: intent, Held: t.Held, Owner: t.Owner, Cleanup: t.Cleanup, RecoverHistory: t.RecoverHistory})
	}
	b, err := json.Marshal(data)
	if err == nil {
		limit := maxQueueBytes
		if adding {
			// 为之后变长的取消阶段、Held 和设置预留空间，满队列仍可取消。
			limit -= 5*len(data.Tasks) + 16
		}
		if len(b) > limit {
			return &outputFailure{errors.New("下载队列已达到保存容量，请完成或取消部分任务后再试")}
		}
		err = publishHistoryFile(s.historyDir, "queue.json", b)
	}
	if err != nil {
		return &outputFailure{fmt.Errorf("保存下载队列失败: %w", err)}
	}
	return nil
}

func terminalDownload(stage string) bool {
	switch stage {
	case "finished", "partial", "error", "cancelled":
		return true
	default:
		return false
	}
}

func (s *DesktopService) GetDownloadTasks() []DownloadTask {
	s.downloadMu.Lock()
	defer s.downloadMu.Unlock()
	tasks := make([]DownloadTask, 0, len(s.downloadTasks))
	for _, t := range s.downloadTasks {
		tasks = append(tasks, t.Task)
	}
	return tasks
}

func (s *DesktopService) enqueueDownload(params DownloadParams, ext extractor.Extractor) error {
	s.downloadMu.Lock()
	defer s.downloadMu.Unlock()
	if s.downloadsStopping {
		return errors.New("应用正在退出")
	}
	_, used := s.usedDownloadIDs[params.TaskID]
	if used || slices.ContainsFunc(s.downloadTasks, func(t *queuedDownload) bool { return t.Task.TaskID == params.TaskID }) {
		return errors.New("下载任务标识已存在")
	}
	kind := params.Mode
	switch kind {
	case "images":
		kind = "image"
	case "file":
		kind = "file"
	case "audio":
	case "archive":
		kind = "document"
		if params.LofterArchive != nil && params.LofterArchive.Format == "images" {
			kind = "image"
		}
	default:
		kind = "video"
	}
	source := mediacore.CleanSource(params.URL)
	title := params.Title
	if title == "" {
		title = source
	}
	t := &queuedDownload{Intent: params, Owner: newDownloadID(), Task: DownloadTask{
		TaskID: params.TaskID, SiteID: ext.SiteID(), Title: title, Kind: kind,
		SourceURL: source, CoverPreview: boundedCoverPreview(params.CoverPreview), CreatedAt: time.Now(), Stage: "queued",
		Progress: ProgressInfo{TaskID: params.TaskID, Stage: "queued"},
	}}
	// 若已存在经过后端校验的书源目录快照，入队时即冻结写入任务工作区，避免下载与恢复重复拉取分页目录。
	if params.BookArchive != nil && params.snapshot != nil && params.snapshot.media != nil && params.snapshot.media.BookSource != nil && s.historyDir != "" {
		snapBook := *params.snapshot.media.BookSource
		opt := *params.BookArchive
		if snapBook.ID == params.MediaID && snapBook.SourceID == opt.SourceID && snapBook.Revision == opt.Revision &&
			(opt.ActiveSourceURL == "" || snapBook.SourceURL == opt.ActiveSourceURL) {
			if work, werr := s.taskWork(t); werr == nil {
				_ = saveFrozenBookCatalog(work, snapBook, opt.ChapterIDs)
			}
		}
	}
	s.downloadTasks = append(s.downloadTasks, t)
	if err := s.persistDownloadQueueLocked(true); err != nil {
		s.downloadTasks[len(s.downloadTasks)-1] = nil
		s.downloadTasks = s.downloadTasks[:len(s.downloadTasks)-1]
		return err
	}
	if s.usedDownloadIDs == nil {
		s.usedDownloadIDs = make(map[string]struct{})
	}
	s.usedDownloadIDs[params.TaskID] = struct{}{}
	s.scheduleDownloadsLocked()
	return nil
}

func (s *DesktopService) scheduleDownloadsLocked() {
	settings := s.settingsLocked()
	if s.downloadsStopping {
		return
	}
	running := 0
	for _, t := range s.downloadTasks {
		if t.done != nil {
			running++
		}
	}
	for _, t := range s.downloadTasks {
		if running >= settings.ParallelTasks {
			break
		}
		if t.Task.Stage != "queued" {
			continue
		}
		if s.budget == nil {
			s.budget = downloader.NewBudget(settings.SpeedLimit)
		}
		ctx, cancel := context.WithCancel(context.Background())
		t.done, t.cancel = make(chan struct{}), cancel
		t.release = s.useAccount(t.Task.SiteID, t.Intent.AccountID)
		t.latest = make(map[string]ProgressInfo)
		t.last = time.Time{}
		running++
		s.setDownloadStageLocked(t, ProgressInfo{Stage: "running"})
		s.postDownloadTray(ProgressInfo{Stage: "starting"})
		ctx = s.budget.Task(ctx, settings.Connections, settings.Adaptive, t.Intent.SpeedLimit)
		t.ctx = ctx
		t.speed = 0
		go s.sampleNetwork(ctx, t)
		go s.runQueuedDownload(ctx, t)
	}
}

func (s *DesktopService) runQueuedDownload(ctx context.Context, t *queuedDownload) {
	params := t.Intent
	if params.CoverPreview == "" && t.Task.CoverPreview != "" {
		params.CoverPreview = t.Task.CoverPreview
	}
	result := mediacore.BatchResult{Pending: 1}
	if params.LofterArchive != nil {
		result.Pending = max(1, len(params.LofterArchive.WorkIDs))
	} else if params.FileDownload != nil {
		result.Pending = max(1, len(params.FileDownload.Selections))
	} else if params.Mode == "images" {
		result.Pending = len(params.SelectedImage)
	} else if len(params.MediaSelections) > 0 {
		result.Pending = len(params.MediaSelections)
	}
	params.result = &result
	_, err := s.ValidateDownloadDirectory(params.OutputDir)
	var ext extractor.Extractor
	if err == nil {
		ext, err = s.registry.Find(params.URL)
		if err != nil && params.BookArchive != nil {
			err = errors.Join(mediacore.ErrBookArchivePending, err)
		}
	} else {
		err = &outputFailure{err}
	}
	if err == nil && s.historyDir != "" {
		work, workErr := s.taskWork(t)
		if workErr != nil {
			err = &outputFailure{workErr}
		} else {
			params.workDir = work
			ctx = downloader.WithWorkspace(ctx, work)
			params.completed = s.completedTaskItems(params)
			s.downloadMu.Lock()
			for id := range params.completed {
				t.latest[id] = ProgressInfo{Stage: "done"}
			}
			s.downloadMu.Unlock()
		}
	}
	if err == nil {
		switch {
		case params.FileDownload != nil:
			err = s.doFileShareDownload(ctx, params, ext)
		case params.BookArchive != nil:
			err = s.doBookSourceArchive(ctx, params, ext)
		case params.ArticleArchive != nil:
			err = s.doArticleArchive(ctx, params, ext)
		case params.LofterArchive != nil:
			err = s.doLofterArchive(ctx, params, ext)
		case len(params.MediaSelections) > 0:
			err = s.doMediaCollectionDownload(ctx, params, ext)
		default:
			err = s.doDownload(ctx, params)
		}
	}
	s.downloadMu.Lock()
	terminal := taskProgress(ctx, result, err)
	t.cancel()
	t.release()
	done := t.done
	t.cancel, t.done, t.release = nil, nil, nil
	if terminal.Stage == "cancelled" && err == nil && result.Pending == 0 {
		terminal = taskProgress(context.WithoutCancel(ctx), result, nil)
	}
	var bf *mediacore.BookArchiveFailure
	hasBookFailure := errors.As(err, &bf)
	if (errors.Is(err, mediacore.ErrBookArchivePending) || (hasBookFailure && bf.Ready > 0)) && terminal.Stage != "cancelled" {
		t.Held = true
		reason := "network"
		canResume := true
		canExport := false
		code, msg, detail := classifyDownloadError(err)
		ready := t.Task.Progress.ArchiveReady
		total := t.Task.Progress.ArchiveTotal
		failed := t.Task.Progress.ArchiveFailed
		skipped := t.Task.Progress.ArchiveSkipped
		if hasBookFailure {
			ready, total, failed = bf.Ready, bf.Total, bf.Failed
			canExport = bf.Ready > 0
			switch {
			case bf.RateLimited:
				reason = "rate_limit"
				canResume = true
			case bf.CircuitBroken || bf.Retryable:
				if bf.UnrecoverableCount > 0 {
					reason = "chapter_failed"
				} else {
					reason = "network"
				}
				canResume = true
			default:
				// 所有剩余失败章均属于不可恢复限制，保留已获取缓存等待用户决定导出或取消。
				reason = "partial_blocked"
				canResume = false
			}
		} else if errors.Is(err, mediacore.ErrBookSourceChanged) {
			reason = "source_changed"
			canResume = false
		}
		terminal = ProgressInfo{
			Stage:            "paused",
			PauseReason:      reason,
			ErrorCode:        code,
			Message:          msg,
			ErrorDetail:      detail,
			ArchiveReady:     ready,
			ArchiveTotal:     total,
			ArchiveFailed:    failed,
			ArchiveSkipped:   skipped,
			CanResume:        canResume,
			CanExportPartial: canExport,
		}
	}
	if errors.Is(err, mediacore.ErrLofterArchivePending) && terminal.Stage != "cancelled" {
		t.Held = true
		terminal = ProgressInfo{
			Stage:        "paused",
			PauseReason:  "network",
			ErrorCode:    "network",
			Message:      mediacore.ErrLofterArchivePending.Error(),
			ArchiveReady: result.Succeeded,
			ArchiveTotal: result.Succeeded + result.Pending + result.Failed,
			CanResume:    true,
		}
	}
	if t.Task.Stage == "pausing" && terminal.Stage == "cancelled" {
		terminal = ProgressInfo{
			Stage:            "paused",
			PauseReason:      "user",
			ArchiveReady:     t.Task.Progress.ArchiveReady,
			ArchiveTotal:     t.Task.Progress.ArchiveTotal,
			ArchiveFailed:    t.Task.Progress.ArchiveFailed,
			ArchiveSkipped:   t.Task.Progress.ArchiveSkipped,
			CanResume:        true,
			CanExportPartial: params.BookArchive != nil && t.Task.Progress.ArchiveReady > 0,
		}
	}
	t.Task.Stage = terminal.Stage
	t.Task.Progress = terminal
	t.RecoverHistory = terminalDownload(terminal.Stage) && hasTaskReceipts(params.workDir)
	if terminalDownload(terminal.Stage) && !t.RecoverHistory {
		if cleanupErr := s.clearTaskWork(t); cleanupErr != nil {
			t.Cleanup = true
			terminal.Message = "任务结束，无法清理任务工作目录"
		}
	}
	if err := s.saveDownloadQueueLocked(); err != nil {
		terminal.Message = "无法保存下载队列检查点"
	}
	t.ctx, t.latest = nil, nil
	t.Intent.snapshot, t.Intent.previews = nil, nil
	t.Intent.PreviewURLs, t.Intent.CoverPreview = nil, ""
	s.setDownloadStageLocked(t, terminal)
	summary := s.takeTaskCompletion(params.TaskID)
	close(done)
	if terminal.Stage == "finished" {
		s.forgetTerminalDownloadLocked(t)
	}
	s.scheduleDownloadsLocked()
	s.postDownloadTray(ProgressInfo{Stage: "starting"})
	s.downloadMu.Unlock()
	if (terminal.Stage == "finished" || terminal.Stage == "partial") && summary.Count > 0 {
		s.notifyTaskCompleted(summary)
	}
}

func (s *DesktopService) downloadWorkersLocked() bool {
	return slices.ContainsFunc(s.downloadTasks, func(t *queuedDownload) bool { return t.done != nil })
}

func (s *DesktopService) updateTaskProgress(info ProgressInfo) {
	s.downloadMu.Lock()
	defer s.downloadMu.Unlock()
	for _, t := range s.downloadTasks {
		if t.Task.TaskID != info.TaskID || t.done == nil {
			continue
		}
		if t.latest == nil {
			t.latest = make(map[string]ProgressInfo)
		}
		switch info.Stage {
		case "done", "item-error", "item-skipped":
			info.OverallDownloaded = t.latest[info.ItemID].OverallDownloaded
			info.OverallTotal = t.latest[info.ItemID].OverallTotal
			t.latest[info.ItemID] = info
			s.sendDownloadEvent(info)
		case "processing", "muxing", "remuxing", "transcoding", "archiving", "publishing":
			info.OverallDownloaded = t.latest[info.ItemID].OverallDownloaded
			info.OverallTotal = t.latest[info.ItemID].OverallTotal
			t.latest[info.ItemID] = info
		default:
			if info.OverallTotal == 0 && (info.Stage == "images" || info.Stage == "file") {
				info.OverallDownloaded, info.OverallTotal = info.Downloaded, info.Total
			}
			t.latest[info.ItemID] = info
			if time.Since(t.last) < 200*time.Millisecond {
				return
			}
			s.sendDownloadEvent(info)
		}
		if t.Task.Stage == "pausing" || t.Task.Stage == "cancelling" {
			return
		}
		t.last = time.Now()
		p := ProgressInfo{Stage: "running", NetworkBytes: downloader.NetworkBytes(t.ctx), BytesPerSecond: t.speed}
		allKnown := len(t.latest) >= expectedTaskItems(t.Intent)
		for _, item := range t.latest {
			if item.ArchiveTotal > 0 {
				p.ArchiveReady, p.ArchiveTotal = item.ArchiveReady, item.ArchiveTotal
				p.ArchiveFailed, p.ArchiveSkipped = item.ArchiveFailed, item.ArchiveSkipped
			}
			switch item.Stage {
			case "done":
				p.CompletedItems++
				p.OverallDownloaded += item.OverallDownloaded
				p.OverallTotal += item.OverallTotal
				allKnown = allKnown && item.OverallTotal > 0
			case "archiving":
				allKnown = false
			case "processing", "muxing", "remuxing", "transcoding", "publishing":
				p.Stage = "processing"
				fallthrough
			default:
				p.OverallDownloaded += item.OverallDownloaded
				p.OverallTotal += item.OverallTotal
				allKnown = allKnown && item.OverallTotal > 0
			}
		}
		if !allKnown {
			p.OverallTotal = 0
		}
		s.setDownloadStageLocked(t, p)
		s.postDownloadTray(info)
		return
	}
	s.sendDownloadEvent(info)
}

func (s *DesktopService) sampleNetwork(ctx context.Context, t *queuedDownload) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	previous := time.Now()
	var bytes int64
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			current := downloader.NetworkBytes(ctx)
			s.downloadMu.Lock()
			if t.ctx != ctx || (t.Task.Stage != "running" && t.Task.Stage != "processing") {
				s.downloadMu.Unlock()
				return
			}
			t.speed = int64(float64(current-bytes) / now.Sub(previous).Seconds())
			p := t.Task.Progress
			p.BytesPerSecond, p.NetworkBytes = t.speed, current
			s.setDownloadStageLocked(t, p)
			s.downloadMu.Unlock()
			previous, bytes = now, current
		}
	}
}

func expectedTaskItems(p DownloadParams) int {
	if p.FileDownload != nil {
		return max(1, len(p.FileDownload.Selections))
	}
	if p.LofterArchive != nil && !p.LofterArchive.Merge {
		return max(1, len(p.LofterArchive.WorkIDs))
	}
	return max(1, len(p.MediaSelections), len(p.SelectedImage))
}

// 已发布的作品由历史记录确认，恢复时仅跳过身份仍匹配的文件。
func (s *DesktopService) completedTaskItems(params DownloadParams) map[string]bool {
	out := make(map[string]bool)
	records, _ := s.DownloadHistory()
	for _, r := range records {
		if validTaskReceipt(params, r) {
			out[r.ID[len(params.TaskID)+1:]] = true
		}
	}
	if params.workDir == "" {
		return out
	}
	entries, _ := os.ReadDir(params.workDir)
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), ".receipt-") || !entry.Type().IsRegular() {
			continue
		}
		path := filepath.Join(params.workDir, entry.Name())
		info, err := entry.Info()
		if err != nil || info.Size() > 1<<20 {
			continue
		}
		raw, err := os.ReadFile(path)
		var record DownloadRecord
		if err != nil || json.Unmarshal(raw, &record) != nil || !validTaskReceipt(params, record) ||
			receiptName(record.ID) != entry.Name() {
			continue
		}
		item := record.ID[len(params.TaskID)+1:]
		if !out[item] {
			_, err = s.saveRecord(context.Background(), record, "")
		}
		if err == nil {
			_ = os.Remove(path)
		}
		out[item] = true
	}
	return out
}

func validTaskReceipt(params DownloadParams, record DownloadRecord) bool {
	if record.TaskID != params.TaskID || record.FileIdentity == "" ||
		!strings.HasPrefix(record.ID, params.TaskID+"-") || !filepath.IsLocal(record.ID) || filepath.Base(record.ID) != record.ID ||
		record.Status != "done" || record.SourceURL != mediacore.CleanSource(record.SourceURL) {
		return false
	}
	rel, pathErr := filepath.Rel(params.OutputDir, record.FinalPath)
	if pathErr != nil || !filepath.IsLocal(rel) || safeLocalPath(record.FinalPath) != nil {
		return false
	}
	info, err := os.Lstat(record.FinalPath)
	if err != nil || !info.Mode().IsRegular() || fileIdentity(info) != record.FileIdentity {
		return false
	}
	_, err = recyclePath(record)
	return err == nil
}

func hasTaskReceipts(work string) bool {
	if work == "" || safeLocalPath(work) != nil {
		return false
	}
	entries, err := os.ReadDir(work)
	return err == nil && slices.ContainsFunc(entries, func(entry os.DirEntry) bool {
		return strings.HasPrefix(entry.Name(), ".receipt-") && entry.Type().IsRegular()
	})
}

func (s *DesktopService) RetryDownload(taskID string) error {
	s.downloadMu.Lock()
	var previous *queuedDownload
	var params DownloadParams
	var owner string
	for _, t := range s.downloadTasks {
		if t.Task.TaskID == taskID && (t.Task.Stage == "partial" || t.Task.Stage == "error" || t.Task.Stage == "cancelled") {
			if t.retrying {
				s.downloadMu.Unlock()
				return errors.New("任务正在重试")
			}
			t.retrying = true
			previous, params, owner = t, t.Intent, t.Owner
			break
		}
	}
	s.downloadMu.Unlock()
	if previous == nil {
		return errors.New("任务无法重试")
	}
	defer func() {
		s.downloadMu.Lock()
		previous.retrying = false
		s.downloadMu.Unlock()
	}()
	work := filepath.Join(s.historyDir, "queue-work", params.TaskID)
	if owned, err := openOwnedWorkspace(work, owner); err == nil {
		owned.Close()
		params.workDir = work
	}
	completed := s.completedTaskItems(params)
	params.workDir = ""
	if len(params.MediaSelections) > 0 {
		params.MediaSelections = slices.DeleteFunc(slices.Clone(params.MediaSelections), func(selected mediacore.MediaSelection) bool {
			return completed[selected.MediaID]
		})
	}
	if len(params.SelectedImage) > 0 {
		params.SelectedImage = slices.DeleteFunc(slices.Clone(params.SelectedImage), func(index int) bool {
			return completed[strconv.Itoa(index)]
		})
	}
	if old := params.LofterArchive; old != nil && !old.Merge && len(old.WorkIDs) > 0 {
		archive := *old
		archive.WorkIDs = slices.DeleteFunc(slices.Clone(old.WorkIDs), func(id string) bool { return completed[id] })
		if len(archive.WorkIDs) == 0 {
			return errors.New("所选作品已下载完成")
		}
		params.LofterArchive = &archive
	}
	if old := params.FileDownload; old != nil && len(old.Selections) > 0 {
		opt := *old
		opt.Selections = slices.DeleteFunc(slices.Clone(old.Selections), func(sel extractor.FileSelection) bool {
			return sel.Kind == extractor.FileKindFile && completed[sel.ID]
		})
		if len(opt.Selections) == 0 {
			return errors.New("所选文件已下载完成")
		}
		params.FileDownload = &opt
	}
	params.TaskID = ""
	if err := s.StartDownload(params); err != nil {
		return err
	}
	return s.DismissDownload(taskID)
}

// DismissDownload 回收已从界面移除的终态任务，保留需要恢复的回执。
func (s *DesktopService) DismissDownload(taskID string) error {
	s.downloadMu.Lock()
	defer s.downloadMu.Unlock()
	for _, t := range s.downloadTasks {
		if t.Task.TaskID != taskID {
			continue
		}
		if !terminalDownload(t.Task.Stage) {
			return errors.New("仍在队列中的任务不能移除")
		}
		s.forgetTerminalDownloadLocked(t)
		break
	}
	return nil
}

func (s *DesktopService) forgetTerminalDownloadLocked(t *queuedDownload) {
	if t.Cleanup || t.RecoverHistory {
		return
	}
	if s.usedDownloadIDs == nil {
		s.usedDownloadIDs = make(map[string]struct{})
	}
	s.usedDownloadIDs[t.Task.TaskID] = struct{}{}
	if i := slices.Index(s.downloadTasks, t); i >= 0 {
		s.downloadTasks = slices.Delete(s.downloadTasks, i, i+1)
	}
}

func (s *DesktopService) setDownloadStageLocked(t *queuedDownload, info ProgressInfo) {
	info.TaskID, info.ItemID = t.Task.TaskID, ""
	t.Task.Stage, t.Task.Progress = info.Stage, info
	s.sendDownloadEvent(info)
}

func (s *DesktopService) PauseDownload(taskID string) error {
	return s.changeDownload(taskID, "paused")
}

func (s *DesktopService) ResumeDownload(taskID string) error {
	return s.changeDownload(taskID, "queued")
}

// ResumeDownloadWithPasscode 为重启后或提取码失效的网盘分享任务在内存中重新注入提取码并恢复/重试（绝不持久化明文提取码）。
func (s *DesktopService) ResumeDownloadWithPasscode(taskID, passcode string) error {
	passcode = strings.TrimSpace(passcode)
	if passcode == "" {
		return errors.New("请输入有效的提取码")
	}
	s.downloadMu.Lock()
	var target *queuedDownload
	for _, t := range s.downloadTasks {
		if t.Task.TaskID == taskID {
			target = t
			break
		}
	}
	if target == nil || target.Intent.FileDownload == nil {
		s.downloadMu.Unlock()
		return errors.New("任务不存在或不是网盘分享下载任务")
	}
	opt := *target.Intent.FileDownload
	opt.Passcode = passcode
	target.Intent.FileDownload = &opt
	stage := target.Task.Stage
	s.downloadMu.Unlock()

	if stage == "paused" {
		return s.changeDownload(taskID, "queued")
	}
	if stage == "partial" || stage == "error" || stage == "cancelled" {
		return s.RetryDownload(taskID)
	}
	return errors.New("当前任务状态不需要重新输入提取码")
}

func (s *DesktopService) CancelDownload(taskID string) error {
	return s.changeDownload(taskID, "cancelled")
}

func (s *DesktopService) changeDownload(taskID, action string) error {
	s.downloadMu.Lock()
	defer s.downloadMu.Unlock()
	if s.downloadsStopping {
		return errors.New("应用正在退出")
	}
	for _, t := range s.downloadTasks {
		if t.Task.TaskID != taskID {
			continue
		}
		old, held := t.Task.Stage, t.Held
		stage := action
		switch {
		case action == "paused" && old == "running":
			stage = "pausing"
		case action == "paused" && old == "queued":
		case action == "queued" && old == "paused":
			if t.Task.Progress.PauseReason == "partial_blocked" {
				return errors.New("剩余章节受平台限制，无法继续获取，可选择导出已获取章节或取消任务")
			}
		case action == "cancelled" && (old == "running" || old == "pausing" || old == "processing"):
			stage = "cancelling"
		case action == "cancelled" && (old == "queued" || old == "paused"):
			stage = "cancelling"
		default:
			return errors.New("任务状态已变化")
		}
		t.Task.Stage, t.Held = stage, action == "paused"
		if err := s.saveDownloadQueueLocked(); err != nil {
			t.Task.Stage, t.Held = old, held
			return err
		}
		if t.cancel != nil && stage != "queued" {
			t.cancel()
		}
		if stage == "cancelling" && t.done == nil {
			t.RecoverHistory = hasTaskReceipts(filepath.Join(s.historyDir, "queue-work", t.Task.TaskID))
			t.Cleanup = !t.RecoverHistory && s.clearTaskWork(t) != nil
			stage = "cancelled"
			t.Task.Stage = stage
			// 若此处落盘失败，已经持久化的取消状态会在下次启动完成清理。
			_ = s.saveDownloadQueueLocked()
		}
		nextInfo := ProgressInfo{Stage: stage}
		if stage == "paused" {
			nextInfo.PauseReason = "user"
			nextInfo.ArchiveReady = t.Task.Progress.ArchiveReady
			nextInfo.ArchiveTotal = t.Task.Progress.ArchiveTotal
			nextInfo.ArchiveFailed = t.Task.Progress.ArchiveFailed
			nextInfo.ArchiveSkipped = t.Task.Progress.ArchiveSkipped
			nextInfo.CanResume = true
			nextInfo.CanExportPartial = t.Intent.BookArchive != nil && t.Task.Progress.ArchiveReady > 0
		}
		s.setDownloadStageLocked(t, nextInfo)
		s.scheduleDownloadsLocked()
		return nil
	}
	return errors.New("下载任务不存在")
}

func (s *DesktopService) stopDownloads() {
	s.downloadMu.Lock()
	defer s.downloadMu.Unlock()
	s.downloadsStopping = true
	for _, t := range s.downloadTasks {
		if t.cancel == nil || t.Task.Stage == "cancelling" {
			continue
		}
		s.setDownloadStageLocked(t, ProgressInfo{Stage: "pausing"})
		t.cancel()
	}
}

func (s *DesktopService) taskWork(t *queuedDownload) (string, error) {
	root := filepath.Join(s.historyDir, "queue-work")
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	if err := safeLocalPath(root); err != nil {
		return "", err
	}
	dir := filepath.Join(root, t.Task.TaskID)
	err := os.Mkdir(dir, 0700)
	switch {
	case err == nil:
		if err := publishHistoryFile(dir, ".owner", []byte(t.Owner)); err != nil {
			return "", err
		}
	case !errors.Is(err, os.ErrExist):
		return "", err
	}
	workspace, err := openOwnedWorkspace(dir, t.Owner)
	if err != nil {
		return "", err
	}
	workspace.Close()
	return dir, nil
}

func openOwnedWorkspace(dir, owner string) (*os.Root, error) {
	if !taskIDPattern.MatchString(owner) || safeLocalPath(dir) != nil {
		return nil, errors.New("任务工作目录无效")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	read, err := root.Open(".owner")
	if err == nil {
		b, readErr := io.ReadAll(io.LimitReader(read, 33))
		read.Close()
		if readErr == nil && string(b) == owner {
			return root, nil
		}
	}
	root.Close()
	return nil, errors.New("无法验证任务工作目录归属")
}

func (s *DesktopService) clearTaskWork(t *queuedDownload) error {
	if s.historyDir == "" || !taskIDPattern.MatchString(t.Task.TaskID) {
		return nil
	}
	dir := filepath.Join(s.historyDir, "queue-work", t.Task.TaskID)
	before, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	root, err := openOwnedWorkspace(dir, t.Owner)
	if err != nil {
		return err
	}
	folder, err := root.Open(".")
	if err != nil {
		root.Close()
		return err
	}
	names, err := folder.Readdirnames(-1)
	folder.Close()
	if err == nil {
		for _, name := range names {
			if name != ".owner" {
				err = errors.Join(err, root.RemoveAll(name))
			}
		}
	}
	if err == nil {
		err = root.Remove(".owner")
	}
	err = errors.Join(err, root.Close())
	if err != nil {
		return err
	}
	after, err := os.Lstat(dir)
	if err == nil && os.SameFile(before, after) {
		return os.Remove(dir)
	}
	return err
}

func newDownloadID() string {
	var buf [16]byte
	rand.Read(buf[:])
	return hex.EncodeToString(buf[:])
}
