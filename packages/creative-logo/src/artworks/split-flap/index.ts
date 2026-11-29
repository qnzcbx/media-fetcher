/**
 * 06 — Split-Flap / 机械翻页牌
 *
 * 严格对标裸露式复古机械翻页实物结构（参考 tasks/assets/翻牌参考图.png）：
 * - 上下两根纤细香槟黄铜水平导轨 + 每模块两侧细竖框构成的开放式金属笼架（无黑色大背板）
 * - 12 个独立翻页模块（大写 MEDIA + 敞亮词间距 + FETCHER），每片顶部均有来自上导轨的竖直止回挡片销
 * - 每模块右侧可见 2.5D 椭圆深灰侧面轮盘（随翻片实时同步转动）与下方阶梯式备用卡片叠层
 * - 同一完整字形通过独立 SVG clipPath 精确分区，支持真实 0°->180° 投影翻转、90° 侧边厚度条与落片回弹
 * - 复用 static-after-entrance 生命周期：完成后真正停止 RAF 与冗余 DOM 更新；点击触发波浪刷新
 */

import { setAttrs, svgEl } from "../../core/geometry";
import { createArtworkLifecycle } from "../../core/lifecycle";
import type { ArtworkInstance, RenderContext, ThemeMode } from "../../core/types";
import {
  SPLIT_FLAP_LAYOUT,
  buildSplitFlapSchedules,
  computeSplitFlapSlots,
  evaluateSplitFlapModule,
  type ModuleSchedule,
  type ModuleSlotGeometry,
  type SplitFlapGlyph,
} from "./math";

export {
  SPLIT_FLAP_LAYOUT,
  SPLIT_FLAP_WHEEL,
  buildSplitFlapSchedules,
  computeSplitFlapSlots,
  evaluateSplitFlapModule,
} from "./math";
export type {
  FlapStep,
  MediaGlyphId,
  ModuleSchedule,
  ModuleSlotGeometry,
  SplitFlapGlyph,
  SplitFlapModulePose,
} from "./math";

interface SplitFlapPalette {
  readonly cardTop: string;
  readonly cardBottom: string;
  readonly cardBorder: string;
  readonly cardEdge: string;
  readonly reserveLip: string;
  readonly reserveStep: string;
  readonly glyphFill: string;
  readonly glyphAccent: string;
  readonly axleWire: string;
  readonly brassEnd: string;
  readonly brassMid: string;
  readonly brassPin: string;
  readonly brassDark: string;
  readonly drumFill: string;
  readonly drumRim: string;
  readonly drumTick: string;
  readonly groundShadow: string;
}

const PALETTES: Record<ThemeMode, SplitFlapPalette> = {
  light: {
    cardTop: "#3D4449",
    cardBottom: "#333A3F",
    cardBorder: "#262C30",
    cardEdge: "#8C969E",
    reserveLip: "#687075",
    reserveStep: "#50575C",
    glyphFill: "#F3EFE5",
    glyphAccent: "#E5C17B",
    axleWire: "#1D2226",
    brassEnd: "#8F7B58",
    brassMid: "#CBB88E",
    brassPin: "#BDA981",
    brassDark: "#705F41",
    drumFill: "#2F3539",
    drumRim: "#A08D68",
    drumTick: "#79838A",
    groundShadow: "rgba(32, 38, 42, 0.11)",
  },
  dark: {
    cardTop: "#3B444C",
    cardBottom: "#303840",
    cardBorder: "#56636F",
    cardEdge: "#A4B2BE",
    reserveLip: "#5A656F",
    reserveStep: "#434D56",
    glyphFill: "#F6F3EB",
    glyphAccent: "#F1CC80",
    axleWire: "#181D21",
    brassEnd: "#9C8864",
    brassMid: "#DCCAA2",
    brassPin: "#CBB88E",
    brassDark: "#7A6848",
    drumFill: "#242B30",
    drumRim: "#B9A57C",
    drumTick: "#8D9AA6",
    groundShadow: "rgba(0, 0, 0, 0.44)",
  },
};

const DISPLAY_FONT = `"Bahnschrift", "DIN Condensed", "Arial Narrow", "Segoe UI", "Helvetica Neue", sans-serif`;

/**
 * 渲染单个模块内的完整居中字形（支持字母/数字与 4 种纯程序化 SVG 媒体符号，杜绝 OS Emoji 差异）
 * 上下半翻片共享完全相同的居中坐标系 (17.5, 34)，经 clipPath 精确分区永不错位。
 */
