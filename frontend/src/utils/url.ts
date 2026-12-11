const X_STATUS_RE = /^\/(?:i\/web|i|[a-zA-Z0-9_]{1,15})\/status\/[1-9][0-9]{0,19}(?:\/(?:video|photo)\/[1-9][0-9]{0,2})?\/?$/;
const X_ARTICLE_RE = /^\/i\/article\/[1-9][0-9]{0,19}\/?$/;
const YOUTUBE_ID_RE = /^[A-Za-z0-9_-]{11}$/;
const BILIBILI_VIDEO_RE = /^\/video\/BV[0-9A-Za-z]{10}\/?$/;
const BILIBILI_BANGUMI_RE = /^\/bangumi\/play\/(?:ep|ss)[1-9]\d*\/?$/;
const BILIBILI_SHORT_RE = /^\/[A-Za-z0-9]{1,32}\/?$/;
const LOFTER_POST_RE = /^\/post\/[0-9a-f]+_[0-9a-f]+\/?$/i;
const LOFTER_COLLECTION = "/front/blog/collection/share";
const FANQIE_BOOK_RE = /^\/page\/([1-9][0-9]{0,23})\/?$/;
const FANQIE_CHAPTER_RE = /^\/reader\/([1-9][0-9]{0,23})\/?$/;
const JJWXC_ID_RE = /^[1-9][0-9]{0,18}$/;
const JJWXC_MOBILE_BOOK_RE = /^\/book2\/([1-9][0-9]{0,18})\/?$/;
const JJWXC_MOBILE_CHAPTER_RE = /^\/book2\/([1-9][0-9]{0,18})\/([1-9][0-9]{0,18})\/?$/;
const QIDIAN_BOOK_RE = /^\/book\/([1-9][0-9]{0,18})(?:\/catalog)?\/?$/;
const QIDIAN_LEGACY_INFO_RE = /^\/info\/([1-9][0-9]{0,18})\/?$/;
const QIDIAN_CHAPTER_RE = /^\/chapter\/([1-9][0-9]{0,18})\/([1-9][0-9]{0,18})\/?$/;
const QQREADER_BOOK_RE = /^\/book-(?:detail|chapter)\/([1-9][0-9]{0,18})\/?$/;
const QQREADER_READ_RE = /^\/book-read\/([1-9][0-9]{0,18})\/([1-9][0-9]{0,18})\/?$/;
const QUARK_SHARE_RE = /^\/s\/([A-Za-z0-9]{6,32})\/?$/;
const BAIDU_SHARE_RE = /^\/s\/1([A-Za-z0-9_-]{6,64})(?:\/.*)?$/;
const BAIDU_SHORT_ID_RE = /^[A-Za-z0-9_-]{6,64}$/;
const XUNLEI_SHARE_RE = /^\/s\/([A-Za-z0-9_-]{6,64})(?:\/.*)?$/;
const CLOUD_EXPLICIT_PWD_RE = /(?:(?:提取码|访问码|密码)\s*[:：=]?\s*|\bpwd\s*[:：=]\s*)([A-Za-z0-9]{4,8})(?![A-Za-z0-9])/i;
const URL_TOKEN_RE = /(?:https?|at):\/\/[^\s<>"'，。！？；：、【】（）《》〈〉「」『』〖〗“”‘’]+/g;
export const normalizeShareText = (text: string): string => text.replace(/[\r\n\u2028\u2029]+/g, " ");
const BLUESKY_POST_RE = /^\/profile\/([^/]+)\/post\/([A-Za-z0-9._~:-]{1,512})\/?$/;
const INSTAGRAM_POST_RE = /^\/(p|reel|tv)\/([A-Za-z0-9_-]{1,32})\/?$/;
const INSTAGRAM_SHARE_RE = /^\/share\/(?:p\/|reel\/)?[A-Za-z0-9_-]{1,32}\/?$/;
const THREADS_POST_RE = /^\/@([A-Za-z0-9._]{1,64})\/post\/([A-Za-z0-9_-]{4,32})\/?$/;
const THREADS_SHORT_RE = /^\/t\/([A-Za-z0-9_-]{4,32})\/?$/;
const THREADS_SHARE_RE = /^\/share\/([A-Za-z0-9_-]{4,32})\/?$/;
const TIKTOK_POST_RE = /^\/@[A-Za-z0-9_.-]{0,64}\/(?:video|photo)\/[1-9][0-9]{0,19}\/?$/;
const TIKTOK_SHARE_RE = /^\/t\/[A-Za-z0-9]{4,24}\/?$/;
const TIKTOK_SHORT_RE = /^\/[A-Za-z0-9]{4,24}\/?$/;
const PINTEREST_PIN_RE = /^\/pin\/(?:[^/]+--)?([1-9][0-9]{0,23})(?:\/sent)?\/?$/;
const PINTEREST_SHORT_RE = /^\/([A-Za-z0-9_-]{3,32})\/?$/;
const XHS_SHORT_RE = /^\/(?:o|a)\/[A-Za-z0-9_-]{4,32}\/?$/;
const XHS_NOTE_RE = /^\/(explore|discovery\/item)\/([0-9a-fA-F]{24})\/?$/;
const PINTEREST_TLDS = new Set([
  "com", "fr", "de", "ch", "jp", "cl", "ca", "it", "co.uk", "nz", "ru", "com.au",
  "at", "pt", "co.kr", "es", "com.mx", "dk", "ph", "th", "com.uy", "co", "nl", "info",
  "kr", "ie", "vn", "com.vn", "ec", "mx", "in", "pe", "co.at", "hu", "co.in", "co.nz",
  "id", "com.ec", "com.py", "tw", "be", "uk", "com.bo", "com.pe", "se", "no", "fi", "pl",
  "br", "com.br", "ar", "com.ar", "sg", "my", "hk",
]);

const isPinterestHost = (host: string): boolean => {
  const idx = host.indexOf("pinterest.");
  if (idx < 0) return false;
  if (idx > 0) {
    const prefix = host.slice(0, idx);
    if (!prefix.endsWith(".")) return false;
    const sub = prefix.slice(0, -1);
    if (!sub || sub.includes("..")) return false;
  }
  return PINTEREST_TLDS.has(host.slice(idx + "pinterest.".length));
};
const BLUESKY_AT_RE = /^at:\/\/([^/]+)\/app\.bsky\.feed\.post\/([^/]+)$/;
const BLUESKY_HANDLE_RE = /^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z](?:[a-z0-9-]{0,61}[a-z0-9])?$/;

