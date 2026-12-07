export type MotionState = "idle" | "press" | "travel" | "drag" | "settle" | "cancel";

export interface LiquidGlassParams {
  /** 弹簧刚度 k (N/m) */
  stiffness: number;
  /** 弹簧阻尼 c (N·s/m) */
  damping: number;
  /** 等效质量 m (kg) */
  mass: number;
  /** 速度方向拉伸系数 */
  stretchStrength: number;
  /** 移动期轻浮高度 (px) */
  liftDistance: number;
  /** 移动态玻璃通透度（越低越清澈，用于降级路线 B 与光学边缘微调） */
  glassOpacity: number;
  /** 折射与模糊强度倍率 */
  refractionStrength: number;
  /** 菲涅尔边缘高光强度倍率 */
  rimLightStrength: number;
}

export const RECOMMENDED_PARAMS: LiquidGlassParams = {
  stiffness: 240,
  damping: 22.5,
  mass: 1.0,
  stretchStrength: 0.85,
  liftDistance: 2.0,
  glassOpacity: 0.36,
  refractionStrength: 1.0,
  rimLightStrength: 1.0,
};

export interface Spring1D {
  x: number;
  v: number;
}

/**
 * 闭式解析二阶阻尼谐振子：m * x'' + c * x' + k * (x - target) = 0
 * 在 60Hz / 120Hz / 144Hz 或偶发掉帧时无条件数值稳定。
 */
export function stepAnalyticalSpring(
  s: Spring1D,
  target: number,
  k: number,
  c: number,
  m: number,
  dt: number,
  posEps = 0.04,
  velEps = 0.2,
): boolean {
  const safeM = Math.max(0.1, m);
  const safeK = Math.max(10, k);
  const safeC = Math.max(1, c);
  const omega = Math.sqrt(safeK / safeM);
  const zeta = safeC / (2 * Math.sqrt(safeK * safeM));
  const d = s.x - target;

  if (zeta >= 0.9995) {
    const b = s.v + omega * d;
    const e = Math.exp(-omega * dt);
    s.x = target + (d + b * dt) * e;
    s.v = (s.v - omega * b * dt) * e;
  } else {
    const wd = omega * Math.sqrt(1 - zeta * zeta);
    const b = (s.v + zeta * omega * d) / wd;
    const e = Math.exp(-zeta * omega * dt);
    const cos = Math.cos(wd * dt);
    const sin = Math.sin(wd * dt);
    const offset = (d * cos + b * sin) * e;
    s.x = target + offset;
    s.v = e * wd * (b * cos - d * sin) - zeta * omega * offset;
  }

  const settled = Math.abs(s.x - target) < posEps && Math.abs(s.v) < velEps;
  if (settled) {
    s.x = target;
    s.v = 0;
  }
  return !settled;
}

export interface LensSnapshot {
  state: MotionState;
  x: number;
  y: number;
  width: number;
  height: number;
  velocityX: number;
  scaleX: number;
  scaleY: number;
  liftY: number;
  /** 0 = 静止胶囊材质，1 = 飞行/拖拽通透玻璃 */
  clarity: number;
  /** 0..1 落地瞬态边缘微光 */
  landingFlash: number;
  activeFrame: boolean;
  rafCount: number;
}

export interface TabBox {
  id: string;
  left: number;
  top: number;
  width: number;
  height: number;
}

/**
 * 路线 C（Optical Glass）与路线 B（Spring Glass 降级）共用的物理控制器：
 * - 普通点击无论快按/慢按均从当前实时位置与速度连续弹跳；
 * - 快速连点与中途反向无缝继承当前实时速度；
 * - 静止或页面不可见时立即停止 requestAnimationFrame。
 */
export class SpringLensController {
  private sx: Spring1D = { x: 2, v: 0 };
  private sw: Spring1D = { x: 48, v: 0 };
  private sy: Spring1D = { x: 2, v: 0 };
  private sh: Spring1D = { x: 24, v: 0 };
  private sClarity: Spring1D = { x: 0, v: 0 };
  private sPress: Spring1D = { x: 0, v: 0 };

  private target: TabBox | null = null;
  private initialized = false;
  private state: MotionState = "idle";
  private rafId = 0;
  private lastTs = 0;
  private rafCount = 0;
  private flashStart = -1;
  private wasTraveling = false;
  private reducedMotion = false;
  private pageHidden = false;
  private dragOffsetX: number | null = null;
  private dragWidth = 48;

