/**
 * 01 — Film Projector
 *
 * 视觉架构：
 * - 2.5D 铸造厚度与倒角深蓝黑机身 + 静态微纹理拉丝质感 + 尾部散热鳍片
 * - 拉丝铝合金 5 孔双卷盘（35/27 外径、27:20 卷绕半径差速比 1.35×、多圈卷绕胶片纹理）
 * - 金属百叶散热格栅、24 齿滚花对焦旋钮、拱形暖光 VU 表与指针、指示灯与黄铜拨杆
 * - 精密车削多层镜头筒与炽热钨丝光学反光
 * - 多层羽化暖金投影光束、光束浮尘与文字失焦→清晰聚焦成像
 * - continuous 低干扰持续放映、Quiet / Suspended / Reduced Motion 与 renderAt(t)
 */

import {
  clamp,
  easeOutCubic,
  lerp,
  setAttrs,
  smoothstep,
  svgEl,
} from "../../core/geometry";
import { createArtworkLifecycle } from "../../core/lifecycle";
import type { ArtworkInstance, RenderContext, ThemeMode } from "../../core/types";

interface ProjectorV2Palette {
  readonly beamColor: string;
  readonly beamStartOpacity: number;
  readonly beamMidOpacity: number;
  readonly bodyStroke: string;
  readonly shadowFill: string;
  readonly shadowOpacity: number;
  readonly frameStroke: string;
  readonly markFill: string;
  readonly footerFill: string;
  readonly dustFill: string;
}

