import { onBeforeUnmount, ref } from "vue";
import { stepAnalyticalSpring, type Spring1D } from "./liquid-tabs/springMotion";

export interface RectBox {
  left: number;
  top: number;
  width: number;
  height: number;
}

export type PopupMotionPhase = "closed" | "opening" | "open" | "closing";

export interface ElasticPopupSnapshot {
  phase: PopupMotionPhase;
  /** 当前弹簧进度：0=锚点按钮，1=目标菜单，>1=弹性微过冲 */
  progress: number;
  velocity: number;
  /** 外壳相对菜单定位框的几何尺寸与偏移 (px) */
  shellLeft: number;
  shellTop: number;
  shellWidth: number;
  shellHeight: number;
  shellRadius: number;
  /** 按钮暗底与菜单卡片底之间的平滑材质交接（始终维持单一连续主体） */
  anchorFaceOpacity: number;
  menuCardOpacity: number;
  /** 外壳内「三个点」锚点图标的平滑淡出/回归与精确锚定位置 */
  anchorDotsOpacity: number;
  anchorDotsBlur: number;
  anchorDotsLeft: number;
  anchorDotsTop: number;
  anchorDotsWidth: number;
  anchorDotsHeight: number;
  shadowOpacity: number;
  /** 内容层裁切路径（保持文字与图标原始尺寸不变形） */
  contentClipPath: string;
  contentOpacity: number;
  /** 是否正在动画中（静止态关闭裁切以恢复正常滚动） */
  animating: boolean;
  rafCount: number;
}

/**
 * 参考 GlassPopup (opening: 'grow') 的自然弹性节奏：
 * - 展开：k=185, c=19.6 (ω≈13.6 rad/s, ζ≈0.72) → 约 330ms 抵达轻度弹性过冲（~3.8%），约 420–450ms 自然落定；
 * - 收回：k=260, c=28.4 (ω≈16.1 rad/s, ζ≈0.88) → 约 310–340ms 平顺收回为原按钮；
 * - 主导伸展轴率先展开（lead=1.55），另一轴略晚跟进（follow=1.35）；
 * - 当菜单与按钮共角锚定时，线性插值天然锁定锚点角 0px 不动，仅朝目标方向生长与过冲。
 */
const MENU_SPRING = {
  openK: 185,
  openC: 19.6,
  closeK: 260,
  closeC: 28.4,
  lead: 1.55,
  follow: 1.35,
  roundRatio: 0.34,
  roundFrom: 0.35,
  roundUntil: 0.82,
  anchorFaceFrom: 0.02,
  anchorFaceTo: 0.34,
  dotsFrom: 0.03,
  dotsTo: 0.28,
  dotsMaxBlur: 2.4,
  contentFrom: 0.28,
  contentTo: 0.82,
  closeFadeSec: 0.1,
  anchorRadius: 6,
  menuRadius: 10,
} as const;

const lerp = (a: number, b: number, t: number) => a + (b - a) * t;
const clamp = (v: number, min = 0, max = 1) => Math.max(min, Math.min(max, v));
const smoothstep = (edge0: number, edge1: number, x: number) => {
  const t = clamp((x - edge0) / Math.max(edge1 - edge0, 1e-4));
  return t * t * (3 - 2 * t);
};

export interface ElasticPopupOptions {
  measureAnchor: () => RectBox | null;
  measureMenu: () => RectBox | null;
  onClosed?: () => void;
}

/**
 * 复用 Liquid Tabs 解析二阶弹簧的「按钮本体变形为菜单」弹性控制器：
 * - 单一连续视觉主体：初始尺寸、圆角、暗底背景与三个点图标与触发按钮完全一致，平滑变形为目标菜单；
 * - 关闭时内容先消退，外壳收回为原按钮并自然恢复三个点，再交还 DOM 按钮；
 * - 展开/收回中途反向时直接继承当前实时进度与速度，零瞬移；
 * - 静止立即停帧，尊重 prefers-reduced-motion。
 */
