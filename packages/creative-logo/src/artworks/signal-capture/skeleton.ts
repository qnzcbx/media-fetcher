/**
 * 07 — Signal Capture / 声波捕获 品牌字形骨架与等弧长信号采样器（纯数学，框架无关）
 *
 * 针对 MEDIA FETCHER（12 个大写字符）手工规划清晰的信号中心骨架路径：
 * - 不直接渲染普通字体，所有字母由可变形的程序化信号线束构造
 * - 每条笔画均做等弧长重采样（返回坐标、切线与法线），支持：
 *   1. 自由波形 <-> 目标字形路径逐点形变插值（Phase 1 -> Phase 4）
 *   2. 方向 A（连续折线）/ 方向 B（多相位波形线束）/ 方向 C（蛇形扫描折叠）静态构字生成
 *   3. 点击后从左向右穿行的实时信号脉冲扰动
 */

import { clamp, lerp } from "../../core/geometry";
import type { Point2D } from "../../core/types";

export interface SignalStrokeSample {
  readonly x: number;
  readonly y: number;
  readonly tx: number;
  readonly ty: number;
  readonly nx: number;
  readonly ny: number;
  readonly u: number;
}

export interface SignalStrokeDef {
  readonly id: string;
  readonly letterIndex: number;
  readonly letter: string;
  readonly word: 1 | 2;
  /** 笔画在字母中的中心 X（用于从左到右折叠与点击脉冲相位） */
  readonly centerX: number;
  readonly points: readonly Point2D[];
  readonly samples: readonly SignalStrokeSample[];
  readonly totalLength: number;
}

export interface SignalWordmarkSkeleton {
  readonly strokes: readonly SignalStrokeDef[];
  readonly bounds: { readonly x: number; readonly y: number; readonly width: number; readonly height: number };
  readonly centerY: number;
}

const pt = (x: number, y: number): Point2D => ({ x, y });

/** 对多段折线做等弧长重采样，计算平滑切线与法线 */
export function resamplePolyline(rawPoints: readonly Point2D[], sampleCount: number): {
  readonly samples: readonly SignalStrokeSample[];
  readonly totalLength: number;
} {
  if (rawPoints.length < 2) {
    const p = rawPoints[0] ?? { x: 0, y: 0 };
    return {
      samples: [{ x: p.x, y: p.y, tx: 1, ty: 0, nx: 0, ny: 1, u: 0 }],
      totalLength: 0,
    };
  }

  const cum: number[] = [0];
  let total = 0;
  for (let i = 1; i < rawPoints.length; i++) {
    const a = rawPoints[i - 1]!;
    const b = rawPoints[i]!;
    total += Math.hypot(b.x - a.x, b.y - a.y);
    cum.push(total);
  }
  const safeTotal = Math.max(0.001, total);

  const pts: Point2D[] = [];
  for (let k = 0; k < sampleCount; k++) {
    const targetDist = (k / Math.max(1, sampleCount - 1)) * safeTotal;
    let segIdx = 0;
    while (segIdx < cum.length - 2 && cum[segIdx + 1]! < targetDist) {
      segIdx += 1;
    }
    const d0 = cum[segIdx]!;
    const d1 = cum[segIdx + 1]!;
    const f = clamp((targetDist - d0) / Math.max(0.0001, d1 - d0), 0, 1);
    const a = rawPoints[segIdx]!;
    const b = rawPoints[segIdx + 1]!;
    pts.push({ x: lerp(a.x, b.x, f), y: lerp(a.y, b.y, f) });
  }

  const samples: SignalStrokeSample[] = pts.map((p, i) => {
    const prev = pts[Math.max(0, i - 1)]!;
    const next = pts[Math.min(pts.length - 1, i + 1)]!;
    const dx = next.x - prev.x;
    const dy = next.y - prev.y;
    const len = Math.hypot(dx, dy) || 1;
    const tx = dx / len;
    const ty = dy / len;
    return {
      x: p.x,
      y: p.y,
      tx,
      ty,
      nx: -ty,
      ny: tx,
      u: i / Math.max(1, sampleCount - 1),
    };
  });

  return { samples, totalLength: total };
}

/** 构造平滑弧线点列（用于 D / C 的圆润转折） */
function arcPoints(
  cx: number,
  cy: number,
  rx: number,
  ry: number,
  startDeg: number,
  endDeg: number,
  steps = 12,
): Point2D[] {
  const out: Point2D[] = [];
  for (let i = 0; i <= steps; i++) {
    const deg = lerp(startDeg, endDeg, i / steps);
    const rad = (deg * Math.PI) / 180;
    out.push({ x: cx + Math.cos(rad) * rx, y: cy + Math.sin(rad) * ry });
  }
  return out;
}

