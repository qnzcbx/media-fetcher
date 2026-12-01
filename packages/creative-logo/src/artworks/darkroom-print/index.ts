/**
 * 08 — Darkroom Print / 暗房显影
 *
 * 视觉与动效：
 * - 复古即时成像相机（银灰上盖、深色荔枝纹机身、多层反光镜头、7 格氙气闪光灯、侧向出片槽）
 * - 相纸位于机身之后由槽口遮挡并侧向吐出，保留实体相纸边框与纸张材质
 * - 114 块不均匀局部显影遮罩 + 模糊收束 + 颗粒纹理，将潜影逐步显现为 Media Fetcher
 * - static-after-entrance 策略：显影完成后解除模糊/遮罩滤镜并彻底停止 RAF；点击平滑收走旧片并重新拍摄显影
 */

import { clamp, lerp, setAttrs, smoothstep, svgEl } from "../../core/geometry";
import { createArtworkLifecycle } from "../../core/lifecycle";
import type { ArtworkInstance, RenderContext, ThemeMode } from "../../core/types";

interface DarkroomPalette {
  readonly shadowFill: string;
  readonly shadowOpacity: number;
  readonly cameraOutline: string;
  readonly paperStroke: string;
}

const PALETTES: Record<ThemeMode, DarkroomPalette> = {
  light: {
    shadowFill: "rgba(47, 65, 70, 0.17)",
    shadowOpacity: 0.58,
    cameraOutline: "#27383f",
    paperStroke: "#b7b6ab",
  },
  dark: {
    shadowFill: "rgba(0, 0, 0, 0.55)",
    shadowOpacity: 0.72,
    cameraOutline: "#516670",
    paperStroke: "#8e948c",
  },
};

interface DevelopSpot {
  readonly node: SVGRectElement;
  readonly threshold: number;
}

const DEVELOP_DURATION = 5.5;
const RESHOOT_LEAD_IN = 0.45;
const MONO_FONT = "ui-monospace, Consolas, monospace";

let darkroomSeq = 0;

