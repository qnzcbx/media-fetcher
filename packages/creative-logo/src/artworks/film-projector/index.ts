/**
 * 01 — Film Projector / 电影放映机（高质感复古精工版）
 *
 * 视觉参考 tasks/assets/电影放映机.png：
 * - 拉丝铝合金 5 孔双胶片盘（立体双法兰厚度 + 多圈胶片卷层 + 阶梯黄铜铆钉轴芯）
 * - 倒角深蓝黑烤漆铸铁机身（尾部散热鳍片、黄铜饰边、左侧黄铜百叶格栅、顶部拱形暖光 VU 表与微颤指针、
 *   滚花银色对焦旋钮、琥珀指示灯、黄铜拨杆与弧形皮革提手）
 * - 滚花扩口黄铜镜头筒（炽热钨丝玻璃反光）与三脚铸铁黄铜云台支架
 * - 暖金羽化体积投影光束 + 浮尘光斑 + 电影级衬线字标（完整落入投影光圈内）
 */

import { computeLogoAnchors } from "../../core/anchors";
import {
  clamp,
  easeInOutCubic,
  easeOutCubic,
  lerp,
  setAttrs,
  smoothstep,
  svgEl,
} from "../../core/geometry";
import { createArtworkLifecycle } from "../../core/lifecycle";
import type { ArtworkInstance, RenderContext, ThemeMode } from "../../core/types";

interface ProjectorPalette {
  readonly bodyTop: string;
  readonly bodyMid: string;
  readonly bodyDeep: string;
  readonly bodyStroke: string;
  readonly panelInset: string;
  readonly brassSpec: string;
  readonly brassMid: string;
  readonly brassDark: string;
  readonly brassDeep: string;
  readonly aluminumLight: string;
  readonly aluminumMid: string;
  readonly aluminumDark: string;
  readonly aluminumRim: string;
  readonly silverSpec: string;
  readonly silverMid: string;
  readonly silverDark: string;
  readonly leatherTop: string;
  readonly leatherDark: string;
  readonly film: string;
  readonly filmGroove: string;
  readonly filmSprocket: string;
  readonly meterGlow: string;
  readonly meterEdge: string;
  readonly pilotGlow: string;
  readonly beamStart: string;
  readonly beamMid: string;
  readonly beamEnd: string;
  readonly beamCoreStart: string;
  readonly beamCoreEnd: string;
  readonly dust: string;
  readonly wordmark: string;
  readonly cropMark: string;
  readonly shadow: string;
}

const PALETTES: Record<ThemeMode, ProjectorPalette> = {
  light: {
    bodyTop: "#445463",
    bodyMid: "#1F2B36",
    bodyDeep: "#0E161E",
    bodyStroke: "#0B1117",
    panelInset: "#152029",
    brassSpec: "#FDE3A3",
    brassMid: "#C9923E",
    brassDark: "#7D5419",
    brassDeep: "#4B300B",
    aluminumLight: "#F2F4F7",
    aluminumMid: "#C3CBD2",
    aluminumDark: "#828D97",
    aluminumRim: "#3B454F",
    silverSpec: "#FFFFFF",
    silverMid: "#CDD4DC",
    silverDark: "#636E79",
    leatherTop: "#9B6232",
    leatherDark: "#5A3214",
    film: "#181C21",
    filmGroove: "#48525C",
    filmSprocket: "#D8E0E7",
    meterGlow: "#FFE69C",
    meterEdge: "#D27922",
    pilotGlow: "#FF9F33",
    beamStart: "rgba(241, 188, 96, 0.44)",
    beamMid: "rgba(244, 198, 120, 0.20)",
    beamEnd: "rgba(244, 198, 120, 0)",
    beamCoreStart: "rgba(255, 241, 196, 0.56)",
    beamCoreEnd: "rgba(255, 232, 168, 0)",
    dust: "#E5B454",
    wordmark: "#111B21",
    cropMark: "#B58136",
    shadow: "rgba(20, 26, 32, 0.20)",
  },
  dark: {
    bodyTop: "#5B6F82",
    bodyMid: "#2A3947",
    bodyDeep: "#141D26",
    bodyStroke: "#6D8094",
    panelInset: "#1A2631",
    brassSpec: "#FFF0C2",
    brassMid: "#DFA74E",
    brassDark: "#966722",
    brassDeep: "#5B3B0E",
    aluminumLight: "#E8EEF4",
    aluminumMid: "#AAB6C2",
    aluminumDark: "#6A7784",
    aluminumRim: "#CFD8E2",
    silverSpec: "#FFFFFF",
    silverMid: "#D8E1EA",
    silverDark: "#748392",
    leatherTop: "#B3743F",
    leatherDark: "#6A3D19",
    film: "#12161A",
    filmGroove: "#5A6774",
    filmSprocket: "#DCE4EC",
    meterGlow: "#FFEDA8",
    meterEdge: "#E58B2E",
    pilotGlow: "#FFB04D",
    beamStart: "rgba(255, 212, 126, 0.34)",
    beamMid: "rgba(255, 214, 136, 0.13)",
    beamEnd: "rgba(255, 214, 136, 0)",
    beamCoreStart: "rgba(255, 244, 204, 0.38)",
    beamCoreEnd: "rgba(255, 236, 178, 0)",
    dust: "#F9D685",
    wordmark: "#F6F0E4",
    cropMark: "#DCA752",
    shadow: "rgba(0, 0, 0, 0.48)",
  },
};

interface CinemaReelNode {
  readonly group: SVGGElement;
  readonly spin: SVGGElement;
  readonly cx: number;
  readonly cy: number;
  readonly outerR: number;
  readonly filmR: number;
}

interface DustSpec {
  readonly x: number;
  readonly y: number;
  readonly r: number;
  readonly vx: number;
  readonly vy: number;
  readonly phase: number;
}

interface DustParticle extends DustSpec {
  readonly node: SVGCircleElement;
}

/**
 * 程序化生成高质感拉丝铝合金 5 孔电影胶片盘：
 * - 后侧立体法兰厚度月牙边
 * - 多圈同心胶片卷层与反光纹理
 * - 5 个大圆角梯形镂空窗口 + 拉丝金属渐变外盘
 * - 阶梯黄铜中心轴套、6 颗黄铜铆钉与中心轴孔
 */
