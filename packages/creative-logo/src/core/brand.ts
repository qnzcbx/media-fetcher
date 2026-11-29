/**
 * 默认品牌字标配置：暂用 Media Fetcher 与中文副标题“媒体获取器”。
 */

import type { BrandConfig } from "./types";

export const DEFAULT_BRAND: BrandConfig = Object.freeze({
  name: "Media Fetcher",
  subtitle: "媒体获取器",
  viewBox: Object.freeze({ width: 600, height: 200 }),
  scriptFont: "'Parisienne', Georgia, 'Times New Roman', cursive",
  displayFont: "'Georgia', 'Times New Roman', serif",
  geometricFont: "'Trebuchet MS', 'Segoe UI', system-ui, sans-serif",
  monoFont: "'Consolas', 'Courier New', monospace",
  letterSpacing: 0,
  baseline: 132,
});
