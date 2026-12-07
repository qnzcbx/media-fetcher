<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, toRef, watch } from "vue";
import { TabsList, TabsRoot, TabsTrigger } from "reka-ui";
import {
  paintTabsOpticalTextures,
  resolveCssColorRgb,
  sharedOpticalEngine,
} from "./opticalRenderer";
import { RECOMMENDED_PARAMS, type LensSnapshot } from "./springMotion";
import { useLiquidTabsMotion, type LiquidTabItem } from "./useLiquidTabsMotion";

const PAD_X = 20;
const PAD_Y = 16;

const props = withDefaults(
  defineProps<{
    modelValue: string;
    items: readonly LiquidTabItem[];
    ariaLabel?: string;
    idPrefix?: string;
    controlsPrefix?: string;
    draggable?: boolean;
  }>(),
  {
    ariaLabel: "分类切换",
    idPrefix: "",
    controlsPrefix: "",
    draggable: true,
  },
);

const emit = defineEmits<{
  "update:modelValue": [value: string];
}>();

const canvasRef = ref<HTMLCanvasElement | null>(null);
const bgCanvas = typeof document !== "undefined" ? document.createElement("canvas") : null;
const labelsCanvas = typeof document !== "undefined" ? document.createElement("canvas") : null;
const webglActive = ref(false);
const canvasCssW = ref(240);
const canvasCssH = ref(58);
const restRgb = ref<[number, number, number]>([1, 1, 1]);

function onWebglContextLost() {
  webglActive.value = false;
}

const {
  trackRef,
  isDark,
  snapshot,
  setTriggerRef,
  handlePointerDown,
  handlePointerCancel,
  handleClickCapture,
} = useLiquidTabsMotion({
  items: toRef(props, "items"),
  modelValue: toRef(props, "modelValue"),
  draggable: toRef(props, "draggable"),
  onSelect: (id) => emit("update:modelValue", id),
  onSnapshot: (snap) => {
    renderOpticalFrame(snap);
  },
  onLayoutRefreshed: () => {
    refreshOpticalTextures();
  },
  onThemeChanged: () => {
    void nextTick().then(() => {
      requestAnimationFrame(() => refreshOpticalTextures());
    });
  },
});

function refreshOpticalTextures() {
  const track = trackRef.value;
  if (!track || !bgCanvas || !labelsCanvas || track.offsetWidth <= 0) return;

  const available = sharedOpticalEngine.isAvailable();
  webglActive.value = available;
  if (!available) return;

  const rootStyle = getComputedStyle(document.documentElement);
  const restColor = rootStyle.getPropertyValue("--liquid-tab-rest-bg").trim() || (isDark.value ? "#222528" : "#ffffff");
  restRgb.value = resolveCssColorRgb(restColor, isDark.value ? [0.133, 0.145, 0.157] : [1, 1, 1]);

  const dpr = Math.min(2, window.devicePixelRatio || 1);
  const { cssW, cssH } = paintTabsOpticalTextures(bgCanvas, labelsCanvas, track, PAD_X, PAD_Y, dpr);
  canvasCssW.value = cssW;
  canvasCssH.value = cssH;
  sharedOpticalEngine.uploadTextures(bgCanvas, labelsCanvas);
  renderOpticalFrame(snapshot.value);
}

function renderOpticalFrame(snap: LensSnapshot) {
  const canvas = canvasRef.value;
  if (!canvas || !webglActive.value) return;
  // 纯静止态跳过 WebGL2 重绘，零额外 GPU 负载
  const energy = Math.max(snap.clarity, snap.landingFlash);
  if (energy <= 0.006 && !snap.activeFrame) return;

  const ctx = canvas.getContext("2d");
  if (!ctx) return;

  const dpr = Math.min(2, window.devicePixelRatio || 1);
  const borderLeft = trackRef.value?.clientLeft ?? 1;
  const borderTop = trackRef.value?.clientTop ?? 1;
  const cx = PAD_X + borderLeft + snap.x + snap.width / 2;
  const cy = PAD_Y + borderTop + snap.y + snap.height / 2 + snap.liftY;
  const hx = (snap.width * snap.scaleX) / 2;
  const hy = (snap.height * snap.scaleY) / 2;

  const ok = sharedOpticalEngine.renderTo(ctx, {
    canvasW: canvasCssW.value,
    canvasH: canvasCssH.value,
    dpr,
    cx,
    cy,
    hx,
    hy,
    clarity: snap.clarity,
    refraction: RECOMMENDED_PARAMS.refractionStrength,
    rimLight: RECOMMENDED_PARAMS.rimLightStrength,
    landingFlash: snap.landingFlash,
    isDark: isDark.value,
    restRgb: restRgb.value,
  });
  if (!ok) {
    webglActive.value = false;
  }
}

