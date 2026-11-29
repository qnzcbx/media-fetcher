/**
 * 03 — Mechanical Logo / 机械字标（精密工业精工版）
 *
 * 视觉架构：复古工业衬线大写字标 MEDIA FETCHER、字母 I 构造为带散热肋与视窗的精工竖直活塞缸、
 * 字母 C 构造为独立倒角带齿黄铜机械字母与鞍座托架、底部铆接工字钢横梁以及横梁下方高质感金属齿轮组
 * + 铣槽工字连杆 + 导轨滑块 + 同步齿带传动总成。
 * 传动数学：统一模数齿轮外啮合、严格中心距、反向齿谷相位对位、同轴竖直与水平双解析曲柄滑块
 * （连杆长度 360° 恒定）、刚性 1:1 活塞推杆与同步带线速度匹配。
 */

import { computeLogoAnchors } from "../../core/anchors";
import {
  buildGearOutlinePath,
  clamp,
  computeGearCenterDistance,
  computeMeshedGearAngle,
  easeInOutCubic,
  easeOutBack,
  easeOutCubic,
  lerp,
  radToDeg,
  setAttrs,
  smoothstep,
  solveHorizontalSliderCrank,
  solveVerticalSliderCrank,
  svgEl,
} from "../../core/geometry";
import { createArtworkLifecycle } from "../../core/lifecycle";
import type {
  ArtworkInstance,
  GearGeometry,
  Point2D,
  RenderContext,
  SliderCrankSolution,
  ThemeMode,
} from "../../core/types";

/** 机械字标核心几何与运动学参数（导出供单元测试做全周期数学断言） */
export const MECHANICAL_CONFIG = {
  viewBox: { width: 600, height: 200 },
  baseline: 102,
  girderY: 112,
  girderHeight: 8.5,
  module: 2.65,
  z1: 16,
  z2: 12,
  z3: 16,
  z4: 12,
  /** 字母 I 竖直活塞中心线（与 G2 曲柄齿轮同轴） */
  iRailX: 186.0,
  /** 字母 C 带齿机械圆环中心（与 G3 右侧主齿轮中心垂直对齐） */
  cCenter: { x: 412.0, y: 81.0 } as Point2D,
  drivetrainY: 158.0,
  /** G1–G2、G3–G4 外啮合中心距 = m * (16 + 12) / 2 = 37.10 */
  gearCenterDistance: computeGearCenterDistance(16, 12, 2.65),
  g1Pos: { x: 186.0 - computeGearCenterDistance(16, 12, 2.65), y: 158.0 } as Point2D,
  g2Pos: { x: 186.0, y: 158.0 } as Point2D,
  g3Pos: { x: 412.0, y: 158.0 } as Point2D,
  g4Pos: { x: 412.0 + computeGearCenterDistance(16, 12, 2.65), y: 158.0 } as Point2D,
  /** 同步带同轴带轮有效半径（G1 与 G3 等径 1:1 同步） */
  beltPulleyRadius: 11.8,
  /** G2 曲柄销偏心半径（驱动水平与竖直双连杆） */
  crankRadius: 7.2,
  /** 水平连杆刚性长度 */
  rodLengthH: 104.0,
  /** 水平滑槽安全内腔边界 [minX, maxX] 与滑块半宽 */
  horizontalSlotBounds: { minX: 264.0, maxX: 316.0, blockHalfWidth: 11.0 },
  /** 竖直连杆刚性长度（十字头销中心保持在横梁底面 120.5 下方） */
  rodLengthV: 25.5,
  /** 十字头销到 I 缸内活塞头中心的刚性推杆偏移 */
  pistonHeadOffset: 51.0,
  /** 十字头销到 I 顶部作动盖底面的刚性推杆偏移 */
  pistonCapOffset: 80.5,
  /** I 缸筒透明视窗竖直范围 */
  pistonWindowBounds: { topY: 67.0, bottomY: 96.0, headHalfHeight: 4.8 },
  /** 巡航主驱角速度（rad/s） */
  omega1: 0.92,
} as const;

export interface MechanicalKinematicsState {
  readonly theta1: number;
  readonly theta2: number;
  readonly theta3: number;
  readonly theta4: number;
  readonly horizontal: SliderCrankSolution;
  readonly vertical: SliderCrankSolution;
  readonly pistonHeadY: number;
  readonly pistonCapBottomY: number;
  readonly beltLinearDisplacement: number;
}

/**
 * 机械字标纯数学运动学求解器（输入主驱齿轮 G1 转角 theta1，输出全机各刚体精确位姿）
 */
export function solveMechanicalKinematics(theta1: number): MechanicalKinematicsState {
  const cfg = MECHANICAL_CONFIG;
  const theta2 = computeMeshedGearAngle(theta1, cfg.z1, cfg.z2, 0);
  // 同步带连接等径带轮 G1 与 G3，保持 1:1 同向同步转动
  const theta3 = theta1;
  const theta4 = computeMeshedGearAngle(theta3, cfg.z3, cfg.z4, 0);

  const horizontal = solveHorizontalSliderCrank(
    cfg.g2Pos,
    cfg.crankRadius,
    theta2,
    cfg.rodLengthH,
    cfg.drivetrainY,
    1,
  );

  const vertical = solveVerticalSliderCrank(
    cfg.g2Pos,
    cfg.crankRadius,
    theta2,
    cfg.rodLengthV,
    cfg.iRailX,
    -1,
  );

  // 刚性 1:1 竖直推杆：十字头销位移直接无缩放传递给缸内活塞头与顶部作动杆
  const pistonHeadY = vertical.sliderPin.y - cfg.pistonHeadOffset;
  const pistonCapBottomY = vertical.sliderPin.y - cfg.pistonCapOffset;
  const beltLinearDisplacement = theta1 * cfg.beltPulleyRadius;

  return {
    theta1,
    theta2,
    theta3,
    theta4,
    horizontal,
    vertical,
    pistonHeadY,
    pistonCapBottomY,
    beltLinearDisplacement,
  };
}

interface MechanicalPalette {
  readonly letterInk: string;
  readonly letterAccent: string;
  readonly ironTop: string;
  readonly ironMid: string;
  readonly ironDeep: string;
  readonly ironStroke: string;
  readonly bracketTop: string;
  readonly bracketDeep: string;
  readonly brassSpec: string;
  readonly brassMid: string;
  readonly brassDark: string;
  readonly brassDeep: string;
  readonly gunmetalSpec: string;
  readonly gunmetalMid: string;
  readonly gunmetalDark: string;
  readonly gunmetalDeep: string;
  readonly steelSpec: string;
  readonly steelMid: string;
  readonly steelDark: string;
  readonly chamberTop: string;
  readonly chamberDeep: string;
  readonly beltTrack: string;
  readonly beltTooth: string;
  readonly copperSpec: string;
  readonly copperMid: string;
  readonly copperDeep: string;
  readonly shadow: string;
}

const PALETTES: Record<ThemeMode, MechanicalPalette> = {
  light: {
    letterInk: "#1B2429",
    letterAccent: "#35605B",
    ironTop: "#55646E",
    ironMid: "#2B363D",
    ironDeep: "#141B20",
    ironStroke: "#0F1519",
    bracketTop: "#4A5962",
    bracketDeep: "#212B31",
    brassSpec: "#FCE2A0",
    brassMid: "#CA933C",
    brassDark: "#7C5217",
    brassDeep: "#4A2E09",
    gunmetalSpec: "#7CA5A0",
    gunmetalMid: "#3E6662",
    gunmetalDark: "#213C39",
    gunmetalDeep: "#122422",
    steelSpec: "#F2F6FA",
    steelMid: "#A2B0BC",
    steelDark: "#45535E",
    chamberTop: "#1E2A2F",
    chamberDeep: "#0E1518",
    beltTrack: "#252E34",
    beltTooth: "#DBA74E",
    copperSpec: "#F5AC8E",
    copperMid: "#BE573B",
    copperDeep: "#6E2816",
    shadow: "rgba(20, 26, 30, 0.16)",
  },
  dark: {
    letterInk: "#EFE7D8",
    letterAccent: "#7BB1A8",
    ironTop: "#647682",
    ironMid: "#34424B",
    ironDeep: "#182026",
    ironStroke: "#738694",
    bracketTop: "#586B76",
    bracketDeep: "#253037",
    brassSpec: "#FFF0C2",
    brassMid: "#DFA64C",
    brassDark: "#94641E",
    brassDeep: "#57380C",
    gunmetalSpec: "#9AC7C0",
    gunmetalMid: "#548680",
    gunmetalDark: "#2A4A46",
    gunmetalDeep: "#162A28",
    steelSpec: "#FFFFFF",
    steelMid: "#B6C5D1",
    steelDark: "#546573",
    chamberTop: "#141D21",
    chamberDeep: "#080D10",
    beltTrack: "#38444C",
    beltTooth: "#F0C16B",
    copperSpec: "#FFC2A8",
    copperMid: "#DC6E50",
    copperDeep: "#7E311C",
    shadow: "rgba(0, 0, 0, 0.50)",
  },
};

type GearMaterial = "brass" | "gunmetal";

interface GearNode extends GearGeometry {
  readonly group: SVGGElement;
}

/**
 * 精密车削金属齿轮节点：
 * - 多段斜向金属渐变外齿廓 + 阶梯轮缘倒角高光环
 * - 内凹深油腔辐条镂空窗口 + 辐条边缘高光
 * - 同步带轮同轴车削槽（G1 / G3）
 * - 阶梯螺栓法兰轮毂（4/6 颗微铆钉）+ 红铜弧面轴承帽 + 曲柄配重销座（G2）
 */
