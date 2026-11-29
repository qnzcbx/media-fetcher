// 非敏感 UI 偏好的纯函数定义，供 localStorage 与单元测试共用。
import {
  DEFAULT_CREATIVE_LOGO_ARTWORK,
  DEFAULT_CREATIVE_LOGO_MODE,
  isCreativeLogoArtworkId,
  isCreativeLogoMode,
  type CreativeLogoArtworkId,
  type CreativeLogoMode,
} from "./creativeLogo";

export type { CreativeLogoArtworkId, CreativeLogoMode } from "./creativeLogo";
export type ThemePreference = "light" | "dark" | "system";
export type ResolvedTheme = "light" | "dark";
export type AudioFormat = "original" | "m4a" | "mp3";
export type CloseBehavior = "ask" | "tray" | "quit";

export type Preferences = {
  downloadDirectory: string;
  theme: ThemePreference;
  creativeLogoMode: CreativeLogoMode;
  creativeLogoArtwork: CreativeLogoArtworkId;
  defaultAudioFormat: AudioFormat;
  autoDetectClipboard: boolean;
  closeBehavior: CloseBehavior;
  downloadNotifications: boolean;
};

export const PREFERENCES_STORAGE_KEY = "media-fetcher.preferences.v1";

export const DEFAULT_PREFERENCES: Preferences = {
  downloadDirectory: "",
  theme: "system",
  creativeLogoMode: DEFAULT_CREATIVE_LOGO_MODE,
  creativeLogoArtwork: DEFAULT_CREATIVE_LOGO_ARTWORK,
  defaultAudioFormat: "m4a",
  autoDetectClipboard: true,
  closeBehavior: "ask",
  downloadNotifications: true,
};

const THEME_PREFERENCES: readonly ThemePreference[] = ["light", "dark", "system"];
const AUDIO_FORMATS: readonly AudioFormat[] = ["original", "m4a", "mp3"];
const CLOSE_BEHAVIORS: readonly CloseBehavior[] = ["ask", "tray", "quit"];

const isThemePreference = (value: unknown): value is ThemePreference =>
  typeof value === "string" && THEME_PREFERENCES.includes(value as ThemePreference);

const isAudioFormat = (value: unknown): value is AudioFormat =>
  typeof value === "string" && AUDIO_FORMATS.includes(value as AudioFormat);

const isCloseBehavior = (value: unknown): value is CloseBehavior =>
  typeof value === "string" && CLOSE_BEHAVIORS.includes(value as CloseBehavior);

// 逐字段校验：无效字段回退默认值，合法字段继续保留。
export const normalizePreferences = (value: unknown): Preferences => {
  const record = (value && typeof value === "object" ? value : {}) as Record<string, unknown>;
  return {
    downloadDirectory: typeof record.downloadDirectory === "string" && !record.downloadDirectory.includes("\0") && (record.downloadDirectory === "" || /^(?:[a-z]:[\\/]|\\\\[^\\]+\\[^\\]+|\/)/i.test(record.downloadDirectory)) ? record.downloadDirectory : "",
    theme: isThemePreference(record.theme) ? record.theme : DEFAULT_PREFERENCES.theme,
    creativeLogoMode: isCreativeLogoMode(record.creativeLogoMode)
      ? record.creativeLogoMode
      : DEFAULT_PREFERENCES.creativeLogoMode,
    creativeLogoArtwork: isCreativeLogoArtworkId(record.creativeLogoArtwork)
      ? record.creativeLogoArtwork
      : DEFAULT_PREFERENCES.creativeLogoArtwork,
    defaultAudioFormat: isAudioFormat(record.defaultAudioFormat)
      ? record.defaultAudioFormat
      : DEFAULT_PREFERENCES.defaultAudioFormat,
    autoDetectClipboard:
      typeof record.autoDetectClipboard === "boolean"
        ? record.autoDetectClipboard
        : DEFAULT_PREFERENCES.autoDetectClipboard,
    closeBehavior: isCloseBehavior(record.closeBehavior)
      ? record.closeBehavior
      : DEFAULT_PREFERENCES.closeBehavior,
    downloadNotifications:
      typeof record.downloadNotifications === "boolean"
        ? record.downloadNotifications
        : DEFAULT_PREFERENCES.downloadNotifications,
  };
};

// 存储内容缺失、损坏或解码失败时安全回退默认值。
export const parsePreferences = (raw: string | null): Preferences => {
  if (!raw) return { ...DEFAULT_PREFERENCES };
  try {
    return normalizePreferences(JSON.parse(raw));
  } catch {
    return { ...DEFAULT_PREFERENCES };
  }
};

// System 模式跟随系统配色，手动模式不受系统变化影响。
export const resolveTheme = (
  preference: ThemePreference,
  systemDark: boolean,
): ResolvedTheme => {
  if (preference === "system") return systemDark ? "dark" : "light";
  return preference;
};
