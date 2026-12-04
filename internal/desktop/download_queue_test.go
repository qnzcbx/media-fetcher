package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	mediacore "media-fetcher/core/media"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"media-fetcher/core/auth"
	"media-fetcher/core/extractor"
	"media-fetcher/pkg/vault"
)

type queueFixture struct{ entered chan string }

func (queueFixture) SiteID() string    { return "bilibili" }
func (queueFixture) Match(string) bool { return true }
func (f queueFixture) Extract(ctx context.Context, raw string, _ extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	f.entered <- raw
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestQueueDoesNotCleanReplacedWorkspace(t *testing.T) {
	s := &DesktopService{historyDir: t.TempDir()}
	task := &queuedDownload{Task: DownloadTask{TaskID: newDownloadID()}, Owner: newDownloadID()}
	dir, err := s.taskWork(task)
	if err != nil {
		t.Fatal(err)
	}
	relocated := dir + ".old"
	if err := os.Rename(dir, relocated); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	userFile := filepath.Join(dir, "user.txt")
	if err := os.WriteFile(userFile, []byte("保留"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.clearTaskWork(task); err == nil {
		t.Fatal("未拒绝替换后的目录")
	}
	if _, err := os.Stat(userFile); err != nil {
		t.Fatal("用户文件被移除", err)
	}
}

func TestPublishedReceiptRestoresHistoryWithoutRepublishing(t *testing.T) {
	s := &DesktopService{historyDir: t.TempDir(), registry: extractor.NewRegistry()}
	s.registry.Register(queueFixture{})
	outDir := t.TempDir()
	id := newDownloadID()
	url := "https://www.bilibili.com/video/BV1test12345"
	task := &queuedDownload{
		Task:   DownloadTask{TaskID: id, Stage: "cancelling", SiteID: "bilibili", SourceURL: url},
		Intent: DownloadParams{TaskID: id, URL: url, OutputDir: outDir, Mode: "video", VideoID: 80, AudioID: -1},
		Owner:  newDownloadID(),
	}
	work, err := s.taskWork(task)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(outDir, "document.txt")
	if err := os.WriteFile(path, []byte("已发布"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	r := DownloadRecord{ID: task.Task.TaskID + "-document", TaskID: task.Task.TaskID,
		FinalPath: path, FileIdentity: fileIdentity(info), Status: "done", Kind: "document"}
	payload, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := publishHistoryFile(work, receiptName(r.ID), payload); err != nil {
		t.Fatal(err)
	}
	s.downloadTasks = []*queuedDownload{task}
	if err := s.saveDownloadQueueLocked(); err != nil {
		t.Fatal(err)
	}
	reopened := &DesktopService{historyDir: s.historyDir, registry: s.registry}
	if err := reopened.loadDownloadQueue(); err != nil {
		t.Fatal(err)
	}
	if hasTaskReceipts(work) || len(reopened.GetDownloadTasks()) != 0 {
		t.Fatal("启动后未恢复取消前已落盘的回执")
	}
	history, err := reopened.DownloadHistory()
	if err != nil || len(history) != 1 || history[0].FinalPath != path {
		t.Fatalf("历史恢复错误: %+v, %v", history, err)
	}
}

func TestCorruptQueueCanBeReplacedWithoutDiscardingOriginal(t *testing.T) {
	s := &DesktopService{historyDir: t.TempDir()}
	if err := os.WriteFile(filepath.Join(s.historyDir, "queue.json"), []byte("损坏"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.loadDownloadQueue(); err == nil {
		t.Fatal("损坏队列未被报告")
	}
	if err := s.SetDownloadSettings(s.GetDownloadSettings()); err != nil {
		t.Fatal(err)
	}
	paths, err := filepath.Glob(filepath.Join(s.historyDir, "queue-invalid-*.json"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("未保留损坏队列: %v %v", paths, err)
	}
}

func TestThreeIndependentTasksAndQueuedReplacement(t *testing.T) {
	f := queueFixture{make(chan string, 4)}
	s := &DesktopService{registry: extractor.NewRegistry(), historyDir: t.TempDir()}
	s.registry.Register(f)
	defer func() {
		s.stopDownloads()
		s.waitDownloadStopped(3 * time.Second)
	}()
	ids := make([]string, 4)
	out := t.TempDir()
	for i := range ids {
		ids[i] = newDownloadID()
		if err := s.StartDownload(DownloadParams{
			TaskID: ids[i], URL: "https://www.bilibili.com/video/BV1test12345",
			OutputDir: out, Mode: "video", VideoID: 80, AudioID: -1,
		}); err != nil {
			t.Fatal(err)
		}
	}
	for range 3 {
		select {
		case <-f.entered:
		case <-time.After(3 * time.Second):
			t.Fatal("未启动三个独立任务")
		}
	}
	if got := s.GetDownloadTasks()[3].Stage; got != "queued" {
		t.Fatalf("超出并发上限的任务状态为 %s", got)
	}
	if err := s.CancelDownload(ids[0]); err != nil {
		t.Fatal(err)
	}
	select {
	case <-f.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("取消后未补位")
	}
	tasks := s.GetDownloadTasks()
	if tasks[0].Stage != "cancelled" || tasks[1].Stage != "running" || tasks[2].Stage != "running" || tasks[3].Stage != "running" {
		t.Fatalf("取消影响了其他任务: %+v", tasks)
	}
}

func TestQueuePauseReleasesSlotAndPreservesOrder(t *testing.T) {
	f := queueFixture{make(chan string, 4)}
	s := &DesktopService{registry: extractor.NewRegistry(), historyDir: t.TempDir()}
	s.registry.Register(f)
	settings := s.GetDownloadSettings()
	settings.ParallelTasks = 1
	if err := s.SetDownloadSettings(settings); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	urls := []string{"https://www.bilibili.com/video/BV1test12345", "https://www.bilibili.com/video/BV1test12346"}
	ids := []string{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}
	for i, raw := range urls {
		if err := s.StartDownload(DownloadParams{TaskID: ids[i], URL: raw, OutputDir: out, Mode: "video", VideoID: 80, AudioID: -1}); err != nil {
			t.Fatal(err)
		}
	}
	next := func(want string) {
		t.Helper()
		select {
		case got := <-f.entered:
			if got != want {
				t.Fatalf("got %s, want %s", got, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("队列未调度")
		}
	}
	next(urls[0])
	if err := s.PauseDownload(ids[0]); err != nil {
		t.Fatal(err)
	}
	next(urls[1])
	if err := s.CancelDownload(ids[1]); err != nil {
		t.Fatal(err)
	}
	if err := s.ResumeDownload(ids[0]); err != nil {
		t.Fatal(err)
	}
	next(urls[0])
	s.stopDownloads()
	s.waitDownloadStopped(3 * time.Second)
	reopened := &DesktopService{registry: s.registry, historyDir: s.historyDir}
	if err := reopened.loadDownloadQueue(); err != nil {
		t.Fatal(err)
	}
	tasks := reopened.GetDownloadTasks()
	if len(tasks) != 1 || tasks[0].TaskID != ids[0] || tasks[0].Stage != "paused" {
		t.Fatalf("%+v", tasks)
	}
}

func TestOversizedQueueKeepsLastWrittenTasks(t *testing.T) {
	s := &DesktopService{historyDir: t.TempDir(), registry: extractor.NewRegistry()}
	s.registry.Register(queueLofterFixture{})
	const source = "https://www.lofter.com/front/blog/collection/share?collectionId=12345"
	out := t.TempDir()
	works := make([]string, 500)
	for i := range works {
		works[i] = fmt.Sprintf("%032d", i+1)
	}
	intent := DownloadParams{URL: source, OutputDir: out, Mode: "archive", VideoID: -1, AudioID: -1,
		LofterArchive: &mediacore.LofterArchiveOptions{Format: "md", WorkIDs: works}}
	makeTask := func() *queuedDownload {
		p := intent
		p.TaskID = newDownloadID()
		return &queuedDownload{Owner: newDownloadID(), Held: true, Intent: p,
			Task: DownloadTask{TaskID: p.TaskID, SiteID: "lofter", SourceURL: source, Stage: "paused"}}
	}
	for range 440 {
		s.downloadTasks = append(s.downloadTasks, makeTask())
	}
	if err := s.saveDownloadQueueLocked(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.historyDir, "queue.json")
	last, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	reopened := &DesktopService{historyDir: s.historyDir, registry: s.registry}
	if err := reopened.loadDownloadQueue(); err != nil || len(reopened.downloadTasks) != len(s.downloadTasks) {
		t.Fatalf("合法大队列未完整恢复：%d %v", len(reopened.downloadTasks), err)
	}
	for range 70 {
		s.downloadTasks = append(s.downloadTasks, makeTask())
	}
	if err := s.saveDownloadQueueLocked(); err == nil || !strings.Contains(err.Error(), "容量") {
		t.Fatalf("超限没有报错：%v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(last, after) {
		t.Fatal("超限覆盖了上次成功的队列", err)
	}
}

type queueLofterFixture struct{}

func (queueLofterFixture) Match(string) bool { return true }
func (queueLofterFixture) SiteID() string    { return "lofter" }
func (queueLofterFixture) Extract(context.Context, string, extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	return nil, extractor.ErrUnsupportedMedia
}

func TestDownloadSettingsClampStoredConnectionCeilingWithoutLosingQueue(t *testing.T) {
	s := &DesktopService{historyDir: t.TempDir(), registry: extractor.NewRegistry()}
	s.registry.Register(queueFixture{})
	const url = "https://www.bilibili.com/video/BV1test12345"
	id := newDownloadID()
	out := t.TempDir()
	q := downloadQueueFile{Version: 1, Settings: DownloadSettings{ParallelTasks: 3, Connections: 8, Adaptive: true}, Tasks: []*queuedDownload{{
		Task:   DownloadTask{TaskID: id, SourceURL: url, SiteID: "bilibili", Stage: "paused"},
		Intent: DownloadParams{TaskID: id, URL: url, OutputDir: out, Mode: "video", VideoID: 80, AudioID: -1},
		Owner:  newDownloadID(), Held: true,
	}}}
	raw, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(s.historyDir, "queue.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err = s.loadDownloadQueue(); err != nil {
		t.Fatal(err)
	}
	if settings := s.GetDownloadSettings(); settings.Connections != 4 {
		t.Fatalf("实际连接额度为 %d", settings.Connections)
	}
	if got := s.GetDownloadTasks(); len(got) != 1 || got[0].TaskID != id || got[0].Stage != "paused" {
		t.Fatalf("暂停任务丢失：%+v", got)
	}
	settings := s.GetDownloadSettings()
	settings.Connections = 5
	if s.SetDownloadSettings(settings) == nil {
		t.Fatal("接受了不可执行的连接数")
	}
}

type queueDocumentFixture struct{ queueLofterFixture }

func (queueDocumentFixture) Extract(_ context.Context, source string, _ extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	return &extractor.MediaInfo{
		SiteID: "lofter", ID: "fixture", SourceURL: source, Title: "队列回收",
		LofterWork: &extractor.LofterWork{Paragraphs: []string{"已发布的内容"}},
	}, nil
}

func TestCompletedQueueRetiresRuntimeAndKeepsHistoryAndIdentity(t *testing.T) {
	credentials, err := auth.NewCredentialService(t.TempDir(), vault.NewMockVault("retire-test"))
	if err != nil {
		t.Fatal(err)
	}
	s := &DesktopService{historyDir: t.TempDir(), registry: extractor.NewRegistry(), credService: credentials}
	s.registry.Register(queueDocumentFixture{})
	out := t.TempDir()
	const source = "https://example.lofter.com/post/31f95c82_3f9534a75"
	params := DownloadParams{URL: source, OutputDir: out, Mode: "archive", VideoID: -1, AudioID: -1,
		LofterArchive: &mediacore.LofterArchiveOptions{Format: "txt"}}
	const total = 16
	for range total {
		params.TaskID = newDownloadID()
		if err := s.StartDownload(params); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for s.hasActiveDownload() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if tasks := s.GetDownloadTasks(); len(tasks) != 0 {
		t.Fatalf("成功终态仍占用队列：%+v", tasks)
	}
	records, err := s.DownloadHistory()
	if err != nil || len(records) != total {
		t.Fatalf("已发布历史记录为 %d：%v", len(records), err)
	}
	if err = s.StartDownload(params); err == nil {
		t.Fatal("成功终态的任务 ID 可被复用")
	}
}

func TestQueueWriteFailureDoesNotAcceptTask(t *testing.T) {
	dir := t.TempDir()
	s := &DesktopService{historyDir: filepath.Join(dir, "blocked"), registry: extractor.NewRegistry()}
	s.registry.Register(queueFixture{})
	if err := os.WriteFile(s.historyDir, []byte("ordinary file"), 0600); err != nil {
		t.Fatal(err)
	}
	p := DownloadParams{TaskID: newDownloadID(), URL: "https://www.bilibili.com/video/BV1test12345",
		OutputDir: t.TempDir(), Mode: "video", VideoID: 80, AudioID: -1}
	if err := s.StartDownload(p); err == nil {
		t.Fatal("无法持久化的任务被接受")
	}
	if got := s.GetDownloadTasks(); len(got) != 0 {
		t.Fatalf("失败的入队改变了任务状态：%+v", got)
	}
}

func TestDismissKeepsPausedAndReceiptRecovery(t *testing.T) {
	paused := &queuedDownload{Task: DownloadTask{TaskID: newDownloadID(), Stage: "paused"}}
	retryable := &queuedDownload{Task: DownloadTask{TaskID: newDownloadID(), Stage: "error"}}
	recovery := &queuedDownload{Task: DownloadTask{TaskID: newDownloadID(), Stage: "finished"}, RecoverHistory: true}
	s := &DesktopService{downloadTasks: []*queuedDownload{paused, retryable, recovery}}
	if err := s.DismissDownload(paused.Task.TaskID); err == nil {
		t.Fatal("暂停任务被丢弃")
	}
	for _, task := range []*queuedDownload{retryable, recovery} {
		if err := s.DismissDownload(task.Task.TaskID); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.downloadTasks) != 2 || s.downloadTasks[0] != paused || s.downloadTasks[1] != recovery {
		t.Fatal("终态回收误删了暂停任务或待恢复回执")
	}
}

func TestConcurrentRetryEnqueuesOldTaskOnce(t *testing.T) {
	s := &DesktopService{historyDir: t.TempDir(), registry: extractor.NewRegistry()}
	s.registry.Register(queueLofterFixture{})
	const source = "https://example.lofter.com/post/31f95c82_3f9534a75"
	id := newDownloadID()
	old := &queuedDownload{Task: DownloadTask{TaskID: id, SourceURL: source, SiteID: "lofter", Stage: "error"},
		Owner: newDownloadID(), Intent: DownloadParams{TaskID: id, URL: source, OutputDir: t.TempDir(), Mode: "archive", VideoID: -1, AudioID: -1,
			LofterArchive: &mediacore.LofterArchiveOptions{Format: "txt"}}}
	s.downloadTasks = []*queuedDownload{old}
	s.historyMu.Lock()
	result := make(chan error, 1)
	go func() { result <- s.RetryDownload(id) }()
	deadline := time.Now().Add(time.Second)
	for {
		s.downloadMu.Lock()
		waiting := old.retrying
		s.downloadMu.Unlock()
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			s.historyMu.Unlock()
			t.Fatal("首个重试未进入历史检查")
		}
		time.Sleep(time.Millisecond)
	}
	duplicate := make(chan error, 1)
	go func() { duplicate <- s.RetryDownload(id) }()
	select {
	case err := <-duplicate:
		s.historyMu.Unlock()
		if err == nil || !strings.Contains(err.Error(), "正在重试") {
			t.Fatalf("重复重试返回了 %v", err)
		}
	case <-time.After(time.Second):
		s.historyMu.Unlock()
		t.Fatal("重复重试没有被当即拒绝")
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	s.waitDownloadStopped(3 * time.Second)
	if s.hasActiveDownload() {
		t.Fatal("重试任务未退出")
	}
	if tasks := s.GetDownloadTasks(); len(tasks) != 1 || tasks[0].TaskID == id {
		t.Fatalf("旧任务未被替换: %+v", tasks)
	}
}
