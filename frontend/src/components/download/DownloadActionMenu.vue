<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import {
  BookDown,
  CircleStop,
  ExternalLink,
  File,
  FileArchive,
  FolderInput,
  FolderOpen,
  Info,
  KeyRound,
  Link,
  PackageOpen,
  Pause,
  Play,
  RotateCcw,
  Trash2,
} from "@lucide/vue";
import type { GalleryCard } from "../../composables/useDownloads";
import { isArchiveCard } from "../../utils/archive";
import {
  canExportPartialProgress,
  canResumeProgress,
  hasTaskErrorDetails,
} from "../../utils/downloadStatus";
import { viewableSource } from "../../utils/url";

const props = defineProps<{
  card: GalleryCard;
  anchor: HTMLElement | null;
  busy?: boolean;
}>();
const emit = defineEmits<{
  action: [
    action:
      | "archive-view"
      | "archive-extract"
      | "archive-extract-to"
      | "retry-cleanup"
      | "reenter-passcode"
      | "file"
      | "folder"
      | "source"
      | "copy"
      | "recycle"
      | "retry"
      | "cancel"
      | "pause"
      | "resume"
      | "export-partial"
      | "details",
  ];
}>();
const element = ref<HTMLElement | null>(null);
defineExpose({ element });

const finished = computed(() => props.card.status === "done");
const isArchive = computed(() => isArchiveCard(props.card));
const canRetry = computed(() => props.card.status === "failed" || props.card.status === "cancelled");
const canResume = computed(() => canResumeProgress(props.card.status, props.card.taskProgress));
const canExportPartial = computed(() =>
  canExportPartialProgress(props.card.status, props.card.taskProgress),
);
const canViewDetails = computed(() =>
  hasTaskErrorDetails(props.card.status, props.card.taskProgress, props.card.progress),
);
const needsPasscodeReentry = computed(() => {
  const code = props.card.progress?.errorCode || props.card.taskProgress?.errorCode;
  return (
    !finished.value &&
    (props.card.siteId === "quark" || props.card.siteId === "baidu" || props.card.siteId === "xunlei") &&
    (code === "passcode_required" || code === "passcode_invalid")
  );
});
const hasSource = computed(() => viewableSource(props.card.sourceUrl));
const fileUnavailable = computed(() => props.card.fileState === "missing" || props.card.fileState === "unavailable");

function position() {
  const menu = element.value;
  const anchor = props.anchor?.getBoundingClientRect();
  if (!menu || !anchor) return;
  const { clientWidth, clientHeight } = document.documentElement;
  const margin = 8;
  const gap = 5;
  const { offsetWidth, offsetHeight } = menu;
  const below = anchor.bottom + gap;
  const above = anchor.top - gap - offsetHeight;
  const top = below + offsetHeight > clientHeight - margin && above >= margin ? above : below;
  menu.style.left = Math.max(margin, Math.min(anchor.right - offsetWidth, clientWidth - offsetWidth - margin)) + "px";
  menu.style.top = Math.max(margin, Math.min(top, clientHeight - offsetHeight - margin)) + "px";
}

onMounted(() => {
  // 使用浏览器顶层避开列表和抽屉的裁切，菜单节点仍在宿主内部。
  element.value?.showPopover();
  position();
  window.addEventListener("resize", position);
});
onUnmounted(() => window.removeEventListener("resize", position));
watch(() => [props.anchor, props.card.status, props.card.retry, hasSource.value], position, { flush: "post" });
</script>

