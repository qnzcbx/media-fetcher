<script setup lang="ts">
import { computed, ref } from "vue";
import { Image, Play, Music, Ellipsis } from "@lucide/vue";
import type { GalleryCard } from "../../composables/useDownloads";
import { useActionMenu } from "../../composables/useActionMenu";
import { useGalleryThumbnail } from "../../composables/useGalleryThumbnail";
import { resolveSourceBrand } from "../../utils/fileMetadata";
import { viewableSource } from "../../utils/url";
import BrandIcon from "../icons/BrandIcon.vue";
import DownloadProgressOverlay from "./DownloadProgressOverlay.vue";

const props = defineProps<{
  card: GalleryCard;
  busy: boolean;
  hideMore?: boolean;
  selecting?: boolean;
}>();
const emit = defineEmits<{ action: [card: GalleryCard, action: string]; cancel: [] }>();
const sourceBrand = computed(() => resolveSourceBrand(props.card));
const rootRef = ref<HTMLElement | null>(null);
const coverRef = ref<HTMLElement | null>(null);
const moreBtnRef = ref<HTMLElement | null>(null);
const menuRef = ref<HTMLElement | null>(null);
const coverTriggerRef = computed(() => (props.card.status === "done" ? null : coverRef.value));

const {
  isOpen: menu,
  close: closeMenu,
  toggle: toggleMenu,
} = useActionMenu({
  menuRef,
  triggerRef: moreBtnRef,
  extraTriggerRef: coverTriggerRef,
  contextRootRef: rootRef,
});
const { coverSource, imageFailed } = useGalleryThumbnail(() => props.card, rootRef);
const hasCover = computed(() => !!coverSource.value && !imageFailed.value);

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
    @contextmenu.prevent="toggleMenu"
    @keydown.esc="closeMenu"
  >
    <button
      ref="coverRef"
      class="cover"
      :title="card.title"
      :aria-label="card.title || '下载资源'"
      @click="card.status === 'done' ? pick('view') : toggleMenu()"
    >
      <img v-if="hasCover" :src="coverSource" alt="" @error="imageFailed = true" />
      <span
        v-if="card.kind === 'document'"
        class="article-caption"
        :class="{ 'article-caption--image': hasCover }"
        aria-hidden="true"
      >
        <span class="article-title">{{ card.title }}</span>
        <span v-if="!hasCover && card.format" class="article-format">
          {{ card.format.toUpperCase() }}
        </span>
      </span>
      <Image v-else-if="!hasCover" class="placeholder" aria-hidden="true" />
      <span
        v-if="sourceBrand && !selecting"
        class="source-badge"
        :title="sourceBrand.name"
        :aria-label="sourceBrand.name"
      >
        <BrandIcon :name="sourceBrand.id" :size="18" variant="mono" />
        <span class="source-badge__label" aria-hidden="true">
          {{ sourceBrand.name }}
        </span>
      </span>
      <Music
        v-if="card.kind === 'audio' && card.status === 'done'"
        class="play"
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
      <Transition name="fade"><DownloadProgressOverlay :card="card" /></Transition>
    </button>
    <button
      v-if="!hideMore"
      ref="moreBtnRef"
      class="more"
      aria-label="下载操作"
      :aria-expanded="menu"
      @click.stop="toggleMenu"
    >
      <Ellipsis :size="16" />
    </button>
    <div v-if="menu" ref="menuRef" class="actions">
      <template v-if="card.status === 'done'">
        <button
          :disabled="card.fileState === 'missing' || card.fileState === 'unavailable'"
          @click="pick('file')"
        >
          打开文件
        </button>
        <button @click="pick('folder')">打开目录</button>
        <button v-if="viewableSource(card.sourceUrl)" @click="pick('source')">打开原网页</button>
        <button @click="pick('copy')">复制原链接</button>
      </template>
      <template v-if="card.status === 'failed' || card.status === 'cancelled'">
        <button v-if="card.retry" :disabled="busy" @click="pick('retry')">重试</button>
      </template>
      <button v-if="['done', 'failed', 'cancelled'].includes(card.status)" @click="pick('recycle')">
        删除
      </button>
      <button
        v-else
        :disabled="card.status === 'cancelling'"
        @click="
          closeMenu();
          emit('cancel');
        "
      >
        取消下载
      </button>
    </div>
  </article>
</template>

<style scoped>
.recycle {
  color: var(--danger) !important;
}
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
img {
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
.article-caption--image .article-title {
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
}
.tile:hover .more,
.more:focus-visible,
.more[aria-expanded="true"] {
  opacity: 1;
}
.actions {
  position: absolute;
  z-index: 5;
  right: 0;
  top: 30px;
  display: grid;
  min-width: 106px;
  background: var(--card-bg);
  color: var(--text-main);
  border: 1px solid var(--border, #dce2e5);
  border-radius: 8px;
  padding: 4px;
  box-shadow: 0 4px 12px var(--shadow-color);
}
.actions button {
  border: 0;
  background: none;
  color: inherit;
  text-align: left;
  padding: 6px 8px;
  font-size: 12px;
  white-space: nowrap;
  border-radius: 4px;
}
.actions button:hover {
  background: var(--input-bg);
}
.fade-leave-active {
  transition: opacity 0.22s ease;
}
.fade-leave-to {
  opacity: 0;
}
</style>
