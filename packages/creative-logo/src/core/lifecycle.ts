/**
 * 统一作品生命周期控制器（框架无关，零 Vue 依赖）：
 * 支持各作品独立动画策略（持续静息 / 入场后静止停帧）、Entrance / Idle / Interaction / Quiet / Suspended 状态、
 * 未来宿主控制接口（enter / leave / suspend / resume / triggerInteraction）、prefers-reduced-motion、
 * 确定性时间渲染 renderAt(t)，以及销毁时的 RAF 与事件监听彻底释放。
 */

import { DEFAULT_BRAND } from "./brand";
import { clamp } from "./geometry";
import type {
  AnimationPhase,
  ArtworkAnimationPolicy,
  ArtworkInstance,
  ArtworkMountHandle,
  ArtworkMountOptions,
  ArtworkResumeOptions,
  ArtworkRuntimeState,
  ArtworkSpec,
  BrandConfig,
  RenderAtOptions,
  ThemeMode,
} from "./types";

interface MutableState {
  theme: ThemeMode;
  width: number;
  height: number;
  speed: number;
  loop: boolean;
  debug: boolean;
  quiet: boolean;
  reducedMotion: boolean;
  playing: boolean;
  suspended: boolean;
  phase: AnimationPhase;
  time: number;
  totalTime: number;
  interactionCount: number;
  brand: BrandConfig;
}

const DEFAULT_POLICY: ArtworkAnimationPolicy = {
  idleMode: "continuous",
  defaultLoop: true,
  resumePolicy: "continue",
};

