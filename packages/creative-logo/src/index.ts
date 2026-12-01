/**
 * @mfetch/creative-logo-lab — 公开组件库入口（框架无关，可直接供未来 MFetch 前端包消费）
 */

export * from "./core/types";
export { DEFAULT_BRAND } from "./core/brand";
export { computeLogoAnchors } from "./core/anchors";
export { createArtworkLifecycle } from "./core/lifecycle";
export {
  SVG_NS,
  svgEl,
  setAttrs,
  clamp,
  lerp,
  smoothstep,
  easeOutCubic,
  easeInOutCubic,
  easeOutBack,
  easeOutElastic,
  radToDeg,
  quadPoint,
  cubicPoint,
  buildGearOutlinePath,
  computeGearCenterDistance,
  computeMeshedGearAngle,
  solveHorizontalSliderCrank,
  solveVerticalSliderCrank,
} from "./core/geometry";

import { createFilmProjectorArtwork } from "./artworks/film-projector";
import { createMediaFishingArtwork } from "./artworks/media-fishing";
import {
  createMechanicalLogoArtwork,
  MECHANICAL_CONFIG,
  solveMechanicalKinematics,
  type MechanicalKinematicsState,
} from "./artworks/mechanical-logo";
import { createHandwritingArtwork } from "./artworks/handwriting";
import {
  createBotanicalLogoArtwork,
  compileBotanicalModel,
  type CompiledBotanicalModel,
  type CompiledBranch,
  type CompiledLeaf,
  type CompiledBlossom,
} from "./artworks/botanical-logo";
import {
  createSplitFlapArtwork,
  SPLIT_FLAP_LAYOUT,
  SPLIT_FLAP_WHEEL,
  buildSplitFlapSchedules,
  computeSplitFlapSlots,
  evaluateSplitFlapModule,
  type SplitFlapGlyph,
  type SplitFlapModulePose,
  type ModuleSchedule,
  type ModuleSlotGeometry,
} from "./artworks/split-flap";
import {
  createSignalCaptureArtwork,
  buildSignalWordmarkSkeleton,
  buildSignalStrandPoints,
  evaluateFreeWavePoint,
  pointsToSvgPath,
  type SignalStrokeDef,
  type SignalStrokeSample,
  type SignalWordmarkSkeleton,
} from "./artworks/signal-capture";
import { createDarkroomPrintArtwork } from "./artworks/darkroom-print";
import { createOrigamiCourierArtwork } from "./artworks/origami-courier";
import {
  ORIGAMI_FLIGHT_PATH_D,
  ORIGAMI_GLYPHS,
  buildOrigamiWordLayout,
  evaluateOrigamiLetterAt,
  sampleOrigamiFlight,
  type FlightSample,
  type OrigamiGlyphDef,
  type OrigamiLetterSpec,
  type OrigamiSegmentPose,
  type OrigamiSegmentSpec,
} from "./artworks/origami-courier/math";
import type { ArtworkCatalogItem, ArtworkId, ArtworkInstance } from "./core/types";

export {
  createFilmProjectorArtwork,
  createMediaFishingArtwork,
  createMechanicalLogoArtwork,
  createHandwritingArtwork,
  createBotanicalLogoArtwork,
  createSplitFlapArtwork,
  createSignalCaptureArtwork,
  createDarkroomPrintArtwork,
  createOrigamiCourierArtwork,
  MECHANICAL_CONFIG,
  solveMechanicalKinematics,
  compileBotanicalModel,
  SPLIT_FLAP_LAYOUT,
  SPLIT_FLAP_WHEEL,
  buildSplitFlapSchedules,
  computeSplitFlapSlots,
  evaluateSplitFlapModule,
  buildSignalWordmarkSkeleton,
  buildSignalStrandPoints,
  evaluateFreeWavePoint,
  pointsToSvgPath,
  ORIGAMI_FLIGHT_PATH_D,
  ORIGAMI_GLYPHS,
  buildOrigamiWordLayout,
  evaluateOrigamiLetterAt,
  sampleOrigamiFlight,
};
export type {
  MechanicalKinematicsState,
  CompiledBotanicalModel,
  CompiledBranch,
  CompiledLeaf,
  CompiledBlossom,
  SplitFlapGlyph,
  SplitFlapModulePose,
  ModuleSchedule,
  ModuleSlotGeometry,
  SignalStrokeDef,
  SignalStrokeSample,
  SignalWordmarkSkeleton,
  FlightSample,
  OrigamiGlyphDef,
  OrigamiLetterSpec,
  OrigamiSegmentPose,
  OrigamiSegmentSpec,
};

