/**
 * 04 — Handwriting / 花体书写
 *
 * 严格保留项目品牌字体 Parisienne.ttf 与已校准的 16 条自然手写笔顺中心引导路径，
 * 通过 SVG Mask 逐步揭示真实字形粗细与连笔，配合复古黄铜钢笔尖完成自然书写。
 */

import { computeLogoAnchors } from "../../core/anchors";
import {
  clamp,
  easeInOutCubic,
  easeOutCubic,
  lerp,
  quadPoint,
  smoothstep,
  svgEl,
} from "../../core/geometry";
import { createArtworkLifecycle } from "../../core/lifecycle";
import type { ArtworkInstance, BoundingBox, Point2D, RenderContext, ThemeMode } from "../../core/types";

interface HandwritingPalette {
  readonly ink: string;
  readonly inkWet: string;
  readonly nibGold: string;
  readonly nibGoldHi: string;
  readonly nibGoldDark: string;
  readonly barrel: string;
  readonly barrelTrim: string;
  readonly penShadow: string;
  readonly guideTint: string;
}

const PALETTES: Record<ThemeMode, HandwritingPalette> = {
  light: {
    ink: "#1E262E",
    inkWet: "#2D8FA8",
    nibGold: "#D49B42",
    nibGoldHi: "#F6D58E",
    nibGoldDark: "#82571A",
    barrel: "#24303B",
    barrelTrim: "#C9923B",
    penShadow: "rgba(30, 38, 46, 0.18)",
    guideTint: "rgba(30, 38, 46, 0.08)",
  },
  dark: {
    ink: "#EDF2F6",
    inkWet: "#8ED7EB",
    nibGold: "#E4B15B",
    nibGoldHi: "#FFE3A6",
    nibGoldDark: "#8C611D",
    barrel: "#3C4C5B",
    barrelTrim: "#E4B15B",
    penShadow: "rgba(0, 0, 0, 0.45)",
    guideTint: "rgba(237, 242, 246, 0.09)",
  },
};

interface StrokeDef {
  readonly label: string;
  readonly width: number;
  readonly speed: number;
  readonly pauseAfter: number;
  readonly d: string;
}

interface CompiledStroke {
  readonly idx: number;
  readonly label: string;
  readonly node: SVGPathElement;
  readonly length: number;
  startTime: number;
  endTime: number;
  pauseAfter: number;
  readonly startPt: Point2D;
  readonly endPt: Point2D;
}

