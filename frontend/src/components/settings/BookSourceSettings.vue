<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { FolderOpen, Plus, Trash2 } from "@lucide/vue";
import { AppService, type SourceInfo } from "../../mygo";
import { usePlatformCapabilities } from "../../composables/usePlatformCapabilities";

const sources = ref<SourceInfo[]>([]);
const loading = ref(false);
const busy = ref(false);
const message = ref("");
const failed = ref(false);
const capabilities = usePlatformCapabilities();

const builtinSources = computed(() => sources.value.filter((item) => item.builtin));
const customSources = computed(() => sources.value.filter((item) => !item.builtin));

async function refresh() {
  loading.value = true;
  try {
    sources.value = (await AppService.listBookSources()) ?? [];
  } catch {
    failed.value = true;
    message.value = "无法读取文学书源列表";
  } finally {
    loading.value = false;
  }
}

onMounted(() => {
  void refresh();
});

async function handleImport() {
  if (busy.value) return;
  busy.value = true;
  message.value = "";
  failed.value = false;
  try {
    const imported = await AppService.importBookSource();
    if (imported?.id) {
      await refresh();
      message.value = `已导入「${imported.name}」`;
    }
  } catch (error) {
    failed.value = true;
    message.value = error instanceof Error ? error.message : "导入书源失败";
  } finally {
    busy.value = false;
  }
}

async function handleToggle(item: SourceInfo) {
  if (busy.value) return;
  busy.value = true;
  message.value = "";
  failed.value = false;
  try {
    await AppService.setBookSourceEnabled(item.id, !item.enabled);
    await refresh();
  } catch (error) {
    failed.value = true;
    message.value = error instanceof Error ? error.message : "更新书源状态失败";
  } finally {
    busy.value = false;
  }
}

async function handleDelete(item: SourceInfo) {
  if (busy.value || item.builtin) return;
  busy.value = true;
  message.value = "";
  failed.value = false;
  try {
    await AppService.deleteBookSource(item.id);
    await refresh();
    message.value = `已删除「${item.name}」`;
  } catch (error) {
    failed.value = true;
    message.value = error instanceof Error ? error.message : "删除书源失败";
  } finally {
    busy.value = false;
  }
}

async function handleOpenDir() {
  message.value = "";
  failed.value = false;
  try {
    await AppService.openBookSourceDirectory();
  } catch (error) {
    failed.value = true;
    message.value = error instanceof Error ? error.message : "无法打开书源目录";
  }
}

function hostOf(raw: string) {
  try {
    return new URL(raw).host;
  } catch {
    return raw;
  }
}
</script>

<template>
  <div class="book-source-settings">
    <div v-if="builtinSources.length > 0" class="bs-group">
      <div class="bs-group__header">
        <span class="bs-group__label">内置来源</span>
        <small>随应用默认启用，仅用于按需查找备选来源</small>
      </div>
      <ul class="bs-list">
        <li v-for="item in builtinSources" :key="item.id" class="bs-item" :class="{ 'bs-item--off': !item.enabled }">
          <div class="bs-item__info">
            <div class="bs-item__title">
              <strong>{{ item.name }}</strong>
              <span class="bs-tag bs-tag--builtin">内置</span>
              <span v-if="item.searchable" class="bs-tag">可搜索</span>
              <span v-if="!item.enabled" class="bs-tag bs-tag--muted">已停用</span>
            </div>
            <div class="bs-item__meta">
              <span>{{ hostOf(item.base) }}</span>
              <span v-if="item.edition">· {{ item.edition }}</span>
            </div>
          </div>
          <div class="bs-item__controls">
            <button
              type="button"
              role="switch"
              class="bs-switch"
              :class="{ 'bs-switch--on': item.enabled }"
              :aria-checked="item.enabled"
              :aria-label="`切换内置书源 ${item.name}`"
              :disabled="busy"
              @click="handleToggle(item)"
            >
              <span class="bs-switch__thumb"></span>
            </button>
          </div>
        </li>
      </ul>
    </div>

    <div class="bs-group">
      <div class="bs-group__header">
        <span class="bs-group__label">自定义来源</span>
      </div>
      <div class="bs-actions">
        <button type="button" class="bs-btn bs-btn--primary" :disabled="busy" @click="handleImport">
          <Plus :size="14" />
          <span>导入书源 JSON</span>
        </button>
          <button v-if="capabilities.externalFiles" type="button" class="bs-btn" :disabled="busy" @click="handleOpenDir">
          <FolderOpen :size="14" />
          <span>打开目录</span>
        </button>
      </div>

      <p v-if="!loading && customSources.length === 0" class="bs-empty">
        暂未导入自定义 JSON 书源；普通使用无需导入，可直接通过内置来源按需查找备选。
      </p>

      <ul v-else class="bs-list">
        <li v-for="item in customSources" :key="item.id" class="bs-item" :class="{ 'bs-item--off': !item.enabled }">
          <div class="bs-item__info">
            <div class="bs-item__title">
              <strong>{{ item.name }}</strong>
              <span v-if="item.searchable" class="bs-tag">可搜索</span>
              <span v-if="!item.enabled" class="bs-tag bs-tag--muted">已停用</span>
            </div>
            <div class="bs-item__meta">
              <span>{{ hostOf(item.base) }}</span>
              <span v-if="item.edition">· {{ item.edition }}</span>
            </div>
          </div>
          <div class="bs-item__controls">
            <button
              type="button"
              role="switch"
              class="bs-switch"
              :class="{ 'bs-switch--on': item.enabled }"
              :aria-checked="item.enabled"
              :aria-label="`切换书源 ${item.name}`"
              :disabled="busy"
              @click="handleToggle(item)"
            >
              <span class="bs-switch__thumb"></span>
            </button>
            <button
              type="button"
              class="bs-delete"
              :aria-label="`删除书源 ${item.name}`"
              title="删除书源"
              :disabled="busy"
              @click="handleDelete(item)"
            >
              <Trash2 :size="14" />
            </button>
          </div>
        </li>
      </ul>
    </div>

    <p v-if="message" class="bs-message" :class="{ 'bs-message--error': failed }" :role="failed ? 'alert' : 'status'">
      {{ message }}
    </p>
  </div>
