<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { Image, Play, Music, Ellipsis, File, FileArchive, FileText } from "@lucide/vue";
import type { GalleryCard } from "../../composables/useDownloads";
import { useActionMenu } from "../../composables/useActionMenu";
import { useGalleryThumbnail } from "../../composables/useGalleryThumbnail";
import { resolveSourceBrand } from "../../utils/fileMetadata";
import { isArchiveCard, archiveCardFormatText } from "../../utils/archive";
import { formatDownloadErrorSummary } from "../../utils/downloadStatus";
import BrandIcon from "../icons/BrandIcon.vue";
import { isImageBrand } from "../../assets/brands";
import DownloadActionMenu from "./DownloadActionMenu.vue";
import DownloadProgressOverlay from "./DownloadProgressOverlay.vue";

const props = defineProps<{
  card: GalleryCard;
  busy: boolean;
  hideMore?: boolean;
  selecting?: boolean;
  /** 仅首页下载卡片启用弹性生长/收回菜单动效 */
  elasticMenu?: boolean;
}>();
const emit = defineEmits<{ action: [card: GalleryCard, action: string] }>();
const sourceBrand = computed(() => resolveSourceBrand(props.card));
const rootRef = ref<HTMLElement | null>(null);
const coverRef = ref<HTMLElement | null>(null);
const moreBtnRef = ref<HTMLElement | null>(null);
const menuPanel = ref<InstanceType<typeof DownloadActionMenu> | null>(null);
const coverTriggerRef = computed(() => (props.card.status === "done" ? null : coverRef.value));

const {
  isOpen: menu,
  close: closeMenu,
  toggle: toggleMenu,
} = useActionMenu({
  menuRef: computed(() => menuPanel.value?.element ?? null),
  triggerRef: moreBtnRef,
  extraTriggerRef: coverTriggerRef,
  contextRootRef: rootRef,
});
const { coverSource, imageFailed } = useGalleryThumbnail(() => props.card, rootRef);
const hasCover = computed(() => !!coverSource.value && !imageFailed.value);
const isArchive = computed(() => isArchiveCard(props.card));
const fileTypeIcon = computed(() => {
  if (isArchive.value) return FileArchive;
  const ext = (props.card.format || props.card.finalPath?.split(".").pop() || "").toLowerCase();
  if (["pdf", "doc", "docx", "txt", "md", "epub"].includes(ext)) return FileText;
  return File;
});
const primaryDoneAction = computed(() => {
  if (props.card.kind !== "file") return "view";
  return isArchive.value ? "archive-view" : "file";
});
const coverTooltip = computed(() => {
  const p = props.card.taskProgress ?? props.card.progress;
  if (props.card.status !== "done" && (p?.errorCode || p?.message)) {
    return `${props.card.title || "下载资源"} — ${formatDownloadErrorSummary(p)}`;
  }
  return props.card.title || "下载资源";
});
const menuOpen = computed(() => menu.value && !props.selecting);
// 启用弹性菜单时，在收回动画完成前保持节点挂载，并隐藏原按钮视觉表现，确保全程仅有一个连续主体
const menuMounted = ref(false);
const moreRestoring = ref(false);
watch(
  menuOpen,
  (openNow) => {
    if (openNow) {
      moreRestoring.value = false;
      menuMounted.value = true;
    } else if (!props.elasticMenu) {
      menuMounted.value = false;
    }
  },
  { immediate: true },
);
const onMenuAfterClose = () => {
  if (!menuOpen.value) {
    // 先将还原后的按钮无缝接管 1 帧，再在鼠标已离开卡片时由 CSS 柔和淡出
    moreRestoring.value = true;
    menuMounted.value = false;
    requestAnimationFrame(() => {
      moreRestoring.value = false;
    });
  }
};
const moreTaken = computed(() => !!props.elasticMenu && menuMounted.value);

watch(
  () => props.selecting,
  (selecting) => {
    if (selecting) closeMenu();
  },
);

const pick = (action: string) => {
  closeMenu();
  emit("action", props.card, action);
};
</script>

