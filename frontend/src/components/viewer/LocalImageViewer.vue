<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { ChevronLeft, ChevronRight, Maximize, Minimize, Scan } from "@lucide/vue";
import { useViewerFullscreen } from "../../composables/useViewerFullscreen";

const props = defineProps<{ urls: string[] }>();
const emit = defineEmits<{ external: [] }>();
const index = defineModel<number>("index", { required: true });
const current = computed(() => props.urls[index.value]);
const stage = ref<HTMLElement>();
const root = ref<HTMLElement>();
const natural = ref({ width: 0, height: 0 });
const canvas = ref({ width: 0, height: 0 });
const manual = ref<number>();
const offset = ref({ x: 0, y: 0 });
const fit = computed(() => Math.min(1, canvas.value.width / (natural.value.width || 1), canvas.value.height / (natural.value.height || 1)) || 1);
const scale = computed(() => manual.value ?? fit.value);
const loaded = ref(false);
const error = ref(false);
const dragging = ref(false);
const { fullscreen: full, syncFullscreen, toggleFullscreen: toggleFull } = useViewerFullscreen(root);
let resize: ResizeObserver;
let pointer = { id: -1, x: 0, y: 0 };

function clampOffset() {
  const x = Math.max(0, (natural.value.width * scale.value - canvas.value.width) / 2);
  const y = Math.max(0, (natural.value.height * scale.value - canvas.value.height) / 2);
  offset.value = { x: Math.min(x, Math.max(-x, offset.value.x)), y: Math.min(y, Math.max(-y, offset.value.y)) };
}
function reset(mode?: number) {
  manual.value = mode;
  offset.value = { x: 0, y: 0 };
}
function loadedImage(event: Event) {
  const img = event.target as HTMLImageElement;
  natural.value = { width: img.naturalWidth, height: img.naturalHeight };
  loaded.value = true;
}
function step(delta: number) {
  index.value = Math.min(props.urls.length - 1, Math.max(0, index.value + delta));
}
function wheel(event: WheelEvent) {
  if (!loaded.value) return;
  manual.value = Math.min(Math.max(6, fit.value), Math.max(fit.value, scale.value * (event.deltaY < 0 ? 1.18 : 1 / 1.18)));
  clampOffset();
}
function startDrag(event: PointerEvent) {
  if (!loaded.value || scale.value <= fit.value || event.button !== 0) return;
  stage.value?.setPointerCapture(event.pointerId);
  pointer = { id: event.pointerId, x: event.clientX, y: event.clientY };
  dragging.value = true;
}
function move(event: PointerEvent) {
  if (pointer.id !== event.pointerId) return;
  offset.value = { x: offset.value.x + event.clientX - pointer.x, y: offset.value.y + event.clientY - pointer.y };
  pointer = { id: event.pointerId, x: event.clientX, y: event.clientY };
  clampOffset();
}
function stopDrag() {
  pointer.id = -1;
  dragging.value = false;
}
function handleKeys(event: KeyboardEvent) {
  if (props.urls.length < 2 || event.target instanceof HTMLElement && event.target.closest("button")) return;
  if (event.key === "ArrowLeft" || event.key === "ArrowRight") {
    event.preventDefault();
    step(event.key === "ArrowLeft" ? -1 : 1);
  }
}
watch(current, () => {
  loaded.value = false;
  error.value = false;
  stopDrag();
  reset();
});
onMounted(() => {
  const element = stage.value;
  if (!element) return;
  resize = new ResizeObserver(() => {
    canvas.value = { width: Math.max(0, element.clientWidth - 24), height: Math.max(0, element.clientHeight - 24) };
    clampOffset();
  });
  resize.observe(element);
});
onUnmounted(() => {
  resize?.disconnect();
});
</script>

<template>
  <section ref="root" class="image-viewer" :class="{ 'viewer-expanded': full }" aria-label="图片查看器" tabindex="0" @keydown="handleKeys"
    @fullscreenchange="syncFullscreen">
    <div ref="stage" class="image-stage" :class="{ 'can-pan': loaded && scale > fit, 'is-dragging': dragging }"
      @wheel.prevent="wheel" @pointerdown="startDrag" @pointermove="move" @pointerup="stopDrag" @pointercancel="stopDrag" @lostpointercapture="stopDrag">
      <img v-if="!error" :key="current" :src="current" alt="作品图片" draggable="false"
        :style="{ visibility: loaded ? 'visible' : 'hidden', width: natural.width * scale + 'px', height: natural.height * scale + 'px', transform: 'translate(' + offset.x + 'px,' + offset.y + 'px)' }"
        @load="loadedImage" @error="error = true" />
      <div v-if="error" class="viewer-empty" role="alert">
        无法显示此图片，文件可能已移动、损坏或格式不受支持。
        <button class="viewer-command" type="button" @click="emit('external')">使用系统程序打开</button>
      </div>
      <div v-else-if="!loaded" class="viewer-empty" role="status">正在加载原图…</div>
    </div>
    <div class="viewer-controls image-controls">
      <template v-if="urls.length > 1">
        <button class="viewer-command viewer-icon" type="button" aria-label="上一张" :disabled="index === 0" @click="step(-1)"><ChevronLeft :size="18" /></button>
        <span role="status">{{ index + 1 }} / {{ urls.length }}</span>
        <button class="viewer-command viewer-icon" type="button" aria-label="下一张" :disabled="index === urls.length - 1" @click="step(1)"><ChevronRight :size="18" /></button>
      </template>
      <div class="image-tools">
        <button class="viewer-command" type="button" :disabled="!loaded" :aria-pressed="manual == null" @click="reset()"><Scan :size="16" /> 适应窗口</button>
        <button class="viewer-command" type="button" :disabled="!loaded" :aria-pressed="manual === 1" @click="reset(1)">100%</button>
        <button class="viewer-command viewer-icon" type="button" :aria-label="full ? '退出全屏' : '全屏'" :title="full ? '退出全屏' : '全屏'" @click="toggleFull">
          <Minimize v-if="full" :size="18" /><Maximize v-else :size="18" />
        </button>
      </div>
    </div>
  </section>
</template>

<style scoped>
.image-viewer { flex: 1; min-height: 0; display: flex; flex-direction: column; }
.image-viewer:fullscreen { display: flex; }
.image-stage { display: grid; place-items: center; flex: 1; min-height: 0; position: relative; overflow: hidden; background: var(--input-bg); touch-action: none; }
.image-stage img { position: absolute; max-width: none; max-height: none; user-select: none; }
.image-stage.can-pan { cursor: grab; }
.image-stage.is-dragging { cursor: grabbing; }
.image-controls { border-top: 1px solid var(--border); color: var(--text-assist); font-size: 13px; }
.image-tools { margin-left: auto; display: flex; gap: 5px; }
.image-tools [aria-pressed="true"] { background: var(--selection-soft); color: var(--text-main); }
</style>
