<script setup lang="ts">
import { ref, watch } from "vue";
import { CheckCircle, LockKeyhole, Music } from "@lucide/vue";

// 视频/音频共用的媒体质量卡片：只负责展示与点击，不感知具体业务 ID。
const props = withDefaults(
  defineProps<{
    cover?: string;
    label: string;
    details?: string;
    selectionLabel?: string;
    sizeLabel?: string;
    duration?: string;
    badge?: string;
    selected?: boolean;
    kind?: "video" | "audio";
    locked?: boolean;
    accentLabel?: boolean;
    coverOnly?: boolean;
  }>(),
  {
    selected: false,
    kind: "video",
    locked: false,
    accentLabel: false,
  },
);

const emit = defineEmits<{
  (e: "select"): void;
}>();

const failed = ref(false);
watch(
  () => props.cover,
  () => {
    failed.value = false;
  },
);
</script>

<template>
  <div
    class="media-card"
    :class="{ active: selected, locked, 'accent-label': accentLabel, 'cover-only': coverOnly }"
  >
    <button
      class="card-select"
      type="button"
      :aria-label="selectionLabel || label"
      :aria-pressed="locked ? undefined : selected"
      :title="details"
      @click="emit('select')"
    />
    <div class="media-cover">
      <img v-if="cover && !failed" :src="cover" alt="" @error="failed = true" />
      <div v-else class="cover-placeholder">
        {{ cover === undefined && !failed ? "加载中..." : "暂无封面" }}
      </div>
      <span v-if="sizeLabel && !locked" class="cover-badge size-badge">{{ sizeLabel }}</span>
      <span v-if="duration" class="cover-badge duration-badge">{{ duration }}</span>
      <span v-if="badge" class="cover-badge type-badge">{{ badge }}</span>
      <Music v-if="kind === 'audio' && !locked" class="kind-badge" :size="22" aria-hidden="true" />
      <div v-if="locked" class="lock-overlay">
        <LockKeyhole :size="28" color="#fff" />
      </div>
      <div v-else-if="selected" class="check">
        <CheckCircle :size="20" />
      </div>
    </div>
    <div v-if="!coverOnly" class="media-label" :class="{ 'interactive-label': $slots.label }">
      <slot name="label">{{ label }}</slot>
    </div>
  </div>
</template>

<style scoped>
.media-card {
  @apply relative overflow-hidden rounded-lg cursor-pointer;
  background: var(--card-bg);
  border: 2px solid transparent;
  transition: all 0.2s;
  box-shadow: 0 2px 8px var(--shadow-color);
}

.media-card:hover {
  box-shadow: 0 4px 12px var(--shadow-color);
}

.media-card:has(:focus-visible) {
  outline: 2px solid var(--primary);
  outline-offset: 2px;
}

.card-select {
  position: absolute;
  inset: 0;
  width: 100%;
  z-index: 1;
  padding: 0;
  border: 0;
  outline: none;
  background: transparent;
  cursor: pointer;
}

.media-card.active {
  border-color: var(--primary);
}

.media-cover {
  @apply relative w-full;
  aspect-ratio: 16/9;
  background: var(--input-bg);
}

.cover-only .media-cover {
  aspect-ratio: 1;
}
.cover-only .media-cover img {
  display: block;
}

.media-cover img {
  @apply w-full h-full object-cover;
}

.cover-placeholder {
  @apply flex items-center justify-center w-full h-full;
  color: var(--text-sub);
  font-size: 12px;
}

.kind-badge {
  @apply absolute top-1/2 left-1/2 rounded-full;
  transform: translate(-50%, -50%);
  width: 38px;
  height: 38px;
  padding: 8px;
  background: rgba(19, 21, 26, 0.45);
  color: #fff;
  box-sizing: content-box;
}

.lock-overlay {
  @apply absolute inset-0 flex items-center justify-center;
  background: rgba(0, 0, 0, 0.5);
}

.check {
  @apply absolute top-2 right-2 flex rounded-full;
  color: var(--primary);
  background: #fff;
}

.cover-badge {
  position: absolute;
  padding: 3px 7px;
  border-radius: 5px;
  background: rgb(0 0 0 / 56%);
  color: white;
  font-size: 11px;
  font-variant-numeric: tabular-nums;
}

.size-badge {
  top: 8px;
  left: 8px;
}
.duration-badge {
  bottom: 8px;
  right: 8px;
}
.type-badge {
  bottom: 8px;
  left: 8px;
}

.media-label {
  display: flex;
  align-items: center;
  justify-content: center;
  height: 44px;
  padding: 0 8px;
  font-size: 14px;
  font-weight: 500;
  white-space: nowrap;
}

.interactive-label {
  position: relative;
  z-index: 2;
  pointer-events: none;
}

.interactive-label :slotted(*) {
  pointer-events: auto;
}

.media-card.accent-label .media-label {
  color: var(--primary);
}
</style>