/** 针对 Media Fetcher 在 Parisienne.ttf (fontSize=90, ox=41.1, baseline=132) 实测校准的 16 条中心书写路径 */
const MEDIA_FETCHER_STROKES: readonly StrokeDef[] = [
  {
    label: "M",
    width: 14,
    speed: 1.0,
    pauseAfter: 0.05,
    d: "M 79 112 C 66 105 42 108 40 124 C 39 139 58 143 74 134 C 93 122 109 94 122 70 C 115 92 106 116 104 132 C 118 112 136 88 152 69 C 141 96 131 121 131 134 C 131 146 144 150 157 143",
  },
  {
    label: "e",
    width: 12.5,
    speed: 1.12,
    pauseAfter: 0.02,
    d: "M 150 119 C 161 116 177 109 175 102 C 172 97 156 103 152 119 C 149 131 160 135 171 129 C 176 126 180 121 183 116",
  },
  {
    label: "d",
    width: 13.5,
    speed: 1.05,
    pauseAfter: 0.02,
    d: "M 210 105 C 202 98 186 105 184 121 C 182 132 194 133 203 121 C 212 107 222 86 230 73 C 220 93 208 116 206 126 C 205 132 214 132 223 123",
  },
  {
    label: "i-stem",
    width: 11.5,
    speed: 1.2,
    pauseAfter: 0.09,
    d: "M 222 119 L 233 102 C 228 112 221 122 222 128 C 223 132 232 128 238 120",
  },
  {
    label: "i-dot",
    width: 11,
    speed: 1.5,
    pauseAfter: 0.07,
    d: "M 240 90 L 235 97",
  },
  {
    label: "a",
    width: 13,
    speed: 1.08,
    pauseAfter: 0.16,
    d: "M 267 106 C 258 98 240 106 238 122 C 237 132 248 133 257 121 L 269 104 C 264 114 259 124 260 129 C 262 133 272 127 279 117",
  },
  {
    label: "F-cap",
    width: 13,
    speed: 1.02,
    pauseAfter: 0.11,
    d: "M 349 103 C 334 108 317 104 318 89 C 319 74 338 69 360 72 C 378 75 391 77 402 70",
  },
  {
    label: "F-stem",
    width: 14,
    speed: 1.0,
    pauseAfter: 0.09,
    d: "M 378 79 C 367 93 356 111 344 125 C 333 136 314 137 308 125 C 304 116 315 107 327 112 C 332 114 335 117 336 120",
  },
  {
    label: "F-bar",
    width: 12,
    speed: 1.25,
    pauseAfter: 0.08,
    d: "M 344 114 C 355 111 369 108 374 102 C 376 99 371 99 367 106 L 360 122",
  },
  {
    label: "e2",
    width: 12.5,
    speed: 1.15,
    pauseAfter: 0.02,
    d: "M 377 119 C 388 115 403 109 402 102 C 399 97 383 103 379 119 C 376 131 387 135 398 129 C 403 125 407 121 410 116",
  },
  {
    label: "t-stem",
    width: 12.5,
    speed: 1.15,
    pauseAfter: 0.08,
    d: "M 410 115 L 429 81 C 422 97 412 118 411 127 C 411 132 422 130 432 119",
  },
  {
    label: "t-bar",
    width: 10.5,
    speed: 1.45,
    pauseAfter: 0.07,
    d: "M 408 96 L 436 96",
  },
  {
    label: "c",
    width: 12.5,
    speed: 1.15,
    pauseAfter: 0.02,
    d: "M 455 109 C 460 102 454 98 446 102 C 436 107 432 124 439 131 C 446 135 457 127 464 117",
  },
  {
    label: "h",
    width: 13.5,
    speed: 1.0,
    pauseAfter: 0.02,
    d: "M 462 118 C 474 102 490 80 496 68 C 499 63 491 64 483 78 C 474 95 464 118 459 132 C 466 119 479 104 488 102 C 495 101 493 111 486 124 C 483 130 492 132 502 118",
  },
  {
    label: "e3",
    width: 12.5,
    speed: 1.15,
    pauseAfter: 0.02,
    d: "M 501 119 C 512 115 527 109 526 102 C 523 97 507 103 503 119 C 500 131 511 135 522 129 C 527 125 531 121 534 116",
  },
  {
    label: "r",
    width: 12.5,
    speed: 1.15,
    pauseAfter: 0.0,
    d: "M 534 114 C 538 108 543 102 546 103 C 549 105 548 110 544 116 C 539 124 538 131 545 132 C 550 132 556 125 560 116",
  },
];

function buildGenericCursiveStrokes(text: string, box: BoundingBox, baseline: number): StrokeDef[] {
  const chars = [...text];
  const strokes: StrokeDef[] = [];
  const stepX = box.width / Math.max(chars.length, 1);
  chars.forEach((ch, idx) => {
    if (ch === " ") return;
    const x0 = box.x + idx * stepX;
    const xm = x0 + stepX * 0.5;
    const x1 = x0 + stepX * 0.96;
    const isUpper = ch >= "A" && ch <= "Z";
    const topY = isUpper ? baseline - 62 : baseline - 34;
    const botY = baseline + 3;
    strokes.push({
      label: ch,
      width: Math.max(16, stepX * 0.65),
      speed: 1.1,
      pauseAfter: chars[idx + 1] === " " ? 0.15 : 0.03,
      d: `M ${x0.toFixed(1)} ${(baseline - 14).toFixed(1)} C ${(x0 + stepX * 0.25).toFixed(1)} ${topY.toFixed(1)} ${(xm + stepX * 0.2).toFixed(1)} ${topY.toFixed(1)} ${xm.toFixed(1)} ${botY.toFixed(1)} C ${(xm + stepX * 0.18).toFixed(1)} ${(baseline - 22).toFixed(1)} ${(x1 - 2).toFixed(1)} ${(baseline - 20).toFixed(1)} ${x1.toFixed(1)} ${(baseline - 12).toFixed(1)}`,
    });
  });
  return strokes;
}

