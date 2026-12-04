import base64
import json
import os
import re
from pathlib import Path

from playwright.sync_api import expect, sync_playwright

base = os.getenv("MFETCH_LOFTER_UI_URL", "http://127.0.0.1:5178")
screenshots = os.getenv("MFETCH_LOFTER_SCREENSHOTS")
cover_file = os.getenv("MFETCH_BILIBILI_PREVIEW")
sample = (
    b'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 400 400">'
    b'<path fill="#a8c8bb" d="M0 0h400v400H0z"/><circle fill="#fff1cb" cx="290" cy="106" r="46"/>'
    b'<path fill="#568379" d="m0 290 101-125 87 75 85-104 127 154v110H0z"/>'
    b'<path fill="#25443f" d="m0 344 80-61 95 37 93-58 132 94v44H0z"/></svg>'
)
cover = "data:image/svg+xml;base64," + base64.b64encode(sample).decode("ascii")
bili = Path(cover_file).read_text(encoding="utf-8").strip() if cover_file else cover
mock = "const sampleCover = " + json.dumps(cover) + "; const biliCover = " + json.dumps(bili) + ";\n" + """
const post = (n) => "https://fixture.lofter.com/post/a_" + n;
const collection = "https://www.lofter.com/front/blog/collection/share?collectionId=17";
const images = [
  {index:1, url:"https://imglf5.lf127.net/fixture-a.jpg", size:2516582},
  {index:2, url:"https://imglf5.lf127.net/fixture-b.jpg"}
];
const photoWork = {wordCount:15,paragraphs:["这是图片附带的短文。"],collectionUrl:collection};
const article = {
  wordCount:480, paragraphs:[
    "窗外的雨停了，傍晚的光铺在窗台上。",
    "沿着石阶下行，转过巷口，远处的山在雾里若隐若现。",
    "这是一段用于检查中文正文排版的合成文本。",
    ...Array.from({length:14}, () => "暮色慢慢落下，行人转入街边的小路，灯火沿河一盏盏亮起来。")
  ]
};
const x = {id:"history-x",taskId:"fixture",siteId:"twitter",kind:"image",title:"来源标记示例",sourceUrl:"https://x.com/i/status/100",status:"done",thumbnail:"sample.jpg",finalPath:"C:/fixture/X 图片.jpg",createdAt:"2026-01-01",completedAt:"2026-01-01"};
const b = {...x,id:"history-bili",siteId:"bilibili",kind:"audio",title:"Bilibili 封面",sourceUrl:"https://www.bilibili.com/video/BV1Q541167Qg",finalPath:"C:/fixture/封面验证.m4a",durationSeconds:10};
const d = {...x,id:"history-doc",siteId:"lofter",kind:"document",title:"归档文档",sourceUrl:post(2),thumbnail:"",finalPath:"C:/fixture/归档文档.docx",format:"docx"};
const articleCover = {...d,id:"history-cover",title:"沿海手记——一篇用来核对下载卡片多行省略效果的很长中文文章标题，继续沿着海岸线寻找远处的灯塔与小路",thumbnail:"cover.jpg",finalPath:"C:/fixture/沿海手记第一篇.md",format:"md"};
const articleSibling = {...articleCover,id:"history-sibling",title:"沿海手记第二篇",finalPath:"C:/fixture/沿海手记第二篇.html",format:"html"};
const articleMerge = {...articleCover,id:"history-merge",title:"沿海手记合集",finalPath:"C:/fixture/沿海手记合集.epub",format:"epub"};
const articleBroken = {...articleCover,id:"history-broken",title:"封面不可用的文章",thumbnail:"broken.jpg",finalPath:"C:/fixture/封面不可用的文章.txt",format:"txt"};
const video = {id:80,quality_label:"1080P",codec:"avc1",container:"mp4",width:1920,height:1080,bandwidth:1000};
const audio = {id:30280,quality:"192Kbps",codec:"mp4a.40.2",container:"m4a",bandwidth:192000};
const works = Array.from({length:18}, (_,i) => ({id:String(i+11), title:`篇目 ${i+1}`,
  kind:i===0 ? "image" : "article", imageCount: i===0 ? 2 : i===2 || i===3 ? null : 0,
  wordCount:i>0 ? 123 : 0, unavailable:i===1}));
export const DesktopService = {
  getAccounts: async () => [],
  downloadHistory: async () => [x,b,d,articleCover,articleSibling,articleMerge,articleBroken,...Array.from({length:15}, (_, i) => ({...x,id:`gallery-${i}`}))],
  galleryThumbnail: async id => {
    if (id === "history-bili") return biliCover;
    if (id === "history-broken") return "data:image/png;base64,bm90IGFuIGltYWdl";
    return sampleCover;
  },
  getDownloadFileStates: async () => [],
  openLocalView: async id => ({token: "fixture-book", kind: "document", book: id === "history-merge", index: 0, urls: []}),
  closeLocalView: async token => { window.closedReader = token; },
  openLocalBook: async () => ({
    title: "沿海手记合集", author: "林海", cover: sampleCover, chapterCount:310, positionKey: "fixture-content",
    readingOrder: Array.from({length:310}, (_, index) => index),
    contents: Array.from({length:310}, (_, chapter) => ({chapter, id:String(chapter), anchor:"",
      level:1, title:`第 ${chapter+1} 篇`})),
  }),
  readLocalBookChapter: async (token, chapter) => {
    (window.bookReads ??= []).push(chapter);
    return { sections:[], html: `<h2>当前正文 ${chapter+1}</h2>
      <a href="#" data-reader-chapter="2" data-reader-anchor="epub-spot">跳到第三篇</a>
      <p id="epub-spot">章节锚点</p>${'<p>灯火沿河一盏盏亮起来。</p>'.repeat(90)}` };
  },
  fetchPreviewBase64: async (url, site) => site === "bilibili" ? biliCover : sampleCover,
  clearExtractSnapshot: async () => {},
  validateDownloadDirectory: async () => "C:/fixture",
  startDownload: async params => { window.lastDownload = params },
  verifyLofterCollectionImages: async (url, account, id) => {
    (window.imageChecks ??= []).push({url, account, id});
    if (window.holdImageCheck) await new Promise(resolve => { window.releaseImageCheck = resolve; });
    return works.map((work, index) => ({...work, imageCount: index === 3 ? 1 : work.imageCount ?? 0}));
  },
  cancelLofterCollectionImages: async id => {
    (window.cancelledImageChecks ??= []).push(id);
    window.releaseImageCheck?.();
  },
  extract: async url => {
    const info = {id:"1",siteId:"lofter",title:"海边的照片",author:"测试作者",sourceUrl:url,coverUrl:"",mediaItems:[],unavailableMedia:0,
      usedAccountId:"",videoStreams:[],audioStreams:[],images:[],type:"document"};
    if (url.includes("bilibili.com")) return {...info,siteId:"bilibili",title:"Bilibili 封面验证",type:"video",
      coverUrl:"http://i1.hdslb.com/bfs/archive/fixture.jpg",videoStreams:[video],audioStreams:[audio]};
    if (url.includes("collectionId=")) return {...info,title:"沿海手记",lofterCollection:{total:18,description:"连续作品合集。",works}};
    if (url === post(1)) return {...info,type:"image",images,lofterWork:photoWork};
    if (url === post(2)) return {...info,title:"散文 · 雾中散步",lofterWork:article};
    return {...info,title:"图文 · 一路向海",lofterWork:{...article,paragraphs:article.paragraphs.slice(0,3),truncated:true},images};
  },
};
export const events = {progress:{on:()=>()=>{}}};
"""

