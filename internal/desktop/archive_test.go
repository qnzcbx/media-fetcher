package desktop

import (
	"archive/zip"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	yekazip "github.com/yeka/zip"

	"media-fetcher/core/archive"
	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/quark"
)

func TestDesktopArchiveInspectBrowseExtractEncryptedAndCancel(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "sample.zip")
	func() {
		f, err := os.Create(zipPath)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		zw := zip.NewWriter(f)
		w, _ := zw.Create("docs/hello.txt")
		_, _ = w.Write([]byte("hello desktop archive"))
		_ = zw.Close()
	}()

	encZipPath := filepath.Join(dir, "locked.zip")
	func() {
		f, err := os.Create(encZipPath)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		zw := yekazip.NewWriter(f)
		w, err := zw.Encrypt("secret.txt", "OpenSesame!", yekazip.AES256Encryption)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte("top-secret"))
		_ = zw.Close()
	}()

	var (
		mu     sync.Mutex
		events []ArchiveProgress
		doneCh = make(chan ArchiveProgress, 8)
	)
	s := &DesktopService{
		historyDir: t.TempDir(),
		archiveEmitHook: func(ev ArchiveProgress) {
			mu.Lock()
			events = append(events, ev)
			mu.Unlock()
			if ev.Stage == "done" || ev.Stage == "password_required" || ev.Stage == "password_invalid" || ev.Stage == "error" || ev.Stage == "cancelled" {
				select {
				case doneCh <- ev:
				default:
				}
			}
		},
	}

	info, err := s.InspectArchive(zipPath, "")
	if err != nil || info.Format != archive.FormatZip || info.EntryCount != 1 {
		t.Fatalf("InspectArchive failed: info=%+v err=%v", info, err)
	}
	page, err := s.ListArchiveDirectory(zipPath, "", "", 1, 50)
	if err != nil || len(page.Items) != 1 || page.Items[0].Name != "docs" {
		t.Fatalf("ListArchiveDirectory failed: page=%+v err=%v", page, err)
	}

	jobID, err := s.StartArchiveExtract(ArchiveExtractParams{
		ArchivePath: zipPath,
		Mode:        string(archive.DestinationSibling),
	})
	if err != nil || jobID == "" {
		t.Fatalf("StartArchiveExtract failed: jobID=%q err=%v", jobID, err)
	}
	select {
	case ev := <-doneCh:
		if ev.Stage != "done" || ev.ExtractedCount != 1 || ev.OutputDir == "" {
			t.Fatalf("unexpected terminal event: %+v", ev)
		}
		if got, err := os.ReadFile(filepath.Join(ev.OutputDir, "docs", "hello.txt")); err != nil || string(got) != "hello desktop archive" {
			t.Fatalf("extracted file mismatch: got=%q err=%v", string(got), err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for archive extraction")
	}

	// 加密压缩包：空密码应回报 password_required，错密码回报 password_invalid，正确密码解压成功
	if _, err := s.StartArchiveExtract(ArchiveExtractParams{ArchivePath: encZipPath, Mode: string(archive.DestinationSibling)}); err != nil {
		t.Fatal(err)
	}
	evNoPwd := <-doneCh
	if evNoPwd.Stage != "password_required" {
		t.Fatalf("expected password_required, got %+v", evNoPwd)
	}

	if _, err := s.StartArchiveExtract(ArchiveExtractParams{ArchivePath: encZipPath, Mode: string(archive.DestinationSibling), Password: "wrong"}); err != nil {
		t.Fatal(err)
	}
	evBadPwd := <-doneCh
	if evBadPwd.Stage != "password_invalid" {
		t.Fatalf("expected password_invalid, got %+v", evBadPwd)
	}

	if _, err := s.StartArchiveExtract(ArchiveExtractParams{ArchivePath: encZipPath, Mode: string(archive.DestinationSibling), Password: "OpenSesame!"}); err != nil {
		t.Fatal(err)
	}
	evOK := <-doneCh
	if evOK.Stage != "done" || evOK.ExtractedCount != 1 {
		t.Fatalf("expected done with right password, got %+v", evOK)
	}
	if err := s.CancelArchiveExtract("non-existent"); err != nil {
		t.Fatalf("CancelArchiveExtract(unknown) should be no-op: %v", err)
	}
}

type cleanupRetryFakeExtractor struct {
	fakeDesktopFileShareExtractor
	failCleanup atomic.Bool
	cleanCount  atomic.Int32
}

func (f *cleanupRetryFakeExtractor) ResolveFileDownload(_ context.Context, _, _ string, file extractor.FileItem, _ extractor.FileDownloadOptions) (*extractor.FileDownloadPlan, *http.Client, error) {
	return &extractor.FileDownloadPlan{
		File:               file,
		URL:                f.url,
		Size:               int64(len(f.payload)),
		TempTransferDirFID: "tr-desktop-1",
	}, http.DefaultClient, nil
}

func (f *cleanupRetryFakeExtractor) CleanupTransfer(_ context.Context, _, _ string) error {
	f.cleanCount.Add(1)
	if f.failCleanup.Load() {
		return errors.New("simulated cloud delete failure")
	}
	return nil
}

func TestDesktopTempCleanupWarningRetryAndPasscodeResumeAfterRestart(t *testing.T) {
	historyDir := t.TempDir()
	outDir := t.TempDir()

	// 生成一个真实 ZIP 载荷供测试，验证下载完成后默认不自动解压，以及云端清理失败时告警与重试。
	tmpZip := filepath.Join(t.TempDir(), "payload.zip")
	func() {
		f, _ := os.Create(tmpZip)
		zw := zip.NewWriter(f)
		w, _ := zw.Create("inside.txt")
		_, _ = w.Write([]byte("zip-body"))
		_ = zw.Close()
		_ = f.Close()
	}()
	payload, _ := os.ReadFile(tmpZip)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	fake := &cleanupRetryFakeExtractor{
		fakeDesktopFileShareExtractor: fakeDesktopFileShareExtractor{
			payload: payload,
			url:     srv.URL + "/archive.zip",
		},
	}
	fake.failCleanup.Store(true)

	reg := extractor.NewRegistry()
	reg.Register(fake)
	s := &DesktopService{
		historyDir: historyDir,
		registry:   reg,
	}

	taskID := newDownloadID()
	params := DownloadParams{
		TaskID:    taskID,
		URL:       "https://pan.quark.cn/s/share123",
		AccountID: "acc-1",
		Mode:      "file",
		OutputDir: outDir,
		VideoID:   -1,
		AudioID:   -1,
		FileDownload: &extractor.FileDownloadOptions{
			Passcode:            "mJJ8",
			ConfirmTransfer:     true,
			CleanupTempTransfer: true,
			Selections: []extractor.FileSelection{
				{ID: "f1", ParentID: "0", Kind: extractor.FileKindFile, Name: "archive.zip"},
			},
		},
	}
	if err := s.doFileShareDownload(context.Background(), params, fake); err != nil {
		t.Fatalf("云端临时副本清理失败不应让本地下载失败: %v", err)
	}
	records, err := s.DownloadHistory()
	if err != nil || len(records) != 1 {
		t.Fatalf("应生成 1 条已完成历史记录: len=%d err=%v", len(records), err)
	}
	if records[0].CleanupWarning == "" {
		t.Fatal("清理失败的历史记录应附带明确的中文告警")
	}
	// 默认不勾选 AutoExtract，不应在同级自动创建 archive 文件夹
	if _, err := os.Stat(filepath.Join(filepath.Dir(records[0].FinalPath), "archive")); err == nil {
		t.Fatal("默认未勾选自动解压时不应自动解压")
	}

	// 重试清理临时副本成功后，告警自动消除
	fake.failCleanup.Store(false)
	if err := s.RetryTempTransferCleanup(records[0].ID); err != nil {
		t.Fatalf("RetryTempTransferCleanup 失败: %v", err)
	}
	recordsAfter, _ := s.DownloadHistory()
	if recordsAfter[0].CleanupWarning != "" {
		t.Fatalf("清理成功后告警应清除，实际=%q", recordsAfter[0].CleanupWarning)
	}

	// 验证带提取码任务持久化重启后：queue.json 不含明文提取码，但可通过 ResumeDownloadWithPasscode 重新输入提取码继续。
	s.downloadMu.Lock()
	restartTaskID := newDownloadID()
	s.downloadTasks = []*queuedDownload{{
		Owner: newDownloadID(),
		Task: DownloadTask{
			TaskID:    restartTaskID,
			SiteID:    quark.SiteID,
			Title:     "需要提取码的分享",
			SourceURL: "https://pan.quark.cn/s/share123",
			Kind:      "file",
			Stage:     "paused",
		},
		Intent: DownloadParams{
			TaskID:    restartTaskID,
			URL:       "https://pan.quark.cn/s/share123",
			Mode:      "file",
			OutputDir: outDir,
			VideoID:   -1,
			AudioID:   -1,
			FileDownload: &extractor.FileDownloadOptions{
				Passcode: "DO_NOT_SAVE_ME",
				Selections: []extractor.FileSelection{
					{ID: "f1", ParentID: "0", Kind: extractor.FileKindFile, Name: "archive.zip"},
				},
			},
		},
	}}
	if err := s.saveDownloadQueueLocked(); err != nil {
		s.downloadMu.Unlock()
		t.Fatal(err)
	}
	s.downloadMu.Unlock()

	rawQueue, _ := os.ReadFile(filepath.Join(historyDir, "queue.json"))
	if strings.Contains(string(rawQueue), "DO_NOT_SAVE_ME") {
		t.Fatal("queue.json 不得保存明文提取码")
	}

	// 模拟应用重启：加载新 DesktopService 实例并读取 queue.json
	restarted := &DesktopService{
		historyDir: historyDir,
		registry:   reg,
	}
	defer func() {
		restarted.stopDownloads()
		restarted.downloadMu.Lock()
		var waits []chan struct{}
		for _, item := range restarted.downloadTasks {
			if item.done != nil {
				waits = append(waits, item.done)
			}
		}
		restarted.downloadMu.Unlock()
		for _, ch := range waits {
			<-ch
		}
	}()
	if err := restarted.loadDownloadQueue(); err != nil {
		t.Fatalf("重启加载 queue.json 失败: %v", err)
	}
	restarted.downloadMu.Lock()
	if len(restarted.downloadTasks) != 1 || restarted.downloadTasks[0].Intent.FileDownload.Passcode != "" {
		restarted.downloadMu.Unlock()
		t.Fatalf("重启后内存提取码应为空，待用户重新输入")
	}
	restarted.downloadMu.Unlock()

	if err := restarted.ResumeDownloadWithPasscode(restartTaskID, "NEW_PASS_1234"); err != nil {
		t.Fatalf("ResumeDownloadWithPasscode 失败: %v", err)
	}
	restarted.downloadMu.Lock()
	gotPwd := restarted.downloadTasks[0].Intent.FileDownload.Passcode
	restarted.downloadMu.Unlock()
	if gotPwd != "NEW_PASS_1234" {
		t.Fatalf("内存提取码未更新: got=%q", gotPwd)
	}
	// 再次确认磁盘上的 queue.json 仍不含重新输入的明文提取码！
	rawQueue2, _ := os.ReadFile(filepath.Join(historyDir, "queue.json"))
	if strings.Contains(string(rawQueue2), "NEW_PASS_1234") {
		t.Fatal("重新输入提取码恢复后也不得将明文提取码写入 queue.json")
	}
}