  private params: LiquidGlassParams = { ...RECOMMENDED_PARAMS };
  private onUpdate: (snap: LensSnapshot) => void;

  constructor(onUpdate: (snap: LensSnapshot) => void) {
    this.onUpdate = onUpdate;
    if (typeof window !== "undefined") {
      this.reducedMotion = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    }
  }

  setReducedMotion(v: boolean) {
    this.reducedMotion = v;
    if (v && this.target) {
      this.snapTo(this.target);
    }
  }

  setPageHidden(hidden: boolean) {
    this.pageHidden = hidden;
    if (hidden) {
      this.stopRaf();
    } else if (this.state !== "idle") {
      this.wake();
    }
  }

  setParams(next: Partial<LiquidGlassParams>) {
    this.params = { ...this.params, ...next };
    this.emit(this.rafId !== 0);
  }

  /** 首次挂载、Resize 或 reduced-motion 时静默落位，不触发弹跳 */
  snapTo(box: TabBox) {
    this.target = { ...box };
    this.sx.x = box.left;
    this.sx.v = 0;
    this.sy.x = box.top;
    this.sy.v = 0;
    this.sw.x = box.width;
    this.sw.v = 0;
    this.sh.x = box.height;
    this.sh.v = 0;
    this.sClarity.x = 0;
    this.sClarity.v = 0;
    this.sPress.x = 0;
    this.sPress.v = 0;
    this.dragOffsetX = null;
    this.flashStart = -1;
    this.wasTraveling = false;
    this.state = "idle";
    this.initialized = true;
    this.stopRaf();
    this.emit(false);
  }

  /** 目标切换（点击、慢按、键盘或快速连点）：继承当前实时位置与速度 */
  setTarget(box: TabBox, opts?: { immediate?: boolean }) {
    if (!this.initialized || opts?.immediate || this.reducedMotion) {
      this.snapTo(box);
      return;
    }
    const sameTarget =
      this.target &&
      Math.abs(this.target.left - box.left) < 0.5 &&
      Math.abs(this.target.width - box.width) < 0.5 &&
      Math.abs(this.target.top - box.top) < 0.5;
    this.target = { ...box };
    if (sameTarget && this.state === "idle") {
      return;
    }
    this.dragOffsetX = null;
    this.state = "travel";
    this.wasTraveling = true;
    this.wake();
    this.emit(true);
  }

  beginPress() {
    if (this.reducedMotion || !this.initialized) return;
    if (this.state === "idle" || this.state === "settle") {
      this.state = "press";
    }
    this.wake();
    this.emit(true);
  }

  updateDrag(leftPx: number, widthPx: number, minLeft: number, maxLeft: number) {
    if (this.reducedMotion || !this.initialized) return;
    this.dragWidth = widthPx;
    let clamped = leftPx;
    if (leftPx < minLeft) {
      clamped = minLeft - Math.min(6, (minLeft - leftPx) * 0.25);
    } else if (leftPx > maxLeft) {
      clamped = maxLeft + Math.min(6, (leftPx - maxLeft) * 0.25);
    }
    this.dragOffsetX = clamped;
    this.state = "drag";
    this.wasTraveling = true;
    this.wake();
    this.emit(true);
  }

  endPressOrDrag(snapTarget?: TabBox, canceled = false) {
    this.dragOffsetX = null;
    if (snapTarget) {
      this.target = { ...snapTarget };
    }
    if (this.reducedMotion && this.target) {
      this.snapTo(this.target);
      return;
    }
    this.state = canceled ? "cancel" : "travel";
    this.wake();
    this.emit(true);
  }

  destroy() {
    this.stopRaf();
  }

  private wake() {
    if (this.pageHidden || this.rafId !== 0) return;
    this.lastTs = performance.now();
    this.rafId = requestAnimationFrame(this.tick);
  }

  private stopRaf() {
    if (this.rafId !== 0) {
      cancelAnimationFrame(this.rafId);
      this.rafId = 0;
    }
  }