<template>
  <article
    ref="rootRef"
    class="tile"
    :data-download-card-id="card.id"
    @contextmenu.prevent="!selecting && toggleMenu()"
    @keydown.esc="closeMenu"
  >
    <button
      ref="coverRef"
      class="cover"
      :title="coverTooltip"
      :aria-label="card.title || '下载资源'"
      @click="!selecting && (card.status === 'done' ? pick(primaryDoneAction) : toggleMenu())"
    >
      <img v-if="hasCover" :src="coverSource" alt="" @error="imageFailed = true" />
      <span
        v-if="card.kind === 'document' && (card.status === 'done' || hasCover)"
        class="article-caption"
        :class="{ 'article-caption--image': hasCover }"
        aria-hidden="true"
      >
        <span class="article-title">{{ card.title }}</span>
        <span v-if="card.format && (!hasCover || card.format === 'epub')" class="article-format">
          {{ card.format.toUpperCase() }}
        </span>
      </span>
      <span
        v-else-if="
          (card.kind === 'file' || card.kind === 'audio') && card.status === 'done' && !hasCover
        "
        class="file-tile-face"
        aria-hidden="true"
      >
        <Music v-if="card.kind === 'audio'" :size="30" class="file-tile-icon" />
        <component v-else :is="fileTypeIcon" :size="30" class="file-tile-icon" />
        <span class="article-title">{{ card.title }}</span>
        <span v-if="card.format || isArchive" class="article-format">
          {{ isArchive ? archiveCardFormatText(card) : (card.format || "").toUpperCase() }}
        </span>
      </span>
      <Image
        v-else-if="
          card.kind !== 'document' && card.kind !== 'file' && card.kind !== 'audio' && !hasCover
        "
        class="placeholder"
        aria-hidden="true"
      />
      <span
        v-if="sourceBrand && !selecting"
        class="source-badge"
        :class="{ 'source-badge--image': isImageBrand(sourceBrand.id) }"
        :title="sourceBrand.name"
        :aria-label="sourceBrand.name"
      >
        <BrandIcon
          :name="sourceBrand.id"
          :size="isImageBrand(sourceBrand.id) ? 26 : 18"
          variant="mono"
        />
        <span class="source-badge__label" aria-hidden="true">
          {{ sourceBrand.name }}
        </span>
      </span>
      <Music
        v-if="card.kind === 'audio' && card.status === 'done' && hasCover"
        class="play play--music"
        aria-hidden="true"
      />
      <Play
        v-if="card.kind === 'video' && card.status === 'done'"
        class="play"
        aria-hidden="true"
      />
      <span
        v-if="card.fileState === 'missing' || card.fileState === 'unavailable'"
        class="file-warning"
      >
        {{ card.fileState === "missing" ? "文件不存在" : "文件不可用" }}
      </span>
      <span v-else-if="card.cleanupWarning" class="file-warning" :title="card.cleanupWarning">
        临时副本清理失败
      </span>
      <Transition name="fade">
        <DownloadProgressOverlay :card="card" :hasCover="hasCover" />
      </Transition>
    </button>
    <button
      v-if="!hideMore"
      ref="moreBtnRef"
      class="more"
      :class="{ 'more--taken': moreTaken, 'more--restoring': moreRestoring }"
      aria-label="下载操作"
      :aria-expanded="menu"
      @click.stop="toggleMenu"
    >
      <Ellipsis :size="16" />
    </button>
    <DownloadActionMenu
      v-if="elasticMenu ? menuMounted : menuOpen"
      ref="menuPanel"
      :card="card"
      :anchor="moreBtnRef ?? coverRef"
      :busy="busy"
      :open="menuOpen"
      :animated="Boolean(elasticMenu)"
      @action="pick"
      @afterClose="onMenuAfterClose"
    />
  </article>
</template>

