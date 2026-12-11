<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from "vue";
import {
  BookDown,
  CircleStop,
  Ellipsis,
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
import { useElasticPopupMotion } from "../common/useElasticPopupMotion";
import { isArchiveCard } from "../../utils/archive";
import {
  canExportPartialProgress,
  canResumeProgress,
  hasTaskErrorDetails,
} from "../../utils/downloadStatus";
import { viewableSource } from "../../utils/url";
import { usePlatformCapabilities } from "../../composables/usePlatformCapabilities";

const capabilities = usePlatformCapabilities();
const props = withDefaults(
  defineProps<{
    card: GalleryCard;
    anchor: HTMLElement | null;
    busy?: boolean;
    /** 配合 animated 启用弹性生长/收回动效（默认 true 保持原即时挂载行为完全兼容） */
    open?: boolean;
    animated?: boolean;
    /** 触发按钮视觉形态：card=首页暗底小按钮，row=我的下载页列表行按钮 */
    anchorVariant?: "card" | "row";
  }>(),
  {
    open: true,
    animated: false,
    anchorVariant: "card",
  },
);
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
  afterClose: [];
}>();
const element = ref<HTMLElement | null>(null);
const contentRef = ref<HTMLElement | null>(null);
defineExpose({ element });

const finished = computed(() => props.card.status === "done");
const isArchive = computed(() => isArchiveCard(props.card));
const canRetry = computed(
  () => props.card.status === "failed" || props.card.status === "cancelled",
);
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
    (props.card.siteId === "quark" ||
      props.card.siteId === "baidu" ||
      props.card.siteId === "xunlei") &&
    (code === "passcode_required" || code === "passcode_invalid")
  );
});
const hasSource = computed(() => viewableSource(props.card.sourceUrl));
const fileUnavailable = computed(
  () => props.card.fileState === "missing" || props.card.fileState === "unavailable",
);

function position() {
  const menu = element.value;
  const anchor = props.anchor?.getBoundingClientRect();
  if (!menu || !anchor) return;
  const { clientWidth, clientHeight } = document.documentElement;
  const margin = 8;
  const { offsetWidth, offsetHeight } = menu;
  if (props.animated) {
    // 按钮自身变形成菜单：取消按钮与面板间隙，向下展开锁定按钮右上角，向上翻转锁定按钮右下角
    const below = anchor.top;
    const above = anchor.bottom - offsetHeight;
    const top = below + offsetHeight > clientHeight - margin && above >= margin ? above : below;
    menu.style.left =
      Math.max(margin, Math.min(anchor.right - offsetWidth, clientWidth - offsetWidth - margin)) +
      "px";
    menu.style.top = Math.max(margin, Math.min(top, clientHeight - offsetHeight - margin)) + "px";
    motion.syncGeometry();
    return;
  }
  const gap = 5;
  const below = anchor.bottom + gap;
  const above = anchor.top - gap - offsetHeight;
  const top = below + offsetHeight > clientHeight - margin && above >= margin ? above : below;
  menu.style.left =
    Math.max(margin, Math.min(anchor.right - offsetWidth, clientWidth - offsetWidth - margin)) +
    "px";
  menu.style.top = Math.max(margin, Math.min(top, clientHeight - offsetHeight - margin)) + "px";
}

const motion = useElasticPopupMotion({
  measureAnchor: () => {
    const r = props.anchor?.getBoundingClientRect();
    return r ? { left: r.left, top: r.top, width: r.width, height: r.height } : null;
  },
  measureMenu: () => {
    const r = element.value?.getBoundingClientRect();
    return r ? { left: r.left, top: r.top, width: r.width, height: r.height } : null;
  },
  onClosed: () => {
    try {
      if (element.value?.matches(":popover-open")) {
        element.value.hidePopover();
      }
    } catch {
      // 忽略已卸载节点的 hidePopover
    }
    emit("afterClose");
  },
});

const surfaceStyle = computed(() => {
  if (!props.animated) return undefined;
  const s = motion.snapshot.value;
  return {
    transform: `translate3d(${s.shellLeft.toFixed(2)}px, ${s.shellTop.toFixed(2)}px, 0)`,
    width: `${s.shellWidth.toFixed(2)}px`,
    height: `${s.shellHeight.toFixed(2)}px`,
    borderRadius: `${s.shellRadius.toFixed(2)}px`,
    "--menu-shadow-alpha": s.shadowOpacity.toFixed(3),
  };
});

const surfaceCardStyle = computed(() => {
  if (!props.animated) return undefined;
  return {
    opacity: motion.snapshot.value.menuCardOpacity.toFixed(3),
  };
});

const surfaceAnchorStyle = computed(() => {
  if (!props.animated) return undefined;
  return {
    opacity: motion.snapshot.value.anchorFaceOpacity.toFixed(3),
  };
});

