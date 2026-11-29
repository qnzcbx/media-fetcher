/**
 * 轻量 Logo Anchors（字标锚点）系统：
 * 根据品牌配置与可选实测边界框推导相对几何锚点，避免角色落座与机械连接完全写死为画布坐标。
 */

import { DEFAULT_BRAND } from "./brand";
import type { AnchorLayoutOptions, BrandConfig, LogoAnchors } from "./types";

export function computeLogoAnchors(
  brand: BrandConfig = DEFAULT_BRAND,
  layout: AnchorLayoutOptions = {},
): LogoAnchors {
  const name = (brand.name || DEFAULT_BRAND.name).trim() || DEFAULT_BRAND.name;
  const vbW = brand.viewBox.width || 600;
  const vbH = brand.viewBox.height || 200;
  const fontSize = layout.fontSize ?? 58;
  const baseline = layout.baseline ?? brand.baseline ?? 132;
  const alignCenterX = layout.centerX ?? vbW / 2;

  const estCharRatio = layout.charWidthRatio ?? 0.56;
  const width =
    layout.measuredBox?.width ??
    Math.min(vbW * 0.86, name.length * fontSize * estCharRatio);
  const height = layout.measuredBox?.height ?? fontSize * 0.92;
  const left = layout.measuredBox?.x ?? alignCenterX - width / 2;
  const top = layout.measuredBox?.y ?? baseline - fontSize * 0.74;
  const right = left + width;
  const bottom = top + height;

  const chars = [...name];
  const spaceIndex = chars.indexOf(" ");
  const normX = (idx: number): number =>
    left + ((idx + 0.5) / Math.max(chars.length, 1)) * width;

  const tallIdx =
    spaceIndex >= 0 && spaceIndex + 1 < chars.length
      ? spaceIndex + 1
      : Math.floor(chars.length * 0.45);
  const leftWordMidIdx =
    spaceIndex > 0 ? Math.floor(spaceIndex * 0.5) : Math.floor(chars.length * 0.25);
  const rightWordMidIdx =
    spaceIndex > 0
      ? spaceIndex + 1 + Math.floor((chars.length - spaceIndex - 1) * 0.5)
      : Math.floor(chars.length * 0.72);

  return {
    name,
    chars,
    viewBox: { width: vbW, height: vbH },
    baseline,
    capLine: baseline - fontSize * 0.72,
    xHeightLine: baseline - fontSize * 0.48,
    descenderLine: baseline + fontSize * 0.2,
    box: {
      x: left,
      y: top,
      width,
      height,
      right,
      bottom,
      cx: left + width / 2,
      cy: top + height / 2,
    },
    seat: { x: normX(tallIdx), y: baseline - fontSize * 0.72, charIndex: tallIdx },
    gapBay: {
      x: spaceIndex >= 0 ? normX(spaceIndex) : right + 28,
      y: baseline + 30,
    },
    leftHub: { x: normX(leftWordMidIdx), y: baseline - fontSize * 0.34 },
    rightHub: { x: normX(rightWordMidIdx), y: baseline - fontSize * 0.34 },
    charX: normX,
  };
}
