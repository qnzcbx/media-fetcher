/**
 * 02 — Media Fishing / 媒体捕捞者
 *
 * 视觉叙事：原创戴渔夫帽的小捕捞员自然落座在品牌字标字母顶部，双腿垂悬轻摆，
 * 手持可动态弯曲的鱼竿与柔性贝塞尔鱼线，在字标右侧海域钓起音符、照片、视频帧、媒体文件。
 * 保持 Media Fetcher 品牌特化构图、人物设计与捕捞叙事。
 */

import { computeLogoAnchors } from "../../core/anchors";
import {
  clamp,
  cubicPoint,
  easeInOutCubic,
  easeOutBack,
  easeOutCubic,
  lerp,
  quadPoint,
  setAttrs,
  smoothstep,
  svgEl,
} from "../../core/geometry";
import { createArtworkLifecycle } from "../../core/lifecycle";
import type { ArtworkInstance, RenderContext, ThemeMode } from "../../core/types";

interface FishingPalette {
  readonly wordmarkFill: string;
  readonly wordmarkHighlight: string;
  readonly wordmarkShadow: string;
  readonly skin: string;
  readonly cheek: string;
  readonly ink: string;
  readonly hat: string;
  readonly hatShade: string;
  readonly hatBand: string;
  readonly sweater: string;
  readonly sweaterStripe: string;
  readonly overalls: string;
  readonly boots: string;
  readonly rod: string;
  readonly rodTip: string;
  readonly line: string;
  readonly bobberTop: string;
  readonly bobberBot: string;
  readonly water: string;
  readonly sparkle: string;
  readonly catchColors: readonly [string, string, string, string];
}

const PALETTES: Record<ThemeMode, FishingPalette> = {
  light: {
    wordmarkFill: "#24323D",
    wordmarkHighlight: "#3B5263",
    wordmarkShadow: "rgba(36, 50, 61, 0.14)",
    skin: "#FBD4B4",
    cheek: "#F39A8B",
    ink: "#222E38",
    hat: "#EBB85D",
    hatShade: "#C9933B",
    hatBand: "#3AAFD0",
    sweater: "#F4F6F7",
    sweaterStripe: "#3C91AE",
    overalls: "#335B74",
    boots: "#C85B47",
    rod: "#7B502F",
    rodTip: "#B87A45",
    line: "#4A6170",
    bobberTop: "#E2574C",
    bobberBot: "#F8F9FA",
    water: "#52B4D2",
    sparkle: "#E8A631",
    catchColors: ["#E45C75", "#ECA234", "#36A9CC", "#35AE7A"],
  },
  dark: {
    wordmarkFill: "#DFE8EF",
    wordmarkHighlight: "#FFFFFF",
    wordmarkShadow: "rgba(0, 0, 0, 0.42)",
    skin: "#F4C5A1",
    cheek: "#EA8878",
    ink: "#161E24",
    hat: "#F0C36D",
    hatShade: "#C59038",
    hatBand: "#6AD0EB",
    sweater: "#E5EDF2",
    sweaterStripe: "#4EB5D4",
    overalls: "#487B9C",
    boots: "#E06D58",
    rod: "#A67248",
    rodTip: "#D99F68",
    line: "#A5BCCB",
    bobberTop: "#F1695E",
    bobberBot: "#F4F7FA",
    water: "#7CD4ED",
    sparkle: "#F7C65E",
    catchColors: ["#F2748B", "#F5B84F", "#65CBE8", "#57CC98"],
  },
};

function buildMediaCatches(): readonly SVGGElement[] {
  const note = svgEl("g", { class: "catch-item catch-0" }, [
    svgEl("path", {
      d: "M -5 8 L -5 -8 L 9 -11 L 9 5",
      fill: "none",
      "stroke-width": 2.8,
      "stroke-linecap": "round",
      "stroke-linejoin": "round",
      class: "catch-stroke-0",
    }),
    svgEl("path", { d: "M -5 -4 L 9 -7", fill: "none", "stroke-width": 2.2, class: "catch-stroke-0" }),
    svgEl("ellipse", { cx: -8.5, cy: 8.5, rx: 4.5, ry: 3.3, transform: "rotate(-18 -8.5 8.5)", class: "catch-fill-0" }),
    svgEl("ellipse", { cx: 5.5, cy: 5.5, rx: 4.5, ry: 3.3, transform: "rotate(-18 5.5 5.5)", class: "catch-fill-0" }),
    svgEl("circle", { cx: -9.5, cy: 7.4, r: 1, fill: "#fff", opacity: 0.75 }),
  ]);

  const photo = svgEl("g", { class: "catch-item catch-1" }, [
    svgEl("rect", { x: -11, y: -11, width: 22, height: 24, rx: 3, fill: "#ffffff", "stroke-width": 1.6, class: "catch-stroke-1" }),
    svgEl("rect", { x: -8.2, y: -8.2, width: 16.4, height: 13.4, rx: 1.5, class: "catch-fill-1", opacity: 0.24 }),
    svgEl("path", { d: "M -7.5 4.5 L -2.5 -1.5 L 1.5 2 L 4.5 -0.8 L 7.8 4.5 Z", class: "catch-fill-1" }),
    svgEl("circle", { cx: 4.2, cy: -4.5, r: 2, class: "catch-fill-1" }),
  ]);

  const video = svgEl("g", { class: "catch-item catch-2" }, [
    svgEl("rect", { x: -12.5, y: -9.5, width: 25, height: 19, rx: 4.5, class: "catch-fill-2" }),
    svgEl("polygon", { points: "-3.5,-4.8 6.2,0 -3.5,4.8", fill: "#ffffff" }),
    svgEl("line", { x1: -8, y1: -6.2, x2: -4.5, y2: -6.2, stroke: "#ffffff", "stroke-width": 1.4, "stroke-linecap": "round", opacity: 0.7 }),
  ]);

  const file = svgEl("g", { class: "catch-item catch-3" }, [
    svgEl("path", { d: "M -9 -11 H 3 L 9 -5 V 11 H -9 Z", class: "catch-fill-3" }),
    svgEl("path", { d: "M 3 -11 V -5 H 9 Z", fill: "#ffffff", opacity: 0.45 }),
    svgEl("path", { d: "M -5 4 L -2.5 0 L 0 5 L 2.5 -1 L 5 4", fill: "none", stroke: "#ffffff", "stroke-width": 1.7, "stroke-linecap": "round", "stroke-linejoin": "round" }),
  ]);

  return [note, photo, video, file];
}