const surfaceDotsStyle = computed(() => {
  if (!props.animated) return undefined;
  const s = motion.snapshot.value;
  return {
    transform: `translate3d(${s.anchorDotsLeft.toFixed(2)}px, ${s.anchorDotsTop.toFixed(2)}px, 0)`,
    width: `${s.anchorDotsWidth.toFixed(2)}px`,
    height: `${s.anchorDotsHeight.toFixed(2)}px`,
    opacity: s.anchorDotsOpacity.toFixed(3),
    filter: s.anchorDotsBlur > 0.1 ? `blur(${s.anchorDotsBlur.toFixed(2)}px)` : "none",
  };
});

const contentStyle = computed(() => {
  if (!props.animated) return undefined;
  const s = motion.snapshot.value;
  return {
    clipPath: s.contentClipPath,
    opacity: s.contentOpacity.toFixed(3),
  };
});

function onMenuKeydown(event: KeyboardEvent) {
  if (!props.open) return;
  if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key)) return;
  const container = contentRef.value ?? element.value;
  if (!container) return;
  // 仅当焦点位于触发按钮或当前菜单内时接管方向键导航
  const active = document.activeElement;
  const inScope =
    active === document.body ||
    (active instanceof Node && (container.contains(active) || !!props.anchor?.contains(active)));
  if (!inScope) return;
  const buttons = Array.from(
    container.querySelectorAll<HTMLButtonElement>("button:not(:disabled)"),
  );
  if (!buttons.length) return;
  const current = active instanceof HTMLButtonElement ? buttons.indexOf(active) : -1;
  let next = -1;
  if (event.key === "ArrowDown") next = current < 0 ? 0 : (current + 1) % buttons.length;
  else if (event.key === "ArrowUp") next = current <= 0 ? buttons.length - 1 : current - 1;
  else if (event.key === "Home") next = 0;
  else if (event.key === "End") next = buttons.length - 1;
  if (next >= 0) {
    event.preventDefault();
    buttons[next]?.focus();
  }
}

onMounted(() => {
  // 使用浏览器顶层避开列表和抽屉的裁切，菜单节点仍在宿主内部。
  element.value?.showPopover();
  position();
  if (props.animated) {
    motion.setOpen(props.open);
  }
  window.addEventListener("resize", position);
  document.addEventListener("keydown", onMenuKeydown);
});
onUnmounted(() => {
  motion.stop();
  window.removeEventListener("resize", position);
  document.removeEventListener("keydown", onMenuKeydown);
});
watch(
  () => props.open,
  async (nextOpen) => {
    if (!props.animated) return;
    if (nextOpen) {
      await nextTick();
      if (element.value && !element.value.matches(":popover-open")) {
        element.value.showPopover();
      }
      position();
    }
    motion.setOpen(nextOpen);
  },
);
watch(() => [props.anchor, props.card.status, props.card.retry, hasSource.value], position, {
  flush: "post",
});
</script>