// 路线 C 飞行期：Canvas 迅速接管整块胶囊（0.006 → 0.11 快速满不透明），同时彻底隐藏底层实体胶囊，杜绝奶白外壳与双层感
const opticalCanvasOpacity = computed(() => {
  if (!webglActive.value) return 0;
  const energy = Math.max(snapshot.value.clarity, snapshot.value.landingFlash);
  if (energy <= 0.006) return 0;
  return Math.min(1, (energy - 0.006) / 0.1);
});

const isOpticalFlying = computed(() => opticalCanvasOpacity.value > 0.01);

// 静止胶囊层（路线 C 静止时承载干净胶囊；飞行期严格归零；WebGL2 不可用时自动切换为路线 B 完整弹簧玻璃）
const lensBaseStyle = computed(() => {
  const s = snapshot.value;
  const c = s.clarity;
  const flash = s.landingFlash;
  const dark = isDark.value;

  if (webglActive.value) {
    // 一旦起跳，底层实体胶囊快速归零移除，飞行中完全由一整块 WebGL2 玻璃接管
    const restOpacity = Math.max(0, 1 - opticalCanvasOpacity.value * 1.15);
    return {
      width: `${s.width.toFixed(2)}px`,
      height: `${s.height.toFixed(2)}px`,
      opacity: restOpacity.toFixed(3),
      transform: `translate3d(${s.x.toFixed(2)}px, ${(s.y + s.liftY).toFixed(2)}px, 0) scale3d(${s.scaleX.toFixed(4)}, ${s.scaleY.toFixed(4)}, 1)`,
      background: "var(--liquid-tab-rest-bg)",
      boxShadow:
        "inset 0 1px 0.5px var(--liquid-tab-rest-highlight), 0 0 0 0.5px var(--liquid-tab-rest-border), 0 1px 2px var(--liquid-tab-rest-shadow)",
    };
  }

  // 自动降级路线 B（Spring Glass / CSS）：共用同一套物理快照，平滑呈现通透弹簧玻璃
  const blurPx = 2.5 + 7.5 * c;
  const lightAlpha = 0.96 - (0.96 - RECOMMENDED_PARAMS.glassOpacity) * c;
  const darkAlpha = 0.9 - (0.9 - 0.28) * c;
  const topSpec = dark ? Math.min(0.42, 0.14 + 0.18 * c + 0.22 * flash) : Math.min(1, 0.82 + 0.18 * c + 0.18 * flash);
  const shadowY = 1 + 3.2 * c;
  const shadowBlur = 3 + 9 * c;

  return {
    width: `${s.width.toFixed(2)}px`,
    height: `${s.height.toFixed(2)}px`,
    opacity: "1",
    transform: `translate3d(${s.x.toFixed(2)}px, ${(s.y + s.liftY).toFixed(2)}px, 0) scale3d(${s.scaleX.toFixed(4)}, ${s.scaleY.toFixed(4)}, 1)`,
    backdropFilter: `blur(${blurPx.toFixed(1)}px) saturate(${Math.round(118 + 38 * c)}%)`,
    WebkitBackdropFilter: `blur(${blurPx.toFixed(1)}px) saturate(${Math.round(118 + 38 * c)}%)`,
    background: dark
      ? `linear-gradient(168deg, rgba(255,255,255,${(0.09 + 0.08 * c + 0.07 * flash).toFixed(3)}) 0%, rgba(54,60,66,${darkAlpha.toFixed(3)}) 52%, rgba(36,40,44,${Math.min(0.94, darkAlpha + 0.06).toFixed(3)}) 100%)`
      : `linear-gradient(168deg, rgba(255,255,255,${Math.min(0.98, lightAlpha + 0.04).toFixed(3)}) 0%, rgba(255,255,255,${lightAlpha.toFixed(3)}) 60%, rgba(244,248,252,${Math.max(0.24, lightAlpha - 0.08).toFixed(3)}) 100%)`,
    boxShadow: dark
      ? `inset 0 1px 0.5px rgba(240,248,255,${topSpec.toFixed(3)}), 0 0 0 0.75px rgba(235,244,255,${(0.1 + 0.14 * c + 0.2 * flash).toFixed(3)}), 0 ${shadowY.toFixed(1)}px ${shadowBlur.toFixed(1)}px rgba(0,0,0,${(0.32 + 0.22 * c).toFixed(2)})`
      : `inset 0 1.2px 0.8px rgba(255,255,255,${topSpec.toFixed(3)}), 0 0 0 0.75px rgba(15,23,42,${(0.06 + 0.04 * c).toFixed(3)}), 0 ${shadowY.toFixed(1)}px ${shadowBlur.toFixed(1)}px rgba(15,23,42,${(0.07 + 0.08 * c).toFixed(2)})`,
  };
});

