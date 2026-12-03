import os
from pathlib import Path

from playwright.sync_api import expect, sync_playwright

MOCK = """
const base = 'https://x.com/i/status/100';
const cover = 'data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7';
const blueskyCover = 'https://video.bsky.app/watch/did%3Aplc%3Az72i7hdynmk6r22z27h6tvur/bafkreiew3laj2to7km3kli6g5dmb7xbqygqa7otzirszqvnousjallw6eq/thumbnail.jpg';
const variant = (id, quality, width, height, size, size_estimate) =>
  ({id: 0, stream_key: `100:${id}:${quality}`, codec: 'h264', container: 'mp4', quality_label: quality, width, height, size, size_estimate});
const item = (id, index, streams, type = 'video') =>
  ({id, index, postId: '100', type, title: `媒体 ${index}`, coverUrl: '', durationSeconds: 12, sourceUrl: base, progressiveStreams: streams});
const first = item('200', 1, [variant('200', '1080p60', 1920, 1080, 100 * 1048576), variant('200', '360p', 640, 360, 1024)]);
const second = item('201', 2, [variant('201', '720p', 720, 1280, undefined, 20 * 1048576), variant('201', '270p', 270, 480)]);
const gif = item('202', 3, [variant('202', '270p', 480, 270, 128)], 'animated');
const standaloneGif = {...gif, index: 1, progressiveStreams: [
  {...variant('202', '720p60', 1280, 720, 1024), frame_rate: '60', bandwidth: 500, container: 'mp4'},
  {...variant('202', '720p30', 1280, 720, 1024), frame_rate: '30', bandwidth: 900, container: 'mp4'},
  {...gif.progressiveStreams[0], container: 'mp4'},
]};
export const DesktopService = {
  getAccounts: async () => [],
  downloadHistory: async () => window.fixtureHistory ?? [],
  fetchPreviewBase64: async () => {
    if (window.holdPreview) return new Promise((resolve, reject) => {
      window.finishPreview = (ok) => ok ? resolve(cover) : reject(Error('图片不可用'));
    });
    return cover;
  },
  galleryThumbnail: async (id) => {
    (window.thumbnailRequests ??= []).push(id);
    return cover;
  },
  getDownloadFileStates: async () => [],
  clearExtractSnapshot: async () => {},
  validateDownloadDirectory: async () => 'C:/test',
  startDownload: async (params) => {
    (window.downloadRequests ??= []).push(params);
    window.lastDownload = params;
    if (window.rejectDownload) throw Error('下载位置不可用，请重试');
    if (window.holdDownload) await new Promise(resolve => { window.acceptDownload = resolve; });
  },
  extract: async (url, account) => {
    if (account) throw Error('X 只能匿名解析');
    const host = new URL(url).hostname;
    if (host === 'www.instagram.com') {
      const postId = 'C_dm5PsPFwc';
      const common = {postId, sourceUrl: url, coverUrl: blueskyCover};
      const video = (width, height, estimate, key) =>
        ({id: height, width, height, size_estimate: estimate, stream_key: key, quality_label: width + 'P', container: 'mp4', codec: 'h264'});
      return {siteId: 'instagram', id: postId, coverUrl: blueskyCover, title: 'Instagram 混合轮播', sourceUrl: url,
        usedAccountId: '', unavailableMedia: 0, videoStreams: [], audioStreams: [], images: [],
        mediaItems: [
          ...['C_dm5IFvDlR', 'C_dm5IOvfHp'].map((id, i) => ({...common, id, index: i+1,
            title: '图片 ' + (i+1), type: 'image', durationSeconds: 0, progressiveStreams: [
              {id: i, stream_key: 'image:1440x1800:jpg', quality_label: '完整图片', width:1440, height:1800, container:'jpg', size:2048},
            ]})),
          {...common, id:'C_dm0B_v8rR', index:3, title:'视频 3', type:'video', durationSeconds:25,
            progressiveStreams:[video(720,900,4194304,'dash:high:audio'), video(360,450,1048576,'dash:low:audio')]},
        ]};
    }
    if (host === 'bsky.app') {
      const postId = 'at://did:plc:z72i7hdynmk6r22z27h6tvur/app.bsky.feed.post/realkey';
      const image = (index) => ({
        id: 'photo-' + index, index, postId, type: 'image', title: '图 ' + index, coverUrl: 'https://cdn.bsky.app/img/test/' + index,
        durationSeconds: 0, sourceUrl: url, progressiveStreams: [
          {id: index, stream_key: 'blob-' + index, quality_label: '原始规格', container: 'png', size: index * 1024, width: 480, height: 360},
        ],
      });
      const mediaItems = url.endsWith('/3myi3k45jh22z') ? [{...first, postId, sourceUrl: url, coverUrl: blueskyCover,
        progressiveStreams: [first.progressiveStreams[0]]}] :
        url.endsWith('/single') ? [image(1)] : [image(1), image(2), image(3)];
      return {siteId: 'bluesky', id: postId, title: '公开帖子', coverUrl: '', sourceUrl: url, usedAccountId: '',
        mediaItems, unavailableMedia: 0, videoStreams: [], audioStreams: [], images: []};
    }
    if (host === 'www.bilibili.com' || host === 'www.youtube.com') {
      const video = (id, label, size, codec = 'avc1') => ({id, codec, quality_label: label,
        width: 1920, height: 1080, bandwidth: 1000, size: size * 1048576, container: 'mp4'});
      const audio = (id, rate, size) => ({id, codec: 'mp4a.40.2', container: 'm4a',
        quality: `${rate}Kbps`, bandwidth: rate * 1000, size: size * 1048576});
      const youtube = host === 'www.youtube.com';
      return {siteId: youtube ? 'youtube' : 'bilibili', title: '多画质样本', coverUrl: '', sourceUrl: url, usedAccountId: '',
        videoStreams: youtube ? ['4K', '1440P', '1080P', '720P', '480P', '360P', '240P'].map((label, i) =>
          ({...video(120 - i, label, 70 - i * 10), ...(i === 0 ? {width: 3840, height: 2160} : {})}))
          : [video(80, '1080P', 14), video(80, '1080P', 10, 'hev1'), video(64, '720P', 0)],
        audioStreams: [audio(30280, 192, 2), audio(30232, 96, 1)], images: []};
    }
    const path = new URL(url).pathname;
    const mediaItems = path.endsWith('/video/2') ? [second] : path.endsWith('/101') ? [standaloneGif] : path.endsWith('/102') ? [first] : [first, second, {...gif, type: 'video'}];
    const unavailableMedia = path.endsWith('/102') ? 1 : 0;
    return {id: '100', title: '测试帖子', siteId: 'twitter', coverUrl: '', sourceUrl: url, usedAccountId: '', mediaItems, unavailableMedia, videoStreams: [], audioStreams: [], images: []};
  },
};
export const events = {progress: {on: () => () => {}}};
"""