<template>
  <div
    ref="element"
    popover="manual"
    class="download-action-menu"
    :class="{
      'themed-scrollbar': !animated,
      'download-action-menu--animated': animated,
      'download-action-menu--closing': animated && !open,
    }"
    :role="!animated || open ? 'group' : 'presentation'"
    :aria-label="!animated || open ? '资源操作' : undefined"
    :aria-hidden="animated && !open ? 'true' : undefined"
    :data-menu-phase="animated ? motion.snapshot.value.phase : 'open'"
    :data-menu-progress="animated ? motion.snapshot.value.progress.toFixed(3) : '1.000'"
    :data-menu-raf="animated ? motion.snapshot.value.rafCount : 0"
    @click.stop
    @contextmenu.prevent.stop
  >
    <div v-if="animated" class="menu-surface" :style="surfaceStyle" aria-hidden="true">
      <div class="menu-surface__card" :style="surfaceCardStyle" />
      <div
        v-show="motion.snapshot.value.anchorFaceOpacity > 0.004"
        class="menu-surface__anchor"
        :class="`menu-surface__anchor--${anchorVariant}`"
        :style="surfaceAnchorStyle"
      />
      <span
        v-show="motion.snapshot.value.anchorDotsOpacity > 0.004"
        class="menu-surface__dots"
        :class="`menu-surface__dots--${anchorVariant}`"
        :style="surfaceDotsStyle"
      >
        <Ellipsis :size="anchorVariant === 'row' ? 18 : 16" />
      </span>
    </div>
    <div
      ref="contentRef"
      class="menu-items"
      :class="{
        'menu-items--animated': animated,
        'menu-items--settled': animated && !motion.snapshot.value.animating,
        'themed-scrollbar': animated,
      }"
      :style="contentStyle"
    >
      <template v-if="finished">
        <template v-if="isArchive">
          <button type="button" :disabled="fileUnavailable" @click="emit('action', 'archive-view')">
            <FileArchive :size="16" aria-hidden="true" /> 查看压缩包
          </button>
          <button
            type="button"
            :disabled="fileUnavailable"
            @click="emit('action', 'archive-extract')"
          >
            <PackageOpen :size="16" aria-hidden="true" /> 解压
          </button>
          <button
            v-if="capabilities.externalFiles"
            type="button"
            :disabled="fileUnavailable"
            @click="emit('action', 'archive-extract-to')"
          >
            <FolderInput :size="16" aria-hidden="true" /> 解压到指定目录
          </button>
          <button
            v-if="capabilities.externalFiles"
            type="button"
            :disabled="fileUnavailable"
            title="使用系统默认程序打开"
            @click="emit('action', 'file')"
          >
            <File :size="16" aria-hidden="true" /> 使用外部程序打开
          </button>
          <button v-if="capabilities.externalFiles" type="button" @click="emit('action', 'folder')">
            <FolderOpen :size="16" aria-hidden="true" /> 打开所在文件夹
          </button>
        </template>
        <template v-else-if="capabilities.externalFiles">
          <button
            type="button"
            :disabled="fileUnavailable"
            title="使用系统默认程序打开"
            @click="emit('action', 'file')"
          >
            <File :size="16" aria-hidden="true" /> 打开文件
          </button>
          <button type="button" @click="emit('action', 'folder')">
            <FolderOpen :size="16" aria-hidden="true" /> 打开目录
          </button>
        </template>
        <button
          v-if="card.cleanupWarning"
          type="button"
          :disabled="busy"
          @click="emit('action', 'retry-cleanup')"
        >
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
      <button
        v-if="needsPasscodeReentry"
        type="button"
        :disabled="busy"
        @click="emit('action', 'reenter-passcode')"
      >
        <KeyRound :size="16" aria-hidden="true" /> 重新输入提取码
      </button>
      <button
        v-if="canExportPartial"
        type="button"
        :disabled="busy"
        @click="emit('action', 'export-partial')"
      >
        <BookDown :size="16" aria-hidden="true" /> 导出已获取章节
      </button>
      <button v-if="canViewDetails" type="button" @click="emit('action', 'details')">
        <Info :size="16" aria-hidden="true" /> 查看详情
      </button>
      <button
        v-if="canRetry && (card.retry || card.restoredTask)"
        type="button"
        :disabled="busy"
        @click="emit('action', 'retry')"
      >
        <RotateCcw :size="16" aria-hidden="true" /> 重试
      </button>
      <button
        v-if="finished || canRetry"
        type="button"
        class="danger"
        @click="emit('action', 'recycle')"
      >
        <Trash2 :size="16" aria-hidden="true" /> {{ capabilities.recycleFiles ? "删除" : "移除记录" }}
      </button>
      <button
        v-if="['queued', 'running'].includes(card.status)"
        type="button"
        :disabled="busy"
        @click="emit('action', 'pause')"
      >
        <Pause :size="16" aria-hidden="true" /> 暂停下载
      </button>
      <button v-if="canResume" type="button" :disabled="busy" @click="emit('action', 'resume')">
        <Play :size="16" aria-hidden="true" /> 继续下载
      </button>
      <button
        v-if="!finished && !canRetry"
        type="button"
        :disabled="busy || card.status === 'cancelling'"
        @click="emit('action', 'cancel')"
      >
        <CircleStop :size="16" aria-hidden="true" /> 取消下载
      </button>
    </div>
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
.download-action-menu--animated {
  padding: 0;
  overflow: visible;
  background: transparent;
  border: 0;
  border-radius: 0;
  box-shadow: none;
}
.download-action-menu--closing {
  pointer-events: none;
}
.menu-surface {
  position: absolute;
  top: 0;
  left: 0;
  z-index: 0;
  box-sizing: border-box;
  pointer-events: none;
  will-change: transform, width, height, border-radius;
}
.menu-surface::before {
  content: "";
  position: absolute;
  inset: 0;
  border-radius: inherit;
  box-shadow: 0 8px 24px var(--shadow-color);
  opacity: var(--menu-shadow-alpha, 1);
  pointer-events: none;
}
.menu-surface__card,
.menu-surface__anchor {
  position: absolute;
  inset: 0;
  box-sizing: border-box;
  border-radius: inherit;
  pointer-events: none;
}
.menu-surface__card {
  background: var(--card-bg);
  border: 1px solid var(--border);
}
.menu-surface__anchor--card {
  background: #202427aa;
}
.menu-surface__anchor--row {
  background: var(--border);
}
.menu-surface__dots {
  position: absolute;
  top: 0;
  left: 0;
  display: grid;
  place-items: center;
  pointer-events: none;
  will-change: transform, opacity, filter;
}
.menu-surface__dots--card {
  color: #ffffff;
}
.menu-surface__dots--row {
  color: var(--text-main);
}
.menu-items {
  display: contents;
}
.menu-items--animated {
  position: relative;
  z-index: 1;
  display: grid;
  box-sizing: border-box;
  max-height: calc(100dvh - 16px);
  padding: 4px;
  overflow: hidden;
  overscroll-behavior: contain;
  will-change: clip-path, opacity;
}
.menu-items--settled {
  overflow: auto;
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
  opacity: 0.42;
  cursor: default;
}
.download-action-menu .danger {
  color: var(--danger);
}
</style>
