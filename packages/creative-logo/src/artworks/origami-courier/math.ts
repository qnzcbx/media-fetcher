/**
 * 09 — Origami Courier / 折纸信使 纯数学模块
 *
 * 完整保留参考实现的程序化折纸纸带字形拓扑、斜接折痕计算与纸飞机贝塞尔飞行轨迹采样器，
 * 确保在浏览器与 jsdom 单元测试环境中均具有 100% 确定性几何与零断裂连接。
 */

import { clamp, cubicPoint, lerp, quadPoint, smoothstep } from "../../core/geometry";
import type { Point2D } from "../../core/types";

export type Vec2 = readonly [number, number];
export type EdgePair = readonly [Vec2, Vec2];

export interface OrigamiGlyphDef {
  readonly w: number;
  readonly s: readonly (readonly Vec2[])[];
}

export interface OrigamiSegmentSpec {
  readonly a: EdgePair;
  readonly b: EdgePair;
  readonly dir: Vec2;
  readonly k: number;
  readonly strokeLen: number;
  readonly lum: number;
}

export interface OrigamiLetterSpec {
  readonly char: string;
  readonly letterIndex: number;
  readonly x: number;
  readonly parts: readonly OrigamiSegmentSpec[];
}

export interface OrigamiSegmentPose {
  readonly pts: readonly [Vec2, Vec2, Vec2, Vec2];
  readonly foldPts: readonly [Vec2, Vec2, Vec2];
  readonly hingeA: Vec2;
  readonly hingeB: Vec2;
  readonly endA: Vec2;
  readonly opacity: number;
  readonly foldOpacity: number;
  readonly endEdge: EdgePair;
}

export interface FlightSample {
  readonly x: number;
  readonly y: number;
  readonly angleDeg: number;
}

/** 纸飞机精确飞行路径（与 media-logo-studies.html 完全一致） */
export const ORIGAMI_FLIGHT_PATH_D =
  "M-50 67C60 12 96 85 170 49S266 11 328 38S422 70 501 46Q522 39 538 42";

/** 折纸字形笔画骨架：每个笔画由共享折痕连接的真实纸带四边形构成 */
export const ORIGAMI_GLYPHS: Record<string, OrigamiGlyphDef> = {
  M: { w: 38, s: [[[0, 1], [0, 0], [0.5, 0.56], [1, 0], [1, 1]]] },
  E: { w: 29, s: [[[1, 0], [0, 0], [0, 1], [1, 1]], [[0, 0.5], [0.84, 0.5]]] },
  D: { w: 32, s: [[[0, 1], [0, 0], [0.6, 0], [1, 0.25], [1, 0.75], [0.6, 1], [0, 1]]] },
  I: { w: 13, s: [[[0.5, 0], [0.5, 1]]] },
  A: { w: 35, s: [[[0, 1], [0.5, 0], [1, 1]], [[0.22, 0.62], [0.78, 0.62]]] },
  F: { w: 28, s: [[[0, 1], [0, 0], [1, 0]], [[0, 0.5], [0.84, 0.5]]] },
  T: { w: 31, s: [[[0, 0], [1, 0]], [[0.5, 0], [0.5, 1]]] },
  C: { w: 31, s: [[[1, 0.14], [0.74, 0], [0.26, 0], [0, 0.23], [0, 0.77], [0.26, 1], [0.74, 1], [1, 0.86]]] },
  H: { w: 31, s: [[[0, 0], [0, 1]], [[0, 0.5], [1, 0.5]], [[1, 0], [1, 1]]] },
  R: { w: 32, s: [[[0, 1], [0, 0], [0.65, 0], [1, 0.18], [1, 0.34], [0.65, 0.5], [0, 0.5]], [[0.52, 0.5], [1, 1]]] },
};

export const vAdd = (a: Vec2, b: Vec2): Vec2 => [a[0] + b[0], a[1] + b[1]];
export const vSub = (a: Vec2, b: Vec2): Vec2 => [a[0] - b[0], a[1] - b[1]];
export const vMul = (a: Vec2, s: number): Vec2 => [a[0] * s, a[1] * s];
export const vDot = (a: Vec2, b: Vec2): number => a[0] * b[0] + a[1] * b[1];
export const vNorm = (a: Vec2): Vec2 => vMul(a, 1 / (Math.hypot(a[0], a[1]) || 1));
export const vPerp = (a: Vec2): Vec2 => [-a[1], a[0]];

