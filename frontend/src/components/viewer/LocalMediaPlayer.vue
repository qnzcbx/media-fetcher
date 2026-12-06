<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from "vue";
import { Maximize, Minimize, Music, Pause, Play, RotateCcw, RotateCw, Volume2, VolumeX } from "@lucide/vue";
import { useGalleryThumbnail } from "../../composables/useGalleryThumbnail";
import { useViewerFullscreen } from "../../composables/useViewerFullscreen";
import type { GalleryCard } from "../../composables/useDownloads";
import { formatDuration } from "../../utils/fileMetadata";

const props = defineProps<{ src: string; audio: boolean; card: GalleryCard }>();
const emit = defineEmits<{ external: [] }>();
const player = ref<HTMLElement | null>(null);
const media = ref<HTMLMediaElement | null>(null);
const paused = ref(true);
const time = ref(0);
const duration = ref(0);
const volume = ref(1);
const muted = ref(false);
const speed = ref(1);
const buffering = ref(true);
const error = ref("");
const { coverSource, imageFailed } = useGalleryThumbnail(() => props.card, player);
const { fullscreen, syncFullscreen, toggleFullscreen } = useViewerFullscreen(player);

let playEpoch = 0;
let autoplayAttempted = false;
let userPaused = false;

function sync() {
  const element = media.value;
  if (!element) return;
  paused.value = element.paused;
  time.value = element.currentTime;
  duration.value = Number.isFinite(element.duration) ? element.duration : 0;
  volume.value = element.volume;
  muted.value = element.muted;
  speed.value = element.playbackRate;
}
async function attemptAutoplay() {
  const element = media.value;
  if (!element || !props.src || autoplayAttempted || userPaused || error.value) return;
  autoplayAttempted = true;
  const epoch = playEpoch;
  try {
    await element.play();
    if (playEpoch === epoch && media.value === element) sync();
  } catch (reason) {
    if (playEpoch !== epoch || media.value !== element) return;
    if (reason instanceof DOMException && (reason.name === "AbortError" || reason.name === "NotAllowedError")) {
      // AbortError：关闭或切换源导致的正常取消；NotAllowedError：自动播放被环境拒绝，保留手动播放且不误报损坏。
      sync();
      buffering.value = false;
      return;
    }
    if (element.error) {
      playbackError();
    } else {
      sync();
      buffering.value = false;
    }
  }
}
async function togglePlay() {
  const element = media.value;
  if (!element) return;
  autoplayAttempted = true;
  if (!element.paused) {
    userPaused = true;
    element.pause();
    return;
  }
  userPaused = false;
  try {
    await element.play();
    if (media.value === element) sync();
  } catch (reason) {
    if (media.value === element && !(reason instanceof DOMException && reason.name === "AbortError")) {
      playbackError();
    }
  }
}
function playbackError() {
  autoplayAttempted = true;
  const code = media.value?.error?.code;
  error.value = code === 2 ? "无法读取本地媒体，文件可能已移动、删除或更改。"
    : code === 3 ? "媒体无法解码，文件可能已损坏或当前系统缺少所需解码器。"
      : "当前播放器无法播放此文件。容器或编码可能不受支持，也可能是文件已损坏。";
  buffering.value = false;
}
function seek(value: number) {
  if (media.value && duration.value) media.value.currentTime = Math.min(duration.value, Math.max(0, value));
}
function changeVolume(event: Event) {
  if (!media.value) return;
  media.value.volume = (event.target as HTMLInputElement).valueAsNumber;
  media.value.muted = false;
}
function changeRate(event: Event) {
  if (media.value) media.value.playbackRate = Number((event.target as HTMLSelectElement).value);
}
function handleKeys(event: KeyboardEvent) {
  const target = event.target;
  if (target instanceof HTMLElement && target.closest("button, input, select, textarea, a, [contenteditable]")) return;
  if (error.value) return;
  switch (event.code) {
    case "Space": void togglePlay(); break;
    case "ArrowLeft": seek(time.value - 5); break;
    case "ArrowRight": seek(time.value + 5); break;
    default: return;
  }
  event.preventDefault();
}
watch(
  () => [props.src, props.audio] as const,
  ([src]) => {
    playEpoch++;
    autoplayAttempted = false;
    userPaused = false;
    error.value = "";
    paused.value = true;
    time.value = 0;
    duration.value = 0;
    buffering.value = Boolean(src);
    if (src) void attemptAutoplay();
  },
  { immediate: true, flush: "post" },
);

watch(
  media,
  (element) => {
    if (element && props.src) void attemptAutoplay();
  },
  { flush: "post" },
);

onBeforeUnmount(() => {
  playEpoch++;
  autoplayAttempted = true;
  const element = media.value;
  if (element) {
    element.pause();
    element.removeAttribute("src");
    element.load();
  }
});
</script>

