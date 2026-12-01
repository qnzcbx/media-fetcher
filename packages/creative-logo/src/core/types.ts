/**
 * Creative Logo Lab — 核心类型定义（严格 TypeScript，零框架依赖）
 */

export type ThemeMode = "light" | "dark";

export type AnimationPhase = "entrance" | "idle" | "interaction";

export type ArtworkId =
  | "film-projector"
  | "media-fishing"
  | "mechanical-logo"
  | "handwriting"
  | "botanical-logo"
  | "split-flap"
  | "signal-capture"
  | "darkroom-print"
  | "origami-courier";

export interface Point2D {
  readonly x: number;
  readonly y: number;
}

export interface Rect2D {
  readonly x: number;
  readonly y: number;
  readonly width: number;
  readonly height: number;
}

export interface BoundingBox extends Rect2D {
  readonly right: number;
  readonly bottom: number;
  readonly cx: number;
  readonly cy: number;
}

export interface ViewBoxSize {
  readonly width: number;
  readonly height: number;
}

/** 品牌字标基础配置：支持无重构替换品牌文案与字体设置 */
export interface BrandConfig {
  readonly name: string;
  readonly subtitle: string;
  readonly viewBox: ViewBoxSize;
  readonly scriptFont: string;
  readonly displayFont: string;
  readonly geometricFont: string;
  readonly monoFont: string;
  readonly letterSpacing: number;
  readonly baseline: number;
}

export interface AnchorLayoutOptions {
  readonly fontSize?: number;
  readonly baseline?: number;
  readonly centerX?: number;
  readonly charWidthRatio?: number;
  readonly measuredBox?: Rect2D;
}

export interface SeatAnchor extends Point2D {
  readonly charIndex: number;
}

/** 轻量 Logo Anchors（字标锚点）模型 */
export interface LogoAnchors {
  readonly name: string;
  readonly chars: readonly string[];
  readonly viewBox: ViewBoxSize;
  readonly baseline: number;
  readonly capLine: number;
  readonly xHeightLine: number;
  readonly descenderLine: number;
  readonly box: BoundingBox;
  readonly seat: SeatAnchor;
  readonly gapBay: Point2D;
  readonly leftHub: Point2D;
  readonly rightHub: Point2D;
  readonly charX: (index: number) => number;
}

/** 齿轮程序化几何规格 */
export interface GearGeometry {
  readonly d: string;
  readonly teeth: number;
  readonly module: number;
  readonly pitchRadius: number;
  readonly outerRadius: number;
  readonly rootRadius: number;
}

/** 解析曲柄滑块求解结果（支持水平与竖直滑轨） */
export interface SliderCrankSolution {
  readonly crankPin: Point2D;
  readonly sliderPin: Point2D;
  readonly rodAngleRad: number;
  readonly rodLength: number;
}

/** 渲染帧输入上下文（供确定性 renderAt(t) 与实时动画共享） */
export interface RenderContext {
  readonly t: number;
  readonly totalTime: number;
  readonly phase: AnimationPhase;
  readonly quiet: boolean;
  readonly reducedMotion: boolean;
  readonly debug: boolean;
  readonly theme: ThemeMode;
  readonly interactionCount: number;
}

export interface ArtworkBuildContext {
  readonly brand: BrandConfig;
  readonly theme: ThemeMode;
  readonly debug: boolean;
}

export interface ArtworkMountHandle {
  readonly svg: SVGSVGElement;
  readonly setTheme?: (theme: ThemeMode) => void;
  readonly setDebug?: (debug: boolean) => void;
  readonly render: (ctx: RenderContext) => void;
  readonly destroy?: () => void;
}

export type ArtworkIdleMode = "continuous" | "static-after-entrance";

export type ArtworkResumePolicy = "continue" | "replay-entrance";