interface RawGlyphStrokes {
  readonly char: string;
  readonly word: 1 | 2;
  readonly x: number;
  readonly w: number;
  /** 局部归一化坐标 (0..1, 0..1) 下的连续信号笔画组 */
  readonly strokes: readonly (readonly Point2D[])[];
}

function getLetterRawStrokes(char: string): readonly (readonly Point2D[])[] {
  switch (char) {
    case "M":
      return [[pt(0, 1), pt(0, 0), pt(0.5, 0.62), pt(1, 0), pt(1, 1)]];
    case "E":
      return [
        [pt(1, 0), pt(0, 0), pt(0, 1), pt(1, 1)],
        [pt(0, 0.5), pt(0.84, 0.5)],
      ];
    case "D":
      return [
        [pt(0, 1), pt(0, 0), pt(0.45, 0), ...arcPoints(0.45, 0.5, 0.55, 0.5, -90, 90, 12), pt(0, 1)],
      ];
    case "I":
      return [
        [pt(0.5, 0), pt(0.5, 1)],
        [pt(0.12, 0), pt(0.88, 0)],
        [pt(0.12, 1), pt(0.88, 1)],
      ];
    case "A":
      return [
        [pt(0, 1), pt(0.5, 0), pt(1, 1)],
        [pt(0.19, 0.66), pt(0.81, 0.66)],
      ];
    case "F":
      return [
        [pt(0, 1), pt(0, 0), pt(1, 0)],
        [pt(0, 0.5), pt(0.82, 0.5)],
      ];
    case "T":
      return [
        [pt(0, 0), pt(1, 0)],
        [pt(0.5, 0), pt(0.5, 1)],
      ];
    case "C":
      return [[...arcPoints(0.56, 0.5, 0.56, 0.5, -42, -318, 16)]];
    case "H":
      return [
        [pt(0, 0), pt(0, 1)],
        [pt(0, 0.5), pt(1, 0.5)],
        [pt(1, 0), pt(1, 1)],
      ];
    case "R":
      return [
        [pt(0, 1), pt(0, 0), pt(0.55, 0), ...arcPoints(0.55, 0.27, 0.45, 0.27, -90, 90, 10), pt(0, 0.54)],
        [pt(0.48, 0.54), pt(1, 1)],
      ];
    default:
      return [[pt(0, 0), pt(1, 0), pt(1, 1), pt(0, 1)]];
  }
}

/**
 * 构造 MEDIA FETCHER 的精确居中信号字形骨架（viewBox 600 × 200，y ∈ [66, 134]）
 */
export function buildSignalWordmarkSkeleton(samplesPerStroke = 34): SignalWordmarkSkeleton {
  const topY = 66;
  const height = 68;
  const letterSpecs: readonly { readonly char: string; readonly word: 1 | 2; readonly w: number }[] = [
    { char: "M", word: 1, w: 42 },
    { char: "E", word: 1, w: 28 },
    { char: "D", word: 1, w: 32 },
    { char: "I", word: 1, w: 18 },
    { char: "A", word: 1, w: 34 },
    { char: "F", word: 2, w: 28 },
    { char: "E", word: 2, w: 28 },
    { char: "T", word: 2, w: 30 },
    { char: "C", word: 2, w: 31 },
    { char: "H", word: 2, w: 32 },
    { char: "E", word: 2, w: 28 },
    { char: "R", word: 2, w: 31 },
  ];

  const letterGap = 11.5;
  const wordGap = 32;
  let totalW = 0;
  for (let i = 0; i < letterSpecs.length; i++) {
    totalW += letterSpecs[i]!.w;
    if (i < letterSpecs.length - 1) {
      totalW += i === 4 ? wordGap : letterGap;
    }
  }

  let cursorX = (600 - totalW) * 0.5;
  const rawGlyphs: RawGlyphStrokes[] = [];
  for (let i = 0; i < letterSpecs.length; i++) {
    const spec = letterSpecs[i]!;
    rawGlyphs.push({
      char: spec.char,
      word: spec.word,
      x: cursorX,
      w: spec.w,
      strokes: getLetterRawStrokes(spec.char),
    });
    cursorX += spec.w + (i === 4 ? wordGap : letterGap);
  }

  const strokes: SignalStrokeDef[] = [];
  rawGlyphs.forEach((glyph, letterIndex) => {
    glyph.strokes.forEach((normPts, sIdx) => {
      const absPts = normPts.map((p) => ({
        x: glyph.x + p.x * glyph.w,
        y: topY + p.y * height,
      }));
      const { samples, totalLength } = resamplePolyline(absPts, samplesPerStroke);
      strokes.push({
        id: `sig-${letterIndex}-${glyph.char}-${sIdx}`,
        letterIndex,
        letter: glyph.char,
        word: glyph.word,
        centerX: glyph.x + glyph.w * 0.5,
        points: absPts,
        samples,
        totalLength,
      });
    });
  });

  const minX = rawGlyphs[0]?.x ?? 40;
  const last = rawGlyphs[rawGlyphs.length - 1];
  const maxX = last ? last.x + last.w : 560;

  return {
    strokes,
    bounds: { x: minX, y: topY, width: maxX - minX, height },
    centerY: topY + height * 0.5,
  };
}

