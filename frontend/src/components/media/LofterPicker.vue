<script setup lang="ts">
import { computed, onBeforeUnmount, ref, useTemplateRef, watch } from "vue";
import { Circle, CircleCheck, CircleMinus, Layers, LoaderCircle } from "@lucide/vue";
import ResourcePickerFrame from "./ResourcePickerFrame.vue";
import ImageSelectionGrid from "./ImageSelectionGrid.vue";
import type { LofterArchiveOptions, LofterCollectionItem, MediaInfoResponse } from "../../mygo";
import { cancelLofterCollectionImages, verifyLofterCollectionImages } from "../../api/media";
import type { MediaPreviews } from "../../composables/useMediaPreview";

const props = defineProps<{
  media: MediaInfoResponse;
  previewMap: MediaPreviews;
  selectedImages: number[];
  busy: boolean;
  parsing: boolean;
  error: string;
}>();
const emit = defineEmits<{
  close: [];
  openCollection: [url: string];
  toggleImage: [index: number];
  toggleAllImages: [];
  downloadImages: [];
  archive: [options: LofterArchiveOptions];
}>();

const collection = computed(() => props.media.lofterCollection);
const checkedWorks = ref<LofterCollectionItem[]>();
const works = computed(() => checkedWorks.value ?? collection.value?.works ?? []);
const unknownImages = computed(
  () => works.value.filter((item) => !item.unavailable && item.imageCount == null).length,
);
const hasImages = (item: LofterCollectionItem) => (item.imageCount ?? 0) > 0;
const work = computed(() => props.media.lofterWork);
const previewText = computed(() => {
  const paragraphs = work.value?.paragraphs ?? [];
  return paragraphs.join("\n\n") + (work.value?.truncated ? "…" : "");
});
const previewViewport = useTemplateRef<HTMLDivElement>("preview-viewport");
const previewLines = ref(1);
watch(
  previewViewport,
  (viewport, _, onCleanup) => {
    if (!viewport) return;
    const fitPreview = () => {
      const lineHeight = Number.parseFloat(getComputedStyle(viewport).lineHeight);
      previewLines.value = Math.max(1, Math.floor(viewport.clientHeight / lineHeight));
    };
    const observer = new ResizeObserver(fitPreview);
    observer.observe(viewport);
    fitPreview();
    onCleanup(() => observer.disconnect());
  },
  { flush: "post" },
);
const images = computed(() => props.media.images ?? []);
const canExport = computed(
  () => !!collection.value || props.media.type === "document" || !!work.value?.wordCount,
);
const canDownloadImages = computed(() =>
  collection.value
    ? works.value.some((item) => !item.unavailable && (item.imageCount == null || hasImages(item)))
    : images.value.length > 0,
);
const mode = ref<"images" | "document">("document");
const verifyingImages = ref(false);
const imageCheckError = ref(false);
let imageCheckID = "";
const format = ref("md");
const merge = ref(false);
const chosenFormat = ref(false);
watch(merge, (combined) => { if (!chosenFormat.value) format.value = combined ? "epub" : "md"; });
const selected = ref(new Set<string>());
const available = computed(() =>
  works.value.filter((item) => !item.unavailable && (mode.value === "document" || hasImages(item))),
);
const chosen = computed(() => available.value.filter((item) => selected.value.has(item.id)));
const allSelected = computed(
  () => available.value.length > 0 && chosen.value.length === available.value.length,
);
const selectedCount = computed(() =>
  collection.value ? chosen.value.length : props.selectedImages.length,
);
const blocked = computed(
  () =>
    props.busy ||
    props.parsing ||
    (mode.value === "images" && verifyingImages.value) ||
    (collection.value || mode.value === "images" ? !selectedCount.value : !canExport.value),
);
const formats = [
  { id: "txt", title: "TXT" },
  { id: "md", title: "Markdown" },
  { id: "docx", title: "DOCX" },
  { id: "epub", title: "EPUB" },
];
const saving = [
  { merge: false, title: "分别保存" },
  { merge: true, title: "合并导出" },
];
const selectedMeta = (item: LofterCollectionItem) =>
  [
    item.kind === "image" ? "图片帖" : hasImages(item) ? "图文文章" : "文章",
    item.wordCount && `${item.wordCount} 字`,
    item.imageCount ? `${item.imageCount} 张图片` : undefined,
  ]
    .filter(Boolean)
    .join(" · ");