const PALETTES: Record<ThemeMode, ProjectorV2Palette> = {
  light: {
    beamColor: "#e7b568",
    beamStartOpacity: 0.45,
    beamMidOpacity: 0.26,
    bodyStroke: "#24333e",
    shadowFill: "#263039",
    shadowOpacity: 0.16,
    frameStroke: "#ad8043",
    markFill: "#17252c",
    footerFill: "#8e754f",
    dustFill: "#c5a06b",
  },
  dark: {
    beamColor: "#ffe3ad",
    beamStartOpacity: 0.55,
    beamMidOpacity: 0.22,
    bodyStroke: "#788c9c",
    shadowFill: "#000000",
    shadowOpacity: 0.44,
    frameStroke: "#d8b273",
    markFill: "#f5efe5",
    footerFill: "#c5ab7a",
    dustFill: "#ffe8b9",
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

interface DustParticle {
  readonly x: number;
  readonly y: number;
  readonly phase: number;
  readonly node: SVGCircleElement;
}

type GradientStopSpec = readonly [offset: number | string, color: string, opacity?: number];

function createGradient(
  defs: SVGDefsElement,
  id: string,
  stops: readonly GradientStopSpec[],
  attrs: Record<string, string | number> = {},
  radial = false,
): { url: string; stops: SVGStopElement[] } {
  const stopNodes = stops.map(([offset, color, opacity]) =>
    svgEl("stop", {
      offset,
      "stop-color": color,
      ...(opacity !== undefined ? { "stop-opacity": opacity } : {}),
    }),
  );
  defs.append(svgEl(radial ? "radialGradient" : "linearGradient", { id, ...attrs }, stopNodes));
  return { url: `url(#${id})`, stops: stopNodes };
}

/**
 * 程序化构建 拉丝金属 5 孔胶片卷盘：
 * - 偏移钢质后法兰厚度边
 * - 多圈同心卷绕胶片层（27 / 20 卷绕半径）
 * - 5 孔扇形镂空铝盘 + 静态各向异性拉丝微纹理 + 双层倒角高光环
 * - 古铜/精钢阶梯轴毂与 6 颗微型螺栓
 */
function buildCinemaReel(
  cx: number,
  cy: number,
  outerR: number,
  filmR: number,
  urls: { steel: string; metal: string; grain: string; accent: string },
  spokeCount = 5,
): CinemaReelNode {
  const g = svgEl("g", { class: "cinema-reel" });
  const spin = svgEl("g", { class: "reel-spin", transform: `translate(${cx} ${cy})` });

  g.append(
    svgEl("circle", {
      cx: (cx - 2.3).toFixed(1),
      cy: (cy + 1.8).toFixed(1),
      r: outerR,
      fill: urls.steel,
      stroke: "#343f48",
      "stroke-width": 1,
    }),
  );

  spin.append(
    svgEl("circle", {
      cx: 0,
      cy: 0,
      r: filmR,
      fill: "#171d23",
      stroke: "#3c4850",
      "stroke-width": 0.8,
    }),
  );

  for (let rr = filmR - 1; rr > outerR * 0.34; rr -= 1.7) {
    spin.append(
      svgEl("circle", {
        cx: 0,
        cy: 0,
        r: rr.toFixed(2),
        fill: "none",
        stroke: "#7a8890",
        "stroke-width": 0.4,
        opacity: 0.37,
      }),
    );
  }

  const r0 = outerR * 0.39;
  const r1 = outerR * 0.82;
  const half = (Math.PI / spokeCount) * 0.58;
  let d = `M ${outerR} 0 A ${outerR} ${outerR} 0 1 0 ${-outerR} 0 A ${outerR} ${outerR} 0 1 0 ${outerR} 0 Z`;
  const pt = (r: number, a: number): string =>
    `${(r * Math.cos(a)).toFixed(3)} ${(r * Math.sin(a)).toFixed(3)}`;

  for (let i = 0; i < spokeCount; i++) {
    const a0 = (i * 2 * Math.PI) / spokeCount - half;
    const a1 = (i * 2 * Math.PI) / spokeCount + half;
    d +=
      ` M ${pt(r1, a0)}` +
      ` A ${r1.toFixed(3)} ${r1.toFixed(3)} 0 0 1 ${pt(r1, a1)}` +
      ` L ${pt(r0, a1)}` +
      ` A ${r0.toFixed(3)} ${r0.toFixed(3)} 0 0 0 ${pt(r0, a0)} Z`;
  }

  spin.append(
    svgEl("path", {
      d,
      fill: urls.metal,
      "fill-rule": "evenodd",
      stroke: "#43515d",
      "stroke-width": 0.9,
    }),
    svgEl("path", {
      d,
      fill: urls.grain,
      "fill-rule": "evenodd",
      opacity: 0.8,
    }),
    svgEl("circle", {
      cx: 0,
      cy: 0,
      r: (outerR - 1.6).toFixed(2),
      fill: "none",
      stroke: "#ffffff",
      "stroke-width": 0.85,
      opacity: 0.7,
    }),
    svgEl("circle", {
      cx: 0,
      cy: 0,
      r: (outerR - 3.2).toFixed(2),
      fill: "none",
      stroke: "#34414b",
      "stroke-width": 0.5,
      opacity: 0.6,
    }),
  );

  const hr = outerR * 0.31;
  spin.append(
    svgEl("circle", {
      cx: 0,
      cy: 0,
      r: hr.toFixed(2),
      fill: urls.accent,
      stroke: "#38434b",
      "stroke-width": 0.8,
    }),
    svgEl("circle", {
      cx: 0,
      cy: 0,
      r: (hr * 0.62).toFixed(2),
      fill: urls.steel,
      stroke: "#5c6468",
      "stroke-width": 0.6,
    }),
    svgEl("circle", {
      cx: 0,
      cy: 0,
      r: (hr * 0.26).toFixed(2),
      fill: "#151d23",
      stroke: "#c4b698",
      "stroke-width": 0.55,
    }),
  );

  for (let i = 0; i < 6; i++) {
    const a = (i * Math.PI) / 3 + Math.PI / 6;
    spin.append(
      svgEl("circle", {
        cx: (hr * 0.8 * Math.cos(a)).toFixed(2),
        cy: (hr * 0.8 * Math.sin(a)).toFixed(2),
        r: 0.85,
        fill: "#28323a",
        stroke: "#e2d1ad",
        "stroke-width": 0.3,
      }),
    );
  }

  g.append(spin);
  return { group: g, spin, cx, cy, outerR, filmR };
}

let projectorInstanceSeq = 0;

export function createFilmProjectorArtwork(): ArtworkInstance {
  const uid = `fpv2-${++projectorInstanceSeq}-${Math.random().toString(36).slice(2, 6)}`;

  return createArtworkLifecycle({
    id: "film-projector",
    title: "Film Projector",
    subtitle: "电影放映机",
    description:
      "暖光精工 35mm 复古放映机驱动拉丝五孔双卷盘（27:20 差速比）与多层羽化暖金光束，品牌字标在光影中从失焦过渡至清晰成像。",
    policy: {
      idleMode: "continuous",
      defaultLoop: true,
      resumePolicy: "continue",
    },
    entranceDuration: 4.0,
    interactionDuration: 4.0,
    interactionTriggersEntrance: true,
    loopReplaysEntrance: false,

    build(container, { brand }) {
      const vbW = brand.viewBox.width || 600;
      const vbH = brand.viewBox.height || 200;
      const isDefaultBrand = brand.name.trim().toLowerCase() === "media fetcher";

      const svg = svgEl("svg", {
        viewBox: `0 0 ${vbW} ${vbH}`,
        width: vbW,
        height: vbH,
        xmlns: "http://www.w3.org/2000/svg",
      });
      const defs = svgEl("defs");
      svg.append(defs);

      // ==================== 1. 暖光精工金属与光学渐变定义 ====================
      const bodyG = createGradient(
        defs,
        `${uid}-body`,
        [
          [0, "#526477"],
          [0.1, "#344858"],
          [0.34, "#25313b"],
          [0.7, "#101921"],
          [0.88, "#202e38"],
          [1, "#10181e"],
        ],
        { x1: "0%", y1: "0%", x2: "0%", y2: "100%" },
      );

      const edgeG = createGradient(
        defs,
        `${uid}-edge`,
        [
          [0, "#bbc8d2"],
          [0.15, "#5d6f7e"],
          [0.6, "#19242d"],
          [1, "#687681"],
        ],
        { x2: "0%", y2: "100%" },
      );

      const metalG = createGradient(
        defs,
        `${uid}-metal`,
        [
          [0, "#f8faf9"],
          [0.12, "#b5c1ca"],
          [0.35, "#677783"],
          [0.45, "#dce4e8"],
          [0.56, "#f0f1ee"],
          [0.78, "#919da6"],
          [1, "#4c5963"],
        ],
        { x1: "9%", y1: "0%", x2: "90%", y2: "100%" },
      );

      const steelG = createGradient(
        defs,
        `${uid}-steel`,
        [
          [0, "#303e48"],
          [0.14, "#a9b7c2"],
          [0.3, "#edf1ef"],
          [0.43, "#9eabb6"],
          [0.67, "#485762"],
          [0.86, "#bfc9d1"],
          [1, "#3a444d"],
        ],
        { x2: "0%", y2: "100%" },
      );

      const accentG = createGradient(
        defs,
        `${uid}-accent`,
        [
          [0, "#6c4117"],
          [0.13, "#f5d69b"],
          [0.29, "#c09252"],
          [0.48, "#80511f"],
          [0.7, "#d7ad6b"],
          [0.84, "#ffdea0"],
          [1, "#65441e"],
        ],
        { x2: "0%", y2: "100%" },
      );

      const lensG = createGradient(
        defs,
        `${uid}-lens`,
        [
          [0, "#fffdf2"],
          [0.24, "#ffe6ac"],
          [0.6, "#d9953e"],
          [0.86, "#4b4035"],
          [1, "#12242b"],
        ],
        { cx: "45%", cy: "48%", r: "56%" },
        true,
      );

      const glassG = createGradient(
        defs,
        `${uid}-glass`,
        [
          [0, "#405e6d"],
          [0.35, "#0c1d2a"],
          [0.76, "#31424b"],
          [1, "#101a20"],
        ],
        { cx: "35%", cy: "25%", r: "75%" },
        true,
      );

      const beamGDef = createGradient(
        defs,
        `${uid}-beam`,
        [
          [0, "#e7b568", 0.45],
          [0.28, "#e7b568", 0.26],
          [0.72, "#e7b568", 0.13],
          [1, "#e7b568", 0],
        ],
        { x1: "0%", y1: "50%", x2: "100%", y2: "50%" },
      );

      const coreGDef = createGradient(
        defs,
        `${uid}-core`,
        [
          [0, "#fff4d4", 0.58],
          [0.45, "#e7b568", 0.15],
          [1, "#e7b568", 0],
        ],
        { x1: "0%", y1: "50%", x2: "100%", y2: "50%" },
      );

      const glowGDef = createGradient(
        defs,
        `${uid}-glow`,
        [
          [0, "#fff5d8", 0.75],
          [0.28, "#e7b568", 0.3],
          [1, "#e7b568", 0],
        ],
        { cx: "50%", cy: "50%", r: "50%" },
        true,
      );

      const meterG = createGradient(
        defs,
        `${uid}-meter`,
        [
          [0, "#fff2b8"],
          [1, "#ce8d3b"],
        ],
        { x2: "0%", y2: "100%" },
      );

      // 静态各向异性拉丝金属微纹理（零动态 turbulence 开销）
      const grainPattern = svgEl(
        "pattern",
        { id: `${uid}-grain`, width: 11, height: 7, patternUnits: "userSpaceOnUse" },
        [
          svgEl("path", {
            d: "M0 1.2H7 M3 3.4H11 M0 6.2H9",
            fill: "none",
            stroke: "#ffffff",
            "stroke-width": 0.25,
            opacity: 0.12,
          }),
          svgEl("path", {
            d: "M1 2.2H10 M0 5H5",
            fill: "none",
            stroke: "#111820",
            "stroke-width": 0.32,
            opacity: 0.16,
          }),
        ],
      );
      const grainUrl = `url(#${uid}-grain)`;

      const fogFilter = svgEl(
        "filter",
        { id: `${uid}-fog`, x: "-12%", y: "-35%", width: "125%", height: "170%" },
        [svgEl("feGaussianBlur", { stdDeviation: 4.5 })],
      );
      const edgeSoftFilter = svgEl(
        "filter",
        { id: `${uid}-edge-soft`, x: "-5%", y: "-15%", width: "112%", height: "130%" },
        [svgEl("feGaussianBlur", { stdDeviation: 1.8 })],
      );
      const focusBlurNode = svgEl("feGaussianBlur", { stdDeviation: 0 });
      const focusFilter = svgEl(
        "filter",
        { id: `${uid}-focus`, x: "-15%", y: "-30%", width: "130%", height: "160%" },
        [focusBlurNode],
      );
      const coneClip = svgEl("clipPath", { id: `${uid}-coneclip` }, [
        svgEl("path", { d: "M203 103L594 25L594 181L203 117Z", fill: "#ffffff" }),
      ]);

      defs.append(grainPattern, fogFilter, edgeSoftFilter, focusFilter, coneClip);

      // ==================== 2. 多层羽化暖金投影光束 ====================
      const beamLayer = svgEl("g", { class: "beam" });
      const conePath = svgEl("path", {
        d: "M201 103 Q382 55 595 18 L595 185 Q382 143 201 117Z",
        fill: beamGDef.url,
        filter: `url(#${uid}-fog)`,
      });
      const outerConePath = svgEl("path", {
        d: "M202 103 L594 25 L594 181 L202 117Z",
        fill: beamGDef.url,
        opacity: 0.55,
        filter: `url(#${uid}-edge-soft)`,
      });
      const innerConePath = svgEl("path", {
        d: "M202 106 L594 54 L594 152 L202 114Z",
        fill: coreGDef.url,
        filter: `url(#${uid}-fog)`,
      });
      const lensGlow = svgEl("ellipse", {
        cx: 204,
        cy: 110,
        rx: 21,
        ry: 27,
        fill: glowGDef.url,
      });
      beamLayer.append(conePath, outerConePath, innerConePath, lensGlow);
      svg.append(beamLayer);

      // ==================== 3. 光学投影成像字标层 ====================
      const screenGroup = svgEl("g", { class: "projection-wordmark" });
      const frameMarks = svgEl("path", {
        d: "M243 84V76H254 M564 76H575V84 M243 136V144H254 M564 144H575V136",
        fill: "none",
        stroke: "#ad8043",
        "stroke-width": 1.15,
        "stroke-linecap": "square",
        opacity: 0.65,
      });

      const wordGroup = svgEl("g", { filter: `url(#${uid}-focus)` });
      const markAttrs: Record<string, string | number> = {
        x: 408,
        y: 121,
        "text-anchor": "middle",
        "font-family": "Georgia, 'Times New Roman', serif",
        "font-size": isDefaultBrand ? 39 : brand.name.length > 14 ? 32 : 38,
        "font-weight": 700,
        "letter-spacing": 0.1,
        fill: "#17252c",
      };
      if (isDefaultBrand) {
        markAttrs.textLength = 318;
        markAttrs.lengthAdjust = "spacingAndGlyphs";
      }
      const markText = svgEl("text", markAttrs, [brand.name]);
      wordGroup.append(markText);

      screenGroup.append(frameMarks, wordGroup);
      svg.append(screenGroup);

      // ==================== 4. 光束内克制浮尘层 ====================
      const dustLayer = svgEl("g", { "clip-path": `url(#${uid}-coneclip)` });
      const dustNodes: DustParticle[] = [];
      for (let i = 0; i < 14; i++) {
        const x = 218 + ((i * 83.7) % 351);
        const y = 110 + Math.sin(i * 1.9) * (10 + (x - 218) * 0.14);
        const node = svgEl("circle", {
          cx: x.toFixed(2),
          cy: y.toFixed(2),
          r: i % 4 === 0 ? 1 : 0.58,
          fill: "#c5a06b",
          opacity: 0.25,
        });
        dustLayer.append(node);
        dustNodes.push({ x, y, phase: i * 1.71, node });
      }
      svg.append(dustLayer);

      // ==================== 5. 2.5D 精工放映机机身、三脚架、双卷盘与多层镜头 ====================
      const rig = svgEl("g", { class: "projector-rig" });
      svg.append(rig);

      const shadowOuter = svgEl("ellipse", {
        cx: 111,
        cy: 183,
        rx: 71,
        ry: 5,
        fill: "#263039",
        opacity: 0.16,
      });
      const shadowInner = svgEl("ellipse", {
        cx: 110,
        cy: 181,
        rx: 46,
        ry: 2.6,
        fill: "#263039",
        opacity: 0.14,
      });
      rig.append(shadowOuter, shadowInner);

      // 三脚云台支架
      rig.append(
        svgEl("rect", { x: 102, y: 141, width: 12, height: 35, rx: 3, fill: bodyG.url, stroke: "#18242c", "stroke-width": 0.8 }),
        svgEl("rect", { x: 97, y: 174, width: 23, height: 5, rx: 1.6, fill: accentG.url }),
        svgEl("rect", { x: 96, y: 141, width: 24, height: 17, rx: 3, fill: steelG.url, stroke: "#28323b", "stroke-width": 0.8 }),
        svgEl("rect", { x: 91, y: 139, width: 36, height: 6, rx: 2, fill: accentG.url }),
        svgEl("path", { d: "M95 151L68 176L73 180L105 156Z", fill: bodyG.url, stroke: "#1a252d", "stroke-width": 1 }),
        svgEl("path", { d: "M118 151L148 177L140 180L110 156Z", fill: bodyG.url, stroke: "#1a252d", "stroke-width": 1 }),
        svgEl("path", { d: "M98 153L72 177M115 154L143 177", fill: "none", stroke: "#aab8c1", "stroke-width": 1, opacity: 0.48 }),
        svgEl("rect", { x: 63, y: 177, width: 21, height: 4.2, rx: 1.2, fill: accentG.url }),
        svgEl("rect", { x: 134, y: 177, width: 21, height: 4.2, rx: 1.2, fill: accentG.url }),
        svgEl("path", { d: "M82 168L137 168", fill: "none", stroke: "#39434c", "stroke-width": 3, "stroke-linecap": "round" }),
        svgEl("path", { d: "M83 167.3H136", fill: "none", stroke: "#a7b4bd", "stroke-width": 0.85 }),
      );

      // 卷盘支架臂与拱形皮革提手
      rig.append(
        svgEl("path", { d: "M67 91L59 52L68 49L80 88Z", fill: bodyG.url, stroke: "#1e2830", "stroke-width": 0.8 }),
        svgEl("path", { d: "M121 91L140 57L149 60L136 94Z", fill: bodyG.url, stroke: "#1e2830", "stroke-width": 0.8 }),
        svgEl("path", { d: "M84 84Q105 64 128 85L124 88Q104 74 88 88Z", fill: "#72502f", stroke: "#3c3330", "stroke-width": 0.7 }),
        svgEl("path", { d: "M88 84Q104 71 125 85", fill: "none", stroke: "#c9a478", "stroke-width": 0.7, "stroke-dasharray": "2 2" }),
      );

      // 双卷盘与动态齿孔胶片路径（27:20 半径比 = 1.35×）
      const reelUrls = {
        steel: steelG.url,
        metal: metalG.url,
        grain: grainUrl,
        accent: accentG.url,
      };
      const feed = buildCinemaReel(68, 48, 35, 27, reelUrls, 5);
      const takeup = buildCinemaReel(136, 56, 27, 20, reelUrls, 5);
      const filmD =
        "M86 68 Q94 78 98 84 Q102 91 110 91 L147 93 Q157 94 156 104 Q155 112 150 105 L135 82 Q130 77 126 73";
      const filmBase = svgEl("path", {
        d: filmD,
        fill: "none",
        stroke: "#292023",
        "stroke-width": 5.4,
        "stroke-linecap": "round",
        "stroke-linejoin": "round",
      });
      const filmTop = svgEl("path", {
        d: filmD,
        fill: "none",
        stroke: "#b38c54",
        "stroke-width": 3.4,
        opacity: 0.72,
      });
      const filmTicks = svgEl("path", {
        d: filmD,
        fill: "none",
        stroke: "#e1dac9",
        "stroke-width": 1.1,
        "stroke-dasharray": "1.7 4.9",
        "stroke-linecap": "butt",
      });
      rig.append(filmBase, filmTop, filmTicks, feed.group, takeup.group);

      for (const [rx, ry] of [
        [98, 84],
        [148, 93],
        [156, 104],
      ] as const) {
        rig.append(
          svgEl("circle", { cx: rx, cy: ry, r: 3.5, fill: steelG.url, stroke: "#1d2831", "stroke-width": 0.65 }),
          svgEl("circle", { cx: rx, cy: ry, r: 1.05, fill: "#1c2830" }),
        );
      }

      // 2.5D 铸造机身背板、尾部散热鳍片与前控面板
      rig.append(
        svgEl("path", {
          d: "M43 88L54 81H154Q169 81 174 91V133Q174 144 162 145L50 145L37 138V100Q37 92 43 88Z",
          fill: edgeG.url,
          stroke: "#1a252d",
          "stroke-width": 1,
        }),
        svgEl("rect", { x: 40, y: 89, width: 15, height: 47, rx: 4, fill: bodyG.url, stroke: "#151f26", "stroke-width": 0.8 }),
      );
      for (let fy = 95; fy < 134; fy += 4.4) {
        rig.append(
          svgEl("rect", { x: 42, y: fy.toFixed(1), width: 11, height: 2.7, rx: 1, fill: "#111b23" }),
          svgEl("line", { x1: 43, y1: (fy + 0.2).toFixed(1), x2: 52, y2: (fy + 0.2).toFixed(1), stroke: "#748894", "stroke-width": 0.55, opacity: 0.8 }),
        );
      }

      const bodyShellRect = svgEl("rect", {
        x: 50,
        y: 84,
        width: 116,
        height: 62,
        rx: 9,
        fill: bodyG.url,
        stroke: "#24333e",
        "stroke-width": 1,
      });
      rig.append(
        bodyShellRect,
        svgEl("rect", { x: 52, y: 86, width: 112, height: 58, rx: 8, fill: grainUrl, opacity: 0.85 }),
        svgEl("path", { d: "M59 86.5H157Q164 87 164 94", fill: "none", stroke: "#dce6eb", "stroke-width": 1.1, opacity: 0.45 }),
        svgEl("path", { d: "M52 134Q53 143 62 143H156", fill: "none", stroke: "#0a131b", "stroke-width": 1.4 }),
        svgEl("rect", { x: 56, y: 90, width: 104, height: 49, rx: 5.5, fill: "#131f28", stroke: accentG.url, "stroke-width": 1.05 }),
        svgEl("rect", { x: 58, y: 92, width: 100, height: 45, rx: 4, fill: grainUrl, opacity: 0.7 }),
      );

      // 四角一字槽黄铜铆钉
      for (const [sx, sy] of [
        [60, 94],
        [156, 94],
        [60, 135],
        [156, 135],
      ] as const) {
        rig.append(
          svgEl("circle", { cx: sx, cy: sy, r: 1.8, fill: accentG.url, stroke: "#1c272e", "stroke-width": 0.55 }),
          svgEl("line", { x1: sx - 0.75, y1: sy + 0.5, x2: sx + 0.75, y2: sy - 0.5, stroke: "#394550", "stroke-width": 0.5 }),
        );
      }

      // 左侧内嵌 5 条黄铜散热格栅
      rig.append(
        svgEl("rect", { x: 65, y: 102, width: 38, height: 27, rx: 3, fill: "#0d171e", stroke: "#43515a", "stroke-width": 0.6 }),
      );
      for (let j = 0; j < 5; j++) {
        const vy = 105 + j * 4.3;
        rig.append(
          svgEl("rect", { x: 68, y: vy.toFixed(1), width: 32, height: 2.7, rx: 1, fill: accentG.url }),
          svgEl("line", { x1: 69, y1: (vy + 0.45).toFixed(2), x2: 99, y2: (vy + 0.45).toFixed(2), stroke: "#edd2a0", "stroke-width": 0.45, opacity: 0.7 }),
        );
      }

      // 拱形暖光 VU 表盘与指针
      const meterFace = svgEl("path", {
        d: "M111 103Q123 91 135 103L131 110Q123 104 115 110Z",
        fill: meterG.url,
        stroke: accentG.url,
        "stroke-width": 1.3,
      });
      const needle = svgEl("line", {
        x1: 123,
        y1: 109,
        x2: 123,
        y2: 99,
        stroke: "#402c1f",
        "stroke-width": 0.9,
        "stroke-linecap": "round",
      });
      rig.append(
        meterFace,
        svgEl("path", { d: "M114 103Q123 95 132 103", fill: "none", stroke: "#4d4737", "stroke-width": 0.65, "stroke-dasharray": "1 1.7" }),
        needle,
        svgEl("circle", { cx: 123, cy: 109, r: 1.25, fill: accentG.url }),
      );

      // 24 齿滚花金属对焦旋钮
      const knob = svgEl("g", { transform: "translate(123 124)" }, [
        svgEl("circle", { cx: 0, cy: 0, r: 10, fill: "#0b141c" }),
        svgEl("circle", { cx: 0, cy: 0, r: 8.9, fill: steelG.url, stroke: "#2b3944", "stroke-width": 0.8 }),
        svgEl("circle", { cx: 0, cy: 0, r: 7.2, fill: metalG.url }),
        svgEl("circle", { cx: 0, cy: 0, r: 5.8, fill: "none", stroke: "#edf1ef", "stroke-width": 0.6, opacity: 0.6 }),
        svgEl("line", { x1: 0, y1: -6, x2: 0, y2: -3, stroke: "#17232b", "stroke-width": 1.1 }),
      ]);
      for (let j = 0; j < 24; j++) {
        const a = (j * Math.PI) / 12;
        knob.append(
          svgEl("line", {
            x1: (Math.cos(a) * 7.5).toFixed(2),
            y1: (Math.sin(a) * 7.5).toFixed(2),
            x2: (Math.cos(a) * 8.6).toFixed(2),
            y2: (Math.sin(a) * 8.6).toFixed(2),
            stroke: "#253741",
            "stroke-width": 0.45,
          }),
        );
      }
      rig.append(knob);

      // 琥珀指示灯、黄铜拨动开关与机身铭文
      const pilot = svgEl("circle", { cx: 145, cy: 109, r: 2.8, fill: "#ffc369" });
      rig.append(
        svgEl("circle", { cx: 145, cy: 109, r: 4, fill: accentG.url }),
        pilot,
        svgEl("circle", { cx: 144, cy: 108, r: 1, fill: "#ffffff", opacity: 0.8 }),
        svgEl("circle", { cx: 145, cy: 128, r: 4.4, fill: steelG.url }),
        svgEl("line", { x1: 145, y1: 128, x2: 152, y2: 121, stroke: accentG.url, "stroke-width": 2.7, "stroke-linecap": "round" }),
        svgEl("circle", { cx: 152, cy: 121, r: 2.1, fill: metalG.url }),
        svgEl("text", { x: 68, y: 98, "font-family": "ui-monospace, Consolas, monospace", "font-size": 4.2, "letter-spacing": 0.8, fill: "#a1b2be", opacity: 0.83 }, ["35 MM"]),
        svgEl("text", { x: 68, y: 134, "font-family": "ui-monospace, Consolas, monospace", "font-size": 4.3, "letter-spacing": 0.75, fill: "#a1b2be", opacity: 0.75 }, ["CINE · 01"]),
      );

      // 多层精密车削镜头筒与炽热光学镜片
      rig.append(
        svgEl("rect", { x: 164, y: 94, width: 7, height: 33, rx: 2, fill: steelG.url, stroke: "#26313a", "stroke-width": 0.75 }),
        svgEl("rect", { x: 171, y: 97, width: 13, height: 27, rx: 2, fill: accentG.url, stroke: "#534a3c", "stroke-width": 0.65 }),
      );
      for (let lx = 172.5; lx < 184; lx += 2) {
        rig.append(
          svgEl("line", { x1: lx.toFixed(1), y1: 98, x2: lx.toFixed(1), y2: 123, stroke: "#29343c", "stroke-width": 0.65, opacity: 0.8 }),
          svgEl("line", { x1: (lx + 0.65).toFixed(2), y1: 98.5, x2: (lx + 0.65).toFixed(2), y2: 122.5, stroke: "#e2e5e0", "stroke-width": 0.38, opacity: 0.55 }),
        );
      }
      rig.append(
        svgEl("rect", { x: 184, y: 99, width: 8, height: 23, rx: 1.2, fill: bodyG.url, stroke: "#16212a", "stroke-width": 0.7 }),
        svgEl("path", { d: "M192 99L200 93L202 94V126L200 127L192 121Z", fill: accentG.url, stroke: "#5e5140", "stroke-width": 0.8 }),
        svgEl("ellipse", { cx: 201, cy: 110, rx: 4.8, ry: 16.5, fill: steelG.url, stroke: "#46515b", "stroke-width": 0.7 }),
        svgEl("ellipse", { cx: 202, cy: 110, rx: 3.4, ry: 13.4, fill: glassG.url, stroke: "#151c24", "stroke-width": 0.6 }),
      );
      const hotLens = svgEl("ellipse", {
        cx: 202.4,
        cy: 110,
        rx: 2.7,
        ry: 12.5,
        fill: lensG.url,
        opacity: 0.92,
      });
      rig.append(
        hotLens,
        svgEl("ellipse", { cx: 201.7, cy: 104.2, rx: 0.8, ry: 3.7, fill: "#ffffff", opacity: 0.85 }),
      );

      // ==================== 6. 光路调试辅助层 ====================
      const debugLayer = svgEl("g", { class: "debug-layer", style: "display:none" }, [
        svgEl("rect", { x: 1, y: 1, width: vbW - 2, height: vbH - 2, fill: "none", stroke: "#38bdf8", "stroke-dasharray": "4 3", "stroke-width": 0.7 }),
        svgEl("line", { x1: 202, y1: 110, x2: 594, y2: 110, stroke: "#f59e0b", "stroke-width": 0.8, "stroke-dasharray": "4 3" }),
        svgEl("path", { d: "M202 103L594 25M202 117L594 181", fill: "none", stroke: "#f59e0b", "stroke-width": 0.65, "stroke-dasharray": "3 3" }),
        svgEl("path", { d: filmD, fill: "none", stroke: "#ec4899", "stroke-width": 0.9 }),
        svgEl("circle", { cx: feed.cx, cy: feed.cy, r: feed.filmR, fill: "none", stroke: "#22c55e", "stroke-dasharray": "3 2" }),
        svgEl("circle", { cx: takeup.cx, cy: takeup.cy, r: takeup.filmR, fill: "none", stroke: "#22c55e", "stroke-dasharray": "3 2" }),
        svgEl("text", { x: 10, y: 13, "font-family": "ui-monospace, Consolas, monospace", "font-size": 8, fill: "#38bdf8" }, [
          `OPTICAL AXIS · REEL RATIO ${(feed.filmR / takeup.filmR).toFixed(2)}× · V2-A OPTICAL STUDIO`,
        ]),
      ]);
      svg.append(debugLayer);
      container.append(svg);

      function setTheme(theme: ThemeMode): void {
        const p = PALETTES[theme];
        beamGDef.stops[0]?.setAttribute("stop-color", p.beamColor);
        beamGDef.stops[0]?.setAttribute("stop-opacity", String(p.beamStartOpacity));
        beamGDef.stops[1]?.setAttribute("stop-color", p.beamColor);
        beamGDef.stops[1]?.setAttribute("stop-opacity", String(p.beamMidOpacity));
        beamGDef.stops[2]?.setAttribute("stop-color", p.beamColor);
        beamGDef.stops[3]?.setAttribute("stop-color", p.beamColor);

        coreGDef.stops[1]?.setAttribute("stop-color", p.beamColor);
        coreGDef.stops[2]?.setAttribute("stop-color", p.beamColor);
        glowGDef.stops[1]?.setAttribute("stop-color", p.beamColor);
        glowGDef.stops[2]?.setAttribute("stop-color", p.beamColor);

        bodyShellRect.setAttribute("stroke", p.bodyStroke);
        shadowOuter.setAttribute("fill", p.shadowFill);
        shadowOuter.setAttribute("opacity", String(p.shadowOpacity));
        shadowInner.setAttribute("fill", p.shadowFill);
        frameMarks.setAttribute("stroke", p.frameStroke);
        markText.setAttribute("fill", p.markFill);
        for (const d of dustNodes) {
          d.node.setAttribute("fill", p.dustFill);
        }
      }

      function setDebug(enabled: boolean): void {
        debugLayer.style.display = enabled ? "" : "none";
      }

      const REEL_RATIO = feed.filmR / takeup.filmR;
      const FEED_DEG_PER_SEC = 52;

      function render({ t, totalTime, phase, quiet, reducedMotion }: RenderContext): void {
        const isIdleOrStatic = phase === "idle" || reducedMotion || quiet;
        const entrance = isIdleOrStatic ? 4.0 : clamp(t, 0, 4.0);
        const continuous = phase === "idle" && !reducedMotion && !quiet;
        const clock = isIdleOrStatic ? (reducedMotion ? 4.0 : Math.max(4.0, totalTime)) : entrance;

        // 连续积分加速转角：入场阶段由 0 平滑加速，进入 idle 后按恒定角速度无缝衔接
        const motor = smoothstep(0, 1.05, entrance);
        const entranceAngle =
          FEED_DEG_PER_SEC *
          (entrance < 1.05 ? (entrance * entrance) / (2 * 1.05) : entrance - 0.525);
        const idleExtra = continuous ? FEED_DEG_PER_SEC * Math.max(0, clock - 4.0) : 0;
        const angle = entranceAngle + idleExtra;

        feed.spin.setAttribute("transform", `translate(${feed.cx} ${feed.cy}) rotate(${(angle % 360).toFixed(2)})`);
        takeup.spin.setAttribute(
          "transform",
          `translate(${takeup.cx} ${takeup.cy}) rotate(${((angle * REEL_RATIO) % 360).toFixed(2)})`,
        );
        filmTicks.setAttribute("stroke-dashoffset", (-((angle * Math.PI) / 180) * feed.filmR).toFixed(2));

        const lamp = smoothstep(0.38, 1.18, entrance);
        const gateOpen = smoothstep(0.85, 1.75, entrance);
        const focusProgress = easeOutCubic((entrance - 1.15) / 1.7);
        const gateY = (1 - focusProgress) * 5.4;

        const power = lamp * (continuous ? 1 + 0.015 * Math.sin(clock * 4.3) : 1);
        const beamOpen = smoothstep(0.42, 1.38, entrance);
        setAttrs(beamLayer, {
          opacity: clamp(power, 0, 1).toFixed(3),
          transform: `translate(202 110) scale(${lerp(0.28, 1, beamOpen).toFixed(3)} ${lerp(0.64, 1, beamOpen).toFixed(3)}) translate(-202 -110)`,
        });
        hotLens.setAttribute("opacity", (0.1 + 0.9 * clamp(power, 0, 1)).toFixed(3));
        lensGlow.setAttribute("opacity", clamp(power, 0, 1).toFixed(3));

        screenGroup.setAttribute("opacity", gateOpen.toFixed(3));
        wordGroup.setAttribute("transform", `translate(0 ${gateY.toFixed(2)})`);
        const blurSd = (1 - focusProgress) * 3.8;
        if (blurSd <= 0.01) {
          focusBlurNode.setAttribute("stdDeviation", "0");
          wordGroup.removeAttribute("filter");
        } else {
          focusBlurNode.setAttribute("stdDeviation", blurSd.toFixed(2));
          wordGroup.setAttribute("filter", `url(#${uid}-focus)`);
        }
        markText.setAttribute("opacity", lerp(0.45, 1, focusProgress).toFixed(3));
        frameMarks.setAttribute("opacity", (0.65 * gateOpen).toFixed(3));

        meterFace.setAttribute("opacity", (0.44 + 0.56 * clamp(power, 0, 1)).toFixed(3));
        pilot.setAttribute("opacity", (0.3 + 0.7 * clamp(power, 0, 1)).toFixed(3));
        const needleDeg = lerp(-24, 9, motor) + (continuous ? Math.sin(clock * 3.1) * 2.8 : 0);
        needle.setAttribute("transform", `rotate(${needleDeg.toFixed(2)} 123 109)`);

        const dustOpacity = quiet ? power * 0.25 : power * 0.66;
        dustLayer.setAttribute("opacity", clamp(dustOpacity, 0, 1).toFixed(3));
        for (const d of dustNodes) {
          const dx = Math.sin(clock * 0.67 + d.phase) * 5;
          const dy = Math.sin(clock * 0.46 + d.phase) * 4;
          setAttrs(d.node, {
            cx: (d.x + dx).toFixed(2),
            cy: (d.y + dy).toFixed(2),
            opacity: (0.16 + 0.38 * (0.5 + 0.5 * Math.sin(clock + d.phase))).toFixed(3),
          });
        }
      }

      return { svg, setTheme, setDebug, render };
    },
  });
}
