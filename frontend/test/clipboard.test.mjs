import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { createServer } from "vite";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(__dirname, "..");

const vite = await createServer({ root: "frontend", server: { middlewareMode: true, ws: false } });
try {
  const { cleanSupportedURL, extractSupportedURL, extractSingleSupportedURL, extractQuarkPasscode, extractCloudPasscode, getSiteIdFromURL, isAutoDetectableMediaURL, normalizeShareText } =
    await vite.ssrLoadModule("/src/utils/url.ts");
  const {
    readClipboardText,
    fingerprintClipboardText,
    createSmartClipboardController,
  } = await vite.ssrLoadModule("/src/utils/clipboard.ts");

  // 1. 单链接提取、分享文案清洗与多链接拒绝
  assert.equal(
    cleanSupportedURL("https://www.bilibili.com/video/BV1xx411c7mD/?spm_id_from=333.1007&p=2#reply"),
    "https://www.bilibili.com/video/BV1xx411c7mD/?p=2",
  );
  assert.equal(
    cleanSupportedURL("https://www.youtube.com/watch?v=jNQXAC9IVRw&list=PL123&si=track"),
    "https://www.youtube.com/watch?v=jNQXAC9IVRw",
  );
  assert.equal(
    cleanSupportedURL("https://youtu.be/jNQXAC9IVRw?si=track123"),
    "https://youtu.be/jNQXAC9IVRw",
  );
  assert.equal(
    cleanSupportedURL("https://demo.lofter.com/post/1234_5678?act=share"),
    "https://demo.lofter.com/post/1234_5678",
  );

  // 单个分享文案允许提取并清洗
  const biliShare = "【我让8个ai比谁能写出bug最多的代码！】\nhttps://b23.tv/1hlGyY3?p=2&from=app、打开哔哩哔哩";
  assert.equal(extractSingleSupportedURL(biliShare), "https://b23.tv/1hlGyY3?p=2");
  assert.equal(extractSupportedURL(biliShare), "https://b23.tv/1hlGyY3?p=2");
  assert.equal(extractSupportedURL(normalizeShareText("标题\nhttps://b23.tv/1hlGyY3\n打开 App")), "https://b23.tv/1hlGyY3");
  assert.equal(extractSingleSupportedURL("https://b23.tv/1hlGyY3、https://b23.tv/Xa00001"), "");
  assert.equal(isAutoDetectableMediaURL("https://b23.tv.example/1hlGyY3"), false);
  assert.equal(isAutoDetectableMediaURL("https://b23.tv:444/1hlGyY3"), false);
  assert.equal(isAutoDetectableMediaURL("https://b23.tv/1hlGyY3/extra"), false);
  assert.equal(extractSingleSupportedURL("小红书笔记\nhttp://xhslink.com/a/7N4GytOVgen5、打开小红书"), "https://xhslink.com/a/7N4GytOVgen5");
  assert.equal(extractCloudPasscode("链接：https://pan.baidu.com/s/1AbCdEfGh、提取码Ab12", "baidu"), "Ab12");
  assert.equal(extractCloudPasscode("https://pan.baidu.com/s/1AbCdEfGh、https://pan.baidu.com/s/1HgFeDcBa?pwd=Ab12", "baidu"), "");
  const mobileShares = JSON.parse(readFileSync(path.join(root, "../test/share-links.json"), "utf8"));
  for (const [site, raw] of Object.entries(mobileShares)) {
    const share = `【移动端分享】\nhttps://example.org/help、${raw}、打开 App 查看`;
    assert.equal(getSiteIdFromURL(extractSupportedURL(share)), site, share);
    assert.equal(getSiteIdFromURL(extractSingleSupportedURL(share)), site, share);
  }
  assert.equal(
    extractSingleSupportedURL("【推荐视频】快来看 https://www.bilibili.com/video/BV1xx411c7mD/?spm_id_from=333！超精彩"),
    "https://www.bilibili.com/video/BV1xx411c7mD/",
  );
  assert.equal(
    extractSingleSupportedURL("分享一条 Shorts https://www.youtube.com/shorts/ljj8nhLYt6A?feature=share 给你"),
    "https://www.youtube.com/shorts/ljj8nhLYt6A",
  );
  assert.equal(
    extractSingleSupportedURL("LOFTER 图集 https://demo.lofter.com/post/1234_5678?from=app"),
    "https://demo.lofter.com/post/1234_5678",
  );
  assert.equal(
    extractSingleSupportedURL("X 分享 https://twitter.com/user/status/1600649710662213632/video/2?s=20#share！"),
    "https://twitter.com/user/status/1600649710662213632/video/2",
  );
  assert.equal(
    extractSingleSupportedURL("X 图片 https://x.com/user/status/1600649710662213632/photo/1?t=abc"),
    "https://x.com/user/status/1600649710662213632/photo/1",
  );
  assert.equal(
    extractSingleSupportedURL("https://mobile.x.com/i/status/1600649710662213632?s=46"),
    "https://mobile.x.com/i/status/1600649710662213632",
  );
  assert.equal(isAutoDetectableMediaURL("https://x.com/i/web/status/1600649710662213632"), true);
  assert.equal(isAutoDetectableMediaURL("https://x.com/i/article/2013035974616387584"), true);
  const blueskyPost = "https://bsky.app/profile/did:plc:z72i7hdynmk6r22z27h6tvur/post/3l3vgf77uco2g";
  assert.equal(extractSingleSupportedURL("转发 https://instagram.com/reel/Chunk8-jurw/?igsh=share#test"), "https://www.instagram.com/reel/Chunk8-jurw/");
  assert.equal(isAutoDetectableMediaURL("https://www.instagram.com/tv/BkQjCfsBIzi/"), true);
  assert.equal(isAutoDetectableMediaURL("https://www.instagram.com/instagram/"), false);
  assert.equal(isAutoDetectableMediaURL("https://instagram.com.example/p/C_dm5PsPFwc/"), false);
  assert.equal(extractSingleSupportedURL("分享照片 https://tiktok.com/@fixture/photo/9876500000000000123/?from=app"), "https://www.tiktok.com/@fixture/photo/9876500000000000123");
  assert.equal(extractSingleSupportedURL("https://vt.tiktok.com/Share12?q=1"), "https://vt.tiktok.com/Share12/");
  assert.equal(extractSingleSupportedURL("https://vm.tiktok.com/Share12/"), "https://vm.tiktok.com/Share12/");
  assert.equal(extractSingleSupportedURL("https://tiktok.com/t/Share12#share"), "https://www.tiktok.com/t/Share12/");
  assert.equal(isAutoDetectableMediaURL("https://www.tiktok.com/@fixture"), false);
  assert.equal(isAutoDetectableMediaURL("https://www.tiktok.com.invalid/@fixture/video/9876500000000000123"), false);
  assert.equal(isAutoDetectableMediaURL("https://www.douyin.com/video/9876500000000000123"), false);
  assert.equal(extractSingleSupportedURL(`Bluesky ${blueskyPost}?ref=share#tracking`), blueskyPost);
  assert.equal(
    extractSingleSupportedURL("at://did:plc:z72i7hdynmk6r22z27h6tvur/app.bsky.feed.post/3l3vgf77uco2g"),
    blueskyPost,
  );
  assert.equal(isAutoDetectableMediaURL("https://bsky.app/profile/bsky.app"), false);
  assert.equal(isAutoDetectableMediaURL("https://bsky.app.evil.org/profile/bsky.app/post/3l3vgf77uco2g"), false);

  // 晋江文学城桌面与移动作品/章节链接清洗与拒绝非法/VIP 页
  assert.equal(
    extractSingleSupportedURL("晋江推文 https://www.jjwxc.net/onebook.php?novelid=2368172&extra=1#top 超好看"),
    "https://www.jjwxc.net/onebook.php?novelid=2368172",
  );
  assert.equal(
    extractSingleSupportedURL("晋江手机页 https://m.jjwxc.net/book2/2368172/1/?from=share"),
    "https://www.jjwxc.net/onebook.php?novelid=2368172&chapterid=1",
  );
  assert.equal(isAutoDetectableMediaURL("https://www.jjwxc.net/"), false);
  assert.equal(isAutoDetectableMediaURL("https://my.jjwxc.net/onebook_vip.php?novelid=2368172&chapterid=25"), false);

  // 起点中文网桌面/移动作品页、目录页、章节页与旧 info 链接清洗
  assert.equal(
    extractSingleSupportedURL("起点推书 https://www.qidian.com/book/1010868264/?from=share#top 必看"),
    "https://www.qidian.com/book/1010868264/",
  );
  assert.equal(
    extractSingleSupportedURL("起点移动目录 https://m.qidian.com/book/1010868264/catalog/?v=1"),
    "https://www.qidian.com/book/1010868264/",
  );
  assert.equal(
    extractSingleSupportedURL("起点旧链接 https://book.qidian.com/info/1010868264/"),
    "https://www.qidian.com/book/1010868264/",
  );
  assert.equal(
    extractSingleSupportedURL("起点章节 https://m.qidian.com/chapter/1010868264/405976997/"),
    "https://www.qidian.com/chapter/1010868264/405976997/",
  );
  assert.equal(isAutoDetectableMediaURL("https://www.qidian.com/"), false);
  assert.equal(isAutoDetectableMediaURL("https://www.qidian.com/rank/"), false);
  assert.equal(isAutoDetectableMediaURL("https://www.qidian.com/book/0/"), false);

  // QQ 阅读桌面/移动作品页、目录页、章节页与旧 ubook 链接清洗
  assert.equal(
    extractSingleSupportedURL("QQ阅读推书 https://book.qq.com/book-detail/59745972?from=share#top"),
    "https://book.qq.com/book-detail/59745972",
  );
  assert.equal(
    extractSingleSupportedURL("QQ阅读章节 https://book.qq.com/book-read/59745972/1/"),
    "https://book.qq.com/book-read/59745972/1",
  );
  assert.equal(
    extractSingleSupportedURL("QQ阅读移动 https://ubook.reader.qq.com/book-chapter/59745972"),
    "https://book.qq.com/book-detail/59745972",
  );
  assert.equal(
    extractSingleSupportedURL("https://ubook.qq.com/5/intro.html?bid=59745972&extra=1"),
    "https://book.qq.com/book-detail/59745972",
  );
  assert.equal(isAutoDetectableMediaURL("https://book.qq.com/"), false);
  assert.equal(isAutoDetectableMediaURL("https://book.qq.com/book-detail/0"), false);

  // 长佩文学已归档移除，不再自动识别为正式支持资源
  assert.equal(extractSingleSupportedURL("https://www.gongzicp.com/novel-273600.html"), "");
  assert.equal(extractSingleSupportedURL("https://m.gongzicp.com/read-1896248.html"), "");
  assert.equal(isAutoDetectableMediaURL("https://www.gongzicp.com/novel-273600.html"), false);

  // Pinterest 单 Pin 链接与 pin.it 短链清洗及非单 Pin 拒绝
  assert.equal(
    extractSingleSupportedURL("看看这张图 https://pin.it/JiNmL8uct?utm_source=share#top"),
    "https://pin.it/JiNmL8uct",
  );
  assert.equal(
    extractSingleSupportedURL("https://www.pinterest.com/pin/1107041152206328981/sent/?invite_code=abc&sfo=1"),
    "https://www.pinterest.com/pin/1107041152206328981/",
  );
  assert.equal(
    extractSingleSupportedURL("https://jp.pinterest.com/pin/858146904010573850/"),
    "https://www.pinterest.com/pin/858146904010573850/",
  );
  assert.equal(
    extractSingleSupportedURL("https://pinterest.com/pin/dive-into-serenity-video--2885187256207927"),
    "https://www.pinterest.com/pin/2885187256207927/",
  );
  assert.equal(isAutoDetectableMediaURL("https://www.pinterest.com/"), false);
  assert.equal(isAutoDetectableMediaURL("https://www.pinterest.com/search/pins/?q=poster"), false);
  assert.equal(isAutoDetectableMediaURL("https://www.pinterest.com/someuser/some-board/"), false);

  // Threads 帖子链接（threads.com / threads.net /t /share）清洗及非单帖/仿冒拒绝
  assert.equal(
    extractSingleSupportedURL("看看这条 Threads https://www.threads.net/@threads/post/DgifrpYEmWa?xmt=AQFo#top"),
    "https://www.threads.com/@threads/post/DgifrpYEmWa",
  );
  assert.equal(
    extractSingleSupportedURL("https://threads.com/t/DaGcWDwj8tW/?slof=1"),
    "https://www.threads.com/t/DaGcWDwj8tW",
  );
  assert.equal(
    extractSingleSupportedURL("https://www.threads.com/share/BBkykdNbKs?xmt=1"),
    "https://www.threads.com/share/BBkykdNbKs",
  );
  assert.equal(isAutoDetectableMediaURL("https://www.threads.com/"), false);
  assert.equal(isAutoDetectableMediaURL("https://www.threads.com/@zuck"), false);
  assert.equal(isAutoDetectableMediaURL("https://www.threads.com/search?q=ai"), false);
  assert.equal(isAutoDetectableMediaURL("https://www.threads.com.evil.org/@zuck/post/DfihFPxkaZ1"), false);
  assert.equal(isAutoDetectableMediaURL("https://www.threads.com:8443/@zuck/post/DfihFPxkaZ1"), false);

  // 夸克网盘分享链接清洗（剥离提取码与追踪参数）、显式提取码识别与非分享页拒绝
  assert.equal(
    extractSingleSupportedURL("我用夸克网盘分享了「资料包」，链接：https://pan.quark.cn/s/8d080634f207?pwd=mJJ8&utm_source=share 提取码：mJJ8"),
    "https://pan.quark.cn/s/8d080634f207",
  );
  assert.equal(
    extractQuarkPasscode("链接：https://pan.quark.cn/s/8d080634f207 提取码：mJJ8"),
    "mJJ8",
  );
  assert.equal(
    extractQuarkPasscode("https://pan.quark.cn/s/8d080634f207?pwd=Ab12"),
    "Ab12",
  );
  assert.equal(extractQuarkPasscode("普通口令 提取码：mJJ8 没有链接"), "");
  assert.equal(isAutoDetectableMediaURL("https://pan.quark.cn/"), false);
  assert.equal(isAutoDetectableMediaURL("https://pan.quark.cn/list"), false);
  assert.equal(isAutoDetectableMediaURL("https://pan.quark.cn.evil.org/s/8d080634f207"), false);

  // 百度网盘分享链接清洗（含 /s/1...、/share/init?surl=...、yun.baidu.com）、显式提取码识别与非分享页拒绝
  assert.equal(
    extractSingleSupportedURL("通过网盘分享的文件：测试资料\n链接: https://pan.baidu.com/s/1xyZ987654321?pwd=7k9P 提取码: 7k9P"),
    "https://pan.baidu.com/s/1xyZ987654321",
  );
  assert.equal(
    extractSingleSupportedURL("https://pan.baidu.com/share/init?surl=mNopQrStUvWx"),
    "https://pan.baidu.com/s/1mNopQrStUvWx",
  );
  assert.equal(
    extractSingleSupportedURL("https://yun.baidu.com/s/1testLink9988 访问码 88aa"),
    "https://pan.baidu.com/s/1testLink9988",
  );
  assert.equal(
    extractCloudPasscode("链接: https://pan.baidu.com/s/1xyZ987654321 提取码: 7k9P", "baidu"),
    "7k9P",
  );
  assert.equal(
    extractCloudPasscode("https://pan.baidu.com/s/1noPassCode123 2026年资料 test", "baidu"),
    "",
  );
  assert.equal(isAutoDetectableMediaURL("https://pan.baidu.com/disk/main"), false);
  assert.equal(isAutoDetectableMediaURL("https://pan.baidu.com/s/2missingLeadingOne"), false);
  assert.equal(isAutoDetectableMediaURL("https://pan.baidu.com.evil.org/s/1xyZ987654321"), false);

  // 同一链接重复出现（仅追踪参数不同）归并后仍为唯一链接
  assert.equal(
    extractSingleSupportedURL("https://youtu.be/jNQXAC9IVRw?si=aaa 和 https://youtu.be/jNQXAC9IVRw?si=bbb"),
    "https://youtu.be/jNQXAC9IVRw",
  );

  // 多个不同有效链接时绝不擅自选择
  assert.equal(
    extractSingleSupportedURL(
      "第一个 https://youtu.be/jNQXAC9IVRw 第二个 https://www.bilibili.com/video/BV1xx411c7mD",
    ),
    "",
  );
  assert.equal(
    extractSingleSupportedURL("https://youtu.be/jNQXAC9IVRw https://youtu.be/aqz-KE-bpKQ"),
    "",
  );

  // 普通文本、站点首页、不支持域名、仿冒域名一律忽略
  for (const text of [
    "",
    "只是一段普通文本，没有任何链接",
    "https://www.bilibili.com/",
    "https://www.lofter.com/",
    "https://example.com/watch?v=jNQXAC9IVRw",
    "https://youtube.com.evil.org/watch?v=jNQXAC9IVRw",
    "https://x.com.evil.org/user/status/1600649710662213632",
    "https://x.com/user/status/1600649710662213632/video/0",
    "https://x.com/user/status/1600649710662213632/photo/0",
    "https://x.com/home",
  ]) {
    assert.equal(extractSingleSupportedURL(text), "", `should ignore: ${text}`);
  }
  assert.equal(isAutoDetectableMediaURL("https://www.bilibili.com/bangumi/play/ep12345"), true);

  // 2. 桌面模式仅走 Go IPC（不调用 Web Clipboard API）；浏览器开发模式走兼容路径
  let webCalled = 0;
  let nativeCalled = 0;
  const desktopOK = await readClipboardText({
    isDesktop: () => true,
    readNative: async () => {
      nativeCalled++;
      return { status: "ok", text: "https://youtu.be/jNQXAC9IVRw", message: "" };
    },
    readBrowser: async () => {
      webCalled++;
      return "should-not-use";
    },
  });
  assert.deepEqual(desktopOK, { status: "ok", text: "https://youtu.be/jNQXAC9IVRw", message: "" });
  assert.equal(nativeCalled, 1);
  assert.equal(webCalled, 0);

  // 桌面模式非文本 / 空 / 占用 / 失败状态精确透传且不降级到 navigator.clipboard
  for (const sample of [
    { status: "empty", text: "", message: "剪贴板为空" },
    { status: "non-text", text: "", message: "剪贴板当前不是文本内容" },
    { status: "busy", text: "", message: "剪贴板暂时被其他程序占用，请稍后重试或按 Ctrl+V 粘贴" },
    { status: "error", text: "", message: "无法读取剪贴板，请使用 Ctrl+V 手动粘贴" },
  ]) {
    const res = await readClipboardText({
      isDesktop: () => true,
      readNative: async () => sample,
      readBrowser: async () => {
        webCalled++;
        return "nope";
      },
    });
    assert.deepEqual(res, sample);
  }
  assert.equal(webCalled, 0);

  // 浏览器开发模式保留 Web Clipboard 兼容
  const browserOK = await readClipboardText({
    isDesktop: () => false,
    readBrowser: async () => {
      webCalled++;
      return "https://www.bilibili.com/video/BV1xx411c7mD";
    },
  });
  assert.equal(browserOK.status, "ok");
  assert.equal(browserOK.text, "https://www.bilibili.com/video/BV1xx411c7mD");
  assert.equal(webCalled, 1);

  // 3. 智能自动识别状态机全场景（纯注入，不碰真实剪贴板）
  let enabled = false;
  let home = true;
  let busy = false;
  let input = "";
  let clipboardSeq = 1;
  let currentClipboard = { status: "ok", text: "推荐 https://youtu.be/jNQXAC9IVRw?si=abc 很棒", message: "" };
  let readCount = 0;
  const filledEvents = [];

  const ctrl = createSmartClipboardController({
    isEnabled: () => enabled,
    isHome: () => home,
    isBusy: () => busy,
    getInput: () => input,
    setInput: (v) => {
      input = v;
    },
    readClipboard: async () => {
      readCount++;
      return currentClipboard;
    },
    getSignalState: async () => ({ seq: clipboardSeq, watching: true }),
    onAutoFilled: (u) => filledEvents.push(u),
  });

  // 3.1 关闭开关时：绝不读取剪贴板
  assert.deepEqual(await ctrl.check("startup"), { filled: false, url: "" });
  assert.equal(readCount, 0);

  // 3.2 开启并首次检查：提取清洗后链接，仅填入输入框
  enabled = true;
  assert.deepEqual(await ctrl.check("enable"), {
    filled: true,
    url: "https://youtu.be/jNQXAC9IVRw",
  });
  assert.equal(input, "https://youtu.be/jNQXAC9IVRw");
  assert.equal(readCount, 1);
  assert.equal(filledEvents.length, 1);

  // 3.3 用户主动清空后，同一份剪贴板内容切回前台不得重复填入
  input = "";
  ctrl.markUserCleared();
  assert.deepEqual(
    await ctrl.check("focus", { seq: clipboardSeq, dirty: false, watching: true }),
    { filled: false, url: "" },
  );
  assert.equal(readCount, 1, "unchanged seq must skip reading clipboard");
  // 即便 seq 变化但内容相同，指纹去重也阻止重复填入
  clipboardSeq++;
  assert.deepEqual(
    await ctrl.check("focus", { seq: clipboardSeq, dirty: true, watching: true }),
    { filled: false, url: "" },
  );
  assert.equal(input, "");
  assert.equal(readCount, 2);

  // 3.4 输入框已有用户内容时，绝不覆盖
  input = "https://custom-user-input";
  clipboardSeq++;
  currentClipboard = { status: "ok", text: "https://www.bilibili.com/video/BV1xx411c7mD?spm_id_from=1", message: "" };
  assert.deepEqual(
    await ctrl.check("focus", { seq: clipboardSeq, dirty: true, watching: true }),
    { filled: false, url: "" },
  );
  assert.equal(input, "https://custom-user-input");
  assert.equal(readCount, 2, "non-empty input must not even read clipboard");

  // 3.5 不在首页时（如在下载页）不触发自动填入；返回首页时检查尚未处理的变化
  input = "";
  home = false;
  assert.deepEqual(
    await ctrl.check("focus", { seq: clipboardSeq, dirty: true, watching: true }),
    { filled: false, url: "" },
  );
  assert.equal(readCount, 2);

  home = true;
  assert.deepEqual(await ctrl.check("return-home"), {
    filled: true,
    url: "https://www.bilibili.com/video/BV1xx411c7mD",
  });
  assert.equal(input, "https://www.bilibili.com/video/BV1xx411c7mD");
  assert.equal(readCount, 3);

  // 3.6 解析中 / 资源选择中时绝不触发
  input = "";
  busy = true;
  clipboardSeq++;
  currentClipboard = { status: "ok", text: "https://demo.lofter.com/post/1234_5678", message: "" };
  assert.deepEqual(
    await ctrl.check("focus", { seq: clipboardSeq, dirty: true, watching: true }),
    { filled: false, url: "" },
  );
  assert.equal(readCount, 3);

  // 3.7 非文本 / 占用 / 失败时静默处理，不抛错、不填入
  busy = false;
  for (const status of ["empty", "non-text", "busy", "error"]) {
    clipboardSeq++;
    currentClipboard = { status, text: "", message: "err" };
    assert.deepEqual(
      await ctrl.check("focus", { seq: clipboardSeq, dirty: true, watching: true }),
      { filled: false, url: "" },
    );
    assert.equal(input, "");
  }

  // 3.8 指纹不包含剪贴板原文
  const fp = fingerprintClipboardText("https://youtu.be/jNQXAC9IVRw");
  assert.ok(!fp.includes("jNQXAC9IVRw") && !fp.includes("youtu.be"));

  // 3.9 并发互斥与过期结果丢弃回归（inFlight 必须在首次 await getSignalState 前生效）
  {
    let raceEnabled = true;
    let raceHome = true;
    let raceBusy = false;
    let raceForeground = true;
    let raceInput = "";
    let signalCalls = 0;
    let raceReadCalls = 0;
    let releaseSignal;
    let releaseRead;

    const raceCtrl = createSmartClipboardController({
      isEnabled: () => raceEnabled,
      isHome: () => raceHome,
      isBusy: () => raceBusy,
      isForeground: () => raceForeground,
      getInput: () => raceInput,
      setInput: (v) => {
        raceInput = v;
      },
      getSignalState: () => {
        signalCalls++;
        return new Promise((resolve) => {
          releaseSignal = () => resolve({ seq: 10, watching: true });
        });
      },
      readClipboard: () => {
        raceReadCalls++;
        return new Promise((resolve) => {
          releaseRead = () =>
            resolve({ status: "ok", text: "https://youtu.be/jNQXAC9IVRw", message: "" });
        });
      },
    });

    // 第一次触发挂起在 getSignalState，此时并发进入的第二次 check 必须立即被 inFlight 拦截
    const p1 = raceCtrl.check("startup");
    const p2 = raceCtrl.check("focus", { seq: 10, dirty: true, watching: true });
    assert.deepEqual(await p2, { filled: false, url: "" });
    assert.equal(signalCalls, 1, "concurrent check must not call getSignalState twice");
    assert.equal(raceReadCalls, 0);

    // 放行 getSignalState，挂起在 readClipboard；在读取返回前窗口切到后台 -> 必须丢弃过期结果
    releaseSignal();
    await Promise.resolve();
    await Promise.resolve();
    assert.equal(raceReadCalls, 1);
    raceForeground = false;
    raceCtrl.invalidate();
    releaseRead();
    assert.deepEqual(await p1, { filled: false, url: "" });
    assert.equal(raceInput, "", "stale result after window moved to background must be discarded");

    // 恢复前台后 inFlight 已在 finally 正确释放，可再次正常填入且未被丢弃结果污染指纹
    raceForeground = true;
    const p3 = raceCtrl.check("focus", { seq: 11, dirty: true, watching: true });
    releaseRead();
    assert.deepEqual(await p3, { filled: true, url: "https://youtu.be/jNQXAC9IVRw" });
    assert.equal(raceInput, "https://youtu.be/jNQXAC9IVRw");
  }

  // 3.10 异步读取期间用户输入、切页或关闭功能时丢弃结果，且异常时 finally 仍释放互斥锁
  {
    for (const mutate of [
      (s) => { s.input = "https://typed-by-user"; },
      (s) => { s.home = false; },
      (s) => { s.enabled = false; },
    ]) {
      const state = { enabled: true, home: true, input: "" };
      let release;
      const c = createSmartClipboardController({
        isEnabled: () => state.enabled,
        isHome: () => state.home,
        isBusy: () => false,
        isForeground: () => true,
        getInput: () => state.input,
        setInput: (v) => { state.input = v; },
        readClipboard: () => new Promise((r) => {
          release = () => r({ status: "ok", text: "https://www.bilibili.com/video/BV1xx411c7mD", message: "" });
        }),
      });
      const p = c.check("focus");
      mutate(state);
      release();
      assert.deepEqual(await p, { filled: false, url: "" });
      assert.notEqual(state.input, "https://www.bilibili.com/video/BV1xx411c7mD");
    }

    // 异常时 finally 释放 inFlight，后续调用可恢复工作
    let shouldThrow = true;
    let recoveredInput = "";
    const errCtrl = createSmartClipboardController({
      isEnabled: () => true,
      isHome: () => true,
      isBusy: () => false,
      isForeground: () => true,
      getInput: () => recoveredInput,
      setInput: (v) => { recoveredInput = v; },
      readClipboard: async () => {
        if (shouldThrow) throw new Error("boom");
        return { status: "ok", text: "https://demo.lofter.com/post/1234_5678", message: "" };
      },
    });
    assert.deepEqual(await errCtrl.check("focus"), { filled: false, url: "" });
    shouldThrow = false;
    assert.deepEqual(await errCtrl.check("focus"), {
      filled: true,
      url: "https://demo.lofter.com/post/1234_5678",
    });
  }

  // 4. 迅雷云盘链接清洗、提取码提取、智能剪贴板内存保留提取码、精简凭证弹窗与真实品牌图标契约检查
  assert.equal(
    extractSingleSupportedURL("迅雷分享 https://pan.xunlei.com/s/VN_abc123XYZ?pwd=a1b2#list 复制打开迅雷"),
    "https://pan.xunlei.com/s/VN_abc123XYZ",
  );
  assert.equal(
    extractCloudPasscode("链接 https://pan.xunlei.com/s/VN_abc123XYZ 提取码：k9p2", "xunlei"),
    "k9p2",
  );
  {
    let filledUrl = "";
    let capturedPwd = "";
    const pwdCtrl = createSmartClipboardController({
      isEnabled: () => true,
      isHome: () => true,
      isBusy: () => false,
      isForeground: () => true,
      getInput: () => filledUrl,
      setInput: (v) => { filledUrl = v; },
      readClipboard: async () => ({
        status: "ok",
        text: "分享文件：测试.flac 链接：https://pan.xunlei.com/s/VN_abc123XYZ?pwd=5rm5# 复制这段内容后打开手机迅雷App",
        message: "",
      }),
      onAutoFilled: (_u, pwd) => { capturedPwd = pwd ?? ""; },
    });
    assert.deepEqual(await pwdCtrl.check("focus"), {
      filled: true,
      url: "https://pan.xunlei.com/s/VN_abc123XYZ",
    });
    assert.equal(filledUrl, "https://pan.xunlei.com/s/VN_abc123XYZ");
    assert.equal(capturedPwd, "5rm5");
  }
  assert.equal(isAutoDetectableMediaURL("https://pan.xunlei.com/my"), false);
  assert.equal(isAutoDetectableMediaURL("magnet:?xt=urn:btih:0123456789abcdef"), false);

  const credModalSrc = readFileSync(path.join(root, "src/components/credential/CredentialModal.vue"), "utf8");
  assert.doesNotMatch(credModalSrc, /lofter/i, "CredentialModal must not render LOFTER anonymous placeholder card");
  assert.match(credModalSrc, /loginXunlei/, "CredentialModal must support Xunlei login");

  // 5. 小红书官方短链、完整链接（保留 xsec_token/xsec_source）、App 分享文案及非单帖拒绝
  assert.equal(
    extractSingleSupportedURL("伪装学渣|高清壁纸存档 “我最近发现... https://xhslink.cn/o/27gx6tx9hLp 戳进【小红书】阅读这篇分享笔记~"),
    "https://xhslink.cn/o/27gx6tx9hLp",
  );
  assert.equal(
    extractSingleSupportedURL("看看这篇笔记 http://xhslink.com/o/8bEsbYC7apd 复制打开小红书"),
    "https://xhslink.com/o/8bEsbYC7apd",
  );
  assert.equal(
    extractSingleSupportedURL("https://www.xiaohongshu.com/discovery/item/6a255d48000000003503a29e?app_platform=ios&xsec_source=app_share&xsec_token=TOKEN_TEST_1&share_id=drop#top"),
    "https://www.xiaohongshu.com/discovery/item/6a255d48000000003503a29e?xsec_token=TOKEN_TEST_1&xsec_source=app_share",
  );
  assert.equal(isAutoDetectableMediaURL("https://www.xiaohongshu.com/explore"), false);
  assert.equal(isAutoDetectableMediaURL("https://www.xiaohongshu.com/user/profile/621661a800000000210238f5"), false);
  assert.equal(isAutoDetectableMediaURL("https://www.xiaohongshu.com.evil.org/explore/6a255d48000000003503a29e"), false);

  // 6. 源码契约检查：LinkInput 不再直接调用 navigator.clipboard.readText，保留 @paste 支持 Ctrl+V
  const linkInputSrc = readFileSync(path.join(root, "src/components/home/LinkInput.vue"), "utf8");
  assert.doesNotMatch(linkInputSrc, /navigator\.clipboard/, "LinkInput must route through utils/clipboard instead of calling navigator.clipboard directly");
  assert.match(linkInputSrc, /readClipboardText/, "LinkInput must use readClipboardText");
  assert.match(linkInputSrc, /@paste=/, "LinkInput must preserve native Ctrl+V paste handling");

  console.log("剪贴板原生读取、单链接提取与智能自动识别契约测试通过");
} finally {
  await vite.close();
}
