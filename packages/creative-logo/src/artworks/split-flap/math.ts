/**
 * 06 — Split-Flap / 机械翻页牌 纯数学与确定性翻片调度引擎（框架无关）
 *
 * 严格模拟真实机械翻页装置：
 * - 每个模块拥有固定序列滚轮（A–Z、0–9 及 4 种程序化媒体符号）
 * - 每次翻片沿中央水平转轴做 0 -> π 投影翻转：
 *   - 0..π/2 显示旧字符上半片（scaleY = cos θ）并逐渐暴露新字符上半片
 *   - θ ≈ π/2 显示翻片物理侧边厚度条
 *   - π/2..π 显示新字符下半片（scaleY = -cos θ）并逐渐覆盖旧字符下半片
 * - 入场错落翻动（2.5~4s）与点击波浪刷新均完全确定性可复现，供 renderAt(t) 与单元测试共享
 */

import { clamp } from "../../core/geometry";

export type MediaGlyphId = "SYM_NOTE" | "SYM_FILM" | "SYM_IMAGE" | "SYM_LINK";
export type SplitFlapGlyph = string | MediaGlyphId;

/** 机械滚轮上固定排布的字符与程序化媒体符号表 */
export const SPLIT_FLAP_WHEEL: readonly SplitFlapGlyph[] = [
  "A", "B", "C", "D", "E", "F", "G", "H", "I", "J", "K", "L", "M",
  "N", "O", "P", "Q", "R", "S", "T", "U", "V", "W", "X", "Y", "Z",
  "0", "1", "2", "3", "4", "5", "6", "7", "8", "9",
  "SYM_NOTE", "SYM_FILM", "SYM_IMAGE", "SYM_LINK",
] as const;

export const SPLIT_FLAP_LAYOUT = {
  viewBox: { width: 600, height: 200 },
  cardWidth: 35,
  halfHeight: 34,
  cardHeight: 68,
  splitGap: 1.5,
  moduleGap: 7,
  wordGap: 38,
  axleY: 102,
  topRailY: 54,
  railY: 151,
  /** 12 个独立翻页模块的目标字母（MEDIA + FETCHER，词间留白无空白模块） */
  defaultLetters: ["M", "E", "D", "I", "A", "F", "E", "T", "C", "H", "E", "R"] as readonly string[],
  /** 两个单词的分割索引（前 5 个为 MEDIA，后 7 个为 FETCHER） */
  wordBreakIndex: 5,
} as const;

export interface ModuleSlotGeometry {
  readonly index: number;
  readonly targetChar: SplitFlapGlyph;
  readonly x: number;
  readonly y: number;
  readonly cx: number;
  readonly axleY: number;
  readonly width: number;
  readonly height: number;
  readonly halfHeight: number;
}

export interface FlapStep {
  readonly fromChar: SplitFlapGlyph;
  readonly toChar: SplitFlapGlyph;
  readonly startTime: number;
  readonly duration: number;
  readonly endTime: number;
}

export interface ModuleSchedule {
  readonly index: number;
  readonly initialChar: SplitFlapGlyph;
  readonly targetChar: SplitFlapGlyph;
  readonly steps: readonly FlapStep[];
  readonly endTime: number;
}

export interface SplitFlapModulePose {
  /** 上半静止底片显示的字符 */
  readonly staticTopChar: SplitFlapGlyph;
  /** 下半静止底片显示的字符 */
  readonly staticBottomChar: SplitFlapGlyph;
  /** 是否正处于翻片运动中 */
  readonly isFlipping: boolean;
  /** 正在翻转中的卡片所显示的字符（上半程为旧字符，下半程为新字符） */
  readonly flapChar: SplitFlapGlyph;
  /** 翻转卡片面：top（0..π/2）或 bottom（π/2..π） */
  readonly flapHalf: "top" | "bottom";
  /** 翻转角度 θ ∈ [0, π] */
  readonly angleRad: number;
  /** 垂直投影缩放系数 |cos θ| ∈ [0, 1] */
  readonly scaleY: number;
  /** 接近水平位置时的卡片侧边厚度可见强度 ∈ [0, 1] */
  readonly edgeVisibility: number;
  /** 翻片表面与下方投影阴影强度 ∈ [0, 1] */
  readonly flapShade: number;
  readonly lowerCastShadow: number;
  /** 落片瞬间的轻微机械重力回弹偏移（px） */
  readonly settleBumpY: number;
  /** 侧面轮盘同步累积旋转角（deg） */
  readonly drumAngleDeg: number;
}

