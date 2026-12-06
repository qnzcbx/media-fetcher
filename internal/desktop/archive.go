package desktop

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"media-fetcher/core/archive"
)

// ArchiveProgress 描述本地压缩包异步解压的实时进度与终态结果（通过 archive-progress 事件推送）。
type ArchiveProgress struct {
	JobID            string  `json:"jobId"`
	ArchivePath      string  `json:"archivePath"`
	ArchiveName      string  `json:"archiveName"`
	Stage            string  `json:"stage"` // queued | running | done | password_required | password_invalid | cancelled | error
	CurrentEntry     string  `json:"currentEntry,omitempty"`
	CompletedEntries int     `json:"completedEntries"`
	TotalEntries     int     `json:"totalEntries"`
	ExtractedBytes   int64   `json:"extractedBytes"`
	TotalBytes       int64   `json:"totalBytes"`
	SpeedBytesPerSec float64 `json:"speedBytesPerSec,omitempty"`
	Indeterminate    bool    `json:"indeterminate,omitempty"`
	OutputDir        string  `json:"outputDir,omitempty"`
	ExtractedCount   int     `json:"extractedCount,omitempty"`
	ErrorCode        string  `json:"errorCode,omitempty"`
	ErrorMessage     string  `json:"errorMessage,omitempty"`
}

// ArchiveExtractParams 配置前端发起的本地压缩包解压请求（Password 仅驻留内存，绝不落盘）。
type ArchiveExtractParams struct {
	ArchivePath    string   `json:"archivePath,omitempty"`
	RecordID       string   `json:"recordId,omitempty"`
	Mode           string   `json:"mode,omitempty"` // sibling | custom | current
	DestinationDir string   `json:"destinationDir,omitempty"`
	SelectedPaths  []string `json:"selectedPaths,omitempty"`
	Password       string   `json:"password,omitempty"`
}

// ArchiveProgressEvent 向前端广播本地压缩包解压进度与终态。
var ArchiveProgressEvent = mygo.NewEvent[ArchiveProgress]("archive-progress")

type archiveExtractJob struct {
	id     string
	cancel context.CancelFunc
}

func newArchiveJobID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "arc-" + hex.EncodeToString(b[:])
}

func (s *DesktopService) ensureArchiveStateLocked() chan struct{} {
	if s.archiveJobs == nil {
		s.archiveJobs = make(map[string]*archiveExtractJob)
	}
	if s.archiveSlots == nil {
		// 限制同时并发解压任务数为 2，避免大包解压占满磁盘 I/O 与 CPU。
		s.archiveSlots = make(chan struct{}, 2)
	}
	return s.archiveSlots
}

func (s *DesktopService) emitArchiveProgress(ev ArchiveProgress) {
	if s.archiveEmitHook != nil {
		s.archiveEmitHook(ev)
	}
	if s.win != nil {
		ArchiveProgressEvent.Emit(s.win, ev)
	}
}

func (s *DesktopService) resolveArchivePath(archivePath, recordID string) (string, error) {
	if p := strings.TrimSpace(archivePath); p != "" {
		if !filepath.IsAbs(p) || strings.ContainsRune(p, 0) {
			return "", errors.New("压缩包路径必须是有效的绝对路径")
		}
		clean := filepath.Clean(p)
		info, err := os.Stat(clean)
		if err != nil || info.IsDir() {
			return "", errors.New("压缩包文件不存在或已移动")
		}
		return clean, nil
	}
	if id := strings.TrimSpace(recordID); id != "" {
		records, err := s.DownloadHistory()
		if err != nil {
			return "", err
		}
		for _, r := range records {
			if r.ID == id {
				if r.FinalPath == "" || !filepath.IsAbs(r.FinalPath) {
					return "", errors.New("该记录对应的本地文件不可用")
				}
				info, statErr := os.Stat(r.FinalPath)
				if statErr != nil || info.IsDir() {
					return "", errors.New("本地压缩包已移动或删除")
				}
				return r.FinalPath, nil
			}
		}
		return "", errors.New("未找到对应的下载记录")
	}
	return "", errors.New("未指定压缩包路径")
}