<template>
  <section ref="player" class="media-player" :class="{ 'media-player--audio': audio, 'viewer-expanded': fullscreen }" aria-label="媒体播放器"
    tabindex="0" @keydown="handleKeys" @fullscreenchange="syncFullscreen">
    <div class="media-stage">
      <div v-if="audio" class="audio-art">
        <img v-if="coverSource && !imageFailed" :src="coverSource" alt="作品封面" @error="imageFailed = true" />
        <Music v-else :size="58" :stroke-width="1.25" />
      </div>
      <component :is="audio ? 'audio' : 'video'" ref="media" class="media-element" :src="src" preload="auto" playsinline
        @loadedmetadata="sync" @durationchange="sync" @timeupdate="sync" @play="sync" @pause="sync" @ended="sync"
        @ratechange="sync" @volumechange="sync" @waiting="buffering = true" @canplay="buffering = false"
        @playing="buffering = false" @error="playbackError" />
      <div v-if="error" class="media-message" role="alert">
        <span>{{ error }}</span><button class="viewer-command" type="button" @click="emit('external')">使用系统播放器打开</button>
      </div>
      <span v-else-if="buffering" class="media-loading" role="status">正在加载媒体…</span>
    </div>
    <div class="viewer-controls media-controls">
      <button class="viewer-command viewer-icon play-button" type="button" :disabled="!!error"
        :aria-label="paused ? '播放' : '暂停'" :title="paused ? '播放' : '暂停'" @click="togglePlay">
        <Play v-if="paused" :size="20" /><Pause v-else :size="20" />
      </button>
      <template v-if="audio">
        <button class="viewer-command viewer-icon audio-skip" type="button" aria-label="后退 5 秒" title="后退 5 秒" :disabled="!duration" @click="seek(time - 5)"><RotateCcw :size="17" /></button>
        <button class="viewer-command viewer-icon audio-skip" type="button" aria-label="前进 5 秒" title="前进 5 秒" :disabled="!duration" @click="seek(time + 5)"><RotateCw :size="17" /></button>
      </template>
      <div class="media-progress">
        <input type="range" min="0" :max="duration || 1" :value="time" step="0.05" aria-label="播放进度"
          :style="{ '--range-filled': (duration ? time / duration * 100 : 0) + '%' }"
          :aria-valuetext="formatDuration(time) || '00:00'" :disabled="!duration" @input="seek(($event.target as HTMLInputElement).valueAsNumber)" />
        <span>{{ formatDuration(time) || "00:00" }} / {{ formatDuration(duration) || "00:00" }}</span>
      </div>
      <button class="viewer-command viewer-icon" type="button" :aria-label="muted ? '取消静音' : '静音'" :title="muted ? '取消静音' : '静音'" @click="media && (media.muted = !muted)">
        <VolumeX v-if="muted || !volume" :size="18" /><Volume2 v-else :size="18" />
      </button>
      <input class="media-volume" type="range" min="0" max="1" step="0.01" :value="muted ? 0 : volume" aria-label="音量"
        :style="{ '--range-filled': (muted ? 0 : volume * 100) + '%' }" @input="changeVolume" />
      <select class="media-speed" :value="speed" aria-label="播放倍速" @change="changeRate">
        <option v-for="rate in [0.5, 0.75, 1, 1.25, 1.5, 2]" :key="rate" :value="rate">{{ rate }}×</option>
      </select>
      <button v-if="!audio" class="viewer-command viewer-icon" type="button" :aria-label="fullscreen ? '退出全屏' : '全屏'" :title="fullscreen ? '退出全屏' : '全屏'" @click="toggleFullscreen">
        <Minimize v-if="fullscreen" :size="18" /><Maximize v-else :size="18" />
      </button>
    </div>
  </section>
</template>

<style scoped>
.media-player { flex: 1; min-height: 0; min-width: 0; display: flex; flex-direction: column; background: var(--bg-color); }
.media-player:focus-visible { outline: 2px solid var(--focus-ring); outline-offset: -2px; }
.media-player:fullscreen { display: flex; }
.media-stage { flex: 1; min-height: 0; display: grid; place-items: center; position: relative; overflow: hidden; background: #141719; }
.media-player--audio .media-stage { background: var(--input-bg); }
.media-element { width: 100%; height: 100%; min-height: 0; object-fit: contain; }
audio.media-element { display: none; }
.audio-art {
  display: grid; place-items: center; width: min(50vw, 300px, 49vh); aspect-ratio: 1; overflow: hidden;
  border-radius: 16px; color: var(--text-sub); background: var(--card-bg);
}
.audio-art img { width: 100%; height: 100%; object-fit: cover; }
.media-controls { border-top: 1px solid var(--border); padding-block: 10px; }
.play-button { color: var(--primary-text); background: var(--primary); }
.play-button:hover:not(:disabled) { background: var(--primary-hover); color: var(--primary-text); }
.media-progress { display: flex; align-items: center; gap: 10px; flex: 1; min-width: 0; }
.media-progress span { font-size: 12px; color: var(--text-assist); white-space: nowrap; font-variant-numeric: tabular-nums; }
.media-controls input { appearance: none; min-width: 0; height: 20px; margin: 0; background: transparent; cursor: pointer; }
.media-controls input::-webkit-slider-runnable-track {
  height: 5px; border-radius: 4px;
  background: linear-gradient(to right, var(--primary-hover) var(--range-filled), var(--border) var(--range-filled));
}
.media-controls input::-webkit-slider-thumb {
  appearance: none; margin-top: -4px; width: 13px; height: 13px; border-radius: 50%; background: var(--primary-hover);
}
.media-controls input:focus-visible { outline: 2px solid var(--focus-ring); outline-offset: 2px; border-radius: 4px; }
.media-progress input { flex: 1; width: 100%; }
.media-volume { width: clamp(30px, 8vw, 85px); }
.media-speed { font: inherit; color: var(--text-assist); border: 0; background: var(--input-bg); border-radius: 7px; padding: 5px; }
.media-message { position: absolute; inset: 0; display: grid; align-content: center; justify-items: center; gap: 10px; padding: 16px; text-align: center; background: var(--card-bg); }
.media-message .viewer-command { background: var(--input-bg); }
.media-loading { position: absolute; bottom: 16px; color: white; background: #24292d; padding: 5px 10px; border-radius: 6px; font-size: 13px; }
@media (max-width: 520px) {
  .media-controls { gap: 3px; flex-wrap: wrap; }
  .media-progress { order: -1; flex-basis: 100%; }
  .media-volume { width: 60px; }
  .media-speed { margin-left: auto; }
}
</style>