/** 根据目标字符列表计算所有独立模块的精确水平与垂直坐标（整体居中于 600×200） */
export function computeSplitFlapSlots(
  letters: readonly string[],
  wordBreakIndex: number,
): readonly ModuleSlotGeometry[] {
  const { viewBox, cardWidth, cardHeight, halfHeight, moduleGap, wordGap, axleY } = SPLIT_FLAP_LAYOUT;
  const n = letters.length;
  if (n === 0) return [];

  const hasBreak = wordBreakIndex > 0 && wordBreakIndex < n;
  let totalWidth = n * cardWidth + Math.max(0, n - 1) * moduleGap;
  if (hasBreak) {
    totalWidth += wordGap - moduleGap;
  }

  let cursorX = (viewBox.width - totalWidth) * 0.5;
  const topY = axleY - halfHeight;
  const slots: ModuleSlotGeometry[] = [];

  for (let i = 0; i < n; i++) {
    if (hasBreak && i === wordBreakIndex) {
      cursorX += wordGap - moduleGap;
    }
    slots.push({
      index: i,
      targetChar: letters[i] ?? " ",
      x: cursorX,
      y: topY,
      cx: cursorX + cardWidth * 0.5,
      axleY,
      width: cardWidth,
      height: cardHeight,
      halfHeight,
    });
    cursorX += cardWidth + moduleGap;
  }

  return slots;
}

/** 构造确定性、可复现的翻片序列（支持入场错落锁定与点击波浪刷新两种模式） */
export function buildSplitFlapSchedules(
  targetChars: readonly SplitFlapGlyph[],
  mode: "entrance" | "interaction",
): { readonly schedules: readonly ModuleSchedule[]; readonly totalDuration: number } {
  const wheelLen = SPLIT_FLAP_WHEEL.length;
  const mediaCycle: readonly MediaGlyphId[] = ["SYM_NOTE", "SYM_FILM", "SYM_IMAGE", "SYM_LINK"];
  const schedules: ModuleSchedule[] = [];
  let maxEnd = 0;

  for (let i = 0; i < targetChars.length; i++) {
    const target = targetChars[i] ?? "A";
    const targetIdx = Math.max(0, SPLIT_FLAP_WHEEL.indexOf(target));

    const startDelay = mode === "entrance" ? 0.08 + i * 0.085 : 0.04 + i * 0.068;
    const flipCount =
      mode === "entrance"
        ? 5 + ((i * 3 + 2) % 5) // 每个字母 5~9 次错落翻动，节奏自然
        : 3 + (i % 2); // 点击触发 3~4 次轻快波浪刷新

    // 构造固定可复现的翻片序列（经过媒体符号、数字与字母，最终锁定目标字符）
    const sequence: SplitFlapGlyph[] = [];
    if (mode === "interaction") {
      // 点击刷新时从当前已锁定的目标字符出发
      sequence.push(target);
      sequence.push(mediaCycle[i % mediaCycle.length]!);
      for (let k = 1; k < flipCount - 1; k++) {
        sequence.push(SPLIT_FLAP_WHEEL[(targetIdx + 5 * k + i * 3) % wheelLen]!);
      }
      sequence.push(target);
    } else {
      for (let k = flipCount; k >= 1; k--) {
        if (k === flipCount - 1) {
          sequence.push(mediaCycle[i % mediaCycle.length]!);
        } else {
          const idx = (targetIdx - k * 3 - i * 2 + wheelLen * 10) % wheelLen;
          sequence.push(SPLIT_FLAP_WHEEL[idx]!);
        }
      }
      sequence.push(target);
    }

    const steps: FlapStep[] = [];
    let cursor = startDelay;
    for (let s = 0; s < sequence.length - 1; s++) {
      const remaining = sequence.length - 1 - s;
      // 末两片略微放慢，呈现真实机械减速锁定感
      const dur =
        mode === "entrance"
          ? remaining === 1
            ? 0.27
            : remaining === 2
              ? 0.21
              : 0.165
          : remaining === 1
            ? 0.24
            : 0.165;
      steps.push({
        fromChar: sequence[s]!,
        toChar: sequence[s + 1]!,
        startTime: cursor,
        duration: dur,
        endTime: cursor + dur,
      });
      cursor += dur + 0.012;
    }

    const endTime = steps.length > 0 ? steps[steps.length - 1]!.endTime + 0.12 : startDelay;
    maxEnd = Math.max(maxEnd, endTime);
    schedules.push({
      index: i,
      initialChar: sequence[0] ?? target,
      targetChar: target,
      steps,
      endTime,
    });
  }

  return {
    schedules,
    totalDuration: Number((maxEnd + 0.12).toFixed(2)),
  };
}

