<script setup lang="ts">
import { ref, watch, computed } from "vue";
import { formatFileSize, formatDuration, resolveSourceBrand } from "../../utils/fileMetadata";
import { isArchiveCard, archiveCardFormatText } from "../../utils/archive";
import {
  formatDownloadErrorSummary,
  pauseReasonLabel,
  progressText,
  stageLabel,
  taskTransferText,
} from "../../utils/downloadStatus";
import { isSelectableCard } from "../../composables/useGallerySelection";
import { useActionMenu } from "../../composables/useActionMenu";
import { useGalleryThumbnail } from "../../composables/useGalleryThumbnail";
import { Image, File, FileArchive, FileText, Play, Music, Ellipsis, Check } from "@lucide/vue";
import { downloadAPI } from "../../api/download";
import type { GalleryCard } from "../../composables/useDownloads";
import BrandIcon from "../icons/BrandIcon.vue";
import DownloadActionMenu from "./DownloadActionMenu.vue";
import DownloadProgressOverlay from "./DownloadProgressOverlay.vue";

const props = defineProps<{
  card: GalleryCard;
  busy: boolean;
  isSelectionMode?: boolean;
  isSelected?: boolean;
  highlighted?: boolean;
}>();

const emit = defineEmits<{
  action: [card: GalleryCard, action: string];
  toggleSelect: [];
}>();

const rowRef = ref<HTMLElement | null>(null);
const moreBtnRef = ref<HTMLElement | null>(null);
const menuPanel = ref<InstanceType<typeof DownloadActionMenu> | null>(null);

const { isOpen: menu, close: closeMenu, toggle: toggleMenu } = useActionMenu({
  menuRef: computed(() => menuPanel.value?.element ?? null),
  triggerRef: moreBtnRef,
  contextRootRef: rowRef,
});

const menuOpen = computed(() => menu.value && !props.isSelectionMode);
const menuMounted = ref(false);
watch(
  menuOpen,
  (openNow) => {
    if (openNow) {
      menuMounted.value = true;
    }
  },
  { immediate: true },
);
const onMenuAfterClose = () => {
  if (!menuOpen.value) {
    menuMounted.value = false;
  }
};

watch(
  () => props.isSelectionMode,
  (selecting) => {
    if (selecting) closeMenu();
  },
);
const { coverSource, imageFailed } = useGalleryThumbnail(() => props.card, rowRef);
const isBookSite = (siteId?: string) =>
  siteId === "booksource" || siteId === "fanqie" || siteId === "jjwxc" || siteId === "qidian" || siteId === "qqreader";

const pick = (action: string) => {
  closeMenu();
  emit("action", props.card, action);
};

const isArchive = computed(() => isArchiveCard(props.card));

const handleItemClick = () => {
  if (props.isSelectionMode) {
    // 活动任务不参与移除选择。
    if (selectable.value) emit("toggleSelect");
  } else if (props.card.status === "done") {
    pick(props.card.kind === "file" ? (isArchive.value ? "archive-view" : "file") : "view");
  }
};

const fileTypeIcon = computed(() => {
  if (isArchive.value) return FileArchive;
  const ext = (props.card.format || props.card.finalPath?.split(".").pop() || "").toLowerCase();
  if (["pdf", "doc", "docx", "txt", "md", "epub"].includes(ext)) return FileText;
  return File;
});

const selectable = computed(() => isSelectableCard(props.card));

const displayTitle = computed(() => {
  if (props.card.finalPath) {
    const parts = props.card.finalPath.split(/[/\\]/);
    return parts[parts.length - 1];
  }
  return props.card.title || "未知文件";
});

const recoveredDuration = ref<number>();
let attemptedId = "";
const recoverDuration = async () => {
  const { id, status, kind, durationSeconds } = props.card;
  if (status !== "done" || (kind !== "video" && kind !== "audio") || durationSeconds || attemptedId === id) return;
  attemptedId = id;
  recoveredDuration.value = undefined;
  try {
    const seconds = await downloadAPI.duration(id);
    if (props.card.id === id) recoveredDuration.value = seconds;
  } catch {
    /* 旧记录缺少时长时继续展示可用数据。 */
  }
};
const sourceBrand = computed(() => resolveSourceBrand(props.card));

