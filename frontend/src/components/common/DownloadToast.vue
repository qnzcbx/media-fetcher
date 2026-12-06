<script setup lang="ts">
import { AlertCircle, AlertTriangle, X } from "@lucide/vue";
import type { DownloadToastItem } from "../../composables/useDownloads";

defineProps<{
  toasts: DownloadToastItem[];
}>();

const emit = defineEmits<{
  dismiss: [id: string];
  openDetails: [toast: DownloadToastItem];
}>();
</script>

<template>
  <aside
    v-if="toasts.length > 0"
    class="download-toast-stack"
    aria-label="下载通知"
    aria-live="polite"
  >
    <TransitionGroup name="toast">
      <div
        v-for="item in toasts"
        :key="item.id"
        class="download-toast"
        :class="`download-toast--${item.tone}`"
        role="status"
      >
        <span class="toast-icon" aria-hidden="true">
          <AlertTriangle v-if="item.tone === 'warning'" :size="17" />
          <AlertCircle v-else :size="17" />
        </span>
        <div class="toast-body">
          <div class="toast-title">{{ item.title }}</div>
          <p class="toast-summary">{{ item.summary }}</p>
          <div class="toast-actions">
            <button type="button" class="toast-link" @click="emit('openDetails', item)">
              查看详情
            </button>
          </div>
        </div>
        <button
          type="button"
          class="toast-close"
          aria-label="关闭通知"
          @click="emit('dismiss', item.id)"
        >
          <X :size="15" />
        </button>
      </div>
    </TransitionGroup>
  </aside>
</template>

<style scoped>
.download-toast-stack {
  position: fixed;
  right: 18px;
  bottom: 18px;
  z-index: 150;
  display: flex;
  flex-direction: column;
  gap: 10px;
  width: min(356px, calc(100vw - 32px));
  pointer-events: none;
}

.download-toast {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 12px 14px;
  border-radius: 12px;
  background: var(--card-bg);
  color: var(--text-main);
  border: 1px solid var(--border);
  box-shadow: 0 10px 28px var(--shadow-color);
  pointer-events: auto;
}

.download-toast--warning {
  border-left: 3px solid var(--warning-text);
}

.download-toast--error {
  border-left: 3px solid var(--danger);
}

.toast-icon {
  flex: none;
  margin-top: 2px;
  display: inline-flex;
}

.download-toast--warning .toast-icon {
  color: var(--warning-text);
}

.download-toast--error .toast-icon {
  color: var(--danger);
}

.toast-body {
  flex: 1;
  min-width: 0;
}

.toast-title {
  font-size: 13.5px;
  font-weight: 600;
  line-height: 1.35;
  color: var(--text-main);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.toast-summary {
  margin: 4px 0 0;
  font-size: 12.5px;
  line-height: 1.45;
  color: var(--text-sub);
  display: -webkit-box;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
  line-clamp: 2;
  overflow: hidden;
  overflow-wrap: anywhere;
}

.toast-actions {
  margin-top: 8px;
  display: flex;
  gap: 12px;
}

.toast-link {
  padding: 0;
  border: 0;
  background: transparent;
  color: var(--selection-text);
  font: inherit;
  font-size: 12.5px;
  font-weight: 500;
  cursor: pointer;
}

.toast-link:hover {
  text-decoration: underline;
}

.toast-link:focus-visible,
.toast-close:focus-visible {
  outline: 2px solid var(--focus-ring);
  outline-offset: 2px;
  border-radius: 4px;
}

.toast-close {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 24px;
  height: 24px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--text-sub);
  cursor: pointer;
}

.toast-close:hover {
  background: var(--hover-bg);
  color: var(--text-main);
}

.toast-enter-active,
.toast-leave-active {
  transition: opacity 0.2s ease, transform 0.2s ease;
}

.toast-enter-from,
.toast-leave-to {
  opacity: 0;
  transform: translateY(8px);
}
</style>
