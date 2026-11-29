/**
 * 草木成字（Botanical Logo）纯数学与程序化植物几何引擎（零框架、零 DOM 依赖）
 *
 * 提供：
 * - 分段三次 Bézier 路径弧长重采样、切线与法线求解（支持确定性 renderAt 与 jsdom 单测）
 * - 变宽有机藤蔓闭合轮廓（根部粗壮 -> 枝条渐细 -> 嫩梢尖端柔软收尖）
 * - 父子分枝与叶片/花苞严格时间与空间依赖编译器（保证子枝与叶片绝不提前悬空出现）
 * - 程序化不对称叶片、叶柄、中脉与五瓣小花构造
 */

import { clamp, cubicPoint, easeOutCubic, lerp } from "../../core/geometry";
import type { Point2D } from "../../core/types";

export interface CubicSegment {
  readonly p0: Point2D;
  readonly p1: Point2D;
  readonly p2: Point2D;
  readonly p3: Point2D;
}

export interface PathSample {
  readonly x: number;
  readonly y: number;
  readonly tx: number;
  readonly ty: number;
  readonly nx: number;
  readonly ny: number;
  readonly dist: number;
  readonly u: number;
}

export interface SampledVinePath {
  readonly samples: readonly PathSample[];
  readonly totalLength: number;
  readonly startPoint: Point2D;
  readonly endPoint: Point2D;
  readonly sampleAt: (u: number) => PathSample;
  readonly centerlineD: string;
}