  private tick = (now: number) => {
    this.rafId = 0;
    if (!this.target || this.pageHidden) return;

    const rawDt = (now - this.lastTs) / 1000;
    this.lastTs = now;
    const dt = Math.min(Math.max(rawDt, 1 / 240), 1 / 24);
    this.rafCount++;

    const isDragging = this.dragOffsetX !== null && this.state === "drag";
    const goalX = isDragging ? this.dragOffsetX! : this.target.left;
    const goalW = isDragging ? this.dragWidth : this.target.width;
    const goalY = this.target.top;
    const goalH = this.target.height;

    const k = isDragging ? 900 : this.params.stiffness;
    const c = isDragging ? 58 : this.params.damping;
    const m = this.params.mass;

    const mX = stepAnalyticalSpring(this.sx, goalX, k, c, m, dt, 0.03, 0.25);
    const mW = stepAnalyticalSpring(this.sw, goalW, k * 1.15, c * 1.05, m, dt, 0.03, 0.25);
    const mY = stepAnalyticalSpring(this.sy, goalY, k, c, m, dt, 0.03, 0.25);
    const mH = stepAnalyticalSpring(this.sh, goalH, k, c, m, dt, 0.03, 0.25);

    const dist = Math.abs(this.sx.x - goalX);
    const speed = Math.abs(this.sx.v);
    const traveling = !isDragging && (dist > Math.max(2.5, this.target.width * 0.06) || speed > 55);

    if (this.wasTraveling && !traveling && !isDragging && this.state !== "press") {
      this.flashStart = now;
      this.wasTraveling = false;
      this.state = "settle";
    }

    // 起跳时迅速化作一整块清澈玻璃（高刚度上升），落地时平顺回融静止胶囊
    const openTarget = isDragging || this.state === "press" || traveling ? 1 : 0;
    const clarityK = openTarget > 0.5 ? 420 : 210;
    const clarityC = openTarget > 0.5 ? 28 : 22;
    const pressTarget = this.state === "press" || isDragging ? 1 : 0;
    const mClarity = stepAnalyticalSpring(this.sClarity, openTarget, clarityK, clarityC, 1.0, dt, 0.004, 0.02);
    const mPress = stepAnalyticalSpring(this.sPress, pressTarget, 340, 26, 1.0, dt, 0.004, 0.02);

    let flashActive = false;
    if (this.flashStart >= 0) {
      if (now - this.flashStart < 260) {
        flashActive = true;
      } else {
        this.flashStart = -1;
      }
    }

    const moving =
      mX || mW || mY || mH || mClarity || mPress || flashActive || isDragging || this.state === "press";
    if (!moving) {
      this.state = "idle";
      this.emit(false, now);
      return;
    }

    this.emit(true, now);
    this.rafId = requestAnimationFrame(this.tick);
  };

  private computeLandingFlash(now: number): number {
    if (this.flashStart < 0) return 0;
    const t = Math.max(0, (now - this.flashStart) / 260);
    if (t >= 1) return 0;
    if (t < 0.2) return t / 0.2;
    const decay = (t - 0.2) / 0.8;
    return (1 - decay) * (1 - decay);
  }

  private emit(activeFrame: boolean, now = performance.now()) {
    const clarity = Math.max(0, Math.min(1, this.sClarity.x));
    const pressVal = Math.max(0, Math.min(1, this.sPress.x));
    const speedNorm = Math.min(1, Math.abs(this.sx.v) / 680);
    const stretch = speedNorm * 0.16 * this.params.stretchStrength;
    // 液滴体积守恒形变：起跳轻微膨起，高速飞行顺速度方向拉伸
    const swellX = 1 + 0.065 * clarity + 0.025 * pressVal;
    const swellY = 1 + 0.13 * clarity + 0.045 * pressVal;
    const scaleX = swellX + stretch;
    const scaleY = Math.max(0.84, swellY - stretch * 0.45);
    const liftY = -(this.params.liftDistance * clarity + 0.5 * pressVal);
    const landingFlash = this.computeLandingFlash(now);

    this.onUpdate({
      state: this.state,
      x: this.sx.x,
      y: this.sy.x,
      width: this.sw.x,
      height: this.sh.x,
      velocityX: this.sx.v,
      scaleX,
      scaleY,
      liftY,
      clarity,
      landingFlash,
      activeFrame,
      rafCount: this.rafCount,
    });
  }
}
