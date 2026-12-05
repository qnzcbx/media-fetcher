<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";
import {
  createArtworkById,
  isValidArtworkId,
  type ArtworkId,
  type ArtworkInstance,
  type ArtworkRuntimeState,
} from "@mfetch/creative-logo";
import BrandWordmark from "./BrandWordmark.vue";
import type { CreativeLogoMode, ResolvedCreativeLogo } from "../../utils/creativeLogo";
import type { ResolvedTheme } from "../../utils/preferences";

interface LogoDiagnosticHandle {
  getSnapshot: () => {
    mode: CreativeLogoMode;
    kind: "static" | "artwork";
    artworkId: ArtworkId | null;
    dateKey: string;
    runtimeFailed: boolean;
    reducedMotion: boolean;
    quiet: boolean;
    windowSuspended: boolean;
    activeInstances: number;
    state: ArtworkRuntimeState | null;
  };
  forceFallback: (enabled: boolean) => void;
  renderAt: (t: number, opts?: Parameters<ArtworkInstance["renderAt"]>[1]) => void;
}

declare global {
  interface Window {
    __MFETCH_LOGO__?: LogoDiagnosticHandle;
  }
}

const props = defineProps<{
  mode: CreativeLogoMode;
  resolvedLogo: ResolvedCreativeLogo;
  theme: ResolvedTheme;
  quiet: boolean;
  windowSuspended: boolean;
  visible: boolean;
  windowRestoreSeq: number;
  manualSwitchSeq: number;
  consumeHomeMountEntrance: () => boolean;
  consumeWindowRestoreEntrance: () => boolean;
}>();

const slotRef = ref<HTMLElement | null>(null);
const canvasRef = ref<HTMLElement | null>(null);
const runtimeFailed = ref(false);
const forcedFallback = ref(false);

const REDUCED_MOTION_QUERY = "(prefers-reduced-motion: reduce)";
let reducedMotionMedia: MediaQueryList | null = null;
const reducedMotion = ref(
  typeof window !== "undefined" && typeof window.matchMedia === "function"
    ? window.matchMedia(REDUCED_MOTION_QUERY).matches
    : false,
);

let currentInstance: ArtworkInstance | null = null;
let currentMountedId: ArtworkId | null = null;
let activeInstances = 0;
let mountGeneration = 0;
let resizeObserver: ResizeObserver | null = null;
let lastMeasuredWidth = 384;
let lastManualSwitchSeq = props.manualSwitchSeq;

const showStaticFallback = computed(
  () =>
    forcedFallback.value ||
    runtimeFailed.value ||
    props.resolvedLogo.kind === "static" ||
    props.resolvedLogo.artworkId === null,
);

const measureSlotWidth = (): number => {
  const el = slotRef.value;
  if (!el) return lastMeasuredWidth;
  const w = Math.round(el.getBoundingClientRect().width);
  if (w >= 200) {
    lastMeasuredWidth = w;
  }
  return lastMeasuredWidth;
};

const destroyCurrentInstance = () => {
  mountGeneration += 1;
  if (currentInstance) {
    try {
      currentInstance.destroy();
    } catch {
      /* 销毁异常不影响宿主继续运行 */
    }
    currentInstance = null;
    currentMountedId = null;
    activeInstances = Math.max(0, activeInstances - 1);
  }
  if (canvasRef.value) {
    canvasRef.value.innerHTML = "";
  }
};

const verifyHandwritingFont = (gen: number) => {
  if (typeof document === "undefined" || !("fonts" in document) || !document.fonts?.load) {
    return;
  }
  void document.fonts
    .load('400 48px "Parisienne"')
    .then((faces) => {
      if (gen !== mountGeneration) return;
      if (!faces || faces.length === 0) {
        runtimeFailed.value = true;
        destroyCurrentInstance();
      }
    })
    .catch(() => {
      if (gen !== mountGeneration) return;
      runtimeFailed.value = true;
      destroyCurrentInstance();
    });
};

const mountArtwork = async (artworkId: ArtworkId, playEntrance: boolean) => {
  destroyCurrentInstance();
  runtimeFailed.value = false;

  if (forcedFallback.value || !isValidArtworkId(artworkId)) {
    runtimeFailed.value = !forcedFallback.value;
    return;
  }

  await nextTick();
  const container = canvasRef.value;
  if (!container) {
    runtimeFailed.value = true;
    return;
  }

  const gen = ++mountGeneration;
  try {
    const instance = createArtworkById(artworkId);
    const width = measureSlotWidth();
    const shouldQuiet = props.quiet;
    const shouldReduce = reducedMotion.value;
    const suspended = props.windowSuspended || !props.visible;
    const startWithEntrance = playEntrance && !shouldQuiet && !shouldReduce && !suspended;

    instance.mount(container, {
      theme: props.theme,
      width,
      height: Math.round(width / 3),
      loop: false,
      debug: false,
      quiet: shouldQuiet,
      reducedMotion: shouldReduce,
      autoplay: !suspended,
    });

    if (!container.querySelector("svg")) {
      instance.destroy();
      runtimeFailed.value = true;
      return;
    }

    currentInstance = instance;
    currentMountedId = artworkId;
    activeInstances += 1;

    if (suspended) {
      instance.suspend();
    } else if (!startWithEntrance && !shouldQuiet && !shouldReduce) {
      // 冷却期内回到首页：直接落定完整终态，持续型作品柔和继续静息，单次型作品保持静止 0 RAF
      instance.renderAt(0, {
        phase: "idle",
        totalTime: 0,
        theme: props.theme,
        quiet: false,
        reducedMotion: false,
      });
      instance.play();
    }

    if (artworkId === "handwriting") {
      verifyHandwritingFont(gen);
    }
  } catch {
    destroyCurrentInstance();
    runtimeFailed.value = true;
  }
};

