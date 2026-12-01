/**
 * 09 — Origami Courier / 折纸信使
 *
 * 视觉与几何构字：
 * - 独立多面纸飞机沿贝塞尔轨迹掠过舞台并停驻于右上方
 * - 纯程序化斜接纸带四边形字形（共享折痕铰链展开、方向光照色阶、内折影与高光折线）
 * - static-after-entrance 策略：纸面完全展开且纸飞机停驻后停止 RAF；点击重新起飞与展开
 */

import { clamp, lerp, setAttrs, smoothstep, svgEl } from "../../core/geometry";
import { createArtworkLifecycle } from "../../core/lifecycle";
import type { ArtworkInstance, RenderContext, ThemeMode } from "../../core/types";
import {
  ORIGAMI_FLIGHT_PATH_D,
  buildOrigamiWordLayout,
  evaluateOrigamiLetterAt,
  formatPolyPoints,
  sampleOrigamiFlight,
  type OrigamiLetterSpec,
} from "./math";

interface OrigamiSegmentDom {
  readonly group: SVGGElement;
  readonly shadow: SVGPolygonElement;
  readonly face: SVGPolygonElement;
  readonly fold: SVGPolygonElement;
  readonly crease: SVGPathElement;
  readonly lum: number;
}

interface OrigamiLetterDom {
  readonly spec: OrigamiLetterSpec;
  readonly segments: readonly OrigamiSegmentDom[];
}

const DURATION = 5.0;
const MONO_FONT = "ui-monospace, Consolas, monospace";

let origamiSeq = 0;

