/**
 * 05 — Botanical Logo / 草木成字
 *
 * 严格遵循植物真实生长逻辑与一次入场停帧生命周期：
 * - 两颗独立种子依次破土、抽芽、编织 Media 与 Fetcher（中间由地下细根建立生命联系）
 * - 程序化变宽藤蔓轮廓、不对称带叶柄/中脉叶片与克制点缀小花，零字体直接描边
 * - 与 Handwriting 共享同一单次入场停帧策略：完成后保持完整字标并彻底停止 RAF 与冗余 DOM 更新
 */

import {
  clamp,
  easeInOutCubic,
  easeOutBack,
  easeOutCubic,
  lerp,
  setAttrs,
  smoothstep,
  svgEl,
} from "../../core/geometry";
import { createArtworkLifecycle } from "../../core/lifecycle";
import type { ArtworkInstance, RenderContext, ThemeMode } from "../../core/types";
import {
  botanicalGrowthEase,
  buildBotanicalLeafPaths,
  buildSmallBlossomPetals,
  buildTaperedVineRibbon,
} from "./math";
import {
  compileBotanicalModel,
  type CompiledBlossom,
  type CompiledBranch,
  type CompiledLeaf,
  type SeedSpec,
} from "./spec";

export { compileBotanicalModel } from "./spec";
export type { CompiledBotanicalModel, CompiledBranch, CompiledLeaf, CompiledBlossom } from "./spec";

interface BotanicalPalette {
  readonly mainStem: string;
  readonly mainStemEdge: string;
  readonly secondaryStem: string;
  readonly tendril: string;
  readonly root: string;
  readonly soilWisp: string;
  readonly relayRipple: string;
  readonly relayMote: string;
  readonly seedCoat: string;
  readonly seedHighlight: string;
  readonly seedStroke: string;
  readonly leafMature: string;
  readonly leafSage: string;
  readonly leafSprout: string;
  readonly leafMidrib: string;
  readonly leafStroke: string;
  readonly blossomPetal: string;
  readonly blossomStroke: string;
  readonly blossomCore: string;
  readonly budOuter: string;
}

const PALETTES: Record<ThemeMode, BotanicalPalette> = {
  light: {
    mainStem: "#1E4D36",
    mainStemEdge: "#143726",
    secondaryStem: "#2E6947",
    tendril: "#5E944D",
    root: "#8D6D52",
    soilWisp: "rgba(126, 94, 68, 0.34)",
    relayRipple: "rgba(104, 152, 86, 0.42)",
    relayMote: "#7DB060",
    seedCoat: "#7C583E",
    seedHighlight: "#B28C6D",
    seedStroke: "#4E3422",
    leafMature: "#2C6543",
    leafSage: "#4C8353",
    leafSprout: "#78AD58",
    leafMidrib: "#BFE0A8",
    leafStroke: "#1C442E",
    blossomPetal: "#FAF3DE",
    blossomStroke: "#C4B58D",
    blossomCore: "#E4B54E",
    budOuter: "#5F984D",
  },
  dark: {
    mainStem: "#76BA8E",
    mainStemEdge: "#447C5B",
    secondaryStem: "#8EC997",
    tendril: "#B4DC8F",
    root: "#AA8769",
    soilWisp: "rgba(176, 142, 112, 0.34)",
    relayRipple: "rgba(164, 214, 146, 0.45)",
    relayMote: "#BDE29A",
    seedCoat: "#B68E6E",
    seedHighlight: "#DEC0A4",
    seedStroke: "#6B4E38",
    leafMature: "#65AE80",
    leafSage: "#88C790",
    leafSprout: "#B3DF90",
    leafMidrib: "#E2F6D1",
    leafStroke: "#3B6E50",
    blossomPetal: "#FFF9E8",
    blossomStroke: "#CBBCA0",
    blossomCore: "#F5CA68",
    budOuter: "#9BD17C",
  },
};

interface SeedDomNode {
  readonly spec: SeedSpec;
  readonly group: SVGGElement;
  readonly soilArc: SVGPathElement;
  readonly shellLeft: SVGPathElement;
  readonly shellRight: SVGPathElement;
  readonly sproutGlow: SVGCircleElement;
}

interface BranchDomNode {
  readonly spec: CompiledBranch;
  readonly ribbon: SVGPathElement;
  readonly debugTip: SVGCircleElement;
  renderedFull: boolean;
  lastProgress: number;
}

interface LeafDomNode {
  readonly spec: CompiledLeaf;
  readonly anchorGroup: SVGGElement;
  readonly animGroup: SVGGElement;
  settledFull: boolean;
}

interface BlossomDomNode {
  readonly spec: CompiledBlossom;
  readonly anchorGroup: SVGGElement;
  readonly animGroup: SVGGElement;
  settledFull: boolean;
}