watch(
  () => props.modelValue,
  () => {
    // flush: 'post' 确保在 DOM 选中文字颜色切换后同步刷新离屏纹理，消除首帧旧文字闪烁
    refreshOpticalTextures();
  },
  { flush: "post" },
);

onMounted(async () => {
  webglActive.value = sharedOpticalEngine.acquire(onWebglContextLost);
  await nextTick();
  requestAnimationFrame(() => refreshOpticalTextures());
});

onBeforeUnmount(() => {
  sharedOpticalEngine.release(onWebglContextLost);
  if (bgCanvas) {
    bgCanvas.width = 0;
    bgCanvas.height = 0;
  }
  if (labelsCanvas) {
    labelsCanvas.width = 0;
    labelsCanvas.height = 0;
  }
});
</script>

<template>
  <TabsRoot
    :model-value="modelValue"
    activation-mode="automatic"
    @update:model-value="emit('update:modelValue', String($event))"
  >
    <div
      ref="trackRef"
      class="liquid-tabs-track"
      :data-render-mode="webglActive ? 'webgl2' : 'css-fallback'"
      :data-motion-state="snapshot.state"
      :data-raf-count="snapshot.rafCount"
      :data-lens-x="snapshot.x.toFixed(2)"
      :data-lens-vx="snapshot.velocityX.toFixed(1)"
      :data-lens-sx="snapshot.scaleX.toFixed(3)"
      :data-lens-clarity="snapshot.clarity.toFixed(3)"
      @pointerdown="handlePointerDown"
      @pointercancel="handlePointerCancel"
      @click.capture="handleClickCapture"
    >
      <!-- 静止胶囊层（路线 C 飞行时彻底淡出归零；WebGL2 不可用时自动作为路线 B 弹簧玻璃层） -->
      <div class="liquid-tabs-lens-base" :style="lensBaseStyle" aria-hidden="true" />

      <TabsList class="liquid-tabs-list" :aria-label="ariaLabel">
        <TabsTrigger
          v-for="tab in items"
          :key="tab.id"
          :id="idPrefix ? `${idPrefix}${tab.id}` : undefined"
          :ref="(el) => setTriggerRef(tab.id, el)"
          :value="tab.id"
          :disabled="tab.disabled"
          :aria-controls="controlsPrefix ? `${controlsPrefix}${tab.id}` : undefined"
          class="liquid-tabs-trigger"
          :class="{ active: modelValue === tab.id }"
          :data-tab-id="tab.id"
        >
          {{ tab.label }}
        </TabsTrigger>
      </TabsList>

      <!-- 路线 C 整块飞行玻璃光学层：静止时隐藏停帧，起跳时无缝接管整块胶囊 -->
      <canvas
        v-show="webglActive && isOpticalFlying"
        ref="canvasRef"
        class="liquid-tabs-optical-canvas"
        :style="{
          width: `${canvasCssW}px`,
          height: `${canvasCssH}px`,
          left: `${-PAD_X}px`,
          top: `${-PAD_Y}px`,
          opacity: opticalCanvasOpacity.toFixed(3),
        }"
        aria-hidden="true"
      />
    </div>
  </TabsRoot>
</template>

<style scoped>
.liquid-tabs-track {
  position: relative;
  display: inline-flex;
  align-items: center;
  padding: 2px;
  border-radius: 999px;
  background: var(--liquid-tab-track-bg);
  border: 1px solid var(--liquid-tab-track-border);
  user-select: none;
  touch-action: pan-y;
  -webkit-tap-highlight-color: transparent;
}

.liquid-tabs-list {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.liquid-tabs-lens-base {
  position: absolute;
  top: 0;
  left: 0;
  border-radius: 999px;
  pointer-events: none;
  z-index: 1;
  transform-origin: center center;
  will-change: transform, width, opacity;
}

.liquid-tabs-optical-canvas {
  position: absolute;
  pointer-events: none;
  z-index: 3;
  will-change: opacity;
}

.liquid-tabs-trigger {
  position: relative;
  z-index: 2;
  min-width: 48px;
  height: 24px;
  padding: 0 11px;
  border: 0;
  border-radius: 999px;
  background: transparent;
  color: var(--text-sub);
  font: inherit;
  font-size: 12px;
  font-weight: 500;
  line-height: 1;
  cursor: pointer;
  white-space: nowrap;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  transition: color 0.16s ease;
}

.liquid-tabs-trigger:hover:not([data-state="active"]) {
  color: var(--text-main);
}

.liquid-tabs-trigger[data-state="active"] {
  color: var(--text-main);
  font-weight: 600;
}

.liquid-tabs-trigger:focus-visible {
  outline: 2px solid var(--focus-ring);
  outline-offset: 1px;
}

@media (pointer: coarse) {
  .liquid-tabs-trigger::after {
    content: "";
    position: absolute;
    inset: -8px 0;
  }
}
</style>