export const formatPolyPoints = (pts: readonly Vec2[]): string =>
  pts.map(([x, y]) => `${Number(x.toFixed(3))},${Number(y.toFixed(3))}`).join(" ");

/**
 * 构建折纸字标的程序化多边形纸带拓扑（默认 MEDIA FETCHER，对自定义大写文本安全过滤可用字形）
 */
export function buildOrigamiWordLayout(rawWord = "MEDIA FETCHER"): readonly OrigamiLetterSpec[] {
  const upper = rawWord.trim().toUpperCase();
  const filtered = [...upper].filter((c) => c === " " || Boolean(ORIGAMI_GLYPHS[c])).join("");
  const word = filtered.replace(/\s+/g, " ").trim() || "MEDIA FETCHER";

  const sp = 14;
  const raw =
    [...word].reduce((sum, c) => sum + (c === " " ? 17 : (ORIGAMI_GLYPHS[c]?.w ?? 0) + sp), 0) - sp;
  const targetWidth = Math.min(487, Math.max(180, raw * 1.15));
  const scale = (word === "MEDIA FETCHER" ? 487 : targetWidth) / Math.max(1, raw);
  const actualWidth = raw * scale;
  const x0 = (600 - actualWidth) / 2;
  const half = 5.1;

  const letters: OrigamiLetterSpec[] = [];
  let cursorX = 0;
  let letterIndex = 0;

  for (const ch of word) {
    if (ch === " ") {
      cursorX += 17;
      continue;
    }
    const def = ORIGAMI_GLYPHS[ch];
    if (!def) continue;

    const parts: OrigamiSegmentSpec[] = [];
    for (const stroke of def.s) {
      const pts: Vec2[] = stroke.map((a) => [x0 + (cursorX + a[0] * def.w) * scale, 83 + a[1] * 62]);
      const dirs: Vec2[] = pts.slice(1).map((b, i) => vNorm(vSub(b, pts[i]!)));
      const ns: Vec2[] = dirs.map(vPerp);
      const edges: EdgePair[] = pts.map((a, i) => {
        let m: Vec2;
        if (i === 0) {
          m = vMul(ns[0]!, half);
        } else if (i === pts.length - 1) {
          m = vMul(ns[ns.length - 1]!, half);
        } else {
          const b = vNorm(vAdd(ns[i - 1]!, ns[i]!));
          m = vMul(b, Math.min(half * 1.9, half / Math.max(0.4, vDot(b, ns[i]!))));
        }
        return [vAdd(a, m), vSub(a, m)];
      });

      for (let k = 0; k < dirs.length; k++) {
        const dir = dirs[k]!;
        parts.push({
          a: edges[k]!,
          b: edges[k + 1]!,
          dir,
          k,
          strokeLen: dirs.length,
          lum: vDot(dir, [-0.7, -0.7]),
        });
      }
    }

    letters.push({
      char: ch,
      letterIndex: letterIndex++,
      x: x0 + cursorX * scale,
      parts,
    });
    cursorX += def.w + sp;
  }

  return letters;
}

/**
 * 计算单个字母在时刻 t 的全部连接纸面位姿（相邻面片共享折痕边 priorEdge，绝不产生裂缝或悬空）
 */
export function evaluateOrigamiLetterAt(
  letter: OrigamiLetterSpec,
  t: number,
): readonly OrigamiSegmentPose[] {
  const start = 0.7 + letter.letterIndex * 0.245;
  let priorEdge: EdgePair | null = null;
  const poses: OrigamiSegmentPose[] = [];

  for (let i = 0; i < letter.parts.length; i++) {
    const s = letter.parts[i]!;
    const u = smoothstep(start + i * 0.125, start + i * 0.125 + 0.38, t);
    const theta = (1 - u) * (Math.PI / 2);
    const v = Math.cos(theta);
    const a: EdgePair = s.k === 0 || !priorEdge ? s.a : priorEdge;
    const span = vSub(s.b[0], s.a[0]);
    const lift = Math.sin(theta) * Math.hypot(span[0], span[1]) * 0.12 * (i % 2 ? 1 : -1);
    const end: EdgePair = [
      vAdd(vAdd(a[0], vMul(vSub(s.b[0], s.a[0]), v)), [0, lift]),
      vAdd(vAdd(a[1], vMul(vSub(s.b[1], s.a[1]), v)), [0, lift]),
    ];
    priorEdge = end;

    const tip = vAdd(a[0], vMul(vSub(end[0], a[0]), 0.48));
    poses.push({
      pts: [a[0], end[0], end[1], a[1]],
      foldPts: [a[0], a[1], tip],
      hingeA: a[0],
      hingeB: a[1],
      endA: end[0],
      opacity: smoothstep(0, 0.12, u),
      foldOpacity: 0.45 + 0.15 * (1 - u),
      endEdge: end,
    });
  }

  return poses;
}