function createSeedDom(spec: SeedSpec): SeedDomNode {
  const { x, y } = spec.pos;
  const group = svgEl("g", {
    class: `bot-seed bot-${spec.id}`,
    transform: `translate(${x.toFixed(1)}, ${y.toFixed(1)})`,
  });

  // 极简艺术化浅土痕（不画厚重土块或土壤剖面）
  const soilArc = svgEl("path", {
    d: "M -13 2.5 Q -5 -0.4 0 0.8 Q 6 2.0 13 1.2",
    fill: "none",
    "stroke-width": 1.6,
    "stroke-linecap": "round",
    class: "b-soil-wisp",
    opacity: 0,
  });

  const sproutGlow = svgEl("circle", {
    cx: 0,
    cy: -2,
    r: 2.2,
    class: "b-tendril-fill",
    opacity: 0,
  });

  // 裂开时的左右两片种皮
  const shellLeft = svgEl("path", {
    d: "M 0 -5.4 C -4.6 -4.0 -5.8 0.8 -3.4 4.2 C -1.8 5.4 -0.4 5.2 0 4.6 Z",
    "stroke-width": 0.9,
    "stroke-linejoin": "round",
    class: "b-seed-coat",
  });
  const shellRight = svgEl("path", {
    d: "M 0 -5.4 C 4.6 -4.0 5.8 0.8 3.4 4.2 C 1.8 5.4 0.4 5.2 0 4.6 Z",
    "stroke-width": 0.9,
    "stroke-linejoin": "round",
    class: "b-seed-coat",
  });

  group.append(soilArc, sproutGlow, shellLeft, shellRight);
  return { spec, group, soilArc, shellLeft, shellRight, sproutGlow };
}

function createLeafDom(spec: CompiledLeaf): LeafDomNode {
  const paths = buildBotanicalLeafPaths(spec.length, spec.width, spec.asymmetry);
  const anchorGroup = svgEl("g", {
    class: `bot-leaf bot-${spec.id}`,
    transform: `translate(${spec.anchorPoint.x.toFixed(2)}, ${spec.anchorPoint.y.toFixed(2)}) rotate(${spec.baseAngleDeg.toFixed(1)})`,
  });

  const toneClass =
    spec.tone === "mature"
      ? "b-leaf-mature"
      : spec.tone === "sage"
        ? "b-leaf-sage"
        : "b-leaf-sprout";

  const animGroup = svgEl("g", { class: "bot-leaf-anim", opacity: 0 }, [
    svgEl("path", {
      d: paths.petioleD,
      fill: "none",
      "stroke-width": 1.25,
      "stroke-linecap": "round",
      class: "b-secondary-stroke",
    }),
    svgEl("path", {
      d: paths.bladeD,
      "stroke-width": 0.65,
      "stroke-linejoin": "round",
      class: toneClass,
    }),
    svgEl("path", {
      d: paths.midribD,
      fill: "none",
      "stroke-width": 0.72,
      "stroke-linecap": "round",
      opacity: 0.78,
      class: "b-leaf-midrib",
    }),
  ]);

  anchorGroup.append(animGroup);
  return { spec, anchorGroup, animGroup, settledFull: false };
}

function createBlossomDom(spec: CompiledBlossom): BlossomDomNode {
  const anchorGroup = svgEl("g", {
    class: `bot-blossom bot-${spec.id}`,
    transform: `translate(${spec.anchorPoint.x.toFixed(2)}, ${spec.anchorPoint.y.toFixed(2)})`,
  });

  const animGroup = svgEl("g", { class: "bot-blossom-anim", opacity: 0 });

  if (spec.isBud) {
    // 字母 i 顶部的圆润植物花苞点（高辨识度，清晰构成 i 的圆点）
    animGroup.append(
      svgEl("circle", { cx: 0, cy: 0, r: spec.radius.toFixed(2), "stroke-width": 0.85, class: "b-bud-outer" }),
      svgEl("path", {
        d: `M ${(-spec.radius * 0.55).toFixed(2)} ${(spec.radius * 0.1).toFixed(2)} Q 0 ${(-spec.radius * 0.95).toFixed(2)} ${(spec.radius * 0.55).toFixed(2)} ${(spec.radius * 0.1).toFixed(2)} Q 0 ${(spec.radius * 0.55).toFixed(2)} ${(-spec.radius * 0.55).toFixed(2)} ${(spec.radius * 0.1).toFixed(2)} Z`,
        class: "b-blossom-petal",
      }),
      svgEl("circle", { cx: 0, cy: 0.2, r: (spec.radius * 0.34).toFixed(2), class: "b-blossom-core" }),
    );
  } else {
    const petalPaths = buildSmallBlossomPetals(spec.radius, spec.petals);
    for (const d of petalPaths) {
      animGroup.append(
        svgEl("path", {
          d,
          "stroke-width": 0.65,
          "stroke-linejoin": "round",
          class: "b-blossom-petal",
        }),
      );
    }
    animGroup.append(
      svgEl("circle", { cx: 0, cy: 0, r: (spec.radius * 0.34).toFixed(2), class: "b-blossom-core" }),
    );
  }

  anchorGroup.append(animGroup);
  return { spec, anchorGroup, animGroup, settledFull: false };
}

