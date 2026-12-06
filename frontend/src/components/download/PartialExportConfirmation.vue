<script setup lang="ts">
import { ref } from "vue";
import {
  DialogRoot,
  DialogPortal,
  DialogOverlay,
  DialogContent,
  DialogTitle,
  DialogDescription,
} from "reka-ui";
import type { PartialExportPrompt } from "../../composables/useDownloads";

defineProps<{
  prompt?: PartialExportPrompt;
  busy: boolean;
  error: string;
}>();

const emit = defineEmits<{
  cancel: [];
  confirm: [];
}>();

const cancelBtn = ref<HTMLButtonElement>();
</script>

<template>
  <DialogRoot
    :open="!!prompt"
    @update:open="(open) => !open && !busy && emit('cancel')"
  >
    <DialogPortal>
      <DialogOverlay class="export-overlay" />
      <DialogContent
        class="export-dialog"
        @open-auto-focus.prevent="cancelBtn?.focus()"
        @escape-key-down.stop
      >
        <DialogTitle class="export-title">导出已获取章节</DialogTitle>
        <p class="export-book">{{ prompt?.title }}</p>
        <DialogDescription class="export-summary">
          已选择 {{ prompt?.total ?? 0 }} 章，已获取 {{ prompt?.ready ?? 0 }} 章，{{ prompt?.missing ?? 0 }} 章未获取。是否将已获取的 {{ prompt?.ready ?? 0 }} 章生成选集？
        </DialogDescription>
        <p class="export-note">
          仅使用本地已校验的章节缓存按原目录顺序生成选集，不会向未获取章节插入空章或报错文本；导出成功后再清理任务缓存。
        </p>
        <p v-if="error" role="alert" class="export-error">{{ error }}</p>
        <div class="export-buttons">
          <button
            ref="cancelBtn"
            type="button"
            class="btn-cancel"
            :disabled="busy"
            @click="emit('cancel')"
          >
            取消
          </button>
          <button
            type="button"
            class="btn-confirm"
            :disabled="busy"
            @click="emit('confirm')"
          >
            {{ busy ? "生成选集中…" : "确认导出选集" }}
          </button>
        </div>
      </DialogContent>
    </DialogPortal>
  </DialogRoot>
</template>

<style scoped>
.export-overlay {
  position: fixed;
  inset: 0;
  background: var(--overlay-bg);
  z-index: var(--layer-confirm-overlay);
}

.export-dialog {
  position: fixed;
  left: 50%;
  top: 50%;
  transform: translate(-50%, -50%);
  background: var(--card-bg);
  color: var(--text-main);
  border: 1px solid var(--border);
  border-radius: 14px;
  padding: 22px 24px;
  width: min(400px, calc(100vw - 48px));
  max-height: 80vh;
  overflow: auto;
  z-index: var(--layer-confirm);
  box-shadow: 0 14px 36px var(--shadow-color);
}

.export-title {
  margin: 0;
  font-size: 17px;
  font-weight: 600;
}

.export-book {
  margin: 8px 0 0;
  font-size: 14px;
  font-weight: 500;
  color: var(--text-main);
  overflow-wrap: anywhere;
}

.export-summary {
  margin: 10px 0 0;
  font-size: 13.5px;
  line-height: 1.55;
  color: var(--text-main);
}

.export-note {
  margin: 8px 0 0;
  font-size: 12.5px;
  line-height: 1.5;
  color: var(--text-sub);
}

.export-error {
  margin: 12px 0 0;
  padding: 8px 10px;
  border-radius: 8px;
  background: var(--error-bg);
  color: var(--error-text);
  font-size: 12.5px;
  line-height: 1.45;
}

.export-buttons {
  margin-top: 18px;
  display: flex;
  justify-content: flex-end;
  gap: 10px;
}

.btn-cancel,
.btn-confirm {
  padding: 8px 14px;
  border-radius: 8px;
  font: inherit;
  font-size: 13.5px;
  cursor: pointer;
}

.btn-cancel {
  border: 1px solid var(--border);
  background: transparent;
  color: var(--text-main);
}

.btn-cancel:hover:not(:disabled) {
  background: var(--hover-bg);
}

.btn-confirm {
  border: 0;
  background: var(--primary);
  color: var(--primary-text);
  font-weight: 500;
}

.btn-confirm:hover:not(:disabled) {
  background: var(--primary-hover);
}

.btn-cancel:disabled,
.btn-confirm:disabled {
  opacity: 0.55;
  cursor: default;
}
</style>