export function createArtworkLifecycle(spec: ArtworkSpec): ArtworkInstance {
  const policy: ArtworkAnimationPolicy = {
    idleMode: spec.policy?.idleMode ?? DEFAULT_POLICY.idleMode,
    defaultLoop: spec.policy?.defaultLoop ?? DEFAULT_POLICY.defaultLoop,
    resumePolicy: spec.policy?.resumePolicy ?? DEFAULT_POLICY.resumePolicy,
  };

  let hostEl: HTMLElement | null = null;
  let svgRoot: SVGSVGElement | null = null;
  let rafId = 0;
  let lastFrameMs = 0;
  let destroyed = false;
  let hostSuspended = false;
  let documentHidden = false;

  const state: MutableState = {
    theme: "light",
    width: 600,
    height: 200,
    speed: 1,
    loop: policy.defaultLoop,
    debug: false,
    quiet: false,
    reducedMotion: false,
    playing: true,
    suspended: false,
    phase: "entrance",
    time: 0,
    totalTime: 0,
    interactionCount: 0,
    brand: { ...DEFAULT_BRAND },
  };

  let instanceApi: ArtworkMountHandle | null = null;
  let visibilityHandler: (() => void) | null = null;
  let clickHandler: (() => void) | null = null;

  function renderCurrent(): void {
    if (!instanceApi || destroyed) return;
    instanceApi.render({
      t: state.time,
      totalTime: state.totalTime,
      phase: state.phase,
      quiet: state.quiet,
      reducedMotion: state.reducedMotion,
      debug: state.debug,
      theme: state.theme,
      interactionCount: state.interactionCount,
    });
  }

  /** 判断当前作品在当前状态下是否需要持续推进 RAF */
  function needsAnimationLoop(): boolean {
    if (
      destroyed ||
      !instanceApi ||
      !state.playing ||
      state.suspended ||
      state.reducedMotion ||
      state.quiet
    ) {
      return false;
    }
    if (policy.idleMode === "static-after-entrance") {
      if (state.phase === "entrance" || state.phase === "interaction") {
        return true;
      }
      // 静止型作品（如 Handwriting）在静息态不运行 RAF；仅在显式开启循环测试时允许重播
      return Boolean(state.loop && spec.loopReplaysEntrance);
    }
    return true;
  }

  function stopLoop(): void {
    if (rafId) {
      cancelAnimationFrame(rafId);
      rafId = 0;
    }
    lastFrameMs = 0;
  }

  function startLoop(): void {
    if (rafId || !needsAnimationLoop()) return;
    lastFrameMs = 0;
    rafId = requestAnimationFrame(step);
  }

  function syncLoop(): void {
    if (needsAnimationLoop()) {
      startLoop();
    } else {
      stopLoop();
    }
  }

  function step(nowMs: number): void {
    if (!needsAnimationLoop()) {
      rafId = 0;
      lastFrameMs = 0;
      return;
    }
    if (!lastFrameMs) lastFrameMs = nowMs;
    const rawDt = Math.min(0.05, Math.max(0, (nowMs - lastFrameMs) / 1000));
    lastFrameMs = nowMs;

    const quietFactor = state.quiet ? 0.22 : 1;
    const dt = rawDt * state.speed * quietFactor;

    state.time += dt;
    state.totalTime += dt;

    const entranceDur = spec.entranceDuration ?? 2.4;
    const interactionDur = spec.interactionDuration ?? 3.0;

    if (state.phase === "entrance" && state.time >= entranceDur) {
      if (state.loop && spec.loopReplaysEntrance) {
        if (state.time >= entranceDur + (spec.loopPause ?? 2.2)) {
          state.time = 0;
        }
      } else {
        // 入场完成，进入静息态（对 static-after-entrance 作品将在下方渲染终帧后立即停掉 RAF）
        state.phase = "idle";
        state.time = 0;
      }
    } else if (state.phase === "interaction" && state.time >= interactionDur) {
      state.phase = "idle";
      state.time = 0;
    }

    renderCurrent();

    if (needsAnimationLoop()) {
      rafId = requestAnimationFrame(step);
    } else {
      rafId = 0;
      lastFrameMs = 0;
    }
  }

  function updateSize(): void {
    if (!svgRoot) return;
    svgRoot.style.width = `${state.width}px`;
    svgRoot.style.height = "auto";
    svgRoot.style.maxWidth = "100%";
  }

  function applyResume(options?: ArtworkResumeOptions): void {
    if (destroyed || !instanceApi || state.suspended) return;
    if (state.quiet) {
      // 安静模式下抑制入场重播与持续动画，保持完整清晰字标
      if (state.phase !== "idle") {
        state.phase = "idle";
        state.time = 0;
      }
      renderCurrent();
      stopLoop();
      return;
    }
    const replayEntrance = options?.replayEntrance ?? policy.resumePolicy === "replay-entrance";
    if (replayEntrance && !state.reducedMotion) {
      state.phase = "entrance";
      state.time = 0;
      renderCurrent();
    }
    syncLoop();
  }

  function destroy(): void {
    destroyed = true;
    stopLoop();
    if (svgRoot && clickHandler) {
      svgRoot.removeEventListener("click", clickHandler);
    }
    if (visibilityHandler && typeof document !== "undefined") {
      document.removeEventListener("visibilitychange", visibilityHandler);
    }
    clickHandler = null;
    visibilityHandler = null;
    instanceApi?.destroy?.();
    instanceApi = null;
    if (hostEl) {
      hostEl.innerHTML = "";
    }
    svgRoot = null;
  }

  function mount(container: HTMLElement, options: ArtworkMountOptions = {}): ArtworkInstance {
    destroy();
    destroyed = false;
    hostEl = container;

    const nextWidth = options.width ?? state.width;
    const nextReduced = options.reducedMotion ?? state.reducedMotion;
    state.theme = options.theme ?? state.theme;
    state.width = nextWidth;
    state.height = options.height ?? Math.round(nextWidth / 3);
    state.speed = options.speed ?? state.speed;
    // 未显式传入 loop 时，始终采用该作品自身的默认策略（如 Handwriting 默认为 false）
    state.loop = options.loop !== undefined ? Boolean(options.loop) : policy.defaultLoop;
    state.debug = options.debug ?? state.debug;
    state.quiet = options.quiet ?? state.quiet;
    state.reducedMotion = nextReduced;
    state.brand = options.brand ? { ...DEFAULT_BRAND, ...options.brand } : { ...DEFAULT_BRAND };
    state.phase = nextReduced || state.quiet ? "idle" : "entrance";
    state.time = 0;
    state.totalTime = 0;
    state.playing = options.autoplay !== false;
    hostSuspended = false;
    documentHidden = typeof document !== "undefined" && document.hidden;
    state.suspended = documentHidden;

    hostEl.innerHTML = "";
    instanceApi = spec.build(hostEl, {
      brand: state.brand,
      theme: state.theme,
      debug: state.debug,
    });
    svgRoot = instanceApi.svg;
    svgRoot.style.display = "block";
    svgRoot.style.cursor = "pointer";
    svgRoot.style.userSelect = "none";
    svgRoot.setAttribute("role", "img");
    svgRoot.setAttribute("aria-label", `${state.brand.name} — ${spec.title}`);
    updateSize();
    instanceApi.setTheme?.(state.theme);
    instanceApi.setDebug?.(state.debug);

    clickHandler = () => {
      controller.triggerInteraction();
    };
    svgRoot.addEventListener("click", clickHandler);

    visibilityHandler = () => {
      documentHidden = document.hidden;
      if (documentHidden) {
        state.suspended = true;
        stopLoop();
      } else {
        state.suspended = hostSuspended;
        if (!state.suspended) {
          applyResume();
        }
      }
    };
    if (typeof document !== "undefined") {
      document.addEventListener("visibilitychange", visibilityHandler);
    }

    renderCurrent();
    syncLoop();
    return controller;
  }

  const controller: ArtworkInstance = {
    id: spec.id,
    title: spec.title,
    subtitle: spec.subtitle,
    description: spec.description,
    policy,
    mount,
    play() {
      if (destroyed) return;
      state.playing = true;
      syncLoop();
    },
    pause() {
      state.playing = false;
      stopLoop();
    },
    replay() {
      if (destroyed || !instanceApi) return;
      state.playing = true;
      state.phase = state.reducedMotion ? "idle" : "entrance";
      state.time = 0;
      renderCurrent();
      syncLoop();
    },
    enter() {
      if (destroyed || !instanceApi) return;
      hostSuspended = false;
      documentHidden = typeof document !== "undefined" && document.hidden;
      state.suspended = documentHidden;
      state.playing = true;
      state.phase = state.reducedMotion || state.quiet ? "idle" : "entrance";
      state.time = 0;
      renderCurrent();
      syncLoop();
    },
    leave() {
      hostSuspended = true;
      state.suspended = true;
      stopLoop();
    },
    suspend() {
      hostSuspended = true;
      state.suspended = true;
      stopLoop();
    },
    resume(options?: ArtworkResumeOptions) {
      if (destroyed) return;
      hostSuspended = false;
      documentHidden = typeof document !== "undefined" && document.hidden;
      state.suspended = documentHidden;
      if (!state.suspended) {
        applyResume(options);
      }
    },
    triggerInteraction() {
      if (destroyed || !instanceApi) return;
      if (state.quiet) {
        // 安静模式下抑制交互触发，不干扰输入或解析流程
        return;
      }
      if (state.reducedMotion) {
        state.phase = "idle";
        state.time = 0;
        renderCurrent();
        stopLoop();
        return;
      }
      state.interactionCount += 1;
      state.playing = true;
      state.phase = spec.interactionTriggersEntrance ? "entrance" : "interaction";
      state.time = 0;
      renderCurrent();
      syncLoop();
    },
    setTheme(theme) {
      state.theme = theme === "dark" ? "dark" : "light";
      // 仅更新主题配色属性，绝不重置阶段或无故重新触发入场/RAF
      instanceApi?.setTheme?.(state.theme);
    },
    setSize(width, height) {
      state.width = width;
      state.height = height ?? Math.round(width / 3);
      // 仅更新容器展示尺寸，不触碰动画状态或重新书写
      updateSize();
    },
    setSpeed(speed) {
      state.speed = clamp(Number(speed) || 1, 0.25, 3);
    },
    setLoop(loop) {
      const nextLoop = Boolean(loop);
      state.loop = nextLoop;
      if (destroyed || !instanceApi) return;
      if (policy.idleMode === "static-after-entrance" && spec.loopReplaysEntrance) {
        const entranceDur = spec.entranceDuration ?? 2.4;
        if (nextLoop && state.phase === "idle" && state.playing && !state.suspended && !state.reducedMotion) {
          // 实验面板主动开启循环测试时，立即开始循环回放
          state.phase = "entrance";
          state.time = 0;
          renderCurrent();
          syncLoop();
        } else if (!nextLoop && state.phase === "entrance" && state.time >= entranceDur) {
          // 关闭循环测试时若正处于写完停顿间隔，立刻结算为静止态并停掉 RAF
          state.phase = "idle";
          state.time = 0;
          renderCurrent();
          stopLoop();
        }
      }
    },
    setDebug(debug) {
      state.debug = Boolean(debug);
      instanceApi?.setDebug?.(state.debug);
      renderCurrent();
    },
    setQuiet(quiet) {
      const nextQuiet = Boolean(quiet);
      if (state.quiet === nextQuiet) return;
      state.quiet = nextQuiet;
      if (destroyed || !instanceApi) return;
      if (nextQuiet) {
        // 进入安静模式：若入场或交互尚未完成，立即收束至完整静息帧并彻底停止 RAF
        if (state.phase !== "idle") {
          state.phase = "idle";
          state.time = 0;
        }
        renderCurrent();
        stopLoop();
      } else {
        // 退出安静模式：按作品自身策略恢复（持续作品恢复静息运动；单次作品保持静止停帧，不重播完整入场）
        if (policy.idleMode === "continuous") {
          renderCurrent();
        }
        syncLoop();
      }
    },
    setReducedMotion(reduced) {
      const nextReduced = Boolean(reduced);
      if (state.reducedMotion === nextReduced) return;
      state.reducedMotion = nextReduced;
      if (nextReduced) {
        state.phase = "idle";
        state.time = 0;
        renderCurrent();
        stopLoop();
      } else {
        // 退出减弱动态时不无故重播已静止的 Handwriting；持续运动作品恢复静息运动
        syncLoop();
      }
    },
    setBrand(brandPatch) {
      const nextBrand: BrandConfig = { ...state.brand, ...brandPatch };
      if (hostEl) {
        const wasPlaying = state.playing;
        const currentLoop = state.loop;
        mount(hostEl, {
          theme: state.theme,
          width: state.width,
          height: state.height,
          speed: state.speed,
          loop: currentLoop,
          debug: state.debug,
          quiet: state.quiet,
          reducedMotion: state.reducedMotion,
          brand: nextBrand,
          autoplay: wasPlaying,
        });
      } else {
        state.brand = nextBrand;
      }
    },
    renderAt(t: number, opts: RenderAtOptions = {}) {
      if (destroyed || !instanceApi) return;
      stopLoop();
      state.playing = false;
      if (opts.phase) state.phase = opts.phase;
      if (opts.theme) {
        state.theme = opts.theme;
        instanceApi.setTheme?.(state.theme);
      }
      if (opts.debug !== undefined) {
        state.debug = Boolean(opts.debug);
        instanceApi.setDebug?.(state.debug);
      }
      if (opts.quiet !== undefined) state.quiet = Boolean(opts.quiet);
      if (opts.reducedMotion !== undefined) state.reducedMotion = Boolean(opts.reducedMotion);
      if (opts.interactionCount !== undefined) state.interactionCount = opts.interactionCount;
      state.time = Math.max(0, Number(t) || 0);
      state.totalTime = opts.totalTime !== undefined ? Number(opts.totalTime) : state.time;
      renderCurrent();
    },
    getState(): ArtworkRuntimeState {
      return {
        ...state,
        rafActive: rafId !== 0,
        policy: { ...policy },
        brand: { ...state.brand },
      };
    },
    destroy,
  };

  return controller;
}
