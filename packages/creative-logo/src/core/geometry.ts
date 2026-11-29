/**
 * 程序化 SVG 图元构造、缓动、贝塞尔曲线、齿轮啮合与曲柄滑块纯数学模块。
 */

import type { GearGeometry, Point2D, SliderCrankSolution } from "./types";

export const SVG_NS = "http://www.w3.org/2000/svg";

export type SvgAttrValue = string | number | boolean | null | undefined;
export type SvgChild = Node | string | null | undefined;

/** 创建带属性与子节点的强类型 SVG 元素 */
export function svgEl<K extends keyof SVGElementTagNameMap>(
  tag: K,
  attrs: Record<string, SvgAttrValue> = {},
  children: readonly SvgChild[] = [],
): SVGElementTagNameMap[K] {
  const el = document.createElementNS(SVG_NS, tag);
  for (const [key, val] of Object.entries(attrs)) {
    if (val === undefined || val === null) continue;
    el.setAttribute(key, String(val));
  }
  for (const child of children) {
    if (child == null) continue;
    if (typeof child === "string") {
      el.appendChild(document.createTextNode(child));
    } else {
      el.appendChild(child);
    }
  }
  return el;
}

export function setAttrs(el: Element, attrs: Record<string, SvgAttrValue>): void {
  for (const [k, v] of Object.entries(attrs)) {
    if (v === undefined || v === null) continue;
    el.setAttribute(k, String(v));
  }
}

export const clamp = (v: number, min: number, max: number): number =>
  Math.max(min, Math.min(max, v));

export const lerp = (a: number, b: number, t: number): number => a + (b - a) * t;

export const smoothstep = (e0: number, e1: number, x: number): number => {
  const t = clamp((x - e0) / (e1 - e0 || 1), 0, 1);
  return t * t * (3 - 2 * t);
};

export const easeOutCubic = (t: number): number => 1 - Math.pow(1 - clamp(t, 0, 1), 3);

export const easeInOutCubic = (t: number): number => {
  const x = clamp(t, 0, 1);
  return x < 0.5 ? 4 * x * x * x : 1 - Math.pow(-2 * x + 2, 3) / 2;
};

export const easeOutBack = (t: number, s = 1.55): number => {
  const x = clamp(t, 0, 1) - 1;
  return 1 + (s + 1) * x * x * x + s * x * x;
};

export const easeOutElastic = (t: number): number => {
  const x = clamp(t, 0, 1);
  if (x === 0 || x === 1) return x;
  return Math.pow(2, -10 * x) * Math.sin((x * 10 - 0.75) * ((2 * Math.PI) / 3)) + 1;
};

export const radToDeg = (rad: number): number => (rad * 180) / Math.PI;

/** 二次贝塞尔曲线求值 */
export function quadPoint(p0: Point2D, p1: Point2D, p2: Point2D, t: number): Point2D {
  const u = 1 - t;
  return {
    x: u * u * p0.x + 2 * u * t * p1.x + t * t * p2.x,
    y: u * u * p0.y + 2 * u * t * p1.y + t * t * p2.y,
  };
}

/** 三次贝塞尔曲线求值 */
export function cubicPoint(
  p0: Point2D,
  p1: Point2D,
  p2: Point2D,
  p3: Point2D,
  t: number,
): Point2D {
  const u = 1 - t;
  const tt = t * t;
  const uu = u * u;
  const uuu = uu * u;
  const ttt = tt * t;
  return {
    x: uuu * p0.x + 3 * uu * t * p1.x + 3 * u * tt * p2.x + ttt * p3.x,
    y: uuu * p0.y + 3 * uu * t * p1.y + 3 * u * tt * p2.y + ttt * p3.y,
  };
}

/**
 * 程序化生成渐开线近似齿廓路径（齿顶正对角度 0，便于精确计算相邻齿轮啮合相位）
 */