const blueskyPostURL = (raw: string): string => {
  raw = raw.trim();
  const at = BLUESKY_AT_RE.exec(raw);
  try {
    const url = new URL(at ? `https://bsky.app/profile/${at[1]}/post/${at[2]}` : raw);
    if (url.protocol !== "https:" || url.host !== "bsky.app" || url.username || url.password) return "";
    if (at && (url.search || url.hash)) return "";
    const post = BLUESKY_POST_RE.exec(decodeURIComponent(url.pathname));
    if (!post || post[2] === "." || post[2] === "..") return "";
    const actor = post[1]!;
    const validDomain = (domain: string) =>
      domain.length <= 253 && BLUESKY_HANDLE_RE.test(domain) && !domain.endsWith(".arpa");
    const did = /^did:plc:[a-z2-7]{24}$/.test(actor) || actor.startsWith("did:web:") && validDomain(actor.slice(8));
    const handle = actor.toLowerCase();
    if (!did && !validDomain(handle)) return "";
    return `https://bsky.app/profile/${did ? actor : handle}/post/${post[2]}`;
  } catch {
    return "";
  }
};

export const extractSupportedURL = (text: string): string => {
  const links = text.match(URL_TOKEN_RE) ?? [];
  for (const link of links) {
    const candidate = link.replace(/[\]）)]+$/, "");
    const siteId = getSiteIdFromURL(candidate);
    if (siteId === "bluesky") return blueskyPostURL(candidate);
    if (siteId === "bilibili" && new URL(candidate).hostname === "b23.tv") return cleanSupportedURL(candidate);
    if (siteId === "instagram" || siteId === "threads" || siteId === "tiktok" || siteId === "pinterest" || siteId === "xiaohongshu" || siteId === "fanqie" || siteId === "jjwxc" || siteId === "qidian" || siteId === "qqreader" || siteId === "quark" || siteId === "baidu" || siteId === "xunlei") return cleanSupportedURL(candidate);
    if (siteId) return new URL(candidate).href;
  }
  return "";
};