function populateGlyphGroup(container: SVGGElement, glyph: SplitFlapGlyph): void {
  while (container.firstChild) {
    container.removeChild(container.firstChild);
  }

  if (glyph === "SYM_NOTE") {
    container.append(
      svgEl("path", {
        d: "M 14.8 46.5 L 14.8 22.5 L 26.2 19.5 L 26.2 42.5",
        fill: "none",
        "stroke-width": 3.0,
        "stroke-linecap": "round",
        "stroke-linejoin": "round",
        class: "sf-glyph-accent-stroke",
      }),
      svgEl("ellipse", { cx: 11.8, cy: 46.5, rx: 4.1, ry: 3.0, transform: "rotate(-18 11.8 46.5)", class: "sf-glyph-accent" }),
      svgEl("ellipse", { cx: 23.2, cy: 42.5, rx: 4.1, ry: 3.0, transform: "rotate(-18 23.2 42.5)", class: "sf-glyph-accent" }),
    );
    return;
  }

  if (glyph === "SYM_FILM") {
    container.append(
      svgEl("rect", {
        x: 7.2,
        y: 21.0,
        width: 20.6,
        height: 26,
        rx: 2.0,
        fill: "none",
        "stroke-width": 2.3,
        class: "sf-glyph-accent-stroke",
      }),
      svgEl("rect", { x: 11.8, y: 25.2, width: 11.4, height: 17.6, rx: 1, fill: "none", "stroke-width": 1.6, class: "sf-glyph-accent-stroke" }),
      svgEl("line", { x1: 9.2, y1: 24.5, x2: 9.2, y2: 27.5, "stroke-width": 1.9, class: "sf-glyph-accent-stroke" }),
      svgEl("line", { x1: 9.2, y1: 32.5, x2: 9.2, y2: 35.5, "stroke-width": 1.9, class: "sf-glyph-accent-stroke" }),
      svgEl("line", { x1: 9.2, y1: 40.5, x2: 9.2, y2: 43.5, "stroke-width": 1.9, class: "sf-glyph-accent-stroke" }),
      svgEl("line", { x1: 25.8, y1: 24.5, x2: 25.8, y2: 27.5, "stroke-width": 1.9, class: "sf-glyph-accent-stroke" }),
      svgEl("line", { x1: 25.8, y1: 32.5, x2: 25.8, y2: 35.5, "stroke-width": 1.9, class: "sf-glyph-accent-stroke" }),
      svgEl("line", { x1: 25.8, y1: 40.5, x2: 25.8, y2: 43.5, "stroke-width": 1.9, class: "sf-glyph-accent-stroke" }),
    );
    return;
  }

  if (glyph === "SYM_IMAGE") {
    container.append(
      svgEl("rect", {
        x: 7.2,
        y: 22.0,
        width: 20.6,
        height: 24,
        rx: 2.2,
        fill: "none",
        "stroke-width": 2.2,
        class: "sf-glyph-accent-stroke",
      }),
      svgEl("circle", { cx: 13.0, cy: 28.4, r: 2.3, class: "sf-glyph-accent" }),
      svgEl("path", {
        d: "M 8.8 42.8 L 15.4 34.2 L 19.8 39.2 L 23.0 35.4 L 26.2 42.8 Z",
        class: "sf-glyph-accent",
      }),
    );
    return;
  }

  if (glyph === "SYM_LINK") {
    container.append(
      svgEl("rect", {
        x: 10.8,
        y: 20.5,
        width: 13.4,
        height: 15.2,
        rx: 6.7,
        fill: "none",
        "stroke-width": 2.7,
        transform: "rotate(-35 17.5 28.1)",
        class: "sf-glyph-accent-stroke",
      }),
      svgEl("rect", {
        x: 10.8,
        y: 31.2,
        width: 13.4,
        height: 15.2,
        rx: 6.7,
        fill: "none",
        "stroke-width": 2.7,
        transform: "rotate(-35 17.5 38.8)",
        class: "sf-glyph-accent-stroke",
      }),
    );
    return;
  }

  container.append(
    svgEl(
      "text",
      {
        x: 17.5,
        y: 50.2,
        "text-anchor": "middle",
        "font-family": DISPLAY_FONT,
        "font-size": 46,
        "font-weight": "700",
        "letter-spacing": "-0.6",
        class: "sf-glyph",
      },
      [glyph],
    ),
  );
}