export function createDarkroomPrintArtwork(): ArtworkInstance {
  const uid = `dp-${++darkroomSeq}-${Math.random().toString(36).slice(2, 6)}`;

  return createArtworkLifecycle({
    id: "darkroom-print",
    title: "Darkroom Print",
    subtitle: "暗房显影",
    description:
      "复古即时成像相机闪光拍摄并侧向吐出实体相纸，潜影经多区域不均匀化学显影与焦距收束显现完整 Media Fetcher 字标。",
    policy: {
      idleMode: "static-after-entrance",
      defaultLoop: false,
      resumePolicy: "continue",
    },
    entranceDuration: DEVELOP_DURATION,
    interactionDuration: DEVELOP_DURATION + RESHOOT_LEAD_IN,
    interactionTriggersEntrance: false,
    loopReplaysEntrance: true,
    loopPause: 1.1,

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

      // ==================== 1. 渐变、颗粒滤镜与多区域显影遮罩定义 ====================
      const defs = svgEl("defs");

      const makeGrad = (
        tag: "linearGradient" | "radialGradient",
        id: string,
        attrs: Record<string, string | number>,
        stops: readonly (readonly [string | number | undefined, string, number?])[],
      ): string => {
        const children = stops.map(([offset, color, opacity]) =>
          svgEl("stop", {
            ...(offset !== undefined ? { offset } : {}),
            "stop-color": color,
            ...(opacity !== undefined ? { "stop-opacity": opacity } : {}),
          }),
        );
        defs.append(svgEl(tag, { id, ...attrs }, children));
        return `url(#${id})`;
      };

      const bodyUrl = makeGrad(
        "linearGradient",
        `${uid}-body`,
        { x1: 0, y1: 0, x2: 0.4, y2: 1 },
        [
          [undefined, "#58666a"],
          [0.3, "#303d42"],
          [0.8, "#17262d"],
          [1, "#101a21"],
        ],
      );
      const shellUrl = makeGrad(
        "linearGradient",
        `${uid}-shell`,
        { x2: 0.2, y2: 1 },
        [
          [undefined, "#f3eee0"],
          [0.52, "#c9c8be"],
          [1, "#8d9a97"],
        ],
      );
      const rimUrl = makeGrad(
        "linearGradient",
        `${uid}-rim`,
        { x2: 0.8, y2: 1 },
        [
          [undefined, "#dbe3df"],
          [0.4, "#687d80"],
          [0.6, "#c5ceca"],
          [1, "#39484c"],
        ],
      );
      const glassUrl = makeGrad(
        "radialGradient",
        `${uid}-glass`,
        { cx: 0.35, cy: 0.24, r: 0.8 },
        [
          [undefined, "#9cb9bc"],
          [0.19, "#537e89"],
          [0.5, "#1e414d"],
          [0.75, "#15262f"],
          [1, "#060e16"],
        ],
      );
      const paperUrl = makeGrad(
        "linearGradient",
        `${uid}-paper`,
        { x2: 0.1, y2: 1 },
        [
          [undefined, "#fffdf6"],
          [1, "#e8e4d7"],
        ],
      );
      const photoUrl = makeGrad(
        "linearGradient",
        `${uid}-photo`,
        { x1: 0, y1: 0, x2: 0.85, y2: 1 },
        [
          [undefined, "#c0cfc7"],
          [0.45, "#97aaa4"],
          [1, "#657e7f"],
        ],
      );
      const vignetteUrl = makeGrad(
        "radialGradient",
        `${uid}-vignette`,
        { cx: 0.5, cy: 0.48, r: 0.72 },
        [
          [0.38, "#ffffff", 0],
          [1, "#1a444d", 0.23],
        ],
      );

      // 静态相纸与荔枝纹颗粒滤镜（仅静态构图，不随时间改变 seed/frequency）
      const grainFilter = svgEl(
        "filter",
        { id: `${uid}-grain`, x: "0", y: "0", width: "100%", height: "100%" },
        [
          svgEl("feTurbulence", {
            baseFrequency: "0.83",
            numOctaves: "2",
            seed: "16",
            type: "fractalNoise",
          }),
          svgEl("feColorMatrix", { type: "saturate", values: "0" }),
          svgEl("feComponentTransfer", {}, [
            svgEl("feFuncA", { type: "linear", slope: "0.18" }),
          ]),
          svgEl("feComposite", { in2: "SourceGraphic", operator: "in" }),
          svgEl("feBlend", { in: "SourceGraphic", mode: "soft-light" }),
        ],
      );

      const blurNode = svgEl("feGaussianBlur", { stdDeviation: "0" });
      const devBlurFilter = svgEl(
        "filter",
        { id: `${uid}-devblur`, x: "-5%", y: "-10%", width: "110%", height: "120%" },
        [blurNode],
      );

      const maskBlurFilter = svgEl("filter", { id: `${uid}-maskblur` }, [
        svgEl("feGaussianBlur", { stdDeviation: "5" }),
      ]);

      const slotClip = svgEl("clipPath", { id: `${uid}-slotclip` }, [
        svgEl("rect", { x: 200, y: 36, width: 383, height: 130 }),
      ]);
      const photoClip = svgEl("clipPath", { id: `${uid}-photoClip` }, [
        svgEl("rect", { x: 221, y: 50, width: 337, height: 88, rx: 0.6 }),
      ]);

      const maskBase = svgEl("rect", { x: 215, y: 45, width: 349, height: 98, fill: "#000000" });
      const maskSpotsGroup = svgEl("g", { filter: `url(#${uid}-maskblur)` });
      const developMask = svgEl(
        "mask",
        { id: `${uid}-developMask`, maskUnits: "userSpaceOnUse", x: 215, y: 45, width: 349, height: 98 },
        [maskBase, maskSpotsGroup],
      );

      const spots: DevelopSpot[] = [];
      for (let y = 0; y < 6; y++) {
        for (let x = 0; x < 19; x++) {
          const node = svgEl("rect", {
            x: (215 + x * 19.5).toFixed(1),
            y: 44 + y * 17,
            width: 23,
            height: 21,
            fill: "#ffffff",
            opacity: 0,
          });
          maskSpotsGroup.append(node);
          const threshold =
            0.18 +
            0.52 *
              (0.5 + 0.5 * Math.sin(x * 0.61 + y * 0.88)) *
              (0.7 + 0.3 * Math.cos(x * 1.9 - y * 0.7)) +
            (0.1 * x) / 19;
          spots.push({ node, threshold });
        }
      }

      defs.append(grainFilter, devBlurFilter, maskBlurFilter, slotClip, photoClip, developMask);
      svg.append(defs);

      // ==================== 2. 地面投影 ====================
      const groundShadow = svgEl("ellipse", {
        cx: 300,
        cy: 161,
        rx: 268,
        ry: 6,
        fill: "rgba(47, 65, 70, 0.17)",
        opacity: 0.58,
      });
      svg.append(groundShadow);

      // ==================== 3. 侧向吐出实体相纸与潜影显影层（位于机身之后） ====================
      const paperBorderRect = svgEl("rect", {
        x: 212,
        y: 42,
        width: 356,
        height: 116,
        rx: 1.6,
        fill: paperUrl,
        stroke: "#b7b6ab",
        "stroke-width": 0.55,
      });

      const wordAttrs: Record<string, string | number> = {
        x: 389.5,
        y: 104,
        "text-anchor": "middle",
        "font-size": isDefaultBrand ? 38 : brand.name.length > 14 ? 30 : 36,
        "font-family": "Georgia, 'Times New Roman', serif",
        "font-weight": 700,
        "font-style": "italic",
        fill: "#253e40",
      };
      if (isDefaultBrand) {
        wordAttrs.textLength = 298;
        wordAttrs.lengthAdjust = "spacingAndGlyphs";
      }

      const latentGroup = svgEl("g", { class: "darkroom-latent" }, [
        svgEl("rect", {
          x: 221,
          y: 50,
          width: 337,
          height: 88,
          fill: photoUrl,
          filter: `url(#${uid}-grain)`,
        }),
        svgEl("path", {
          d: "M221 124 Q278 93 329 123T439 115T558 116V138H221Z",
          fill: "#718d88",
          opacity: 0.4,
        }),
        svgEl("path", {
          d: "M221 133Q291 117 346 132T464 125T558 128V138H221Z",
          fill: "#526f70",
          opacity: 0.2,
        }),
        svgEl("rect", { x: 221, y: 50, width: 337, height: 88, fill: vignetteUrl }),
        svgEl("path", {
          d: "M232 61v7m0 -7h7M547 61h-7m7 0v7M232 127v-7m0 7h7M547 127h-7m7 0v-7",
          stroke: "#e7e9dd",
          "stroke-width": 0.8,
          opacity: 0.65,
          fill: "none",
        }),
        svgEl("text", wordAttrs, [brand.name]),
        svgEl("path", { d: "M353 115H426", stroke: "#526f70", "stroke-width": 0.6, opacity: 0.45 }),
      ]);

      const printGroup = svgEl("g", { class: "darkroom-print" }, [
        svgEl("rect", {
          x: 213,
          y: 43,
          width: 356,
          height: 116,
          rx: 2,
          fill: "#253031",
          opacity: 0.18,
          transform: "translate(2 3)",
        }),
        paperBorderRect,
        svgEl("rect", { x: 221, y: 50, width: 337, height: 88, rx: 0.6, fill: "#d9ddd4" }),
        svgEl("g", { "clip-path": `url(#${uid}-photoClip)` }, [latentGroup]),
        svgEl("g", { fill: "#7b837c", "font-family": MONO_FONT, "font-size": 6, "letter-spacing": 1.2 }, [
          svgEl("text", { x: 222, y: 151 }, ["INSTANT / MEDIA COLLECTION"]),
          svgEl("text", { x: 557, y: 151, "text-anchor": "end" }, ["FRAME 01"]),
        ]),
        svgEl("path", { d: "M212 44V155", stroke: "#fffdf7", "stroke-width": 1 }),
      ]);

      const slotGroup = svgEl("g", { "clip-path": `url(#${uid}-slotclip)` }, [printGroup]);
      svg.append(slotGroup);

      // ==================== 4. 复古即时成像相机主体（遮挡相纸出口） ====================
      const cameraBodyRect = svgEl("rect", {
        x: 33,
        y: 39,
        width: 163,
        height: 118,
        rx: 11,
        fill: bodyUrl,
        stroke: "#27383f",
        "stroke-width": 1.2,
      });

      const flashOverlay = svgEl("rect", {
        x: 151,
        y: 48,
        width: 34,
        height: 20,
        rx: 2,
        fill: "#fff7c7",
        opacity: 0,
      });

      const lampNode = svgEl("circle", { cx: 171, cy: 89, r: 3.2, fill: "#dba86c" });

      // 闪光灯 7 道防眩光竖纹
      const flashRibs = svgEl("g", { stroke: "#9ea7a0", "stroke-width": 0.55, opacity: 0.75 });
      for (let i = 0; i < 7; i++) {
        flashRibs.append(svgEl("path", { d: `M${155 + i * 4} 51v14` }));
      }

      // 多层精密镜头与 44 齿滚花环
      const lensGroup = svgEl("g", { transform: "translate(112 105)" }, [
        svgEl("circle", { cx: 0, cy: 0, r: 40, fill: "#121e24", stroke: "#74858a", "stroke-width": 1 }),
        svgEl("circle", { cx: 0, cy: 0, r: 36, fill: rimUrl }),
      ]);
      for (let i = 0; i < 44; i++) {
        lensGroup.append(
          svgEl("path", {
            d: "M0 -35v3.2",
            stroke: "#23353d",
            "stroke-width": 0.6,
            transform: `rotate(${((i * 360) / 44).toFixed(2)})`,
          }),
        );
      }
      lensGroup.append(
        svgEl("circle", { cx: 0, cy: 0, r: 31, fill: "#192930", stroke: "#9daead", "stroke-width": 0.8 }),
        svgEl("circle", { cx: 0, cy: 0, r: 26, fill: glassUrl, stroke: "#4b6873", "stroke-width": 1.4 }),
        svgEl("circle", { cx: 0, cy: 0, r: 18, fill: "#142e3a", stroke: "#537c86", "stroke-width": 0.8 }),
        svgEl("circle", { cx: 0, cy: 0, r: 10, fill: "#0d1a22" }),
        svgEl("path", {
          d: "M-21 -9Q-17 -23 -3 -23",
          stroke: "#c5e3de",
          "stroke-width": 3,
          "stroke-linecap": "round",
          fill: "none",
          opacity: 0.57,
        }),
        svgEl("path", {
          d: "M9 18Q20 13 21 5",
          stroke: "#73a8b4",
          "stroke-width": 2.2,
          fill: "none",
          opacity: 0.38,
        }),
        svgEl("ellipse", {
          cx: -8,
          cy: -9,
          rx: 5,
          ry: 2.5,
          fill: "#bddad9",
          opacity: 0.3,
          transform: "rotate(-35)",
        }),
      );

      const cameraGroup = svgEl("g", { class: "darkroom-camera" }, [
        svgEl("path", { d: "M48 42L65 32H190L210 44V148L192 157H47Z", fill: "#2b363c", stroke: "#718086", "stroke-width": 0.8 }),
        svgEl("path", { d: "M191 33L210 44V147L192 157V52Z", fill: bodyUrl, stroke: "#748287", "stroke-width": 0.6 }),
        cameraBodyRect,
        svgEl("path", { d: "M44 40H184Q195 40 195 51V73H34V51Q34 40 44 40Z", fill: shellUrl, stroke: "#bec5ba", "stroke-width": 0.8 }),
        svgEl("rect", {
          x: 39,
          y: 78,
          width: 150,
          height: 66,
          rx: 5,
          fill: "#2b3b40",
          filter: `url(#${uid}-grain)`,
          stroke: "#4c5b5c",
          "stroke-width": 0.7,
        }),
        svgEl("path", { d: "M42 149H187", stroke: "#8b999b", "stroke-width": 0.6, opacity: 0.6 }),
        svgEl("rect", { x: 47, y: 49, width: 33, height: 19, rx: 3, fill: "#2d3e43", stroke: "#758486", "stroke-width": 1 }),
        svgEl("rect", { x: 51, y: 53, width: 25, height: 11, rx: 1.5, fill: "#1c343f" }),
        svgEl("path", { d: "M52 54h22v2H52Z", fill: "#98bcc1", opacity: 0.7 }),
        svgEl("rect", { x: 151, y: 48, width: 34, height: 20, rx: 2, fill: "#e6e5d6", stroke: "#87918d", "stroke-width": 0.8 }),
        flashRibs,
        flashOverlay,
        svgEl("path", { d: "M91 41h39v32H91Z", fill: "#778d8d", opacity: 0.27 }),
        svgEl("path", { d: "M104 40v33M111 40v33M118 40v33", stroke: "#9bb3a8", "stroke-width": 1.8 }),
        lensGroup,
        svgEl("rect", { x: 46, y: 91, width: 11, height: 23, rx: 2, fill: shellUrl, stroke: "#a2a9a0", "stroke-width": 0.5 }),
        svgEl("circle", { cx: 171, cy: 89, r: 6, fill: "#111d25", stroke: "#92a2a2", "stroke-width": 1 }),
        lampNode,
        svgEl(
          "text",
          {
            x: 174,
            y: 139,
            "text-anchor": "end",
            "font-size": 6,
            fill: "#aebfbd",
            "font-family": MONO_FONT,
            "letter-spacing": 0.9,
          },
          ["INSTANT 01"],
        ),
        svgEl("path", { d: "M202 52V145", stroke: "#111c21", "stroke-width": 5.5, "stroke-linecap": "round" }),
        svgEl("path", { d: "M204 51V145", stroke: "#899697", "stroke-width": 0.9 }),
        svgEl("rect", { x: 52, y: 32, width: 26, height: 7, rx: 2, fill: rimUrl, stroke: "#6a7677", "stroke-width": 0.5 }),
        svgEl("g", { fill: "#a0aaa9", stroke: "#26373c", "stroke-width": 0.5 }, [
          svgEl("circle", { cx: 43, cy: 148, r: 2 }),
          svgEl("circle", { cx: 186, cy: 148, r: 2 }),
        ]),
      ]);
      svg.append(cameraGroup);

      // ==================== 5. 调试辅助层 ====================
      const debugLayer = svgEl("g", { class: "debug-layer", style: "display:none" }, [
        svgEl("rect", { x: 1, y: 1, width: vbW - 2, height: vbH - 2, fill: "none", stroke: "#38bdf8", "stroke-dasharray": "4 3", "stroke-width": 0.7 }),
        svgEl("rect", { x: 200, y: 36, width: 383, height: 130, fill: "none", stroke: "#f59e0b", "stroke-dasharray": "3 3", "stroke-width": 0.75 }),
        svgEl("rect", { x: 221, y: 50, width: 337, height: 88, fill: "none", stroke: "#22c55e", "stroke-dasharray": "3 2", "stroke-width": 0.75 }),
        svgEl("text", { x: 10, y: 13, "font-family": MONO_FONT, "font-size": 8, fill: "#38bdf8" }, [
          "DARKROOM PRINT · SLOT CLIP (200..583) · 114-SPOT CHEMICAL DEVELOP",
        ]),
      ]);
      svg.append(debugLayer);
      container.append(svg);

      let filtersAttached = false;
      const syncDevelopingFilters = (developing: boolean): void => {
        if (developing === filtersAttached) return;
        filtersAttached = developing;
        if (developing) {
          latentGroup.setAttribute("mask", `url(#${uid}-developMask)`);
          latentGroup.setAttribute("filter", `url(#${uid}-devblur)`);
        } else {
          // 显影完成后卸载模糊与遮罩滤镜，静止态零持续滤镜计算开销
          latentGroup.removeAttribute("mask");
          latentGroup.removeAttribute("filter");
        }
      };

      function setTheme(theme: ThemeMode): void {
        const p = PALETTES[theme];
        groundShadow.setAttribute("fill", p.shadowFill);
        groundShadow.setAttribute("opacity", String(p.shadowOpacity));
        cameraBodyRect.setAttribute("stroke", p.cameraOutline);
        paperBorderRect.setAttribute("stroke", p.paperStroke);
      }

      function setDebug(enabled: boolean): void {
        debugLayer.style.display = enabled ? "" : "none";
      }

      function applyDevelopState(localT: number): void {
        const clampedT = clamp(localT, 0, DEVELOP_DURATION);
        const out = smoothstep(0.4, 2.1, clampedT);
        const dev = smoothstep(1.1, DEVELOP_DURATION, clampedT);
        const fullyDeveloped = dev >= 0.999;

        setAttrs(printGroup, {
          transform: `translate(${(-8 - 361 * (1 - out)).toFixed(2)} ${(Math.sin(out * Math.PI) * 1.4).toFixed(2)})`,
          opacity: "1",
        });

        const flashVal = Math.exp(-Math.pow((clampedT - 0.21) / 0.1, 2)) * 0.88;
        flashOverlay.setAttribute("opacity", flashVal < 0.002 ? "0" : flashVal.toFixed(3));
        lampNode.setAttribute("opacity", (0.4 + 0.6 * (1 - dev) * Math.pow(Math.sin(clampedT * 6), 2)).toFixed(3));

        syncDevelopingFilters(!fullyDeveloped);
        if (!fullyDeveloped) {
          const baseLum = Math.round(dev * 255);
          maskBase.setAttribute("fill", `rgb(${baseLum},${baseLum},${baseLum})`);
          for (const s of spots) {
            const op = smoothstep(s.threshold, Math.min(1, s.threshold + 0.32), dev);
            s.node.setAttribute("opacity", op.toFixed(3));
          }
          blurNode.setAttribute("stdDeviation", ((1 - dev) * 1.8).toFixed(3));
        } else {
          blurNode.setAttribute("stdDeviation", "0");
        }
      }

      function render({ t, phase, quiet, reducedMotion }: RenderContext): void {
        if (reducedMotion || quiet || phase === "idle") {
          applyDevelopState(DEVELOP_DURATION);
          return;
        }

        if (phase === "interaction") {
          // 点击重新拍摄：前 0.45s 平滑滑出旧相纸，随后无缝开始新一轮闪光、吐片与局部显影
          if (t < RESHOOT_LEAD_IN) {
            const u = smoothstep(0, RESHOOT_LEAD_IN, t);
            syncDevelopingFilters(false);
            setAttrs(printGroup, {
              transform: `translate(${lerp(-8, 44, u).toFixed(2)} ${(u * 2.5).toFixed(2)})`,
              opacity: (1 - u).toFixed(3),
            });
            flashOverlay.setAttribute("opacity", "0");
            lampNode.setAttribute("opacity", (0.4 + 0.6 * u).toFixed(3));
            return;
          }
          applyDevelopState(t - RESHOOT_LEAD_IN);
          return;
        }

        applyDevelopState(t);
      }

      return { svg, setTheme, setDebug, render };
    },
  });
}
