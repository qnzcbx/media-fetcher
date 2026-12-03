package desktop

import (
	"archive/zip"
	"bytes"
	"image"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func viewerTestRecord(t *testing.T, path, id, kind string, data []byte) DownloadRecord {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return DownloadRecord{ID: id, Kind: kind, Status: "done", FinalPath: path, FileIdentity: fileIdentity(info), CreatedAt: time.Now()}
}

func TestLocalViewerRegisteredRangesAndRevocation(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("本地查看复用 Windows 路径校验")
	}
	s := &DesktopService{historyDir: t.TempDir()}
	file := viewerTestRecord(t, filepath.Join(t.TempDir(), "movie.mp4"), "movie", "video", bytes.Repeat([]byte("0123456789"), 1<<20))
	if err := writeHistory(s.historyDir, []DownloadRecord{file}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.OpenLocalView("absent"); err == nil {
		t.Fatal("允许打开不存在的记录")
	}
	view, err := s.OpenLocalView(file.ID)
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, name, byteRange string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, viewerScheme+"://localhost/"+name, nil)
		if byteRange != "" {
			r.Header.Set("Range", byteRange)
		}
		w := httptest.NewRecorder()
		s.serveLocalResource(w, r)
		return w
	}
	for _, tc := range []struct {
		method, path, rangeValue string
		code                     int
	}{
		{"HEAD", view.Token + "/0", "", 200},
		{"GET", view.Token + "/0", "bytes=8000003-8000006", 206},
		{"GET", view.Token + "/0", "bytes=90000000-", 416},
		{"GET", view.Token + "/1", "", 404},
		{"GET", view.Token + "/%2e%2e/movie.mp4", "", 404},
		{"GET", view.Token + "/0?path=C:", "", 404},
		{"GET", strings.Repeat("0", 48) + "/0", "", 404},
		{"POST", view.Token + "/0", "", 405},
	} {
		w := request(tc.method, tc.path, tc.rangeValue)
		if w.Code != tc.code {
			t.Fatalf("%s %d 返回 %d", tc.method, tc.code, w.Code)
		}
		if tc.code == 206 && (w.Body.String() != "3456" || w.Header().Get("Content-Range") != "bytes 8000003-8000006/10485760" || w.Header().Get("Content-Type") != "video/mp4") {
			t.Fatal("分段数据或响应头不正确")
		}
		if tc.method == "HEAD" && (w.Body.Len() != 0 || w.Header().Get("Content-Length") != "10485760") {
			t.Fatal("HEAD 响应不正确")
		}
	}
	session := s.viewerSessions[view.Token]
	stream, err := s.openSessionAsset(session, session.assets[0])
	if err != nil {
		t.Fatal(err)
	}
	s.CloseLocalView(view.Token)
	if _, err := stream.Stat(); err == nil || request("GET", view.Token+"/0", "").Code != 404 {
		t.Fatal("关闭页面后仍有文件句柄或访问权限")
	}
	view, err = s.OpenLocalView(file.ID)
	if err != nil {
		t.Fatal(err)
	}
	s.viewerSessions[view.Token].expiry = time.Now().Add(-time.Second)
	if request("GET", view.Token+"/0", "").Code != 404 {
		t.Fatal("过期令牌仍可读取")
	}
	view, err = s.OpenLocalView(file.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file.FinalPath, []byte("替代文件"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.OpenLocalView(file.ID); err == nil || request("GET", view.Token+"/0", "").Code != 410 {
		t.Fatal("可以读取被替换的文件")
	}
	if err := os.Remove(file.FinalPath); err != nil {
		t.Fatal(err)
	}
	if request("GET", view.Token+"/0", "").Code != 410 {
		t.Fatal("文件移除后还可以访问")
	}
}

func TestLocalReaderUsesOnlyRegisteredImages(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("本地查看复用 Windows 路径校验")
	}
	s := &DesktopService{historyDir: t.TempDir()}
	local := t.TempDir()
	doc := viewerTestRecord(t, filepath.Join(local, "work.html"), "work", "document", []byte(`<meta http-equiv="refresh" content="0;url=https://example.test"><h1>历史作品</h1><p>正文<img src="./art%20work.png" srcset="remote" onerror="alert(1)"><img src="extra.png"><img src="https://example.test/img.png"></p><script>unsafe()</script><iframe src="https://example.test"></iframe><form><input></form><a href="javascript:alert(1)">链接</a><a href="https://example.test/path">外链</a><h2>第二章</h2>`))
	img := viewerTestRecord(t, filepath.Join(local, "art work.png"), "art", "image", []byte("fixture"))
	viewerTestRecord(t, filepath.Join(local, "extra.png"), "extra", "image", []byte("fixture"))
	doc.BundleResources = map[string]string{"art work.png": img.FileIdentity, "../parent.png": img.FileIdentity}
	if err := writeHistory(s.historyDir, []DownloadRecord{doc}); err != nil {
		t.Fatal(err)
	}
	view, err := s.OpenLocalView(doc.ID)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.ReadLocalDocument(view.Token)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Sections) != 2 || got.Sections[1].Title != "第二章" || strings.Count(got.HTML, "[图片不可用]") != 2 || strings.Count(got.HTML, "<img ") != 1 || !strings.Contains(got.HTML, viewerURL(view.Token, 1)) || !strings.Contains(got.HTML, `data-reader-link="https://example.test/path"`) {
		t.Fatal("文档结构、图片或链接不符合阅读约束")
	}
	for _, forbidden := range []string{"unsafe()", "javascript:", "srcset", "onerror", "<iframe", "<form", "<meta", "example.test/img"} {
		if strings.Contains(got.HTML, forbidden) {
			t.Fatalf("文档保留了不安全内容 %s", forbidden)
		}
	}
	if err := s.RemoveDownloadRecord(doc.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadLocalDocument(view.Token); err == nil {
		t.Fatal("移除历史记录后还可以读取正文")
	}
}

