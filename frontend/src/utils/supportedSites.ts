import type { BrandName } from "../assets/brands";

export type SiteCategoryId = "frequent" | "media" | "books" | "cloud";

export interface SupportedSiteItem {
  id: BrandName;
  label: string;
}

export interface SiteCategoryTab {
  id: SiteCategoryId;
  label: string;
}

export const SITE_CATEGORY_TABS: readonly SiteCategoryTab[] = [
  { id: "frequent", label: "常用" },
  { id: "media", label: "媒体" },
  { id: "books", label: "书籍" },
  { id: "cloud", label: "网盘" },
] as const;

export const ALL_HOME_SITES: readonly SupportedSiteItem[] = [
  { id: "bilibili", label: "Bilibili" },
  { id: "youtube", label: "YouTube" },
  { id: "twitter", label: "X" },
  { id: "bluesky", label: "Bluesky" },
  { id: "instagram", label: "Instagram" },
  { id: "threads", label: "Threads" },
  { id: "tiktok", label: "TikTok" },
  { id: "pinterest", label: "Pinterest" },
  { id: "xiaohongshu", label: "小红书" },
  { id: "lofter", label: "LOFTER" },
  { id: "fanqie", label: "番茄小说" },
  { id: "jjwxc", label: "晋江文学城" },
  { id: "qidian", label: "起点中文网" },
  { id: "qqreader", label: "QQ 阅读" },
  { id: "quark", label: "夸克网盘" },
  { id: "baidu", label: "百度网盘" },
  { id: "xunlei", label: "迅雷云盘" },
] as const;

const SITE_BY_ID = new Map<BrandName, SupportedSiteItem>(
  ALL_HOME_SITES.map((item) => [item.id, item]),
);

const PRESET_FREQUENT_IDS: readonly BrandName[] = [
  "bilibili",
  "youtube",
  "bluesky",
  "lofter",
  "fanqie",
  "jjwxc",
  "qidian",
  "qqreader",
];

const MEDIA_SITE_IDS: readonly BrandName[] = [
  "bilibili",
  "youtube",
  "twitter",
  "bluesky",
  "instagram",
  "threads",
  "tiktok",
  "pinterest",
  "xiaohongshu",
  "lofter",
];

const BOOK_SITE_IDS: readonly BrandName[] = [
  "lofter",
  "fanqie",
  "jjwxc",
  "qidian",
  "qqreader",
];

const CLOUD_SITE_IDS: readonly BrandName[] = [
  "quark",
  "baidu",
  "xunlei",
];

export interface HistorySiteRecord {
  id?: string;
  taskId?: string;
  siteId?: string;
  status?: string;
}

const pickSites = (ids: readonly BrandName[]): SupportedSiteItem[] =>
  ids.map((id) => SITE_BY_ID.get(id)).filter((item): item is SupportedSiteItem => Boolean(item));

// 计算「常用」分类的 8 个展示平台：按已下载历史任务数（多文件同 taskId 合并计 1 次）优先排序，
// 无历史记录时严格回退预设 8 项，保证始终单行稳定展示。
export function resolveFrequentSites(records: readonly HistorySiteRecord[] = []): SupportedSiteItem[] {
  const counts = new Map<BrandName, number>();
  const seenTasks = new Set<string>();
  for (const record of records) {
    if (record.status && record.status !== "done") continue;
    const rawSite = (record.siteId ?? "").trim().toLowerCase() as BrandName;
    if (!SITE_BY_ID.has(rawSite)) continue;
    const taskKey = `${rawSite}:${record.taskId || record.id || ""}`;
    if (record.taskId || record.id) {
      if (seenTasks.has(taskKey)) continue;
      seenTasks.add(taskKey);
    }
    counts.set(rawSite, (counts.get(rawSite) ?? 0) + 1);
  }
  if (counts.size === 0) {
    return pickSites(PRESET_FREQUENT_IDS);
  }
  const presetRank = new Map<BrandName, number>(
    PRESET_FREQUENT_IDS.map((id, index) => [id, index]),
  );
  const ranked = [...ALL_HOME_SITES].sort((a, b) => {
    const diff = (counts.get(b.id) ?? 0) - (counts.get(a.id) ?? 0);
    if (diff !== 0) return diff;
    const ra = presetRank.get(a.id) ?? 100 + ALL_HOME_SITES.indexOf(a);
    const rb = presetRank.get(b.id) ?? 100 + ALL_HOME_SITES.indexOf(b);
    return ra - rb;
  });
  return ranked.slice(0, PRESET_FREQUENT_IDS.length);
}

export function getSitesForCategory(
  category: SiteCategoryId,
  records: readonly HistorySiteRecord[] = [],
): SupportedSiteItem[] {
  switch (category) {
    case "media":
      return pickSites(MEDIA_SITE_IDS);
    case "books":
      return pickSites(BOOK_SITE_IDS);
    case "cloud":
      return pickSites(CLOUD_SITE_IDS);
    default:
      return resolveFrequentSites(records);
  }
}
