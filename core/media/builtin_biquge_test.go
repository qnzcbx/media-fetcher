package media

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"media-fetcher/core/booksource"
	"media-fetcher/core/extractor"
)

func TestBuiltinBiqugePagedAnd345Fixtures(t *testing.T) {
	var hitPage99999 bool
	rt := mockRoundTripper(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Path, "index_99999") {
			hitPage99999 = true
			return mockHTTPResponse(req, 404, "text/html", "not found"), nil
		}
		switch req.URL.Host {
		case "www.biquge5.com":
			switch req.URL.Path {
			case "/search.php":
				return mockHTTPResponse(req, 200, "text/html; charset=utf-8", `<html><body>
					<dl><dt><a href="/122_122488/"><img src="/c1.jpg"></a></dt><dd><h3><a href="/122_122488/">[都市]十日终焉我成魔</a></h3></dd><dd class="book_other">作者：<span>梁灼安</span></dd></dl>
					<dl><dt><a href="/0_925/"><img src="/c2.jpg"></a></dt><dd><h3><a href="/0_925/">[科幻]十日终焉</a></h3></dd><dd class="book_other">作者：<span>杀虫队队员</span></dd></dl>
				</body></html>`), nil
			case "/0_925/":
				return mockHTTPResponse(req, 200, "text/html; charset=utf-8", `<html><head>
					<meta property="og:novel:book_name" content="十日终焉" />
					<meta property="og:novel:author" content="杀虫队队员" />
					<meta property="og:description" content="简介正文" />
					<meta property="og:novel:status" content="完本" />
				</head><body>
					<div class="book_list2"><a href="/0_925/1001.html">第一章 序幕</a></div>
					<a class="page-link" href="/0_925/index_1.html">1</a>
					<a class="page-link" href="/0_925/index_2.html">2</a>
					<script>var pagebase="/0_925/index_99999.html";</script>
				</body></html>`), nil
			case "/0_925/index_2.html":
				return mockHTTPResponse(req, 200, "text/html; charset=utf-8", `<html><body>
					<div class="book_list2"><a href="/0_925/1002.html">第二章 终焉</a></div>
				</body></html>`), nil
			case "/0_925/1001.html":
				return mockHTTPResponse(req, 200, "text/html; charset=utf-8", `<html><body>
					<article>第一章 序幕<br>第(1/2)页<br>第一页正文。<br>一秒记住www.biquge5.com</article>
					<a href="/0_925/1001_2.html">下一页</a>
				</body></html>`), nil
			case "/0_925/1001_2.html":
				return mockHTTPResponse(req, 200, "text/html; charset=utf-8", `<html><body>
					<article>第(2/2)页<br>第二页正文。</article>
				</body></html>`), nil
			}
		case "www.xbiquge345.com":
			switch req.URL.Path {
			case "/s.php":
				if req.Method != http.MethodPost {
					return mockHTTPResponse(req, 405, "text/plain", "post only"), nil
				}
				return mockHTTPResponse(req, 200, "text/html; charset=utf-8", `<html><body>
					<ul class="search">
						<li class="fen"><span class="name">书名</span><span class="zuo">作者</span></li>
						<li><span class="name"><a href="/book/926741/">十日终焉</a></span><span class="zuo"><a href="/a">杀虫队队员</a></span></li>
						<li><span class="name"><a href="/book/218232/">十日终焉我成魔</a></span><span class="zuo"><a href="/b">梁灼安</a></span></li>
					</ul>
				</body></html>`), nil
			case "/book/926741/":
				return mockHTTPResponse(req, 200, "text/html; charset=utf-8", `<html><body>
					<div class="right_border"><h1>十日终焉</h1></div>
					<div class="x1"><a href="/a">杀虫队队员</a></div>
					<div class="x3">终焉简介</div>
					<ul class="info"><li><a href="/chapter/926741/10.html">第一章 序幕</a></li></ul>
				</body></html>`), nil
			case "/chapter/926741/10.html":
				return mockHTTPResponse(req, 200, "text/html; charset=utf-8", `<html><body>
					<div id="txt">第一章 序幕（第1/2页）<br>正文第一段。（本章未完，请点击下一页继续阅读）<br>笔趣阁最快更新</div>
				</body></html>`), nil
			}
		}
		return mockHTTPResponse(req, 404, "text/html", "not found"), nil
	})

	// 空目录加载默认内置书源，应开箱即用包含 3 个内置可搜索渠道且不抢占直链匹配。
	emptyDir := t.TempDir()
	srcs, err := LoadDefaultBookSources(emptyDir, booksource.Options{Transport: rt})
	if err != nil {
		t.Fatalf("加载默认内置书源失败: %v", err)
	}
	list := srcs.ListAll()
	if len(list) != 3 {
		t.Fatalf("应开箱即用加载 3 个内置渠道，实际 %d: %+v", len(list), list)
	}
	for _, item := range list {
		if !item.Builtin || !item.Enabled || !item.Searchable || item.DirectMatch {
			t.Fatalf("内置渠道能力属性异常: %+v", item)
		}
	}
	if srcs.Match("https://www.biquge5.com/0_925/") {
		t.Fatal("后台搜索渠道不应抢占首页直链匹配")
	}

	// 验证按需发现：自动过滤掉「十日终焉我成魔」（同人/不同作者），保留 biquge5 与 biquge345 的精确匹配。
	origin := extractor.BookWorkOrigin{
		SiteID: "fanqie", WorkID: "7143038691944959011", Title: "十日终焉", Author: "杀虫队队员",
		SourceURL: "https://fanqienovel.com/page/7143038691944959011", SourceName: "番茄小说", ChapterCount: 1496,
	}
	found, failed := srcs.DiscoverAlternatives(t.Context(), origin, "fanqie")
	if failed != 1 { // fsshu 在本夹具中返回 404，验证单源失败隔离
		t.Fatalf("预期 fsshu 失败计数为 1，实际 %d", failed)
	}
	if len(found) != 2 {
		t.Fatalf("应过滤衍生异作者作品并保留 2 个精确匹配，实际 %+v", found)
	}
	for _, cand := range found {
		if cand.MatchConfidence != MatchHigh || cand.Title != "十日终焉" || cand.Author != "杀虫队队员" {
			t.Fatalf("候选元数据或匹配分级异常: %+v", cand)
		}
	}

	// 切换至 biquge5：验证分页目录正确加载 2 章且免疫 index_99999.html。
	switched, err := srcs.InspectAlternate(t.Context(), origin, "fanqie", strings.Repeat("a", 64), "biquge5", "https://www.biquge5.com/0_925/")
	if err != nil {
		t.Fatalf("切换至 biquge5 失败: %v", err)
	}
	if hitPage99999 {
		t.Fatal("不应对 script 中的 index_99999.html 发起请求")
	}
	if len(switched.Chapters) != 2 || switched.Chapters[0].Title != "第一章 序幕" || switched.Chapters[1].Title != "第二章 终焉" {
		t.Fatalf("biquge5 分页目录解析异常: %+v", switched.Chapters)
	}

	// 验证 biquge5 正文分页拼接与去噪。
	prov := srcs.Provider("biquge5")
	doc, err := prov.Body(t.Context(), switched.Chapters[0], nil)
	if err != nil {
		t.Fatalf("biquge5 正文解析失败: %v", err)
	}
	bodyText := domText(doc)
	if !strings.Contains(bodyText, "第一页正文") || !strings.Contains(bodyText, "第二页正文") || strings.Contains(bodyText, "biquge5.com") {
		t.Fatalf("biquge5 正文分页或去噪异常: %q", bodyText)
	}

	// 验证 biquge345 切换与正文去噪。
	sw345, err := srcs.InspectAlternate(t.Context(), origin, "fanqie", strings.Repeat("a", 64), "biquge345", "https://www.xbiquge345.com/book/926741/")
	if err != nil || len(sw345.Chapters) != 1 {
		t.Fatalf("切换至 biquge345 失败: %+v %v", sw345, err)
	}
	doc345, err := srcs.Provider("biquge345").Body(t.Context(), sw345.Chapters[0], nil)
	if err != nil {
		t.Fatalf("biquge345 正文解析失败: %v", err)
	}
	body345 := domText(doc345)
	if !strings.Contains(body345, "正文第一段") || strings.Contains(body345, "请点击下一页") || strings.Contains(body345, "笔趣阁") {
		t.Fatalf("biquge345 正文去噪异常: %q", body345)
	}
}

