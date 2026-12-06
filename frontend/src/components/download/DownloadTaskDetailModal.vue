<script setup lang="ts">
import { computed } from "vue";
import {
  DialogRoot,
  DialogPortal,
  DialogOverlay,
  DialogContent,
  DialogTitle,
  DialogDescription,
} from "reka-ui";
import type { GalleryCard } from "../../composables/useDownloads";
import {
  canExportPartialProgress,
  canResumeProgress,
  formatDownloadErrorSummary,
  pauseReasonLabel,
} from "../../utils/downloadStatus";

const props = defineProps<{
  card?: GalleryCard;
  busy?: boolean;
}>();

const emit = defineEmits<{
  close: [];
  resume: [card: GalleryCard];
  exportPartial: [card: GalleryCard];
}>();

const progress = computed(() => props.card?.taskProgress ?? props.card?.progress);
const summary = computed(() => formatDownloadErrorSummary(progress.value));
const canResume = computed(() =>
  props.card ? canResumeProgress(props.card.status, props.card.taskProgress) : false,
);
const canExportPartial = computed(() =>
  props.card ? canExportPartialProgress(props.card.status, props.card.taskProgress) : false,
);
const isBookArchive = computed(() => (progress.value?.archiveTotal ?? 0) > 0);
const archiveStats = computed(() => {
  const p = progress.value;
  if (!p || !p.archiveTotal) return null;
  const ready = p.archiveReady ?? 0;
  const total = p.archiveTotal;
  const failed = p.archiveFailed ?? 0;
  const pending = Math.max(0, total - ready - failed);
  return { total, ready, failed, pending, skipped: p.archiveSkipped ?? 0 };
});
const statusText = computed(() => {
  if (!props.card) return "";
  if (props.card.status === "failed") return "下载失败";
  if (props.card.status === "paused") return pauseReasonLabel(props.card.taskProgress?.pauseReason);
  return props.card.status;
});
const technicalDetail = computed(() => {
  const detail = progress.value?.errorDetail?.trim();
  if (detail) return detail;
  const code = progress.value?.errorCode?.trim();
  return code ? `errorCode=${code}` : "";
});
</script>

<template>
  <DialogRoot :open="!!card" @update:open="(open) => !open && emit('close')">
    <DialogPortal>
      <DialogOverlay class="detail-overlay" />
      <DialogContent class="detail-dialog" @escape-key-down.stop>
        <DialogTitle class="detail-title">任务详情</DialogTitle>
        <DialogDescription class="detail-name">
          {{ card?.title || "下载任务" }}
        </DialogDescription>

        <dl class="detail-grid">
          <div class="detail-row">
            <dt>当前状态</dt>
            <dd>{{ statusText }}</dd>
          </div>
          <div class="detail-row">
            <dt>原因说明</dt>
            <dd>{{ summary }}</dd>
          </div>
          <template v-if="archiveStats">
            <div class="detail-row">
              <dt>章节进度</dt>
              <dd>
                已获取 {{ archiveStats.ready }} / {{ archiveStats.total }} 章
                <span v-if="archiveStats.failed > 0"> · 失败 {{ archiveStats.failed }} 章</span>
                <span v-if="archiveStats.pending > 0"> · 未开始 {{ archiveStats.pending }} 章</span>
              </dd>
            </div>
            <div v-if="archiveStats.skipped > 0" class="detail-row">
              <dt>目录跳过</dt>
              <dd>{{ archiveStats.skipped }} 章不可访问或需订阅</dd>
            </div>
          </template>
          <div class="detail-row">
            <dt>是否可继续</dt>
            <dd>{{ canResume ? "是（将复用已获取缓存）" : "否（剩余章节受限或需重新处理）" }}</dd>
          </div>
          <div v-if="isBookArchive" class="detail-row">
            <dt>导出已获取章节</dt>
            <dd>{{ canExportPartial ? "可用（仅在您确认后生成选集）" : "当前无可导出的已获取章节" }}</dd>
          </div>
        </dl>

        <details v-if="technicalDetail" class="tech-details">
          <summary>查看技术详情</summary>
          <pre class="tech-code">{{ technicalDetail }}</pre>
        </details>

        <div class="detail-buttons">
          <button type="button" class="btn-secondary" @click="emit('close')">关闭</button>
          <button
            v-if="card && canResume"
            type="button"
            class="btn-secondary"
            :disabled="busy"
            @click="emit('resume', card)"
          >
            继续下载
          </button>
          <button
            v-if="card && canExportPartial"
            type="button"
            class="btn-primary"
            :disabled="busy"
            @click="emit('exportPartial', card)"
          >
            导出已获取章节
          </button>
        </div>
      </DialogContent>
    </DialogPortal>
  </DialogRoot>
</template>

<style scoped>
.detail-overlay {
  position: fixed;
  inset: 0;
  background: var(--overlay-bg);
  z-index: var(--layer-confirm-overlay);
}

.detail-dialog {
  position: fixed;
  left: 50%;
  top: 50%;
  transform: translate(-50%, -50%);
  background: var(--card-bg);
  color: var(--text-main);
  border: 1px solid var(--border);
  border-radius: 14px;
  padding: 22px 24px;
  width: min(440px, calc(100vw - 48px));
  max-height: 82vh;
  overflow: auto;
  z-index: var(--layer-confirm);
  box-shadow: 0 14px 36px var(--shadow-color);
}

.detail-title {
  margin: 0;
  font-size: 17px;
  font-weight: 600;
}

.detail-name {
  margin: 6px 0 14px;
  font-size: 14px;
  color: var(--text-sub);
  overflow-wrap: anywhere;
}

.detail-grid {
  margin: 0;
  display: grid;
  gap: 10px;
}

.detail-row {
  display: grid;
  grid-template-columns: 96px minmax(0, 1fr);
  gap: 10px;
  font-size: 13px;
  line-height: 1.5;
}

.detail-row dt {
  color: var(--text-sub);
}

.detail-row dd {
  margin: 0;
  color: var(--text-main);
  overflow-wrap: anywhere;
}

.tech-details {
  margin-top: 14px;
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 8px 10px;
  background: var(--input-bg);
  font-size: 12.5px;
}

.tech-details summary {
  cursor: pointer;
  color: var(--text-sub);
  user-select: none;
}

.tech-code {
  margin: 8px 0 0;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 11.5px;
  line-height: 1.45;
  color: var(--text-main);
}

.detail-buttons {
  margin-top: 18px;
  display: flex;
  justify-content: flex-end;
  gap: 10px;
  flex-wrap: wrap;
}

.btn-secondary,
.btn-primary {
  padding: 8px 14px;
  border-radius: 8px;
  font: inherit;
  font-size: 13.5px;
  cursor: pointer;
}

.btn-secondary {
  border: 1px solid var(--border);
  background: transparent;
  color: var(--text-main);
}

.btn-secondary:hover:not(:disabled) {
  background: var(--hover-bg);
}

.btn-primary {
  border: 0;
  background: var(--primary);
  color: var(--primary-text);
  font-weight: 500;
}

.btn-primary:hover:not(:disabled) {
  background: var(--primary-hover);
}

.btn-secondary:disabled,
.btn-primary:disabled {
  opacity: 0.55;
  cursor: default;
}
</style>