/** 将采样点数组转换为平滑 SVG 路径 `d` */
export function pointsToSvgPath(points: readonly Point2D[]): string {
  if (points.length === 0) return "";
  if (points.length === 1) return `M ${points[0]!.x.toFixed(1)} ${points[0]!.y.toFixed(1)}`;
  const cmds = [`M ${points[0]!.x.toFixed(1)} ${points[0]!.y.toFixed(1)}`];
  for (let i = 1; i < points.length; i++) {
    cmds.push(`L ${points[i]!.x.toFixed(1)} ${points[i]!.y.toFixed(1)}`);
  }
  return cmds.join(" ");
}

/**
 * 方向融合采样器：给定骨架笔画，沿局部法线生成指定束线（主信号线 + 多相位调制辅助束线）
 * - direction = "A": 连续折线（带轻微编码角折返）
 * - direction = "B": 多相位波形线束（3 股交织细密波线，线条间留白，清晰通透）
 * - direction = "C": 扫描折叠（高频往返锯齿/方波扫描压缩）
 */
export function buildSignalStrandPoints(
  stroke: SignalStrokeDef,
  strandIndex: number,
  mode: "A" | "B" | "C" | "fused",
  phaseShift = 0,
  ampScale = 1,
): Point2D[] {
  const { samples, letterIndex } = stroke;
  return samples.map((s) => {
    // 端点自然收束，保证字母转折与端点精准闭合清晰
    const endPinch = Math.sin(s.u * Math.PI);
    const smoothPinch = 0.28 + 0.72 * Math.pow(endPinch, 0.55);

    let offset = 0;
    if (mode === "A") {
      // 方向 A：连续编码折线，在笔画中段形成小幅阶梯/尖峰折返
      const carrier = Math.sin(s.u * Math.PI * 5 + letterIndex * 0.8 + phaseShift);
      const quant = Math.sign(carrier) * Math.pow(Math.abs(carrier), 0.45);
      offset = (strandIndex === 0 ? 0.55 : strandIndex === 1 ? 2.6 : -2.6) * quant * smoothPinch * ampScale;
    } else if (mode === "B") {
      // 方向 B：三股不同相位谐波线束，保留空气留白，既有声波张力又极度清晰
      const baseSpread = strandIndex === 0 ? 0 : strandIndex === 1 ? 2.35 : -2.35;
      const freq = strandIndex === 0 ? 3.0 : strandIndex === 1 ? 5.0 : 4.0;
      const wave = Math.sin(s.u * Math.PI * freq + strandIndex * 2.1 + letterIndex * 0.9 + phaseShift);
      const amp = strandIndex === 0 ? 0.65 : 1.55;
      offset = (baseSpread * smoothPinch + wave * amp * endPinch) * ampScale;
    } else if (mode === "C") {
      // 方向 C：高频蛇形扫描折叠（三角波往返）
      const cycles = 9.5;
      const tri = (2 / Math.PI) * Math.asin(Math.sin(s.u * Math.PI * 2 * cycles + letterIndex + phaseShift));
      const amp = strandIndex === 0 ? 2.4 : 3.2;
      offset = tri * amp * smoothPinch * ampScale;
    } else {
      // 融合精选（B 为核心可读主干 + 宽幅清晰的双股交错声波编织 + A 编码节点 + C 局部细密谐波）
      if (strandIndex === 0) {
        // 核心锁定信号主干：极克制微谐波（确保 280px 与首页下绝对锐利清晰）
        const microRipple = Math.sin(s.u * Math.PI * 5 + letterIndex * 1.1 + phaseShift) * 0.55 * endPinch;
        offset = microRipple * ampScale;
      } else {
        // 两条对称辅助声波线束：拉出清晰空气留白（±2.6..4.2px）绕主干轻盈交织
        const sign = strandIndex === 1 ? 1 : -1;
        const braid = Math.sin(s.u * Math.PI * 2.5 + letterIndex * 0.85 + (sign > 0 ? 0.35 : 2.3) + phaseShift);
        const env = (2.55 + 1.55 * braid) * Math.pow(endPinch, 0.52);
        const highHarm = Math.sin(s.u * Math.PI * 10 + letterIndex * 1.4 + phaseShift) * 0.52 * endPinch;
        offset = (sign * env + highHarm) * ampScale;
      }
    }

    return {
      x: s.x + s.nx * offset,
      y: s.y + s.ny * offset,
    };
  });
}