// 按站点清洗追踪参数与片段，与 Go 侧 cleanSource 保持一致。
// 已登记的原网页链接只允许由系统浏览器打开 HTTP(S) 地址。
export const viewableSource = (rawUrl: string): boolean => {
  if (!rawUrl || /[\\\r\n]/.test(rawUrl)) return false;
  try {
    const url = new URL(rawUrl);
    return (url.protocol === "https:" || url.protocol === "http:") && !url.username && !url.password;
  } catch {
    return false;
  }
};

export const cleanSupportedURL = (rawUrl: string): string => {
  const siteId = getSiteIdFromURL(rawUrl);
  if (!siteId) return "";
  if (siteId === "bluesky") return blueskyPostURL(rawUrl);
  try {
    const parsed = new URL(rawUrl);
    const host = parsed.hostname.toLowerCase();
    if (siteId === "instagram") {
      if (INSTAGRAM_SHARE_RE.test(parsed.pathname)) {
        return `https://www.instagram.com${parsed.pathname.replace(/\/$/, "")}`;
      }
      const post = INSTAGRAM_POST_RE.exec(parsed.pathname);
      return post ? `https://www.instagram.com/${post[1]}/${post[2]}/` : "";
    }
    if (siteId === "threads") {
      const post = THREADS_POST_RE.exec(parsed.pathname);
      if (post) return `https://www.threads.com/@${post[1]}/post/${post[2]}`;
      const short = THREADS_SHORT_RE.exec(parsed.pathname);
      if (short) return `https://www.threads.com/t/${short[1]}`;
      const share = THREADS_SHARE_RE.exec(parsed.pathname);
      if (share) return `https://www.threads.com/share/${share[1]}`;
      return "";
    }
    if (siteId === "tiktok") {
      const pathname = parsed.pathname.replace(/\/$/, "");
      const canonicalHost = host === "tiktok.com" ? "www.tiktok.com" : host;
      return `https://${canonicalHost}${pathname}${TIKTOK_POST_RE.test(pathname) ? "" : "/"}`;
    }
    if (siteId === "pinterest") {
      if (host === "pin.it" || host === "www.pin.it") {
        const short = PINTEREST_SHORT_RE.exec(parsed.pathname);
        return short ? `https://pin.it/${short[1]}` : "";
      }
      const pin = PINTEREST_PIN_RE.exec(parsed.pathname);
      return pin ? `https://www.pinterest.com/pin/${pin[1]}/` : "";
    }
    if (siteId === "xiaohongshu") {
      if (host === "xhslink.com" || host === "xhslink.cn") {
        return `https://${host}${parsed.pathname.replace(/\/$/, "")}`;
      }
      const note = XHS_NOTE_RE.exec(parsed.pathname);
      if (!note) return "";
      const xhsKept = new URLSearchParams();
      const xsecToken = (parsed.searchParams.get("xsec_token") ?? "").trim();
      const xsecSource = (parsed.searchParams.get("xsec_source") ?? "").trim();
      if (xsecToken) xhsKept.set("xsec_token", xsecToken);
      if (xsecSource) xhsKept.set("xsec_source", xsecSource);
      const q = xhsKept.toString();
      return `https://www.xiaohongshu.com/${note[1].toLowerCase()}/${note[2].toLowerCase()}${q ? `?${q}` : ""}`;
    }
    const kept = new URLSearchParams();
    if (siteId === "bilibili") {
      const p = parsed.searchParams.get("p");
      if (p && /^[1-9]\d*$/.test(p)) kept.set("p", p);
      if (host === "b23.tv") {
        const query = kept.toString();
        return `https://b23.tv${parsed.pathname.replace(/\/$/, "")}${query ? `?${query}` : ""}`;
      }
    } else if (siteId === "youtube") {
      const cleanPath = parsed.pathname.replace(/^\/+|\/+$/g, "");
      if (host !== "youtu.be" && cleanPath === "watch") {
        const v = parsed.searchParams.get("v") ?? "";
        if (YOUTUBE_ID_RE.test(v)) kept.set("v", v);
      }
    } else if (siteId === "lofter") {
      const id = parsed.searchParams.get("collectionId");
      if (parsed.pathname.replace(/\/$/, "") === LOFTER_COLLECTION && id) {
        return `https://www.lofter.com${LOFTER_COLLECTION}?collectionId=${id}`;
      }
      return `https://${host}${parsed.pathname.replace(/\/$/, "")}`;
    } else if (siteId === "fanqie") {
      const book = FANQIE_BOOK_RE.exec(parsed.pathname);
      if (book) return `https://fanqienovel.com/page/${book[1]}`;
      const ch = FANQIE_CHAPTER_RE.exec(parsed.pathname);
      if (ch) return `https://fanqienovel.com/reader/${ch[1]}`;
      return "";
    } else if (siteId === "jjwxc") {
      if (host === "www.jjwxc.net" || host === "jjwxc.net") {
        const nid = (parsed.searchParams.get("novelid") ?? "").trim();
        const cid = (parsed.searchParams.get("chapterid") ?? "").trim();
        if (!JJWXC_ID_RE.test(nid)) return "";
        if (cid) {
          return JJWXC_ID_RE.test(cid) ? `https://www.jjwxc.net/onebook.php?novelid=${nid}&chapterid=${cid}` : "";
        }
        return `https://www.jjwxc.net/onebook.php?novelid=${nid}`;
      }
      const mCh = JJWXC_MOBILE_CHAPTER_RE.exec(parsed.pathname);
      if (mCh) return `https://www.jjwxc.net/onebook.php?novelid=${mCh[1]}&chapterid=${mCh[2]}`;
      const mBook = JJWXC_MOBILE_BOOK_RE.exec(parsed.pathname);
      if (mBook) return `https://www.jjwxc.net/onebook.php?novelid=${mBook[1]}`;
      return "";
    } else if (siteId === "qidian") {
      if (host === "book.qidian.com") {
        const legacy = QIDIAN_LEGACY_INFO_RE.exec(parsed.pathname);
        return legacy ? `https://www.qidian.com/book/${legacy[1]}/` : "";
      }
      const ch = QIDIAN_CHAPTER_RE.exec(parsed.pathname);
      if (ch) return `https://www.qidian.com/chapter/${ch[1]}/${ch[2]}/`;
      const book = QIDIAN_BOOK_RE.exec(parsed.pathname);
      if (book) return `https://www.qidian.com/book/${book[1]}/`;
      return "";
    } else if (siteId === "qqreader") {
      if (host === "ubook.qq.com") {
        const bid = (parsed.searchParams.get("bid") ?? "").trim();
        return JJWXC_ID_RE.test(bid) ? `https://book.qq.com/book-detail/${bid}` : "";
      }
      const read = QQREADER_READ_RE.exec(parsed.pathname);
      if (read) return `https://book.qq.com/book-read/${read[1]}/${read[2]}`;
      const book = QQREADER_BOOK_RE.exec(parsed.pathname);
      if (book) return `https://book.qq.com/book-detail/${book[1]}`;
      return "";
    } else if (siteId === "quark") {
      const share = QUARK_SHARE_RE.exec(parsed.pathname);
      return share ? `https://pan.quark.cn/s/${share[1]}` : "";
    } else if (siteId === "baidu") {
      const share = BAIDU_SHARE_RE.exec(parsed.pathname);
      if (share) return `https://pan.baidu.com/s/1${share[1]}`;
      if (parsed.pathname === "/share/init") {
        const surl = (parsed.searchParams.get("surl") ?? "").trim();
        if (BAIDU_SHORT_ID_RE.test(surl)) return `https://pan.baidu.com/s/1${surl}`;
      }
      return "";
    } else if (siteId === "xunlei") {
      const share = XUNLEI_SHARE_RE.exec(parsed.pathname);
      return share ? `https://pan.xunlei.com/s/${share[1]}` : "";
    }
    parsed.search = kept.toString();
    parsed.hash = "";
    parsed.username = "";
    parsed.password = "";
    return parsed.href;
  } catch {
    return "";
  }
};