interface ModuleDomRefs {
  readonly slot: ModuleSlotGeometry;
  readonly drumTicks: readonly SVGLineElement[];
  readonly drumRx: number;
  readonly staticTopGlyph: SVGGElement;
  readonly staticBottomWrap: SVGGElement;
  readonly staticBottomGlyph: SVGGElement;
  readonly lowerShadowRect: SVGRectElement;
  readonly dynamicFlapWrap: SVGGElement;
  readonly dynamicFlapBg: SVGRectElement;
  readonly dynamicFlapClipWrap: SVGGElement;
  readonly dynamicFlapGlyph: SVGGElement;
  readonly dynamicFlapShade: SVGRectElement;
  readonly edgeBar: SVGRectElement;
  readonly dbgAngleText: SVGTextElement;
  lastStaticTop: SplitFlapGlyph | null;
  lastStaticBottom: SplitFlapGlyph | null;
  lastFlapGlyph: SplitFlapGlyph | null;
  lastFlapHalf: "top" | "bottom" | null;
}

function parseLettersFromBrand(name: string): { readonly letters: readonly string[]; readonly wordBreakIndex: number } {
  const trimmed = name.trim();
  if (trimmed.toLowerCase() === "media fetcher" || !trimmed) {
    return {
      letters: SPLIT_FLAP_LAYOUT.defaultLetters,
      wordBreakIndex: SPLIT_FLAP_LAYOUT.wordBreakIndex,
    };
  }
  const parts = trimmed.toUpperCase().split(/\s+/).filter(Boolean);
  const letters: string[] = [];
  let breakIdx = -1;
  for (let p = 0; p < parts.length; p++) {
    if (p === 1) breakIdx = letters.length;
    for (const ch of parts[p]!) {
      if (letters.length < 12) letters.push(ch);
    }
  }
  return { letters: letters.length > 0 ? letters : SPLIT_FLAP_LAYOUT.defaultLetters, wordBreakIndex: breakIdx };
}