func TestLocalViewerRenewsOpenPagesAndExpiresAbandonedSessions(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("本地查看复用 Windows 路径校验")
	}
	now := time.Now()
	s := &DesktopService{historyDir: t.TempDir(), snapshotNow: func() time.Time { return now }}
	files := t.TempDir()
	movie := viewerTestRecord(t, filepath.Join(files, "movie.mp4"), "movie", "video", []byte("0123456789"))
	reader := viewerTestRecord(t, filepath.Join(files, "reader.html"), "reader", "document", []byte(`<p>正文</p><img src="later.png">`))
	image := viewerTestRecord(t, filepath.Join(files, "later.png"), "later", "image", []byte("illustration"))
	reader.BundleResources = map[string]string{"later.png": image.FileIdentity}
	if err := writeHistory(s.historyDir, []DownloadRecord{movie, reader}); err != nil {
		t.Fatal(err)
	}
	open := func(id string) LocalView {
		t.Helper()
		view, err := s.OpenLocalView(id)
		if err != nil {
			t.Fatal(err)
		}
		return view
	}
	read := func(token, asset, byteRange string) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest("GET", viewerScheme+"://localhost/"+token+"/"+asset, nil)
		request.Header.Set("Range", byteRange)
		response := httptest.NewRecorder()
		s.serveLocalResource(response, request)
		return response
	}
	reading, paused := open(reader.ID), open(movie.ID)
	abandoned := []LocalView{open(movie.ID), open(movie.ID)}
	if _, err := s.OpenLocalView(movie.ID); err == nil {
		t.Fatal("超过查看会话数量上限")
	}
	if _, err := s.ReadLocalDocument(reading.Token); err != nil {
		t.Fatal(err)
	}
	// 模拟只看文字或暂停影片，没有附图或视频资源请求，时间跨过原闲置上限。
	for range 9 {
		now = now.Add(5 * time.Minute)
		if !s.RenewLocalView(reading.Token) || !s.RenewLocalView(paused.Token) {
			t.Fatal("仍打开的查看页无法续期")
		}
	}
	if response := read(reading.Token, "1", ""); response.Code != 200 || response.Body.String() != "illustration" {
		t.Fatal("长时间阅读后延迟插图无法读取")
	}
	if response := read(paused.Token, "0", "bytes=5-7"); response.Code != 206 || response.Body.String() != "567" {
		t.Fatal("长时间暂停后无法读取新的播放区段")
	}
	replacement := open(movie.ID)
	for _, view := range abandoned {
		if s.viewerSessions[view.Token] != nil || s.RenewLocalView(view.Token) || read(view.Token, "0", "").Code != 404 {
			t.Fatal("已过期的遗留会话没有清理或可以恢复")
		}
	}
	s.CloseLocalView(reading.Token)
	if s.RenewLocalView(reading.Token) || read(reading.Token, "1", "").Code != 404 {
		t.Fatal("页面关闭后可以恢复查看权限")
	}
	now = now.Add(viewerTTL)
	if s.RenewLocalView(replacement.Token) || s.viewerSessions[replacement.Token] != nil {
		t.Fatal("过期边界上的查看会话可以续期")
	}
}