// 自动识别仅接受具体媒体资源链接，避免用户复制站点首页时误填入。
export const isAutoDetectableMediaURL = (rawUrl: string): boolean => getSiteIdFromURL(rawUrl) !== "";

// 从剪贴板文本或分享文案中提取唯一受支持媒体链接；包含多个不同有效链接时返回空字符串，不擅自选择。
export const extractSingleSupportedURL = (text: string): string => {
  if (!text) return "";
  const links = text.match(URL_TOKEN_RE) ?? [];
  const unique = new Set<string>();
  for (const link of links) {
    const candidate = link.replace(/[\]）)]+$/, "");
    if (!isAutoDetectableMediaURL(candidate)) continue;
    const cleaned = cleanSupportedURL(candidate);
    if (cleaned) unique.add(cleaned);
    if (unique.size > 1) return "";
  }
  return unique.size === 1 ? [...unique][0] : "";
};

// 仅在输入包含有效网盘分享链接且附带显式提取码标识或 pwd 参数时提取提取码，避免误把普通口令文本当作密码。
export const extractCloudPasscode = (text: string, targetSite?: "quark" | "baidu" | "xunlei"): string => {
  if (!text) return "";
  const links = text.match(URL_TOKEN_RE) ?? [];
  let hasCloudLink = false;
  for (const link of links) {
    const candidate = link.replace(/[\]）)]+$/, "");
    const siteId = getSiteIdFromURL(candidate);
    if (siteId !== "quark" && siteId !== "baidu" && siteId !== "xunlei") continue;
    if (targetSite && siteId !== targetSite) continue;
    hasCloudLink = true;
    try {
      const parsed = new URL(candidate);
      const q = (parsed.searchParams.get("pwd") ?? "").trim();
      if (/^[A-Za-z0-9]{4,8}$/.test(q)) return q;
    } catch {
      // ignore
    }
    break;
  }
  if (!hasCloudLink || links.length !== 1) return "";
  const match = CLOUD_EXPLICIT_PWD_RE.exec(text);
  return match?.[1]?.trim() ?? "";
};