const stopImageCheck = () => {
  const id = imageCheckID;
  imageCheckID = "";
  verifyingImages.value = false;
  if (id) void cancelLofterCollectionImages(id).catch(() => {});
};

const checkCollectionImages = async () => {
  if (!collection.value || !unknownImages.value || verifyingImages.value) return;
  const id = Array.from(crypto.getRandomValues(new Uint8Array(16)), (byte) =>
    byte.toString(16).padStart(2, "0"),
  ).join("");
  imageCheckID = id;
  verifyingImages.value = true;
  imageCheckError.value = false;
  try {
    const result = await verifyLofterCollectionImages(
      props.media.sourceUrl,
      props.media.usedAccountId,
      id,
    );
    if (imageCheckID === id) checkedWorks.value = result;
  } catch {
    if (imageCheckID === id) imageCheckError.value = true;
  } finally {
    if (imageCheckID === id) {
      imageCheckID = "";
      verifyingImages.value = false;
    }
  }
};

const switchMode = (next: "images" | "document") => {
  mode.value = next;
  if (next === "images") void checkCollectionImages();
  else stopImageCheck();
};
onBeforeUnmount(stopImageCheck);

watch(
  () => props.media,
  (media) => {
    stopImageCheck();
    checkedWorks.value = undefined;
    imageCheckError.value = false;
    const accessible = (media.lofterCollection?.works ?? []).filter((item) => !item.unavailable);
    const pictureCollection =
      accessible.length > 0 && accessible.every((item) => item.kind === "image" && hasImages(item));
    mode.value = media.lofterCollection
      ? pictureCollection
        ? "images"
        : "document"
      : media.type === "document"
        ? "document"
        : "images";
    selected.value = new Set(accessible.map((item) => item.id));
    merge.value = false;
  },
  { immediate: true },
);

const toggleAll = () => {
  const next = new Set(selected.value);
  for (const item of available.value) {
    if (allSelected.value) next.delete(item.id);
    else next.add(item.id);
  }
  selected.value = next;
};
const toggle = (id: string) => {
  if (selected.value.has(id)) selected.value.delete(id);
  else selected.value.add(id);
};
const download = () => {
  if (blocked.value) return;
  if (!collection.value && mode.value === "images") emit("downloadImages");
  else
    emit("archive", {
      Format: mode.value === "images" ? "images" : format.value,
      Merge: mode.value === "document" && !!collection.value && merge.value,
      WorkIDs: chosen.value.map((item) => item.id),
    });
};
</script>

