<script setup lang="ts">
import { ref, useId, watch } from "vue";
import { Check } from "@lucide/vue";
import {
  CheckboxIndicator,
  CheckboxRoot,
  DialogContent,
  DialogDescription,
  DialogOverlay,
  DialogPortal,
  DialogRoot,
  DialogTitle,
} from "reka-ui";

export type LifecycleModalMode = "close" | "quit-downloading" | null;

const props = withDefaults(
  defineProps<{
    mode: LifecycleModalMode;
    activeDownload?: boolean;
    trayAvailable?: boolean;
    busy?: boolean;
  }>(),
  {
    activeDownload: false,
    trayAvailable: true,
    busy: false,
  },
);

const emit = defineEmits<{
  cancel: [];
  hideToTray: [remember: boolean];
  quitApp: [remember: boolean];
  confirmForceQuit: [];
}>();

const rememberChoice = ref(false);
const primaryBtn = ref<HTMLButtonElement>();
const checkboxId = useId();

watch(
  () => props.mode,
  () => {
    rememberChoice.value = false;
  },
);
</script>

<template>
  <DialogRoot
    :open="mode !== null"
    @update:open="(open) => !open && !busy && emit('cancel')"
  >
    <DialogPortal>
      <DialogOverlay class="lifecycle-overlay" />
      <DialogContent
        class="lifecycle-dialog"
        @open-auto-focus.prevent="primaryBtn?.focus()"
        @escape-key-down.stop
      >
        <template v-if="mode === 'close'">
          <DialogTitle class="dialog-title">关闭主窗口</DialogTitle>
          <DialogDescription class="dialog-desc">
            {{
              activeDownload
                ? "当前有下载任务正在进行中。隐藏至系统托盘后任务会在后台继续运行，退出应用将中断当前下载。"
                : "你可以将 MFetch 隐藏至系统托盘保持快捷访问，或直接退出应用。"
            }}
          </DialogDescription>

          <div class="remember-option">
            <CheckboxRoot
              :id="checkboxId"
              class="remember-checkbox"
              :model-value="rememberChoice"
              :disabled="busy"
              @update:model-value="(value) => (rememberChoice = value === true)"
            >
              <CheckboxIndicator class="checkbox-indicator">
                <Check :size="14" :stroke-width="2.5" />
              </CheckboxIndicator>
            </CheckboxRoot>
            <label :for="checkboxId" class="remember-label">
              <span>记住我的选择</span>
              <span class="remember-hint">后续可在「设置 - 常规」中修改</span>
            </label>
          </div>

          <div class="buttons">
            <button
              type="button"
              class="btn-secondary"
              :disabled="busy"
              @click="emit('cancel')"
            >
              取消
            </button>
            <button
              type="button"
              class="btn-secondary"
              :class="{ 'btn-danger-outline': activeDownload }"
              :disabled="busy"
              @click="emit('quitApp', rememberChoice)"
            >
              退出应用
            </button>
            <button
              v-if="trayAvailable"
              ref="primaryBtn"
              type="button"
              class="btn-primary"
              :disabled="busy"
              @click="emit('hideToTray', rememberChoice)"
            >
              隐藏至托盘
            </button>
          </div>
        </template>

        <template v-else-if="mode === 'quit-downloading'">
          <DialogTitle class="dialog-title">仍有下载任务进行中</DialogTitle>
          <DialogDescription class="dialog-desc">
            现在退出将取消正在进行的下载任务，并清理未完成的临时文件。你也可以先隐藏至系统托盘让任务在后台完成。
          </DialogDescription>

          <div class="buttons">
            <button
              ref="primaryBtn"
              type="button"
              class="btn-secondary"
              :disabled="busy"
              @click="emit('cancel')"
            >
              继续下载
            </button>
            <button
              v-if="trayAvailable"
              type="button"
              class="btn-secondary"
              :disabled="busy"
              @click="emit('hideToTray', false)"
            >
              隐藏至托盘
            </button>
            <button
              type="button"
              class="btn-danger"
              :disabled="busy"
              @click="emit('confirmForceQuit')"
            >
              {{ busy ? "正在退出..." : "确认退出" }}
            </button>
          </div>
        </template>
      </DialogContent>
    </DialogPortal>
  </DialogRoot>
</template>

<style scoped>
.lifecycle-overlay {
  position: fixed;
  inset: 0;
  background: var(--overlay-bg);
  z-index: var(--layer-confirm-overlay);
}

.lifecycle-dialog {
  position: fixed;
  left: 50%;
  top: 50%;
  transform: translate(-50%, -50%);
  background: var(--card-bg);
  color: var(--text-main);
  border: 1px solid var(--border);
  border-radius: 14px;
  padding: 24px;
  width: min(400px, calc(100vw - 48px));
  max-height: 80vh;
  overflow: auto;
  z-index: var(--layer-confirm);
  box-shadow: 0 12px 32px var(--shadow-color);
}

.dialog-title {
  font-size: 18px;
  font-weight: 600;
  line-height: 1.4;
  margin: 0 0 10px;
  text-align: left;
}

.dialog-desc {
  margin: 0;
  font-size: 13px;
  line-height: 1.6;
  color: var(--text-sub);
}

.remember-option {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  margin-top: 16px;
}

.remember-checkbox {
  display: grid;
  place-items: center;
  flex-shrink: 0;
  width: 18px;
  height: 18px;
  margin-top: 2px;
  padding: 0;
  border: 1px solid var(--border);
  border-radius: 4px;
  background: var(--input-bg);
  color: var(--selection-text);
  cursor: pointer;
}

.remember-checkbox[data-state="checked"] {
  background: var(--selection-bg);
  border-color: var(--primary);
}

.remember-checkbox:focus-visible {
  outline: 2px solid var(--focus-ring);
  outline-offset: 2px;
}

.checkbox-indicator {
  display: flex;
}

.remember-label {
  display: flex;
  flex-direction: column;
  gap: 2px;
  font-size: 13px;
  color: var(--text-main);
  cursor: pointer;
}

.remember-hint {
  font-size: 12px;
  color: var(--text-assist);
}

.buttons {
  display: flex;
  justify-content: flex-end;
  flex-wrap: wrap;
  gap: 10px;
  margin-top: 22px;
}

.btn-secondary,
.btn-primary,
.btn-danger {
  border-radius: 8px;
  padding: 8px 14px;
  font-size: 13px;
  font-weight: 500;
  cursor: pointer;
  transition: background-color 0.16s ease, border-color 0.16s ease, opacity 0.16s ease;
}

.btn-secondary {
  border: 1px solid var(--border);
  background: var(--input-bg);
  color: var(--text-main);
}

.btn-secondary:hover:not(:disabled) {
  background: var(--hover-bg);
}

.btn-danger-outline {
  color: var(--danger);
}

.btn-primary {
  border: 1px solid var(--primary);
  background: var(--primary);
  color: #fff;
}

.btn-primary:hover:not(:disabled) {
  background: var(--primary-hover);
  border-color: var(--primary-hover);
}

.btn-danger {
  border: 0;
  background: var(--danger);
  color: #fff;
}

.btn-danger:hover:not(:disabled) {
  opacity: 0.92;
}

.btn-secondary:disabled,
.btn-primary:disabled,
.btn-danger:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.btn-secondary:focus-visible,
.btn-primary:focus-visible,
.btn-danger:focus-visible {
  outline: 2px solid var(--focus-ring);
  outline-offset: 2px;
}
</style>