function buildCinemaReel(
  uid: string,
  cx: number,
  cy: number,
  outerR: number,
  filmR: number,
  spokeCount = 5,
): CinemaReelNode {
  const g = svgEl("g", { class: "cinema-reel" });

  // 静止后法兰立体厚度边（向左微偏 2.4px 呈现双层金属卷盘厚度）
  const backFlange = svgEl("circle", {
    cx: (cx - 2.3).toFixed(1),
    cy: (cy - 0.5).toFixed(1),
    r: outerR.toFixed(1),
    fill: `url(#${uid}-aluminum-dark)`,
    "stroke-width": 1.0,
    class: "p-reel-rim-stroke",
  });

  const spin = svgEl("g", { class: "reel-spin", transform: `translate(${cx}, ${cy})` });

  // 卷绕的深色 35mm 胶片卷层
  const filmCoil = svgEl("circle", { cx: 0, cy: 0, r: filmR.toFixed(1), class: "p-film" });
  const filmGrooves: SVGElement[] = [];
  for (let rr = filmR - 2.6; rr > outerR * 0.34; rr -= 2.8) {
    filmGrooves.push(
      svgEl("circle", {
        cx: 0,
        cy: 0,
        r: rr.toFixed(1),
        fill: "none",
        "stroke-width": 0.65,
        opacity: 0.42,
        class: "p-film-groove",
      }),
    );
  }

  // 经典 5 孔扇形镂空铝盘路径
  const innerHubR = outerR * 0.31;
  const cutoutInner = outerR * 0.39;
  const cutoutOuter = outerR * 0.82;
  let d = `M ${outerR} 0 A ${outerR} ${outerR} 0 1 0 ${-outerR} 0 A ${outerR} ${outerR} 0 1 0 ${outerR} 0 Z`;

  const halfSpan = (Math.PI / spokeCount) * 0.58;
  for (let i = 0; i < spokeCount; i++) {
    const a0 = (i * 2 * Math.PI) / spokeCount - halfSpan;
    const a1 = (i * 2 * Math.PI) / spokeCount + halfSpan;
    const x0 = Math.cos(a0) * cutoutOuter;
    const y0 = Math.sin(a0) * cutoutOuter;
    const x1 = Math.cos(a1) * cutoutOuter;
    const y1 = Math.sin(a1) * cutoutOuter;
    const x2 = Math.cos(a1) * cutoutInner;
    const y2 = Math.sin(a1) * cutoutInner;
    const x3 = Math.cos(a0) * cutoutInner;
    const y3 = Math.sin(a0) * cutoutInner;
    d +=
      ` M ${x0.toFixed(2)} ${y0.toFixed(2)}` +
      ` A ${cutoutOuter.toFixed(2)} ${cutoutOuter.toFixed(2)} 0 0 1 ${x1.toFixed(2)} ${y1.toFixed(2)}` +
      ` L ${x2.toFixed(2)} ${y2.toFixed(2)}` +
      ` A ${cutoutInner.toFixed(2)} ${cutoutInner.toFixed(2)} 0 0 0 ${x3.toFixed(2)} ${y3.toFixed(2)} Z`;
  }

  const plate = svgEl("path", {
    d,
    "fill-rule": "evenodd",
    fill: `url(#${uid}-aluminum)`,
    "stroke-width": 1.15,
    class: "p-reel-rim-stroke",
  });

  // 外缘精致金属倒角高光环
  const bevelRim = svgEl("circle", {
    cx: 0,
    cy: 0,
    r: (outerR - 1.5).toFixed(2),
    fill: "none",
    stroke: "#ffffff",
    "stroke-width": 0.9,
    opacity: 0.45,
  });

  // 阶梯黄铜中心轮毂 + 6 颗螺栓 + 金属轴芯
  const hubOuter = svgEl("circle", {
    cx: 0,
    cy: 0,
    r: innerHubR.toFixed(2),
    fill: `url(#${uid}-brass)`,
    "stroke-width": 1.0,
    class: "p-brass-dark-stroke",
  });
  const hubMid = svgEl("circle", {
    cx: 0,
    cy: 0,
    r: (innerHubR * 0.62).toFixed(2),
    fill: `url(#${uid}-brass-v)`,
    "stroke-width": 0.85,
    class: "p-brass-dark-stroke",
  });
  const hubSpindle = svgEl("circle", {
    cx: 0,
    cy: 0,
    r: (innerHubR * 0.28).toFixed(2),
    class: "p-panel-inset",
  });

  spin.append(filmCoil, ...filmGrooves, plate, bevelRim, hubOuter, hubMid, hubSpindle);

  // 轴毂外圈 6 颗微型黄铜铆钉
  for (let i = 0; i < 6; i++) {
    const a = (i * Math.PI) / 3 + Math.PI / 6;
    const rr = innerHubR * 0.80;
    spin.append(
      svgEl("circle", {
        cx: (Math.cos(a) * rr).toFixed(2),
        cy: (Math.sin(a) * rr).toFixed(2),
        r: 1.05,
        class: "p-brass-deep",
      }),
    );
  }

  g.append(backFlange, spin);
  return { group: g, spin, cx, cy, outerR, filmR };
}

