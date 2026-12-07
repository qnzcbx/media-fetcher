package desktop

import (
	"archive/zip"
	"bytes"
	"context"
	"image"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/unicode"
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

func TestLocalReaderDecodesGB18030UTF16AndRejectsBinary(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("本地查看复用 Windows 路径校验")
	}
	const sample = "第一章 江湖救急\r\n平行世界的诸位速来！这是一段中文测试正文。"
	gbkBytes, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	utf16LEBytes, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().Bytes([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	utf16BEBytes, err := unicode.UTF16(unicode.BigEndian, unicode.UseBOM).NewEncoder().Bytes([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}

	s := &DesktopService{historyDir: t.TempDir()}
	local := t.TempDir()
	recGBK := viewerTestRecord(t, filepath.Join(local, "novel_gbk.txt"), "gbk", "document", gbkBytes)
	recU16LE := viewerTestRecord(t, filepath.Join(local, "novel_u16le.txt"), "u16le", "document", utf16LEBytes)
	recU16BE := viewerTestRecord(t, filepath.Join(local, "novel_u16be.txt"), "u16be", "document", utf16BEBytes)
	recBin := viewerTestRecord(t, filepath.Join(local, "fake.txt"), "bin", "document", []byte{0x00, 0x01, 0x02, 0xff, 0x00, 0x89})
	if err := writeHistory(s.historyDir, []DownloadRecord{recGBK, recU16LE, recU16BE, recBin}); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		id   string
	}{
		{"GB18030/GBK", recGBK.ID},
		{"UTF-16 LE BOM", recU16LE.ID},
		{"UTF-16 BE BOM", recU16BE.ID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			view, err := s.OpenLocalView(tc.id)
			if err != nil {
				t.Fatalf("OpenLocalView(%s): %v", tc.name, err)
			}
			defer s.CloseLocalView(view.Token)
			got, err := s.ReadLocalDocument(view.Token)
			if err != nil {
				t.Fatalf("ReadLocalDocument(%s): %v", tc.name, err)
			}
			if !strings.Contains(got.HTML, "第一章 江湖救急") || !strings.Contains(got.HTML, "平行世界的诸位速来") {
				t.Fatalf("解码内容不匹配: %s", got.HTML)
			}
		})
	}

	binView, err := s.OpenLocalView(recBin.ID)
	if err != nil {
		t.Fatalf("OpenLocalView(bin): %v", err)
	}
	defer s.CloseLocalView(binView.Token)
	if _, err := s.ReadLocalDocument(binView.Token); err == nil {
		t.Fatal("含 NUL 字节的二进制伪装文本应被拒绝")
	}

	// 验证 TXT 小说自动章节/分卷目录识别（同时排除正文句子误判与单行普通文本误判）
	novel := strings.Join([]string{
		"楔子 平行世界",
		"故事从这里开始。",
		"",
		"第一卷 初入江湖",
		"第1章 江湖救急",
		"“第一章他就已经出发了。”",
		"第二章 诸位速来",
		"正文继续。",
		"番外 后日谈",
		"尾声正文。",
	}, "\n")
	gbkNovel, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte(novel))
	if err != nil {
		t.Fatal(err)
	}
	recNovel := viewerTestRecord(t, filepath.Join(local, "chapters_gbk.txt"), "novel", "document", gbkNovel)
	if err := writeHistory(s.historyDir, []DownloadRecord{recNovel}); err != nil {
		t.Fatal(err)
	}
	novelView, err := s.OpenLocalView(recNovel.ID)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := s.ReadLocalDocument(novelView.Token)
	if err != nil {
		t.Fatal(err)
	}
	wantTitles := []string{"楔子 平行世界", "第一卷 初入江湖", "第1章 江湖救急", "第二章 诸位速来", "番外 后日谈"}
	if len(doc.Sections) != len(wantTitles) {
		t.Fatalf("章节目录数量不符: got=%+v want=%v", doc.Sections, wantTitles)
	}
	for i, title := range wantTitles {
		if doc.Sections[i].Title != title {
			t.Fatalf("第 %d 项目录标题 = %q, want %q", i, doc.Sections[i].Title, title)
		}
	}
	if doc.Sections[1].Level != 1 || doc.Sections[2].Level != 2 {
		t.Fatalf("分卷与章节层级不符: %+v", doc.Sections)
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

func TestLocalViewerHEICTranscodesOnTheFlyWithoutModifyingSource(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("本地查看复用 Windows 路径校验")
	}
	origRender := renderHEIC
	defer func() { renderHEIC = origRender }()

	fakeJPEG := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01, 0xFF, 0xD9}
	calls := 0
	renderHEIC = func(_ context.Context, _ string, maxEdge int) ([]byte, error) {
		calls++
		if maxEdge != maxViewerHEICEdge {
			t.Fatalf("unexpected maxEdge: %d", maxEdge)
		}
		return fakeJPEG, nil
	}

	s := &DesktopService{historyDir: t.TempDir()}
	files := t.TempDir()
	origBytes := []byte("0000ftypheic-original-bytes")
	heicPath := filepath.Join(files, "photo_01.heic")
	heicRec := viewerTestRecord(t, heicPath, "xhs-heic-1", "image", origBytes)
	heicRec.SiteID = "xiaohongshu"
	heicRec.TaskID = "task-heic-mix"
	heicRec.SourceURL = "https://xhslink.cn/o/5c1xBSkztO5"
	heicRec.ResourceID = 1

	jpgRec := viewerTestRecord(t, filepath.Join(files, "photo_02.jpg"), "xhs-jpg-2", "image", []byte("jpg-data"))
	jpgRec.SiteID = "xiaohongshu"
	jpgRec.TaskID = "task-heic-mix"
	jpgRec.SourceURL = "https://xhslink.cn/o/5c1xBSkztO5"
	jpgRec.ResourceID = 2

	if err := writeHistory(s.historyDir, []DownloadRecord{heicRec, jpgRec}); err != nil {
		t.Fatal(err)
	}

	view, err := s.OpenLocalView(heicRec.ID)
	if err != nil {
		t.Fatalf("OpenLocalView(.heic) failed: %v", err)
	}
	if view.Kind != "image" || len(view.URLs) != 2 || view.Index != 0 {
		t.Fatalf("expected 2-item mixed HEIC+JPG image group, got %+v", view)
	}

	// 首次请求触发按需内存转码，返回 image/jpeg
	req1 := httptest.NewRequest("GET", viewerScheme+"://localhost/"+view.Token+"/0", nil)
	res1 := httptest.NewRecorder()
	s.serveLocalResource(res1, req1)
	if res1.Code != 200 || res1.Header().Get("Content-Type") != "image/jpeg" || !bytes.Equal(res1.Body.Bytes(), fakeJPEG) {
		t.Fatalf("first HEIC serve failed: code=%d ct=%q len=%d", res1.Code, res1.Header().Get("Content-Type"), res1.Body.Len())
	}

	// 二次请求命中会话缓存，不重复调用 FFmpeg
	req2 := httptest.NewRequest("GET", viewerScheme+"://localhost/"+view.Token+"/0", nil)
	res2 := httptest.NewRecorder()
	s.serveLocalResource(res2, req2)
	if res2.Code != 200 || calls != 1 {
		t.Fatalf("expected cached HEIC serve (calls=1), got code=%d calls=%d", res2.Code, calls)
	}

	// 原始磁盘 .heic 文件必须保持完全未修改
	gotDisk, err := os.ReadFile(heicPath)
	if err != nil || !bytes.Equal(gotDisk, origBytes) {
		t.Fatalf("original .heic file on disk was modified")
	}
}