real_cover = os.getenv("MFETCH_REAL_COVER")
if real_cover:
    MOCK = MOCK.replace(
        "data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7",
        Path(real_cover).read_text(encoding="utf-8").strip(),
    )

with sync_playwright() as playwright:
    browser = playwright.chromium.launch()
    page = browser.new_page(viewport={"width": 960, "height": 680})
    page.route("**/src/mygo.ts", lambda route: route.fulfill(content_type="text/javascript", body=MOCK))
    page.goto("http://127.0.0.1:5178")
    page.wait_for_load_state("networkidle")
    screenshots = os.getenv("MFETCH_PICKER_SCREENSHOTS")
    x_brand = page.get_by_text("X", exact=True)
    x_icon = x_brand.locator("svg")
    for theme, color in [("light", "rgb(32, 36, 39)"), ("dark", "rgb(232, 236, 239)")]:
        page.locator("html").evaluate("(el, theme) => el.dataset.theme = theme", theme)
        page.mouse.move(0, 0)
        expect(x_brand).not_to_have_css("color", color)
        x_brand.hover()
        expect(x_brand).to_have_css("color", color)
        expect(x_icon).to_have_css("fill", color)

    def screenshot(name):
        if screenshots:
            page.screenshot(path=Path(screenshots) / name)

    def open_link(url):
        page.get_by_role("textbox", name="你的链接").fill(url)
        page.get_by_role("button", name="下载", exact=True).click()
        return page.get_by_role("dialog", name="选择资源")

    def open_post(path):
        return open_link("https://x.com/i/status/" + path)

    page.locator("html").evaluate("el => el.dataset.theme = 'light'")
    legacy = open_link("https://www.bilibili.com/video/BV1uYWq6UEFb/")
    expect(legacy.get_by_role("button", name="完整视频")).to_be_visible()
    expect(legacy.locator(".size-badge")).to_have_text(["约 16 MB"])
    screenshot("01-bilibili.png")
    legacy.get_by_role("button", name="高级设置", exact=False).click()
    page.get_by_role("button", name="HEVC", exact=True).click()
    expect(legacy.locator(".size-badge")).to_have_text(["约 12 MB"])
    page.get_by_role("combobox", name="音质").click()
    page.get_by_role("option", name="96Kbps").click()
    expect(legacy.locator(".size-badge")).to_have_text(["约 11 MB"])
    page.get_by_role("button", name="关闭高级设置").click()
    legacy.get_by_role("button", name="仅视频").click()
    expect(legacy.locator(".size-badge")).to_have_text(["10 MB"])
    legacy.get_by_role("button", name="仅音频").click()
    legacy.get_by_role("button", name="M4A", exact=True).click()
    expect(legacy.locator(".size-badge")).to_have_text(["2 MB", "1 MB"])
    legacy.get_by_role("button", name="MP3", exact=True).click()
    expect(legacy.locator(".size-badge")).to_have_count(0)
    legacy.get_by_role("button", name="关闭").click()

    youtube = open_link("https://www.youtube.com/watch?v=jNQXAC9IVRw")
    expect(youtube.get_by_role("button", name="4K", exact=True)).to_be_visible()
    scroll = youtube.locator(".resource-content.themed-scrollbar")
    assert scroll.evaluate("el => el.scrollHeight > el.clientHeight")
    screenshot("02-youtube.png")
    youtube.get_by_role("button", name="关闭").click()

    single = open_post("102")
    highest = single.get_by_role("button", name="1080P60", exact=True)
    expect(highest).to_have_attribute("aria-pressed", "true")
    expect(highest).to_have_attribute("title", "1920 × 1080")
    expect(single.get_by_text("1920 × 1080", exact=True)).to_have_count(0)
    expect(single.get_by_text("100 MB", exact=True)).to_be_visible()
    expect(single.get_by_text("有 1 项资源暂不可用")).to_be_visible()
    expect(single.get_by_role("button", name="仅音频", exact=True)).to_have_count(0)
    expect(single.get_by_role("button", name="下载视频")).to_be_enabled()
    footer_height = single.locator(".media-label").first.bounding_box()["height"]
    screenshot("03-x-single.png")
    single_height = single.bounding_box()["height"]
    single.get_by_role("button", name="关闭").click()
    assert page.evaluate("(window.downloadRequests ?? []).length") == 0

    page.evaluate("window.rejectDownload = true")
    animated = open_post("101")
    expect(animated.get_by_text("GIF 动图 · MP4")).to_be_visible()
    expect(animated.locator(".duration-badge").first).to_have_text("00:12")
    expect(animated.get_by_role("alert")).to_contain_text("下载位置不可用，请重试")
    expect(animated.get_by_role("button", name="下载动图")).to_be_enabled()
    expect(animated.get_by_role("combobox")).to_have_count(0)
    expect(page.locator("[data-download-card-id]")).to_have_count(0)
    screenshot("04-x-gif.png")
    animated.get_by_role("button", name="关闭").click()
    page.evaluate("window.rejectDownload = false")

    indexed = open_post("100/video/2")
    expect(indexed.get_by_role("button", name="720P", exact=True)).to_have_attribute("title", "720 × 1280")
    expect(indexed.get_by_text("约 20 MB", exact=True)).to_be_visible()
    indexed.get_by_role("button", name="关闭").click()

    batch = open_post("100")
    expect(batch.get_by_role("button", name="下载所选资源（3）")).to_be_enabled()
    assert page.evaluate("window.downloadRequests.length") == 1
    assert abs(batch.bounding_box()["height"] - single_height) < 1
    expect(batch.get_by_role("combobox")).to_have_count(2)
    assert abs(batch.locator(".media-label").first.bounding_box()["height"] - footer_height) < 1
    expect(batch.get_by_text("视频 1", exact=True)).to_have_count(0)
    expect(batch.locator(".duration-badge")).to_have_count(3)
    page.locator("html").evaluate("el => el.dataset.theme = 'dark'")
    screenshot("05-x-batch-dark.png")
    page.set_viewport_size({"width": 415, "height": 470})
    body = batch.locator(".rmodal-body")
    assert body.evaluate("el => el.scrollHeight > el.clientHeight")
    footer = batch.get_by_role("button", name="下载所选资源（3）")
    before_scroll = footer.bounding_box()["y"]
    body.evaluate("el => el.scrollTop = el.scrollHeight")
    assert abs(footer.bounding_box()["y"] - before_scroll) < 1
    page.set_viewport_size({"width": 960, "height": 680})
    all_items = batch.get_by_role("checkbox", name="全选")
    expect(all_items).to_be_checked()
    all_items.click()
    expect(all_items).not_to_be_checked()
    expect(batch.get_by_role("button", name="下载所选资源（0）")).to_be_disabled()
    all_items.click()
    batch.get_by_role("combobox", name="视频 1画质").click()
    expect(page.get_by_role("option")).to_have_text(["1080P60", "360P"])
    screenshot("06-x-quality-menu.png")
    page.get_by_role("option", name="360P").click()
    expect(all_items).to_be_checked()
    expect(batch.get_by_role("combobox", name="视频 2画质")).to_have_text("720P")
    batch.get_by_role("combobox", name="视频 2画质").click()
    page.get_by_role("option", name="270P").click()
    expect(batch.locator(".size-badge")).to_have_text(["1 KB", "128 B"])
    expect(batch.get_by_text("已选 3 项 · 1.1 KB（合计不完整）")).to_be_visible()
    batch.get_by_role("button", name="视频 3", exact=True).click()
    expect(all_items).to_have_attribute("aria-checked", "mixed")
    batch.get_by_role("button", name="下载所选资源（2）").click()
    page.wait_for_function("window.downloadRequests.length === 2")
    request = page.evaluate("window.lastDownload")
    assert request["TwitterMedia"] == [
        {"PostID": "100", "MediaID": "200", "StreamKey": "100:200:360p"},
        {"PostID": "100", "MediaID": "201", "StreamKey": "100:201:270p"},
    ]
    assert request["VideoID"] == request["AudioID"] == -1
    assert request["Mode"] == "complete" and request["AudioFormat"] == ""

    busy_gif = open_post("101")
    expect(busy_gif.get_by_role("button", name="下载动图")).to_be_disabled()
    assert page.evaluate("window.downloadRequests.length") == 2

    page.reload()
    page.wait_for_load_state("networkidle")
    page.evaluate("""
        window.holdDownload = true;
        const observer = new MutationObserver(() => {
          if (document.querySelector('[role="dialog"]')) window.pickerAppeared = true;
        });
        observer.observe(document.body, { childList: true, subtree: true });
    """)
    shortcut = open_post("101")
    page.wait_for_function("typeof window.acceptDownload === 'function'")
    expect(shortcut).to_have_count(0)
    expect(page.locator("[data-download-card-id]")).to_have_count(0)
    request = page.evaluate("window.lastDownload")
    assert request["TwitterMedia"] == [
        {"PostID": "100", "MediaID": "202", "StreamKey": "100:202:720p60"},
    ]
    assert request["Mode"] == "complete"
    page.evaluate("window.acceptDownload()")
    expect(page.locator(f'[data-download-card-id="{request["TaskID"]}-202"]')).to_be_visible()
    assert page.evaluate("window.downloadRequests.length === 1 && !window.pickerAppeared")

    page.reload()
    page.wait_for_load_state("networkidle")
    single_image = open_link("https://bsky.app/profile/bsky.app/post/single")
    expect(single_image.get_by_role("button", name="下载图片")).to_be_enabled()
    expect(single_image.get_by_text("PNG · 480 × 360")).to_be_visible()
    expect(single_image.locator(".media-cover img")).to_be_visible()
    single_image.get_by_role("button", name="关闭").click()
    failed_urls = []
    page.on("request", lambda req: failed_urls.append(req.url) if req.url.endswith("/error") else None)
    page.evaluate("window.holdPreview = true")
    video = open_link("https://bsky.app/profile/bsky.app/post/3myi3k45jh22z")
    expect(video.get_by_role("button", name="下载视频")).to_be_enabled()
    expect(video.locator(".duration-badge")).to_have_text("00:12")
    expect(video.get_by_role("combobox")).to_have_count(0)
    expect(video.get_by_role("button", name="仅音频")).to_have_count(0)
    expect(video.locator(".cover-placeholder")).to_have_text("加载中...")
    page.wait_for_function("typeof window.finishPreview === 'function'")
    page.evaluate("window.finishPreview(false)")
    expect(video.locator(".cover-placeholder")).to_have_text("暂无封面")
    expect(video.locator(".media-cover img")).to_have_count(0)
    assert not failed_urls
    video.get_by_role("button", name="关闭").click()
    page.evaluate("window.holdPreview = false")
    video = open_link("https://bsky.app/profile/bsky.app/post/3myi3k45jh22z")
    expect(video.locator(".media-cover img")).to_be_visible()
    video.locator(".media-cover img").evaluate("(img) => img.decode()")
    video.get_by_role("button", name="关闭").click()
    bluesky = open_link("https://bsky.app/profile/bsky.app/post/many?ref=share")
    expect(bluesky.locator(".size-badge")).to_have_text(["1 KB", "2 KB", "3 KB"])
    select_all = bluesky.get_by_role("checkbox", name="全选")
    expect(select_all).to_be_checked()
    select_all.click()
    expect(bluesky.get_by_role("button", name="下载所选资源（0）")).to_be_disabled()
    select_all.click()
    bluesky.get_by_role("button", name="图片 2", exact=True).click()
    bluesky.get_by_role("button", name="下载所选资源（2）").click()
    page.wait_for_function("window.downloadRequests?.length === 1")
    request = page.evaluate("window.lastDownload")
    assert request["TwitterMedia"] == [] and request["SelectedImage"] == []
    assert [item["MediaID"] for item in request["MediaSelections"]] == ["photo-1", "photo-3"]
    assert [item["StreamKey"] for item in request["MediaSelections"]] == ["blob-1", "blob-3"]
    expect(page.locator("[data-download-card-id]")).to_have_count(2)

    page.reload()
    page.wait_for_load_state("networkidle")
    page.evaluate("window.holdPreview = true")
    early = open_link("https://bsky.app/profile/bsky.app/post/3myi3k45jh22z")
    expect(early.locator(".cover-placeholder")).to_have_text("加载中...")
    early.get_by_role("button", name="下载视频").click()
    page.wait_for_function("window.downloadRequests?.length === 1")
    early_request = page.evaluate("window.lastDownload")
    assert early_request["CoverPreview"] == "" and early_request["PreviewURLs"][0].endswith("/thumbnail.jpg")

    page.reload()
    page.wait_for_load_state("networkidle")
    instagram = open_link("https://www.instagram.com/p/C_dm5PsPFwc/?igsh=test")
    expect(instagram.get_by_role("checkbox", name="全选")).to_be_checked()
    assert instagram.locator(".card-select").evaluate_all("(buttons) => buttons.map(b => b.getAttribute('aria-label'))") == ["图片 1", "图片 2", "视频 3"]
    expect(instagram.locator(".size-badge")).to_have_text(["2 KB", "2 KB", "约 4 MB"])
    expect(instagram.get_by_role("combobox", name="视频 3画质")).to_have_text("720P")
    expect(instagram.get_by_role("combobox")).to_have_count(1)
    expect(instagram.get_by_role("button", name="仅音频")).to_have_count(0)
    instagram.get_by_role("button", name="图片 2", exact=True).click()
    instagram.get_by_role("button", name="下载所选资源（2）").click()
    page.wait_for_function("window.downloadRequests?.length === 1")
    request = page.evaluate("window.lastDownload")
    assert request["MediaSelections"] == [
        {"PostID": "C_dm5PsPFwc", "MediaID": "C_dm5IFvDlR", "StreamKey": "image:1440x1800:jpg"},
        {"PostID": "C_dm5PsPFwc", "MediaID": "C_dm0B_v8rR", "StreamKey": "dash:high:audio"},
    ]
    expect(page.locator("[data-download-card-id]")).to_have_count(2)

    page.add_init_script("""
        window.fixtureHistory = Array.from({length: 5}, (_, i) => ({
          id: 'video-history-' + i, taskId: 'history', title: '历史视频 ' + i, kind: 'video',
          thumbnail: '', status: 'done', siteId: 'bluesky', sourceUrl: '',
          finalPath: 'C:/test/video' + i + '.mp4', createdAt: '2026-10-23T01:00:00Z',
          completedAt: '2026-10-23T01:02:00Z', resourceId: 0, codec: 'h264',
        }));
    """)
    page.reload()
    page.wait_for_load_state("networkidle")
    for i in range(4):
        expect(page.locator(f'[data-download-card-id="video-history-{i}"] img')).to_be_visible()
    assert set(page.evaluate("window.thumbnailRequests")) == {f"video-history-{i}" for i in range(4)}
    page.get_by_role("button", name="打开详细管理页").click()
    expect(page.locator(".thumbnail-wrapper img").first).to_be_visible()
    browser.close()
    print("Instagram 混合轮播、Bluesky 封面与 X 快捷下载通过")