</template>

<style scoped>
.book-source-settings {
  display: grid;
  gap: 14px;
  font-size: 13px;
}
.bs-group {
  display: grid;
  gap: 8px;
}
.bs-group__header {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 4px 8px;
}
.bs-group__label {
  font-size: 12.5px;
  font-weight: 500;
  color: var(--text-main);
}
.bs-group__header small {
  font-size: 11.5px;
  color: var(--text-sub);
}
.bs-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}
.bs-btn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 6px 11px;
  border: 1px solid var(--border);
  border-radius: 7px;
  background: var(--input-bg);
  color: var(--text-main);
  font-size: 12.5px;
  cursor: pointer;
  transition: background-color 0.15s ease, border-color 0.15s ease, color 0.15s ease;
}
.bs-btn:hover:not(:disabled) {
  background: var(--hover-bg);
}
.bs-btn--primary:hover:not(:disabled) {
  border-color: var(--primary);
  color: var(--primary);
}
.bs-btn:disabled {
  opacity: 0.6;
  cursor: default;
}
.bs-empty {
  margin: 0;
  color: var(--text-sub);
  font-size: 12px;
  line-height: 1.5;
}
.bs-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: grid;
  gap: 7px;
}
.bs-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 8px 10px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--input-bg);
}
.bs-item--off {
  opacity: 0.68;
}
.bs-item__info {
  min-width: 0;
  display: grid;
  gap: 2px;
}
.bs-item__title {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 5px;
}
.bs-item__title strong {
  font-size: 13px;
  font-weight: 500;
  color: var(--text-main);
}
.bs-item__meta {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
  color: var(--text-sub);
  font-size: 11.5px;
  overflow-wrap: anywhere;
}
.bs-tag {
  padding: 0 5px;
  border-radius: 999px;
  background: var(--selection-soft);
  color: var(--primary);
  font-size: 10.5px;
  line-height: 1.55;
}
.bs-tag--builtin {
  background: var(--hover-bg);
  color: var(--text-main);
}
.bs-tag--muted {
  background: var(--hover-bg);
  color: var(--text-sub);
}
.bs-item__controls {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
}
.bs-switch {
  position: relative;
  width: 34px;
  height: 19px;
  padding: 0;
  border: 0;
  border-radius: 999px;
  background: var(--border);
  cursor: pointer;
  transition: background-color 0.16s ease;
}
.bs-switch--on {
  background: var(--primary);
}
.bs-switch__thumb {
  position: absolute;
  top: 2px;
  left: 2px;
  width: 15px;
  height: 15px;
  border-radius: 50%;
  background: #fff;
  transition: transform 0.16s ease;
}
.bs-switch--on .bs-switch__thumb {
  transform: translateX(15px);
}
.bs-delete {
  display: grid;
  place-items: center;
  width: 26px;
  height: 26px;
  padding: 0;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--text-sub);
  cursor: pointer;
}
.bs-delete:hover:not(:disabled) {
  color: var(--danger-text);
  background: var(--hover-bg);
}
.bs-message {
  margin: 0;
  font-size: 12px;
  color: var(--text-sub);
}
.bs-message--error {
  color: var(--danger-text);
}
</style>