export function useElasticPopupMotion(options: ElasticPopupOptions) {
  const spring: Spring1D = { x: 0, v: 0 };
  let goal = 0;
  let contentOut = 0;
  let rafId = 0;
  let lastTs = 0;
  let rafCount = 0;
  let cachedAnchor: RectBox | null = null;
  let cachedMenu: RectBox | null = null;

  const snapshot = ref<ElasticPopupSnapshot>({
    phase: "closed",
    progress: 0,
    velocity: 0,
    shellLeft: 0,
    shellTop: 0,
    shellWidth: 22,
    shellHeight: 22,
    shellRadius: MENU_SPRING.anchorRadius,
    anchorFaceOpacity: 1,
    menuCardOpacity: 0,
    anchorDotsOpacity: 1,
    anchorDotsBlur: 0,
    anchorDotsLeft: 0,
    anchorDotsTop: 0,
    anchorDotsWidth: 22,
    anchorDotsHeight: 22,
    shadowOpacity: 0,
    contentClipPath: "none",
    contentOpacity: 0,
    animating: false,
    rafCount: 0,
  });

  function isReducedMotion(): boolean {
    return typeof window !== "undefined" && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
  }

  function stopRaf() {
    if (rafId !== 0) {
      cancelAnimationFrame(rafId);
      rafId = 0;
    }
  }

  function refreshBoxes() {
    const a = options.measureAnchor();
    const m = options.measureMenu();
    if (a && a.width > 0 && a.height > 0) cachedAnchor = a;
    if (m && m.width > 0 && m.height > 0) cachedMenu = m;
  }

  function computeFrame(animating: boolean) {
    const c = cachedMenu;
    const a = cachedAnchor;
    const p = spring.x;
    const clamped = clamp(p, 0, 1);

    if (!c || !a) {
      snapshot.value = {
        phase: goal > 0.5 ? (animating ? "opening" : "open") : animating ? "closing" : "closed",
        progress: Number(p.toFixed(4)),
        velocity: Number(spring.v.toFixed(2)),
        shellLeft: 0,
        shellTop: 0,
        shellWidth: c?.width ?? 22,
        shellHeight: c?.height ?? 22,
        shellRadius: goal > 0.5 ? MENU_SPRING.menuRadius : MENU_SPRING.anchorRadius,
        anchorFaceOpacity: 1 - clamped,
        menuCardOpacity: clamped,
        anchorDotsOpacity: 1 - clamped,
        anchorDotsBlur: 0,
        anchorDotsLeft: 0,
        anchorDotsTop: 0,
        anchorDotsWidth: a?.width ?? 22,
        anchorDotsHeight: a?.height ?? 22,
        shadowOpacity: clamped,
        contentClipPath: "none",
        contentOpacity: contentOut,
        animating,
        rafCount,
      };
      return;
    }

    // 静止完全展开：恢复精确目标矩形并解除 clip-path，保留正常内部滚动
    if (!animating && goal > 0.5) {
      snapshot.value = {
        phase: "open",
        progress: 1,
        velocity: 0,
        shellLeft: 0,
        shellTop: 0,
        shellWidth: c.width,
        shellHeight: c.height,
        shellRadius: MENU_SPRING.menuRadius,
        anchorFaceOpacity: 0,
        menuCardOpacity: 1,
        anchorDotsOpacity: 0,
        anchorDotsBlur: 0,
        anchorDotsLeft: a.left - c.left,
        anchorDotsTop: a.top - c.top,
        anchorDotsWidth: a.width,
        anchorDotsHeight: a.height,
        shadowOpacity: 1,
        contentClipPath: "none",
        contentOpacity: 1,
        animating: false,
        rafCount,
      };
      return;
    }

    // 判定主导伸展轴：菜单相对按钮高度增幅更大时纵向率先伸展，宽度更大时横向率先伸展
    const apartY = c.top >= a.top + a.height - 0.5 || c.top + c.height <= a.top + 0.5;
    const apartX = c.left >= a.left + a.width - 0.5 || c.left + c.width <= a.left + 0.5;
    const deltaW = Math.abs(c.width - a.width);
    const deltaH = Math.abs(c.height - a.height);
    const alongY = apartY === apartX ? deltaH >= deltaW : apartY;

    // 超过 1.0 时保留弹簧自然轻微过冲与回弹（锚点角仍被线性插值严格锁死）
    const easeAxis = (leads: boolean) =>
      p >= 1
        ? p
        : leads
          ? 1 - Math.pow(1 - clamped, MENU_SPRING.lead)
          : Math.pow(clamped, MENU_SPRING.follow);

    const px = easeAxis(!alongY);
    const py = easeAxis(alongY);

    const aCx = a.left + a.width / 2;
    const aCy = a.top + a.height / 2;
    const cCx = c.left + c.width / 2;
    const cCy = c.top + c.height / 2;

    const hx = Math.max(2, lerp(a.width / 2, c.width / 2, px));
    const hy = Math.max(2, lerp(a.height / 2, c.height / 2, py));
    const cx = lerp(aCx, cCx, px);
    const cy = lerp(aCy, cCy, py);

    const shellLeft = cx - hx - c.left;
    const shellTop = cy - hy - c.top;
    const shellWidth = hx * 2;
    const shellHeight = hy * 2;

    // 圆角从原按钮 6px 柔和过渡，途中微润，落定收敛至 10px
    const halfMin = Math.min(hx, hy);
    const baseRadius = lerp(
      Math.min(MENU_SPRING.anchorRadius, a.width / 2, a.height / 2),
      MENU_SPRING.menuRadius,
      clamped,
    );
    const softRound = Math.min(halfMin, Math.max(baseRadius, 2 * MENU_SPRING.roundRatio * halfMin));
    const shellRadius = Math.min(
      halfMin,
      lerp(baseRadius, softRound, 1 - smoothstep(MENU_SPRING.roundFrom, MENU_SPRING.roundUntil, clamped)),
    );

    // 单一主体表面材质与三个点图标平滑交接
    const faceMorph = smoothstep(MENU_SPRING.anchorFaceFrom, MENU_SPRING.anchorFaceTo, clamped);
    const dotsAway = smoothstep(MENU_SPRING.dotsFrom, MENU_SPRING.dotsTo, clamped);

    // 三个点图标锁定在原按钮视口坐标处，避免起跳/落位时出现哪怕 1px 偏移
    const anchorDotsLeft = a.left - c.left - shellLeft;
    const anchorDotsTop = a.top - c.top - shellTop;

    // 菜单内容保持 100% 原始尺寸不变形，仅按当前外壳轮廓实时裁切浮现
    const clipTop = Math.max(0, shellTop);
    const clipRight = Math.max(0, c.width - (shellLeft + shellWidth));
    const clipBottom = Math.max(0, c.height - (shellTop + shellHeight));
    const clipLeft = Math.max(0, shellLeft);
    const needClip = clipTop > 0.3 || clipRight > 0.3 || clipBottom > 0.3 || clipLeft > 0.3;
    const contentClipPath = needClip
      ? `inset(${clipTop.toFixed(1)}px ${clipRight.toFixed(1)}px ${clipBottom.toFixed(1)}px ${clipLeft.toFixed(1)}px round ${shellRadius.toFixed(1)}px)`
      : "none";

    snapshot.value = {
      phase: goal > 0.5 ? (animating ? "opening" : "open") : animating ? "closing" : "closed",
      progress: Number(p.toFixed(4)),
      velocity: Number(spring.v.toFixed(2)),
      shellLeft,
      shellTop,
      shellWidth,
      shellHeight,
      shellRadius,
      anchorFaceOpacity: Number((1 - faceMorph).toFixed(3)),
      menuCardOpacity: Number(smoothstep(0.02, 0.28, clamped).toFixed(3)),
      anchorDotsOpacity: Number((1 - dotsAway).toFixed(3)),
      anchorDotsBlur: Number((MENU_SPRING.dotsMaxBlur * dotsAway).toFixed(2)),
      anchorDotsLeft,
      anchorDotsTop,
      anchorDotsWidth: a.width,
      anchorDotsHeight: a.height,
      shadowOpacity: Number(smoothstep(0.08, 0.58, clamped).toFixed(3)),
      contentClipPath,
      contentOpacity: Number(contentOut.toFixed(3)),
      animating,
      rafCount,
    };
  }

  function wake() {
    if (rafId !== 0) return;
    lastTs = performance.now();
    rafId = requestAnimationFrame(tick);
  }

  function tick(now: number) {
    rafId = 0;
    const rawDt = (now - lastTs) / 1000;
    lastTs = now;
    const dt = Math.min(Math.max(rawDt, 1 / 240), 1 / 24);
    rafCount++;

    refreshBoxes();

    const opening = goal > 0.5;
    const k = opening ? MENU_SPRING.openK : MENU_SPRING.closeK;
    const c = opening ? MENU_SPRING.openC : MENU_SPRING.closeC;
    const moving = stepAnalyticalSpring(spring, goal, k, c, 1.0, dt, 0.0025, 0.02);

    const follows = smoothstep(MENU_SPRING.contentFrom, MENU_SPRING.contentTo, clamp(spring.x));
    if (opening) {
      contentOut = follows;
    } else {
      // 关闭时内容先平滑消退，随后外壳从容收回为原按钮并恢复三个点
      contentOut = Math.min(follows, Math.max(0, contentOut - dt / MENU_SPRING.closeFadeSec));
    }

    if (!opening && spring.x <= 0.012 && Math.abs(spring.v) <= 0.16) {
      spring.x = 0;
      spring.v = 0;
      contentOut = 0;
      computeFrame(false);
      options.onClosed?.();
      return;
    }

    if (!moving && opening) {
      spring.x = 1;
      spring.v = 0;
      contentOut = 1;
      computeFrame(false);
      return;
    }

    computeFrame(true);
    rafId = requestAnimationFrame(tick);
  }

  function setOpen(nextOpen: boolean) {
    refreshBoxes();
    goal = nextOpen ? 1 : 0;

    if (isReducedMotion()) {
      stopRaf();
      spring.x = goal;
      spring.v = 0;
      contentOut = goal;
      computeFrame(false);
      if (!nextOpen) {
        options.onClosed?.();
      }
      return;
    }

    if (nextOpen) {
      if (snapshot.value.phase === "closed") {
        spring.x = 0;
        spring.v = 0;
        contentOut = 0;
      }
      computeFrame(true);
      wake();
    } else {
      if (snapshot.value.phase === "closed" && spring.x <= 0.001) {
        options.onClosed?.();
        return;
      }
      computeFrame(true);
      wake();
    }
  }

  function syncGeometry() {
    refreshBoxes();
    computeFrame(rafId !== 0);
  }

  onBeforeUnmount(() => {
    stopRaf();
  });

  return {
    snapshot,
    setOpen,
    syncGeometry,
    stop: stopRaf,
  };
}