export function createFilmProjectorArtwork(): ArtworkInstance {
  const uid = `fp-${Math.random().toString(36).slice(2, 8)}`;

  return createArtworkLifecycle({
    id: "film-projector",
    title: "Film Projector",
    subtitle: "电影放映机",
    description: "精工复古 35mm 金属放映机驱动拉丝双胶片盘与暖金光束，品牌字标在光影中聚焦显影。",
    policy: {
      idleMode: "continuous",
      defaultLoop: true,
      resumePolicy: "continue",
    },
    entranceDuration: 2.7,
    interactionDuration: 2.7,
    interactionTriggersEntrance: true,
    loopReplaysEntrance: false,

    build(container, { brand }) {
      const vbW = brand.viewBox.width || 600;
      const vbH = brand.viewBox.height || 200;

      const projFontSize = brand.name.length > 14 ? 36 : 42;
      const anchors = computeLogoAnchors(brand, {
        centerX: 418,
        baseline: 124,
        fontSize: projFontSize,
        charWidthRatio: 0.54,
      });

      const svg = svgEl("svg", {
        viewBox: `0 0 ${vbW} ${vbH}`,
        width: vbW,
        height: vbH,
        xmlns: "http://www.w3.org/2000/svg",
      });

      // ==================== 1. 高质感多段金属与光学渐变定义 ====================
      const stopBeamStart = svgEl("stop", { offset: "0%" });
      const stopBeamMid = svgEl("stop", { offset: "54%" });
      const stopBeamEnd = svgEl("stop", { offset: "100%" });
      const beamGrad = svgEl("linearGradient", { id: `${uid}-beam`, x1: "0%", y1: "50%", x2: "100%", y2: "50%" }, [
        stopBeamStart,
        stopBeamMid,
        stopBeamEnd,
      ]);

      const stopCoreStart = svgEl("stop", { offset: "0%" });
      const stopCoreEnd = svgEl("stop", { offset: "78%" });
      const coreGrad = svgEl("linearGradient", { id: `${uid}-core`, x1: "0%", y1: "50%", x2: "100%", y2: "50%" }, [
        stopCoreStart,
        stopCoreEnd,
      ]);

      // 深蓝黑烤漆铸铁机身渐变
      const sBody0 = svgEl("stop", { offset: "0%" });
      const sBody1 = svgEl("stop", { offset: "18%" });
      const sBody2 = svgEl("stop", { offset: "62%" });
      const sBody3 = svgEl("stop", { offset: "100%" });
      const bodyGrad = svgEl("linearGradient", { id: `${uid}-body`, x1: "0%", y1: "0%", x2: "0%", y2: "100%" }, [
        sBody0,
        sBody1,
        sBody2,
        sBody3,
      ]);

      // 车削古铜黄铜渐变（横向高光 + 竖向圆柱高光）
      const sBrass0 = svgEl("stop", { offset: "0%" });
      const sBrass1 = svgEl("stop", { offset: "26%" });
      const sBrass2 = svgEl("stop", { offset: "56%" });
      const sBrass3 = svgEl("stop", { offset: "82%" });
      const sBrass4 = svgEl("stop", { offset: "100%" });
      const brassGrad = svgEl("linearGradient", { id: `${uid}-brass`, x1: "0%", y1: "0%", x2: "0%", y2: "100%" }, [
        sBrass0,
        sBrass1,
        sBrass2,
        sBrass3,
        sBrass4,
      ]);
      const sBrassV0 = svgEl("stop", { offset: "0%" });
      const sBrassV1 = svgEl("stop", { offset: "35%" });
      const sBrassV2 = svgEl("stop", { offset: "70%" });
      const sBrassV3 = svgEl("stop", { offset: "100%" });
      const brassVertGrad = svgEl("linearGradient", { id: `${uid}-brass-v`, x1: "0%", y1: "0%", x2: "100%", y2: "0%" }, [
        sBrassV0,
        sBrassV1,
        sBrassV2,
        sBrassV3,
      ]);

      // 拉丝铝合金胶片盘渐变（斜向金属拉丝光泽）
      const sAl0 = svgEl("stop", { offset: "0%" });
      const sAl1 = svgEl("stop", { offset: "32%" });
      const sAl2 = svgEl("stop", { offset: "54%" });
      const sAl3 = svgEl("stop", { offset: "80%" });
      const sAl4 = svgEl("stop", { offset: "100%" });
      const aluminumGrad = svgEl("linearGradient", { id: `${uid}-aluminum`, x1: "12%", y1: "8%", x2: "88%", y2: "92%" }, [
        sAl0,
        sAl1,
        sAl2,
        sAl3,
        sAl4,
      ]);
      const sAlDark0 = svgEl("stop", { offset: "0%" });
      const sAlDark1 = svgEl("stop", { offset: "100%" });
      const aluminumDarkGrad = svgEl("linearGradient", { id: `${uid}-aluminum-dark`, x1: "0%", y1: "0%", x2: "0%", y2: "100%" }, [
        sAlDark0,
        sAlDark1,
      ]);

      // 银色滚花旋钮金属渐变
      const sSil0 = svgEl("stop", { offset: "0%" });
      const sSil1 = svgEl("stop", { offset: "48%" });
      const sSil2 = svgEl("stop", { offset: "100%" });
      const silverGrad = svgEl("linearGradient", { id: `${uid}-silver`, x1: "15%", y1: "10%", x2: "85%", y2: "90%" }, [
        sSil0,
        sSil1,
        sSil2,
      ]);

      // 暖光 VU 表盘径向背光渐变
      const sMeter0 = svgEl("stop", { offset: "0%" });
      const sMeter1 = svgEl("stop", { offset: "100%" });
      const meterGrad = svgEl("radialGradient", { id: `${uid}-meter`, cx: "50%", cy: "85%", r: "80%" }, [
        sMeter0,
        sMeter1,
      ]);

      // 镜头炽热钨丝玻璃径向渐变
      const lensGlassGrad = svgEl("radialGradient", { id: `${uid}-lens-hot`, cx: "45%", cy: "48%", r: "58%" }, [
        svgEl("stop", { offset: "0%", "stop-color": "#ffffff" }),
        svgEl("stop", { offset: "38%", "stop-color": "#fff2be" }),
        svgEl("stop", { offset: "78%", "stop-color": "#e8a53d" }),
        svgEl("stop", { offset: "100%", "stop-color": "#804e10" }),
      ]);

      // 皮革提手渐变
      const sLea0 = svgEl("stop", { offset: "0%" });
      const sLea1 = svgEl("stop", { offset: "100%" });
      const leatherGrad = svgEl("linearGradient", { id: `${uid}-leather`, x1: "0%", y1: "0%", x2: "0%", y2: "100%" }, [
        sLea0,
        sLea1,
      ]);

      // 光束上下羽化遮罩
      const beamFeatherGrad = svgEl("linearGradient", { id: `${uid}-feather`, x1: "0%", y1: "0%", x2: "0%", y2: "100%" }, [
        svgEl("stop", { offset: "0%", "stop-color": "#000" }),
        svgEl("stop", { offset: "10%", "stop-color": "#fff" }),
        svgEl("stop", { offset: "90%", "stop-color": "#fff" }),
        svgEl("stop", { offset: "100%", "stop-color": "#000" }),
      ]);
      const beamMask = svgEl("mask", { id: `${uid}-beam-mask` }, [
        svgEl("rect", { x: 194, y: 6, width: 402, height: 190, fill: `url(#${uid}-feather)` }),
      ]);

      const blurNode = svgEl("feGaussianBlur", { in: "SourceGraphic", stdDeviation: "0" });
      const focusFilter = svgEl("filter", { id: `${uid}-focus`, x: "-10%", y: "-20%", width: "120%", height: "140%" }, [
        blurNode,
      ]);

      const beamClip = svgEl("clipPath", { id: `${uid}-beam-clip` }, [
        svgEl("polygon", { points: "198,94 592,10 592,194 198,128" }),
      ]);

      svg.append(
        svgEl("defs", {}, [
          beamGrad,
          coreGrad,
          bodyGrad,
          brassGrad,
          brassVertGrad,
          aluminumGrad,
          aluminumDarkGrad,
          silverGrad,
          meterGrad,
          lensGlassGrad,
          leatherGrad,
          beamFeatherGrad,
          beamMask,
          focusFilter,
          beamClip,
        ]),
      );

      // ==================== 2. 暖金体积投影光束层 ====================
      const beamLayer = svgEl("g", { class: "beam-layer", mask: `url(#${uid}-beam-mask)` });
      const beamCone = svgEl("polygon", {
        points: "198,94 592,10 592,194 198,128",
        fill: `url(#${uid}-beam)`,
      });
      const beamCore = svgEl("polygon", {
        points: "199,98 590,38 590,182 199,124",
        fill: `url(#${uid}-core)`,
      });

      const dustLayer = svgEl("g", { "clip-path": `url(#${uid}-beam-clip)` });
      const dustSpecs: readonly DustSpec[] = [
        { x: 248, y: 98, r: 1.35, vx: 5.5, vy: -2.0, phase: 0.4 },
        { x: 304, y: 136, r: 1.0, vx: 4.2, vy: 1.6, phase: 1.7 },
        { x: 358, y: 74, r: 1.4, vx: 5.0, vy: 1.4, phase: 2.9 },
        { x: 416, y: 148, r: 1.15, vx: 3.8, vy: -1.5, phase: 4.1 },
        { x: 468, y: 76, r: 1.3, vx: 4.6, vy: 1.9, phase: 2.1 },
        { x: 518, y: 132, r: 1.0, vx: 3.5, vy: -1.2, phase: 5.0 },
        { x: 282, y: 80, r: 0.9, vx: 4.8, vy: 1.1, phase: 0.9 },
        { x: 444, y: 64, r: 1.1, vx: 4.0, vy: -1.4, phase: 3.6 },
      ];
      const dustNodes: DustParticle[] = dustSpecs.map((d) => {
        const node = svgEl("circle", { cx: d.x, cy: d.y, r: d.r, class: "p-dust" });
        dustLayer.append(node);
        return { node, ...d };
      });
      beamLayer.append(beamCone, beamCore, dustLayer);

      // ==================== 3. 电影标题投影字标层 ====================
      const projectionGroup = svgEl("g", { class: "projection-wordmark" });
      const wordmarkWrap = svgEl("g", { filter: `url(#${uid}-focus)` });

      const cx0 = 262;
      const cx1 = 576;
      const cy0 = 80;
      const cy1 = 140;
      const ck = 10;
      const cropMarks = svgEl("path", {
        d: [
          `M ${cx0} ${cy0 + ck} L ${cx0} ${cy0} L ${cx0 + ck} ${cy0}`,
          `M ${cx1 - ck} ${cy0} L ${cx1} ${cy0} L ${cx1} ${cy0 + ck}`,
          `M ${cx0} ${cy1 - ck} L ${cx0} ${cy1} L ${cx0 + ck} ${cy1}`,
          `M ${cx1 - ck} ${cy1} L ${cx1} ${cy1} L ${cx1} ${cy1 - ck}`,
        ].join(" "),
        fill: "none",
        "stroke-width": 1.5,
        "stroke-linecap": "square",
        class: "p-crop",
      });

      const serifDisplay = `Georgia, "Times New Roman", "Palatino Linotype", serif`;
      const wordmarkText = svgEl(
        "text",
        {
          x: anchors.box.cx,
          y: anchors.baseline,
          "text-anchor": "middle",
          "font-family": serifDisplay,
          "font-size": projFontSize,
          "font-weight": "700",
          "letter-spacing": "0.8",
          class: "p-wordmark",
        },
        [brand.name],
      );

      wordmarkWrap.append(wordmarkText);
      projectionGroup.append(cropMarks, wordmarkWrap);

      // ==================== 4. 复古精工 35mm 放映机主体 ====================
      const projectorGroup = svgEl("g", { class: "projector-rig", transform: "translate(-20, 0)" });
      const groundShadow = svgEl("ellipse", { cx: 122, cy: 185, rx: 56, ry: 4.8, class: "p-shadow" });

      // 4.1 三脚铸铁黄铜云台支架（左/中/右三腿 + 黄铜升降中柱 + 黄铜横撑 + 车削黄铜脚垫）
      const standGroup = svgEl("g", { class: "projector-stand" }, [
        // 后方中腿与脚垫
        svgEl("rect", { x: 118.5, y: 151, width: 7, height: 27, rx: 2, fill: `url(#${uid}-body)` }),
        svgEl("rect", { x: 114, y: 175.5, width: 16, height: 4.5, rx: 1.8, fill: `url(#${uid}-brass)` }),
        // 黄铜中柱滚花升降套筒
        svgEl("rect", { x: 115, y: 150, width: 14, height: 11, rx: 1.5, fill: `url(#${uid}-brass-v)`, "stroke-width": 0.7, class: "p-brass-dark-stroke" }),
        ...[118, 120.5, 123, 125.5].map((kx) =>
          svgEl("line", { x1: kx, y1: 151, x2: kx, y2: 160, "stroke-width": 0.7, class: "p-brass-dark-stroke", opacity: 0.65 }),
        ),
        // 黄铜水平三脚拉杆
        svgEl("path", { d: "M 92 170 L 152 170", "stroke-width": 2.6, "stroke-linecap": "round", class: "p-brass-stroke" }),
        // 左斜铸铁腿 + 金属高光
        svgEl("path", { d: "M 105 147 L 80 179 L 89 179 L 114 150 Z", fill: `url(#${uid}-body)`, "stroke-width": 0.8, class: "p-body-stroke" }),
        svgEl("line", { x1: 106, y1: 149, x2: 83, y2: 177, "stroke-width": 1.0, stroke: "#ffffff", opacity: 0.24 }),
        // 右斜铸铁腿 + 金属高光
        svgEl("path", { d: "M 139 147 L 164 179 L 155 179 L 130 150 Z", fill: `url(#${uid}-body)`, "stroke-width": 0.8, class: "p-body-stroke" }),
        svgEl("line", { x1: 138, y1: 149, x2: 161, y2: 177, "stroke-width": 1.0, stroke: "#ffffff", opacity: 0.24 }),
        // 左右车削黄铜脚箍与宽脚掌
        svgEl("rect", { x: 78, y: 176, width: 13, height: 4.5, rx: 1.5, fill: `url(#${uid}-brass-v)` }),
        svgEl("rect", { x: 74, y: 180, width: 21, height: 4.2, rx: 1.8, fill: `url(#${uid}-brass)`, "stroke-width": 0.7, class: "p-brass-dark-stroke" }),
        svgEl("rect", { x: 153, y: 176, width: 13, height: 4.5, rx: 1.5, fill: `url(#${uid}-brass-v)` }),
        svgEl("rect", { x: 149, y: 180, width: 21, height: 4.2, rx: 1.8, fill: `url(#${uid}-brass)`, "stroke-width": 0.7, class: "p-brass-dark-stroke" }),
        // 云台黄铜承托大圆盘
        svgEl("rect", { x: 96, y: 143.5, width: 52, height: 6.5, rx: 2.8, fill: `url(#${uid}-brass)`, "stroke-width": 0.85, class: "p-brass-dark-stroke" }),
        svgEl("rect", { x: 104, y: 141, width: 36, height: 4, rx: 1.5, class: "p-panel-inset" }),
      ]);

      // 4.2 卷盘支撑臂与弧形复古皮革提手
      const reelArms = svgEl("g", { class: "reel-arms" }, [
        svgEl("path", { d: "M 94 86 L 80 54 L 89 50 L 104 85 Z", fill: `url(#${uid}-body)` }),
        svgEl("path", { d: "M 138 86 L 149 58 L 158 61 L 148 86 Z", fill: `url(#${uid}-body)` }),
        // 复古棕色弧形皮革提手带（呼应参考图双盘之间的皮带拱弧）
        svgEl("path", {
          d: "M 96 84 Q 114 67 136 82 L 144 84 Q 118 61 90 84 Z",
          fill: `url(#${uid}-leather)`,
          "stroke-width": 0.75,
          class: "p-brass-dark-stroke",
        }),
        svgEl("path", {
          d: "M 96 81 Q 115 67 137 80",
          fill: "none",
          "stroke-width": 0.85,
          "stroke-dasharray": "2 2",
          stroke: "#f6d7a0",
          opacity: 0.65,
        }),
      ]);

      // 4.3 动态齿孔胶片路径
      const filmPathD = "M 103 73 Q 116 83 122 92 L 166 95 Q 172 108 166 120 L 154 128 Q 146 122 149 102 L 158 80";
      const filmBase = svgEl("path", {
        d: filmPathD,
        fill: "none",
        "stroke-width": 4.2,
        "stroke-linecap": "round",
        "stroke-linejoin": "round",
        class: "p-film-stroke",
      });
      const filmTicks = svgEl("path", {
        d: filmPathD,
        fill: "none",
        "stroke-width": 1.5,
        "stroke-dasharray": "2.4 4.2",
        "stroke-dashoffset": "0",
        class: "p-film-sprocket",
      });

      const feedReel = buildCinemaReel(uid, 84, 51, 35, 27, 5);
      const takeupReel = buildCinemaReel(uid, 152, 58, 27, 20, 5);

      // 4.4 尾部金属散热鳍片 + 倒角烤漆铸铁机身 + 精细前控面板
      const rearFins = svgEl("g", { class: "rear-fins" }, [
        svgEl("rect", { x: 60, y: 94, width: 11, height: 39, rx: 3.2, fill: `url(#${uid}-body)`, "stroke-width": 0.9, class: "p-body-stroke" }),
        ...[97.5, 102.5, 107.5, 112.5, 117.5, 122.5, 127.5].map((fy) =>
          svgEl("line", { x1: 61.5, y1: fy, x2: 70, y2: fy, "stroke-width": 1.6, "stroke-linecap": "round", class: "p-panel-stroke" }),
        ),
        ...[96.5, 101.5, 106.5, 111.5, 116.5, 121.5, 126.5].map((fy) =>
          svgEl("line", { x1: 62, y1: fy, x2: 69, y2: fy, "stroke-width": 0.7, stroke: "#ffffff", opacity: 0.22 }),
        ),
      ]);

      // 顶部拱形暖光 VU 表盘 + 微颤指针
      const meterNeedle = svgEl("line", {
        x1: 138,
        y1: 109.5,
        x2: 138,
        y2: 96.5,
        "stroke-width": 1.0,
        "stroke-linecap": "round",
        stroke: "#261608",
      });
      const lampGlowWindow = svgEl("path", {
        d: "M 127 104 A 15 15 0 0 1 149 104 L 145.5 110.5 A 9.5 9.5 0 0 0 130.5 110.5 Z",
        fill: `url(#${uid}-meter)`,
        "stroke-width": 1.0,
        class: "p-brass-dark-stroke",
      });
      const vuMeterGroup = svgEl("g", { class: "projector-vu-meter" }, [
        lampGlowWindow,
        // 表盘刻度弧
        svgEl("path", {
          d: "M 129.5 104.5 A 12 12 0 0 1 146.5 104.5",
          fill: "none",
          stroke: "#6a3a10",
          "stroke-width": 0.7,
          "stroke-dasharray": "1.2 2.2",
        }),
        meterNeedle,
        svgEl("circle", { cx: 138, cy: 109.5, r: 1.5, fill: `url(#${uid}-brass)` }),
      ]);

      // 发光琥珀色指示灯
      const lampIndicator = svgEl("circle", { cx: 157, cy: 112.5, r: 3.1, class: "p-pilot-glow" });
      const pilotLampGroup = svgEl("g", { class: "projector-pilot" }, [
        svgEl("circle", { cx: 157, cy: 112.5, r: 4.4, fill: `url(#${uid}-brass)`, "stroke-width": 0.7, class: "p-brass-dark-stroke" }),
        lampIndicator,
        svgEl("circle", { cx: 156, cy: 111.4, r: 1.0, fill: "#ffffff", opacity: 0.85 }),
      ]);

      // 中央拉丝银色滚花对焦旋钮
      const silverKnobGroup = svgEl("g", { class: "projector-silver-knob", transform: "translate(136, 124)" }, [
        svgEl("circle", { cx: 0.8, cy: 1.2, r: 9.2, fill: "#000000", opacity: 0.35 }),
        svgEl("circle", { cx: 0, cy: 0, r: 9.0, fill: `url(#${uid}-brass-v)`, "stroke-width": 0.8, class: "p-brass-dark-stroke" }),
        svgEl("circle", { cx: 0, cy: 0, r: 7.4, fill: `url(#${uid}-silver)`, "stroke-width": 0.8, class: "p-body-stroke" }),
        svgEl("circle", { cx: 0, cy: 0, r: 5.2, fill: "none", stroke: "#ffffff", "stroke-width": 0.7, opacity: 0.5 }),
        svgEl("line", { x1: -2.2, y1: -5.4, x2: -4.2, y2: -1.4, stroke: "#ffffff", "stroke-width": 1.1, opacity: 0.55, "stroke-linecap": "round" }),
      ]);

      // 右下黄铜拨杆开关
      const toggleLeverGroup = svgEl("g", { class: "projector-lever" }, [
        svgEl("circle", { cx: 156, cy: 129.5, r: 3.6, fill: `url(#${uid}-brass)`, "stroke-width": 0.7, class: "p-brass-dark-stroke" }),
        svgEl("line", { x1: 156, y1: 129.5, x2: 164.5, y2: 123, "stroke-width": 2.4, "stroke-linecap": "round", class: "p-brass-stroke" }),
        svgEl("circle", { cx: 165, cy: 122.5, r: 2.3, fill: `url(#${uid}-brass)`, "stroke-width": 0.6, class: "p-brass-dark-stroke" }),
      ]);

      // 左侧 4 根精致黄铜百叶散热格栅
      const brassGrilleGroup = svgEl("g", { class: "projector-grille" }, [
        svgEl("rect", { x: 83, y: 104, width: 35, height: 22, rx: 3.5, class: "p-panel-inset", "stroke-width": 0.9, "stroke-opacity": 0.7 }),
        ...[107.2, 111.8, 116.4, 121.0].map((gy) =>
          svgEl("rect", {
            x: 86,
            y: gy,
            width: 29,
            height: 2.3,
            rx: 1.1,
            fill: `url(#${uid}-brass)`,
          }),
        ),
      ]);

      const bodyGroup = svgEl("g", { class: "projector-body" }, [
        rearFins,
        // 烤漆铸铁外主体（带圆润倒角高光与黄铜包边线）
        svgEl("rect", {
          x: 68,
          y: 84,
          width: 109,
          height: 59,
          rx: 11,
          fill: `url(#${uid}-body)`,
          "stroke-width": 1.3,
          class: "p-body-stroke",
        }),
        // 机身顶部细腻金属倒角高光
        svgEl("path", {
          d: "M 79 86.4 H 166",
          "stroke-width": 1.5,
          "stroke-linecap": "round",
          stroke: "#ffffff",
          opacity: 0.34,
        }),
        // 前控面板内嵌框 + 古铜细饰边
        svgEl("rect", {
          x: 75,
          y: 90,
          width: 95,
          height: 47,
          rx: 6.5,
          class: "p-panel-inset",
          "stroke-width": 1.0,
          "stroke-opacity": 0.78,
          stroke: `url(#${uid}-brass)`,
        }),
        // 四角微型黄铜铆钉
        ...[
          [79.5, 94.5],
          [165.5, 94.5],
          [79.5, 132.5],
          [165.5, 132.5],
        ].map(([rx, ry]) =>
          svgEl("circle", { cx: rx, cy: ry, r: 1.5, fill: `url(#${uid}-brass)` }),
        ),
        brassGrilleGroup,
        vuMeterGroup,
        silverKnobGroup,
        pilotLampGroup,
        toggleLeverGroup,
      ]);

      // 4.5 滚花扩口黄铜镜头筒（含滚花对焦环 + 扩口遮光罩 + 炽热钨丝玻璃镜片）
      const lensGroup = svgEl("g", { class: "projector-lens" }, [
        // 机身侧黄铜法兰基座
        svgEl("rect", { x: 175, y: 95, width: 7, height: 32, rx: 1.8, fill: `url(#${uid}-brass)`, "stroke-width": 0.75, class: "p-brass-dark-stroke" }),
        // 滚花对焦黄铜环
        svgEl("rect", { x: 182, y: 98, width: 11, height: 26, rx: 1.4, fill: `url(#${uid}-brass)`, "stroke-width": 0.7, class: "p-brass-dark-stroke" }),
        ...[184.5, 187.0, 189.5, 191.5].map((lx) =>
          svgEl("line", { x1: lx, y1: 99, x2: lx, y2: 123, "stroke-width": 0.85, class: "p-brass-dark-stroke", opacity: 0.72 }),
        ),
        // 深色光学镜筒中段
        svgEl("rect", { x: 193, y: 99, width: 10, height: 24, rx: 1.0, fill: `url(#${uid}-body)`, "stroke-width": 0.7, class: "p-body-stroke" }),
        // 扩口古铜色镜头罩
        svgEl("polygon", {
          points: "203,98 220,94 220,128 203,124",
          fill: `url(#${uid}-brass)`,
          "stroke-width": 0.85,
          class: "p-brass-dark-stroke",
        }),
        svgEl("line", { x1: 213, y1: 96, x2: 213, y2: 126, "stroke-width": 1.1, class: "p-brass-dark-stroke", opacity: 0.55 }),
        // 发光钨丝凸面玻璃镜片
        svgEl("ellipse", { cx: 220, cy: 111, rx: 3.6, ry: 15.2, fill: `url(#${uid}-lens-hot)`, "stroke-width": 0.85, class: "p-brass-dark-stroke" }),
        svgEl("ellipse", { cx: 219.2, cy: 106, rx: 1.3, ry: 4.5, fill: "#ffffff", opacity: 0.85 }),
      ]);

      projectorGroup.append(
        groundShadow,
        standGroup,
        reelArms,
        filmBase,
        filmTicks,
        feedReel.group,
        takeupReel.group,
        bodyGroup,
        lensGroup,
      );

      // ==================== 5. Debug 辅助线层 ====================
      const debugLayer = svgEl("g", { class: "debug-layer", style: "display:none" }, [
        svgEl("rect", { x: 1, y: 1, width: vbW - 2, height: vbH - 2, fill: "none", stroke: "#38bdf8", "stroke-width": 1, "stroke-dasharray": "4 4", opacity: 0.65 }),
        svgEl("line", { x1: 200, y1: 111, x2: 592, y2: 111, stroke: "#f59e0b", "stroke-width": 1, "stroke-dasharray": "5 3" }),
        svgEl("polyline", { points: "592,10 198,94 198,128 592,194", fill: "none", stroke: "#f59e0b", "stroke-width": 0.9, opacity: 0.7 }),
        svgEl("g", { transform: "translate(-20, 0)" }, [
          svgEl("circle", { cx: feedReel.cx, cy: feedReel.cy, r: feedReel.outerR, fill: "none", stroke: "#22c55e", "stroke-width": 1, "stroke-dasharray": "3 3" }),
          svgEl("circle", { cx: feedReel.cx, cy: feedReel.cy, r: 3, fill: "#ef4444" }),
          svgEl("circle", { cx: takeupReel.cx, cy: takeupReel.cy, r: takeupReel.outerR, fill: "none", stroke: "#22c55e", "stroke-width": 1, "stroke-dasharray": "3 3" }),
          svgEl("circle", { cx: takeupReel.cx, cy: takeupReel.cy, r: 3, fill: "#ef4444" }),
          svgEl("path", { d: filmPathD, fill: "none", stroke: "#ec4899", "stroke-width": 1.2, "stroke-dasharray": "2 2" }),
        ]),
        svgEl("rect", { x: anchors.box.x, y: anchors.box.y, width: anchors.box.width, height: anchors.box.height, fill: "none", stroke: "#a855f7", "stroke-width": 1, "stroke-dasharray": "4 3" }),
        svgEl("line", { x1: anchors.box.x, y1: anchors.baseline, x2: anchors.box.right, y2: anchors.baseline, stroke: "#ef4444", "stroke-width": 1, opacity: 0.8 }),
        svgEl("text", { x: 8, y: 14, fill: "#38bdf8", "font-family": "monospace", "font-size": 10 }, [
          `DEBUG · feed(${feedReel.cx - 20},${feedReel.cy}) R=${feedReel.outerR} | takeup(${takeupReel.cx - 20},${takeupReel.cy}) R=${takeupReel.outerR} | ratio=${(feedReel.filmR / takeupReel.filmR).toFixed(2)}x`,
        ]),
      ]);

      svg.append(beamLayer, projectionGroup, projectorGroup, debugLayer);
      container.append(svg);

      // 实际渲染后自动微调电影画幅四角裁切标（收紧在光束范围内且上下对称）
      try {
        const bb = wordmarkText.getBBox();
        if (bb && bb.width > 40) {
          const rx0 = Math.max(256, bb.x - 14);
          const rx1 = Math.min(580, bb.x + bb.width + 14);
          const ry0 = Math.max(76, bb.y - 4);
          const ry1 = Math.min(144, bb.y + bb.height + 4);
          cropMarks.setAttribute(
            "d",
            [
              `M ${rx0.toFixed(1)} ${(ry0 + ck).toFixed(1)} L ${rx0.toFixed(1)} ${ry0.toFixed(1)} L ${(rx0 + ck).toFixed(1)} ${ry0.toFixed(1)}`,
              `M ${(rx1 - ck).toFixed(1)} ${ry0.toFixed(1)} L ${rx1.toFixed(1)} ${ry0.toFixed(1)} L ${rx1.toFixed(1)} ${(ry0 + ck).toFixed(1)}`,
              `M ${rx0.toFixed(1)} ${(ry1 - ck).toFixed(1)} L ${rx0.toFixed(1)} ${ry1.toFixed(1)} L ${(rx0 + ck).toFixed(1)} ${ry1.toFixed(1)}`,
              `M ${(rx1 - ck).toFixed(1)} ${ry1.toFixed(1)} L ${rx1.toFixed(1)} ${ry1.toFixed(1)} L ${rx1.toFixed(1)} ${(ry1 - ck).toFixed(1)}`,
            ].join(" "),
          );
        }
      } catch {
        /* 保持默认估算角标 */
      }

      function setTheme(theme: ThemeMode): void {
        const p = PALETTES[theme];
        stopBeamStart.setAttribute("stop-color", p.beamStart);
        stopBeamMid.setAttribute("stop-color", p.beamMid);
        stopBeamEnd.setAttribute("stop-color", p.beamEnd);
        stopCoreStart.setAttribute("stop-color", p.beamCoreStart);
        stopCoreEnd.setAttribute("stop-color", p.beamCoreEnd);

        sBody0.setAttribute("stop-color", p.bodyTop);
        sBody1.setAttribute("stop-color", p.bodyMid);
        sBody2.setAttribute("stop-color", p.bodyDeep);
        sBody3.setAttribute("stop-color", p.bodyMid);

        sBrass0.setAttribute("stop-color", p.brassSpec);
        sBrass1.setAttribute("stop-color", p.brassMid);
        sBrass2.setAttribute("stop-color", p.brassDark);
        sBrass3.setAttribute("stop-color", p.brassMid);
        sBrass4.setAttribute("stop-color", p.brassDeep);

        sBrassV0.setAttribute("stop-color", p.brassDark);
        sBrassV1.setAttribute("stop-color", p.brassSpec);
        sBrassV2.setAttribute("stop-color", p.brassMid);
        sBrassV3.setAttribute("stop-color", p.brassDeep);

        sAl0.setAttribute("stop-color", p.aluminumLight);
        sAl1.setAttribute("stop-color", p.aluminumMid);
        sAl2.setAttribute("stop-color", p.aluminumDark);
        sAl3.setAttribute("stop-color", p.aluminumLight);
        sAl4.setAttribute("stop-color", p.aluminumDark);
        sAlDark0.setAttribute("stop-color", p.aluminumDark);
        sAlDark1.setAttribute("stop-color", p.aluminumRim);

        sSil0.setAttribute("stop-color", p.silverSpec);
        sSil1.setAttribute("stop-color", p.silverMid);
        sSil2.setAttribute("stop-color", p.silverDark);

        sMeter0.setAttribute("stop-color", p.meterGlow);
        sMeter1.setAttribute("stop-color", p.meterEdge);

        sLea0.setAttribute("stop-color", p.leatherTop);
        sLea1.setAttribute("stop-color", p.leatherDark);

        svg.querySelectorAll(".p-body-stroke").forEach((n) => n.setAttribute("stroke", p.bodyStroke));
        svg.querySelectorAll(".p-panel-inset").forEach((n) => n.setAttribute("fill", p.panelInset));
        svg.querySelectorAll(".p-panel-stroke").forEach((n) => n.setAttribute("stroke", p.panelInset));
        svg.querySelectorAll(".p-brass-stroke").forEach((n) => n.setAttribute("stroke", p.brassMid));
        svg.querySelectorAll(".p-brass-dark-stroke").forEach((n) => n.setAttribute("stroke", p.brassDark));
        svg.querySelectorAll(".p-brass-deep").forEach((n) => n.setAttribute("fill", p.brassDeep));
        svg.querySelectorAll(".p-reel-rim-stroke").forEach((n) => n.setAttribute("stroke", p.aluminumRim));
        svg.querySelectorAll(".p-film").forEach((n) => n.setAttribute("fill", p.film));
        svg.querySelectorAll(".p-film-groove").forEach((n) => n.setAttribute("stroke", p.filmGroove));
        svg.querySelectorAll(".p-film-stroke").forEach((n) => n.setAttribute("stroke", p.film));
        svg.querySelectorAll(".p-film-sprocket").forEach((n) => n.setAttribute("stroke", p.filmSprocket));
        svg.querySelectorAll(".p-pilot-glow").forEach((n) => n.setAttribute("fill", p.pilotGlow));
        svg.querySelectorAll(".p-dust").forEach((n) => n.setAttribute("fill", p.dust));
        svg.querySelectorAll(".p-wordmark").forEach((n) => n.setAttribute("fill", p.wordmark));
        svg.querySelectorAll(".p-crop").forEach((n) => n.setAttribute("stroke", p.cropMark));
        svg.querySelectorAll(".p-shadow").forEach((n) => n.setAttribute("fill", p.shadow));
      }

      function setDebug(enabled: boolean): void {
        debugLayer.style.display = enabled ? "" : "none";
      }

      const FEED_DEG_PER_SEC = 52;
      const TAKEUP_RATIO = feedReel.filmR / takeupReel.filmR;

      function render({ t, totalTime, phase, quiet, reducedMotion }: RenderContext): void {
        if (reducedMotion) {
          feedReel.spin.setAttribute("transform", `translate(${feedReel.cx}, ${feedReel.cy}) rotate(18)`);
          takeupReel.spin.setAttribute("transform", `translate(${takeupReel.cx}, ${takeupReel.cy}) rotate(24)`);
          beamLayer.setAttribute("opacity", "0.94");
          projectionGroup.setAttribute("opacity", "1");
          wordmarkWrap.setAttribute("transform", "translate(0, 0)");
          blurNode.setAttribute("stdDeviation", "0");
          lampGlowWindow.setAttribute("opacity", "0.95");
          meterNeedle.setAttribute("transform", "rotate(8 138 109.5)");
          return;
        }

        let lampPower = 1;
        let beamScaleX = 1;
        let wordOpacity = 1;
        let focusBlur = 0;
        let gateOffsetY = 0;
        let reelAngleFeed = totalTime * FEED_DEG_PER_SEC;
        let needleDeg = 8;

        if (phase === "entrance") {
          const spinRamp = easeInOutCubic(t / 1.1);
          reelAngleFeed = t * FEED_DEG_PER_SEC * (0.25 + 0.75 * spinRamp);

          const ignite = smoothstep(0.18, 0.85, t);
          const warmFlicker =
            t > 0.22 && t < 1.15
              ? 1 - 0.28 * Math.pow(Math.sin((t - 0.22) * 26), 2) * (1 - smoothstep(0.55, 1.15, t))
              : 1;
          lampPower = ignite * warmFlicker;

          beamScaleX = lerp(0.08, 1, easeOutCubic((t - 0.2) / 0.85));
          wordOpacity = smoothstep(0.55, 1.65, t) * (0.85 + 0.15 * warmFlicker);
          focusBlur = lerp(3.4, 0, easeOutCubic((t - 0.85) / 1.45));
          gateOffsetY = lerp(5.5, 0, easeOutCubic((t - 0.65) / 1.25));
          needleDeg = lerp(-26, 10, easeOutCubic(clamp((t - 0.15) / 0.9, 0, 1))) + (1 - warmFlicker) * -14;
        } else {
          const amp = quiet ? 0.01 : 0.03;
          const flicker = 1 + amp * Math.sin(totalTime * 4.3) + amp * 0.5 * Math.sin(totalTime * 11.7);
          lampPower = clamp(flicker, 0.92, 1.05);
          needleDeg = 8 + Math.sin(totalTime * 3.1) * (quiet ? 1.5 : 4.2) + Math.sin(totalTime * 7.8) * 1.4;
        }

        const feedDeg = reelAngleFeed % 360;
        const takeupDeg = (reelAngleFeed * TAKEUP_RATIO) % 360;
        feedReel.spin.setAttribute("transform", `translate(${feedReel.cx}, ${feedReel.cy}) rotate(${feedDeg.toFixed(2)})`);
        takeupReel.spin.setAttribute("transform", `translate(${takeupReel.cx}, ${takeupReel.cy}) rotate(${takeupDeg.toFixed(2)})`);

        const linearDist = ((reelAngleFeed * Math.PI) / 180) * feedReel.filmR;
        filmTicks.setAttribute("stroke-dashoffset", (-linearDist).toFixed(2));

        beamLayer.setAttribute("opacity", clamp(lampPower * 0.96, 0, 1).toFixed(3));
        beamCone.setAttribute("transform", `translate(198, 111) scale(${beamScaleX.toFixed(3)}, 1) translate(-198, -111)`);
        beamCore.setAttribute("transform", `translate(199, 111) scale(${beamScaleX.toFixed(3)}, 1) translate(-199, -111)`);

        lampGlowWindow.setAttribute("opacity", (0.35 + 0.65 * clamp(lampPower, 0, 1)).toFixed(3));
        lampIndicator.setAttribute("opacity", (0.45 + 0.55 * clamp(lampPower, 0, 1)).toFixed(3));
        meterNeedle.setAttribute("transform", `rotate(${needleDeg.toFixed(1)} 138 109.5)`);

        projectionGroup.setAttribute("opacity", clamp(wordOpacity, 0, 1).toFixed(3));
        wordmarkWrap.setAttribute("transform", `translate(0, ${gateOffsetY.toFixed(2)})`);
        blurNode.setAttribute("stdDeviation", focusBlur.toFixed(2));

        const dustVisibility = quiet
          ? 0.22
          : clamp(lampPower * smoothstep(0.6, 1.5, phase === "entrance" ? t : 2), 0, 0.78);
        for (const d of dustNodes) {
          const dx = ((totalTime * d.vx + d.phase * 18) % 52) - 26;
          const dy = Math.sin(totalTime * 0.8 + d.phase) * 7;
          setAttrs(d.node, {
            cx: (d.x + dx).toFixed(1),
            cy: (d.y + dy).toFixed(1),
            opacity: (dustVisibility * (0.45 + 0.45 * Math.sin(totalTime * 1.1 + d.phase))).toFixed(3),
          });
        }
      }

      return { svg, setTheme, setDebug, render };
    },
  });
}