export const ARTWORK_CATALOG: readonly ArtworkCatalogItem[] = [
  {
    id: "film-projector",
    num: "01",
    title: "Film Projector",
    zh: "电影放映机",
    hint: "点击放映机或字标重新播放启动对焦",
    factory: createFilmProjectorArtwork,
  },
  {
    id: "media-fishing",
    num: "02",
    title: "Media Fishing",
    zh: "媒体捕捞者",
    hint: "点击角色或字标触发一次完整捕捞（轮换音符/照片/视频/文件）",
    factory: createMediaFishingArtwork,
  },
  {
    id: "mechanical-logo",
    num: "03",
    title: "Mechanical Logo",
    zh: "机械字标",
    hint: "点击机械字标触发一次发条上链加速脉冲",
    factory: createMechanicalLogoArtwork,
  },
  {
    id: "handwriting",
    num: "04",
    title: "Handwriting",
    zh: "花体书写",
    hint: "点击字标重新欣赏 Parisienne 钢笔逐笔书写",
    factory: createHandwritingArtwork,
  },
  {
    id: "botanical-logo",
    num: "05",
    title: "Botanical Logo",
    zh: "草木成字",
    hint: "点击字标从第一颗种子重新萌发生长（单次生长完成后静止停帧）",
    factory: createBotanicalLogoArtwork,
  },
  {
    id: "split-flap",
    num: "06",
    title: "Split-Flap",
    zh: "机械翻页牌",
    hint: "点击字标触发从左到右波浪式翻牌刷新（完成后自动静止停帧）",
    factory: createSplitFlapArtwork,
  },
  {
    id: "signal-capture",
    num: "07",
    title: "Signal Capture",
    zh: "声波捕获",
    hint: "点击字标射入一束穿行信号脉冲扰动字形；重播则从自由波形重新折叠成字",
    factory: createSignalCaptureArtwork,
  },
  {
    id: "darkroom-print",
    num: "08",
    title: "Darkroom Print",
    zh: "暗房显影",
    hint: "点击相机或相纸触发重新闪光拍摄、侧向吐片与多区域显影（显影完成后自动停帧）",
    factory: createDarkroomPrintArtwork,
  },
  {
    id: "origami-courier",
    num: "09",
    title: "Origami Courier",
    zh: "折纸信使",
    hint: "点击字标重新起飞纸飞机并沿折痕展开程序化纸带字标（停驻后自动停帧）",
    factory: createOrigamiCourierArtwork,
  },
] as const;

export const ARTWORK_IDS: readonly ArtworkId[] = ARTWORK_CATALOG.map((item) => item.id);

export function isValidArtworkId(value: unknown): value is ArtworkId {
  return typeof value === "string" && ARTWORK_CATALOG.some((item) => item.id === value);
}

export function getArtworkCatalog(): readonly ArtworkCatalogItem[] {
  return ARTWORK_CATALOG;
}

export function getArtworkMeta(id: ArtworkId): ArtworkCatalogItem | undefined {
  return ARTWORK_CATALOG.find((item) => item.id === id);
}

export function createArtworkById(id: ArtworkId): ArtworkInstance {
  const found = ARTWORK_CATALOG.find((item) => item.id === id);
  if (!found) {
    throw new Error(`Unknown artwork id: ${String(id)}`);
  }
  return found.factory();
}