/** 作品独立的动画与恢复策略（避免强制所有作品共用同一循环模式） */
export interface ArtworkAnimationPolicy {
  /** 静息态策略：continuous 保持持续静息运动；static-after-entrance 入场完成后静止并停止 RAF */
  readonly idleMode: ArtworkIdleMode;
  /** 正式使用时的默认循环策略（例如 Handwriting 默认 false，仅书写一次） */
  readonly defaultLoop: boolean;
  /** 从 Suspended / 窗口隐藏恢复时的默认策略 */
  readonly resumePolicy: ArtworkResumePolicy;
}

export interface ArtworkResumeOptions {
  /** 宿主可选显式覆盖：恢复时是否重播入场动画 */
  readonly replayEntrance?: boolean;
}

export interface ArtworkSpec {
  readonly id: ArtworkId;
  readonly title: string;
  readonly subtitle: string;
  readonly description: string;
  readonly policy?: Partial<ArtworkAnimationPolicy>;
  readonly entranceDuration?: number;
  readonly interactionDuration?: number;
  readonly interactionTriggersEntrance?: boolean;
  readonly loopReplaysEntrance?: boolean;
  readonly loopPause?: number;
  readonly build: (container: HTMLElement, ctx: ArtworkBuildContext) => ArtworkMountHandle;
}

export interface ArtworkMountOptions {
  readonly brand?: Partial<BrandConfig>;
  readonly theme?: ThemeMode;
  readonly width?: number;
  readonly height?: number;
  readonly speed?: number;
  readonly loop?: boolean;
  readonly debug?: boolean;
  readonly quiet?: boolean;
  readonly reducedMotion?: boolean;
  readonly autoplay?: boolean;
}

export interface RenderAtOptions {
  readonly phase?: AnimationPhase;
  readonly totalTime?: number;
  readonly theme?: ThemeMode;
  readonly debug?: boolean;
  readonly quiet?: boolean;
  readonly reducedMotion?: boolean;
  readonly interactionCount?: number;
}

export interface ArtworkRuntimeState {
  readonly theme: ThemeMode;
  readonly width: number;
  readonly height: number;
  readonly speed: number;
  readonly loop: boolean;
  readonly debug: boolean;
  readonly quiet: boolean;
  readonly reducedMotion: boolean;
  readonly playing: boolean;
  readonly suspended: boolean;
  readonly rafActive: boolean;
  readonly phase: AnimationPhase;
  readonly time: number;
  readonly totalTime: number;
  readonly interactionCount: number;
  readonly policy: ArtworkAnimationPolicy;
  readonly brand: BrandConfig;
}

/** 统一类型化作品实例公开接口（框架无关，预留未来宿主入场/离场/窗口恢复与交互控制） */
export interface ArtworkInstance {
  readonly id: ArtworkId;
  readonly title: string;
  readonly subtitle: string;
  readonly description: string;
  readonly policy: ArtworkAnimationPolicy;
  mount(container: HTMLElement, options?: ArtworkMountOptions): ArtworkInstance;
  play(): void;
  pause(): void;
  replay(): void;
  /** 宿主入场触发（播放入场动画；减弱动态下直接呈现终态） */
  enter(): void;
  /** 宿主离场触发（进入 Suspended 状态并停止动画循环） */
  leave(): void;
  /** 显式挂起（进入 Suspended 状态并彻底停止 RAF） */
  suspend(): void;
  /** 窗口恢复 / 解除挂起（依据作品自身 resumePolicy 继续运动或重播入场） */
  resume(options?: ArtworkResumeOptions): void;
  /** 触发作品专属互动动作 */
  triggerInteraction(): void;
  setBrand(brandPatch: Partial<BrandConfig>): void;
  setTheme(theme: ThemeMode): void;
  setSize(width: number, height?: number): void;
  setSpeed(speed: number): void;
  setLoop(loop: boolean): void;
  setDebug(debug: boolean): void;
  setQuiet(quiet: boolean): void;
  setReducedMotion(reduced: boolean): void;
  renderAt(t: number, opts?: RenderAtOptions): void;
  getState(): ArtworkRuntimeState;
  destroy(): void;
}

export interface ArtworkCatalogItem {
  readonly id: ArtworkId;
  readonly num: string;
  readonly title: string;
  readonly zh: string;
  readonly hint: string;
  readonly factory: () => ArtworkInstance;
}
