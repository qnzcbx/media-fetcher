<script setup lang="ts">
import { X } from "@lucide/vue";

const props = defineProps<{
  episodic?: boolean;
  scrollBody?: boolean;
  autoHeight?: boolean;
  title?: string;
  closeDisabled?: boolean;
  overlayClickClose?: boolean;
}>();

const emit = defineEmits<{ close: [] }>();

const handleClose = () => {
  if (props.closeDisabled) return;
  emit("close");
};

const handleOverlayClick = () => {
  if (!props.overlayClickClose || props.closeDisabled) return;
  emit("close");
};
</script>

<template>
  <div class="modal-overlay" @click.self="handleOverlayClick">
    <section
      class="resource-modal"
      :class="{ 'is-pgc': episodic, 'is-auto-height': autoHeight }"
      role="dialog"
      aria-modal="true"
      aria-labelledby="resource-picker-title"
    >
      <header class="rmodal-header">
        <div class="rmodal-header-main">
          <slot name="header">
            <h3 id="resource-picker-title">{{ title || "选择资源" }}</h3>
          </slot>
        </div>
        <button
          class="icon-btn"
          type="button"
          aria-label="关闭"
          :disabled="closeDisabled"
          @click="handleClose"
        >
          <X :size="20" />
        </button>
      </header>
      <div
        class="rmodal-body"
        :class="{ scrollable: scrollBody, 'themed-scrollbar': scrollBody || episodic }"
      >
        <slot />
      </div>
      <footer v-if="$slots.footer" class="rmodal-footer"><slot name="footer" /></footer>
    </section>
  </div>
</template>

<style scoped>
.resource-modal {
  display: flex;
  flex-direction: column;
  width: 680px;
  max-width: 90vw;
  height: min(640px, calc(100vh - 64px));
  max-height: calc(100vh - 32px);
  min-height: 0;
  overflow: hidden;
  border-radius: 16px;
  background: var(--card-bg);
  box-shadow: 0 8px 24px var(--shadow-color);
  color: var(--text-main);
}

.resource-modal.is-auto-height {
  height: auto;
  max-height: min(640px, calc(100vh - 64px));
}

.resource-modal.is-pgc {
  height: min(780px, calc(100vh - 40px));
  max-height: calc(100vh - 40px);
}

.rmodal-header {
  flex-shrink: 0;
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
  padding: 18px 24px;
  border-bottom: 1px solid var(--border);
}

.rmodal-header-main {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 10px;
}

.rmodal-header h3 {
  margin: 0;
  font-size: 18px;
}

.rmodal-body {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  gap: 14px;
  padding: 18px 24px;
}

.is-pgc .rmodal-body,
.rmodal-body.scrollable {
  overflow-y: auto;
}

.rmodal-footer {
  flex-shrink: 0;
  padding: 16px 24px;
  border-top: 1px solid var(--border);
}

@media (max-height: 480px), (max-width: 520px) {
  .resource-modal:not(.is-pgc):not(.is-auto-height) {
    height: min(640px, calc(100vh - 24px));
    max-height: calc(100vh - 24px);
  }
  .resource-modal.is-auto-height {
    height: auto;
    max-height: calc(100vh - 24px);
  }
  .resource-modal:not(.is-pgc) :is(.rmodal-header, .rmodal-body, .rmodal-footer) {
    padding: 12px 16px;
  }
}

:slotted(.error-msg) {
  flex-shrink: 0;
  margin: 0;
  color: var(--error-text);
  background: var(--error-bg);
  padding: 10px 12px;
  border-radius: 8px;
  font-size: 13px;
}

.icon-btn {
  flex-shrink: 0;
  background: none;
  border: none;
  display: flex;
  align-items: center;
  color: var(--text-main);
  cursor: pointer;
  padding: 6px 10px;
  border-radius: 6px;
  transition: background 0.2s;
}

.icon-btn:hover:not(:disabled) {
  background: var(--input-bg);
}

.icon-btn:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}
</style>