<template>
  <div ref="element" popover="manual" class="download-action-menu themed-scrollbar"
    role="group" aria-label="资源操作" @click.stop @contextmenu.prevent.stop>
    <template v-if="finished">
      <template v-if="isArchive">
        <button type="button" :disabled="fileUnavailable" @click="emit('action', 'archive-view')">
          <FileArchive :size="16" aria-hidden="true" /> 查看压缩包
        </button>
        <button type="button" :disabled="fileUnavailable" @click="emit('action', 'archive-extract')">
          <PackageOpen :size="16" aria-hidden="true" /> 解压
        </button>
        <button type="button" :disabled="fileUnavailable" @click="emit('action', 'archive-extract-to')">
          <FolderInput :size="16" aria-hidden="true" /> 解压到指定目录
        </button>
        <button type="button" :disabled="fileUnavailable" title="使用系统默认程序打开" @click="emit('action', 'file')">
          <File :size="16" aria-hidden="true" /> 使用外部程序打开
        </button>
        <button type="button" @click="emit('action', 'folder')">
          <FolderOpen :size="16" aria-hidden="true" /> 打开所在文件夹
        </button>
      </template>
      <template v-else>
        <button type="button" :disabled="fileUnavailable" title="使用系统默认程序打开" @click="emit('action', 'file')">
          <File :size="16" aria-hidden="true" /> 打开文件
        </button>
        <button type="button" @click="emit('action', 'folder')">
          <FolderOpen :size="16" aria-hidden="true" /> 打开目录
        </button>
      </template>
      <button v-if="card.cleanupWarning" type="button" :disabled="busy" @click="emit('action', 'retry-cleanup')">
        <RotateCcw :size="16" aria-hidden="true" /> 重试清理临时副本
      </button>
      <template v-if="hasSource">
        <button type="button" @click="emit('action', 'source')">
          <ExternalLink :size="16" aria-hidden="true" /> 打开原网页
        </button>
        <button type="button" @click="emit('action', 'copy')">
          <Link :size="16" aria-hidden="true" /> 复制原链接
        </button>
      </template>
    </template>
    <button v-if="needsPasscodeReentry" type="button" :disabled="busy" @click="emit('action', 'reenter-passcode')">
      <KeyRound :size="16" aria-hidden="true" /> 重新输入提取码
    </button>
    <button v-if="canExportPartial" type="button" :disabled="busy" @click="emit('action', 'export-partial')">
      <BookDown :size="16" aria-hidden="true" /> 导出已获取章节
    </button>
    <button v-if="canViewDetails" type="button" @click="emit('action', 'details')">
      <Info :size="16" aria-hidden="true" /> 查看详情
    </button>
    <button v-if="canRetry && (card.retry || card.restoredTask)" type="button" :disabled="busy" @click="emit('action', 'retry')">
      <RotateCcw :size="16" aria-hidden="true" /> 重试
    </button>
    <button v-if="finished || canRetry" type="button" class="danger" @click="emit('action', 'recycle')">
      <Trash2 :size="16" aria-hidden="true" /> 删除
    </button>
    <button v-if="['queued', 'running'].includes(card.status)" type="button" :disabled="busy" @click="emit('action', 'pause')">
      <Pause :size="16" aria-hidden="true" /> 暂停下载
    </button>
    <button v-if="canResume" type="button" :disabled="busy" @click="emit('action', 'resume')">
      <Play :size="16" aria-hidden="true" /> 继续下载
    </button>
    <button v-if="!finished && !canRetry" type="button" :disabled="busy || card.status === 'cancelling'" @click="emit('action', 'cancel')">
      <CircleStop :size="16" aria-hidden="true" /> 取消下载
    </button>
  </div>
</template>

<style scoped>
.download-action-menu {
  position: fixed;
  inset: auto;
  box-sizing: border-box;
  min-width: 164px;
  max-height: calc(100dvh - 16px);
  margin: 0;
  padding: 4px;
  overflow: auto;
  overscroll-behavior: contain;
  color: var(--text-main);
  background: var(--card-bg);
  border: 1px solid var(--border);
  border-radius: 10px;
  box-shadow: 0 8px 24px var(--shadow-color);
}
.download-action-menu:popover-open {
  display: grid;
}
.download-action-menu button {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 34px;
  padding: 6px 9px;
  border: 0;
  border-radius: 6px;
  color: inherit;
  background: transparent;
  text-align: start;
  white-space: nowrap;
  font: inherit;
  font-size: 13px;
  cursor: pointer;
}
.download-action-menu svg {
  flex: none;
}
.download-action-menu button:hover:not(:disabled) {
  background: var(--hover-bg);
}
.download-action-menu button:focus-visible {
  outline: 2px solid var(--focus-ring);
  outline-offset: -2px;
}
.download-action-menu button:disabled {
  opacity: .42;
  cursor: default;
}
.download-action-menu .danger {
  color: var(--danger);
}
</style>
