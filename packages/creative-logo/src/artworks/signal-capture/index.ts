/**
 * 07 — Signal Capture / 声波捕获
 *
 * 让自由流动的声波与数字信号线束通过实际采样、分解、折返与逐点形变，直接构造成 MEDIA FETCHER：
 * - 零普通字体遮罩拼凑：全部 12 个字母均由 3 股交织信号线束（主信号干线 + 双相位辅助声波线）编织而成
 * - 入场 4 阶段（4.2s）：Phase 1 自由声波输入 -> Phase 2 采样与分流 -> Phase 3 Media/Fetcher 逐字母波形折叠形变 -> Phase 4 信号锁定静止
 * - 点击交互（2.0s）：与重播区分，从左侧射入一束穿行脉冲，掠过各字母引发线束分离、弯曲扰动与采样点跳动后重新锁定停帧
 * - 复用 static-after-entrance 生命周期：完成后彻底停止 RAF 与冗余 DOM 更新
 */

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
import type { ArtworkInstance, Point2D, RenderContext, ThemeMode } from "../../core/types";
import {
  buildSignalStrandPoints,
  buildSignalWordmarkSkeleton,
  pointsToSvgPath,
  type SignalStrokeDef,
  type SignalWordmarkSkeleton,
} from "./skeleton";

export { buildSignalWordmarkSkeleton, buildSignalStrandPoints, pointsToSvgPath } from "./skeleton";
export type { SignalStrokeDef, SignalStrokeSample, SignalWordmarkSkeleton } from "./skeleton";

interface SignalPalette {
  readonly mainLine: string;
  readonly auxLineA: string;
  readonly auxLineB: string;
  readonly carrierHint: string;
  readonly nodeFill: string;
  readonly nodeRing: string;
  readonly pulseHighlight: string;
  readonly tickStroke: string;
}

const PALETTES: Record<ThemeMode, SignalPalette> = {
  light: {
    mainLine: "#165C73",
    auxLineA: "#2C8DA8",
    auxLineB: "#5AB1C7",
    carrierHint: "rgba(44, 141, 168, 0.22)",
    nodeFill: "#2C8DA8",
    nodeRing: "rgba(22, 92, 115, 0.42)",
    pulseHighlight: "#0E7A9B",
    tickStroke: "rgba(44, 141, 168, 0.28)",
  },
  dark: {
    mainLine: "#8ED7EB",
    auxLineA: "#58B9D6",
    auxLineB: "#3A8EA8",
    carrierHint: "rgba(142, 215, 235, 0.22)",
    nodeFill: "#B7E9F7",
    nodeRing: "rgba(142, 215, 235, 0.48)",
    pulseHighlight: "#DDF6FF",
    tickStroke: "rgba(142, 215, 235, 0.30)",
  },
};

export interface SignalMorphSnapshot {
  readonly morphProgress: number;
  readonly activeAmplitude: number;
  readonly phaseRad: number;
  readonly pulseX: number | null;
}

/** 计算自由声波态下某采样点的多频谐波坐标（Phase 1 & 2 的真实物理声波源） */
export function evaluateFreeWavePoint(
  x: number,
  strandIndex: number,
  phaseRad: number,
  ampScale = 1,
): Point2D {
  const normX = (x - 20) / 560;
  // 两端柔和收敛包络，中部展现明显波峰与波谷
  const envelope = 0.28 + 0.72 * Math.sin(clamp(normX, 0, 1) * Math.PI);
  const f1 = Math.sin(x * 0.044 - phaseRad * 1.45 + strandIndex * 0.95) * 20.5;
  const f2 = Math.sin(x * 0.105 + phaseRad * 2.1 + strandIndex * 2.1) * 9.5;
  const f3 = Math.cos(x * 0.023 - phaseRad * 0.7 + strandIndex * 1.3) * 7.2;
  const strandBias = strandIndex === 0 ? 0 : strandIndex === 1 ? -5.5 : 5.5;
  const y = 100 + ((f1 + f2 + f3) * envelope + strandBias * envelope) * ampScale;
  return { x, y };
}

/** 构造一段自由声波路径（用于左侧输入尾波、词间过渡轻波与右侧输出锁波） */
function buildCarrierWaveD(
  x0: number,
  x1: number,
  steps: number,
  phaseRad: number,
  amp: number,
  strandOffset = 0,
): string {
  const pts: Point2D[] = [];
  for (let i = 0; i <= steps; i++) {
    const u = i / steps;
    const x = lerp(x0, x1, u);
    const env = Math.sin(u * Math.PI);
    const y =
      100 +
      (Math.sin(x * 0.095 - phaseRad * 1.8 + strandOffset) * amp +
        Math.sin(x * 0.21 + phaseRad * 2.4) * (amp * 0.38)) *
        env;
    pts.push({ x, y });
  }
  return pointsToSvgPath(pts);
}