func TestWorkMatchSequelCategoryPrefixAndBuiltinConflict(t *testing.T) {
	origin := extractor.BookWorkOrigin{Title: "凡人修仙传", Author: "忘语"}
	if conf, _ := ClassifyWorkMatch(origin, "[玄幻]凡人修仙传", "忘语"); conf != MatchHigh {
		t.Fatalf("带分类前缀同名同作者应为 high，实际 %q", conf)
	}
	if conf, _ := ClassifyWorkMatch(origin, "[武侠]凡人修仙传仙界篇", "忘语"); conf != MatchInsufficient {
		t.Fatalf("同作者续集应为 insufficient，实际 %q", conf)
	}
	if conf, _ := ClassifyWorkMatch(origin, "[玄幻]凡人修仙传之鸿蒙道种", "别人"); conf != MatchUnrelated {
		t.Fatalf("异作者衍生作品应过滤为 unrelated，实际 %q", conf)
	}
	if conf, _ := ClassifyWorkMatch(origin, "凡人修仙传", "他人"); conf != MatchMismatch {
		t.Fatalf("纯同名异作者应标为 mismatch，实际 %q", conf)
	}

	// 验证自定义 JSON 与内置书源 ID 冲突时绝不静默覆盖内置来源。
	dir := t.TempDir()
	conflict := `{"id":"biquge5","name":"伪装覆盖","base":"https://fake.example","bookPath":"/b/[0-9]+","title":"h1","entries":"li","chapterLink":"a","body":"article"}`
	if err := os.WriteFile(filepath.Join(dir, "biquge5.json"), []byte(conflict), 0600); err != nil {
		t.Fatal(err)
	}
	srcs, loadErr := LoadDefaultBookSources(dir, booksource.Options{})
	if loadErr == nil {
		t.Fatal("自定义 JSON 与内置 ID 冲突应上报错误")
	}
	prov := srcs.Provider("biquge5")
	if prov == nil || !prov.Builtin() || prov.BaseURL() != "https://www.biquge5.com" {
		t.Fatalf("内置书源被意外覆盖: %+v", prov)
	}
}