// SelectLocalArchive 打开系统文件选择框，让用户直接选择任意本地压缩包或分卷文件进行浏览与解压。
func (s *DesktopService) SelectLocalArchive() (string, error) {
	if !directoryDialogMu.TryLock() {
		return "", errors.New("文件选择窗口已打开")
	}
	defer directoryDialogMu.Unlock()
	defaultDir, _ := s.GetDefaultDownloadDirectory()
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent:      s.win,
		Title:       "选择本地压缩包",
		DefaultPath: defaultDir,
		Filters: []mygo.FileFilter{
			{
				Name:       "常见压缩包与分卷",
				Extensions: []string{"zip", "rar", "7z", "tar", "gz", "tgz", "bz2", "tbz2", "xz", "txz", "zst", "tzst", "001", "r00", "z01"},
			},
			{
				Name:       "所有文件",
				Extensions: []string{"*"},
			},
		},
	})
	if err != nil {
		return "", errors.New("无法打开文件选择窗口")
	}
	if len(paths) == 0 {
		return "", nil
	}
	return filepath.Clean(paths[0]), nil
}

// SelectArchiveExtractDir 打开系统文件夹选择框，供用户指定压缩包解压目标目录。
func (s *DesktopService) SelectArchiveExtractDir(current string) (string, error) {
	if !directoryDialogMu.TryLock() {
		return "", errors.New("文件夹选择窗口已打开")
	}
	defer directoryDialogMu.Unlock()
	if !filepath.IsAbs(current) {
		current, _ = s.GetDefaultDownloadDirectory()
	}
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent:      s.win,
		Title:       "选择解压目标目录",
		DefaultPath: current,
		Directory:   true,
	})
	if err != nil {
		return "", errors.New("无法打开文件夹选择窗口")
	}
	if len(paths) == 0 {
		return "", nil
	}
	return s.ValidateDownloadDirectory(paths[0])
}