func TestWordViewerRelationshipsAndZipLimits(t *testing.T) {
	var bitmap bytes.Buffer
	if err := png.Encode(&bitmap, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{
		"word/document.xml":            []byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:body><w:p><w:pPr><w:pStyle w:val="Heading2"/></w:pPr><w:r><w:t>第二章</w:t></w:r></w:p><w:p><w:r><w:rPr><w:b/></w:rPr><w:t>图片之前</w:t><w:drawing><a:blip r:embed="local"/></w:drawing><w:t>图片之后</w:t><w:drawing><a:blip r:embed="external"/></w:drawing></w:r></w:p></w:body></w:document>`),
		"word/_rels/document.xml.rels": []byte(`<Relationships><Relationship Id="local" Type="urn:test/image" Target="media/image.png"/><Relationship Id="external" Type="urn:test/image" TargetMode="External" Target="file:///system.png"/></Relationships>`),
		"word/media/image.png":         bitmap.Bytes(),
	}
	pack := func() *bytes.Reader {
		var buffer bytes.Buffer
		archive := zip.NewWriter(&buffer)
		for name, raw := range files {
			entry, err := archive.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := entry.Write(raw); err != nil {
				t.Fatal(err)
			}
		}
		if err := archive.Close(); err != nil {
			t.Fatal(err)
		}
		return bytes.NewReader(buffer.Bytes())
	}
	compressed := pack()
	doc, images, err := readWordArchive(compressed, compressed.Size())
	if err != nil || !strings.Contains(doc, `<h2>第二章</h2>`) || !strings.Contains(doc, `<strong>图片之前<img src="docx-image-1">图片之后[图片不可用]</strong>`) || len(images) != 1 {
		t.Fatalf("DOCX 章节与图文位置解析失败：%v", err)
	}
	files["../outside"] = []byte("should not read")
	compressed = pack()
	if _, _, err := readWordArchive(compressed, compressed.Size()); err == nil {
		t.Fatal("接受了包含穿越路径的归档")
	}
	delete(files, "../outside")
	files["word/document.xml"] = []byte(`<broken`)
	compressed = pack()
	if _, _, err := readWordArchive(compressed, compressed.Size()); err == nil {
		t.Fatal("接受了损坏的 OOXML")
	}
}

func TestLocalImageGroupUsesOriginalWorkOnly(t *testing.T) {
	s := &DesktopService{}
	base := DownloadRecord{TaskID: "task", SourceURL: "https://example.test/post/1", SiteID: "lofter", Status: "done", Kind: "image", CreatedAt: time.Now()}
	first, second, other := base, base, base
	first.ID, first.FinalPath = "first", "first.jpg"
	second.ID, second.FinalPath, second.CreatedAt = "second", "second.jpg", base.CreatedAt.Add(time.Second)
	other.ID, other.FinalPath, other.TaskID = "other", "other.jpg", "another-task"
	assets, index := s.imageGroup(second, []DownloadRecord{second, other, first}, localAsset{})
	if len(assets) != 2 || assets[0].recordID != "first" || index != 1 {
		t.Fatal("图片组混入其他作品或顺序不正确")
	}
}