/**
 * 翻片物理重力角曲线：前半程绕轴加速倾倒，过水平线后受重力加速拍落
 */
function flipAngleEase(uRaw: number): number {
  const u = clamp(uRaw, 0, 1);
  if (u < 0.5) {
    const x = u * 2;
    return 0.5 * (x * x * 0.72 + x * 0.28);
  }
  const x = (u - 0.5) * 2;
  return 0.5 + 0.5 * (1 - Math.pow(1 - x, 1.85));
}

/** 求解单个翻页模块在任意时刻 t 的精确 2.5D 物理姿态 */
export function evaluateSplitFlapModule(
  schedule: ModuleSchedule,
  t: number,
  settled: boolean,
): SplitFlapModulePose {
  const degPerStep = 24;

  if (settled || schedule.steps.length === 0) {
    return {
      staticTopChar: schedule.targetChar,
      staticBottomChar: schedule.targetChar,
      isFlipping: false,
      flapChar: schedule.targetChar,
      flapHalf: "top",
      angleRad: 0,
      scaleY: 1,
      edgeVisibility: 0,
      flapShade: 0,
      lowerCastShadow: 0,
      settleBumpY: 0,
      drumAngleDeg: schedule.steps.length * degPerStep,
    };
  }

  const first = schedule.steps[0]!;
  if (t <= first.startTime) {
    return {
      staticTopChar: schedule.initialChar,
      staticBottomChar: schedule.initialChar,
      isFlipping: false,
      flapChar: schedule.initialChar,
      flapHalf: "top",
      angleRad: 0,
      scaleY: 1,
      edgeVisibility: 0,
      flapShade: 0,
      lowerCastShadow: 0,
      settleBumpY: 0,
      drumAngleDeg: 0,
    };
  }

  for (let i = 0; i < schedule.steps.length; i++) {
    const step = schedule.steps[i]!;
    if (t >= step.startTime && t <= step.endTime) {
      const rawU = clamp((t - step.startTime) / Math.max(0.001, step.duration), 0, 1);
      const angleNorm = flipAngleEase(rawU);
      const angleRad = angleNorm * Math.PI;
      const cosA = Math.cos(angleRad);
      const isTopHalf = angleRad <= Math.PI * 0.5;
      const scaleY = Math.abs(cosA);
      // 接近 90° 水平姿态时显现卡片物理侧边厚度
      const edgeVisibility = clamp(1 - scaleY / 0.22, 0, 1);
      const flapShade = isTopHalf ? (1 - scaleY) * 0.42 : (1 - scaleY) * 0.28;
      const lowerCastShadow = isTopHalf ? (1 - scaleY) * 0.24 : scaleY * 0.34;
      const drumAngleDeg = (i + angleNorm) * degPerStep;

      return {
        staticTopChar: step.toChar,
        staticBottomChar: step.fromChar,
        isFlipping: true,
        flapChar: isTopHalf ? step.fromChar : step.toChar,
        flapHalf: isTopHalf ? "top" : "bottom",
        angleRad,
        scaleY,
        edgeVisibility,
        flapShade,
        lowerCastShadow,
        settleBumpY: 0,
        drumAngleDeg,
      };
    }

    // 落在两片之间或最后一片落地后的短暂机械回弹期
    const next = schedule.steps[i + 1];
    if (t > step.endTime && (!next || t < next.startTime)) {
      const afterLanding = t - step.endTime;
      const bump =
        afterLanding < 0.11
          ? Math.sin((afterLanding / 0.11) * Math.PI) * 1.15 * (1 - afterLanding / 0.11)
          : 0;
      return {
        staticTopChar: step.toChar,
        staticBottomChar: step.toChar,
        isFlipping: false,
        flapChar: step.toChar,
        flapHalf: "bottom",
        angleRad: Math.PI,
        scaleY: 1,
        edgeVisibility: 0,
        flapShade: 0,
        lowerCastShadow: 0,
        settleBumpY: bump,
        drumAngleDeg: (i + 1) * degPerStep,
      };
    }
  }

  return {
    staticTopChar: schedule.targetChar,
    staticBottomChar: schedule.targetChar,
    isFlipping: false,
    flapChar: schedule.targetChar,
    flapHalf: "top",
    angleRad: 0,
    scaleY: 1,
    edgeVisibility: 0,
    flapShade: 0,
    lowerCastShadow: 0,
    settleBumpY: 0,
    drumAngleDeg: schedule.steps.length * degPerStep,
  };
}