interface FlightLutPoint {
  readonly s: number;
  readonly x: number;
  readonly y: number;
}

function buildFlightPathLut(): readonly FlightLutPoint[] {
  const rawPts: Point2D[] = [];
  const samplesPerSeg = 64;

  // Seg 1: C 60 12, 96 85, 170 49 from (-50, 67)
  const c1: readonly [Point2D, Point2D, Point2D, Point2D] = [
    { x: -50, y: 67 },
    { x: 60, y: 12 },
    { x: 96, y: 85 },
    { x: 170, y: 49 },
  ];
  // Seg 2: S 266 11, 328 38 -> reflected P1 = (244, 13)
  const c2: readonly [Point2D, Point2D, Point2D, Point2D] = [
    { x: 170, y: 49 },
    { x: 244, y: 13 },
    { x: 266, y: 11 },
    { x: 328, y: 38 },
  ];
  // Seg 3: S 422 70, 501 46 -> reflected P1 = (390, 65)
  const c3: readonly [Point2D, Point2D, Point2D, Point2D] = [
    { x: 328, y: 38 },
    { x: 390, y: 65 },
    { x: 422, y: 70 },
    { x: 501, y: 46 },
  ];
  // Seg 4: Q 522 39, 538 42
  const q4: readonly [Point2D, Point2D, Point2D] = [
    { x: 501, y: 46 },
    { x: 522, y: 39 },
    { x: 538, y: 42 },
  ];

  const pushSeg = (fn: (u: number) => Point2D, includeZero: boolean): void => {
    for (let i = includeZero ? 0 : 1; i <= samplesPerSeg; i++) {
      rawPts.push(fn(i / samplesPerSeg));
    }
  };

  pushSeg((u) => cubicPoint(c1[0], c1[1], c1[2], c1[3], u), true);
  pushSeg((u) => cubicPoint(c2[0], c2[1], c2[2], c2[3], u), false);
  pushSeg((u) => cubicPoint(c3[0], c3[1], c3[2], c3[3], u), false);
  pushSeg((u) => quadPoint(q4[0], q4[1], q4[2], u), false);

  const lut: FlightLutPoint[] = [];
  let acc = 0;
  for (let i = 0; i < rawPts.length; i++) {
    const cur = rawPts[i]!;
    if (i > 0) {
      const prev = rawPts[i - 1]!;
      acc += Math.hypot(cur.x - prev.x, cur.y - prev.y);
    }
    lut.push({ s: acc, x: cur.x, y: cur.y });
  }
  return lut;
}

const FLIGHT_LUT = buildFlightPathLut();
export const FLIGHT_TOTAL_LENGTH = FLIGHT_LUT[FLIGHT_LUT.length - 1]?.s ?? 1;

function samplePointAtArcLength(dist: number): Point2D {
  const target = clamp(dist, 0, FLIGHT_TOTAL_LENGTH);
  let lo = 0;
  let hi = FLIGHT_LUT.length - 1;
  while (lo + 1 < hi) {
    const mid = (lo + hi) >> 1;
    if (FLIGHT_LUT[mid]!.s <= target) lo = mid;
    else hi = mid;
  }
  const a = FLIGHT_LUT[lo]!;
  const b = FLIGHT_LUT[hi]!;
  const span = Math.max(1e-6, b.s - a.s);
  const u = clamp((target - a.s) / span, 0, 1);
  return { x: lerp(a.x, b.x, u), y: lerp(a.y, b.y, u) };
}

/** 根据归一化进度 f ∈ [0, 1] 采样纸飞机精确位置与切线航向角 */
export function sampleOrigamiFlight(f: number): FlightSample {
  const dist = FLIGHT_TOTAL_LENGTH * clamp(f, 0, 1);
  const pt = samplePointAtArcLength(dist);
  const next = samplePointAtArcLength(Math.min(FLIGHT_TOTAL_LENGTH, dist + 1));
  const prev = samplePointAtArcLength(Math.max(0, dist - 1));
  const angleDeg = (Math.atan2(next.y - prev.y, next.x - prev.x) * 180) / Math.PI;
  return { x: pt.x, y: pt.y, angleDeg };
}
