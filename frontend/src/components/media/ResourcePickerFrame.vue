<script setup lang="ts">
import { X } from "@lucide/vue";

defineProps<{
  episodic?: boolean;
  scrollBody?: boolean;
}>();

const emit = defineEmits<{ close: [] }>();
</script>

<template>
  <div class="modal-overlay">
    <section
      class="resource-modal"
      :class="{ 'is-pgc': episodic }"
      role="dialog"
      aria-modal="true"
      aria-labelledby="resource-picker-title"
    >
      <header class="rmodal-header">
        <h3 id="resource-picker-title">选择资源</h3>
        <button class="icon-btn" type="button" aria-label="关闭" @click="emit('close')">
          <X :size="20" />
        </button>
      </header>
      <div
        class="rmodal-body"
        :class="{ scrollable: scrollBody, 'themed-scrollbar': scrollBody || episodic }"
      >
        <slot />
      </div>
      <footer class="rmodal-footer"><slot name="footer" /></footer>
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
  padding: 18px 24px;
  border-bottom: 1px solid var(--border);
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
  .resource-modal:not(.is-pgc) {
    height: min(640px, calc(100vh - 24px));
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

.icon-btn:hover {
  background: var(--input-bg);
}
</style>