interface StrokeStrandNodes {
  readonly stroke: SignalStrokeDef;
  readonly targetStrands: readonly (readonly Point2D[])[];
  readonly mainPath: SVGPathElement;
  readonly auxPathA: SVGPathElement;
  readonly auxPathB: SVGPathElement;
  readonly startNode: SVGCircleElement;
  readonly endNode: SVGCircleElement;
  readonly dbgCorrLine: SVGLineElement;
}

export function createSignalCaptureArtwork(): ArtworkInstance {
  const sharedSkeleton: SignalWordmarkSkeleton = buildSignalWordmarkSkeleton(34);
  const ENTRANCE_DURATION = 4.25;
  const INTERACTION_DURATION = 2.05;

  return createArtworkLifecycle({
    id: "signal-capture",
    title: "Signal Capture",
    subtitle: "声波捕获",
    description:
      "自由流动的多相位声波经采样、折叠与逐点形变，直接编织并锁定为 MEDIA FETCHER 信号线束字标。",
    policy: {
      idleMode: "static-after-entrance",
      defaultLoop: false,
      resumePolicy: "continue",
    },
    entranceDuration: ENTRANCE_DURATION,
    interactionDuration: INTERACTION_DURATION,
    interactionTriggersEntrance: false,
    loopReplaysEntrance: true,
    loopPause: 2.5,

    build(container, { brand }) {
      const vbW = brand.viewBox.width || 600;
      const vbH = brand.viewBox.height || 200;
      const isDefaultBrand = brand.name.trim().toLowerCase() === "media fetcher";
      const skeleton = sharedSkeleton;

      const svg = svgEl("svg", {
        viewBox: `0 0 ${vbW} ${vbH}`,
        width: vbW,
        height: vbH,
        xmlns: "http://www.w3.org/2000/svg",
      });

      // 自定义品牌名回退（确保品牌替换输入框可用，不削弱默认 MEDIA FETCHER 信号形变质量）
      if (!isDefaultBrand) {
        const fontSize = Math.min(54, Math.max(36, Math.floor(460 / Math.max(brand.name.length * 0.62, 1))));
        const waveLine = svgEl("path", {
          d: buildCarrierWaveD(40, 560, 48, 0.5, 9),
          fill: "none",
          "stroke-width": 1.3,
          class: "sc-aux-a",
        });
        const label = svgEl(
          "text",
          {
            x: vbW / 2,
            y: 118,
            "text-anchor": "middle",
            "font-family": brand.monoFont,
            "font-size": fontSize,
            "font-weight": "700",
            "letter-spacing": "3",
            class: "sc-main-fill",
          },
          [brand.name.toUpperCase()],
        );
        const dbgFallback = svgEl("g", { class: "debug-layer", style: "display:none" }, [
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
        svg.append(waveLine, label, dbgFallback);
        container.append(svg);

        return {
          svg,
          setTheme(theme: ThemeMode) {
            const p = PALETTES[theme];
            label.setAttribute("fill", p.mainLine);
            waveLine.setAttribute("stroke", p.auxLineA);
          },
          setDebug(enabled: boolean) {
            dbgFallback.style.display = enabled ? "" : "none";
          },
          render({ t, phase, reducedMotion }: RenderContext) {
            const op = reducedMotion || phase === "idle" ? 1 : smoothstep(0, 0.8, t);
            label.setAttribute("opacity", op.toFixed(3));
            waveLine.setAttribute("d", buildCarrierWaveD(40, 560, 48, t * 2.5, 8));
          },
        };
      }

      // ==================== 1. 轻盈信号底载层（极简左右导波与微采样刻度，无屏幕外壳） ====================
      const carrierLayer = svgEl("g", { class: "sc-carrier-layer" });
      const leftLeadWave = svgEl("path", {
        d: "",
        fill: "none",
        "stroke-width": 1.45,
        "stroke-linecap": "round",
        class: "sc-aux-a",
      });
      const leftLeadAux = svgEl("path", {
        d: "",
        fill: "none",
        "stroke-width": 0.9,
        "stroke-linecap": "round",
        opacity: 0.72,
        class: "sc-aux-b",
      });
      const midBridgeWave = svgEl("path", {
        d: "",
        fill: "none",
        "stroke-width": 1.1,
        "stroke-linecap": "round",
        opacity: 0.75,
        class: "sc-aux-b",
      });
      const rightTailWave = svgEl("path", {
        d: "",
        fill: "none",
        "stroke-width": 1.45,
        "stroke-linecap": "round",
        class: "sc-aux-a",
      });
      const rightTailAux = svgEl("path", {
        d: "",
        fill: "none",
        "stroke-width": 0.9,
        "stroke-linecap": "round",
        opacity: 0.72,
        class: "sc-aux-b",
      });

      // 极克制水平基准虚线与少量采样刻度点（保持大面积透明留白）
      const baselineHint = svgEl("line", {
        x1: 14,
        y1: 100,
        x2: 586,
        y2: 100,
        "stroke-width": 0.85,
        "stroke-dasharray": "2 6",
        class: "sc-carrier-hint",
      });

      const sampleTicks = svgEl("g", { class: "sc-ticks" });
      for (let tx = 44; tx <= 556; tx += 32) {
        sampleTicks.append(
          svgEl("line", {
            x1: tx,
            y1: 146,
            x2: tx,
            y2: tx % 64 === 44 ? 151.5 : 149.2,
            "stroke-width": 0.9,
            class: "sc-tick",
          }),
        );
      }

      carrierLayer.append(
        baselineHint,
        sampleTicks,
        leftLeadAux,
        leftLeadWave,
        midBridgeWave,
        rightTailAux,
        rightTailWave,
      );

      // ==================== 2. 自由输入主波层（Phase 1 自由波形进入，随折叠交接给字形线束） ====================
      const freeWaveLayer = svgEl("g", { class: "sc-free-wave-layer" });
      const freeMainPath = svgEl("path", {
        d: "",
        fill: "none",
        "stroke-width": 2.2,
        "stroke-linecap": "round",
        "stroke-linejoin": "round",
        class: "sc-main-stroke",
      });
      const freeAuxAPath = svgEl("path", {
        d: "",
        fill: "none",
        "stroke-width": 1.15,
        "stroke-linecap": "round",
        opacity: 0.78,
        class: "sc-aux-a",
      });
      const freeAuxBPath = svgEl("path", {
        d: "",
        fill: "none",
        "stroke-width": 0.95,
        "stroke-linecap": "round",
        opacity: 0.62,
        class: "sc-aux-b",
      });
      freeWaveLayer.append(freeAuxBPath, freeAuxAPath, freeMainPath);

      // ==================== 3. 可形变信号字形线束层（3 股交织线束 + 采样节点） ====================
      const auxLayerB = svgEl("g", { class: "sc-aux-layer-b" });
      const auxLayerA = svgEl("g", { class: "sc-aux-layer-a" });
      const mainLayer = svgEl("g", { class: "sc-main-layer" });
      const nodesLayer = svgEl("g", { class: "sc-nodes-layer" });
      const pulseIndicator = svgEl("line", {
        x1: 0,
        y1: 52,
        x2: 0,
        y2: 148,
        "stroke-width": 1.2,
        "stroke-dasharray": "3 3",
        class: "sc-pulse-line",
        opacity: 0,
      });

      // ==================== 4. Debug 信号结构调试层 ====================
      const debugLayer = svgEl("g", { class: "debug-layer", style: "display:none" });
      const dbgFreeRef = svgEl("path", {
        d: "",
        fill: "none",
        stroke: "#a855f7",
        "stroke-width": 1.0,
        "stroke-dasharray": "4 3",
        opacity: 0.7,
      });
      const dbgTelemetry = svgEl(
        "text",
        { x: 8, y: 13, fill: "#38bdf8", "font-family": "monospace", "font-size": 9.5 },
        ["DEBUG"],
      );

      debugLayer.append(
        // 600×200 SVG 安全边界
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
        // 字形安全边界框
        svgEl("rect", {
          x: skeleton.bounds.x.toFixed(1),
          y: skeleton.bounds.y.toFixed(1),
          width: skeleton.bounds.width.toFixed(1),
          height: skeleton.bounds.height.toFixed(1),
          fill: "none",
          stroke: "#22c55e",
          "stroke-width": 0.9,
          "stroke-dasharray": "4 3",
          opacity: 0.7,
        }),
        dbgFreeRef,
      );

      const strokeNodes: StrokeStrandNodes[] = skeleton.strokes.map((stroke) => {
        const targetMain = buildSignalStrandPoints(stroke, 0, "fused", 0, 1);
        const targetAuxA = buildSignalStrandPoints(stroke, 1, "fused", 0, 1);
        const targetAuxB = buildSignalStrandPoints(stroke, 2, "fused", 0, 1);

        const mainPath = svgEl("path", {
          d: "",
          fill: "none",
          "stroke-width": 2.35,
          "stroke-linecap": "round",
          "stroke-linejoin": "round",
          class: "sc-main-stroke",
        });
        const auxPathA = svgEl("path", {
          d: "",
          fill: "none",
          "stroke-width": 1.05,
          "stroke-linecap": "round",
          "stroke-linejoin": "round",
          opacity: 0.84,
          class: "sc-aux-a",
        });
        const auxPathB = svgEl("path", {
          d: "",
          fill: "none",
          "stroke-width": 0.9,
          "stroke-linecap": "round",
          "stroke-linejoin": "round",
          opacity: 0.72,
          class: "sc-aux-b",
        });

        const startNode = svgEl("circle", { r: 1.75, class: "sc-node-dot", opacity: 0 });
        const endNode = svgEl("circle", { r: 1.75, class: "sc-node-dot", opacity: 0 });

        mainLayer.append(mainPath);
        auxLayerA.append(auxPathA);
        auxLayerB.append(auxPathB);
        nodesLayer.append(startNode, endNode);

        // Debug：原始字形骨架 + 目标采样点 + 实时形变对应连线
        debugLayer.append(
          svgEl("path", {
            d: pointsToSvgPath(stroke.points),
            fill: "none",
            stroke: "#ef4444",
            "stroke-width": 0.8,
            opacity: 0.72,
          }),
        );
        for (let si = 0; si < stroke.samples.length; si += 8) {
          const sp = stroke.samples[si]!;
          debugLayer.append(
            svgEl("circle", {
              cx: sp.x.toFixed(1),
              cy: sp.y.toFixed(1),
              r: 1.35,
              fill: "#22c55e",
              opacity: 0.8,
            }),
          );
        }

        const dbgCorrLine = svgEl("line", {
          stroke: "#f59e0b",
          "stroke-width": 0.85,
          "stroke-dasharray": "2 2",
          opacity: 0,
        });
        debugLayer.append(dbgCorrLine);

        return {
          stroke,
          targetStrands: [targetMain, targetAuxA, targetAuxB],
          mainPath,
          auxPathA,
          auxPathB,
          startNode,
          endNode,
          dbgCorrLine,
        };
      });

      debugLayer.append(dbgTelemetry);

      svg.append(
        carrierLayer,
        freeWaveLayer,
        auxLayerB,
        auxLayerA,
        mainLayer,
        nodesLayer,
        pulseIndicator,
        debugLayer,
      );
      container.append(svg);

      // 预缓存最终锁定态的完整路径字符串（完成后零计算、零冗余 DOM 更新）
      const lockedD = strokeNodes.map((sn) => ({
        main: pointsToSvgPath(sn.targetStrands[0]!),
        auxA: pointsToSvgPath(sn.targetStrands[1]!),
        auxB: pointsToSvgPath(sn.targetStrands[2]!),
        startPt: sn.stroke.samples[0]!,
        endPt: sn.stroke.samples[sn.stroke.samples.length - 1]!,
      }));

      const lockedLeftWaveD = buildCarrierWaveD(14, skeleton.bounds.x - 6, 18, 0.35, 5.2, 0);
      const lockedLeftAuxD = buildCarrierWaveD(18, skeleton.bounds.x - 6, 16, 0.35, 3.4, 1.8);
      const lockedMidBridgeD = buildCarrierWaveD(244, 276, 14, 0.55, 3.6, 0.8);
      const lockedRightWaveD = buildCarrierWaveD(skeleton.bounds.x + skeleton.bounds.width + 6, 586, 18, 0.35, 5.2, 0.5);
      const lockedRightAuxD = buildCarrierWaveD(skeleton.bounds.x + skeleton.bounds.width + 6, 582, 16, 0.35, 3.4, 2.2);

      function setTheme(theme: ThemeMode): void {
        const p = PALETTES[theme];
        svg.querySelectorAll(".sc-main-stroke").forEach((n) => n.setAttribute("stroke", p.mainLine));
        svg.querySelectorAll(".sc-aux-a").forEach((n) => n.setAttribute("stroke", p.auxLineA));
        svg.querySelectorAll(".sc-aux-b").forEach((n) => n.setAttribute("stroke", p.auxLineB));
        svg.querySelectorAll(".sc-carrier-hint").forEach((n) => n.setAttribute("stroke", p.carrierHint));
        svg.querySelectorAll(".sc-node-dot").forEach((n) => n.setAttribute("fill", p.nodeFill));
        svg.querySelectorAll(".sc-pulse-line").forEach((n) => n.setAttribute("stroke", p.pulseHighlight));
        svg.querySelectorAll(".sc-tick").forEach((n) => n.setAttribute("stroke", p.tickStroke));
      }

      function setDebug(enabled: boolean): void {
        debugLayer.style.display = enabled ? "" : "none";
      }

      let isStaticCompleteRendered = false;

      function applyLockedStaticFrame(): void {
        freeWaveLayer.setAttribute("opacity", "0");
        pulseIndicator.setAttribute("opacity", "0");
        leftLeadWave.setAttribute("d", lockedLeftWaveD);
        leftLeadAux.setAttribute("d", lockedLeftAuxD);
        midBridgeWave.setAttribute("d", lockedMidBridgeD);
        rightTailWave.setAttribute("d", lockedRightWaveD);
        rightTailAux.setAttribute("d", lockedRightAuxD);
        leftLeadWave.setAttribute("opacity", "0.72");
        leftLeadAux.setAttribute("opacity", "0.48");
        midBridgeWave.setAttribute("opacity", "0.52");
        rightTailWave.setAttribute("opacity", "0.72");
        rightTailAux.setAttribute("opacity", "0.48");

        strokeNodes.forEach((sn, idx) => {
          const cache = lockedD[idx]!;
          sn.mainPath.setAttribute("d", cache.main);
          sn.auxPathA.setAttribute("d", cache.auxA);
          sn.auxPathB.setAttribute("d", cache.auxB);
          sn.mainPath.setAttribute("opacity", "1");
          sn.auxPathA.setAttribute("opacity", "0.82");
          sn.auxPathB.setAttribute("opacity", "0.66");
          setAttrs(sn.startNode, { cx: cache.startPt.x.toFixed(1), cy: cache.startPt.y.toFixed(1), opacity: "0.78" });
          setAttrs(sn.endNode, { cx: cache.endPt.x.toFixed(1), cy: cache.endPt.y.toFixed(1), opacity: "0.78" });
          sn.dbgCorrLine.setAttribute("opacity", "0");
        });
      }

      function render({ t, phase, reducedMotion }: RenderContext): void {
        const isLockedComplete =
          reducedMotion ||
          phase === "idle" ||
          (phase === "entrance" && t >= ENTRANCE_DURATION - 0.02) ||
          (phase === "interaction" && t >= INTERACTION_DURATION - 0.02);

        if (isLockedComplete) {
          if (!isStaticCompleteRendered) {
            applyLockedStaticFrame();
            isStaticCompleteRendered = true;
          }
          if (debugLayer.style.display !== "none") {
            dbgFreeRef.setAttribute("opacity", "0");
            dbgTelemetry.textContent = `DEBUG · signal locked (${strokeNodes.length} strokes × 3 strands) | RAF stopped`;
          }
          return;
        }

        isStaticCompleteRendered = false;

        // ==================== 点击交互：从左至右穿行脉冲扰动 ====================
        if (phase === "interaction") {
          freeWaveLayer.setAttribute("opacity", "0");
          const u = clamp(t / INTERACTION_DURATION, 0, 1);
          const pulseX = lerp(-24, 624, easeInOutCubic(u));
          const phaseRad = t * 9.5;
          const pulseWidth = 54;

          setAttrs(pulseIndicator, {
            x1: pulseX.toFixed(1),
            x2: pulseX.toFixed(1),
            opacity: (Math.sin(u * Math.PI) * 0.48).toFixed(3),
          });

          // 左右导波随脉冲进出产生局部振幅跃升
          const leftEnergy = Math.exp(-Math.pow((pulseX - 24) / 48, 2));
          const midEnergy = Math.exp(-Math.pow((pulseX - 260) / 42, 2));
          const rightEnergy = Math.exp(-Math.pow((pulseX - 574) / 48, 2));
          leftLeadWave.setAttribute("d", buildCarrierWaveD(14, skeleton.bounds.x - 6, 20, phaseRad * 0.5, 5.2 + leftEnergy * 15, 0));
          leftLeadAux.setAttribute("d", buildCarrierWaveD(18, skeleton.bounds.x - 6, 18, phaseRad * 0.5, 3.4 + leftEnergy * 11, 1.8));
          midBridgeWave.setAttribute("d", buildCarrierWaveD(244, 276, 16, phaseRad * 0.6, 3.6 + midEnergy * 13, 0.8));
          rightTailWave.setAttribute("d", buildCarrierWaveD(skeleton.bounds.x + skeleton.bounds.width + 6, 586, 20, phaseRad * 0.5, 5.2 + rightEnergy * 16, 0.5));
          rightTailAux.setAttribute("d", buildCarrierWaveD(skeleton.bounds.x + skeleton.bounds.width + 6, 582, 18, phaseRad * 0.5, 3.4 + rightEnergy * 11, 2.2));
          leftLeadWave.setAttribute("opacity", (0.72 + leftEnergy * 0.28).toFixed(3));
          rightTailWave.setAttribute("opacity", (0.72 + rightEnergy * 0.28).toFixed(3));

          strokeNodes.forEach((sn, idx) => {
            const cache = lockedD[idx]!;
            const distToPulse = Math.abs(sn.stroke.centerX - pulseX);
            if (distToPulse > pulseWidth * 1.9) {
              sn.mainPath.setAttribute("d", cache.main);
              sn.auxPathA.setAttribute("d", cache.auxA);
              sn.auxPathB.setAttribute("d", cache.auxB);
              setAttrs(sn.startNode, { cx: cache.startPt.x.toFixed(1), cy: cache.startPt.y.toFixed(1), r: "1.75", opacity: "0.78" });
              setAttrs(sn.endNode, { cx: cache.endPt.x.toFixed(1), cy: cache.endPt.y.toFixed(1), r: "1.75", opacity: "0.78" });
              return;
            }

            const perturbed: Point2D[][] = [[], [], []];
            for (let si = 0; si < 3; si++) {
              const targetPts = sn.targetStrands[si]!;
              const out = perturbed[si]!;
              for (let k = 0; k < targetPts.length; k++) {
                const tp = targetPts[k]!;
                const sample = sn.stroke.samples[k]!;
                const localEnv = Math.exp(-Math.pow((tp.x - pulseX) / pulseWidth, 2));
                const spread = si === 0 ? 1.0 : si === 1 ? 2.2 : -2.2;
                const waveJump =
                  Math.sin(sample.u * Math.PI * 6 - phaseRad + si * 1.8) * (si === 0 ? 4.4 : 8.5) * localEnv;
                const sep = spread * 4.5 * localEnv;
                out.push({
                  x: tp.x + sample.nx * (waveJump + sep) * 0.65,
                  y: tp.y + sample.ny * (waveJump + sep),
                });
              }
            }

            sn.mainPath.setAttribute("d", pointsToSvgPath(perturbed[0]!));
            sn.auxPathA.setAttribute("d", pointsToSvgPath(perturbed[1]!));
            sn.auxPathB.setAttribute("d", pointsToSvgPath(perturbed[2]!));

            const nodeJump = Math.exp(-Math.pow(distToPulse / (pulseWidth * 0.8), 2));
            const p0 = perturbed[0]![0]!;
            const pLast = perturbed[0]![perturbed[0]!.length - 1]!;
            setAttrs(sn.startNode, {
              cx: p0.x.toFixed(1),
              cy: p0.y.toFixed(1),
              r: (1.75 + nodeJump * 1.35).toFixed(2),
              opacity: (0.78 + nodeJump * 0.22).toFixed(3),
            });
            setAttrs(sn.endNode, {
              cx: pLast.x.toFixed(1),
              cy: pLast.y.toFixed(1),
              r: (1.75 + nodeJump * 1.35).toFixed(2),
              opacity: (0.78 + nodeJump * 0.22).toFixed(3),
            });
          });

          if (debugLayer.style.display !== "none") {
            dbgTelemetry.textContent = `DEBUG · click-pulse x=${pulseX.toFixed(0)} t=${t.toFixed(2)}s/${INTERACTION_DURATION}s`;
          }
          return;
        }

        // ==================== 入场 4 阶段：自由声波 -> 采样 -> 折叠成字 -> 锁定 ====================
        pulseIndicator.setAttribute("opacity", "0");
        const phaseRad = t * 5.2;

        // Phase 1（0..0.95s）：连续自由多频波形自左向右贯入，随后于 Phase 2 柔和分流给各字母线束
        const sweepRightX = lerp(24, 586, easeOutCubic(clamp(t / 0.92, 0, 1)));
        const freeFadeOut = 1 - smoothstep(1.18, 1.95, t);
        if (freeFadeOut > 0.01) {
          const steps = 68;
          const f0: Point2D[] = [];
          const f1: Point2D[] = [];
          const f2: Point2D[] = [];
          for (let i = 0; i <= steps; i++) {
            const x = lerp(16, sweepRightX, i / steps);
            f0.push(evaluateFreeWavePoint(x, 0, phaseRad, 1.05));
            f1.push(evaluateFreeWavePoint(x, 1, phaseRad, 1.0));
            f2.push(evaluateFreeWavePoint(x, 2, phaseRad, 1.0));
          }
          freeMainPath.setAttribute("d", pointsToSvgPath(f0));
          freeAuxAPath.setAttribute("d", pointsToSvgPath(f1));
          freeAuxBPath.setAttribute("d", pointsToSvgPath(f2));
          freeWaveLayer.setAttribute("opacity", freeFadeOut.toFixed(3));
          if (debugLayer.style.display !== "none") {
            dbgFreeRef.setAttribute("d", pointsToSvgPath(f0));
            dbgFreeRef.setAttribute("opacity", (freeFadeOut * 0.75).toFixed(3));
          }
        } else {
          freeWaveLayer.setAttribute("opacity", "0");
          if (debugLayer.style.display !== "none") dbgFreeRef.setAttribute("opacity", "0");
        }

        // 左右输入/输出导波与词间过渡波
        const leadOp = smoothstep(0.05, 0.35, t);
        const tailOp = smoothstep(2.95, 3.65, t);
        const tailPulse = Math.exp(-Math.pow((t - 3.65) / 0.28, 2));
        leftLeadWave.setAttribute("d", buildCarrierWaveD(14, skeleton.bounds.x - 6, 18, phaseRad * 0.6, 5.2 + (1 - smoothstep(1.2, 2.4, t)) * 8, 0));
        leftLeadAux.setAttribute("d", buildCarrierWaveD(18, skeleton.bounds.x - 6, 16, phaseRad * 0.6, 3.4 + (1 - smoothstep(1.2, 2.4, t)) * 5, 1.8));
        midBridgeWave.setAttribute("d", buildCarrierWaveD(244, 276, 14, phaseRad * 0.7, 3.6 + smoothstep(1.6, 2.2, t) * (1 - smoothstep(2.5, 3.2, t)) * 9, 0.8));
        rightTailWave.setAttribute("d", buildCarrierWaveD(skeleton.bounds.x + skeleton.bounds.width + 6, 586, 18, phaseRad * 0.6, 5.2 + tailPulse * 11, 0.5));
        rightTailAux.setAttribute("d", buildCarrierWaveD(skeleton.bounds.x + skeleton.bounds.width + 6, 582, 16, phaseRad * 0.6, 3.4 + tailPulse * 7, 2.2));
        leftLeadWave.setAttribute("opacity", (leadOp * 0.72).toFixed(3));
        leftLeadAux.setAttribute("opacity", (leadOp * 0.48).toFixed(3));
        midBridgeWave.setAttribute("opacity", (smoothstep(1.65, 2.35, t) * 0.52).toFixed(3));
        rightTailWave.setAttribute("opacity", (tailOp * (0.72 + tailPulse * 0.25)).toFixed(3));
        rightTailAux.setAttribute("opacity", (tailOp * 0.48).toFixed(3));

        // Phase 2..4：逐字母从自由声波实景折叠形变为 MEDIA -> FETCHER 线束字标
        let totalMorph = 0;
        let maxResidualAmp = 0;

        strokeNodes.forEach((sn) => {
          const { stroke, targetStrands } = sn;
          const normLetter = stroke.letterIndex / 11;
          // Media (0..4) 先行启动折叠，短暂词间节拍后 Fetcher (5..11) 顺畅接力折叠
          const wordOffset = stroke.word === 2 ? 0.28 : 0;
          const appearStart = 0.72 + normLetter * 0.52 + wordOffset * 0.3;
          const foldStart = 1.02 + normLetter * 1.18 + wordOffset;
          const foldDur = 1.08;

          const strokeVis = smoothstep(appearStart, appearStart + 0.34, t);
          if (strokeVis <= 0.005) {
            sn.mainPath.setAttribute("opacity", "0");
            sn.auxPathA.setAttribute("opacity", "0");
            sn.auxPathB.setAttribute("opacity", "0");
            sn.startNode.setAttribute("opacity", "0");
            sn.endNode.setAttribute("opacity", "0");
            sn.dbgCorrLine.setAttribute("opacity", "0");
            return;
          }

          const rawMorph = clamp((t - foldStart) / foldDur, 0, 1);
          const morph = easeInOutCubic(rawMorph);
          totalMorph += morph;

          // 收敛过程中的残余阻尼高频微振（Phase 4 归零锁定）
          const settleWindow = clamp((t - (foldStart + foldDur)) / 0.55, 0, 1);
          const residualAmp = (1 - morph) * 1.0 + (1 - settleWindow) * 0.16 * morph;
          maxResidualAmp = Math.max(maxResidualAmp, residualAmp);

          const morphed: Point2D[][] = [[], [], []];
          for (let si = 0; si < 3; si++) {
            const targets = targetStrands[si]!;
            const out = morphed[si]!;
            const count = targets.length;

            for (let k = 0; k < count; k++) {
              const tp = targets[k]!;
              const sample = stroke.samples[k]!;
              // 每个笔画在自由态时沿水平方向铺展在对应字母附近的一段活跃声波上
              const waveX = lerp(stroke.centerX - 34, stroke.centerX + 34, sample.u);
              const wavePt = evaluateFreeWavePoint(waveX, si, phaseRad, 1.0);

              // 中段折叠引入轻微弧向张力，避免生硬直线插值
              const arcLift = Math.sin(morph * Math.PI) * (si === 0 ? -4.5 : si === 1 ? -9.5 : 8.5);
              const dampWave =
                Math.sin(sample.u * Math.PI * 5 - phaseRad * 1.2 + si * 1.6) *
                (si === 0 ? 2.2 : 4.2) *
                (1 - settleWindow) *
                morph;

              out.push({
                x: lerp(wavePt.x, tp.x, morph) + sample.nx * dampWave * 0.45,
                y: lerp(wavePt.y, tp.y, morph) + arcLift + sample.ny * dampWave,
              });
            }
          }

          sn.mainPath.setAttribute("d", pointsToSvgPath(morphed[0]!));
          sn.auxPathA.setAttribute("d", pointsToSvgPath(morphed[1]!));
          sn.auxPathB.setAttribute("d", pointsToSvgPath(morphed[2]!));
          sn.mainPath.setAttribute("opacity", strokeVis.toFixed(3));
          sn.auxPathA.setAttribute("opacity", (strokeVis * 0.82).toFixed(3));
          sn.auxPathB.setAttribute("opacity", (strokeVis * 0.66).toFixed(3));

          const p0 = morphed[0]![0]!;
          const pLast = morphed[0]![morphed[0]!.length - 1]!;
          const nodeOp = strokeVis * (0.45 + 0.35 * morph);
          setAttrs(sn.startNode, { cx: p0.x.toFixed(1), cy: p0.y.toFixed(1), r: "1.75", opacity: nodeOp.toFixed(3) });
          setAttrs(sn.endNode, { cx: pLast.x.toFixed(1), cy: pLast.y.toFixed(1), r: "1.75", opacity: nodeOp.toFixed(3) });

          if (debugLayer.style.display !== "none") {
            const midIdx = Math.floor(stroke.samples.length * 0.5);
            const curMid = morphed[0]![midIdx]!;
            const tgtMid = targetStrands[0]![midIdx]!;
            setAttrs(sn.dbgCorrLine, {
              x1: curMid.x.toFixed(1),
              y1: curMid.y.toFixed(1),
              x2: tgtMid.x.toFixed(1),
              y2: tgtMid.y.toFixed(1),
              opacity: morph < 0.99 ? "0.78" : "0",
            });
          }
        });

        if (debugLayer.style.display !== "none") {
          const avgMorph = Math.round((totalMorph / Math.max(1, strokeNodes.length)) * 100);
          const stageTag =
            t < 0.9
              ? "P1:Signal Input"
              : t < 1.55
                ? "P2:Sampling"
                : t < 3.45
                  ? "P3:Folding"
                  : "P4:Signal Lock";
          dbgTelemetry.textContent = `DEBUG · t=${t.toFixed(2)}s/${ENTRANCE_DURATION}s ${stageTag} | morph=${avgMorph}% amp=${maxResidualAmp.toFixed(2)} φ=${(phaseRad % (Math.PI * 2)).toFixed(2)}`;
        }
      }

      return { svg, setTheme, setDebug, render };
    },
  });
}