const syncActiveArtwork = (explicitSwitch: boolean) => {
  if (forcedFallback.value || props.resolvedLogo.kind === "static" || !props.resolvedLogo.artworkId) {
    destroyCurrentInstance();
    return;
  }
  const targetId = props.resolvedLogo.artworkId;
  if (currentInstance && currentMountedId === targetId && !runtimeFailed.value) {
    return;
  }
  const allowEntrance = explicitSwitch ? true : props.consumeHomeMountEntrance();
  void mountArtwork(targetId, allowEntrance);
};

// 仅在作品 ID 或展示模式变化时重新挂载；主题、尺寸、安静态等变化绝不重播入场
watch(
  () => [props.resolvedLogo.kind, props.resolvedLogo.artworkId, forcedFallback.value] as const,
  () => {
    const explicit = props.manualSwitchSeq !== lastManualSwitchSeq;
    lastManualSwitchSeq = props.manualSwitchSeq;
    syncActiveArtwork(explicit);
  },
);

watch(
  () => props.theme,
  (theme) => {
    currentInstance?.setTheme(theme);
  },
);

watch(
  () => props.quiet,
  (quiet) => {
    currentInstance?.setQuiet(quiet);
  },
);

watch(reducedMotion, (reduced) => {
  currentInstance?.setReducedMotion(reduced);
});

watch(
  () => props.windowSuspended,
  (suspended) => {
    if (suspended) {
      currentInstance?.suspend();
    }
  },
);

watch(
  () => props.visible,
  (visible) => {
    if (!visible) currentInstance?.suspend();
    else if (!props.windowSuspended) currentInstance?.resume({ replayEntrance: false });
  },
);

watch(
  () => props.windowRestoreSeq,
  () => {
    if (props.windowSuspended || !props.visible) return;
    if (showStaticFallback.value) return;
    if (!currentInstance) {
      syncActiveArtwork(false);
      return;
    }
    const replayEntrance =
      !props.quiet && !reducedMotion.value && props.consumeWindowRestoreEntrance();
    currentInstance.resume({ replayEntrance });
  },
);

const onReducedMotionChange = (event: MediaQueryListEvent) => {
  reducedMotion.value = event.matches;
};

onMounted(() => {
  if (typeof window !== "undefined" && typeof window.matchMedia === "function") {
    reducedMotionMedia = window.matchMedia(REDUCED_MOTION_QUERY);
    reducedMotion.value = reducedMotionMedia.matches;
    reducedMotionMedia.addEventListener("change", onReducedMotionChange);
  }

  if (typeof ResizeObserver !== "undefined" && slotRef.value) {
    resizeObserver = new ResizeObserver((entries) => {
      const entry = entries[0];
      const nextWidth = entry ? Math.round(entry.contentRect.width) : measureSlotWidth();
      if (nextWidth >= 200 && nextWidth !== lastMeasuredWidth) {
        lastMeasuredWidth = nextWidth;
        currentInstance?.setSize(nextWidth, Math.round(nextWidth / 3));
      }
    });
    resizeObserver.observe(slotRef.value);
  }

  syncActiveArtwork(false);

  if (typeof window !== "undefined") {
    window.__MFETCH_LOGO__ = {
      getSnapshot: () => ({
        mode: props.mode,
        kind: showStaticFallback.value ? "static" : "artwork",
        artworkId: showStaticFallback.value ? null : currentMountedId,
        dateKey: props.resolvedLogo.dateKey,
        runtimeFailed: runtimeFailed.value,
        reducedMotion: reducedMotion.value,
        quiet: props.quiet,
        windowSuspended: props.windowSuspended,
        activeInstances,
        state: currentInstance ? currentInstance.getState() : null,
      }),
      forceFallback: (enabled: boolean) => {
        forcedFallback.value = Boolean(enabled);
      },
      renderAt: (t, opts) => {
        currentInstance?.renderAt(t, opts);
      },
    };
  }
});

onBeforeUnmount(() => {
  resizeObserver?.disconnect();
  resizeObserver = null;
  reducedMotionMedia?.removeEventListener("change", onReducedMotionChange);
  reducedMotionMedia = null;
  destroyCurrentInstance();
  if (typeof window !== "undefined" && window.__MFETCH_LOGO__) {
    delete window.__MFETCH_LOGO__;
  }
});
</script>

<template>
  <div class="creative-logo-hero" :data-logo-kind="showStaticFallback ? 'static' : 'artwork'">
    <div ref="slotRef" class="creative-logo-slot">
      <BrandWordmark v-if="showStaticFallback" embedded />
      <div
        v-show="!showStaticFallback"
        ref="canvasRef"
        class="creative-logo-canvas"
      ></div>
    </div>
  </div>
</template>

<style scoped>
.creative-logo-hero {
  width: 100%;
  display: flex;
  justify-content: center;
  margin: 0 auto 14px;
  pointer-events: none;
}

.creative-logo-slot {
  width: min(100%, 384px);
  aspect-ratio: 3 / 1;
  display: flex;
  align-items: center;
  justify-content: center;
  position: relative;
  overflow: visible;
  background: transparent;
  pointer-events: auto;
}

.creative-logo-canvas {
  width: 100%;
  height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
  background: transparent;
}

.creative-logo-canvas :deep(svg) {
  display: block;
  width: 100% !important;
  height: 100% !important;
  max-width: 100%;
  background: transparent;
}
</style>
