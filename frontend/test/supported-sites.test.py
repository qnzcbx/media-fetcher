import os
import re

from playwright.sync_api import expect, sync_playwright

base = os.getenv("MFETCH_LOFTER_UI_URL", "http://127.0.0.1:5178")
mock = """
const book = {
  id: "sample", title: "测试电子书", author: "测试作者",
  sourceId: "sample", sourceName: "样本书源", sourceUrl: "https://books.example/story",
  revision: "rev", description: "作品简介",
  chapters: Array.from({length: 280}, (_, i) => ({id: "c" + (i + 1), title: "章节 " + (i + 1),
    locked: i === 2, volume: i < 100 ? "上卷" : "下卷"})),
};
export const DesktopService = {
  getAccounts: async () => [], downloadHistory: async () => [], getDownloadFileStates: async () => [],
  matchBookSource: async raw => raw === book.sourceUrl,
  extract: async () => ({id: book.id, title: book.title, author: book.author, type: "document",
    sourceUrl: book.sourceUrl, siteId: "booksource", bookSource: book, images: [],
    mediaItems: [], videoStreams: [], audioStreams: [], episodes: [], coverUrl: "", usedAccountId: ""}),
  clearExtractSnapshot: async () => {},
  validateDownloadDirectory: async () => "C:/fixture",
  startDownload: async p => { window.bookTask = p; },
};
export const events = {progress:{on:()=>()=>{}}};
"""

with sync_playwright() as p:
    browser = p.chromium.launch(headless=True)
    page = browser.new_page(viewport={"width": 1024, "height": 720})
    page.route(re.compile(r"/src/mygo\.ts(?:\?.*)?$"), lambda route: route.fulfill(content_type="text/javascript", body=mock))
    page.goto(base)
    page.wait_for_load_state("networkidle")

    sites = page.get_by_role("list", name="支持的平台")
    expect(sites.get_by_role("listitem")).to_have_count(7)
    expect(sites.locator(".site-badge svg")).to_have_count(7)
    x_site = sites.locator('[data-site="twitter"]')
    expect(x_site.locator(".site-badge")).to_have_css("background-color", "rgb(8, 10, 12)")
    expect(x_site.locator("svg")).to_have_css("color", "rgb(255, 255, 255)")
    x_site.hover()
    expect(x_site.locator(".site-badge")).to_have_css("background-color", "rgb(8, 10, 12)")
    expect(sites.locator('[data-site="instagram"] .site-badge')).to_have_css(
        "background-image", re.compile(r"radial-gradient")
    )
    for theme in ["light", "dark"]:
        page.locator("html").evaluate("(el, theme) => el.dataset.theme = theme", theme)
        page.mouse.move(0, 0)
        expect(x_site.locator(".site-symbol")).to_have_css(
            "background-color", "rgb(204, 236, 246)" if theme == "light" else "rgb(41, 71, 82)"
        )
        for count in [7, 10, 12]:
            sites.evaluate("""(el, count) => {
              while (el.children.length > count) el.lastElementChild.remove();
              while (el.children.length < count) el.append(el.children[0].cloneNode(true));
            }""", count)
            for width in [480, 720, 1024]:
                page.set_viewport_size({"width": width, "height": 720})
                assert sites.evaluate("""el => {
                  const card = el.children[0].getBoundingClientRect();
                  const icon = el.querySelector(".site-symbol").getBoundingClientRect();
                  const label = el.children[0].lastElementChild.getBoundingClientRect();
                  return icon.width === 44 && icon.height === 44 && icon.bottom < label.top &&
                    Math.abs(icon.left + 22 - (card.left + card.width/2)) < 1 &&
                    el.scrollWidth <= el.clientWidth;
                }""")
            page.set_viewport_size({"width": 480, "height": 720})
            assert sites.evaluate("el => new Set([...el.children].map(child => child.offsetTop)).size > 1")

    page.get_by_role("textbox", name="你的链接").fill("https://books.example/story")
    page.get_by_role("button", name="下载", exact=True).click()
    dialog = page.get_by_role("dialog", name="选择资源")
    expect(dialog.get_by_role("heading", name="测试电子书")).to_be_visible()
    expect(dialog.get_by_role("checkbox").nth(2)).to_be_disabled()
    expect(dialog.get_by_role("checkbox")).to_have_count(80)
    dialog.get_by_role("button", name="下一页").click()
    expect(dialog.get_by_text("81. 章节 81", exact=True)).to_be_visible()
    dialog.get_by_role("textbox", name="章节区间").fill("2-4")
    dialog.get_by_role("button", name="应用").click()
    dialog.get_by_role("button", name="下载（2 / 280 章）").click()
    page.wait_for_function("Boolean(window.bookTask)")
    assert page.evaluate("window.bookTask.BookArchive.ChapterIDs") == ["c2", "c4"]
    assert page.evaluate("window.bookTask.BookArchive.Format") == "epub"
    browser.close()
print("首页 7 / 10 / 12 平台、明暗主题及本地书源选章通过")