const metadata = computed(() => {
  const size = props.card.fileSize;
  const sizeText = size ? formatFileSize(size) : "";
  const duration =
    props.card.kind !== "image"
      ? formatDuration(props.card.durationSeconds || recoveredDuration.value)
      : "";
  const formatBadge =
    props.card.format === "epub"
      ? "EPUB"
      : isArchive.value
        ? archiveCardFormatText(props.card)
        : props.card.kind === "file" && props.card.format
          ? props.card.format.toUpperCase()
          : "";
  return [sourceBrand.value?.name, formatBadge, sizeText, duration].filter(Boolean).join(" · ");
});

const joinBrandMeta = (text: string) =>
  [sourceBrand.value?.name, text].filter(Boolean).join(" · ");

const failedMetaText = computed(() =>
  joinBrandMeta(formatDownloadErrorSummary(props.card.progress ?? props.card.taskProgress)),
);

const pausedOrPendingMetaText = computed(() => {
  const tp = props.card.taskProgress;
  if (props.card.status === "paused") {
    const reasonText = pauseReasonLabel(tp?.pauseReason);
    if (tp?.archiveTotal) {
      const unit = isBookSite(props.card.siteId) ? "章" : "篇";
      return joinBrandMeta(`${reasonText} · 已获取 ${tp.archiveReady} / ${tp.archiveTotal} ${unit}`);
    }
    return joinBrandMeta(reasonText);
  }
  const base = joinBrandMeta(stageLabel(props.card.status));
  if (tp?.archiveTotal) {
    return `${base} · ${taskTransferText(tp, isBookSite(props.card.siteId))}`;
  }
  return base;
});
</script>

<template>
  <div
    ref="rowRef"
    :data-record-id="card.id"
    :tabindex="card.status === 'done' && !isSelectionMode ? -1 : undefined"
    @mouseenter="recoverDuration"
    @focusin="recoverDuration"
    class="list-item"
    @click="handleItemClick"
    :class="{ selectable: isSelectionMode, selected: isSelected, highlighted: highlighted }"
    @contextmenu.prevent="!isSelectionMode && toggleMenu()"
    @keydown.esc="closeMenu"
  >
    <div
      v-if="isSelectionMode"
      class="checkbox"
      :class="{ selected: isSelected, disabled: !selectable }"
    >
      <Check v-if="isSelected" :size="14" color="#fff" strokeWidth="3" />
    </div>

    <div class="thumbnail-wrapper">
      <div class="cover">
        <img
          v-if="!imageFailed && coverSource"
          :src="coverSource"
          alt=""
          @error="imageFailed = true"
        />
        <FileText v-else-if="card.kind === 'document' && card.status === 'done'" class="placeholder" aria-hidden="true" />
        <Music v-else-if="card.kind === 'audio' && card.status === 'done'" class="placeholder" aria-hidden="true" />
        <component :is="fileTypeIcon" v-else-if="card.kind === 'file' && card.status === 'done'" class="placeholder" aria-hidden="true" />
        <Image v-else-if="card.status === 'done'" class="placeholder" aria-hidden="true" />
        <Music
          v-if="card.kind === 'audio' && card.status === 'done' && !imageFailed && coverSource"
          class="play play--music"
          aria-hidden="true"
        />
        <Play
          v-if="card.kind === 'video' && card.status === 'done'"
          class="play"
          aria-hidden="true"
        />
        <Transition name="fade">
          <DownloadProgressOverlay :card="card" :hasCover="!imageFailed && !!coverSource" compact />
        </Transition>
      </div>
    </div>

    <div class="info">
      <div class="title" :title="displayTitle">{{ displayTitle }}</div>
      <div class="meta">
        <BrandIcon
          v-if="sourceBrand"
          :name="sourceBrand.id"
          :size="17"
          variant="color"
          class="meta-brand-icon"
        />
        <span class="meta-text" v-if="card.status === 'running' && (card.progress || card.taskProgress)">
          <template v-if="sourceBrand">{{ sourceBrand.name }}{{ card.animated ? " · GIF 动图" : "" }} · </template>
          <span>{{ card.taskProgress?.archiveTotal ? "获取作品" : progressText(card.progress) || "下载中" }}</span>
          <span v-if="taskTransferText(card.taskProgress, isBookSite(card.siteId))"> · {{ taskTransferText(card.taskProgress, isBookSite(card.siteId)) }}</span>
        </span>
        <span class="meta-text" v-else-if="card.status === 'failed'">{{ failedMetaText }}</span>
        <span class="meta-text" v-else-if="card.status === 'cancelled'">{{ joinBrandMeta("已取消") }}</span>
        <span class="meta-text" v-else-if="['queued', 'cancelling', 'processing', 'paused', 'pausing'].includes(card.status)">
          {{ pausedOrPendingMetaText }}
        </span>
        <span class="meta-text" v-else>
          {{
            card.fileState === "missing"
              ? joinBrandMeta("文件不存在")
              : card.fileState === "unavailable"
                ? joinBrandMeta("文件不可用")
                : card.cleanupWarning
                  ? [metadata, card.cleanupWarning].filter(Boolean).join(" · ")
                  : metadata
          }}
        </span>
      </div>
    </div>

    <div v-if="!isSelectionMode">
      <button
        ref="moreBtnRef"
        class="more-btn"
        :class="{ 'more-btn--taken': menuMounted }"
        aria-label="操作"
        :aria-expanded="menu"
        @click.stop="toggleMenu"
      >
        <Ellipsis :size="18" />
      </button>
      <DownloadActionMenu
        v-if="menuMounted"
        ref="menuPanel"
        :card="card"
        :anchor="moreBtnRef"
        :busy="busy"
        :open="menuOpen"
        animated
        anchor-variant="row"
        @action="pick"
        @afterClose="onMenuAfterClose"
      />
    </div>
  </div>
