<script setup lang="ts">
import { computed } from "vue";
import { progressPercent, type GalleryCard } from "../../composables/useDownloads";
import { shortPauseLabel, stageLabel } from "../../utils/downloadStatus";

const props = defineProps<{ card: GalleryCard; hasCover?: boolean; compact?: boolean }>();
const percent = computed(() => progressPercent(props.card.progress));
const archiveInfo = computed(() => {
  const p = props.card.taskProgress ?? props.card.progress;
  if (!p || !p.archiveTotal) return null;
  return {
    ready: p.archiveReady ?? 0,
    total: p.archiveTotal,
    failed: p.archiveFailed ?? 0,
  };
});
const label = computed(() => {
  const { status, progress, taskProgress } = props.card;
  if (status === "failed") return "下载失败";
  if (status === "cancelled") return "已取消";
  if (status === "cancelling") return "取消中";
  if (status === "queued") return "等待下载";
  if (status === "paused") return shortPauseLabel(taskProgress?.pauseReason ?? progress?.pauseReason);
  return stageLabel(["pausing", "processing"].includes(status) ? status : progress?.stage);
});
</script>

<template>
  <div
    v-if="card.status !== 'done'"
    class="shade"
    :class="{
      'shade--doc-plain': !compact && card.kind === 'document' && !hasCover,
      'shade--compact': compact,
    }"
    role="status"
    :aria-label="label"
  >
    <span v-if="!compact && card.kind === 'document' && !hasCover && card.title" class="shade-title" aria-hidden="true">
      {{ card.title }}
    </span>
    <strong v-if="card.status === 'running' && percent !== undefined">
      {{ percent }}%
    </strong>
    <span
      v-if="card.status === 'queued' || (card.status === 'running' && percent === undefined)"
      class="spinner"
      aria-hidden="true"
    ></span>
    <progress
      v-if="card.status === 'running' && percent !== undefined"
      :value="percent"
      max="100"
      :aria-label="label"
    />
    <span
      v-if="['queued', 'failed', 'cancelled', 'cancelling', 'paused', 'pausing', 'processing'].includes(card.status)"
      class="shade-status"
    >
      {{ label }}
    </span>
    <span v-if="archiveInfo && card.status !== 'cancelled'" class="shade-sub">
      {{ archiveInfo.ready }} / {{ archiveInfo.total }} 章
    </span>
  </div>
</template>

<style scoped>
.shade {
  position: absolute;
  inset: 0;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 6px;
  padding: 12px 10px;
  color: #fff;
  background: #151922a8;
  font-size: 13px;
  pointer-events: none;
  text-align: center;
}
.shade--doc-plain {
  background: #151922bd;
  padding-top: 32px;
}
.shade-title {
  max-width: 100%;
  font-size: 12.5px;
  font-weight: 600;
  line-height: 1.35;
  color: rgba(255, 255, 255, 0.94);
  display: -webkit-box;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
  line-clamp: 2;
  overflow: hidden;
  overflow-wrap: anywhere;
}
.shade-status {
  font-size: 13px;
  font-weight: 500;
  line-height: 1.3;
}
.shade-sub {
  font-size: 11.5px;
  color: rgba(255, 255, 255, 0.82);
  font-variant-numeric: tabular-nums;
}
strong {
  font-size: clamp(22px, 4vw, 38px);
  font-weight: 500;
  font-variant-numeric: tabular-nums;
  line-height: 1.1;
}
progress {
  width: 56%;
  height: 5px;
  accent-color: white;
}
.spinner {
  flex-shrink: 0;
  box-sizing: border-box;
  width: 32px;
  height: 32px;
  aspect-ratio: 1;
  border: 3px solid #ffffff35;
  border-top-color: white;
  border-right-color: white;
  border-radius: 50%;
  animation: spin 0.95s linear infinite;
}
.shade--compact {
  gap: 3px;
  padding: 4px 6px;
  font-size: 11px;
}
.shade--compact .spinner {
  width: 22px;
  height: 22px;
  border-width: 2.5px;
}
.shade--compact .shade-status {
  font-size: 11px;
  line-height: 1.2;
}
.shade--compact .shade-sub {
  font-size: 10.5px;
  line-height: 1.2;
}
.shade--compact strong {
  font-size: 15px;
}
.shade--compact progress {
  width: 70%;
  height: 3px;
}
@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}
@media (prefers-reduced-motion: reduce) {
  .spinner {
    animation: none;
  }
}
.fade-leave-active {
  transition: opacity 0.22s ease;
}
.fade-leave-to {
  opacity: 0;
}
</style>
