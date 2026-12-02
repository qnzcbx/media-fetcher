from playwright.sync_api import expect, sync_playwright

MOCK = """
const base = 'https://x.com/i/status/100';
const episodes = [200, 201].map((id, i) => ({id: String(id), title: `视频 ${i + 1}`, url: `${base}?mfetch_media=${id}`}));
export const DesktopService = {
  getAccounts: async () => [],
  downloadHistory: async () => [],
  getDownloadFileStates: async () => [],
  clearExtractSnapshot: async () => {},
  validateDownloadDirectory: async () => 'C:/test',
  startDownload: async (params) => { window.lastDownload = params; },
  extract: async (url, account) => {
    if (account) throw Error('X 只能匿名解析');
    const id = new URL(url).searchParams.get('mfetch_media');
    const gif = id === '201';
    const progressiveStreams = id ? [{id: 0, stream_key: `100:${id}:http-500`, codec: 'h264', quality_label: '720 × 1280', has_audio: !gif, animated: gif, size: 1024, width: 720, height: 1280}] : [];
    return {id: id ?? '100', title: '测试帖子', siteId: 'twitter', coverUrl: '', sourceUrl: url, usedAccountId: '', episodes, progressiveStreams, videoStreams: [], audioStreams: [], images: [], durationSeconds: 10};
  },
};
export const events = {progress: {on: () => () => {}}};
"""

with sync_playwright() as playwright:
    browser = playwright.chromium.launch()
    page = browser.new_page(viewport={"width": 960, "height": 680})
    page.route("**/src/mygo.ts", lambda route: route.fulfill(content_type="text/javascript", body=MOCK))
    page.goto("http://127.0.0.1:5178")
    x_brand = page.get_by_text("X", exact=True)
    x_icon = x_brand.locator("svg")
    for theme, color in [("light", "rgb(32, 36, 39)"), ("dark", "rgb(232, 236, 239)")]:
        page.locator("html").evaluate("(el, theme) => el.dataset.theme = theme", theme)
        page.mouse.move(0, 0)
        expect(x_brand).not_to_have_css("color", color)
        x_brand.hover()
        expect(x_brand).to_have_css("color", color)
        expect(x_icon).to_have_css("fill", color)
    page.get_by_role("textbox", name="你的链接").fill("https://x.com/i/status/100")
    page.get_by_role("button", name="下载", exact=True).click()
    picker = page.get_by_role("combobox", name="媒体")
    picker.click()
    second_media = page.get_by_role("option", name="视频 2")
    expect(second_media).to_be_visible()
    assert second_media.evaluate("""(item) => {
        const menu = item.closest('[data-reka-popper-content-wrapper]');
        const overlay = document.querySelector('.modal-overlay');
        return Number(getComputedStyle(menu).zIndex) > Number(getComputedStyle(overlay).zIndex);
    }""")
    second_media.click()
    expect(page.get_by_text("GIF 动图 · 无声 MP4", exact=False)).to_be_visible()
    expect(page.get_by_role("button", name="仅音频", exact=True)).to_be_disabled()
    picker.click()
    page.get_by_role("option", name="视频 1").click()
    expect(page.get_by_role("button", name="仅音频", exact=True)).to_be_enabled()
    page.get_by_role("button", name="仅音频", exact=True).click()
    page.get_by_role("button", name="原始", exact=True).click()
    page.get_by_role("button", name="下载原始音频", exact=True).click()
    page.wait_for_function("window.lastDownload !== undefined")
    request = page.evaluate("window.lastDownload")
    assert request["ProgressiveKey"] == "100:200:http-500"
    assert request["VideoID"] == request["AudioID"] == -1
    assert request["Mode"] == "audio" and request["AudioFormat"] == "original"
    browser.close()
    print("X 品牌悬浮、媒体选择、GIF 禁用音频及直连下载参数通过")