export function createBotanicalLogoArtwork(): ArtworkInstance {
  const sharedModel = compileBotanicalModel();

  return createArtworkLifecycle({
    id: "botanical-logo",
    title: "Botanical Logo",
    subtitle: "草木成字",
    description:
      "两颗种子先后破土抽芽，主藤、侧枝、卷须与叶片自然交织生长为 Media Fetcher，完成后静止停帧。",
    policy: {
      idleMode: "static-after-entrance",
      defaultLoop: false,
      resumePolicy: "continue",
    },
    entranceDuration: sharedModel.totalDuration,
    interactionDuration: sharedModel.totalDuration,
    interactionTriggersEntrance: true,
    loopReplaysEntrance: true,
    loopPause: 2.6,

    build(container, { brand }) {
      const vbW = brand.viewBox.width || 600;
      const vbH = brand.viewBox.height || 200;
      const isDefaultBrand = brand.name.trim().toLowerCase() === "media fetcher";
      const model = sharedModel;

      const svg = svgEl("svg", {
        viewBox: `0 0 ${vbW} ${vbH}`,
        width: vbW,
        height: vbH,
        xmlns: "http://www.w3.org/2000/svg",
      });

      // 自定义品牌名回退层（不削弱默认 Media Fetcher 特化表现，仅确保品牌名输入框测试可正常展示）
      if (!isDefaultBrand) {
        const fontSize = Math.min(72, Math.max(44, Math.floor(460 / Math.max(brand.name.length * 0.56, 1))));
        const fallbackGroup = svgEl("g", { class: "bot-fallback" }, [
          svgEl(
            "text",
            {
              x: vbW / 2,
              y: 126,
              "text-anchor": "middle",
              "font-family": brand.displayFont,
              "font-size": fontSize,
              "font-weight": "600",
              "font-style": "italic",
              class: "b-main-stem",
            },
            [brand.name],
          ),
          svgEl("path", {
            d: "M 130 144 Q 300 156 470 142",
            fill: "none",
            "stroke-width": 2.4,
            "stroke-linecap": "round",
            class: "b-secondary-stroke",
          }),
        ]);
        const debugFallback = svgEl("g", { class: "debug-layer", style: "display:none" }, [
          svgEl("rect", {
            x: 1,
            y: 1,
            width: vbW - 2,
            height: vbH - 2,
            fill: "none",
            stroke: "#38bdf8",
            "stroke-width": 1,
            "stroke-dasharray": "4 4",
          }),
        ]);
        svg.append(fallbackGroup, debugFallback);
        container.append(svg);

        return {
          svg,
          setTheme(theme: ThemeMode) {
            const p = PALETTES[theme];
            svg.querySelectorAll(".b-main-stem").forEach((n) => n.setAttribute("fill", p.mainStem));
            svg.querySelectorAll(".b-secondary-stroke").forEach((n) => n.setAttribute("stroke", p.secondaryStem));
          },
          setDebug(enabled: boolean) {
            debugFallback.style.display = enabled ? "" : "none";
          },
          render({ t, phase, reducedMotion }: RenderContext) {
            const op = reducedMotion || phase === "idle" ? 1 : smoothstep(0, 0.85, t);
            fallbackGroup.setAttribute("opacity", op.toFixed(3));
          },
        };
      }

      // ==================== 默认 Media Fetcher 专属植物图层 ====================
      const rootLayer = svgEl("g", { class: "bot-roots-layer" });
      const relayLayer = svgEl("g", { class: "bot-relay-layer" });
      const secondaryLayer = svgEl("g", { class: "bot-secondary-layer" });
      const mainLayer = svgEl("g", { class: "bot-main-layer" });
      const tendrilLayer = svgEl("g", { class: "bot-tendril-layer" });
      const leafLayer = svgEl("g", { class: "bot-leaf-layer" });
      const seedLayer = svgEl("g", { class: "bot-seed-layer" });
      const blossomLayer = svgEl("g", { class: "bot-blossom-layer" });
      const debugLayer = svgEl("g", { class: "debug-layer", style: "display:none" });

      // 瞬时自然接力层（Media 成形后的一缕轻盈生命波动与微尘，唤醒 Seed 2 后彻底消散，不留硬连线）
      const relayWaveArc = svgEl("path", {
        d: "",
        fill: "none",
        "stroke-width": 1.6,
        "stroke-linecap": "round",
        class: "b-relay-ripple",
        opacity: 0,
      });
      const relayWakeRing1 = svgEl("ellipse", {
        cx: model.relay.to.x.toFixed(1),
        cy: (model.relay.to.y + 1.5).toFixed(1),
        rx: 4,
        ry: 1.5,
        fill: "none",
        "stroke-width": 1.25,
        class: "b-relay-ripple",
        opacity: 0,
      });
      const relayWakeRing2 = svgEl("ellipse", {
        cx: model.relay.to.x.toFixed(1),
        cy: (model.relay.to.y + 1.5).toFixed(1),
        rx: 4,
        ry: 1.5,
        fill: "none",
        "stroke-width": 0.9,
        class: "b-relay-ripple",
        opacity: 0,
      });
      const relayMotes = [
        svgEl("circle", { r: 1.75, class: "b-relay-mote", opacity: 0 }),
        svgEl("circle", { r: 1.35, class: "b-relay-mote", opacity: 0 }),
        svgEl("circle", { r: 1.15, class: "b-relay-mote", opacity: 0 }),
      ] as const;
      relayLayer.append(relayWaveArc, relayWakeRing1, relayWakeRing2, ...relayMotes);

      // Debug 底层参考线：安全边界、双词边界与基线/x-height/字高参考线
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
        // 字形参考水平线（cap = 56, x-height = 89, baseline = 136, soil = 154）
        svgEl("line", { x1: 30, y1: 56, x2: 572, y2: 56, stroke: "#94a3b8", "stroke-width": 0.75, "stroke-dasharray": "3 4", opacity: 0.65 }),
        svgEl("line", { x1: 30, y1: 89, x2: 572, y2: 89, stroke: "#94a3b8", "stroke-width": 0.75, "stroke-dasharray": "3 4", opacity: 0.65 }),
        svgEl("line", { x1: 30, y1: 136, x2: 572, y2: 136, stroke: "#ef4444", "stroke-width": 0.9, opacity: 0.65 }),
        svgEl("line", { x1: 30, y1: 154, x2: 572, y2: 154, stroke: "#b45309", "stroke-width": 0.8, "stroke-dasharray": "2 4", opacity: 0.55 }),
        // 两个单词的边界框（Media 与 Fetcher）
        svgEl("rect", {
          x: model.wordBoxes.media.x,
          y: model.wordBoxes.media.y,
          width: model.wordBoxes.media.width,
          height: model.wordBoxes.media.height,
          fill: "none",
          stroke: "#22c55e",
          "stroke-width": 0.9,
          "stroke-dasharray": "4 3",
          opacity: 0.7,
        }),
        svgEl("rect", {
          x: model.wordBoxes.fetcher.x,
          y: model.wordBoxes.fetcher.y,
          width: model.wordBoxes.fetcher.width,
          height: model.wordBoxes.fetcher.height,
          fill: "none",
          stroke: "#a855f7",
          "stroke-width": 0.9,
          "stroke-dasharray": "4 3",
          opacity: 0.7,
        }),
      );

      const seedNodes: SeedDomNode[] = model.seeds.map((s) => {
        const node = createSeedDom(s);
        seedLayer.append(node.group);
        // Debug 种子萌发十字定位标
        debugLayer.append(
          svgEl("line", { x1: s.pos.x - 8, y1: s.pos.y, x2: s.pos.x + 8, y2: s.pos.y, stroke: "#f97316", "stroke-width": 1.1 }),
          svgEl("line", { x1: s.pos.x, y1: s.pos.y - 8, x2: s.pos.x, y2: s.pos.y + 8, stroke: "#f97316", "stroke-width": 1.1 }),
          svgEl("circle", { cx: s.pos.x, cy: s.pos.y, r: 5.2, fill: "none", stroke: "#f97316", "stroke-width": 1.0 }),
          svgEl(
            "text",
            { x: s.pos.x + 7, y: s.pos.y + 13, fill: "#f97316", "font-family": "monospace", "font-size": 8.5 },
            [s.id === "seed-1" ? "S1" : "S2"],
          ),
        );
        return node;
      });

      const branchNodes: BranchDomNode[] = model.branches.map((b) => {
        const roleClass =
          b.role === "root"
            ? "b-root"
            : b.role === "main"
              ? "b-main-stem"
              : b.role === "secondary"
                ? "b-secondary-stem"
                : "b-tendril-fill";

        const ribbon = svgEl("path", {
          d: "",
          class: roleClass,
          "stroke-width": b.role === "main" ? 0.45 : 0,
          "stroke-linejoin": "round",
        });

        if (b.role === "root") rootLayer.append(ribbon);
        else if (b.role === "secondary") secondaryLayer.append(ribbon);
        else if (b.role === "main") mainLayer.append(ribbon);
        else tendrilLayer.append(ribbon);

        // Debug：中心路径（主藤青色、分枝紫色、根须褐色）与父子连接点
        const dbgStroke =
          b.role === "main" ? "#06b6d4" : b.role === "root" ? "#d97706" : "#a855f7";
        debugLayer.append(
          svgEl("path", {
            d: b.path.centerlineD,
            fill: "none",
            stroke: dbgStroke,
            "stroke-width": b.role === "main" ? 1.15 : 0.85,
            opacity: 0.8,
          }),
        );
        if (b.parentAnchorPoint) {
          debugLayer.append(
            svgEl("circle", {
              cx: b.parentAnchorPoint.x.toFixed(1),
              cy: b.parentAnchorPoint.y.toFixed(1),
              r: 2.3,
              fill: "#f59e0b",
            }),
          );
        }

        const debugTip = svgEl("circle", { r: 2.8, fill: "#ec4899", opacity: 0 });
        debugLayer.append(debugTip);

        return { spec: b, ribbon, debugTip, renderedFull: false, lastProgress: -1 };
      });

      const leafNodes: LeafDomNode[] = model.leaves.map((l) => {
        const node = createLeafDom(l);
        leafLayer.append(node.anchorGroup);
        debugLayer.append(
          svgEl("circle", {
            cx: l.anchorPoint.x.toFixed(1),
            cy: l.anchorPoint.y.toFixed(1),
            r: 1.9,
            fill: "#22c55e",
          }),
        );
        return node;
      });

      const blossomNodes: BlossomDomNode[] = model.blossoms.map((bl) => {
        const node = createBlossomDom(bl);
        blossomLayer.append(node.anchorGroup);
        debugLayer.append(
          svgEl("circle", {
            cx: bl.anchorPoint.x.toFixed(1),
            cy: bl.anchorPoint.y.toFixed(1),
            r: 2.5,
            fill: "none",
            stroke: "#eab308",
            "stroke-width": 1.1,
          }),
        );
        return node;
      });

      const dbgTelemetry = svgEl(
        "text",
        { x: 8, y: 13, fill: "#38bdf8", "font-family": "monospace", "font-size": 9.5 },
        ["DEBUG"],
      );
      // Debug 模式下标注双词之间的非实体节奏接力弧线（正常模式绝不显示）
      debugLayer.append(
        svgEl("path", {
          d: `M ${model.relay.from.x} ${model.relay.from.y} Q ${((model.relay.from.x + model.relay.to.x) / 2).toFixed(1)} ${(model.relay.from.y + 10).toFixed(1)} ${model.relay.to.x} ${model.relay.to.y}`,
          fill: "none",
          stroke: "#f59e0b",
          "stroke-width": 0.9,
          "stroke-dasharray": "4 4",
          opacity: 0.55,
        }),
        dbgTelemetry,
      );

      // 层次清晰组装：局部根须 -> 瞬时生命接力波 -> 侧枝 -> 主藤 -> 卷须 -> 叶片 -> 种皮 -> 花苞 -> Debug
      svg.append(
        rootLayer,
        relayLayer,
        secondaryLayer,
        mainLayer,
        tendrilLayer,
        leafLayer,
        seedLayer,
        blossomLayer,
        debugLayer,
      );
      container.append(svg);

      // 预计算完整状态下的变宽藤蔓路径，兼顾完成态零计算与重播流畅度
      const fullRibbonCache = new Map<string, string>();
      for (const b of model.branches) {
        fullRibbonCache.set(
          b.id,
          buildTaperedVineRibbon(b.path, 1, b.startWidth, b.endWidth, { tipTaper: b.tipTaper }),
        );
      }

      function setTheme(theme: ThemeMode): void {
        const p = PALETTES[theme];
        svg.querySelectorAll(".b-main-stem").forEach((n) => {
          n.setAttribute("fill", p.mainStem);
          n.setAttribute("stroke", p.mainStemEdge);
        });
        svg.querySelectorAll(".b-secondary-stem").forEach((n) => n.setAttribute("fill", p.secondaryStem));
        svg.querySelectorAll(".b-secondary-stroke").forEach((n) => n.setAttribute("stroke", p.secondaryStem));
        svg.querySelectorAll(".b-tendril-fill").forEach((n) => n.setAttribute("fill", p.tendril));
        svg.querySelectorAll(".b-root").forEach((n) => n.setAttribute("fill", p.root));
        svg.querySelectorAll(".b-soil-wisp").forEach((n) => n.setAttribute("stroke", p.soilWisp));
        svg.querySelectorAll(".b-relay-ripple").forEach((n) => n.setAttribute("stroke", p.relayRipple));
        svg.querySelectorAll(".b-relay-mote").forEach((n) => n.setAttribute("fill", p.relayMote));
        svg.querySelectorAll(".b-seed-coat").forEach((n) => {
          n.setAttribute("fill", p.seedCoat);
          n.setAttribute("stroke", p.seedStroke);
        });
        svg.querySelectorAll(".b-leaf-mature").forEach((n) => {
          n.setAttribute("fill", p.leafMature);
          n.setAttribute("stroke", p.leafStroke);
        });
        svg.querySelectorAll(".b-leaf-sage").forEach((n) => {
          n.setAttribute("fill", p.leafSage);
          n.setAttribute("stroke", p.leafStroke);
        });
        svg.querySelectorAll(".b-leaf-sprout").forEach((n) => {
          n.setAttribute("fill", p.leafSprout);
          n.setAttribute("stroke", p.leafStroke);
        });
        svg.querySelectorAll(".b-leaf-midrib").forEach((n) => n.setAttribute("stroke", p.leafMidrib));
        svg.querySelectorAll(".b-blossom-petal").forEach((n) => {
          n.setAttribute("fill", p.blossomPetal);
          n.setAttribute("stroke", p.blossomStroke);
        });
        svg.querySelectorAll(".b-blossom-core").forEach((n) => n.setAttribute("fill", p.blossomCore));
        svg.querySelectorAll(".b-bud-outer").forEach((n) => {
          n.setAttribute("fill", p.budOuter);
          n.setAttribute("stroke", p.leafStroke);
        });
      }

      function setDebug(enabled: boolean): void {
        debugLayer.style.display = enabled ? "" : "none";
      }

      function renderSeedState(node: SeedDomNode, t: number, forceComplete: boolean): void {
        const s = node.spec;
        if (forceComplete) {
          node.soilArc.setAttribute("opacity", "0.78");
          node.sproutGlow.setAttribute("opacity", "0");
          node.shellLeft.setAttribute("opacity", "0.86");
          node.shellRight.setAttribute("opacity", "0.86");
          node.shellLeft.setAttribute("transform", "translate(-2.4, 1.2) rotate(-30)");
          node.shellRight.setAttribute("transform", "translate(2.4, 1.2) rotate(30)");
          return;
        }

        const localT = t - s.startTime;
        if (localT <= 0) {
          node.soilArc.setAttribute("opacity", "0");
          node.sproutGlow.setAttribute("opacity", "0");
          node.shellLeft.setAttribute("opacity", "0");
          node.shellRight.setAttribute("opacity", "0");
          return;
        }

        const appear = easeOutCubic(clamp(localT / 0.22, 0, 1));
        // 萌发前的轻微蓄力膨胀感
        const swell = localT < 0.34 ? 1 + Math.sin((localT / 0.34) * Math.PI) * 0.16 : 1;
        const crack = easeOutCubic(clamp((localT - 0.18) / (s.crackDuration - 0.16), 0, 1));
        const splitX = lerp(0, 2.4, crack);
        const splitY = lerp(0, 1.2, crack);
        const splitRot = lerp(0, 30, crack);

        node.soilArc.setAttribute("opacity", (appear * 0.78).toFixed(3));
        node.shellLeft.setAttribute("opacity", (appear * 0.88).toFixed(3));
        node.shellRight.setAttribute("opacity", (appear * 0.88).toFixed(3));
        node.shellLeft.setAttribute(
          "transform",
          `translate(${(-splitX).toFixed(2)}, ${splitY.toFixed(2)}) rotate(${(-splitRot).toFixed(1)}) scale(${swell.toFixed(3)})`,
        );
        node.shellRight.setAttribute(
          "transform",
          `translate(${splitX.toFixed(2)}, ${splitY.toFixed(2)}) rotate(${splitRot.toFixed(1)}) scale(${swell.toFixed(3)})`,
        );

        const glowOp = Math.sin(clamp((localT - 0.16) / 0.36, 0, 1) * Math.PI) * 0.85;
        node.sproutGlow.setAttribute("opacity", glowOp.toFixed(3));
      }

      function renderRelayPulse(t: number, forceOff: boolean): void {
        const { from, to, startTime, duration } = model.relay;
        const wakeStart = startTime + duration * 0.72;
        const wakeDur = 0.62;

        if (forceOff || t <= startTime || t >= wakeStart + wakeDur) {
          relayWaveArc.setAttribute("opacity", "0");
          relayWakeRing1.setAttribute("opacity", "0");
          relayWakeRing2.setAttribute("opacity", "0");
          for (const m of relayMotes) m.setAttribute("opacity", "0");
          return;
        }

        // 1. 短促轻盈的地面微光波纹（仅约 34px 宽，随进度从 Seed 1 滑向 Seed 2 并自然淡出，绝不成整条横线）
        const waveU = clamp((t - startTime) / duration, 0, 1);
        if (waveU > 0 && waveU < 1) {
          const eased = easeInOutCubic(waveU);
          const cx = lerp(from.x + 14, to.x - 10, eased);
          const halfSpan = 16 * Math.sin(waveU * Math.PI);
          const yBase = from.y + 1.4;
          const crest = 2.6 * Math.sin(waveU * Math.PI);
          relayWaveArc.setAttribute(
            "d",
            `M ${(cx - halfSpan).toFixed(1)} ${yBase.toFixed(1)} Q ${cx.toFixed(1)} ${(yBase - crest).toFixed(1)} ${(cx + halfSpan).toFixed(1)} ${yBase.toFixed(1)}`,
          );
          relayWaveArc.setAttribute("opacity", (Math.sin(waveU * Math.PI) * 0.82).toFixed(3));
        } else {
          relayWaveArc.setAttribute("opacity", "0");
        }

        // 2. 三粒极轻微的自然生命微尘，自 Media 尾端随轻风飘落唤醒 Seed 2
        const moteDelays = [0.02, 0.14, 0.24] as const;
        const moteLifts = [15, 22, 11] as const;
        relayMotes.forEach((mote, i) => {
          const mu = clamp((t - (startTime + (moteDelays[i] ?? 0))) / (duration * 0.85), 0, 1);
          if (mu <= 0 || mu >= 1) {
            mote.setAttribute("opacity", "0");
            return;
          }
          const e = easeInOutCubic(mu);
          const mx = lerp(236 + i * 12, to.x + (i - 1) * 4, e);
          const my = lerp(142 + i * 3, to.y - 3, e) - Math.sin(mu * Math.PI) * (moteLifts[i] ?? 14);
          setAttrs(mote, {
            cx: mx.toFixed(1),
            cy: my.toFixed(1),
            opacity: (Math.sin(mu * Math.PI) * 0.72).toFixed(3),
          });
        });

        // 3. 抵达 Seed 2 时的柔和地面唤醒涟漪（一闪即逝）
        const w1 = clamp((t - wakeStart) / wakeDur, 0, 1);
        if (w1 > 0 && w1 < 1) {
          const e1 = easeOutCubic(w1);
          setAttrs(relayWakeRing1, {
            rx: lerp(4, 20, e1).toFixed(1),
            ry: lerp(1.4, 5.4, e1).toFixed(1),
            opacity: ((1 - w1) * Math.sin(Math.min(1, w1 * 3) * Math.PI * 0.5) * 0.75).toFixed(3),
          });
        } else {
          relayWakeRing1.setAttribute("opacity", "0");
        }

        const w2 = clamp((t - (wakeStart + 0.14)) / (wakeDur * 0.9), 0, 1);
        if (w2 > 0 && w2 < 1) {
          const e2 = easeOutCubic(w2);
          setAttrs(relayWakeRing2, {
            rx: lerp(3, 14, e2).toFixed(1),
            ry: lerp(1.1, 3.8, e2).toFixed(1),
            opacity: ((1 - w2) * 0.52).toFixed(3),
          });
        } else {
          relayWakeRing2.setAttribute("opacity", "0");
        }
      }

      let isStaticCompleteRendered = false;

      function render({ t, phase, reducedMotion }: RenderContext): void {
        const isComplete =
          reducedMotion || phase === "idle" || (phase === "entrance" && t >= model.totalDuration - 0.02);

        if (isComplete) {
          if (!isStaticCompleteRendered) {
            for (const sn of seedNodes) renderSeedState(sn, model.totalDuration, true);
            renderRelayPulse(model.totalDuration, true);
            for (const bn of branchNodes) {
              if (!bn.renderedFull) {
                bn.ribbon.setAttribute("d", fullRibbonCache.get(bn.spec.id) ?? "");
                bn.renderedFull = true;
                bn.lastProgress = 1;
              }
              bn.debugTip.setAttribute("opacity", "0");
            }
            for (const ln of leafNodes) {
              if (!ln.settledFull) {
                ln.animGroup.setAttribute("opacity", "1");
                ln.animGroup.setAttribute("transform", "scale(1, 1) rotate(0)");
                ln.settledFull = true;
              }
            }
            for (const bl of blossomNodes) {
              if (!bl.settledFull) {
                bl.animGroup.setAttribute("opacity", "1");
                bl.animGroup.setAttribute("transform", "scale(1) rotate(0)");
                bl.settledFull = true;
              }
            }
            isStaticCompleteRendered = true;
          }
          if (debugLayer.style.display !== "none") {
            dbgTelemetry.textContent = `DEBUG · complete | branches=${branchNodes.length} leaves=${leafNodes.length} blossoms=${blossomNodes.length} | RAF stopped`;
          }
          return;
        }

        isStaticCompleteRendered = false;

        // 1. 更新两颗种子状态与瞬时生命接力波动
        for (const sn of seedNodes) {
          renderSeedState(sn, t, false);
        }
        renderRelayPulse(t, false);

        // 2. 更新所有枝条（已长满枝条直接复用缓存，零冗余几何重建）
        let activeGrowingCount = 0;
        for (const bn of branchNodes) {
          const { spec } = bn;
          if (t <= spec.startTime) {
            if (bn.lastProgress !== 0) {
              bn.ribbon.setAttribute("d", "");
              bn.renderedFull = false;
              bn.lastProgress = 0;
            }
            bn.debugTip.setAttribute("opacity", "0");
            continue;
          }

          if (t >= spec.endTime) {
            if (!bn.renderedFull) {
              bn.ribbon.setAttribute("d", fullRibbonCache.get(spec.id) ?? "");
              bn.renderedFull = true;
              bn.lastProgress = 1;
            }
            bn.debugTip.setAttribute("opacity", "0");
            continue;
          }

          activeGrowingCount += 1;
          const rawU = clamp((t - spec.startTime) / Math.max(0.01, spec.duration), 0, 1);
          const progress = botanicalGrowthEase(rawU);
          bn.renderedFull = false;
          bn.lastProgress = progress;
          bn.ribbon.setAttribute(
            "d",
            buildTaperedVineRibbon(spec.path, progress, spec.startWidth, spec.endWidth, {
              tipTaper: spec.tipTaper,
            }),
          );

          if (debugLayer.style.display !== "none") {
            const tip = spec.path.sampleAt(progress);
            setAttrs(bn.debugTip, {
              cx: tip.x.toFixed(1),
              cy: tip.y.toFixed(1),
              opacity: "0.95",
            });
          }
        }

        // 3. 更新叶片舒展（从闭合幼芽柔和展开，并带轻微自然回弹）
        let visibleLeaves = 0;
        for (const ln of leafNodes) {
          const { spec } = ln;
          if (t <= spec.startTime) {
            ln.animGroup.setAttribute("opacity", "0");
            ln.settledFull = false;
            continue;
          }
          visibleLeaves += 1;
          const rawU = clamp((t - spec.startTime) / Math.max(0.01, spec.duration), 0, 1);
          if (rawU >= 1) {
            if (!ln.settledFull) {
              ln.animGroup.setAttribute("opacity", "1");
              ln.animGroup.setAttribute("transform", "scale(1, 1) rotate(0)");
              ln.settledFull = true;
            }
            continue;
          }
          ln.settledFull = false;
          const sx = clamp(easeOutBack(rawU, 1.1), 0.05, 1.06);
          const sy = clamp(easeOutCubic(clamp((rawU - 0.12) / 0.88, 0, 1)), 0.16, 1.0);
          const unfurlRot = lerp(spec.asymmetry >= 0 ? -24 : 24, 0, easeOutCubic(rawU));
          const op = smoothstep(0, 0.25, rawU);
          ln.animGroup.setAttribute("opacity", op.toFixed(3));
          ln.animGroup.setAttribute(
            "transform",
            `scale(${sx.toFixed(3)}, ${sy.toFixed(3)}) rotate(${unfurlRot.toFixed(1)})`,
          );
        }

        // 4. 更新花苞与小花绽放
        for (const bl of blossomNodes) {
          const { spec } = bl;
          if (t <= spec.startTime) {
            bl.animGroup.setAttribute("opacity", "0");
            bl.settledFull = false;
            continue;
          }
          const rawU = clamp((t - spec.startTime) / Math.max(0.01, spec.duration), 0, 1);
          if (rawU >= 1) {
            if (!bl.settledFull) {
              bl.animGroup.setAttribute("opacity", "1");
              bl.animGroup.setAttribute("transform", "scale(1) rotate(0)");
              bl.settledFull = true;
            }
            continue;
          }
          bl.settledFull = false;
          const sc = clamp(easeOutBack(rawU, 1.25), 0.08, 1.08);
          const rot = lerp(-28, 0, easeOutCubic(rawU));
          const op = smoothstep(0, 0.28, rawU);
          bl.animGroup.setAttribute("opacity", op.toFixed(3));
          bl.animGroup.setAttribute("transform", `scale(${sc.toFixed(3)}) rotate(${rot.toFixed(1)})`);
        }

        if (debugLayer.style.display !== "none") {
          const stageTag =
            t < 0.6
              ? "P1:Germination"
              : t < 1.1
                ? "P2:Sprouting"
                : t < 3.4
                  ? "P3:Weaving Media"
                  : t < 4.1
                    ? "P4:Second Germination"
                    : t < model.totalDuration - 0.55
                      ? "P5:Weaving Fetcher"
                      : "P6:Settling";
          dbgTelemetry.textContent = `DEBUG · t=${t.toFixed(2)}s/${model.totalDuration}s ${stageTag} | growing=${activeGrowingCount} leaves=${visibleLeaves}/${leafNodes.length}`;
        }
      }

      return { svg, setTheme, setDebug, render };
    },
  });
}