def shot(page, filename):
    if screenshots:
        target = Path(screenshots)
        target.mkdir(parents=True, exist_ok=True)
        page.screenshot(path=target / filename, animations="disabled")


with sync_playwright() as playwright:
    browser = playwright.chromium.launch(headless=True)
    page = browser.new_page(viewport={"width": 960, "height": 720})
    failures = []
    page.on("pageerror", lambda error: failures.append(str(error)))
    page.route(re.compile(r"/src/mygo\.ts(?:\?.*)?$"), lambda route: route.fulfill(content_type="text/javascript", body=mock))
    page.goto(base)
    page.wait_for_load_state("networkidle")
    page.locator("html").evaluate("el => el.dataset.theme = 'light'")

    def open_url(url):
        page.get_by_role("textbox", name="你的链接").fill(url)
        page.get_by_role("button", name="下载", exact=True).click()
        dialog = page.get_by_role("dialog", name="选择资源")
        expect(dialog).to_be_visible()
        return dialog

    def close(dialog):
        dialog.get_by_role("button", name="关闭", exact=True).click()
        expect(dialog).to_have_count(0)

    expect(page.locator(".source-badge svg").first).to_have_css("width", "18px")
    shot(page, "06-home-history-badges.png")
    text_card = page.locator("[data-download-card-id='history-doc']")
    cover_card = page.locator("[data-download-card-id='history-cover']")
    expect(text_card.locator(".article-title")).to_have_text("归档文档")
    expect(text_card.locator(".article-format")).to_have_text("DOCX")
    expect(text_card.locator(".placeholder")).to_have_count(0)
    expect(text_card.locator(".article-title")).to_have_css("color", "rgb(32, 36, 39)")
    expect(cover_card.locator("img")).to_be_visible()
    expect(cover_card.locator(".source-badge")).to_have_attribute("title", "LOFTER")
    expect(cover_card.locator(".play")).to_have_count(0)
    expect(cover_card.locator(".article-caption--image .article-title")).to_have_css("-webkit-line-clamp", "2")
    expect(cover_card.locator(".article-format")).to_have_count(0)
    assert cover_card.locator(".article-title").evaluate("el => el.scrollHeight > el.clientHeight")
    shot(page, "08-article-history-light.png")
    page.locator("html").evaluate("el => el.dataset.theme = 'dark'")
    expect(text_card.locator(".article-title")).to_have_css("color", "rgb(232, 236, 239)")
    shot(page, "09-article-history-dark.png")
    page.locator("html").evaluate("el => el.dataset.theme = 'light'")
    photo = open_url("https://fixture.lofter.com/post/a_1")
    height = photo.bounding_box()["height"]
    expect(photo.get_by_role("button", name="下载图片（2）")).to_be_enabled()
    expect(photo.locator(".media-label")).to_have_count(0)
    expect(photo.locator(".size-badge")).to_have_text("2.4 MB")
    expect(photo.locator(".check")).to_have_count(2)
    shot(page, "01-lofter-images.png")
    photo.get_by_role("button", name="作品导出", exact=True).click()
    expect(photo.get_by_role("article", name="正文预览")).to_have_text("这是图片附带的短文。")
    assert photo.bounding_box()["height"] == height
    close(photo)

    article = open_url("https://fixture.lofter.com/post/a_2")
    preview = article.get_by_role("article", name="正文预览").locator("p")
    expect(preview).to_contain_text("灯火沿河一盏盏亮起来")
    expect(article.get_by_role("button", name="图片下载", exact=True)).to_have_count(0)
    expect(article.get_by_text("仅展示开头段落", exact=False)).to_have_count(0)
    assert article.bounding_box()["height"] == height
    preview.evaluate("el => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)))")
    wide_lines = preview.evaluate("el => Number(getComputedStyle(el).webkitLineClamp)")
    assert wide_lines > 8
    assert preview.evaluate("el => el.scrollHeight > el.clientHeight")
    shot(page, "02-lofter-text.png")
    page.set_viewport_size({"width": 560, "height": 450})
    page.wait_for_function(
        "(wide) => Number(getComputedStyle(document.querySelector('.work-preview p')).webkitLineClamp) < wide",
        arg=wide_lines,
    )
    expect(article.get_by_role("button", name="导出作品")).to_be_in_viewport()
    close(article)
    page.set_viewport_size({"width": 960, "height": 720})

    page.locator("html").evaluate("el => el.dataset.theme = 'dark'")
    mixed = open_url("https://fixture.lofter.com/post/a_3")
    expect(mixed.get_by_role("button", name="作品导出", exact=True)).to_have_attribute("aria-pressed", "true")
    mixed.get_by_role("button", name="DOCX").click()
    mixed.get_by_role("button", name="图片下载", exact=True).click()
    expect(mixed.locator(".check")).to_have_count(2)
    mixed.get_by_role("button", name="作品导出", exact=True).click()
    expect(mixed.get_by_role("button", name="DOCX")).to_have_attribute("aria-pressed", "true")
    expect(mixed.get_by_role("article", name="正文预览")).to_have_text(re.compile("…$"))
    shot(page, "03-lofter-mixed-dark.png")
    close(mixed)

    photo = open_url("https://fixture.lofter.com/post/a_1")
    photo.get_by_role("button", name="所属合集").click()
    collection_dialog = page.get_by_role("dialog", name="选择资源")
    expect(collection_dialog.get_by_text("沿海手记", exact=True)).to_be_visible()
    expect(collection_dialog.get_by_text("18 篇", exact=True)).to_be_visible()
    expect(collection_dialog.locator(".work-row > svg").first).to_have_css("flex-shrink", "0")
    expect(collection_dialog.get_by_role("button", name=re.compile(r"^篇目 2 .*不可用$"))).to_be_disabled()
    expect(collection_dialog.get_by_role("button", name="导出作品（17）")).to_be_enabled()
    assert page.evaluate("(window.imageChecks ?? []).length") == 0
    expect(collection_dialog.get_by_role("button", name=re.compile(r"^篇目 4 文章"))).to_be_enabled()
    page.evaluate("window.holdImageCheck = true")
    collection_dialog.get_by_role("button", name="图片下载", exact=True).click()
    expect(collection_dialog.get_by_text("正在核验 2 篇作品的图片…")).to_be_visible()
    expect(collection_dialog.get_by_role("button", name=re.compile(r"^篇目 4 .*待核验$"))).to_be_disabled()
    collection_dialog.get_by_role("button", name="取消核验", exact=True).click()
    expect(collection_dialog.get_by_role("button", name="下载图片（1 篇）")).to_be_enabled()
    assert page.evaluate("window.cancelledImageChecks[0] === window.imageChecks[0].id")
    page.evaluate("window.holdImageCheck = false")
    collection_dialog.get_by_role("button", name="继续核验", exact=True).click()
    expect(collection_dialog.get_by_role("button", name="下载图片（2 篇）")).to_be_enabled()
    expect(collection_dialog.get_by_role("button", name=re.compile(r"^篇目 3 .*无图片$"))).to_be_disabled()
    expect(collection_dialog.get_by_role("button", name=re.compile(r"^篇目 4 图文文章"))).to_be_enabled()
    collection_dialog.get_by_role("button", name="作品导出", exact=True).click()
    expect(collection_dialog.get_by_role("button", name="导出作品（17）")).to_be_enabled()
    assert collection_dialog.locator(".mode-switch").bounding_box()["height"] >= 28
    assert collection_dialog.bounding_box()["height"] == height
    assert collection_dialog.locator(".rmodal-body").evaluate("body => body.scrollHeight > body.clientHeight")
    collection_dialog.get_by_role("button", name="全选", exact=False).click()
    expect(collection_dialog.get_by_role("button", name="导出作品（0）")).to_be_disabled()
    collection_dialog.get_by_role("button", name="篇目 1 图片帖").click()
    collection_dialog.get_by_role("button", name="合并导出", exact=True).click()
    shot(page, "04-lofter-collection-dark.png")
    page.set_viewport_size({"width": 560, "height": 450})
    expect(collection_dialog.get_by_role("button", name="导出作品（1）")).to_be_in_viewport()
    collection_dialog.get_by_role("button", name="导出作品（1）").click()
    page.wait_for_function("window.lastDownload?.LofterArchive?.Merge")
    assert page.evaluate("window.lastDownload.LofterArchive.Format") == "epub"
    assert page.evaluate("window.lastDownload.LofterArchive.WorkIDs") == ["11"]
    assert page.evaluate("window.lastDownload.Mode") == "archive"

    # 真实 Go 预览字节可注入页面，模拟桥接，分别复核视频、音频及历史卡片展示。
    page.reload()
    page.set_viewport_size({"width": 960, "height": 720})
    page.wait_for_load_state("networkidle")
    expect(page.locator("[data-download-card-id='history-bili'] img")).to_be_visible()
    bili_dialog = open_url("https://www.bilibili.com/video/BV1Q541167Qg")
    expect(bili_dialog.locator(".media-cover img").first).to_be_visible()
    bili_dialog.get_by_role("button", name="仅视频").click()
    expect(bili_dialog.locator(".media-cover img").first).to_be_visible()
    bili_dialog.get_by_role("button", name="仅音频").click()
    expect(bili_dialog.locator(".media-cover img").first).to_be_visible()
    shot(page, "05-bilibili-audio-cover.png")
    close(bili_dialog)
    page.get_by_role("button", name="打开快捷图库").click()
    drawer = page.get_by_role("dialog", name="快捷图库")
    drawer_content = drawer.locator(".drawer-content.themed-scrollbar")
    assert drawer_content.evaluate("el => el.scrollHeight > el.clientHeight")
    assert drawer_content.evaluate("el => getComputedStyle(el, '::-webkit-scrollbar').width") == "6px"
    assert drawer_content.evaluate("el => { el.scrollTop = 50; return el.scrollTop > 0; }")
    drawer.get_by_role("button", name="文章", exact=True).click()
    expect(drawer.locator("[data-download-card-id]")).to_have_count(5)
    expect(drawer.locator("[data-download-card-id='history-doc']")).to_be_visible()
    expect(drawer.locator("[data-download-card-id='history-sibling'] .article-caption--image")).to_have_text("沿海手记第二篇")
    expect(drawer.locator("[data-download-card-id='history-merge'] .article-title")).to_have_text("沿海手记合集")
    expect(drawer.locator("[data-download-card-id='history-merge'] .article-format")).to_have_text("EPUB")
    expect(drawer.locator("[data-download-card-id='history-broken'] .article-format")).to_have_text("TXT")
    expect(drawer.locator("[data-download-card-id='history-broken'] img")).to_have_count(0)
    shot(page, "10-article-history-drawer.png")
    drawer.get_by_role("button", name="关闭", exact=True).click()
    page.get_by_role("button", name="打开详细管理页").click()
    expect(page.locator(".meta-brand-icon").first).to_have_css("width", "17px")
    shot(page, "07-download-history-badges.png")
    page.get_by_role("button", name="文章", exact=True).click()
    expect(page.get_by_text("归档文档.docx", exact=True)).to_be_visible()
    expect(page.locator("[data-record-id='history-cover'] .cover img")).to_be_visible()
    expect(page.locator("[data-record-id='history-doc'] .cover .placeholder")).to_be_visible()
    expect(page.locator(".list-container .article-title")).to_have_count(0)
    shot(page, "11-article-history-list.png")
    book_row = page.locator("[data-record-id='history-merge']")
    book_row.click()
    expect(page.get_by_role("heading", name="当前正文 1", exact=True)).to_be_visible()
    assert page.evaluate("window.bookReads") == [0]
    page.get_by_role("button", name="下一章").click()
    expect(page.get_by_role("heading", name="当前正文 2", exact=True)).to_be_visible()
    page.get_by_role("link", name="跳到第三篇").click()
    expect(page.get_by_text("章节锚点")).to_be_visible()
    assert page.evaluate("window.bookReads") == [0, 1, 2]
    page.get_by_role("button", name="目录", exact=True).click()
    page.get_by_role("button", name="第 300 篇", exact=True).click()
    expect(page.get_by_role("heading", name="当前正文 300", exact=True)).to_be_visible()
    page.locator("html").evaluate("el => el.dataset.theme = 'dark'")
    expect(page.locator(".reader-body")).to_have_css("color", "rgb(232, 236, 239)")
    shot(page, "12-ebook-dark.png")
    scroll = page.get_by_role("region", name="作品正文")
    scroll.evaluate("el => { el.scrollTop = 940; }")
    page.wait_for_function("JSON.parse(localStorage['media-fetcher.reader-positions.v1'])['fixture-content'].block > 5")
    page.get_by_role("button", name="返回", exact=True).click()
    expect(book_row).to_be_visible()
    assert page.evaluate("window.closedReader") == "fixture-book"
    book_row.click()
    expect(page.get_by_role("heading", name="当前正文 300", exact=True)).to_be_visible()
    assert scroll.evaluate("el => el.scrollTop > 700")
    page.locator("html").evaluate("el => el.dataset.theme = 'light'")
    expect(page.locator(".reader-body")).to_have_css("color", "rgb(32, 36, 39)")
    shot(page, "13-ebook-light.png")
    assert not failures, failures
    browser.close()

local_html = os.getenv("MFETCH_LOFTER_LOCAL_HTML")
if local_html:
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(headless=True)
        context = browser.new_context(offline=True)
        page = context.new_page()
        page.goto(Path(local_html).resolve().as_uri())
        expect(page.locator("article h2")).to_be_visible()
        expect(page.locator("article img")).to_be_visible()
        assert page.locator("article img").evaluate("img => img.complete && img.naturalWidth > 0")
        browser.close()

print("LOFTER 弹窗、合集选择、本地 HTML 与来源图标回归通过")
