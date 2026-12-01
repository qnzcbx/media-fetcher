import type { ArtworkId } from "@mfetch/creative-logo";

export type CreativeLogoMode = "daily" | "random" | "fixed" | "static";
export type CreativeLogoArtworkId = ArtworkId;

export interface CreativeLogoOption {
  readonly id: CreativeLogoArtworkId;
  readonly label: string;
  readonly idleKind: "continuous" | "static-after-entrance";
}

/** 正式首页可用的稳定作品 ID 与中文名称（不依赖数组下标持久化） */
export const CREATIVE_LOGO_OPTIONS: readonly CreativeLogoOption[] = [
  { id: "film-projector", label: "电影放映机", idleKind: "continuous" },
  { id: "media-fishing", label: "媒体捕捞者", idleKind: "continuous" },
  { id: "mechanical-logo", label: "机械字标", idleKind: "continuous" },
  { id: "handwriting", label: "花体书写", idleKind: "static-after-entrance" },
  { id: "botanical-logo", label: "草木成字", idleKind: "static-after-entrance" },
  { id: "split-flap", label: "机械翻页牌", idleKind: "static-after-entrance" },
  { id: "signal-capture", label: "声波捕获", idleKind: "static-after-entrance" },
  { id: "darkroom-print", label: "暗房显影", idleKind: "static-after-entrance" },
  { id: "origami-courier", label: "折纸信使", idleKind: "static-after-entrance" },
] as const;

export const CREATIVE_LOGO_IDS: readonly CreativeLogoArtworkId[] = CREATIVE_LOGO_OPTIONS.map(
  (item) => item.id,
);

export const CREATIVE_LOGO_MODES: readonly { value: CreativeLogoMode; label: string }[] = [
  { value: "daily", label: "每日轮换" },
  { value: "random", label: "每次启动随机" },
  { value: "fixed", label: "固定作品" },
  { value: "static", label: "静态字标" },
] as const;

export const DEFAULT_CREATIVE_LOGO_MODE: CreativeLogoMode = "daily";
export const DEFAULT_CREATIVE_LOGO_ARTWORK: CreativeLogoArtworkId = "film-projector";

/** 自动入场重播的默认冷却时长（10 秒） */
export const AUTO_REPLAY_COOLDOWN_MS = 10_000;

export const isCreativeLogoMode = (value: unknown): value is CreativeLogoMode =>
  value === "daily" || value === "random" || value === "fixed" || value === "static";

export const isCreativeLogoArtworkId = (value: unknown): value is CreativeLogoArtworkId =>
  typeof value === "string" && CREATIVE_LOGO_IDS.includes(value as CreativeLogoArtworkId);

/** 返回用户本地自然日键（YYYY-MM-DD），不依赖网络或外部服务 */
export const getLocalDateKey = (date: Date = new Date()): string => {
  const y = date.getFullYear();
  const m = String(date.getMonth() + 1).padStart(2, "0");
  const d = String(date.getDate()).padStart(2, "0");
  return `${y}-${m}-${d}`;
};

/**
 * 基于用户本地自然日的确定性作品轮换映射（周期自动随正式作品数量扩展）。
 * 使用 Date.UTC(year, month, day) 计算整数日序，免疫夏令时 23/25 小时边界偏移。
 */
export const pickDailyArtworkId = (date: Date = new Date()): CreativeLogoArtworkId => {
  const utcDay = Math.floor(
    Date.UTC(date.getFullYear(), date.getMonth(), date.getDate()) / 86_400_000,
  );
  const index = ((utcDay % CREATIVE_LOGO_IDS.length) + CREATIVE_LOGO_IDS.length) % CREATIVE_LOGO_IDS.length;
  return CREATIVE_LOGO_IDS[index] ?? DEFAULT_CREATIVE_LOGO_ARTWORK;
};

/** 单次应用启动随机挑选一个作品（外部可注入 rng 供确定性单测） */
export const pickRandomArtworkId = (rng: () => number = Math.random): CreativeLogoArtworkId => {
  const raw = rng();
  const clamped = Number.isFinite(raw) ? Math.min(0.999999999, Math.max(0, raw)) : 0;
  const index = Math.floor(clamped * CREATIVE_LOGO_IDS.length);
  return CREATIVE_LOGO_IDS[index] ?? DEFAULT_CREATIVE_LOGO_ARTWORK;
};

export interface ResolveCreativeLogoInput {
  readonly mode: CreativeLogoMode;
  readonly fixedArtwork: CreativeLogoArtworkId;
  readonly sessionRandomArtwork: CreativeLogoArtworkId;
  readonly date?: Date;
}

export type ResolvedCreativeLogo =
  | { readonly kind: "static"; readonly artworkId: null; readonly dateKey: string }
  | { readonly kind: "artwork"; readonly artworkId: CreativeLogoArtworkId; readonly dateKey: string };

/**
 * 纯函数解析当前应当展示的首页字标。
 * 未知或损坏的作品 ID 均安全回退，绝不抛错。
 */
export const resolveCreativeLogo = (input: ResolveCreativeLogoInput): ResolvedCreativeLogo => {
  const dateKey = getLocalDateKey(input.date);
  if (input.mode === "static") {
    return { kind: "static", artworkId: null, dateKey };
  }
  if (input.mode === "fixed") {
    const id = isCreativeLogoArtworkId(input.fixedArtwork)
      ? input.fixedArtwork
      : DEFAULT_CREATIVE_LOGO_ARTWORK;
    return { kind: "artwork", artworkId: id, dateKey };
  }
  if (input.mode === "random") {
    const id = isCreativeLogoArtworkId(input.sessionRandomArtwork)
      ? input.sessionRandomArtwork
      : DEFAULT_CREATIVE_LOGO_ARTWORK;
    return { kind: "artwork", artworkId: id, dateKey };
  }
  return {
    kind: "artwork",
    artworkId: pickDailyArtworkId(input.date),
    dateKey,
  };
};

export interface AutoReplayGate {
  /** 记录一次自动入场播放时间 */
  record(nowMs?: number): void;
  /** 检查当前是否已过冷却期 */
  canTrigger(nowMs?: number): boolean;
  /** 若已过冷却期则消费并更新时间戳，返回 true；否则返回 false */
  tryConsume(nowMs?: number): boolean;
  /** 重置冷却状态（如切换了新作品） */
  reset(): void;
}

/**
 * 自动入场重播短时间冷却门控（默认 10 秒）。
 * 仅作用于自动入场事件（返回首页 / 托盘恢复 / 最小化恢复），不限制用户主动点击字标或手动切换作品。
 */
export const createAutoReplayGate = (
  cooldownMs: number = AUTO_REPLAY_COOLDOWN_MS,
): AutoReplayGate => {
  let lastTriggeredAt: number | null = null;
  const safeCooldown = Math.max(0, cooldownMs);

  return {
    record(nowMs: number = Date.now()) {
      lastTriggeredAt = nowMs;
    },
    canTrigger(nowMs: number = Date.now()) {
      return lastTriggeredAt === null || nowMs - lastTriggeredAt >= safeCooldown;
    },
    tryConsume(nowMs: number = Date.now()) {
      if (lastTriggeredAt !== null && nowMs - lastTriggeredAt < safeCooldown) {
        return false;
      }
      lastTriggeredAt = nowMs;
      return true;
    },
    reset() {
      lastTriggeredAt = null;
    },
  };
};