export const extractQuarkPasscode = (text: string): string => extractCloudPasscode(text, "quark");

export const getSiteIdFromURL = (url: string): string => {
  if (blueskyPostURL(url.trim())) return "bluesky";
  try {
    const parsed = new URL(url);
    const { hostname, protocol, username, password, pathname, searchParams } = parsed;
    if ((protocol !== "https:" && protocol !== "http:") || username || password) return "";
    const host = hostname.toLowerCase();
    if (host === "instagram.com" || host === "www.instagram.com") {
      return protocol === "https:" && !parsed.port && (INSTAGRAM_POST_RE.test(pathname) || INSTAGRAM_SHARE_RE.test(pathname)) ? "instagram" : "";
    }
    if (host === "threads.com" || host === "www.threads.com" || host === "threads.net" || host === "www.threads.net") {
      return !parsed.port && (THREADS_POST_RE.test(pathname) || THREADS_SHORT_RE.test(pathname) || THREADS_SHARE_RE.test(pathname)) ? "threads" : "";
    }
    if (host === "tiktok.com" || host === "www.tiktok.com") {
      return protocol === "https:" && !parsed.port && (TIKTOK_POST_RE.test(pathname) || TIKTOK_SHARE_RE.test(pathname)) ? "tiktok" : "";
    }
    if (host === "vm.tiktok.com" || host === "vt.tiktok.com") {
      return protocol === "https:" && !parsed.port && TIKTOK_SHORT_RE.test(pathname) ? "tiktok" : "";
    }
    if (host === "pin.it" || host === "www.pin.it") {
      return !parsed.port && PINTEREST_SHORT_RE.test(pathname) ? "pinterest" : "";
    }
    if (isPinterestHost(host)) {
      return !parsed.port && PINTEREST_PIN_RE.test(pathname) ? "pinterest" : "";
    }
    if (host === "xhslink.com" || host === "xhslink.cn") {
      return !parsed.port && XHS_SHORT_RE.test(pathname) ? "xiaohongshu" : "";
    }
    if (host === "xiaohongshu.com" || host === "www.xiaohongshu.com" || host === "m.xiaohongshu.com") {
      return !parsed.port && XHS_NOTE_RE.test(pathname) ? "xiaohongshu" : "";
    }
    if (["x.com", "twitter.com", "www.x.com", "www.twitter.com", "mobile.x.com", "mobile.twitter.com"].includes(host)) return !parsed.port && (X_STATUS_RE.test(pathname) || X_ARTICLE_RE.test(pathname)) ? "twitter" : "";
    if (host === "b23.tv") return !parsed.port && BILIBILI_SHORT_RE.test(pathname) ? "bilibili" : "";
    if (host === "www.bilibili.com" || host === "bilibili.com" || host === "m.bilibili.com") {
      return !parsed.port && (BILIBILI_VIDEO_RE.test(pathname) || BILIBILI_BANGUMI_RE.test(pathname)) ? "bilibili" : "";
    }
    if (host === "fanqienovel.com" || host === "www.fanqienovel.com") {
      return !parsed.port && (FANQIE_BOOK_RE.test(pathname) || FANQIE_CHAPTER_RE.test(pathname)) ? "fanqie" : "";
    }
    if (host === "www.jjwxc.net" || host === "jjwxc.net") {
      if (parsed.port || pathname.replace(/\/$/, "").toLowerCase() !== "/onebook.php") return "";
      const nid = (searchParams.get("novelid") ?? "").trim();
      const cid = (searchParams.get("chapterid") ?? "").trim();
      if (!JJWXC_ID_RE.test(nid)) return "";
      return !cid || JJWXC_ID_RE.test(cid) ? "jjwxc" : "";
    }
    if (host === "m.jjwxc.net" || host === "wap.jjwxc.net") {
      return !parsed.port && (JJWXC_MOBILE_BOOK_RE.test(pathname) || JJWXC_MOBILE_CHAPTER_RE.test(pathname)) ? "jjwxc" : "";
    }
    if (host === "www.qidian.com" || host === "qidian.com" || host === "m.qidian.com") {
      return !parsed.port && (QIDIAN_BOOK_RE.test(pathname) || QIDIAN_CHAPTER_RE.test(pathname)) ? "qidian" : "";
    }
    if (host === "book.qidian.com") {
      return !parsed.port && QIDIAN_LEGACY_INFO_RE.test(pathname) ? "qidian" : "";
    }
    if (host === "vipreader.qidian.com") {
      return !parsed.port && QIDIAN_CHAPTER_RE.test(pathname) ? "qidian" : "";
    }
    if (host === "book.qq.com" || host === "www.book.qq.com" || host === "ubook.reader.qq.com") {
      return !parsed.port && (QQREADER_BOOK_RE.test(pathname) || QQREADER_READ_RE.test(pathname)) ? "qqreader" : "";
    }
    if (host === "ubook.qq.com") {
      const bid = (searchParams.get("bid") ?? "").trim();
      return !parsed.port && pathname.replace(/\/$/, "").toLowerCase() === "/5/intro.html" && JJWXC_ID_RE.test(bid) ? "qqreader" : "";
    }
    if (host === "lofter.com" || host.endsWith(".lofter.com")) {
      if (parsed.port) return "";
      if (host !== "lofter.com" && LOFTER_POST_RE.test(pathname)) return "lofter";
      const collectionIds = searchParams.getAll("collectionId");
      if (protocol === "https:" && (host === "www.lofter.com" || host === "lofter.com") &&
        pathname.replace(/\/$/, "") === LOFTER_COLLECTION && collectionIds.length === 1 &&
        /^[1-9][0-9]{0,18}$/.test(collectionIds[0]!)) return "lofter";
      return "";
    }
    if (host === "youtube.com" || host === "www.youtube.com" || host === "m.youtube.com") {
      const cleanPath = pathname.replace(/^\/+|\/+$/g, "");
      if (cleanPath === "watch" && YOUTUBE_ID_RE.test(searchParams.get("v") ?? "")) return "youtube";
      const parts = cleanPath.split("/");
      if (parts.length === 2 && parts[0] === "shorts" && YOUTUBE_ID_RE.test(parts[1] ?? "")) return "youtube";
      return "";
    }
    if (host === "pan.quark.cn") {
      return !parsed.port && QUARK_SHARE_RE.test(pathname) ? "quark" : "";
    }
    if (host === "pan.baidu.com" || host === "yun.baidu.com") {
      if (parsed.port) return "";
      if (BAIDU_SHARE_RE.test(pathname)) return "baidu";
      if (pathname === "/share/init") {
        const surl = (searchParams.get("surl") ?? "").trim();
        return BAIDU_SHORT_ID_RE.test(surl) ? "baidu" : "";
      }
      return "";
    }
    if (host === "pan.xunlei.com") {
      return !parsed.port && XUNLEI_SHARE_RE.test(pathname) ? "xunlei" : "";
    }
    if (host === "youtu.be") {
      const parts = pathname.replace(/^\/+|\/+$/g, "").split("/");
      if (parts.length === 1 && YOUTUBE_ID_RE.test(parts[0] ?? "")) return "youtube";
      return "";
    }
  } catch {
    return "";
  }
  return "";
};