export function createMediaFishingArtwork(): ArtworkInstance {
  return createArtworkLifecycle({
    id: "media-fishing",
    title: "Media Fishing",
    subtitle: "媒体捕捞者",
    description: "小捕捞员坐于品牌字母之上，弯曲鱼竿与柔性鱼线将音符、照片与视频从水面钓起。",
    policy: {
      idleMode: "continuous",
      defaultLoop: true,
      resumePolicy: "continue",
    },
    entranceDuration: 1.9,
    interactionDuration: 5.2,
    interactionTriggersEntrance: false,
    loopReplaysEntrance: false,

    build(container, { brand }) {
      const vbW = brand.viewBox.width || 600;
      const vbH = brand.viewBox.height || 200;

      const fontSize = brand.name.length > 14 ? 45 : 54;
      const baseX = 246;
      const baseline = 158;
      const anchors = computeLogoAnchors(brand, {
        centerX: baseX,
        baseline,
        fontSize,
        charWidthRatio: 0.56,
      });

      const svg = svgEl("svg", {
        viewBox: `0 0 ${vbW} ${vbH}`,
        width: vbW,
        height: vbH,
        xmlns: "http://www.w3.org/2000/svg",
      });

      const wordmarkGroup = svgEl("g", { class: "fishing-wordmark" });
      const wordmarkShadow = svgEl(
        "text",
        {
          x: baseX,
          y: baseline + 3,
          "text-anchor": "middle",
          "font-family": brand.geometricFont,
          "font-size": fontSize,
          "font-weight": "800",
          "letter-spacing": "-0.6",
          class: "f-word-shadow",
        },
        [brand.name],
      );
      const wordmarkText = svgEl(
        "text",
        {
          x: baseX,
          y: baseline,
          "text-anchor": "middle",
          "font-family": brand.geometricFont,
          "font-size": fontSize,
          "font-weight": "800",
          "letter-spacing": "-0.6",
          class: "f-word-fill",
        },
        [brand.name],
      );
      wordmarkGroup.append(wordmarkShadow, wordmarkText);

      let seatX = anchors.box.x + anchors.box.width * 0.775;
      let seatY = baseline - fontSize * 0.72;
      let waterX = Math.min(542, Math.max(486, anchors.box.right + 64));
      const waterY = 174;

      const waterGroup = svgEl("g", { class: "water-surface" });
      const waterLine1 = svgEl("path", { fill: "none", "stroke-width": 1.8, "stroke-linecap": "round", opacity: 0.52, class: "f-water" });
      const waterLine2 = svgEl("path", { fill: "none", "stroke-width": 1.3, "stroke-linecap": "round", opacity: 0.34, class: "f-water" });
      const ripple1 = svgEl("ellipse", { cx: waterX, cy: waterY, rx: 10, ry: 3, fill: "none", "stroke-width": 1.5, class: "f-water" });
      const ripple2 = svgEl("ellipse", { cx: waterX, cy: waterY, rx: 18, ry: 5, fill: "none", "stroke-width": 1.1, class: "f-water" });
      const splashDrops = [0, 1, 2].map(() =>
        svgEl("circle", { cx: waterX, cy: waterY, r: 2.2, opacity: 0, class: "f-water-fill" }),
      );
      waterGroup.append(waterLine1, waterLine2, ripple1, ripple2, ...splashDrops);

      const anglerRoot = svgEl("g", { class: "angler-root" });
      const contactShadow = svgEl("ellipse", { cx: 0, cy: 1.5, rx: 11, ry: 2.8, class: "f-word-shadow" });

      const legBack = svgEl("g", { class: "angler-leg-back", transform: "translate(-3, 0)" }, [
        svgEl("path", { d: "M 0 0 Q 4 8 6 16", fill: "none", "stroke-width": 5.2, "stroke-linecap": "round", class: "f-overalls-stroke" }),
        svgEl("path", { d: "M 4 15 H 12 Q 14 15 14 17.5 Q 14 19.5 11 19.5 H 4 Z", class: "f-boots" }),
      ]);
      const legFront = svgEl("g", { class: "angler-leg-front", transform: "translate(3, 0)" }, [
        svgEl("path", { d: "M 0 0 Q 5 9 7 17", fill: "none", "stroke-width": 5.4, "stroke-linecap": "round", class: "f-overalls-stroke" }),
        svgEl("path", { d: "M 5 16 H 13.5 Q 15.5 16 15.5 18.5 Q 15.5 20.5 12.5 20.5 H 5 Z", class: "f-boots" }),
      ]);

      const torsoPivot = svgEl("g", { class: "angler-torso" });
      const armBack = svgEl("g", { class: "angler-arm-back", transform: "translate(3, -18)" }, [
        svgEl("path", { d: "M 0 0 Q 7 2 14 -1", fill: "none", "stroke-width": 4.2, "stroke-linecap": "round", class: "f-sweater-stroke" }),
        svgEl("circle", { cx: 14.5, cy: -1.2, r: 2.8, class: "f-skin" }),
      ]);

      const bodyShapes = svgEl("g", { class: "angler-body-shapes" }, [
        svgEl("path", { d: "M -9 -2 C -10 -15 -7 -23 1 -23 C 8 -23 10 -14 9 -2 Z", class: "f-sweater", "stroke-width": 1.3 }),
        svgEl("path", { d: "M -8.4 -15.5 H 8.4", fill: "none", "stroke-width": 2.3, class: "f-stripe-stroke" }),
        svgEl("path", { d: "M -8.8 -10.5 H 8.8", fill: "none", "stroke-width": 2.3, class: "f-stripe-stroke" }),
        svgEl("path", { d: "M -9.2 -7 H 9.2 C 9.5 -1 7.2 2 0 2 C -7.2 2 -9.5 -1 -9.2 -7 Z", class: "f-overalls" }),
        svgEl("path", { d: "M -4.5 -21 L -5 -6 M 4 -21 L 4.5 -6", fill: "none", "stroke-width": 2.2, "stroke-linecap": "round", class: "f-overalls-stroke" }),
        svgEl("circle", { cx: -4.8, cy: -7.5, r: 1.1, class: "f-hat" }),
        svgEl("circle", { cx: 4.3, cy: -7.5, r: 1.1, class: "f-hat" }),
      ]);

      const headPivot = svgEl("g", { class: "angler-head", transform: "translate(1, -24)" });
      const headFace = svgEl("circle", { cx: 0, cy: -10, r: 10.5, class: "f-skin", "stroke-width": 1.3 });
      const cheek = svgEl("ellipse", { cx: 6.2, cy: -7.2, rx: 2.4, ry: 1.4, class: "f-cheek", opacity: 0.72 });
      const eyeOpen = svgEl("circle", { cx: 4.8, cy: -11, r: 1.65, class: "f-ink" });
      const eyeBlink = svgEl("path", { d: "M 3 -11 Q 4.8 -9.5 6.6 -11", fill: "none", "stroke-width": 1.5, "stroke-linecap": "round", class: "f-ink-stroke", opacity: 0 });
      const smile = svgEl("path", { d: "M 3.6 -6.2 Q 6.0 -4.8 8.0 -6.4", fill: "none", "stroke-width": 1.3, "stroke-linecap": "round", class: "f-ink-stroke" });
      const hatGroup = svgEl("g", { class: "angler-hat", transform: "translate(-1, -18) rotate(-8)" }, [
        svgEl("path", { d: "M -14 2 Q 0 -1.5 16 3 Q 2 6 -14 2 Z", class: "f-hat-shade" }),
        svgEl("path", { d: "M -9 1 C -9 -8 9 -8 9 1 Z", class: "f-hat", "stroke-width": 1.2 }),
        svgEl("path", { d: "M -8.6 -1.4 Q 0 -3.2 8.6 -1.4", fill: "none", "stroke-width": 2.4, class: "f-hat-band" }),
        svgEl("path", { d: "M -8.5 -1 L -13.5 3.5", fill: "none", "stroke-width": 1.9, "stroke-linecap": "round", class: "f-hat-band" }),
        svgEl("path", { d: "M -15.5 2 Q 0 -2 17 2.5", fill: "none", "stroke-width": 2.6, "stroke-linecap": "round", class: "f-hat-stroke" }),
      ]);
      headPivot.append(headFace, cheek, eyeOpen, eyeBlink, smile, hatGroup);

      const armFront = svgEl("g", { class: "angler-arm-front", transform: "translate(-1, -16)" }, [
        svgEl("path", { d: "M 0 0 Q 6 4 13 -1", fill: "none", "stroke-width": 4.4, "stroke-linecap": "round", class: "f-sweater-stroke" }),
        svgEl("circle", { cx: 13.5, cy: -1.4, r: 2.9, class: "f-skin" }),
      ]);

      torsoPivot.append(armBack, bodyShapes, headPivot, armFront);
      anglerRoot.append(contactShadow, legBack, legFront, torsoPivot);

      const rodPath = svgEl("path", { fill: "none", "stroke-width": 2.7, "stroke-linecap": "round", class: "f-rod" });
      const rodTipHighlight = svgEl("path", { fill: "none", "stroke-width": 1.5, "stroke-linecap": "round", class: "f-rod-tip" });
      const linePath = svgEl("path", { fill: "none", "stroke-width": 1.25, "stroke-linecap": "round", class: "f-line" });

      const bobberGroup = svgEl("g", { class: "bobber" }, [
        svgEl("path", { d: "M -4.2 0 A 4.2 4.2 0 0 1 4.2 0 Z", class: "f-bobber-top" }),
        svgEl("path", { d: "M -4.2 0 A 4.2 4.2 0 0 0 4.2 0 Z", class: "f-bobber-bot", "stroke-width": 0.9 }),
        svgEl("line", { x1: 0, y1: -4.2, x2: 0, y2: -7.5, "stroke-width": 1.4, "stroke-linecap": "round", class: "f-bobber-top-stroke" }),
      ]);

      const catchWrap = svgEl("g", { class: "catch-wrap", opacity: 0 });
      const catchItems = buildMediaCatches();
      catchItems.forEach((item) => catchWrap.append(item));

      const sparkleGroup = svgEl("g", { class: "catch-sparkles", opacity: 0 }, [
        svgEl("path", { d: "M 0 -7 L 1.6 -1.6 L 7 0 L 1.6 1.6 L 0 7 L -1.6 1.6 L -7 0 L -1.6 -1.6 Z", transform: "translate(-18, -14) scale(0.75)", class: "f-sparkle" }),
        svgEl("path", { d: "M 0 -7 L 1.6 -1.6 L 7 0 L 1.6 1.6 L 0 7 L -1.6 1.6 L -7 0 L -1.6 -1.6 Z", transform: "translate(19, -12) scale(0.6)", class: "f-sparkle" }),
        svgEl("circle", { cx: 14, cy: 14, r: 2.2, class: "f-sparkle" }),
      ]);

      const debugLayer = svgEl("g", { class: "debug-layer", style: "display:none" });
      const dbgFrame = svgEl("rect", { x: 1, y: 1, width: vbW - 2, height: vbH - 2, fill: "none", stroke: "#38bdf8", "stroke-width": 1, "stroke-dasharray": "4 4", opacity: 0.65 });
      const dbgWordBox = svgEl("rect", { fill: "none", stroke: "#a855f7", "stroke-width": 1, "stroke-dasharray": "4 3" });
      const dbgSeatDot = svgEl("circle", { r: 3.5, fill: "#ef4444" });
      const dbgRodCtrl = svgEl("polyline", { fill: "none", stroke: "#f59e0b", "stroke-width": 1, "stroke-dasharray": "3 2" });
      const dbgLineCtrl = svgEl("polyline", { fill: "none", stroke: "#22c55e", "stroke-width": 1, "stroke-dasharray": "3 2" });
      const dbgTipDot = svgEl("circle", { r: 3, fill: "#f59e0b" });
      const dbgHookDot = svgEl("circle", { r: 3, fill: "#22c55e" });
      const dbgLabel = svgEl("text", { x: 8, y: 14, fill: "#38bdf8", "font-family": "monospace", "font-size": 10 }, ["DEBUG"]);
      debugLayer.append(dbgFrame, dbgWordBox, dbgRodCtrl, dbgLineCtrl, dbgSeatDot, dbgTipDot, dbgHookDot, dbgLabel);

      svg.append(wordmarkGroup, waterGroup, anglerRoot, rodPath, rodTipHighlight, linePath, bobberGroup, catchWrap, sparkleGroup, debugLayer);
      container.append(svg);

      try {
        const bbox = wordmarkText.getBBox();
        if (bbox && bbox.width > 40) {
          seatX = bbox.x + bbox.width * 0.785;
          seatY = bbox.y + 6.5;
          waterX = Math.min(546, Math.max(478, bbox.x + bbox.width + 62));
          setAttrs(dbgWordBox, { x: bbox.x.toFixed(1), y: bbox.y.toFixed(1), width: bbox.width.toFixed(1), height: bbox.height.toFixed(1) });
        }
      } catch {
        setAttrs(dbgWordBox, { x: anchors.box.x, y: anchors.box.y, width: anchors.box.width, height: anchors.box.height });
      }
      anglerRoot.setAttribute("transform", `translate(${seatX.toFixed(1)}, ${seatY.toFixed(1)})`);
      setAttrs(waterLine1, {
        d: `M ${(waterX - 38).toFixed(1)} ${waterY + 4} Q ${(waterX - 18).toFixed(1)} ${waterY + 1} ${waterX.toFixed(1)} ${waterY + 4} T ${(waterX + 38).toFixed(1)} ${waterY + 4}`,
      });
      setAttrs(waterLine2, {
        d: `M ${(waterX - 24).toFixed(1)} ${waterY + 10} Q ${waterX.toFixed(1)} ${waterY + 8} ${(waterX + 26).toFixed(1)} ${waterY + 10}`,
      });

      function setTheme(theme: ThemeMode): void {
        const p = PALETTES[theme];
        svg.querySelectorAll(".f-word-fill").forEach((n) => n.setAttribute("fill", p.wordmarkFill));
        svg.querySelectorAll(".f-word-shadow").forEach((n) => n.setAttribute("fill", p.wordmarkShadow));
        svg.querySelectorAll(".f-skin").forEach((n) => { n.setAttribute("fill", p.skin); n.setAttribute("stroke", p.ink); });
        svg.querySelectorAll(".f-cheek").forEach((n) => n.setAttribute("fill", p.cheek));
        svg.querySelectorAll(".f-ink").forEach((n) => n.setAttribute("fill", p.ink));
        svg.querySelectorAll(".f-ink-stroke").forEach((n) => n.setAttribute("stroke", p.ink));
        svg.querySelectorAll(".f-hat").forEach((n) => { n.setAttribute("fill", p.hat); n.setAttribute("stroke", p.ink); });
        svg.querySelectorAll(".f-hat-shade").forEach((n) => n.setAttribute("fill", p.hatShade));
        svg.querySelectorAll(".f-hat-stroke").forEach((n) => n.setAttribute("stroke", p.hat));
        svg.querySelectorAll(".f-hat-band").forEach((n) => n.setAttribute("stroke", p.hatBand));
        svg.querySelectorAll(".f-sweater").forEach((n) => { n.setAttribute("fill", p.sweater); n.setAttribute("stroke", p.ink); });
        svg.querySelectorAll(".f-sweater-stroke").forEach((n) => n.setAttribute("stroke", p.sweater));
        svg.querySelectorAll(".f-stripe-stroke").forEach((n) => n.setAttribute("stroke", p.sweaterStripe));
        svg.querySelectorAll(".f-overalls").forEach((n) => n.setAttribute("fill", p.overalls));
        svg.querySelectorAll(".f-overalls-stroke").forEach((n) => n.setAttribute("stroke", p.overalls));
        svg.querySelectorAll(".f-boots").forEach((n) => n.setAttribute("fill", p.boots));
        svg.querySelectorAll(".f-rod").forEach((n) => n.setAttribute("stroke", p.rod));
        svg.querySelectorAll(".f-rod-tip").forEach((n) => n.setAttribute("stroke", p.rodTip));
        svg.querySelectorAll(".f-line").forEach((n) => n.setAttribute("stroke", p.line));
        svg.querySelectorAll(".f-bobber-top").forEach((n) => n.setAttribute("fill", p.bobberTop));
        svg.querySelectorAll(".f-bobber-top-stroke").forEach((n) => n.setAttribute("stroke", p.bobberTop));
        svg.querySelectorAll(".f-bobber-bot").forEach((n) => { n.setAttribute("fill", p.bobberBot); n.setAttribute("stroke", p.ink); });
        svg.querySelectorAll(".f-water").forEach((n) => n.setAttribute("stroke", p.water));
        svg.querySelectorAll(".f-water-fill").forEach((n) => n.setAttribute("fill", p.water));
        svg.querySelectorAll(".f-sparkle").forEach((n) => n.setAttribute("fill", p.sparkle));
        p.catchColors.forEach((col, i) => {
          svg.querySelectorAll(`.catch-fill-${i}`).forEach((n) => n.setAttribute("fill", col));
          svg.querySelectorAll(`.catch-stroke-${i}`).forEach((n) => n.setAttribute("stroke", col));
        });
      }

      function setDebug(enabled: boolean): void {
        debugLayer.style.display = enabled ? "" : "none";
      }

      function render({ t, totalTime, phase, quiet, reducedMotion, interactionCount }: RenderContext): void {
        const activeCatchIdx = interactionCount > 0 ? (interactionCount - 1) % 4 : 0;
        catchItems.forEach((item, idx) => {
          item.style.display = idx === activeCatchIdx ? "" : "none";
        });

        let torsoTilt = 0;
        let headTilt = 0;
        let rodPitchDeg = -28;
        let rodBend = 14;
        let lineTension = 0.25;
        let lineWhip = 0;
        let hookX = waterX;
        let hookY = waterY;
        let bobberVisible = 1;
        let catchOpacity = 0;
        let catchScale = 1;
        let catchSwingDeg = 0;
        let sparkleOpacity = 0;
        let rippleProgress = (totalTime * 0.45) % 1;
        let splashPhase = -1;
        let legKickAmp = quiet ? 2.5 : 6.5;

        if (reducedMotion) {
          torsoTilt = 2;
          headTilt = 3;
          rodPitchDeg = -26;
          rodBend = 13;
          lineTension = 0.28;
          legKickAmp = 0;
          rippleProgress = 0.35;
        } else if (phase === "entrance") {
          const cast = easeInOutCubic(t / 0.85);
          torsoTilt = Math.sin(cast * Math.PI) * 10 - 3 * (1 - cast);
          headTilt = lerp(-6, 4, cast);
          rodPitchDeg = lerp(-62, -26, cast);
          rodBend = 10 + Math.sin(cast * Math.PI) * 14;
          lineTension = 0.3 + 0.5 * Math.sin(cast * Math.PI);
          lineWhip = Math.sin(cast * Math.PI * 2) * 14 * (1 - smoothstep(0.7, 1.3, t));

          const dropT = clamp((t - 0.15) / 0.85, 0, 1);
          const arcPt = quadPoint({ x: seatX + 46, y: seatY - 38 }, { x: waterX - 24, y: 42 }, { x: waterX, y: waterY }, easeOutCubic(dropT));
          hookX = arcPt.x;
          hookY = arcPt.y;
          rippleProgress = t > 0.92 ? clamp((t - 0.92) / 0.95, 0, 1) : 0;
          if (t > 0.92 && t < 1.42) splashPhase = (t - 0.92) / 0.5;
        } else if (phase === "interaction") {
          if (t < 0.65) {
            const u = t / 0.65;
            const nibble = Math.sin(u * Math.PI * 4) * Math.max(0, Math.sin(u * Math.PI));
            torsoTilt = lerp(0, 9, smoothstep(0, 0.4, u));
            headTilt = lerp(0, 10, smoothstep(0, 0.35, u));
            rodPitchDeg = -26 + nibble * 5;
            rodBend = 14 + Math.max(0, nibble) * 12;
            hookY = waterY + Math.max(0, nibble) * 6;
            lineTension = 0.35 + Math.max(0, nibble) * 0.4;
            rippleProgress = (u * 2) % 1;
          } else if (t < 1.3) {
            const u = (t - 0.65) / 0.65;
            const tug = Math.sin(u * Math.PI);
            torsoTilt = lerp(9, -6, smoothstep(0.35, 1, u));
            headTilt = lerp(10, -4, smoothstep(0.4, 1, u));
            rodPitchDeg = lerp(-26, -16, tug);
            rodBend = lerp(18, 44, easeOutCubic(u)) + Math.sin(u * 22) * 3;
            hookX = waterX + Math.sin(u * 18) * 5;
            hookY = waterY + 9 * Math.sin(Math.min(1, u * 1.4) * Math.PI * 0.5);
            lineTension = 0.95;
            splashPhase = clamp(u * 1.4, 0, 1);
            rippleProgress = u;
          } else if (t < 2.6) {
            const u = (t - 1.3) / 1.3;
            const heave = easeOutBack(Math.min(1, u * 1.15), 1.35);
            torsoTilt = lerp(-6, -13, easeOutCubic(u));
            headTilt = lerp(-4, -8, easeOutCubic(u));
            rodPitchDeg = lerp(-18, -42, heave);
            rodBend = lerp(42, 20, easeOutCubic(u)) + Math.exp(-3.5 * u) * Math.sin(u * 16) * 7;
            lineTension = lerp(0.95, 0.72, u);
            bobberVisible = 1 - smoothstep(0.05, 0.25, u);

            const liftPt = quadPoint(
              { x: waterX, y: waterY + 4 },
              { x: waterX + 16, y: 102 },
              { x: seatX + 94, y: 80 },
              clamp(heave, 0, 1.05),
            );
            hookX = liftPt.x;
            hookY = liftPt.y;
            catchOpacity = smoothstep(0.04, 0.22, u);
            catchScale = lerp(0.55, 1.12, easeOutBack(clamp((u - 0.05) / 0.7, 0, 1), 1.4));
            catchSwingDeg = Math.sin(u * Math.PI * 3.2) * 26 * Math.exp(-1.5 * u);
            if (u < 0.45) splashPhase = u / 0.45;
            rippleProgress = clamp(u * 1.1, 0, 1);
            legKickAmp = 14;
          } else if (t < 3.85) {
            const u = (t - 2.6) / 1.25;
            torsoTilt = -12 + Math.sin(u * Math.PI * 2) * 2.2;
            headTilt = -7 + Math.sin(u * Math.PI * 2) * 2.8;
            rodPitchDeg = -40 + Math.sin(u * Math.PI * 2) * 2;
            rodBend = 18 + Math.sin(u * Math.PI * 3) * 2;
            lineTension = 0.65;
            bobberVisible = 0;

            const dampSwing = Math.exp(-2.2 * u) * Math.sin(u * 11);
            hookX = seatX + 94 + dampSwing * 9;
            hookY = 80 + Math.sin(u * Math.PI * 2) * 3.2;
            catchOpacity = 1;
            catchScale = 1.08 + Math.sin(u * Math.PI * 2) * 0.04;
            catchSwingDeg = dampSwing * 16;
            sparkleOpacity = Math.sin(u * Math.PI);
            legKickAmp = 12;
          } else {
            const u = (t - 3.85) / 1.35;
            const settle = easeInOutCubic(u);
            torsoTilt = lerp(-11, 0, settle) + Math.sin(settle * Math.PI) * 8;
            headTilt = lerp(-7, 0, settle);
            rodPitchDeg = lerp(-40, -24, settle);
            rodBend = lerp(18, 14, settle) + Math.sin(settle * Math.PI) * 9;
            lineTension = lerp(0.65, 0.25, settle);
            lineWhip = Math.sin(settle * Math.PI * 2) * 10 * (1 - settle);

            catchOpacity = 1 - smoothstep(0, 0.35, u);
            catchScale = lerp(1.08, 0.5, smoothstep(0, 0.35, u));
            bobberVisible = smoothstep(0.32, 0.52, u);

            const recastT = clamp((u - 0.22) / 0.72, 0, 1);
            const dropPt = quadPoint({ x: seatX + 94, y: 80 }, { x: waterX + 12, y: 84 }, { x: waterX, y: waterY }, easeOutCubic(recastT));
            hookX = dropPt.x;
            hookY = dropPt.y;
            rippleProgress = u > 0.72 ? clamp((u - 0.72) / 0.28, 0, 1) : 0;
          }
        } else {
          const breath = Math.sin(totalTime * 1.9);
          torsoTilt = breath * (quiet ? 0.8 : 2.2);
          headTilt = Math.sin(totalTime * 1.2 + 0.6) * (quiet ? 1.0 : 3.2);
          rodPitchDeg = -26 + breath * (quiet ? 0.6 : 1.8);
          rodBend = 14 + Math.sin(totalTime * 2.1 + 0.4) * (quiet ? 0.8 : 2.2);
          hookX = waterX + Math.sin(totalTime * 1.4) * (quiet ? 0.6 : 1.8);
          hookY = waterY + Math.sin(totalTime * 2.3) * (quiet ? 0.7 : 2.0);
        }

        const blinkCycle = totalTime % 4.2;
        const isBlinking = !reducedMotion && blinkCycle > 4.02 && blinkCycle < 4.16;
        eyeOpen.setAttribute("opacity", isBlinking ? "0" : "1");
        eyeBlink.setAttribute("opacity", isBlinking ? "1" : "0");

        const breathY = reducedMotion ? 0 : Math.sin(totalTime * 1.9) * (quiet ? 0.3 : 0.9);
        torsoPivot.setAttribute("transform", `translate(0, ${breathY.toFixed(2)}) rotate(${torsoTilt.toFixed(2)})`);
        headPivot.setAttribute("transform", `translate(1, -24) rotate(${headTilt.toFixed(2)})`);

        const legSwing1 = reducedMotion ? 0 : Math.sin(totalTime * 2.4) * legKickAmp;
        const legSwing2 = reducedMotion ? 0 : Math.sin(totalTime * 2.4 + 2.2) * legKickAmp;
        legBack.setAttribute("transform", `translate(-3, 0) rotate(${legSwing1.toFixed(2)})`);
        legFront.setAttribute("transform", `translate(3, 0) rotate(${legSwing2.toFixed(2)})`);

        const armAngle = (rodPitchDeg + 26) * 0.55;
        armFront.setAttribute("transform", `translate(-1, -16) rotate(${armAngle.toFixed(2)})`);
        armBack.setAttribute("transform", `translate(3, -18) rotate(${(armAngle * 0.85).toFixed(2)})`);

        const radTorso = (torsoTilt * Math.PI) / 180;
        const localHandX = 12 + Math.cos((armAngle * Math.PI) / 180) * 3;
        const localHandY = -17 + Math.sin((armAngle * Math.PI) / 180) * 6;
        const gripX = seatX + localHandX * Math.cos(radTorso) - (localHandY + breathY) * Math.sin(radTorso);
        const gripY = seatY + localHandX * Math.sin(radTorso) + (localHandY + breathY) * Math.cos(radTorso);

        const rodLen = Math.max(76, Math.min(98, waterX - gripX - 10));
        const rodRad = ((rodPitchDeg + torsoTilt * 0.55) * Math.PI) / 180;
        const straightTipX = gripX + Math.cos(rodRad) * rodLen;
        const straightTipY = Math.max(12, gripY + Math.sin(rodRad) * rodLen);
        const tipX = straightTipX - rodBend * 0.24;
        const tipY = straightTipY + rodBend * 0.88;
        const rodCtrlX = lerp(gripX, straightTipX, 0.62);
        const rodCtrlY = lerp(gripY, straightTipY, 0.62) - Math.max(4, rodBend * 0.28);

        rodPath.setAttribute("d", `M ${(gripX - 6).toFixed(1)} ${(gripY + 3).toFixed(1)} Q ${rodCtrlX.toFixed(1)} ${rodCtrlY.toFixed(1)} ${tipX.toFixed(1)} ${tipY.toFixed(1)}`);
        const midRod = quadPoint({ x: gripX - 6, y: gripY + 3 }, { x: rodCtrlX, y: rodCtrlY }, { x: tipX, y: tipY }, 0.55);
        rodTipHighlight.setAttribute("d", `M ${midRod.x.toFixed(1)} ${midRod.y.toFixed(1)} Q ${lerp(rodCtrlX, tipX, 0.55).toFixed(1)} ${lerp(rodCtrlY, tipY, 0.55).toFixed(1)} ${tipX.toFixed(1)} ${tipY.toFixed(1)}`);

        const slack = (1 - clamp(lineTension, 0, 1)) * 24;
        const c1x = lerp(tipX, hookX, 0.34) - slack * 0.55 + lineWhip;
        const c1y = lerp(tipY, hookY, 0.36) + slack * 0.75;
        const c2x = lerp(tipX, hookX, 0.7) - slack * 0.35 - lineWhip * 0.6;
        const c2y = lerp(tipY, hookY, 0.74) + slack * 0.45;
        linePath.setAttribute(
          "d",
          `M ${tipX.toFixed(1)} ${tipY.toFixed(1)} C ${c1x.toFixed(1)} ${c1y.toFixed(1)} ${c2x.toFixed(1)} ${c2y.toFixed(1)} ${hookX.toFixed(1)} ${hookY.toFixed(1)}`,
        );

        bobberGroup.setAttribute("transform", `translate(${hookX.toFixed(1)}, ${hookY.toFixed(1)}) rotate(${(Math.sin(totalTime * 2.2) * 8).toFixed(1)})`);
        bobberGroup.setAttribute("opacity", clamp(bobberVisible, 0, 1).toFixed(3));

        catchWrap.setAttribute(
          "transform",
          `translate(${hookX.toFixed(1)}, ${(hookY + 8).toFixed(1)}) rotate(${catchSwingDeg.toFixed(1)}) scale(${catchScale.toFixed(3)})`,
        );
        catchWrap.setAttribute("opacity", clamp(catchOpacity, 0, 1).toFixed(3));

        sparkleGroup.setAttribute("transform", `translate(${hookX.toFixed(1)}, ${(hookY + 8).toFixed(1)}) rotate(${(totalTime * 24).toFixed(1)})`);
        sparkleGroup.setAttribute("opacity", clamp(sparkleOpacity, 0, 1).toFixed(3));

        const r1 = 6 + rippleProgress * 22;
        const r2 = 6 + ((rippleProgress + 0.5) % 1) * 22;
        setAttrs(ripple1, { cx: waterX.toFixed(1), cy: waterY, rx: r1.toFixed(1), ry: (r1 * 0.28).toFixed(1), opacity: ((1 - rippleProgress) * 0.62).toFixed(3) });
        setAttrs(ripple2, { cx: waterX.toFixed(1), cy: waterY, rx: r2.toFixed(1), ry: (r2 * 0.28).toFixed(1), opacity: ((1 - ((rippleProgress + 0.5) % 1)) * 0.45).toFixed(3) });

        splashDrops.forEach((drop, i) => {
          if (splashPhase < 0 || splashPhase >= 1) {
            drop.setAttribute("opacity", "0");
            return;
          }
          const dir = (i - 1) * 14;
          const sx = waterX + dir * splashPhase;
          const sy = waterY - Math.sin(splashPhase * Math.PI) * (16 + (i === 1 ? 7 : 0));
          setAttrs(drop, { cx: sx.toFixed(1), cy: sy.toFixed(1), opacity: (1 - splashPhase).toFixed(3) });
        });

        if (debugLayer.style.display !== "none") {
          setAttrs(dbgSeatDot, { cx: seatX.toFixed(1), cy: seatY.toFixed(1) });
          setAttrs(dbgRodCtrl, { points: `${gripX.toFixed(1)},${gripY.toFixed(1)} ${rodCtrlX.toFixed(1)},${rodCtrlY.toFixed(1)} ${tipX.toFixed(1)},${tipY.toFixed(1)}` });
          setAttrs(dbgLineCtrl, { points: `${tipX.toFixed(1)},${tipY.toFixed(1)} ${c1x.toFixed(1)},${c1y.toFixed(1)} ${c2x.toFixed(1)},${c2y.toFixed(1)} ${hookX.toFixed(1)},${hookY.toFixed(1)}` });
          setAttrs(dbgTipDot, { cx: tipX.toFixed(1), cy: tipY.toFixed(1) });
          setAttrs(dbgHookDot, { cx: hookX.toFixed(1), cy: hookY.toFixed(1) });
          const pMid = cubicPoint({ x: tipX, y: tipY }, { x: c1x, y: c1y }, { x: c2x, y: c2y }, { x: hookX, y: hookY }, 0.5);
          dbgLabel.textContent = `DEBUG · phase=${phase} seat=(${seatX.toFixed(0)},${seatY.toFixed(0)}) tip=(${tipX.toFixed(0)},${tipY.toFixed(0)}) lineMid=(${pMid.x.toFixed(0)},${pMid.y.toFixed(0)})`;
        }
      }

      return { svg, setTheme, setDebug, render };
    },
  });
}