<style scoped>
.file-warning {
  position: absolute;
  bottom: 5px;
  z-index: 3;
  color: white;
  background: #202427bb;
  padding: 3px 6px;
  border-radius: 5px;
  font-size: 12px;
}
.tile {
  position: relative;
  min-width: 0;
}
button {
  cursor: pointer;
  font: inherit;
}
.cover {
  display: grid;
  place-items: center;
  position: relative;
  width: 100%;
  aspect-ratio: 1;
  overflow: hidden;
  padding: 0;
  border: 1px solid var(--border, #dce2e5);
  border-radius: 14px;
  background: var(--input-bg);
  color: var(--text-sub);
}
.cover > img {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  object-fit: cover;
  z-index: 1;
}
.placeholder {
  position: absolute;
  width: 23px;
  height: 23px;
}
.article-caption {
  position: absolute;
  inset: 0;
  z-index: 2;
  display: flex;
  flex-direction: column;
  justify-content: center;
  gap: 6px;
  padding: 30px 12px 24px;
  text-align: center;
  color: var(--text-main);
  pointer-events: none;
}
.article-title {
  display: -webkit-box;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 3;
  line-clamp: 3;
  overflow: hidden;
  overflow-wrap: anywhere;
  font-size: 14px;
  font-weight: 600;
  line-height: 1.4;
}
.article-format {
  color: var(--text-sub);
  font-size: 11px;
}
.article-caption--image {
  inset: auto 0 0;
  padding: 24px 10px 9px;
  text-align: left;
  color: white;
  background: linear-gradient(to top, rgb(19 21 26 / 82%), transparent);
}
.article-caption--image .article-format {
  color: inherit;
}
.article-caption--image .article-title {
  -webkit-line-clamp: 2;
  line-clamp: 2;
}
.cover:has(.file-warning) .article-caption--image {
  padding-bottom: 30px;
}
.source-badge {
  position: absolute;
  top: 8px;
  left: 8px;
  z-index: 2;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  border-radius: 7px;
  background: rgba(19, 21, 26, 0.58);
  color: #ffffff;
  backdrop-filter: blur(4px);
}
.source-badge--image {
  width: 26px;
  height: 26px;
  background: transparent;
  backdrop-filter: none;
  box-shadow: 0 1px 4px rgba(0, 0, 0, 0.14);
}
.source-badge__label {
  position: absolute;
  left: calc(100% + 4px);
  top: 50%;
  transform: translateY(-50%);
  padding: 2px 7px;
  border-radius: 6px;
  background: rgba(19, 21, 26, 0.78);
  color: #ffffff;
  font-size: 11px;
  line-height: 1.4;
  white-space: nowrap;
  pointer-events: none;
  opacity: 0;
  transition: opacity 0.16s ease;
}
.source-badge:hover .source-badge__label {
  opacity: 1;
}
.play {
  position: absolute;
  top: 50%;
  left: 50%;
  transform: translate(-50%, -50%);
  z-index: 2;
  width: 46px;
  height: 46px;
  padding: 12px;
  border-radius: 50%;
  background: #13151a88;
  color: #fff;
  fill: #fff;
}
.play--music {
  fill: none;
}
.cover :deep(.shade) {
  z-index: 3;
}
.more {
  position: absolute;
  right: 5px;
  top: 5px;
  z-index: 4;
  display: grid;
  place-items: center;
  border: 0;
  border-radius: 6px;
  padding: 3px;
  background: #202427aa;
  color: white;
  opacity: 0;
  transition: opacity 0.16s ease;
}
.tile:hover .more,
.more:focus-visible,
.more[aria-expanded="true"],
.more--restoring {
  opacity: 1;
}
/* 菜单接管单一视觉主体期间隐藏原按钮实体外观，但保留 DOM 尺寸测量与键盘焦点 */
.more.more--taken {
  opacity: 0;
  transition: none;
}
.fade-leave-active {
  transition: opacity 0.22s ease;
}
.fade-leave-to {
  opacity: 0;
}
.file-tile-face {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 6px;
  width: 100%;
  height: 100%;
  padding: 28px 12px 14px;
  box-sizing: border-box;
  text-align: center;
  color: var(--text-main);
}
.file-tile-face .article-title {
  -webkit-line-clamp: 2;
  line-clamp: 2;
}
.file-tile-icon {
  color: var(--text-sub);
  flex-shrink: 0;
}
</style>