function createGearNode(opts: {
  uid: string;
  teeth: number;
  mod: number;
  spokes: number;
  material: GearMaterial;
  crankRadius?: number;
  hasPulleyGroove?: boolean;
}): GearNode {
  const { uid, teeth, mod, spokes, material, crankRadius = 0, hasPulleyGroove = false } = opts;
  const geom = buildGearOutlinePath(teeth, mod);
  const g = svgEl("g", { class: `gear gear-${material}` });

  const gradFace = `url(#${uid}-${material}-diag)`;
  const gradRim = `url(#${uid}-${material}-dark)`;
  const strokeCls = material === "brass" ? "m-brass-dark-stroke" : "m-gunmetal-dark-stroke";
  const rimIn = geom.rootRadius * 0.80;
  const webR = geom.rootRadius * 0.89;
  const hubOut = geom.rootRadius * 0.40;
  const hubR = Math.max(4.6, geom.rootRadius * 0.37);

  // 1. 渐开线精加工齿廓主体
  g.append(
    svgEl("path", {
      d: geom.d,
      fill: gradFace,
      "stroke-width": 1.05,
      "stroke-linejoin": "round",
      class: strokeCls,
    }),
  );

  // 2. 齿根内侧车削倒角高光环与深凹轮腹阶梯
  g.append(
    svgEl("circle", {
      cx: 0,
      cy: 0,
      r: webR.toFixed(2),
      fill: "none",
      stroke: "#ffffff",
      "stroke-width": 0.75,
      opacity: 0.34,
    }),
    svgEl("circle", {
      cx: 0,
      cy: 0,
      r: rimIn.toFixed(2),
      fill: gradRim,
      "stroke-width": 0.9,
      class: strokeCls,
    }),
  );

  // 3. 车削减重辐条镂空孔（深油腔渐变 + 细高光内沿）
  const half = (Math.PI / spokes) * 0.56;
  for (let i = 0; i < spokes; i++) {
    const a0 = (i * Math.PI * 2) / spokes - half;
    const a1 = (i * Math.PI * 2) / spokes + half;
    const rOuter = rimIn - 1.0;
    const rInner = hubOut + 0.6;
    const dHole =
      `M ${(Math.cos(a0) * rOuter).toFixed(2)} ${(Math.sin(a0) * rOuter).toFixed(2)}` +
      ` A ${rOuter.toFixed(2)} ${rOuter.toFixed(2)} 0 0 1 ${(Math.cos(a1) * rOuter).toFixed(2)} ${(Math.sin(a1) * rOuter).toFixed(2)}` +
      ` L ${(Math.cos(a1) * rInner).toFixed(2)} ${(Math.sin(a1) * rInner).toFixed(2)}` +
      ` A ${rInner.toFixed(2)} ${rInner.toFixed(2)} 0 0 0 ${(Math.cos(a0) * rInner).toFixed(2)} ${(Math.sin(a0) * rInner).toFixed(2)} Z`;
    g.append(
      svgEl("path", {
        d: dHole,
        fill: `url(#${uid}-chamber-v)`,
        "stroke-width": 0.7,
        class: strokeCls,
      }),
    );
  }

  // 4. 同轴同步带轮精密法兰槽（G1 / G3）
  if (hasPulleyGroove) {
    g.append(
      svgEl("circle", {
        cx: 0,
        cy: 0,
        r: (MECHANICAL_CONFIG.beltPulleyRadius + 1.2).toFixed(2),
        fill: "none",
        "stroke-width": 1.4,
        class: "m-iron-stroke",
        opacity: 0.72,
      }),
      svgEl("circle", {
        cx: 0,
        cy: 0,
        r: MECHANICAL_CONFIG.beltPulleyRadius.toFixed(2),
        fill: "none",
        "stroke-width": 1.15,
        "stroke-dasharray": "2.8 2.4",
        class: "m-brass-spec-stroke",
        opacity: 0.75,
      }),
    );
  }

  // 5. 阶梯中心法兰轮毂 + 微型锁定螺栓环 + 红铜球面轴承帽
  g.append(
    svgEl("circle", {
      cx: 0,
      cy: 0,
      r: hubOut.toFixed(2),
      fill: gradFace,
      "stroke-width": 0.95,
      class: strokeCls,
    }),
    svgEl("circle", {
      cx: 0,
      cy: 0,
      r: (hubR * 0.72).toFixed(2),
      fill: `url(#${uid}-iron-v)`,
      "stroke-width": 0.75,
      class: strokeCls,
    }),
    svgEl("circle", {
      cx: 0,
      cy: 0,
      r: (hubR * 0.46).toFixed(2),
      fill: `url(#${uid}-copper-rad)`,
      "stroke-width": 0.6,
      class: "m-brass-dark-stroke",
    }),
    svgEl("circle", {
      cx: (-hubR * 0.14).toFixed(2),
      cy: (-hubR * 0.14).toFixed(2),
      r: (hubR * 0.15).toFixed(2),
      fill: "#ffffff",
      opacity: 0.78,
    }),
  );

  // 轮毂锁定微螺栓
  const boltCount = teeth >= 16 ? 6 : 4;
  const boltRingR = (hubOut + hubR * 0.72) * 0.5;
  for (let i = 0; i < boltCount; i++) {
    const ba = (i * Math.PI * 2) / boltCount + Math.PI / boltCount;
    g.append(
      svgEl("circle", {
        cx: (Math.cos(ba) * boltRingR).toFixed(2),
        cy: (Math.sin(ba) * boltRingR).toFixed(2),
        r: 0.95,
        class: material === "brass" ? "m-brass-deep" : "m-brass-spec",
        opacity: 0.85,
      }),
    );
  }

  // 6. 曲柄配重销座（位于 G2 旋转面 0° 方向，与 solve*SliderCrank 精确对齐）
  if (crankRadius > 0) {
    g.append(
      svgEl("rect", {
        x: -1.5,
        y: -3.4,
        width: (crankRadius + 4.5).toFixed(2),
        height: 6.8,
        rx: 3.4,
        fill: `url(#${uid}-steel-h)`,
        "stroke-width": 0.85,
        class: "m-steel-dark-stroke",
      }),
      svgEl("circle", {
        cx: crankRadius.toFixed(2),
        cy: 0,
        r: 3.3,
        fill: `url(#${uid}-brass-diag)`,
        "stroke-width": 0.9,
        class: "m-brass-dark-stroke",
      }),
      svgEl("circle", { cx: crankRadius.toFixed(2), cy: 0, r: 1.35, fill: `url(#${uid}-copper-rad)` }),
    );
  }

  return { group: g, ...geom };
}

/**
 * 程序化构造字母 C 的独立带齿机械黄铜环路径（开口朝右，保证 C 字形高识别度）
 */
function buildToothedLetterCPath(opts: {
  rInner: number;
  rRoot: number;
  rTip: number;
  startDeg: number;
  endDeg: number;
  teethCount: number;
}): string {
  const { rInner, rRoot, rTip, startDeg, endDeg, teethCount } = opts;
  const toRad = (deg: number): number => (deg * Math.PI) / 180;
  const pt = (r: number, deg: number): string =>
    `${(Math.cos(toRad(deg)) * r).toFixed(2)} ${(Math.sin(toRad(deg)) * r).toFixed(2)}`;

  const totalSpan = endDeg - startDeg;
  const marginDeg = 5.5;
  const usableSpan = totalSpan - marginDeg * 2;
  const step = usableSpan / teethCount;

  const cmds: string[] = [`M ${pt(rRoot, startDeg)}`];
  for (let i = 0; i < teethCount; i++) {
    const mid = startDeg + marginDeg + (i + 0.5) * step;
    const aRL = mid - step * 0.34;
    const aTL = mid - step * 0.19;
    const aTR = mid + step * 0.19;
    const aRR = mid + step * 0.34;
    cmds.push(
      `L ${pt(rRoot, aRL)}`,
      `L ${pt(rTip, aTL)}`,
      `L ${pt(rTip, aTR)}`,
      `L ${pt(rRoot, aRR)}`,
    );
  }
  cmds.push(
    `L ${pt(rRoot, endDeg)}`,
    `L ${pt(rInner, endDeg)}`,
    // 内圆弧逆时针回到起点
    `A ${rInner.toFixed(2)} ${rInner.toFixed(2)} 0 1 0 ${pt(rInner, startDeg)}`,
    "Z",
  );
  return cmds.join(" ");
}

interface MechanicalLetterSpec {
  readonly char: string;
  readonly x: number;
  readonly accent?: boolean;
}

const DEFAULT_MEDIA_FETCHER_LETTERS: readonly MechanicalLetterSpec[] = [
  { char: "M", x: 30, accent: true },
  { char: "E", x: 92 },
  { char: "D", x: 132 },
  // I (x = 186) 由竖直活塞缸直接构造
  { char: "A", x: 199 },
  { char: "F", x: 266, accent: true },
  { char: "E", x: 304 },
  { char: "T", x: 342 },
  // C (cx = 412, cy = 81) 由带齿机械黄铜字母直接构造
  { char: "H", x: 436 },
  { char: "E", x: 486 },
  { char: "R", x: 526 },
];