interface FountainPenNodes {
  readonly group: SVGGElement;
  readonly shadow: SVGEllipseElement;
  readonly body: SVGGElement;
  readonly wetDrop: SVGCircleElement;
}

function buildFountainPen(): FountainPenNodes {
  const g = svgEl("g", { class: "fountain-pen" });
  const shadow = svgEl("ellipse", { cx: 8, cy: 5, rx: 10, ry: 2.8, class: "hw-pen-shadow" });
  const body = svgEl("g", { class: "pen-body", transform: "rotate(-42)" }, [
    svgEl("path", {
      d: "M 0 0 L 14 -6.5 L 22 -5.2 L 22 5.2 L 14 6.5 Z",
      "stroke-width": 1.1,
      "stroke-linejoin": "round",
      class: "hw-nib-gold",
    }),
    svgEl("path", { d: "M 1.5 -0.4 L 14 -5.6 L 21 -4.5 L 21 -0.6 Z", class: "hw-nib-hi", opacity: 0.72 }),
    svgEl("line", { x1: 0.8, y1: 0, x2: 11.5, y2: 0, "stroke-width": 0.9, class: "hw-nib-dark-stroke" }),
    svgEl("circle", { cx: 12.2, cy: 0, r: 1.5, class: "hw-nib-dark" }),
    svgEl("rect", { x: 21.5, y: -5.8, width: 4.5, height: 11.6, rx: 1.2, class: "hw-barrel-trim" }),
    svgEl("path", { d: "M 26 -5.4 L 68 -7.4 C 73 -7.6 76 -4.5 76 0 C 76 4.5 73 7.6 68 7.4 L 26 5.4 Z", class: "hw-barrel" }),
    svgEl("line", { x1: 30, y1: -3.2, x2: 66, y2: -4.4, "stroke-width": 1.2, "stroke-linecap": "round", stroke: "#ffffff", opacity: 0.22 }),
    svgEl("rect", { x: 46, y: -6.4, width: 2.8, height: 12.8, class: "hw-barrel-trim" }),
  ]);

  const wetDrop = svgEl("circle", { cx: 0, cy: 0, r: 2.4, class: "hw-ink-wet", opacity: 0 });
  g.append(shadow, wetDrop, body);
  return { group: g, shadow, body, wetDrop };
}

/** 安全读取 SVGPath 长度与采样点（在无布局引擎的 jsdom 单元测试中优雅兜底） */
function safePathLength(node: SVGPathElement): number {
  try {
    if (typeof node.getTotalLength === "function") {
      return Math.max(4, node.getTotalLength());
    }
  } catch {
    /* 兜底 */
  }
  return 80;
}

function safePathPoint(node: SVGPathElement, dist: number, fallback: Point2D): Point2D {
  try {
    if (typeof node.getPointAtLength === "function") {
      const p = node.getPointAtLength(dist);
      return { x: p.x, y: p.y };
    }
  } catch {
    /* 兜底 */
  }
  return fallback;
}

