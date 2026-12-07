package desktop

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"media-fetcher/core/extractor"
	"media-fetcher/core/extractor/baidu"
	"media-fetcher/core/extractor/quark"
)

func TestValidateFileShareDownload(t *testing.T) {
	valid := DownloadParams{
		URL:     "https://pan.quark.cn/s/8d080634f207",
		Mode:    "file",
		VideoID: -1,
		AudioID: -1,
		FileDownload: &extractor.FileDownloadOptions{
			Selections: []extractor.FileSelection{
				{ID: "f1", ParentID: "0", Kind: extractor.FileKindFile, Name: "demo.zip"},
			},
		},
	}
	if err := validateDownload(valid, quark.SiteID); err != nil {
		t.Fatalf("expected valid quark file download, got %v", err)
	}
	if err := validateDownload(valid, baidu.SiteID); err != nil {
		t.Fatalf("expected valid baidu file download, got %v", err)
	}
	if err := validateDownload(valid, "bilibili"); err == nil {
		t.Fatalf("expected error for non-quark site with FileDownload")
	}
	emptySel := valid
	emptySel.FileDownload = &extractor.FileDownloadOptions{}
	if err := validateDownload(emptySel, quark.SiteID); err == nil {
		t.Fatalf("expected error for empty FileDownload selections")
	}
	wrongMode := valid
	wrongMode.Mode = "complete"
	if err := validateDownload(wrongMode, quark.SiteID); err == nil {
		t.Fatalf("expected error for non-file mode with FileDownload")
	}
}

func TestClassifyQuarkMediaErrorsAndRedaction(t *testing.T) {
	tr := &extractor.TransferRequirement{
		TargetDirName: "MFetch 转存",
		RequiredBytes: 10 << 20,
		FreeBytes:     2 << 30,
	}
	code, msg, _ := classifyDownloadError(tr)
	if code != "transfer_required" {
		t.Fatalf("code=%q want transfer_required", code)
	}
	if !strings.Contains(msg, "网盘临时中转") || !strings.Contains(msg, "2.00 GB") {
		t.Fatalf("unexpected transfer message: %q", msg)
	}

	if got := classifyMediaError(extractor.ErrPasscodeRequired).code; got != "passcode_required" {
		t.Fatalf("got %q want passcode_required", got)
	}
	if got := classifyMediaError(extractor.ErrPasscodeInvalid).code; got != "passcode_invalid" {
		t.Fatalf("got %q want passcode_invalid", got)
	}
	if got := classifyMediaError(extractor.ErrCloudCapacityExceeded).code; got != "cloud_capacity_exceeded" {
		t.Fatalf("got %q want cloud_capacity_exceeded", got)
	}

	detail := sanitizeErrorDetail("failed stoken=abc12345 bduss=bduss_secret randsk=rk_secret passcode=mJJ8 __puus=secret_val https://pan.quark.cn/s/abc?pwd=mJJ8 https://pan.baidu.com/s/1xyz?pwd=7k9p")
	for _, leak := range []string{"abc12345", "bduss_secret", "rk_secret", "mJJ8", "secret_val", "pan.quark.cn", "pan.baidu.com"} {
		if strings.Contains(detail, leak) {
			t.Fatalf("sensitive value %q leaked in sanitized detail: %q", leak, detail)
		}
	}
}

type fakeDesktopFileShareExtractor struct {
	payload []byte
	server  *http.Server
	url     string
}

