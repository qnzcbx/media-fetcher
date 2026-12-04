package desktop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"media-fetcher/core/extractor"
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