export function createHandwritingArtwork(): ArtworkInstance {
  const uid = `hw-${Math.random().toString(36).slice(2, 8)}`;

  return createArtworkLifecycle({
    id: "handwriting",
    title: "Handwriting",
    subtitle: "花体书写",
    description: "复用项目品牌字体 Parisienne，以真实手写笔顺中心路径驱动遮罩与钢笔尖动态书写。",
    policy: {
      idleMode: "static-after-entrance",
      defaultLoop: false,
      resumePolicy: "continue",
    },
    entranceDuration: 4.4,
    interactionDuration: 4.4,
    interactionTriggersEntrance: true,
    loopReplaysEntrance: true,
    loopPause: 2.4,

    build(container, { brand }) {
      const vbW = brand.viewBox.width || 600;
      const vbH = brand.viewBox.height || 200;
      const isDefaultBrand = brand.name.trim() === "Media Fetcher";
      const fontSize = isDefaultBrand
        ? 90
        : Math.min(86, Math.max(54, Math.floor(470 / Math.max(brand.name.length * 0.52, 1))));
      const baseline = 132;
      const textX = isDefaultBrand ? 41.1 : vbW / 2;

      const svg = svgEl("svg", {
        viewBox: `0 0 ${vbW} ${vbH}`,
        width: vbW,
        height: vbH,
        xmlns: "http://www.w3.org/2000/svg",
      });

      const maskEl = svgEl("mask", { id: `${uid}-mask`, maskUnits: "userSpaceOnUse" });
      const fullRevealRect = svgEl("rect", { x: 0, y: 0, width: vbW, height: vbH, fill: "#ffffff", opacity: 0 });
      maskEl.append(fullRevealRect);
      svg.append(svgEl("defs", {}, [maskEl]));

      const faintGuideLine = svgEl("line", {
        x1: 36,
        y1: baseline,
        x2: 564,
        y2: baseline,
        "stroke-width": 0.9,
        "stroke-dasharray": "3 5",
        class: "hw-guide-tint",
        opacity: 0,
      });

      const wordText = svgEl(
        "text",
        {
          x: textX,
          y: baseline,
          "text-anchor": isDefaultBrand ? "start" : "middle",
          "font-family": brand.scriptFont,
          "font-size": fontSize,
          "font-weight": "normal",
          class: "hw-ink",
        },
        [brand.name],
      );
      const maskedWordGroup = svgEl("g", { mask: `url(#${uid}-mask)` }, [wordText]);
      const pen = buildFountainPen();

      const debugLayer = svgEl("g", { class: "debug-layer", style: "display:none" });
      const dbgNibCross = svgEl("g", { class: "dbg-nib-cross" }, [
        svgEl("line", { x1: -8, y1: 0, x2: 8, y2: 0, stroke: "#ef4444", "stroke-width": 1.2 }),
        svgEl("line", { x1: 0, y1: -8, x2: 0, y2: 8, stroke: "#ef4444", "stroke-width": 1.2 }),
        svgEl("circle", { cx: 0, cy: 0, r: 3.5, fill: "none", stroke: "#ef4444", "stroke-width": 1.2 }),
      ]);
      const dbgLabel = svgEl("text", { x: 8, y: 14, fill: "#38bdf8", "font-family": "monospace", "font-size": 10 }, ["DEBUG"]);

      svg.append(faintGuideLine, maskedWordGroup, pen.group, debugLayer);
      container.append(svg);

      let anchors = isDefaultBrand
        ? computeLogoAnchors(brand, {
            measuredBox: { x: 37.6, y: 65.6, width: 522.9, height: 84.9 },
            baseline,
            fontSize,
          })
        : computeLogoAnchors(brand, { centerX: vbW / 2, baseline, fontSize, charWidthRatio: 0.56 });
      if (!isDefaultBrand) {
        try {
          const bb = wordText.getBBox();
          if (bb && bb.width > 30) {
            anchors = computeLogoAnchors(brand, { measuredBox: bb, baseline, fontSize });
          }
        } catch {
          /* 使用默认锚点 */
        }
      }

      const strokeDefs: readonly StrokeDef[] = isDefaultBrand
        ? MEDIA_FETCHER_STROKES
        : buildGenericCursiveStrokes(brand.name, anchors.box, baseline);

      const strokeColors = ["#38bdf8", "#a855f7", "#22c55e", "#f59e0b", "#ec4899"] as const;
      const strokes: CompiledStroke[] = [];
      let cursorTime = 0.16;

      debugLayer.append(
        svgEl("rect", { x: 1, y: 1, width: vbW - 2, height: vbH - 2, fill: "none", stroke: "#38bdf8", "stroke-width": 1, "stroke-dasharray": "4 4", opacity: 0.65 }),
        svgEl("rect", { x: anchors.box.x.toFixed(1), y: anchors.box.y.toFixed(1), width: anchors.box.width.toFixed(1), height: anchors.box.height.toFixed(1), fill: "none", stroke: "#a855f7", "stroke-width": 1, "stroke-dasharray": "4 3" }),
        svgEl("line", { x1: 30, y1: baseline, x2: 570, y2: baseline, stroke: "#ef4444", "stroke-width": 1, opacity: 0.65 }),
      );

      strokeDefs.forEach((def, idx) => {
        const pathNode = svgEl("path", {
          d: def.d,
          fill: "none",
          stroke: "#ffffff",
          "stroke-width": def.width,
          "stroke-linecap": "round",
          "stroke-linejoin": "round",
        });
        maskEl.append(pathNode);

        const length = safePathLength(pathNode);
        pathNode.setAttribute("stroke-dasharray", `${length.toFixed(2)} ${(length + 4).toFixed(2)}`);
        pathNode.setAttribute("stroke-dashoffset", length.toFixed(2));

        const writeDur = clamp(length / 260 / (def.speed || 1), 0.09, 0.72);
        const startPt = safePathPoint(pathNode, 0, { x: 60 + idx * 24, y: baseline });
        const endPt = safePathPoint(pathNode, length, { x: 80 + idx * 24, y: baseline });

        const item: CompiledStroke = {
          idx,
          label: def.label,
          node: pathNode,
          length,
          startTime: cursorTime,
          endTime: cursorTime + writeDur,
          pauseAfter: def.pauseAfter || 0.03,
          startPt,
          endPt,
        };
        strokes.push(item);

        const col = strokeColors[idx % strokeColors.length] ?? "#38bdf8";
        debugLayer.append(
          svgEl("path", { d: def.d, fill: "none", stroke: col, "stroke-width": 1.35, opacity: 0.85 }),
          svgEl("circle", { cx: startPt.x.toFixed(1), cy: startPt.y.toFixed(1), r: 2.2, fill: col }),
          svgEl("text", { x: (startPt.x + 3).toFixed(1), y: (startPt.y - 4).toFixed(1), fill: col, "font-family": "monospace", "font-size": 8.5 }, [String(idx + 1)]),
        );
        const prev = strokes[idx - 1];
        if (prev) {
          debugLayer.append(
            svgEl("line", {
              x1: prev.endPt.x.toFixed(1),
              y1: prev.endPt.y.toFixed(1),
              x2: startPt.x.toFixed(1),
              y2: startPt.y.toFixed(1),
              stroke: "#94a3b8",
              "stroke-width": 0.9,
              "stroke-dasharray": "2 2",
              opacity: 0.75,
            }),
          );
        }

        cursorTime += writeDur + item.pauseAfter;
      });

      const writeFinishTime = cursorTime;
      const targetWriteEnd = 3.85;
      const timeScale = writeFinishTime > 0.2 ? targetWriteEnd / writeFinishTime : 1;
      for (const s of strokes) {
        s.startTime *= timeScale;
        s.endTime *= timeScale;
        s.pauseAfter *= timeScale;
      }

      debugLayer.append(dbgNibCross, dbgLabel);

      function setTheme(theme: ThemeMode): void {
        const p = PALETTES[theme];
        svg.querySelectorAll(".hw-ink").forEach((n) => n.setAttribute("fill", p.ink));
        svg.querySelectorAll(".hw-ink-wet").forEach((n) => n.setAttribute("fill", p.inkWet));
        svg.querySelectorAll(".hw-nib-gold").forEach((n) => { n.setAttribute("fill", p.nibGold); n.setAttribute("stroke", p.nibGoldDark); });
        svg.querySelectorAll(".hw-nib-hi").forEach((n) => n.setAttribute("fill", p.nibGoldHi));
        svg.querySelectorAll(".hw-nib-dark").forEach((n) => n.setAttribute("fill", p.nibGoldDark));
        svg.querySelectorAll(".hw-nib-dark-stroke").forEach((n) => n.setAttribute("stroke", p.nibGoldDark));
        svg.querySelectorAll(".hw-barrel").forEach((n) => n.setAttribute("fill", p.barrel));
        svg.querySelectorAll(".hw-barrel-trim").forEach((n) => n.setAttribute("fill", p.barrelTrim));
        svg.querySelectorAll(".hw-pen-shadow").forEach((n) => n.setAttribute("fill", p.penShadow));
        svg.querySelectorAll(".hw-guide-tint").forEach((n) => n.setAttribute("stroke", p.guideTint));
      }

      function setDebug(enabled: boolean): void {
        debugLayer.style.display = enabled ? "" : "none";
      }

      function calligraphyEase(u: number): number {
        const x = clamp(u, 0, 1);
        return lerp(x, easeInOutCubic(x), 0.58);
      }

      let isStaticCompleteRendered = false;

      function render({ t, phase, reducedMotion }: RenderContext): void {
        const last = strokes[strokes.length - 1];
        if (reducedMotion || phase === "idle" || (phase === "entrance" && t >= 4.35)) {
          if (!isStaticCompleteRendered) {
            for (const s of strokes) {
              s.node.setAttribute("stroke-dashoffset", "0");
            }
            fullRevealRect.setAttribute("opacity", "1");
            pen.group.setAttribute("opacity", "0");
            faintGuideLine.setAttribute("opacity", "0");
            isStaticCompleteRendered = true;
          }
          if (debugLayer.style.display !== "none" && last) {
            dbgNibCross.setAttribute("transform", `translate(${last.endPt.x.toFixed(1)}, ${last.endPt.y.toFixed(1)})`);
            dbgLabel.textContent = `DEBUG · complete (${strokes.length} centerline strokes, Parisienne.ttf)`;
          }
          return;
        }

        isStaticCompleteRendered = false;

        const first = strokes[0];
        let nibX = first ? first.startPt.x : 60;
        let nibY = first ? first.startPt.y : baseline;
        let nibTilt = 0;
        let liftHeight = 0;
        let penOpacity = 1;
        let wetOpacity = 0;
        let activeLabel = "ready";

        const guideOp = smoothstep(0.02, 0.25, t) * (1 - smoothstep(targetWriteEnd - 0.1, targetWriteEnd + 0.35, t));
        faintGuideLine.setAttribute("opacity", guideOp.toFixed(3));
        fullRevealRect.setAttribute("opacity", smoothstep(targetWriteEnd - 0.04, targetWriteEnd + 0.16, t).toFixed(3));

        if (first && t < first.startTime) {
          const u = easeOutCubic(t / Math.max(0.01, first.startTime));
          nibX = lerp(first.startPt.x + 18, first.startPt.x, u);
          nibY = lerp(first.startPt.y - 20, first.startPt.y, u);
          liftHeight = lerp(14, 0, u);
          penOpacity = u;
          for (const s of strokes) s.node.setAttribute("stroke-dashoffset", s.length.toFixed(2));
        } else if (last && t >= last.endTime) {
          for (const s of strokes) s.node.setAttribute("stroke-dashoffset", "0");
          const u = easeOutCubic(clamp((t - last.endTime) / 0.48, 0, 1));
          nibX = lerp(last.endPt.x, last.endPt.x + 28, u);
          nibY = lerp(last.endPt.y, last.endPt.y - 26, u);
          liftHeight = lerp(0, 18, u);
          penOpacity = 1 - u;
          activeLabel = "finish-lift";
        } else {
          let foundActive = false;
          for (let i = 0; i < strokes.length; i++) {
            const s = strokes[i];
            if (!s) continue;
            if (t >= s.endTime) {
              s.node.setAttribute("stroke-dashoffset", "0");
            } else if (t < s.startTime) {
              s.node.setAttribute("stroke-dashoffset", s.length.toFixed(2));
              const prev = strokes[i - 1];
              if (!foundActive && prev && t >= prev.endTime && t < s.startTime) {
                foundActive = true;
                const gapDur = Math.max(0.001, s.startTime - prev.endTime);
                const u = easeInOutCubic((t - prev.endTime) / gapDur);
                const dist = Math.hypot(s.startPt.x - prev.endPt.x, s.startPt.y - prev.endPt.y);
                const hopArc = Math.min(20, 6 + dist * 0.18);
                const midPt = quadPoint(
                  prev.endPt,
                  { x: (prev.endPt.x + s.startPt.x) / 2, y: Math.min(prev.endPt.y, s.startPt.y) - hopArc },
                  s.startPt,
                  u,
                );
                nibX = midPt.x;
                nibY = midPt.y;
                liftHeight = Math.sin(u * Math.PI) * Math.min(14, 5 + dist * 0.12);
                activeLabel = `lift->${s.label}`;
              }
            } else {
              foundActive = true;
              const rawU = (t - s.startTime) / Math.max(0.001, s.endTime - s.startTime);
              const easedU = calligraphyEase(rawU);
              const drawn = s.length * easedU;
              s.node.setAttribute("stroke-dashoffset", Math.max(0, s.length - drawn).toFixed(2));

              const pt = safePathPoint(s.node, drawn, s.startPt);
              const ptAhead = safePathPoint(s.node, Math.min(s.length, drawn + 2.5), s.endPt);
              nibX = pt.x;
              nibY = pt.y;
              const dx = ptAhead.x - pt.x;
              const dy = ptAhead.y - pt.y;
              if (Math.hypot(dx, dy) > 0.1) {
                nibTilt = clamp(Math.atan2(dy, dx) * 6, -10, 10);
              }
              wetOpacity = 0.72 * Math.sin(clamp(rawU, 0, 1) * Math.PI);
              activeLabel = `write:${s.label} (${Math.round(rawU * 100)}%)`;
            }
          }
        }

        pen.group.setAttribute("opacity", clamp(penOpacity, 0, 1).toFixed(3));
        pen.group.setAttribute("transform", `translate(${nibX.toFixed(2)}, ${nibY.toFixed(2)})`);
        pen.body.setAttribute("transform", `translate(0, ${(-liftHeight).toFixed(2)}) rotate(${(-42 + nibTilt).toFixed(2)})`);
        pen.shadow.setAttribute("transform", `translate(${(liftHeight * 0.65).toFixed(1)}, ${(liftHeight * 0.35).toFixed(1)}) scale(${(1 + liftHeight * 0.02).toFixed(2)})`);
        pen.shadow.setAttribute("opacity", clamp(0.9 - liftHeight * 0.04, 0.2, 0.9).toFixed(2));
        pen.wetDrop.setAttribute("opacity", wetOpacity.toFixed(3));

        if (debugLayer.style.display !== "none") {
          dbgNibCross.setAttribute("transform", `translate(${nibX.toFixed(1)}, ${nibY.toFixed(1)})`);
          dbgLabel.textContent = `DEBUG · t=${t.toFixed(2)}s ${activeLabel} nib=(${nibX.toFixed(0)},${nibY.toFixed(0)}) lift=${liftHeight.toFixed(1)}`;
        }
      }

      return { svg, setTheme, setDebug, render };
    },
  });
}