func (f *fakeDesktopFileShareExtractor) SiteID() string { return quark.SiteID }
func (f *fakeDesktopFileShareExtractor) Match(raw string) bool {
	return strings.Contains(raw, "pan.quark.cn/s/")
}
func (f *fakeDesktopFileShareExtractor) Extract(_ context.Context, raw string, opt extractor.ExtractOptions) (*extractor.MediaInfo, error) {
	if opt.Passcode == "" {
		return &extractor.MediaInfo{
			SiteID:    quark.SiteID,
			ID:        "share123",
			Title:     "需要提取码的分享",
			Type:      extractor.MediaTypeFile,
			SourceURL: "https://pan.quark.cn/s/share123",
			FileShare: &extractor.FileShareWork{
				SiteID:        quark.SiteID,
				ShareID:       "share123",
				Title:         "需要提取码的分享",
				RootID:        "0",
				SourceURL:     "https://pan.quark.cn/s/share123",
				NeedsPasscode: true,
				AccessState:   extractor.FileAccessPasscodeRequired,
			},
		}, nil
	}
	return &extractor.MediaInfo{
		SiteID:    quark.SiteID,
		ID:        "share123",
		Title:     "测试网盘分享",
		Type:      extractor.MediaTypeFile,
		SourceURL: "https://pan.quark.cn/s/share123",
		FileShare: &extractor.FileShareWork{
			SiteID:    quark.SiteID,
			ShareID:   "share123",
			Title:     "测试网盘分享",
			RootID:    "0",
			SourceURL: "https://pan.quark.cn/s/share123",
			Items: []extractor.FileItem{
				{ID: "f1", ParentID: "0", Name: "archive.zip", Kind: extractor.FileKindFile, Size: int64(len(f.payload)), Downloadable: true},
			},
		},
	}, nil
}
func (f *fakeDesktopFileShareExtractor) ListShareDirectory(_ context.Context, _, _, _, parentID string, page int) (*extractor.FileDirectoryPage, error) {
	return &extractor.FileDirectoryPage{
		ParentID: parentID,
		Page:     page,
		Total:    1,
		Items: []extractor.FileItem{
			{ID: "f2", ParentID: parentID, Name: "nested.pdf", Kind: extractor.FileKindFile, Size: 123, Downloadable: true},
		},
	}, nil
}
func (f *fakeDesktopFileShareExtractor) ExpandFileSelections(_ context.Context, _, _, _ string, _ []extractor.FileSelection) ([]extractor.FileItem, error) {
	return []extractor.FileItem{
		{ID: "f1", ParentID: "0", Name: "archive.zip", Kind: extractor.FileKindFile, Size: int64(len(f.payload)), RelativePath: "docs/archive.zip", Downloadable: true},
	}, nil
}
func (f *fakeDesktopFileShareExtractor) ResolveFileDownload(_ context.Context, _, _ string, file extractor.FileItem, _ extractor.FileDownloadOptions) (*extractor.FileDownloadPlan, *http.Client, error) {
	return &extractor.FileDownloadPlan{File: file, URL: f.url, Size: int64(len(f.payload))}, http.DefaultClient, nil
}
func (f *fakeDesktopFileShareExtractor) CleanupTransfer(_ context.Context, _, _ string) error {
	return nil
}

func TestDesktopExtractWithPasscodeListAndQueueRedaction(t *testing.T) {
	historyDir := t.TempDir()
	outDir := t.TempDir()
	reg := extractor.NewRegistry()
	fake := &fakeDesktopFileShareExtractor{payload: []byte("zip-bytes")}
	reg.Register(fake)

	s := &DesktopService{
		historyDir: historyDir,
		registry:   reg,
	}

	resp, err := s.ExtractWithPasscode("https://pan.quark.cn/s/share123", "", "")
	if err != nil {
		t.Fatalf("ExtractWithPasscode(empty): %v", err)
	}
	if resp.FileShare == nil || !resp.FileShare.NeedsPasscode {
		t.Fatalf("expected NeedsPasscode=true, got %+v", resp.FileShare)
	}

	resp2, err := s.ExtractWithPasscode("https://pan.quark.cn/s/share123", "", "mJJ8")
	if err != nil {
		t.Fatalf("ExtractWithPasscode(valid): %v", err)
	}
	if resp2.FileShare == nil || resp2.FileShare.NeedsPasscode || len(resp2.FileShare.Items) != 1 {
		t.Fatalf("expected unlocked FileShare with 1 item, got %+v", resp2.FileShare)
	}

	page, err := s.ListShareDirectory("https://pan.quark.cn/s/share123", "", "mJJ8", "dir1", 1)
	if err != nil || len(page.Items) != 1 || page.Items[0].Name != "nested.pdf" {
		t.Fatalf("ListShareDirectory unexpected: page=%+v err=%v", page, err)
	}

	// 验证持久化 queue.json 绝不落盘明文提取码。
	s.downloadMu.Lock()
	s.downloadTasks = []*queuedDownload{{
		Owner: newDownloadID(),
		Task: DownloadTask{
			TaskID:    newDownloadID(),
			SiteID:    quark.SiteID,
			Title:     "测试网盘分享",
			SourceURL: "https://pan.quark.cn/s/share123",
			Kind:      "file",
			Stage:     "paused",
		},
		Intent: DownloadParams{
			TaskID:    newDownloadID(),
			URL:       "https://pan.quark.cn/s/share123",
			Mode:      "file",
			OutputDir: outDir,
			VideoID:   -1,
			AudioID:   -1,
			FileDownload: &extractor.FileDownloadOptions{
				Passcode: "SECRET_CODE_99",
				Selections: []extractor.FileSelection{
					{ID: "f1", ParentID: "0", Kind: extractor.FileKindFile, Name: "archive.zip"},
				},
			},
		},
	}}
	s.downloadTasks[0].Intent.TaskID = s.downloadTasks[0].Task.TaskID
	err = s.saveDownloadQueueLocked()
	s.downloadMu.Unlock()
	if err != nil {
		t.Fatalf("saveDownloadQueueLocked: %v", err)
	}
	rawQueue, err := os.ReadFile(filepath.Join(historyDir, "queue.json"))
	if err != nil {
		t.Fatalf("read queue.json: %v", err)
	}
	if strings.Contains(string(rawQueue), "SECRET_CODE_99") {
		t.Fatalf("plaintext passcode persisted in queue.json: %s", string(rawQueue))
	}
}