// InspectArchive 识别任意本地压缩包的格式、分卷完整性、加密状态与条目总数（无需提前解压）。
func (s *DesktopService) InspectArchive(archivePath, password string) (archive.ArchiveInfo, error) {
	resolved, err := s.resolveArchivePath(archivePath, "")
	if err != nil {
		return archive.ArchiveInfo{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	info, err := archive.Inspect(ctx, resolved, password)
	if err != nil {
		return archive.ArchiveInfo{}, classifyMediaError(err)
	}
	return *info, nil
}

// InspectDownloadArchive 根据历史下载记录 ID 识别本地压缩包。
func (s *DesktopService) InspectDownloadArchive(recordID, password string) (archive.ArchiveInfo, error) {
	resolved, err := s.resolveArchivePath("", recordID)
	if err != nil {
		return archive.ArchiveInfo{}, err
	}
	return s.InspectArchive(resolved, password)
}

// ListArchiveDirectory 分页列出压缩包指定逻辑目录的直接子条目。
func (s *DesktopService) ListArchiveDirectory(archivePath, password, dirPath string, page, pageSize int) (archive.ListPage, error) {
	resolved, err := s.resolveArchivePath(archivePath, "")
	if err != nil {
		return archive.ListPage{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	res, err := archive.ListDirectory(ctx, resolved, password, dirPath, page, pageSize)
	if err != nil {
		return archive.ListPage{}, classifyMediaError(err)
	}
	return *res, nil
}

// StartArchiveExtract 异步启动本地压缩包解压任务，受本地并发槽位限制，并通过 archive-progress 事件汇报真实进度与结果。
func (s *DesktopService) StartArchiveExtract(params ArchiveExtractParams) (string, error) {
	resolved, err := s.resolveArchivePath(params.ArchivePath, params.RecordID)
	if err != nil {
		return "", err
	}
	mode := archive.DestinationMode(strings.TrimSpace(params.Mode))
	if mode == "" {
		if strings.TrimSpace(params.DestinationDir) != "" {
			mode = archive.DestinationCustom
		} else {
			mode = archive.DestinationSibling
		}
	}
	destDir := strings.TrimSpace(params.DestinationDir)
	if mode == archive.DestinationCustom {
		if destDir == "" {
			return "", errors.New("请先选择解压目标目录")
		}
		if _, err := s.ValidateDownloadDirectory(destDir); err != nil {
			return "", err
		}
	}

	jobID := newArchiveJobID()
	ctx, cancel := context.WithCancel(context.Background())

	s.archiveMu.Lock()
	slots := s.ensureArchiveStateLocked()
	s.archiveJobs[jobID] = &archiveExtractJob{id: jobID, cancel: cancel}
	s.archiveMu.Unlock()

	archiveName := filepath.Base(resolved)
	s.emitArchiveProgress(ArchiveProgress{
		JobID:       jobID,
		ArchivePath: resolved,
		ArchiveName: archiveName,
		Stage:       "queued",
		TotalBytes:  -1,
	})

	// 密码仅留在此次 goroutine 栈帧中，任务结束后自动回收，绝不写入任何磁盘状态。
	password := params.Password
	selected := append([]string(nil), params.SelectedPaths...)

	go func() {
		defer func() {
			cancel()
			s.archiveMu.Lock()
			delete(s.archiveJobs, jobID)
			s.archiveMu.Unlock()
		}()

		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-ctx.Done():
			s.emitArchiveProgress(ArchiveProgress{
				JobID:       jobID,
				ArchivePath: resolved,
				ArchiveName: archiveName,
				Stage:       "cancelled",
			})
			return
		}

		startedAt := time.Now()
		lastEmit := time.Time{}
		s.emitArchiveProgress(ArchiveProgress{
			JobID:       jobID,
			ArchivePath: resolved,
			ArchiveName: archiveName,
			Stage:       "running",
			TotalBytes:  -1,
		})

		res, exErr := archive.Extract(ctx, resolved, archive.ExtractOptions{
			Mode:           mode,
			DestinationDir: destDir,
			SelectedPaths:  selected,
			Password:       password,
			OnProgress: func(p archive.ExtractProgress) {
				now := time.Now()
				if !lastEmit.IsZero() && now.Sub(lastEmit) < 80*time.Millisecond && p.CompletedEntries < p.TotalEntries {
					return
				}
				lastEmit = now
				elapsed := now.Sub(startedAt).Seconds()
				speed := 0.0
				if elapsed > 0.05 && p.ExtractedBytes > 0 {
					speed = float64(p.ExtractedBytes) / elapsed
				}
				s.emitArchiveProgress(ArchiveProgress{
					JobID:            jobID,
					ArchivePath:      resolved,
					ArchiveName:      archiveName,
					Stage:            "running",
					CurrentEntry:     p.CurrentEntry,
					CompletedEntries: p.CompletedEntries,
					TotalEntries:     p.TotalEntries,
					ExtractedBytes:   p.ExtractedBytes,
					TotalBytes:       p.TotalBytes,
					SpeedBytesPerSec: speed,
					Indeterminate:    p.Indeterminate,
				})
			},
		})
		if exErr != nil {
			stage := "error"
			switch {
			case errors.Is(exErr, context.Canceled):
				stage = "cancelled"
			case errors.Is(exErr, archive.ErrPasswordRequired):
				stage = "password_required"
			case errors.Is(exErr, archive.ErrPasswordInvalid):
				stage = "password_invalid"
			}
			problem := classifyMediaError(exErr)
			ev := ArchiveProgress{
				JobID:        jobID,
				ArchivePath:  resolved,
				ArchiveName:  archiveName,
				Stage:        stage,
				ErrorCode:    problem.code,
				ErrorMessage: problem.message,
			}
			if res != nil {
				ev.OutputDir = res.OutputDir
				ev.ExtractedCount = res.ExtractedCount
				ev.ExtractedBytes = res.TotalBytes
			}
			s.emitArchiveProgress(ev)
			return
		}

		s.emitArchiveProgress(ArchiveProgress{
			JobID:            jobID,
			ArchivePath:      resolved,
			ArchiveName:      archiveName,
			Stage:            "done",
			CompletedEntries: res.ExtractedCount,
			TotalEntries:     res.ExtractedCount,
			ExtractedBytes:   res.TotalBytes,
			TotalBytes:       res.TotalBytes,
			OutputDir:        res.OutputDir,
			ExtractedCount:   res.ExtractedCount,
		})
	}()

	return jobID, nil
}

// CancelArchiveExtract 取消正在执行或排队中的本地压缩包解压任务。
func (s *DesktopService) CancelArchiveExtract(jobID string) error {
	s.archiveMu.Lock()
	job, ok := s.archiveJobs[strings.TrimSpace(jobID)]
	s.archiveMu.Unlock()
	if !ok {
		return nil
	}
	job.cancel()
	return nil
}

// OpenArchiveOutputDir 在系统文件管理器中打开解压后的目标目录。
func (s *DesktopService) OpenArchiveOutputDir(dirPath string) error {
	return s.OpenDownloadDirectory(dirPath)
}