export function createSplitFlapArtwork(): ArtworkInstance {
  const defaultEntrance = buildSplitFlapSchedules(SPLIT_FLAP_LAYOUT.defaultLetters, "entrance");
  const defaultInteraction = buildSplitFlapSchedules(SPLIT_FLAP_LAYOUT.defaultLetters, "interaction");

  return createArtworkLifecycle({
    id: "split-flap",
    title: "Split-Flap",
    subtitle: "机械翻页牌",
    description:
      "裸露式香槟黄铜开放框架与 12 组独立翻页模块，可见中央水平转轴、顶部止回销、椭圆侧面轮盘与层叠备用翻片。",
    policy: {
      idleMode: "static-after-entrance",
      defaultLoop: false,
      resumePolicy: "continue",
    },
    entranceDuration: defaultEntrance.totalDuration,
    interactionDuration: defaultInteraction.totalDuration,
    interactionTriggersEntrance: false,
    loopReplaysEntrance: true,
    loopPause: 2.4,

    build(container, { brand }) {
      const uid = `sf-${Math.random().toString(36).slice(2, 8)}`;
      const vbW = brand.viewBox.width || SPLIT_FLAP_LAYOUT.viewBox.width;
      const vbH = brand.viewBox.height || SPLIT_FLAP_LAYOUT.viewBox.height;

      const { letters, wordBreakIndex } = parseLettersFromBrand(brand.name);
      const slots = computeSplitFlapSlots(letters, wordBreakIndex);
      const entrancePlan =
        brand.name.trim().toLowerCase() === "media fetcher"
          ? defaultEntrance
          : buildSplitFlapSchedules(letters, "entrance");
      const interactionPlan =
        brand.name.trim().toLowerCase() === "media fetcher"
          ? defaultInteraction
          : buildSplitFlapSchedules(letters, "interaction");

      const svg = svgEl("svg", {
        viewBox: `0 0 ${vbW} ${vbH}`,
        width: vbW,
        height: vbH,
        xmlns: "http://www.w3.org/2000/svg",
      });

      const { cardWidth, halfHeight, cardHeight, splitGap, axleY, topRailY, railY } = SPLIT_FLAP_LAYOUT;
      const halfGap = splitGap * 0.5;
      const topClipH = halfHeight - halfGap;
      const botClipY = halfHeight + halfGap;

      // 每实例独立 clipPath + 香槟黄铜横向金属渐变（无 ID 冲突）
      const topClipId = `${uid}-clip-top`;
      const botClipId = `${uid}-clip-bot`;
      const railGradId = `${uid}-brass-rail`;
      const railStop0 = svgEl("stop", { offset: "0%" });
      const railStop1 = svgEl("stop", { offset: "24%" });
      const railStop2 = svgEl("stop", { offset: "50%" });
      const railStop3 = svgEl("stop", { offset: "76%" });
      const railStop4 = svgEl("stop", { offset: "100%" });

      const defs = svgEl("defs", {}, [
        svgEl("clipPath", { id: topClipId, clipPathUnits: "userSpaceOnUse" }, [
          svgEl("rect", { x: 0, y: 0, width: cardWidth, height: topClipH.toFixed(2), rx: 1.6 }),
        ]),
        svgEl("clipPath", { id: botClipId, clipPathUnits: "userSpaceOnUse" }, [
          svgEl("rect", { x: 0, y: botClipY.toFixed(2), width: cardWidth, height: topClipH.toFixed(2), rx: 1.6 }),
        ]),
        svgEl("linearGradient", { id: railGradId, x1: "0%", y1: "0%", x2: "100%", y2: "0%" }, [
          railStop0,
          railStop1,
          railStop2,
          railStop3,
          railStop4,
        ]),
      ]);
      svg.append(defs);

      const firstSlot = slots[0]!;
      const lastSlot = slots[slots.length - 1]!;
      const cageLeftX = Math.max(18, firstSlot.x - 10);
      const cageRightX = Math.min(vbW - 18, lastSlot.x + cardWidth + 12);

      // ==================== 1. 轻盈落地投影与开放式上下香槟黄铜主框架 ====================
      const shadowLayer = svgEl("g", { class: "sf-shadows" }, [
        svgEl("ellipse", {
          cx: ((cageLeftX + cageRightX) * 0.5).toFixed(1),
          cy: railY + 7.5,
          rx: ((cageRightX - cageLeftX) * 0.47).toFixed(1),
          ry: 3.8,
          class: "sf-ground-shadow",
        }),
      ]);

      const cageFrameLayer = svgEl("g", { class: "sf-cage-frame" }, [
        // 顶部贯通香槟黄铜横杆
        svgEl("rect", {
          x: cageLeftX.toFixed(1),
          y: topRailY,
          width: (cageRightX - cageLeftX).toFixed(1),
          height: 3.4,
          rx: 1.7,
          fill: `url(#${railGradId})`,
        }),
        // 底部贯通香槟黄铜横杆
        svgEl("rect", {
          x: cageLeftX.toFixed(1),
          y: railY,
          width: (cageRightX - cageLeftX).toFixed(1),
          height: 3.4,
          rx: 1.7,
          fill: `url(#${railGradId})`,
        }),
      ]);

      // ==================== 2. 12 个独立裸露翻页模块 ====================
      const modulesLayer = svgEl("g", { class: "sf-modules-layer" });
      const frontPinsLayer = svgEl("g", { class: "sf-front-pins-layer" });
      const debugLayer = svgEl("g", { class: "debug-layer", style: "display:none" });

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
          opacity: 0.7,
        }),
        svgEl("line", {
          x1: cageLeftX,
          y1: axleY,
          x2: cageRightX,
          y2: axleY,
          stroke: "#ef4444",
          "stroke-width": 0.95,
          opacity: 0.85,
        }),
      );

      const moduleRefs: ModuleDomRefs[] = slots.map((slot, idx) => {
        const isWordEnd = idx === wordBreakIndex - 1 || idx === slots.length - 1;
        const g = svgEl("g", {
          class: `sf-module sf-mod-${slot.index}`,
          transform: `translate(${slot.x.toFixed(2)}, ${slot.y.toFixed(2)})`,
        });

        // 1) 顶部竖直黄铜止回挡片销（从上横杆垂下抵住上方翻片顶缘）
        cageFrameLayer.append(
          svgEl("rect", {
            x: (slot.cx - 1.25).toFixed(2),
            y: topRailY + 2.8,
            width: 2.5,
            height: Math.max(4, slot.y - (topRailY + 2.8) + 2.2).toFixed(1),
            rx: 0.8,
            class: "sf-brass-pin",
          }),
        );

        // 2) 模块左右纤细黄铜立框（上下衔接横杆，带微弧机械结构感）
        const leftBarX = slot.x - 2.8;
        const rightBarX = slot.x + cardWidth + 2.8;
        cageFrameLayer.append(
          svgEl("path", {
            d: `M ${leftBarX.toFixed(1)} ${topRailY + 2.5} Q ${(leftBarX + 1.4).toFixed(1)} ${axleY} ${leftBarX.toFixed(1)} ${railY + 0.8}`,
            fill: "none",
            "stroke-width": 1.65,
            class: "sf-brass-frame-stroke",
          }),
          svgEl("path", {
            d: `M ${rightBarX.toFixed(1)} ${topRailY + 2.5} Q ${(rightBarX + 1.4).toFixed(1)} ${axleY} ${rightBarX.toFixed(1)} ${railY + 0.8}`,
            fill: "none",
            "stroke-width": 1.65,
            class: "sf-brass-frame-stroke",
          }),
        );

        // 3) 右侧 2.5D 椭圆裸露轮盘（A 与 R 右侧为词尾完全外露，展现立体鼓轮深度）
        const drumRx = isWordEnd ? 4.5 : 3.2;
        const drumRy = halfHeight - 3.2;
        const drumCx = cardWidth + (isWordEnd ? 1.8 : 1.3);
        const drumGroup = svgEl("g", { class: "sf-side-drum" }, [
          svgEl("ellipse", {
            cx: drumCx.toFixed(1),
            cy: halfHeight,
            rx: drumRx.toFixed(1),
            ry: drumRy.toFixed(1),
            "stroke-width": 1.15,
            class: "sf-drum-body",
          }),
        ]);

        // 轮盘边缘随翻片同步移动的 4 条立体刻度线
        const drumTicks: SVGLineElement[] = [];
        for (let k = 0; k < 4; k++) {
          const tick = svgEl("line", {
            x1: (drumCx - drumRx * 0.55).toFixed(1),
            x2: (drumCx + drumRx * 0.55).toFixed(1),
            y1: halfHeight,
            y2: halfHeight,
            "stroke-width": 0.9,
            class: "sf-drum-tick",
            opacity: 0.7,
          });
          drumTicks.push(tick);
          drumGroup.append(tick);
        }

        // 4) 下方层叠备用翻片阶梯边（严格呼应参考图底部的浅灰双层卡片叠底）
        const reserveBottom = svgEl("g", { class: "sf-reserve-bottom" }, [
          svgEl("rect", {
            x: 1.5,
            y: cardHeight - 1,
            width: cardWidth - 3.0,
            height: 11.2,
            rx: 1.0,
            class: "sf-reserve-lip",
          }),
          svgEl("line", {
            x1: 1.5,
            y1: cardHeight + 4.2,
            x2: cardWidth - 1.5,
            y2: cardHeight + 4.2,
            "stroke-width": 0.7,
            class: "sf-reserve-step",
            opacity: 0.65,
          }),
          svgEl("line", {
            x1: 1.5,
            y1: cardHeight + 7.6,
            x2: cardWidth - 1.5,
            y2: cardHeight + 7.6,
            "stroke-width": 0.7,
            class: "sf-reserve-step",
            opacity: 0.5,
          }),
        ]);

        // Layer 1: 上半静止底片（新字符上半部）
        const staticTopGlyph = svgEl("g", { class: "sf-static-top-glyph" });
        const staticTopWrap = svgEl("g", { "clip-path": `url(#${topClipId})` }, [
          svgEl("rect", {
            x: 0,
            y: 0,
            width: cardWidth,
            height: topClipH.toFixed(2),
            rx: 1.6,
            "stroke-width": 0.7,
            class: "sf-card-top",
          }),
          svgEl("line", { x1: 1.5, y1: 0.8, x2: cardWidth - 1.5, y2: 0.8, "stroke-width": 0.65, stroke: "#ffffff", opacity: 0.14 }),
          staticTopGlyph,
        ]);

        // Layer 2: 下半静止底片（旧字符下半部 + 落片动态投影阴影）
        const staticBottomGlyph = svgEl("g", { class: "sf-static-bot-glyph" });
        const lowerShadowRect = svgEl("rect", {
          x: 0,
          y: botClipY.toFixed(2),
          width: cardWidth,
          height: topClipH.toFixed(2),
          rx: 1.6,
          fill: "#000000",
          opacity: 0,
        });
        const staticBottomWrap = svgEl("g", { class: "sf-static-bot-wrap" }, [
          svgEl("g", { "clip-path": `url(#${botClipId})` }, [
            svgEl("rect", {
              x: 0,
              y: botClipY.toFixed(2),
              width: cardWidth,
              height: topClipH.toFixed(2),
              rx: 1.6,
              "stroke-width": 0.7,
              class: "sf-card-bottom",
            }),
            staticBottomGlyph,
            lowerShadowRect,
          ]),
        ]);

        // Layer 3: 正在绕轴翻转的活动翻片
        const dynamicFlapBg = svgEl("rect", {
          x: 0,
          y: 0,
          width: cardWidth,
          height: topClipH.toFixed(2),
          rx: 1.6,
          "stroke-width": 0.7,
          class: "sf-card-top",
        });
        const dynamicFlapGlyph = svgEl("g", { class: "sf-dyn-flap-glyph" });
        const dynamicFlapShade = svgEl("rect", {
          x: 0,
          y: 0,
          width: cardWidth,
          height: topClipH.toFixed(2),
          rx: 1.6,
          fill: "#000000",
          opacity: 0,
        });
        const dynamicFlapClipWrap = svgEl("g", { "clip-path": `url(#${topClipId})` }, [
          dynamicFlapBg,
          dynamicFlapGlyph,
          dynamicFlapShade,
        ]);
        const dynamicFlapWrap = svgEl("g", { class: "sf-dyn-flap-wrap", style: "display:none" }, [
          dynamicFlapClipWrap,
        ]);

        // Layer 4: 接近 90° 水平姿态时的翻片物理侧边厚度条
        const edgeBar = svgEl("rect", {
          x: -0.3,
          y: (halfHeight - 1.25).toFixed(2),
          width: (cardWidth + 0.6).toFixed(2),
          height: 2.5,
          rx: 0.9,
          class: "sf-card-edge",
          opacity: 0,
        });

        // Layer 5: 纤细水平转轴铁丝（只穿过模块自身，不横跨词间空白）
        const axleWire = svgEl("line", {
          x1: -2.6,
          y1: halfHeight,
          x2: cardWidth + 2.6,
          y2: halfHeight,
          "stroke-width": 1.35,
          class: "sf-axle-wire",
        });

        // 左右竖框上的精致圆形香槟黄铜转轴铆珠（置于最前层，绝不遮挡字母）
        frontPinsLayer.append(
          svgEl("circle", { cx: leftBarX.toFixed(1), cy: axleY, r: 2.15, "stroke-width": 0.55, class: "sf-pivot-bead" }),
          svgEl("circle", { cx: rightBarX.toFixed(1), cy: axleY, r: 2.15, "stroke-width": 0.55, class: "sf-pivot-bead" }),
        );

        g.append(
          drumGroup,
          reserveBottom,
          staticTopWrap,
          staticBottomWrap,
          dynamicFlapWrap,
          edgeBar,
          axleWire,
        );
        modulesLayer.append(g);

        // Debug 单元标注
        const dbgAngleText = svgEl(
          "text",
          {
            x: slot.cx.toFixed(1),
            y: (topRailY - 5).toFixed(1),
            "text-anchor": "middle",
            fill: "#f59e0b",
            "font-family": "monospace",
            "font-size": 8,
          },
          ["✓"],
        );
        debugLayer.append(
          svgEl("rect", {
            x: (slot.x - 2.5).toFixed(1),
            y: topRailY,
            width: (cardWidth + 7.5).toFixed(1),
            height: railY - topRailY + 3.4,
            fill: "none",
            stroke: "#a855f7",
            "stroke-width": 0.65,
            "stroke-dasharray": "2 2",
            opacity: 0.6,
          }),
          svgEl("rect", {
            x: slot.x.toFixed(1),
            y: slot.y.toFixed(1),
            width: cardWidth,
            height: cardHeight,
            fill: "none",
            stroke: "#22c55e",
            "stroke-width": 0.85,
          }),
          svgEl("circle", {
            cx: (slot.x + drumCx).toFixed(1),
            cy: axleY,
            r: 2.0,
            fill: "#f59e0b",
          }),
          dbgAngleText,
        );

        return {
          slot,
          drumTicks,
          drumRx,
          staticTopGlyph,
          staticBottomWrap,
          staticBottomGlyph,
          lowerShadowRect,
          dynamicFlapWrap,
          dynamicFlapBg,
          dynamicFlapClipWrap,
          dynamicFlapGlyph,
          dynamicFlapShade,
          edgeBar,
          dbgAngleText,
          lastStaticTop: null,
          lastStaticBottom: null,
          lastFlapGlyph: null,
          lastFlapHalf: null,
        };
      });

      const dbgTelemetry = svgEl(
        "text",
        { x: 8, y: 13, fill: "#38bdf8", "font-family": "monospace", "font-size": 9.5 },
        ["DEBUG"],
      );
      debugLayer.append(dbgTelemetry);

      svg.append(
        shadowLayer,
        cageFrameLayer,
        modulesLayer,
        frontPinsLayer,
        debugLayer,
      );
      container.append(svg);

      let currentTheme: ThemeMode = "light";

      function applyGlyphColors(root: Element, p: SplitFlapPalette): void {
        root.querySelectorAll(".sf-glyph").forEach((n) => n.setAttribute("fill", p.glyphFill));
        root.querySelectorAll(".sf-glyph-accent").forEach((n) => n.setAttribute("fill", p.glyphAccent));
        root.querySelectorAll(".sf-glyph-accent-stroke").forEach((n) => n.setAttribute("stroke", p.glyphAccent));
      }

      function setTheme(theme: ThemeMode): void {
        currentTheme = theme;
        const p = PALETTES[theme];
        railStop0.setAttribute("stop-color", p.brassEnd);
        railStop1.setAttribute("stop-color", p.brassMid);
        railStop2.setAttribute("stop-color", p.brassEnd);
        railStop3.setAttribute("stop-color", p.brassMid);
        railStop4.setAttribute("stop-color", p.brassEnd);

        svg.querySelectorAll(".sf-card-top").forEach((n) => {
          n.setAttribute("fill", p.cardTop);
          n.setAttribute("stroke", p.cardBorder);
        });
        svg.querySelectorAll(".sf-card-bottom").forEach((n) => {
          n.setAttribute("fill", p.cardBottom);
          n.setAttribute("stroke", p.cardBorder);
        });
        svg.querySelectorAll(".sf-card-edge").forEach((n) => n.setAttribute("fill", p.cardEdge));
        svg.querySelectorAll(".sf-reserve-lip").forEach((n) => n.setAttribute("fill", p.reserveLip));
        svg.querySelectorAll(".sf-reserve-step").forEach((n) => n.setAttribute("stroke", p.reserveStep));
        svg.querySelectorAll(".sf-axle-wire").forEach((n) => n.setAttribute("stroke", p.axleWire));
        svg.querySelectorAll(".sf-brass-pin").forEach((n) => n.setAttribute("fill", p.brassPin));
        svg.querySelectorAll(".sf-brass-frame-stroke").forEach((n) => n.setAttribute("stroke", p.brassPin));
        svg.querySelectorAll(".sf-pivot-bead").forEach((n) => {
          n.setAttribute("fill", p.brassMid);
          n.setAttribute("stroke", p.brassDark);
        });
        svg.querySelectorAll(".sf-drum-body").forEach((n) => {
          n.setAttribute("fill", p.drumFill);
          n.setAttribute("stroke", p.drumRim);
        });
        svg.querySelectorAll(".sf-drum-tick").forEach((n) => n.setAttribute("stroke", p.drumTick));
        svg.querySelectorAll(".sf-ground-shadow").forEach((n) => n.setAttribute("fill", p.groundShadow));
        applyGlyphColors(svg, p);
      }

      function setDebug(enabled: boolean): void {
        debugLayer.style.display = enabled ? "" : "none";
      }

      let isStaticCompleteRendered = false;

      function render({ t, phase, reducedMotion }: RenderContext): void {
        const p = PALETTES[currentTheme];
        const activeSchedules: readonly ModuleSchedule[] =
          phase === "interaction" ? interactionPlan.schedules : entrancePlan.schedules;
        const planDur =
          phase === "interaction" ? interactionPlan.totalDuration : entrancePlan.totalDuration;
        const isSettled = reducedMotion || phase === "idle" || t >= planDur;

        if (isSettled && isStaticCompleteRendered) {
          if (debugLayer.style.display !== "none") {
            dbgTelemetry.textContent = `DEBUG · locked (${moduleRefs.length} modules) | RAF stopped`;
          }
          return;
        }

        let flippingCount = 0;

        for (let i = 0; i < moduleRefs.length; i++) {
          const ref = moduleRefs[i]!;
          const sched = activeSchedules[i]!;
          const pose = evaluateSplitFlapModule(sched, t, isSettled);

          if (ref.lastStaticTop !== pose.staticTopChar) {
            populateGlyphGroup(ref.staticTopGlyph, pose.staticTopChar);
            applyGlyphColors(ref.staticTopGlyph, p);
            ref.lastStaticTop = pose.staticTopChar;
          }

          if (ref.lastStaticBottom !== pose.staticBottomChar) {
            populateGlyphGroup(ref.staticBottomGlyph, pose.staticBottomChar);
            applyGlyphColors(ref.staticBottomGlyph, p);
            ref.lastStaticBottom = pose.staticBottomChar;
          }

          ref.staticBottomWrap.setAttribute(
            "transform",
            pose.settleBumpY > 0.01 ? `translate(0, ${pose.settleBumpY.toFixed(2)})` : "",
          );
          ref.lowerShadowRect.setAttribute("opacity", pose.lowerCastShadow.toFixed(3));

          // 同步推进侧面椭圆滚轮盘上的 4 条立体刻度线（直观体现轮盘转动）
          const radDrum = (pose.drumAngleDeg * Math.PI) / 180;
          const drumRy = halfHeight - 5.5;
          ref.drumTicks.forEach((tick, k) => {
            const a = radDrum + (k * Math.PI) / 2;
            const sinA = Math.sin(a);
            const cosA = Math.cos(a);
            const y = halfHeight + sinA * drumRy;
            setAttrs(tick, {
              y1: y.toFixed(1),
              y2: y.toFixed(1),
              opacity: (Math.max(0.08, cosA * 0.72)).toFixed(2),
            });
          });

          if (pose.isFlipping) {
            flippingCount += 1;
            ref.dynamicFlapWrap.style.display = "";

            if (ref.lastFlapHalf !== pose.flapHalf) {
              const isTop = pose.flapHalf === "top";
              ref.dynamicFlapClipWrap.setAttribute("clip-path", `url(#${isTop ? topClipId : botClipId})`);
              setAttrs(ref.dynamicFlapBg, {
                y: isTop ? 0 : botClipY.toFixed(2),
                class: isTop ? "sf-card-top" : "sf-card-bottom",
                fill: isTop ? p.cardTop : p.cardBottom,
                stroke: p.cardBorder,
              });
              ref.dynamicFlapShade.setAttribute("y", isTop ? "0" : botClipY.toFixed(2));
              ref.lastFlapHalf = pose.flapHalf;
            }

            if (ref.lastFlapGlyph !== pose.flapChar) {
              populateGlyphGroup(ref.dynamicFlapGlyph, pose.flapChar);
              applyGlyphColors(ref.dynamicFlapGlyph, p);
              ref.lastFlapGlyph = pose.flapChar;
            }

            const sy = Math.max(0.02, pose.scaleY);
            ref.dynamicFlapWrap.setAttribute(
              "transform",
              `translate(0, ${halfHeight}) scale(1, ${sy.toFixed(4)}) translate(0, ${-halfHeight})`,
            );
            ref.dynamicFlapShade.setAttribute("opacity", pose.flapShade.toFixed(3));
            ref.edgeBar.setAttribute("opacity", pose.edgeVisibility.toFixed(3));
          } else {
            ref.dynamicFlapWrap.style.display = "none";
            ref.edgeBar.setAttribute("opacity", "0");
          }

          if (debugLayer.style.display !== "none") {
            const deg = Math.round((pose.angleRad * 180) / Math.PI);
            ref.dbgAngleText.textContent = pose.isFlipping ? `${deg}°` : "✓";
          }
        }

        isStaticCompleteRendered = isSettled;

        if (debugLayer.style.display !== "none") {
          dbgTelemetry.textContent = isSettled
            ? `DEBUG · locked (${moduleRefs.length} modules) | RAF stopped`
            : `DEBUG · phase=${phase} t=${t.toFixed(2)}s/${planDur}s | flipping=${flippingCount}/${moduleRefs.length}`;
        }
      }

      return { svg, setTheme, setDebug, render };
    },
  });
}