export function createMechanicalLogoArtwork(): ArtworkInstance {
  const uid = `ml-${Math.random().toString(36).slice(2, 8)}`;

  return createArtworkLifecycle({
    id: "mechanical-logo",
    title: "Mechanical Logo",
    subtitle: "机械字标",
    description:
      "精工复古工业字标：铆接铸铁工字横梁、竖直肋片活塞字母 I、车削带齿黄铜字母 C 与精密齿轮铣槽连杆传动总成。",
    policy: {
      idleMode: "continuous",
      defaultLoop: true,
      resumePolicy: "continue",
    },
    entranceDuration: 2.5,
    interactionDuration: 2.3,
    interactionTriggersEntrance: false,
    loopReplaysEntrance: false,

    build(container, { brand }) {
      const cfg = MECHANICAL_CONFIG;
      const vbW = brand.viewBox.width || cfg.viewBox.width;
      const vbH = brand.viewBox.height || cfg.viewBox.height;
      const isDefaultBrand = brand.name.trim().toLowerCase() === "media fetcher";

      const anchors = computeLogoAnchors(brand, {
        centerX: vbW / 2,
        baseline: cfg.baseline,
        fontSize: isDefaultBrand ? 60 : brand.name.length > 14 ? 48 : 56,
        charWidthRatio: 0.58,
      });

      const svg = svgEl("svg", {
        viewBox: `0 0 ${vbW} ${vbH}`,
        width: vbW,
        height: vbH,
        xmlns: "http://www.w3.org/2000/svg",
      });

      // ==================== 0. 高质感工业金属渐变定义 ====================
      const sIron0 = svgEl("stop", { offset: "0%" });
      const sIron1 = svgEl("stop", { offset: "24%" });
      const sIron2 = svgEl("stop", { offset: "72%" });
      const sIron3 = svgEl("stop", { offset: "100%" });
      const ironVGrad = svgEl("linearGradient", { id: `${uid}-iron-v`, x1: "0%", y1: "0%", x2: "0%", y2: "100%" }, [
        sIron0,
        sIron1,
        sIron2,
        sIron3,
      ]);

      const sBrk0 = svgEl("stop", { offset: "0%" });
      const sBrk1 = svgEl("stop", { offset: "100%" });
      const bracketVGrad = svgEl("linearGradient", { id: `${uid}-bracket-v`, x1: "0%", y1: "0%", x2: "100%", y2: "0%" }, [
        sBrk0,
        sBrk1,
      ]);

      // 车削古铜黄铜：斜向面渐变 / 圆柱竖向高光 / 横向高光 / 深凹轮腹
      const sB0 = svgEl("stop", { offset: "0%" });
      const sB1 = svgEl("stop", { offset: "28%" });
      const sB2 = svgEl("stop", { offset: "56%" });
      const sB3 = svgEl("stop", { offset: "82%" });
      const sB4 = svgEl("stop", { offset: "100%" });
      const brassDiagGrad = svgEl("linearGradient", { id: `${uid}-brass-diag`, x1: "10%", y1: "6%", x2: "90%", y2: "94%" }, [
        sB0,
        sB1,
        sB2,
        sB3,
        sB4,
      ]);

      const sBH0 = svgEl("stop", { offset: "0%" });
      const sBH1 = svgEl("stop", { offset: "30%" });
      const sBH2 = svgEl("stop", { offset: "68%" });
      const sBH3 = svgEl("stop", { offset: "100%" });
      const brassHGrad = svgEl("linearGradient", { id: `${uid}-brass-h`, x1: "0%", y1: "0%", x2: "100%", y2: "0%" }, [
        sBH0,
        sBH1,
        sBH2,
        sBH3,
      ]);

      const sBV0 = svgEl("stop", { offset: "0%" });
      const sBV1 = svgEl("stop", { offset: "28%" });
      const sBV2 = svgEl("stop", { offset: "72%" });
      const sBV3 = svgEl("stop", { offset: "100%" });
      const brassVGrad = svgEl("linearGradient", { id: `${uid}-brass-v`, x1: "0%", y1: "0%", x2: "0%", y2: "100%" }, [
        sBV0,
        sBV1,
        sBV2,
        sBV3,
      ]);

      const sBD0 = svgEl("stop", { offset: "0%" });
      const sBD1 = svgEl("stop", { offset: "100%" });
      const brassDarkGrad = svgEl("linearGradient", { id: `${uid}-brass-dark`, x1: "15%", y1: "15%", x2: "85%", y2: "85%" }, [
        sBD0,
        sBD1,
      ]);

      // 发蓝烤漆青钢（G2 / G4 / I 缸筒 / 滑轨箱体）
      const sG0 = svgEl("stop", { offset: "0%" });
      const sG1 = svgEl("stop", { offset: "30%" });
      const sG2 = svgEl("stop", { offset: "62%" });
      const sG3 = svgEl("stop", { offset: "85%" });
      const sG4 = svgEl("stop", { offset: "100%" });
      const gunmetalDiagGrad = svgEl("linearGradient", { id: `${uid}-gunmetal-diag`, x1: "12%", y1: "8%", x2: "88%", y2: "92%" }, [
        sG0,
        sG1,
        sG2,
        sG3,
        sG4,
      ]);

      const sGH0 = svgEl("stop", { offset: "0%" });
      const sGH1 = svgEl("stop", { offset: "32%" });
      const sGH2 = svgEl("stop", { offset: "70%" });
      const sGH3 = svgEl("stop", { offset: "100%" });
      const gunmetalHGrad = svgEl("linearGradient", { id: `${uid}-gunmetal-h`, x1: "0%", y1: "0%", x2: "100%", y2: "0%" }, [
        sGH0,
        sGH1,
        sGH2,
        sGH3,
      ]);

      const sGV0 = svgEl("stop", { offset: "0%" });
      const sGV1 = svgEl("stop", { offset: "26%" });
      const sGV2 = svgEl("stop", { offset: "74%" });
      const sGV3 = svgEl("stop", { offset: "100%" });
      const gunmetalVGrad = svgEl("linearGradient", { id: `${uid}-gunmetal-v`, x1: "0%", y1: "0%", x2: "0%", y2: "100%" }, [
        sGV0,
        sGV1,
        sGV2,
        sGV3,
      ]);

      const sGD0 = svgEl("stop", { offset: "0%" });
      const sGD1 = svgEl("stop", { offset: "100%" });
      const gunmetalDarkGrad = svgEl("linearGradient", { id: `${uid}-gunmetal-dark`, x1: "15%", y1: "15%", x2: "85%", y2: "85%" }, [
        sGD0,
        sGD1,
      ]);

      // 精车抛光合金钢（推杆、连杆、导轨）
      const sStH0 = svgEl("stop", { offset: "0%" });
      const sStH1 = svgEl("stop", { offset: "34%" });
      const sStH2 = svgEl("stop", { offset: "72%" });
      const sStH3 = svgEl("stop", { offset: "100%" });
      const steelHGrad = svgEl("linearGradient", { id: `${uid}-steel-h`, x1: "0%", y1: "0%", x2: "100%", y2: "0%" }, [
        sStH0,
        sStH1,
        sStH2,
        sStH3,
      ]);

      const sStV0 = svgEl("stop", { offset: "0%" });
      const sStV1 = svgEl("stop", { offset: "32%" });
      const sStV2 = svgEl("stop", { offset: "72%" });
      const sStV3 = svgEl("stop", { offset: "100%" });
      const steelVGrad = svgEl("linearGradient", { id: `${uid}-steel-v`, x1: "0%", y1: "0%", x2: "0%", y2: "100%" }, [
        sStV0,
        sStV1,
        sStV2,
        sStV3,
      ]);

      // 深油腔内壁渐变
      const sCh0 = svgEl("stop", { offset: "0%" });
      const sCh1 = svgEl("stop", { offset: "100%" });
      const chamberVGrad = svgEl("linearGradient", { id: `${uid}-chamber-v`, x1: "0%", y1: "0%", x2: "0%", y2: "100%" }, [
        sCh0,
        sCh1,
      ]);

      // 球面红铜轴承盖渐变
      const sCu0 = svgEl("stop", { offset: "0%" });
      const sCu1 = svgEl("stop", { offset: "52%" });
      const sCu2 = svgEl("stop", { offset: "100%" });
      const copperRadGrad = svgEl("radialGradient", { id: `${uid}-copper-rad`, cx: "36%", cy: "34%", r: "68%" }, [
        sCu0,
        sCu1,
        sCu2,
      ]);

      svg.append(
        svgEl("defs", {}, [
          ironVGrad,
          bracketVGrad,
          brassDiagGrad,
          brassHGrad,
          brassVGrad,
          brassDarkGrad,
          gunmetalDiagGrad,
          gunmetalHGrad,
          gunmetalVGrad,
          gunmetalDarkGrad,
          steelHGrad,
          steelVGrad,
          chamberVGrad,
          copperRadGrad,
        ]),
      );

      const serifFont = `Georgia, "Times New Roman", "Noto Serif", serif`;

      // ==================== 1. 底部投影与重型铸铁吊架结构 ====================
      const shadowGroup = svgEl("g", { class: "mech-shadows" }, [
        svgEl("ellipse", { cx: 300, cy: 186.5, rx: 220, ry: 5.2, class: "m-shadow" }),
      ]);

      // 横梁下方带加强筋与安装螺栓的铸铁轴承吊架
      const buildGearStrut = (cx: number): SVGGElement =>
        svgEl("g", {}, [
          svgEl("path", {
            d: `M ${(cx - 6.2).toFixed(1)} ${cfg.girderY + cfg.girderHeight} L ${(cx - 3.6).toFixed(1)} ${cfg.drivetrainY} L ${(cx + 3.6).toFixed(1)} ${cfg.drivetrainY} L ${(cx + 6.2).toFixed(1)} ${cfg.girderY + cfg.girderHeight} Z`,
            fill: `url(#${uid}-bracket-v)`,
            "stroke-width": 0.85,
            class: "m-iron-stroke",
          }),
          // 中央铸造减重槽
          svgEl("line", {
            x1: cx.toFixed(1),
            y1: cfg.girderY + cfg.girderHeight + 5,
            x2: cx.toFixed(1),
            y2: cfg.drivetrainY - 9,
            "stroke-width": 1.6,
            "stroke-linecap": "round",
            class: "m-chamber-stroke",
            opacity: 0.72,
          }),
          // 吊座顶部黄铜法兰锁钉
          svgEl("circle", {
            cx: (cx - 3.4).toFixed(1),
            cy: cfg.girderY + cfg.girderHeight + 3.2,
            r: 1.0,
            fill: `url(#${uid}-brass-diag)`,
          }),
          svgEl("circle", {
            cx: (cx + 3.4).toFixed(1),
            cy: cfg.girderY + cfg.girderHeight + 3.2,
            r: 1.0,
            fill: `url(#${uid}-brass-diag)`,
          }),
        ]);

      const buildTieBar = (x1: number, x2: number): SVGGElement =>
        svgEl("g", {}, [
          svgEl("rect", {
            x: x1.toFixed(1),
            y: (cfg.drivetrainY - 3.2).toFixed(1),
            width: (x2 - x1).toFixed(1),
            height: 6.4,
            rx: 2.2,
            fill: `url(#${uid}-iron-v)`,
            "stroke-width": 0.8,
            class: "m-iron-stroke",
          }),
          svgEl("line", {
            x1: (x1 + 3).toFixed(1),
            y1: (cfg.drivetrainY - 1.1).toFixed(1),
            x2: (x2 - 3).toFixed(1),
            y2: (cfg.drivetrainY - 1.1).toFixed(1),
            "stroke-width": 0.9,
            stroke: "#ffffff",
            opacity: 0.25,
          }),
        ]);

      const frameHangers = svgEl("g", { class: "mech-hangers" }, [
        buildGearStrut(cfg.g1Pos.x),
        buildTieBar(cfg.g1Pos.x, cfg.g2Pos.x),
        // 中部水平滑槽的两根带加强肋吊柱
        svgEl("rect", {
          x: 259.5,
          y: cfg.girderY + cfg.girderHeight,
          width: 6.2,
          height: 26,
          fill: `url(#${uid}-bracket-v)`,
          "stroke-width": 0.8,
          class: "m-iron-stroke",
        }),
        svgEl("line", { x1: 262.6, y1: cfg.girderY + cfg.girderHeight + 3, x2: 262.6, y2: cfg.girderY + cfg.girderHeight + 22, "stroke-width": 1.2, class: "m-chamber-stroke", opacity: 0.65 }),
        svgEl("rect", {
          x: 314.3,
          y: cfg.girderY + cfg.girderHeight,
          width: 6.2,
          height: 26,
          fill: `url(#${uid}-bracket-v)`,
          "stroke-width": 0.8,
          class: "m-iron-stroke",
        }),
        svgEl("line", { x1: 317.4, y1: cfg.girderY + cfg.girderHeight + 3, x2: 317.4, y2: cfg.girderY + cfg.girderHeight + 22, "stroke-width": 1.2, class: "m-chamber-stroke", opacity: 0.65 }),
        buildGearStrut(cfg.g3Pos.x),
        buildGearStrut(cfg.g4Pos.x),
        buildTieBar(cfg.g3Pos.x, cfg.g4Pos.x),
      ]);

      // ==================== 2. 闭环工业同步齿带（耦合 G1 与 G3） ====================
      const beltGroup = svgEl("g", { class: "mech-belt-group" });
      const bR = cfg.beltPulleyRadius;
      const beltPathD =
        `M ${cfg.g1Pos.x.toFixed(2)} ${(cfg.drivetrainY - bR).toFixed(2)}` +
        ` L ${cfg.g3Pos.x.toFixed(2)} ${(cfg.drivetrainY - bR).toFixed(2)}` +
        ` A ${bR.toFixed(2)} ${bR.toFixed(2)} 0 0 1 ${cfg.g3Pos.x.toFixed(2)} ${(cfg.drivetrainY + bR).toFixed(2)}` +
        ` L ${cfg.g1Pos.x.toFixed(2)} ${(cfg.drivetrainY + bR).toFixed(2)}` +
        ` A ${bR.toFixed(2)} ${bR.toFixed(2)} 0 0 1 ${cfg.g1Pos.x.toFixed(2)} ${(cfg.drivetrainY - bR).toFixed(2)} Z`;

      const beltTrackOuter = svgEl("path", {
        d: beltPathD,
        fill: "none",
        "stroke-width": 5.0,
        class: "m-iron-stroke",
        opacity: 0.65,
      });
      const beltTrack = svgEl("path", {
        d: beltPathD,
        fill: "none",
        "stroke-width": 3.8,
        class: "m-belt-track",
      });
      const beltTeeth = svgEl("path", {
        d: beltPathD,
        fill: "none",
        "stroke-width": 2.0,
        "stroke-dasharray": "3.6 5.6",
        "stroke-dashoffset": "0",
        class: "m-belt-tooth",
      });
      beltGroup.append(beltTrackOuter, beltTrack, beltTeeth);

      // ==================== 3. 重型铆接铸铁工字横梁（含加强肋托架与黄铜铆钉列） ====================
      const girderGroup = svgEl("g", { class: "mech-girder" });
      const gussetXs = [54, 134, 290, 412, 546];
      for (const gx of gussetXs) {
        girderGroup.append(
          svgEl("path", {
            d: `M ${gx - 11} ${cfg.girderY + cfg.girderHeight - 0.5} L ${gx} ${cfg.girderY + cfg.girderHeight + 9.2} L ${gx + 11} ${cfg.girderY + cfg.girderHeight - 0.5} Z`,
            fill: `url(#${uid}-iron-v)`,
            "stroke-width": 0.85,
            class: "m-iron-stroke",
          }),
          // 三角托架加强筋高光
          svgEl("line", {
            x1: gx - 7.5,
            y1: cfg.girderY + cfg.girderHeight + 1.0,
            x2: gx,
            y2: cfg.girderY + cfg.girderHeight + 7.2,
            "stroke-width": 0.75,
            stroke: "#ffffff",
            opacity: 0.24,
          }),
          svgEl("circle", {
            cx: gx,
            cy: cfg.girderY + cfg.girderHeight + 3.4,
            r: 1.5,
            fill: `url(#${uid}-brass-diag)`,
            "stroke-width": 0.55,
            class: "m-brass-dark-stroke",
          }),
        );
      }

      // 横梁主体工字钢上下翼缘 + 内凹腹板槽 + 端盖法兰
      girderGroup.append(
        svgEl("rect", {
          x: 28,
          y: cfg.girderY,
          width: 544,
          height: cfg.girderHeight,
          rx: 2.0,
          fill: `url(#${uid}-iron-v)`,
          "stroke-width": 1.0,
          class: "m-iron-stroke",
        }),
        // 上翼缘车削金属倒角高光
        svgEl("rect", {
          x: 29,
          y: cfg.girderY + 0.4,
          width: 542,
          height: 1.8,
          rx: 0.8,
          fill: "#ffffff",
          opacity: 0.28,
        }),
        // 中央凹槽工字钢腹板
        svgEl("rect", {
          x: 49,
          y: cfg.girderY + 2.5,
          width: 502,
          height: 3.5,
          rx: 1.0,
          fill: `url(#${uid}-chamber-v)`,
          opacity: 0.55,
        }),
        // 左右铸铁端板
        svgEl("rect", {
          x: 26,
          y: cfg.girderY - 1.2,
          width: 6.5,
          height: cfg.girderHeight + 2.4,
          rx: 1.4,
          fill: `url(#${uid}-brass-v)`,
          "stroke-width": 0.8,
          class: "m-brass-dark-stroke",
        }),
        svgEl("rect", {
          x: 567.5,
          y: cfg.girderY - 1.2,
          width: 6.5,
          height: cfg.girderHeight + 2.4,
          rx: 1.4,
          fill: `url(#${uid}-brass-v)`,
          "stroke-width": 0.8,
          class: "m-brass-dark-stroke",
        }),
      );

      // 沿工字钢腹板均匀排布的工业黄铜铆钉
      const rivetXs = [37, 44, 72, 102, 134, 162, 214, 248, 290, 332, 370, 412, 456, 496, 528, 556, 563];
      for (const rx of rivetXs) {
        girderGroup.append(
          svgEl("circle", {
            cx: rx,
            cy: cfg.girderY + cfg.girderHeight * 0.5,
            r: 1.45,
            fill: `url(#${uid}-brass-diag)`,
            "stroke-width": 0.45,
            class: "m-brass-dark-stroke",
          }),
        );
      }

      // 字母 I 竖直推杆的发蓝钢十字头滑轨（位于横梁底面下方 y: 120.5 .. 143.5）
      const crossheadGuide = svgEl("g", { class: "mech-crosshead-guide" }, [
        svgEl("rect", {
          x: cfg.iRailX - 6.0,
          y: cfg.girderY + cfg.girderHeight - 0.5,
          width: 12.0,
          height: 23.4,
          rx: 2.2,
          fill: `url(#${uid}-gunmetal-h)`,
          "stroke-width": 0.95,
          class: "m-gunmetal-dark-stroke",
        }),
        svgEl("rect", {
          x: cfg.iRailX - 2.6,
          y: cfg.girderY + cfg.girderHeight + 2.0,
          width: 5.2,
          height: 18.6,
          rx: 1.6,
          fill: `url(#${uid}-chamber-v)`,
        }),
        // 滑轨双侧润滑油孔铆钉
        svgEl("circle", { cx: cfg.iRailX - 4.3, cy: cfg.girderY + cfg.girderHeight + 6.5, r: 0.9, fill: `url(#${uid}-brass-diag)` }),
        svgEl("circle", { cx: cfg.iRailX + 4.3, cy: cfg.girderY + cfg.girderHeight + 6.5, r: 0.9, fill: `url(#${uid}-brass-diag)` }),
        svgEl("circle", { cx: cfg.iRailX - 4.3, cy: cfg.girderY + cfg.girderHeight + 16.5, r: 0.9, fill: `url(#${uid}-brass-diag)` }),
        svgEl("circle", { cx: cfg.iRailX + 4.3, cy: cfg.girderY + cfg.girderHeight + 16.5, r: 0.9, fill: `url(#${uid}-brass-diag)` }),
      ]);

      // 过梁精车黄铜填料函导向衬套（让 I 推杆真实穿过横梁轴承孔）
      const girderBushing = svgEl("g", { class: "mech-girder-bushing" }, [
        svgEl("rect", {
          x: cfg.iRailX - 9.2,
          y: cfg.girderY - 2.5,
          width: 18.4,
          height: cfg.girderHeight + 5.0,
          rx: 2.2,
          fill: `url(#${uid}-brass-h)`,
          "stroke-width": 1.0,
          class: "m-brass-dark-stroke",
        }),
        // 上下压盖细槽线
        svgEl("line", { x1: cfg.iRailX - 8.8, y1: cfg.girderY + 0.4, x2: cfg.iRailX + 8.8, y2: cfg.girderY + 0.4, "stroke-width": 0.65, class: "m-brass-dark-stroke", opacity: 0.65 }),
        svgEl("line", { x1: cfg.iRailX - 8.8, y1: cfg.girderY + cfg.girderHeight - 0.4, x2: cfg.iRailX + 8.8, y2: cfg.girderY + cfg.girderHeight - 0.4, "stroke-width": 0.65, class: "m-brass-dark-stroke", opacity: 0.65 }),
        svgEl("rect", {
          x: cfg.iRailX - 3.3,
          y: cfg.girderY - 2.5,
          width: 6.6,
          height: cfg.girderHeight + 5.0,
          fill: `url(#${uid}-chamber-v)`,
        }),
        svgEl("circle", { cx: cfg.iRailX - 6.4, cy: cfg.girderY + 4.25, r: 1.25, fill: `url(#${uid}-iron-v)`, "stroke-width": 0.5, class: "m-brass-dark-stroke" }),
        svgEl("circle", { cx: cfg.iRailX + 6.4, cy: cfg.girderY + 4.25, r: 1.25, fill: `url(#${uid}-iron-v)`, "stroke-width": 0.5, class: "m-brass-dark-stroke" }),
      ]);

      // ==================== 4. 品牌字标层（MEDIA FETCHER + 精工竖直活塞 I + 车削带齿字母 C） ====================
      const wordmarkGroup = svgEl("g", { class: "mech-wordmark" });

      const verticalPushrod = svgEl("g", { class: "mech-vertical-pushrod" });
      const pistonHeadGroup = svgEl("g", { class: "mech-i-piston-head" });
      const pistonTopCapGroup = svgEl("g", { class: "mech-i-piston-cap" });
      const iCylinderStatic = svgEl("g", { class: "mech-i-cylinder" });
      const cLetterGroup = svgEl("g", { class: "mech-c-letter" });
      const cCradleGroup = svgEl("g", { class: "mech-c-cradle" });

      if (isDefaultBrand) {
        // 复古工业衬线字母（M / F 使用发蓝青灰强调色）
        for (const item of DEFAULT_MEDIA_FETCHER_LETTERS) {
          wordmarkGroup.append(
            svgEl(
              "text",
              {
                x: item.x,
                y: cfg.baseline,
                "font-family": serifFont,
                "font-size": 58,
                "font-weight": "700",
                class: item.accent ? "m-letter-accent" : "m-letter-ink",
              },
              [item.char],
            ),
          );
        }

        // --- 字母 I：发蓝青钢 + 车削黄铜法兰竖直活塞缸（x = 186, y = 59.5 .. 102.5） ---
        // 下方贯穿横梁进入 I 缸筒的抛光合金钢刚性推杆
        verticalPushrod.append(
          svgEl("rect", {
            x: cfg.iRailX - 2.2,
            y: 0,
            width: 4.4,
            height: cfg.pistonHeadOffset + 2,
            rx: 1.5,
            fill: `url(#${uid}-steel-h)`,
            "stroke-width": 0.75,
            class: "m-steel-dark-stroke",
          }),
        );

        // I 活塞缸静止外套、侧壁散热肋、玻璃行程视窗与螺栓黄铜法兰
        iCylinderStatic.append(
          // 缸体圆柱发蓝钢外壳
          svgEl("rect", {
            x: cfg.iRailX - 7.2,
            y: 63.0,
            width: 14.4,
            height: 36.2,
            rx: 1.8,
            fill: `url(#${uid}-gunmetal-h)`,
            "stroke-width": 1.05,
            class: "m-gunmetal-dark-stroke",
          }),
          // 缸壁散热环肋
          ...[67.5, 72.5, 77.5, 82.5, 87.5, 92.5].map((ry) =>
            svgEl("line", {
              x1: cfg.iRailX - 7.0,
              y1: ry,
              x2: cfg.iRailX + 7.0,
              y2: ry,
              "stroke-width": 0.7,
              class: "m-gunmetal-dark-stroke",
              opacity: 0.48,
            }),
          ),
          // 中央深油腔玻璃行程视窗槽
          svgEl("rect", {
            x: cfg.iRailX - 4.1,
            y: cfg.pistonWindowBounds.topY,
            width: 8.2,
            height: cfg.pistonWindowBounds.bottomY - cfg.pistonWindowBounds.topY,
            rx: 1.6,
            fill: `url(#${uid}-chamber-v)`,
            "stroke-width": 0.75,
            class: "m-gunmetal-dark-stroke",
          }),
          // 玻璃视窗细长高光倒影
          svgEl("line", {
            x1: cfg.iRailX - 2.4,
            y1: cfg.pistonWindowBounds.topY + 2.2,
            x2: cfg.iRailX - 2.4,
            y2: cfg.pistonWindowBounds.bottomY - 2.2,
            "stroke-width": 0.9,
            stroke: "#ffffff",
            opacity: 0.24,
            "stroke-linecap": "round",
          }),
          // 视窗右侧黄铜刻度标线
          svgEl("line", { x1: cfg.iRailX + 4.4, y1: 74, x2: cfg.iRailX + 6.3, y2: 74, "stroke-width": 0.9, class: "m-brass-spec-stroke" }),
          svgEl("line", { x1: cfg.iRailX + 4.4, y1: 81.5, x2: cfg.iRailX + 6.6, y2: 81.5, "stroke-width": 1.0, class: "m-brass-spec-stroke" }),
          svgEl("line", { x1: cfg.iRailX + 4.4, y1: 89, x2: cfg.iRailX + 6.3, y2: 89, "stroke-width": 0.9, class: "m-brass-spec-stroke" }),
          // 顶部车削黄铜法兰（衬线顶帽造型 + 双螺栓）
          svgEl("rect", {
            x: cfg.iRailX - 9.2,
            y: 59.3,
            width: 18.4,
            height: 4.6,
            rx: 1.4,
            fill: `url(#${uid}-brass-h)`,
            "stroke-width": 0.95,
            class: "m-brass-dark-stroke",
          }),
          svgEl("circle", { cx: cfg.iRailX - 6.8, cy: 61.6, r: 0.95, class: "m-brass-deep" }),
          svgEl("circle", { cx: cfg.iRailX + 6.8, cy: 61.6, r: 0.95, class: "m-brass-deep" }),
          // 底部车削黄铜法兰（衬线底脚造型 + 双螺栓）
          svgEl("rect", {
            x: cfg.iRailX - 9.2,
            y: 98.2,
            width: 18.4,
            height: 4.6,
            rx: 1.4,
            fill: `url(#${uid}-brass-h)`,
            "stroke-width": 0.95,
            class: "m-brass-dark-stroke",
          }),
          svgEl("circle", { cx: cfg.iRailX - 6.8, cy: 100.5, r: 0.95, class: "m-brass-deep" }),
          svgEl("circle", { cx: cfg.iRailX + 6.8, cy: 100.5, r: 0.95, class: "m-brass-deep" }),
          // 缸底与横梁之间的铸铁法兰颈圈
          svgEl("rect", {
            x: cfg.iRailX - 5.6,
            y: 102.8,
            width: 11.2,
            height: 7.2,
            fill: `url(#${uid}-iron-v)`,
            "stroke-width": 0.75,
            class: "m-iron-stroke",
          }),
          svgEl("rect", {
            x: cfg.iRailX - 2.7,
            y: 102.8,
            width: 5.4,
            height: 7.2,
            fill: `url(#${uid}-chamber-v)`,
          }),
        );

        // 缸筒内部精车黄铜活塞头（双密封气环 + 严格 1:1 往复）
        pistonHeadGroup.append(
          svgEl("rect", {
            x: -3.6,
            y: -cfg.pistonWindowBounds.headHalfHeight,
            width: 7.2,
            height: cfg.pistonWindowBounds.headHalfHeight * 2,
            rx: 1.2,
            fill: `url(#${uid}-brass-h)`,
            "stroke-width": 0.85,
            class: "m-brass-dark-stroke",
          }),
          svgEl("line", { x1: -3.2, y1: -1.7, x2: 3.2, y2: -1.7, "stroke-width": 0.95, class: "m-brass-dark-stroke" }),
          svgEl("line", { x1: -3.2, y1: 1.7, x2: 3.2, y2: 1.7, "stroke-width": 0.95, class: "m-brass-dark-stroke" }),
        );

        // 顶部伸出缸帽的抛光钢作动杆与滚花黄铜柱塞帽（严格 1:1 刚性联结）
        const stemSpan = cfg.pistonCapOffset - cfg.pistonHeadOffset;
        pistonTopCapGroup.append(
          svgEl("rect", {
            x: -2.1,
            y: 0,
            width: 4.2,
            height: stemSpan,
            rx: 1.2,
            fill: `url(#${uid}-steel-h)`,
            "stroke-width": 0.75,
            class: "m-steel-dark-stroke",
          }),
          // 阶梯黄铜滚花压帽
          svgEl("rect", {
            x: -5.8,
            y: -4.8,
            width: 11.6,
            height: 4.8,
            rx: 1.6,
            fill: `url(#${uid}-brass-h)`,
            "stroke-width": 0.95,
            class: "m-brass-dark-stroke",
          }),
          ...[-3.4, -1.7, 1.7, 3.4].map((kx) =>
            svgEl("line", { x1: kx, y1: -4.3, x2: kx, y2: -0.5, "stroke-width": 0.6, class: "m-brass-dark-stroke", opacity: 0.55 }),
          ),
          svgEl("circle", { cx: 0, cy: -2.4, r: 1.35, fill: `url(#${uid}-copper-rad)` }),
        );

        // --- 字母 C：精工车削带齿机械黄铜圆环 + 铸铁鞍座托架 ---
        const cOuterD = buildToothedLetterCPath({
          rInner: 12.2,
          rRoot: 19.2,
          rTip: 22.3,
          startDeg: 44,
          endDeg: 316,
          teethCount: 11,
        });
        const rGroove = 15.8;
        const a0 = (50 * Math.PI) / 180;
        const a1 = (310 * Math.PI) / 180;
        const cGrooveArcD =
          `M ${(Math.cos(a0) * rGroove).toFixed(2)} ${(Math.sin(a0) * rGroove).toFixed(2)}` +
          ` A ${rGroove} ${rGroove} 0 1 1 ${(Math.cos(a1) * rGroove).toFixed(2)} ${(Math.sin(a1) * rGroove).toFixed(2)}`;
        const rInnerRim = 13.0;
        const cInnerRimD =
          `M ${(Math.cos(a0) * rInnerRim).toFixed(2)} ${(Math.sin(a0) * rInnerRim).toFixed(2)}` +
          ` A ${rInnerRim} ${rInnerRim} 0 1 1 ${(Math.cos(a1) * rInnerRim).toFixed(2)} ${(Math.sin(a1) * rInnerRim).toFixed(2)}`;

        cLetterGroup.setAttribute(
          "transform",
          `translate(${cfg.cCenter.x.toFixed(1)}, ${cfg.cCenter.y.toFixed(1)})`,
        );
        cLetterGroup.append(
          svgEl("path", {
            d: cOuterD,
            fill: `url(#${uid}-brass-diag)`,
            "stroke-width": 1.1,
            "stroke-linejoin": "round",
            class: "m-brass-dark-stroke",
          }),
          // 中央车削阴刻导槽与倒角高光弧
          svgEl("path", {
            d: cGrooveArcD,
            fill: "none",
            "stroke-width": 2.4,
            "stroke-linecap": "round",
            opacity: 0.45,
            class: "m-brass-dark-stroke",
          }),
          svgEl("path", {
            d: cInnerRimD,
            fill: "none",
            "stroke-width": 0.9,
            stroke: "#ffffff",
            opacity: 0.45,
          }),
          // 沿 C 环均布的 5 颗微型钢铆钉
          ...[82, 131, 180, 229, 278].map((deg) => {
            const rad = (deg * Math.PI) / 180;
            return svgEl("circle", {
              cx: (Math.cos(rad) * rGroove).toFixed(2),
              cy: (Math.sin(rad) * rGroove).toFixed(2),
              r: 1.05,
              fill: `url(#${uid}-steel-h)`,
              "stroke-width": 0.45,
              class: "m-brass-dark-stroke",
            });
          }),
          // C 开口上下端面的精车红铜定位销
          svgEl("circle", {
            cx: (Math.cos((47 * Math.PI) / 180) * 15.8).toFixed(2),
            cy: (Math.sin((47 * Math.PI) / 180) * 15.8).toFixed(2),
            r: 1.55,
            fill: `url(#${uid}-copper-rad)`,
            "stroke-width": 0.55,
            class: "m-brass-dark-stroke",
          }),
          svgEl("circle", {
            cx: (Math.cos((313 * Math.PI) / 180) * 15.8).toFixed(2),
            cy: (Math.sin((313 * Math.PI) / 180) * 15.8).toFixed(2),
            r: 1.55,
            fill: `url(#${uid}-copper-rad)`,
            "stroke-width": 0.55,
            class: "m-brass-dark-stroke",
          }),
        );

        // 将字母 C 牢牢锁固在工字横梁上的发蓝钢+黄铜鞍座托架
        cCradleGroup.append(
          svgEl("path", {
            d: `M ${cfg.cCenter.x - 11.5} ${cfg.girderY} L ${cfg.cCenter.x - 7.5} ${cfg.cCenter.y + 20.8} L ${cfg.cCenter.x + 7.5} ${cfg.cCenter.y + 20.8} L ${cfg.cCenter.x + 11.5} ${cfg.girderY} Z`,
            fill: `url(#${uid}-gunmetal-h)`,
            "stroke-width": 0.95,
            class: "m-gunmetal-dark-stroke",
          }),
          // 底部法兰压板
          svgEl("rect", {
            x: cfg.cCenter.x - 13.0,
            y: cfg.girderY - 2.8,
            width: 26.0,
            height: 2.8,
            rx: 0.9,
            fill: `url(#${uid}-brass-h)`,
            "stroke-width": 0.7,
            class: "m-brass-dark-stroke",
          }),
          svgEl("circle", { cx: cfg.cCenter.x - 5.2, cy: cfg.girderY - 5.5, r: 1.3, fill: `url(#${uid}-brass-diag)`, "stroke-width": 0.45, class: "m-brass-dark-stroke" }),
          svgEl("circle", { cx: cfg.cCenter.x + 5.2, cy: cfg.girderY - 5.5, r: 1.3, fill: `url(#${uid}-brass-diag)`, "stroke-width": 0.45, class: "m-brass-dark-stroke" }),
        );

        wordmarkGroup.append(
          pistonTopCapGroup,
          verticalPushrod,
          iCylinderStatic,
          pistonHeadGroup,
          cCradleGroup,
          cLetterGroup,
        );
      } else {
        // 自定义品牌名回退方案：优雅展示自定义复古衬线大写字标，下方横梁与全套传动机构保持 100% 运转
        const customSize = brand.name.length > 14 ? 48 : 58;
        wordmarkGroup.append(
          svgEl(
            "text",
            {
              x: vbW / 2,
              y: cfg.baseline,
              "text-anchor": "middle",
              "font-family": serifFont,
              "font-size": customSize,
              "font-weight": "700",
              "letter-spacing": "2.2",
              class: "m-letter-ink",
            },
            [brand.name.toUpperCase()],
          ),
        );
        verticalPushrod.append(
          svgEl("rect", {
            x: cfg.iRailX - 2.0,
            y: 0,
            width: 4.0,
            height: 22,
            rx: 1.2,
            fill: `url(#${uid}-steel-h)`,
            "stroke-width": 0.75,
            class: "m-steel-dark-stroke",
          }),
        );
        pistonTopCapGroup.append(
          svgEl("rect", {
            x: -5.2,
            y: -4.0,
            width: 10.4,
            height: 4.0,
            rx: 1.4,
            fill: `url(#${uid}-brass-h)`,
            "stroke-width": 0.85,
            class: "m-brass-dark-stroke",
          }),
        );
        wordmarkGroup.append(verticalPushrod, pistonTopCapGroup);
      }

      // ==================== 5. 横梁下方精工双齿轮组（统一模数 m=2.65） ====================
      const gearsGroup = svgEl("g", { class: "mech-gears" });
      const gear1 = createGearNode({
        uid,
        teeth: cfg.z1,
        mod: cfg.module,
        spokes: 5,
        material: "brass",
        hasPulleyGroove: true,
      });
      const gear2 = createGearNode({
        uid,
        teeth: cfg.z2,
        mod: cfg.module,
        spokes: 4,
        material: "gunmetal",
        crankRadius: cfg.crankRadius,
      });
      const gear3 = createGearNode({
        uid,
        teeth: cfg.z3,
        mod: cfg.module,
        spokes: 5,
        material: "brass",
        hasPulleyGroove: true,
      });
      const gear4 = createGearNode({
        uid,
        teeth: cfg.z4,
        mod: cfg.module,
        spokes: 4,
        material: "gunmetal",
      });

      const g1Wrap = svgEl(
        "g",
        { transform: `translate(${cfg.g1Pos.x.toFixed(2)}, ${cfg.g1Pos.y.toFixed(2)})` },
        [gear1.group],
      );
      const g2Wrap = svgEl(
        "g",
        { transform: `translate(${cfg.g2Pos.x.toFixed(2)}, ${cfg.g2Pos.y.toFixed(2)})` },
        [gear2.group],
      );
      const g3Wrap = svgEl(
        "g",
        { transform: `translate(${cfg.g3Pos.x.toFixed(2)}, ${cfg.g3Pos.y.toFixed(2)})` },
        [gear3.group],
      );
      const g4Wrap = svgEl(
        "g",
        { transform: `translate(${cfg.g4Pos.x.toFixed(2)}, ${cfg.g4Pos.y.toFixed(2)})` },
        [gear4.group],
      );
      gearsGroup.append(g1Wrap, g2Wrap, g3Wrap, g4Wrap);

      // ==================== 6. 双解析曲柄连杆与精密导轨滑块总成 ====================
      const linkageGroup = svgEl("g", { class: "mech-linkages" });

      // 水平精密滑轨箱体（x: 251 .. 329, 内槽 264 .. 316, y = 158）
      const horizontalSlideway = svgEl("g", { class: "mech-slideway" }, [
        // 铸铁发蓝箱体外壳
        svgEl("rect", {
          x: 251,
          y: cfg.drivetrainY - 13.0,
          width: 78,
          height: 26,
          rx: 5.2,
          fill: `url(#${uid}-gunmetal-v)`,
          "stroke-width": 1.15,
          class: "m-gunmetal-dark-stroke",
        }),
        // 箱体顶部机加工倒角高光
        svgEl("line", {
          x1: 257,
          y1: cfg.drivetrainY - 11.4,
          x2: 323,
          y2: cfg.drivetrainY - 11.4,
          "stroke-width": 1.0,
          stroke: "#ffffff",
          opacity: 0.30,
          "stroke-linecap": "round",
        }),
        // 左右黄铜端盖压板
        svgEl("rect", {
          x: 252.5,
          y: cfg.drivetrainY - 11.0,
          width: 7.5,
          height: 22.0,
          rx: 2.2,
          fill: `url(#${uid}-brass-v)`,
          "stroke-width": 0.75,
          class: "m-brass-dark-stroke",
        }),
        svgEl("rect", {
          x: 320.0,
          y: cfg.drivetrainY - 11.0,
          width: 7.5,
          height: 22.0,
          rx: 2.2,
          fill: `url(#${uid}-brass-v)`,
          "stroke-width": 0.75,
          class: "m-brass-dark-stroke",
        }),
        // 内部深油腔滑槽
        svgEl("rect", {
          x: cfg.horizontalSlotBounds.minX,
          y: cfg.drivetrainY - 6.8,
          width: cfg.horizontalSlotBounds.maxX - cfg.horizontalSlotBounds.minX,
          height: 13.6,
          rx: 3.0,
          fill: `url(#${uid}-chamber-v)`,
          "stroke-width": 0.8,
          class: "m-iron-stroke",
        }),
        // 上下双根淬火精钢圆柱导轨棒
        svgEl("rect", {
          x: cfg.horizontalSlotBounds.minX + 1.5,
          y: cfg.drivetrainY - 5.2,
          width: cfg.horizontalSlotBounds.maxX - cfg.horizontalSlotBounds.minX - 3,
          height: 2.0,
          rx: 1.0,
          fill: `url(#${uid}-steel-v)`,
        }),
        svgEl("rect", {
          x: cfg.horizontalSlotBounds.minX + 1.5,
          y: cfg.drivetrainY + 3.2,
          width: cfg.horizontalSlotBounds.maxX - cfg.horizontalSlotBounds.minX - 3,
          height: 2.0,
          rx: 1.0,
          fill: `url(#${uid}-steel-v)`,
        }),
        // 4 颗端盖沉头锁钉
        svgEl("circle", { cx: 256.2, cy: cfg.drivetrainY - 6.8, r: 1.25, fill: `url(#${uid}-iron-v)` }),
        svgEl("circle", { cx: 256.2, cy: cfg.drivetrainY + 6.8, r: 1.25, fill: `url(#${uid}-iron-v)` }),
        svgEl("circle", { cx: 323.8, cy: cfg.drivetrainY - 6.8, r: 1.25, fill: `url(#${uid}-iron-v)` }),
        svgEl("circle", { cx: 323.8, cy: cfg.drivetrainY + 6.8, r: 1.25, fill: `url(#${uid}-iron-v)` }),
      ]);

      // 水平精密阶梯黄铜滑块（宽 22，中心位于 horizontal.sliderPin.x）
      const horizontalShuttle = svgEl("g", { class: "mech-h-shuttle" }, [
        svgEl("rect", {
          x: -cfg.horizontalSlotBounds.blockHalfWidth,
          y: -5.8,
          width: cfg.horizontalSlotBounds.blockHalfWidth * 2,
          height: 11.6,
          rx: 2.2,
          fill: `url(#${uid}-brass-v)`,
          "stroke-width": 1.0,
          class: "m-brass-dark-stroke",
        }),
        // 顶部倒角反光与左右润滑油槽
        svgEl("line", { x1: -8.5, y1: -4.2, x2: 8.5, y2: -4.2, "stroke-width": 0.8, stroke: "#ffffff", opacity: 0.48 }),
        svgEl("line", { x1: -5.8, y1: -5.2, x2: -5.8, y2: 5.2, "stroke-width": 1.0, class: "m-brass-dark-stroke" }),
        svgEl("line", { x1: 5.8, y1: -5.2, x2: 5.8, y2: 5.2, "stroke-width": 1.0, class: "m-brass-dark-stroke" }),
        svgEl("circle", { cx: 0, cy: 0, r: 2.8, fill: `url(#${uid}-copper-rad)`, "stroke-width": 0.65, class: "m-brass-dark-stroke" }),
      ]);

      // 水平锻钢铣槽工字连杆（刚性长度 = rodLengthH = 104.0）
      const horizontalRod = svgEl("g", { class: "mech-h-rod" }, [
        svgEl("rect", {
          x: 0,
          y: -3.0,
          width: cfg.rodLengthH,
          height: 6.0,
          rx: 3.0,
          fill: `url(#${uid}-steel-v)`,
          "stroke-width": 0.95,
          class: "m-steel-dark-stroke",
        }),
        // 中央铣削减重长槽
        svgEl("rect", {
          x: 9.5,
          y: -1.1,
          width: cfg.rodLengthH - 19,
          height: 2.2,
          rx: 1.1,
          fill: `url(#${uid}-chamber-v)`,
          opacity: 0.62,
        }),
        // 上缘金属反光条
        svgEl("line", {
          x1: 8,
          y1: -1.9,
          x2: cfg.rodLengthH - 8,
          y2: -1.9,
          "stroke-width": 0.7,
          stroke: "#ffffff",
          opacity: 0.55,
        }),
        // 小头黄铜轴套 + 红铜油帽
        svgEl("circle", { cx: cfg.rodLengthH, cy: 0, r: 4.0, fill: `url(#${uid}-brass-diag)`, "stroke-width": 0.95, class: "m-brass-dark-stroke" }),
        svgEl("circle", { cx: cfg.rodLengthH, cy: 0, r: 1.7, fill: `url(#${uid}-copper-rad)` }),
      ]);

      // 竖直锻钢连杆（刚性长度 = rodLengthV = 25.5，从 G2 曲柄销直达 I 十字头销）
      const verticalRod = svgEl("g", { class: "mech-v-rod" }, [
        svgEl("rect", {
          x: 0,
          y: -2.6,
          width: cfg.rodLengthV,
          height: 5.2,
          rx: 2.6,
          fill: `url(#${uid}-steel-v)`,
          "stroke-width": 0.9,
          class: "m-steel-dark-stroke",
        }),
        svgEl("line", {
          x1: 5.5,
          y1: 0,
          x2: cfg.rodLengthV - 5.5,
          y2: 0,
          "stroke-width": 1.3,
          "stroke-linecap": "round",
          class: "m-chamber-stroke",
          opacity: 0.55,
        }),
        // 十字头销端黄铜轴套关节
        svgEl("circle", { cx: cfg.rodLengthV, cy: 0, r: 3.9, fill: `url(#${uid}-brass-diag)`, "stroke-width": 0.95, class: "m-brass-dark-stroke" }),
        svgEl("circle", { cx: cfg.rodLengthV, cy: 0, r: 1.6, fill: `url(#${uid}-copper-rad)` }),
      ]);

      // 共用阶梯重型曲柄主销帽（覆盖在水平与竖直双连杆大头交汇处）
      const sharedCrankCap = svgEl("g", { class: "mech-crank-cap" }, [
        svgEl("circle", { cx: 0, cy: 0, r: 4.8, fill: `url(#${uid}-brass-diag)`, "stroke-width": 1.0, class: "m-brass-dark-stroke" }),
        svgEl("circle", { cx: 0, cy: 0, r: 3.4, fill: "none", stroke: "#ffffff", "stroke-width": 0.6, opacity: 0.42 }),
        svgEl("circle", { cx: 0, cy: 0, r: 2.0, fill: `url(#${uid}-copper-rad)`, "stroke-width": 0.55, class: "m-brass-dark-stroke" }),
      ]);

      linkageGroup.append(
        horizontalSlideway,
        horizontalShuttle,
        horizontalRod,
        verticalRod,
        sharedCrankCap,
      );

      // ==================== 7. 工程 Debug 可视化覆盖层 ====================
      const debugLayer = svgEl("g", { class: "debug-layer", style: "display:none" });
      const dbgRodHLine = svgEl("line", { stroke: "#ec4899", "stroke-width": 1.3 });
      const dbgRodVLine = svgEl("line", { stroke: "#f97316", "stroke-width": 1.3 });
      const dbgCrankDot = svgEl("circle", { r: 3.0, fill: "#ec4899" });
      const dbgSliderHDot = svgEl("circle", { r: 3.0, fill: "#22c55e" });
      const dbgCrossheadDot = svgEl("circle", { r: 3.0, fill: "#f97316" });
      const dbgPistonHeadDot = svgEl("circle", { r: 2.8, fill: "#eab308" });
      const dbgText = svgEl(
        "text",
        { x: 8, y: 13, fill: "#38bdf8", "font-family": "monospace", "font-size": 9.5 },
        ["DEBUG"],
      );

      debugLayer.append(
        svgEl("rect", {
          x: 1,
          y: 1,
          width: vbW - 2,
          height: vbH - 2,
          fill: "none",
          stroke: "#38bdf8",
          "stroke-width": 1,
          "stroke-dasharray": "4 4",
          opacity: 0.65,
        }),
        svgEl("rect", {
          x: (isDefaultBrand ? 30 : anchors.box.x).toFixed(1),
          y: (isDefaultBrand ? 59 : anchors.capLine).toFixed(1),
          width: (isDefaultBrand ? 538 : anchors.box.width).toFixed(1),
          height: (isDefaultBrand ? cfg.baseline - 59 : cfg.baseline - anchors.capLine).toFixed(1),
          fill: "none",
          stroke: "#ef4444",
          "stroke-width": 0.9,
          "stroke-dasharray": "3 3",
          opacity: 0.55,
        }),
        svgEl("line", {
          x1: 28,
          y1: cfg.baseline,
          x2: 572,
          y2: cfg.baseline,
          stroke: "#ef4444",
          "stroke-width": 0.9,
          opacity: 0.65,
        }),
        svgEl("circle", { cx: cfg.g1Pos.x, cy: cfg.g1Pos.y, r: gear1.pitchRadius, fill: "none", stroke: "#f59e0b", "stroke-width": 1.1, "stroke-dasharray": "3 2" }),
        svgEl("circle", { cx: cfg.g2Pos.x, cy: cfg.g2Pos.y, r: gear2.pitchRadius, fill: "none", stroke: "#22c55e", "stroke-width": 1.1, "stroke-dasharray": "3 2" }),
        svgEl("circle", { cx: cfg.g3Pos.x, cy: cfg.g3Pos.y, r: gear3.pitchRadius, fill: "none", stroke: "#f59e0b", "stroke-width": 1.1, "stroke-dasharray": "3 2" }),
        svgEl("circle", { cx: cfg.g4Pos.x, cy: cfg.g4Pos.y, r: gear4.pitchRadius, fill: "none", stroke: "#22c55e", "stroke-width": 1.1, "stroke-dasharray": "3 2" }),
        svgEl("line", { x1: cfg.g1Pos.x, y1: cfg.drivetrainY, x2: cfg.g4Pos.x, y2: cfg.drivetrainY, stroke: "#38bdf8", "stroke-width": 0.9, "stroke-dasharray": "4 3", opacity: 0.8 }),
        svgEl("circle", { cx: cfg.g2Pos.x, cy: cfg.g2Pos.y, r: cfg.crankRadius, fill: "none", stroke: "#ec4899", "stroke-width": 1.1, "stroke-dasharray": "2 2" }),
        svgEl("line", { x1: cfg.iRailX, y1: 36, x2: cfg.iRailX, y2: cfg.drivetrainY + 12, stroke: "#f97316", "stroke-width": 1.0, "stroke-dasharray": "3 2", opacity: 0.85 }),
        svgEl("line", { x1: cfg.cCenter.x - 10, y1: cfg.cCenter.y, x2: cfg.cCenter.x + 10, y2: cfg.cCenter.y, stroke: "#a855f7", "stroke-width": 1.0 }),
        svgEl("line", { x1: cfg.cCenter.x, y1: cfg.cCenter.y - 10, x2: cfg.cCenter.x, y2: cfg.cCenter.y + 10, stroke: "#a855f7", "stroke-width": 1.0 }),
        svgEl("circle", { cx: cfg.cCenter.x, cy: cfg.cCenter.y, r: 19.6, fill: "none", stroke: "#a855f7", "stroke-width": 0.9, "stroke-dasharray": "3 2", opacity: 0.75 }),
        dbgRodHLine,
        dbgRodVLine,
        dbgCrankDot,
        dbgSliderHDot,
        dbgCrossheadDot,
        dbgPistonHeadDot,
        dbgText,
      );

      // 分层组装：投影 -> 后支架 -> 同步带 -> 十字头滑轨 -> 齿轮组 -> 字标与竖直活塞 -> 工字横梁与过梁铜套 -> 连杆滑块 -> Debug
      svg.append(
        shadowGroup,
        frameHangers,
        beltGroup,
        crossheadGuide,
        gearsGroup,
        wordmarkGroup,
        girderGroup,
        girderBushing,
        linkageGroup,
        debugLayer,
      );
      container.append(svg);

      function setTheme(theme: ThemeMode): void {
        const p = PALETTES[theme];

        sIron0.setAttribute("stop-color", p.ironTop);
        sIron1.setAttribute("stop-color", p.ironMid);
        sIron2.setAttribute("stop-color", p.ironDeep);
        sIron3.setAttribute("stop-color", p.ironMid);

        sBrk0.setAttribute("stop-color", p.bracketTop);
        sBrk1.setAttribute("stop-color", p.bracketDeep);

        sB0.setAttribute("stop-color", p.brassSpec);
        sB1.setAttribute("stop-color", p.brassMid);
        sB2.setAttribute("stop-color", p.brassDark);
        sB3.setAttribute("stop-color", p.brassMid);
        sB4.setAttribute("stop-color", p.brassDeep);

        sBH0.setAttribute("stop-color", p.brassDark);
        sBH1.setAttribute("stop-color", p.brassSpec);
        sBH2.setAttribute("stop-color", p.brassMid);
        sBH3.setAttribute("stop-color", p.brassDeep);

        sBV0.setAttribute("stop-color", p.brassSpec);
        sBV1.setAttribute("stop-color", p.brassMid);
        sBV2.setAttribute("stop-color", p.brassDark);
        sBV3.setAttribute("stop-color", p.brassDeep);

        sBD0.setAttribute("stop-color", p.brassDark);
        sBD1.setAttribute("stop-color", p.brassDeep);

        sG0.setAttribute("stop-color", p.gunmetalSpec);
        sG1.setAttribute("stop-color", p.gunmetalMid);
        sG2.setAttribute("stop-color", p.gunmetalDark);
        sG3.setAttribute("stop-color", p.gunmetalMid);
        sG4.setAttribute("stop-color", p.gunmetalDeep);

        sGH0.setAttribute("stop-color", p.gunmetalDark);
        sGH1.setAttribute("stop-color", p.gunmetalSpec);
        sGH2.setAttribute("stop-color", p.gunmetalMid);
        sGH3.setAttribute("stop-color", p.gunmetalDeep);

        sGV0.setAttribute("stop-color", p.gunmetalSpec);
        sGV1.setAttribute("stop-color", p.gunmetalMid);
        sGV2.setAttribute("stop-color", p.gunmetalDark);
        sGV3.setAttribute("stop-color", p.gunmetalDeep);

        sGD0.setAttribute("stop-color", p.gunmetalDark);
        sGD1.setAttribute("stop-color", p.gunmetalDeep);

        sStH0.setAttribute("stop-color", p.steelDark);
        sStH1.setAttribute("stop-color", p.steelSpec);
        sStH2.setAttribute("stop-color", p.steelMid);
        sStH3.setAttribute("stop-color", p.steelDark);

        sStV0.setAttribute("stop-color", p.steelSpec);
        sStV1.setAttribute("stop-color", p.steelMid);
        sStV2.setAttribute("stop-color", p.steelDark);
        sStV3.setAttribute("stop-color", p.steelMid);

        sCh0.setAttribute("stop-color", p.chamberTop);
        sCh1.setAttribute("stop-color", p.chamberDeep);

        sCu0.setAttribute("stop-color", p.copperSpec);
        sCu1.setAttribute("stop-color", p.copperMid);
        sCu2.setAttribute("stop-color", p.copperDeep);

        svg.querySelectorAll(".m-letter-ink").forEach((n) => n.setAttribute("fill", p.letterInk));
        svg.querySelectorAll(".m-letter-accent").forEach((n) => n.setAttribute("fill", p.letterAccent));
        svg.querySelectorAll(".m-iron-stroke").forEach((n) => n.setAttribute("stroke", p.ironStroke));
        svg.querySelectorAll(".m-brass-dark-stroke").forEach((n) => n.setAttribute("stroke", p.brassDark));
        svg.querySelectorAll(".m-brass-spec-stroke").forEach((n) => n.setAttribute("stroke", p.brassSpec));
        svg.querySelectorAll(".m-brass-spec").forEach((n) => n.setAttribute("fill", p.brassSpec));
        svg.querySelectorAll(".m-brass-deep").forEach((n) => n.setAttribute("fill", p.brassDeep));
        svg.querySelectorAll(".m-gunmetal-dark-stroke").forEach((n) => n.setAttribute("stroke", p.gunmetalDeep));
        svg.querySelectorAll(".m-steel-dark-stroke").forEach((n) => n.setAttribute("stroke", p.steelDark));
        svg.querySelectorAll(".m-chamber-stroke").forEach((n) => n.setAttribute("stroke", p.chamberDeep));
        svg.querySelectorAll(".m-belt-track").forEach((n) => n.setAttribute("stroke", p.beltTrack));
        svg.querySelectorAll(".m-belt-tooth").forEach((n) => n.setAttribute("stroke", p.beltTooth));
        svg.querySelectorAll(".m-shadow").forEach((n) => n.setAttribute("fill", p.shadow));
      }

      function setDebug(enabled: boolean): void {
        debugLayer.style.display = enabled ? "" : "none";
      }

      function render({ t, totalTime, phase, reducedMotion }: RenderContext): void {
        let theta1 = totalTime * cfg.omega1;
        let wordY = 0;
        let wordOp = 1;
        let girderOp = 1;
        let g1Drop = 0;
        let g2Drop = 0;
        let g3Drop = 0;
        let g4Drop = 0;
        let g1Scale = 1;
        let g2Scale = 1;
        let g3Scale = 1;
        let g4Scale = 1;
        let linkOp = 1;
        let beltOp = 1;

        if (reducedMotion) {
          theta1 = 0.55;
        } else if (phase === "entrance") {
          const wordP = easeOutCubic(t / 0.7);
          wordY = lerp(-12, 0, wordP);
          wordOp = wordP;
          girderOp = smoothstep(0, 0.45, t);

          const p1 = easeOutBack(clamp((t - 0.32) / 0.55, 0, 1), 1.25);
          const p2 = easeOutBack(clamp((t - 0.48) / 0.55, 0, 1), 1.25);
          const p3 = easeOutBack(clamp((t - 0.64) / 0.55, 0, 1), 1.25);
          const p4 = easeOutBack(clamp((t - 0.80) / 0.55, 0, 1), 1.25);
          g1Drop = lerp(18, 0, clamp((t - 0.32) / 0.55, 0, 1));
          g2Drop = lerp(18, 0, clamp((t - 0.48) / 0.55, 0, 1));
          g3Drop = lerp(18, 0, clamp((t - 0.64) / 0.55, 0, 1));
          g4Drop = lerp(18, 0, clamp((t - 0.80) / 0.55, 0, 1));
          g1Scale = clamp(p1, 0.01, 1.1);
          g2Scale = clamp(p2, 0.01, 1.1);
          g3Scale = clamp(p3, 0.01, 1.1);
          g4Scale = clamp(p4, 0.01, 1.1);

          beltOp = smoothstep(0.95, 1.45, t);
          linkOp = smoothstep(1.05, 1.55, t);

          const spinFactor = easeInOutCubic(clamp((t - 1.35) / 1.15, 0, 1));
          theta1 = Math.max(0, t - 1.35) * cfg.omega1 * spinFactor;
        } else if (phase === "interaction") {
          const u = clamp(t / 2.3, 0, 1);
          const windBack = u < 0.2 ? -Math.sin((u / 0.2) * Math.PI) * 0.44 : 0;
          const burst = u >= 0.2 ? Math.sin(((u - 0.2) / 0.8) * Math.PI) * 3.6 : 0;
          theta1 = totalTime * cfg.omega1 + windBack + burst;
        }

        const k = solveMechanicalKinematics(theta1);

        wordmarkGroup.setAttribute("transform", `translate(0, ${wordY.toFixed(2)})`);
        wordmarkGroup.setAttribute("opacity", wordOp.toFixed(3));
        girderGroup.setAttribute("opacity", girderOp.toFixed(3));
        girderBushing.setAttribute("opacity", girderOp.toFixed(3));
        frameHangers.setAttribute("opacity", girderOp.toFixed(3));
        crossheadGuide.setAttribute("opacity", girderOp.toFixed(3));
        beltGroup.setAttribute("opacity", beltOp.toFixed(3));
        linkageGroup.setAttribute("opacity", linkOp.toFixed(3));

        g1Wrap.setAttribute(
          "transform",
          `translate(${cfg.g1Pos.x.toFixed(2)}, ${(cfg.g1Pos.y + g1Drop).toFixed(2)}) scale(${g1Scale.toFixed(3)})`,
        );
        g2Wrap.setAttribute(
          "transform",
          `translate(${cfg.g2Pos.x.toFixed(2)}, ${(cfg.g2Pos.y + g2Drop).toFixed(2)}) scale(${g2Scale.toFixed(3)})`,
        );
        g3Wrap.setAttribute(
          "transform",
          `translate(${cfg.g3Pos.x.toFixed(2)}, ${(cfg.g3Pos.y + g3Drop).toFixed(2)}) scale(${g3Scale.toFixed(3)})`,
        );
        g4Wrap.setAttribute(
          "transform",
          `translate(${cfg.g4Pos.x.toFixed(2)}, ${(cfg.g4Pos.y + g4Drop).toFixed(2)}) scale(${g4Scale.toFixed(3)})`,
        );

        gear1.group.setAttribute("transform", `rotate(${radToDeg(k.theta1).toFixed(2)})`);
        gear2.group.setAttribute("transform", `rotate(${radToDeg(k.theta2).toFixed(2)})`);
        gear3.group.setAttribute("transform", `rotate(${radToDeg(k.theta3).toFixed(2)})`);
        gear4.group.setAttribute("transform", `rotate(${radToDeg(k.theta4).toFixed(2)})`);

        beltTeeth.setAttribute("stroke-dashoffset", (-k.beltLinearDisplacement).toFixed(2));

        horizontalShuttle.setAttribute(
          "transform",
          `translate(${k.horizontal.sliderPin.x.toFixed(2)}, ${cfg.drivetrainY.toFixed(2)})`,
        );
        horizontalRod.setAttribute(
          "transform",
          `translate(${k.horizontal.crankPin.x.toFixed(2)}, ${k.horizontal.crankPin.y.toFixed(2)}) rotate(${radToDeg(k.horizontal.rodAngleRad).toFixed(2)})`,
        );

        verticalRod.setAttribute(
          "transform",
          `translate(${k.vertical.crankPin.x.toFixed(2)}, ${k.vertical.crankPin.y.toFixed(2)}) rotate(${radToDeg(k.vertical.rodAngleRad).toFixed(2)})`,
        );
        sharedCrankCap.setAttribute(
          "transform",
          `translate(${k.horizontal.crankPin.x.toFixed(2)}, ${k.horizontal.crankPin.y.toFixed(2)})`,
        );

        if (isDefaultBrand) {
          verticalPushrod.setAttribute("transform", `translate(0, ${k.pistonHeadY.toFixed(2)})`);
          pistonHeadGroup.setAttribute(
            "transform",
            `translate(${cfg.iRailX.toFixed(2)}, ${k.pistonHeadY.toFixed(2)})`,
          );
          pistonTopCapGroup.setAttribute(
            "transform",
            `translate(${cfg.iRailX.toFixed(2)}, ${k.pistonCapBottomY.toFixed(2)})`,
          );
        } else {
          const strokeDelta = k.vertical.sliderPin.y - 132.5;
          const capY = 105.5 + strokeDelta * 0.45;
          verticalPushrod.setAttribute("transform", `translate(0, ${capY.toFixed(2)})`);
          pistonTopCapGroup.setAttribute("transform", `translate(${cfg.iRailX.toFixed(2)}, ${capY.toFixed(2)})`);
        }

        if (debugLayer.style.display !== "none") {
          setAttrs(dbgRodHLine, {
            x1: k.horizontal.crankPin.x.toFixed(1),
            y1: k.horizontal.crankPin.y.toFixed(1),
            x2: k.horizontal.sliderPin.x.toFixed(1),
            y2: k.horizontal.sliderPin.y.toFixed(1),
          });
          setAttrs(dbgRodVLine, {
            x1: k.vertical.crankPin.x.toFixed(1),
            y1: k.vertical.crankPin.y.toFixed(1),
            x2: k.vertical.sliderPin.x.toFixed(1),
            y2: k.vertical.sliderPin.y.toFixed(1),
          });
          setAttrs(dbgCrankDot, {
            cx: k.horizontal.crankPin.x.toFixed(1),
            cy: k.horizontal.crankPin.y.toFixed(1),
          });
          setAttrs(dbgSliderHDot, {
            cx: k.horizontal.sliderPin.x.toFixed(1),
            cy: k.horizontal.sliderPin.y.toFixed(1),
          });
          setAttrs(dbgCrossheadDot, {
            cx: k.vertical.sliderPin.x.toFixed(1),
            cy: k.vertical.sliderPin.y.toFixed(1),
          });
          setAttrs(dbgPistonHeadDot, {
            cx: cfg.iRailX.toFixed(1),
            cy: k.pistonHeadY.toFixed(1),
          });
          dbgText.textContent =
            `DEBUG · m=${cfg.module} z=${cfg.z1}:${cfg.z2} d=${cfg.gearCenterDistance.toFixed(1)}` +
            ` | Lh=${k.horizontal.rodLength.toFixed(1)} Lv=${k.vertical.rodLength.toFixed(1)}` +
            ` | xH=${k.horizontal.sliderPin.x.toFixed(1)} yI=${k.pistonHeadY.toFixed(1)}`;
        }
      }

      return { svg, setTheme, setDebug, render };
    },
  });
}