export function buildGearOutlinePath(teeth: number, mod: number): GearGeometry {
  const pitchRadius = (mod * teeth) / 2;
  const addendum = mod * 0.92;
  const dedendum = mod * 1.12;
  const outerRadius = pitchRadius + addendum;
  const rootRadius = Math.max(4, pitchRadius - dedendum);
  const step = (Math.PI * 2) / teeth;

  const pts: [number, number][] = [];
  for (let i = 0; i < teeth; i++) {
    const base = i * step;
    const aRootL = base - step * 0.31;
    const aTipL = base - step * 0.17;
    const aTipR = base + step * 0.17;
    const aRootR = base + step * 0.31;
    pts.push(
      [Math.cos(aRootL) * rootRadius, Math.sin(aRootL) * rootRadius],
      [Math.cos(aTipL) * outerRadius, Math.sin(aTipL) * outerRadius],
      [Math.cos(aTipR) * outerRadius, Math.sin(aTipR) * outerRadius],
      [Math.cos(aRootR) * rootRadius, Math.sin(aRootR) * rootRadius],
    );
  }
  const cmds = pts.map(([x, y], idx) => `${idx === 0 ? "M" : "L"} ${x.toFixed(2)} ${y.toFixed(2)}`);
  return {
    d: `${cmds.join(" ")} Z`,
    teeth,
    module: mod,
    pitchRadius,
    outerRadius,
    rootRadius,
  };
}

/** 计算外啮合从动齿轮的精确旋转角（反向传动 + 齿顶落入齿谷相位对位） */
export function computeMeshedGearAngle(
  driverAngle: number,
  driverTeeth: number,
  drivenTeeth: number,
  lineAngleRad: number,
): number {
  return (
    lineAngleRad +
    Math.PI +
    Math.PI / drivenTeeth -
    (driverAngle - lineAngleRad) * (driverTeeth / drivenTeeth)
  );
}

/** 计算同模数外啮合两齿轮的精确中心距（分度圆半径之和） */
export function computeGearCenterDistance(
  teethA: number,
  teethB: number,
  mod: number,
): number {
  return (mod * (teethA + teethB)) / 2;
}

/**
 * 水平滑轨解析曲柄滑块求解器（保证连杆长度恒等于 rodLength，永不脱节）
 */
export function solveHorizontalSliderCrank(
  crankCenter: Point2D,
  crankRadius: number,
  crankAngleRad: number,
  rodLength: number,
  railY: number,
  direction: 1 | -1 = 1,
): SliderCrankSolution {
  const crankPin: Point2D = {
    x: crankCenter.x + crankRadius * Math.cos(crankAngleRad),
    y: crankCenter.y + crankRadius * Math.sin(crankAngleRad),
  };
  const dy = railY - crankPin.y;
  const dx = Math.sqrt(Math.max(0.0001, rodLength * rodLength - dy * dy)) * direction;
  const sliderPin: Point2D = {
    x: crankPin.x + dx,
    y: railY,
  };
  return {
    crankPin,
    sliderPin,
    rodAngleRad: Math.atan2(dy, dx),
    rodLength: Math.hypot(sliderPin.x - crankPin.x, sliderPin.y - crankPin.y),
  };
}

/**
 * 竖直滑轨解析曲柄滑块求解器（用于垂直往复活塞，例如将字母 I 直接构造为竖直活塞缸）
 * direction = -1 表示滑块位于曲柄上方（SVG y 向上减小），+1 表示位于下方。
 */
export function solveVerticalSliderCrank(
  crankCenter: Point2D,
  crankRadius: number,
  crankAngleRad: number,
  rodLength: number,
  railX: number,
  direction: 1 | -1 = -1,
): SliderCrankSolution {
  const crankPin: Point2D = {
    x: crankCenter.x + crankRadius * Math.cos(crankAngleRad),
    y: crankCenter.y + crankRadius * Math.sin(crankAngleRad),
  };
  const dx = railX - crankPin.x;
  const dy = Math.sqrt(Math.max(0.0001, rodLength * rodLength - dx * dx)) * direction;
  const sliderPin: Point2D = {
    x: railX,
    y: crankPin.y + dy,
  };
  return {
    crankPin,
    sliderPin,
    rodAngleRad: Math.atan2(dy, dx),
    rodLength: Math.hypot(sliderPin.x - crankPin.x, sliderPin.y - crankPin.y),
  };
}