export function createOrigamiCourierArtwork(): ArtworkInstance {
  const uid = `oc-${++origamiSeq}-${Math.random().toString(36).slice(2, 6)}`;

  return createArtworkLifecycle({
    id: "origami-courier",
    title: "Origami Courier",
    subtitle: "折纸信使",
    description:
      "折纸飞机沿轨迹掠过舞台并优雅停驻，连接的程序化纸带面片沿共享折痕依次展开成 Media Fetcher 立体折纸字标。",
    policy: {
      idleMode: "static-after-entrance",
      defaultLoop: false,
      resumePolicy: "continue",
    },
    entranceDuration: DURATION,
    interactionDuration: DURATION,
    interactionTriggersEntrance: true,
    loopReplaysEntrance: true,
    loopPause: 1.1,

    build(container, { brand }) {
      const vbW = brand.viewBox.width || 600;
      const vbH = brand.viewBox.height || 200;

      const svg = svgEl("svg", {
        viewBox: `0 0 ${vbW} ${vbH}`,
        width: vbW,
        height: vbH,
        xmlns: "http://www.w3.org/2000/svg",
      });

      // ==================== 1. 纸飞机与航迹渐变 + 动态裁剪矩形 ====================
      const defs = svgEl("defs");

      const planeTopGrad = svgEl("linearGradient", { id: `${uid}-planeTop`, x2: 0.8, y2: 1 }, [
        svgEl("stop", { "stop-color": "#edf0e7" }),
        svgEl("stop", { offset: 1, "stop-color": "#b9cdd0" }),
      ]);
      const planeSideGrad = svgEl("linearGradient", { id: `${uid}-planeSide`, x2: 0.2, y2: 1 }, [
        svgEl("stop", { "stop-color": "#b8d2d4" }),
        svgEl("stop", { offset: 1, "stop-color": "#6a9aa2" }),
      ]);
      const trailGrad = svgEl("linearGradient", { id: `${uid}-trail`, x2: 1, y2: 0 }, [
        svgEl("stop", { "stop-color": "#8db2b6", "stop-opacity": 0 }),
        svgEl("stop", { offset: 0.8, "stop-color": "#8db2b6", "stop-opacity": 0.65 }),
        svgEl("stop", { offset: 1, "stop-color": "#8db2b6", "stop-opacity": 0.85 }),
      ]);

      const trailClipRect = svgEl("rect", { x: -70, y: 0, width: 0, height: 90 });
      const trailClip = svgEl("clipPath", { id: `${uid}-trailclip` }, [trailClipRect]);

      defs.append(planeTopGrad, planeSideGrad, trailGrad, trailClip);
      svg.append(defs);

      // ==================== 2. 飞行虚线航迹层 ====================
      const flightPath = svgEl("path", {
        d: ORIGAMI_FLIGHT_PATH_D,
        fill: "none",
        stroke: `url(#${uid}-trail)`,
        "stroke-width": 1.2,
        "stroke-dasharray": "3 6",
        "stroke-linecap": "round",
      });
      const trailGroup = svgEl(
        "g",
        { class: "origami-trail", opacity: 0.7, "clip-path": `url(#${uid}-trailclip)` },
        [flightPath],
      );
      svg.append(trailGroup);

      // ==================== 3. 程序化折纸纸带字形层 ====================
      const lettersLayer = svgEl("g", { class: "origami-letters" });
      svg.append(lettersLayer);

      const layout = buildOrigamiWordLayout(brand.name);
      const letterDoms: OrigamiLetterDom[] = layout.map((spec) => {
        const lg = svgEl("g", { class: "origami-letter", "data-char": spec.char });
        const segments: OrigamiSegmentDom[] = spec.parts.map((part) => {
          const pg = svgEl("g", { class: "origami-segment" });
          const shadow = svgEl("polygon", {
            fill: "#17333b",
            opacity: 0.13,
            transform: "translate(0.9 1.65)",
          });
          const face = svgEl("polygon", {
            stroke: "#547e83",
            "stroke-width": 0.5,
            "stroke-linejoin": "round",
          });
          const fold = svgEl("polygon", {
            fill: "#426e77",
            opacity: 0.65,
          });
          const crease = svgEl("path", {
            stroke: "#cde4df",
            "stroke-width": 0.8,
            fill: "none",
            opacity: 0.8,
          });
          pg.append(shadow, face, fold, crease);
          lg.append(pg);
          return { group: pg, shadow, face, fold, crease, lum: part.lum };
        });
        lettersLayer.append(lg);
        return { spec, segments };
      });

      // ==================== 4. 独立多面折纸飞机 ====================
      const planeGroup = svgEl("g", { class: "origami-plane" }, [
        svgEl("path", {
          d: "M-37 1L43 -16L8 24L-3 10L-15 18L-11 5Z",
          fill: "#132b30",
          opacity: 0.15,
          transform: "translate(2 3)",
        }),
        svgEl("path", {
          d: "M-37 1L43 -16L-3 10Z",
          fill: `url(#${uid}-planeTop)`,
          stroke: "#8da8a9",
          "stroke-width": 0.65,
          "stroke-linejoin": "round",
        }),
        svgEl("path", { d: "M-37 1L-11 5L43 -16Z", fill: "#9fbabc" }),
        svgEl("path", {
          d: "M-11 5L-15 18L-3 10L43 -16Z",
          fill: "#537e86",
          stroke: "#668e92",
          "stroke-width": 0.5,
        }),
        svgEl("path", {
          d: "M-3 10L43 -16L8 24Z",
          fill: `url(#${uid}-planeSide)`,
          stroke: "#81a4a8",
          "stroke-width": 0.65,
          "stroke-linejoin": "round",
        }),
        svgEl("path", { d: "M-15 18L-3 10L-8 8Z", fill: "#c6d8d7" }),
        svgEl("path", {
          d: "M3 13L17 20M7 9l14 7M11 5l14 7",
          fill: "none",
          stroke: "#537d85",
          "stroke-width": 0.55,
          opacity: 0.65,
        }),
        svgEl("path", {
          d: "M-37 1L43 -16",
          stroke: "#f4f5ed",
          "stroke-width": 0.75,
          opacity: 0.9,
        }),
      ]);
      svg.append(planeGroup);

      // ==================== 5. 调试辅助层 ====================
      const debugLayer = svgEl("g", { class: "debug-layer", style: "display:none" }, [
        svgEl("rect", {
          x: 1,
          y: 1,
          width: vbW - 2,
          height: vbH - 2,
          fill: "none",
          stroke: "#38bdf8",
          "stroke-dasharray": "4 3",
          "stroke-width": 0.7,
        }),
        svgEl("path", {
          d: ORIGAMI_FLIGHT_PATH_D,
          fill: "none",
          stroke: "#f59e0b",
          "stroke-width": 0.85,
          "stroke-dasharray": "3 3",
        }),
        svgEl("circle", { cx: 538, cy: 42, r: 3.5, fill: "#22c55e" }),
        svgEl("text", { x: 10, y: 13, "font-family": MONO_FONT, "font-size": 8, fill: "#38bdf8" }, [
          `ORIGAMI COURIER · ${layout.length} PROCEDURAL RIBBON GLYPHS · PARK (538, 42)`,
        ]),
      ]);
      svg.append(debugLayer);
      container.append(svg);

      function setTheme(theme: ThemeMode): void {
        const dark = theme === "dark";
        const edgeColor = dark ? "#739da4" : "#547e83";
        const darkColor = dark ? "#436e78" : "#426e77";
        const hiColor = dark ? "#e4f2ee" : "#cde4df";

        for (const letter of letterDoms) {
          for (const seg of letter.segments) {
            const lightness = dark ? 58 + seg.lum * 12 : 48 + seg.lum * 11;
            const sat = dark ? "26%" : "28%";
            seg.face.setAttribute("fill", `hsl(187 ${sat} ${lightness.toFixed(1)}%)`);
            seg.face.setAttribute("stroke", edgeColor);
            seg.fold.setAttribute("fill", darkColor);
            seg.crease.setAttribute("stroke", hiColor);
          }
        }
      }

      function setDebug(enabled: boolean): void {
        debugLayer.style.display = enabled ? "" : "none";
      }

      function render({ t, phase, quiet, reducedMotion }: RenderContext): void {
        const localT =
          reducedMotion || quiet || phase === "idle" ? DURATION : clamp(t, 0, DURATION);

        const flightProgress = smoothstep(0, 4.55, localT);
        const sample = sampleOrigamiFlight(flightProgress);
        const landBlend = smoothstep(4.1, 4.8, localT);
        const rot = lerp(sample.angleDeg, -3, landBlend);
        const scale = lerp(0.77, 1, smoothstep(0.1, 0.7, localT));

        setAttrs(planeGroup, {
          transform: `translate(${sample.x.toFixed(2)} ${sample.y.toFixed(2)}) rotate(${rot.toFixed(2)}) scale(${scale.toFixed(3)})`,
          opacity: smoothstep(0, 0.25, localT).toFixed(3),
        });

        const trailOp = 0.64 * smoothstep(0.2, 1, localT) * (1 - 0.65 * smoothstep(4.0, 5.0, localT));
        trailGroup.setAttribute("opacity", trailOp.toFixed(3));
        trailClipRect.setAttribute("width", Math.max(0, sample.x + 70).toFixed(2));

        for (const letter of letterDoms) {
          const poses = evaluateOrigamiLetterAt(letter.spec, localT);
          for (let i = 0; i < letter.segments.length; i++) {
            const seg = letter.segments[i]!;
            const pose = poses[i]!;
            const ptsStr = formatPolyPoints(pose.pts);
            seg.group.setAttribute("opacity", pose.opacity.toFixed(3));
            seg.shadow.setAttribute("points", ptsStr);
            seg.face.setAttribute("points", ptsStr);
            setAttrs(seg.fold, {
              points: formatPolyPoints(pose.foldPts),
              opacity: pose.foldOpacity.toFixed(3),
            });
            seg.crease.setAttribute(
              "d",
              `M${formatPolyPoints([pose.hingeA])}L${formatPolyPoints([pose.hingeB])}M${formatPolyPoints([pose.hingeA])}L${formatPolyPoints([pose.endA])}`,
            );
          }
        }
      }

      return { svg, setTheme, setDebug, render };
    },
  });
}