<template>
  <ResourcePickerFrame scroll-body @close="emit('close')" @keydown.esc.stop="emit('close')">
    <p v-if="error" class="error-msg" role="alert">{{ error }}</p>
    <div class="work-header">
      <div class="work-heading">
        <h2>{{ media.title }}</h2>
        <p v-if="collection || media.author || work?.wordCount || images.length" class="work-meta">
          <span v-if="media.author">{{ media.author }}</span>
          <span v-if="collection">{{ collection.total }} 篇</span>
          <template v-else>
            <span v-if="work?.wordCount">{{ work.wordCount }} 字</span>
            <span v-if="images.length">{{ images.length }} 张图片</span>
          </template>
        </p>
      </div>
      <button
        v-if="work?.collectionUrl"
        class="btn-text collection-link"
        type="button"
        :disabled="parsing"
        @click="emit('openCollection', work.collectionUrl)"
      >
        <LoaderCircle v-if="parsing" :size="16" class="loading" />
        <Layers v-else :size="16" />
        所属合集
      </button>
    </div>
    <p v-if="collection?.description" class="collection-description">
      {{ collection.description }}
    </p>
    <div
      v-if="canExport && (canDownloadImages || (collection && mode === 'images'))"
      class="media-parameter-segments mode-switch"
      role="group"
      aria-label="归档方式"
    >
      <button
        class="segmented-option"
        type="button"
        :aria-pressed="mode === 'images'"
        @click="switchMode('images')"
      >
        图片下载
      </button>
      <button
        class="segmented-option"
        type="button"
        :aria-pressed="mode === 'document'"
        @click="switchMode('document')"
      >
        作品导出
      </button>
    </div>
    <template v-if="collection">
      <p v-if="collection.total > collection.works.length" class="work-meta" role="status">
        平台未提供 {{ collection.total - collection.works.length }} 篇作品的信息。
      </p>
      <div v-if="mode === 'images' && unknownImages" class="image-check">
        <span role="status">
          {{
            verifyingImages
              ? `正在核验 ${unknownImages} 篇作品的图片…`
              : imageCheckError
                ? "图片核验未完成"
                : `${unknownImages} 篇作品待核验`
          }}
        </span>
        <button
          v-if="verifyingImages"
          class="collection-link"
          type="button"
          @click="stopImageCheck"
        >
          取消核验
        </button>
        <button v-else class="collection-link" type="button" @click="checkCollectionImages">
          继续核验
        </button>
      </div>
      <p v-else-if="mode === 'images' && !available.length" class="work-meta" role="status">
        合集没有可下载的图片。
      </p>
      <button
        class="select-all"
        type="button"
        :disabled="!available.length"
        :aria-pressed="allSelected"
        @click="toggleAll"
      >
        <CircleCheck v-if="allSelected" :size="18" />
        <CircleMinus v-else-if="chosen.length" :size="18" />
        <Circle v-else :size="18" />
        全选 <small>{{ chosen.length }}/{{ available.length }}</small>
      </button>
      <ul class="work-list">
        <li v-for="item in works" :key="item.id">
          <button
            class="work-row"
            type="button"
            :aria-pressed="chosen.some((row) => row.id === item.id)"
            :disabled="item.unavailable || (mode === 'images' && !hasImages(item))"
            @click="toggle(item.id)"
          >
            <span class="row-content">
              <strong>{{ item.title }}</strong>
              <small>{{ selectedMeta(item) }}</small>
            </span>
            <small v-if="item.unavailable">不可用</small>
            <small v-else-if="mode === 'images' && item.imageCount == null">待核验</small>
            <small v-else-if="mode === 'images' && !hasImages(item)">无图片</small>
            <CircleCheck v-else-if="selected.has(item.id)" :size="19" class="selected-mark" />
            <Circle v-else :size="19" />
          </button>
        </li>
      </ul>
    </template>
    <ImageSelectionGrid
      v-else-if="mode === 'images'"
      :images="images"
      :previewMap="previewMap"
      :selectedImages="selectedImages"
      @toggle="emit('toggleImage', $event)"
      @toggleAll="emit('toggleAllImages')"
    />
    <article v-else-if="work?.paragraphs?.length" class="work-preview" aria-label="正文预览">
      <div ref="preview-viewport" class="work-preview__viewport">
        <p :style="{ WebkitLineClamp: previewLines }">{{ previewText }}</p>
      </div>
    </article>
    <template #footer>
      <div class="archive-footer">
        <div v-if="mode === 'document'" class="archive-parameters">
          <div class="parameter">
            <span>格式</span>
            <div class="media-parameter-segments" role="group" aria-label="导出格式">
              <button
                v-for="item in formats"
                :key="item.id"
                class="segmented-option"
                type="button"
                :aria-pressed="format === item.id"
                @click="format = item.id; chosenFormat = true"
              >
                {{ item.title }}
              </button>
            </div>
          </div>
          <div v-if="collection" class="parameter">
            <span>保存方式</span>
            <div class="media-parameter-segments" role="group" aria-label="保存方式">
              <button
                v-for="item in saving"
                :key="item.title"
                class="segmented-option"
                type="button"
                :aria-pressed="merge === item.merge"
                @click="merge = item.merge"
              >
                {{ item.title }}
              </button>
            </div>
          </div>
        </div>
        <button
          class="btn-primary archive-button"
          type="button"
          :disabled="blocked"
          @click="download"
        >
          {{ mode === "images" ? "下载图片" : "导出作品"
          }}{{
            collection && mode === "images"
              ? `（${selectedCount} 篇）`
              : collection || mode === "images"
                ? `（${selectedCount}）`
                : ""
          }}
        </button>
      </div>
    </template>
  </ResourcePickerFrame>