/** 固定种子伪随机数发生器（Mulberry32），确保重播与多端截图严格一致 */
export function createSeededRng(seed: number): () => number {
  let state = seed >>> 0;
  return () => {
    state = (state + 0x6d2b79f5) >>> 0;
    let t = Math.imul(state ^ (state >>> 15), 1 | state);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

/** 将平滑点列转换为 Catmull-Rom 等价的三次 Bézier 路径段 */
export function pointsToSmoothCubics(points: readonly Point2D[], tension = 0.42): CubicSegment[] {
  if (points.length < 2) return [];
  const segs: CubicSegment[] = [];
  const n = points.length;
  for (let i = 0; i < n - 1; i++) {
    const pPrev = points[Math.max(0, i - 1)]!;
    const p0 = points[i]!;
    const p1 = points[i + 1]!;
    const pNext = points[Math.min(n - 1, i + 2)]!;

    const c1: Point2D = {
      x: p0.x + ((p1.x - pPrev.x) * tension) / 3,
      y: p0.y + ((p1.y - pPrev.y) * tension) / 3,
    };
    const c2: Point2D = {
      x: p1.x - ((pNext.x - p0.x) * tension) / 3,
      y: p1.y - ((pNext.y - p0.y) * tension) / 3,
    };
    segs.push({ p0, p1: c1, p2: c2, p3: p1 });
  }
  return segs;
}

/** 构造弧长参数化采样路径（精确切线、法线与任意 u∈[0,1] 插值） */
export function buildSampledVinePath(
  segments: readonly CubicSegment[],
  stepsPerSegment = 18,
): SampledVinePath {
  const rawPts: Point2D[] = [];
  for (let s = 0; s < segments.length; s++) {
    const seg = segments[s]!;
    const startIdx = s === 0 ? 0 : 1;
    for (let i = startIdx; i <= stepsPerSegment; i++) {
      rawPts.push(cubicPoint(seg.p0, seg.p1, seg.p2, seg.p3, i / stepsPerSegment));
    }
  }

  if (rawPts.length < 2) {
    const fallback: PathSample = { x: 0, y: 0, tx: 1, ty: 0, nx: 0, ny: 1, dist: 0, u: 0 };
    return {
      samples: [fallback],
      totalLength: 0,
      startPoint: { x: 0, y: 0 },
      endPoint: { x: 0, y: 0 },
      sampleAt: () => fallback,
      centerlineD: "M 0 0",
    };
  }

  const cumDist: number[] = [0];
  let total = 0;
  for (let i = 1; i < rawPts.length; i++) {
    const a = rawPts[i - 1]!;
    const b = rawPts[i]!;
    total += Math.hypot(b.x - a.x, b.y - a.y);
    cumDist.push(total);
  }
  const safeTotal = Math.max(0.0001, total);

  const samples: PathSample[] = rawPts.map((pt, i) => {
    const prev = rawPts[Math.max(0, i - 1)]!;
    const next = rawPts[Math.min(rawPts.length - 1, i + 1)]!;
    const dx = next.x - prev.x;
    const dy = next.y - prev.y;
    const len = Math.hypot(dx, dy) || 1;
    const tx = dx / len;
    const ty = dy / len;
    const dist = cumDist[i] ?? 0;
    return {
      x: pt.x,
      y: pt.y,
      tx,
      ty,
      nx: -ty,
      ny: tx,
      dist,
      u: dist / safeTotal,
    };
  });

  function sampleAt(uRaw: number): PathSample {
    const u = clamp(uRaw, 0, 1);
    if (u <= 0) return samples[0]!;
    if (u >= 1) return samples[samples.length - 1]!;

    // 二分查找所在弧长区间
    let lo = 0;
    let hi = samples.length - 1;
    while (lo + 1 < hi) {
      const mid = (lo + hi) >> 1;
      if (samples[mid]!.u <= u) lo = mid;
      else hi = mid;
    }
    const a = samples[lo]!;
    const b = samples[hi]!;
    const span = Math.max(0.00001, b.u - a.u);
    const f = clamp((u - a.u) / span, 0, 1);
    const txRaw = lerp(a.tx, b.tx, f);
    const tyRaw = lerp(a.ty, b.ty, f);
    const tLen = Math.hypot(txRaw, tyRaw) || 1;
    const tx = txRaw / tLen;
    const ty = tyRaw / tLen;
    return {
      x: lerp(a.x, b.x, f),
      y: lerp(a.y, b.y, f),
      tx,
      ty,
      nx: -ty,
      ny: tx,
      dist: lerp(a.dist, b.dist, f),
      u,
    };
  }

  const centerlineD = segments
    .map((seg, idx) => {
      const prefix = idx === 0 ? `M ${seg.p0.x.toFixed(1)} ${seg.p0.y.toFixed(1)} ` : "";
      return `${prefix}C ${seg.p1.x.toFixed(1)} ${seg.p1.y.toFixed(1)} ${seg.p2.x.toFixed(1)} ${seg.p2.y.toFixed(1)} ${seg.p3.x.toFixed(1)} ${seg.p3.y.toFixed(1)}`;
    })
    .join(" ");

  return {
    samples,
    totalLength: total,
    startPoint: rawPts[0]!,
    endPoint: rawPts[rawPts.length - 1]!,
    sampleAt,
    centerlineD,
  };
}

/** 植物生长缓动：起势略蓄力、中段流畅舒展、末梢自然放缓 */
export function botanicalGrowthEase(rawU: number): number {
  const x = clamp(rawU, 0, 1);
  // 混合 smoothstep 与 easeOutCubic，呈现自然抽芽加速与柔缓停笔
  const smooth = x * x * (3 - 2 * x);
  const out = 1 - Math.pow(1 - x, 2.35);
  return lerp(smooth, out, 0.42);
}

/** 二分求 botanicalGrowthEase 的反函数：精确换算父枝条抵达锚点 u 所需的归一化时间 */
export function inverseBotanicalGrowthEase(targetU: number): number {
  const target = clamp(targetU, 0, 1);
  if (target <= 0) return 0;
  if (target >= 1) return 1;
  let lo = 0;
  let hi = 1;
  for (let i = 0; i < 20; i++) {
    const mid = (lo + hi) * 0.5;
    if (botanicalGrowthEase(mid) < target) lo = mid;
    else hi = mid;
  }
  return (lo + hi) * 0.5;
}

/**
 * 动态生成变宽藤蔓闭合轮廓（SVG path `d`）：
 * - 随生长进度 progress ∈ (0, 1] 动态增粗成熟基部，同时生长尖端永远收细为柔软嫩梢
 * - 使用微幅有机宽度起伏表现真实植物茎节感
 */
export function buildTaperedVineRibbon(
  path: SampledVinePath,
  progress: number,
  startWidth: number,
  endWidth: number,
  options: { readonly tipTaper?: number; readonly nodeWave?: number; readonly segments?: number } = {},
): string {
  const p = clamp(progress, 0, 1);
  if (p <= 0.008) return "";

  const tipTaper = options.tipTaper ?? 0.36;
  const nodeWave = options.nodeWave ?? 0.06;
  const maxSegs = options.segments ?? Math.max(12, Math.min(54, Math.ceil(path.totalLength / 5.5)));
  const count = Math.max(4, Math.ceil(maxSegs * p));

  // 随着枝条成熟，基部从幼芽略微增粗至成熟粗细
  const maturity = 0.58 + 0.42 * easeOutCubic(p);
  const leftPts: string[] = [];
  const rightPts: string[] = [];

  for (let i = 0; i <= count; i++) {
    const frac = i / count; // 0 = 根部, 1 = 当前生长尖端
    const u = frac * p;
    const s = path.sampleAt(u);

    // 整体从 startWidth 向 endWidth 线性/缓变过渡，同时末端尖部柔和收尖
    const baseProfile = lerp(startWidth, endWidth, Math.pow(u, 0.85)) * maturity;
    const tipSharpness = frac > 0.82 ? lerp(1, tipTaper, (frac - 0.82) / 0.18) : 1;
    // 微弱茎节起伏（保持字形清晰稳定）
    const organicPulse = 1 + Math.sin(u * Math.PI * 5.0) * nodeWave;
    const halfW = Math.max(0.28, (baseProfile * tipSharpness * organicPulse) * 0.5);

    const lx = s.x + s.nx * halfW;
    const ly = s.y + s.ny * halfW;
    const rx = s.x - s.nx * halfW;
    const ry = s.y - s.ny * halfW;

    leftPts.push(`${lx.toFixed(2)} ${ly.toFixed(2)}`);
    rightPts.push(`${rx.toFixed(2)} ${ry.toFixed(2)}`);
  }

  // 柔软圆润的嫩梢尖端闭合
  const tipSample = path.sampleAt(p);
  const tipExtend = Math.max(0.6, Math.min(2.4, endWidth * 0.6));
  const tipApexX = (tipSample.x + tipSample.tx * tipExtend).toFixed(2);
  const tipApexY = (tipSample.y + tipSample.ty * tipExtend).toFixed(2);

  // 根部圆润起点（与父枝完美衔接无裂缝）
  const rootSample = path.sampleAt(0);
  const rootBack = Math.max(0.4, startWidth * 0.28);
  const rootCapX = (rootSample.x - rootSample.tx * rootBack).toFixed(2);
  const rootCapY = (rootSample.y - rootSample.ty * rootBack).toFixed(2);

  const rightReversed = rightPts.reverse();
  return (
    `M ${leftPts[0]}` +
    leftPts.slice(1).map((pt) => ` L ${pt}`).join("") +
    ` Q ${tipApexX} ${tipApexY} ${rightReversed[0]}` +
    rightReversed.slice(1).map((pt) => ` L ${pt}`).join("") +
    ` Q ${rootCapX} ${rootCapY} ${leftPts[0]} Z`
  );
}

/** 构造程序化不对称自然叶片（含短叶柄与叶中脉路径，局部坐标系下叶柄起点在 (0, 0)，叶尖朝 +X） */
export interface LeafPaths {
  readonly petioleD: string;
  readonly bladeD: string;
  readonly midribD: string;
}

export function buildBotanicalLeafPaths(length: number, width: number, asymmetry = 0.14): LeafPaths {
  const petioleLen = Math.max(2.2, length * 0.24);
  const bladeLen = Math.max(4.5, length * 0.78);
  const halfW = width * 0.5;
  const x0 = petioleLen;
  const xTip = petioleLen + bladeLen;

  // 轻微不对称曲线：上侧叶缘略丰满，下侧叶缘略修长，呈现真实自然形态
  const topW = halfW * (1 + asymmetry);
  const botW = halfW * (1 - asymmetry * 0.65);
  const bendY = asymmetry * width * 0.28;

  const petioleD = `M 0 0 Q ${(petioleLen * 0.55).toFixed(2)} ${(bendY * 0.4).toFixed(2)} ${x0.toFixed(2)} 0`;
  const bladeD =
    `M ${x0.toFixed(2)} 0` +
    ` C ${(x0 + bladeLen * 0.24).toFixed(2)} ${(-topW * 1.12).toFixed(2)}` +
    ` ${(x0 + bladeLen * 0.68).toFixed(2)} ${(-topW * 0.82 + bendY).toFixed(2)}` +
    ` ${xTip.toFixed(2)} ${bendY.toFixed(2)}` +
    ` C ${(x0 + bladeLen * 0.66).toFixed(2)} ${(botW * 0.92 + bendY).toFixed(2)}` +
    ` ${(x0 + bladeLen * 0.24).toFixed(2)} ${(botW * 1.05).toFixed(2)}` +
    ` ${x0.toFixed(2)} 0 Z`;

  const midribD = `M ${x0.toFixed(2)} 0 Q ${(x0 + bladeLen * 0.52).toFixed(2)} ${(bendY * 0.35).toFixed(2)} ${(xTip - bladeLen * 0.14).toFixed(2)} ${(bendY * 0.88).toFixed(2)}`;

  return { petioleD, bladeD, midribD };
}

/** 构造精致小型五瓣植物花朵路径（以原点为中心，克制尺寸 r ≈ 3.8..5.5） */
export function buildSmallBlossomPetals(radius: number, petals = 5): readonly string[] {
  const paths: string[] = [];
  for (let i = 0; i < petals; i++) {
    const a = (i * Math.PI * 2) / petals - Math.PI / 2;
    const aL = a - 0.36;
    const aR = a + 0.36;
    const rMid = radius * 0.74;
    const tipX = Math.cos(a) * radius;
    const tipY = Math.sin(a) * radius;
    const c1x = Math.cos(aL) * rMid;
    const c1y = Math.sin(aL) * rMid;
    const c2x = Math.cos(aR) * rMid;
    const c2y = Math.sin(aR) * rMid;
    paths.push(
      `M 0 0 Q ${c1x.toFixed(2)} ${c1y.toFixed(2)} ${tipX.toFixed(2)} ${tipY.toFixed(2)} Q ${c2x.toFixed(2)} ${c2y.toFixed(2)} 0 0 Z`,
    );
  }
  return paths;
}