</template>

<style scoped>
.file-warning { position:absolute; bottom:5px; z-index:3; color:white; background:#202427bb; padding:3px 6px; border-radius:5px; font-size:12px; }
.list-item {
  display: flex;
  align-items: center;
  gap: 16px;
  padding: 12px 16px;
  border-bottom: 1px solid var(--border);
  position: relative;
  background: var(--card-bg);
  transition: background 0.2s;
}
.list-item:hover {
  background: var(--hover-bg);
}
.list-item.selectable {
  cursor: pointer;
}
.list-item.selected {
  background: var(--selection-soft);
}
.list-item.highlighted {
  background: var(--selection-soft);
  box-shadow: inset 3px 0 0 var(--primary);
}

.checkbox {
  width: 20px;
  height: 20px;
  border-radius: 50%;
  border: 2px solid var(--border);
  display: flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}
.checkbox.selected {
  background: var(--primary);
  border-color: var(--primary);
}
.checkbox.disabled {
  opacity: 0.4;
  cursor: not-allowed;
}

.thumbnail-wrapper {
  width: 120px;
  flex-shrink: 0;
}
.cover {
  width: 100%;
  aspect-ratio: 16/9;
  position: relative;
  border-radius: 8px;
  overflow: hidden;
  background: var(--input-bg);
  display: grid;
  place-items: center;
}
.cover > img {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  object-fit: cover;
}
.placeholder {
  width: 24px;
  height: 24px;
  color: var(--text-sub);
}
.play {
  position: absolute;
  top: 50%;
  left: 50%;
  transform: translate(-50%, -50%);
  width: 32px;
  height: 32px;
  padding: 8px;
  border-radius: 50%;
  background: rgba(19, 21, 26, 0.5);
  color: #fff;
  fill: #fff;
}
.play--music {
  fill: none;
}
.cover :deep(.shade) {
  z-index: 2;
}

.info {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.title {
  font-size: 14px;
  color: var(--text-main);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.meta {
  display: flex;
  align-items: center;
  gap: 5px;
  font-size: 13px;
  line-height: 1.4;
  color: var(--text-sub);
  min-width: 0;
}
.meta-brand-icon {
  flex-shrink: 0;
}
.meta-text {
  min-width: 0;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.more-btn {
  background: transparent;
  border: 0;
  color: var(--text-sub);
  padding: 8px;
  cursor: pointer;
  border-radius: 6px;
}
.more-btn:hover,
.more-btn[aria-expanded="true"] {
  background: var(--border);
  color: var(--text-main);
}
/* 菜单接管单一视觉主体期间隐藏原按钮外观，保留 DOM 尺寸与焦点锚点 */
.more-btn.more-btn--taken {
  opacity: 0;
  transition: none;
}

.fade-leave-active {
  transition: opacity 0.2s ease;
}
.fade-leave-to {
  opacity: 0;
}
</style>