</template>

<style scoped>
.work-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}
.work-header,
.work-meta,
.collection-description,
.mode-switch,
.image-check,
.select-all,
.work-list {
  flex-shrink: 0;
}
.work-heading {
  min-width: 0;
}
.work-heading h2 {
  margin: 0 0 5px;
  font-size: 19px;
  overflow-wrap: anywhere;
}
.work-meta {
  margin: 0;
  display: flex;
  flex-wrap: wrap;
  gap: 5px 11px;
  color: var(--text-sub);
  font-size: 13px;
}
.collection-description {
  margin: 0;
  color: var(--text-sub);
  white-space: pre-line;
  overflow-wrap: anywhere;
}
.collection-link {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 5px 7px;
  color: var(--text-sub);
  background: transparent;
  border: 0;
  border-radius: 6px;
  white-space: nowrap;
  cursor: pointer;
}
.collection-link:not(:disabled):hover {
  color: var(--primary);
  background: var(--input-bg);
}
.collection-link:disabled {
  opacity: 0.65;
  cursor: default;
}
.mode-switch {
  align-self: flex-start;
  margin-inline-start: 0;
}
.image-check {
  display: flex;
  align-items: center;
  gap: 8px;
  color: var(--text-sub);
  font-size: 13px;
}
.select-all {
  display: inline-flex;
  align-items: center;
  align-self: flex-start;
  gap: 6px;
  padding: 3px 0;
  color: var(--text-main);
  background: transparent;
  border: 0;
  cursor: pointer;
  user-select: none;
}
.select-all:not(:disabled):hover {
  color: var(--primary);
}
.select-all:disabled {
  opacity: 0.5;
  cursor: default;
}
small {
  color: var(--text-sub);
}
.work-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: grid;
  gap: 7px;
}
.work-row {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
  width: 100%;
  text-align: left;
  border: 1px solid var(--border);
  border-radius: 8px;
  color: var(--text-main);
  background: var(--card-bg);
  padding: 10px 12px;
  cursor: pointer;
}
.work-row:not(:disabled):hover {
  background: var(--input-bg);
}
.work-row[aria-pressed="true"] {
  border-color: var(--primary);
}
.work-row:disabled {
  cursor: default;
  color: var(--text-sub);
}
.work-row > small {
  white-space: nowrap;
}
.row-content {
  min-width: 0;
  display: grid;
  gap: 2px;
  overflow-wrap: anywhere;
}
.row-content strong {
  font-size: 14px;
  font-weight: 600;
}
.work-row > svg {
  flex-shrink: 0;
}

.selected-mark {
  color: var(--primary);
}
.work-preview {
  display: flex;
  flex-direction: column;
  flex: 1;
  min-height: 0;
  padding: 12px 15px;
  border-radius: 8px;
  background: var(--input-bg);
}
.work-preview__viewport {
  flex: 1;
  min-height: 0;
  overflow: hidden;
  line-height: 1.65;
}
.work-preview p {
  display: -webkit-box;
  -webkit-box-orient: vertical;
  overflow: hidden;
  margin: 0;
  white-space: pre-line;
  overflow-wrap: anywhere;
}
.archive-footer {
  display: flex;
  align-items: flex-end;
  justify-content: flex-end;
  gap: 12px;
}
.archive-parameters {
  margin-right: auto;
  display: grid;
  gap: 6px;
  min-width: 0;
}
.parameter {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 8px;
  font-size: 13px;
}
.parameter > span {
  color: var(--text-sub);
  min-width: 52px;
}
.archive-button {
  width: auto;
  flex-shrink: 0;
  padding-inline: 16px;
}
.loading {
  animation: lofter-spin 1s linear infinite;
}
@keyframes lofter-spin {
  to {
    transform: rotate(360deg);
  }
}
@media (max-width: 520px) {
  .archive-footer {
    flex-wrap: wrap;
  }
  .archive-button {
    margin-left: auto;
  }
}
</style>
