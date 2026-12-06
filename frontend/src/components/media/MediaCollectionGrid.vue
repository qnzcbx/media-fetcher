<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { Check, ChevronDown, Circle, CircleCheck, CircleMinus } from "@lucide/vue";
import {
  SelectContent,
  SelectItem,
  SelectItemIndicator,
  SelectItemText,
  SelectPortal,
  SelectRoot,
  SelectTrigger,
  SelectValue,
  SelectViewport,
} from "reka-ui";
import type { ArticleArchiveOptions, ArticleWork, MediaItem, MediaSelection, VideoStream } from "../../mygo";
import type { MediaPreviews } from "../../composables/useMediaPreview";
import { formatDuration, formatFileSize, formatMediaSize } from "../../utils/fileMetadata";
import { videoDetails, videoQualityLabel } from "../../utils/media";
import ResourcePickerFrame from "./ResourcePickerFrame.vue";
import MediaQualityCard from "./MediaQualityCard.vue";
import MediaQualityGrid from "./MediaQualityGrid.vue";

const props = defineProps<{
  items: MediaItem[];
  unavailable: number;
  article?: ArticleWork;
  previewMap: MediaPreviews;
  busy: boolean;
  error: string;
}>();
const emit = defineEmits<{
  close: [];
  download: [selections: MediaSelection[]];
  archive: [options: ArticleArchiveOptions];
}>();

const hasMedia = computed(() => props.items.length > 0);
const hasArticle = computed(() => !!props.article?.complete);
const viewMode = ref<"media" | "article">("media");
const articleFormat = ref("md");
const articleFormats = [
  { id: "txt", title: "TXT" },
  { id: "md", title: "Markdown" },
  { id: "docx", title: "DOCX" },
  { id: "epub", title: "EPUB" },
];
const articleKindLabel = computed(() => {
  switch (props.article?.kind) {
    case "article":
      return "长文文章";
    case "long_post":
      return "长推文";
    default:
      return "帖子正文";
  }
});
const articleDate = computed(() => {
  const ts = props.article?.publishedAt;
  if (!ts) return "";
  const d = new Date(ts);
  if (Number.isNaN(d.getTime())) return "";
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
});
const articleAuthor = computed(() => {
  const name = props.article?.author?.trim() || "";
  const handle = props.article?.authorHandle?.trim().replace(/^@+/, "") || "";
  if (name && handle && name.toLowerCase() !== handle.toLowerCase()) return `${name} (@${handle})`;
  return name || (handle ? `@${handle}` : "");
});
const articleCover = computed(() =>
  props.article?.coverUrl ? props.previewMap[props.article.coverUrl] : "",
);
const articlePreviewText = computed(() => {
  const paragraphs = props.article?.paragraphs ?? [];
  return paragraphs.join("\n\n") + (props.article?.truncated ? "…" : "");
});
const exportArticle = () => {
  if (props.busy || !hasArticle.value) return;
  emit("archive", { format: articleFormat.value });
};

const selected = ref(new Set<string>());
const quality = ref<Record<string, string>>({});
watch(
  () => [props.items, props.article] as const,
  ([items, article]) => {
    selected.value = new Set(items.map((item) => item.id));
    quality.value = Object.fromEntries(
      items.map((item) => [item.id, item.progressiveStreams[0]?.stream_key ?? ""]),
    );
    viewMode.value = items.length > 0 ? "media" : article?.complete ? "article" : "media";
    articleFormat.value = article?.defaultFormat || (article?.kind === "article" ? "epub" : "md");
  },
  { immediate: true },
);
const single = computed(() => (props.items.length === 1 ? props.items[0] : undefined));
const rows = computed(() =>
  props.items.map((item) => ({
    item,
    stream: item.progressiveStreams.find((v) => v.stream_key === quality.value[item.id]),
  })),
);
const chosen = computed(() =>
  rows.value.filter(({ item, stream }) => selected.value.has(item.id) && stream?.stream_key),
);
const allSelected = computed(() => chosen.value.length === props.items.length);
const total = computed(() => {
  let bytes = 0;
  let estimated = false;
  let unknown = false;
  for (const { stream } of chosen.value) {
    if (stream?.size && stream.size > 0) bytes += stream.size;
    else if (stream?.size_estimate && stream.size_estimate > 0) {
      estimated = true;
      bytes += stream.size_estimate;
    } else unknown = true;
  }
  if (!bytes && unknown) return "大小未知，合计不完整";
  return `${estimated ? "约 " : ""}${formatFileSize(bytes)}${unknown ? "（合计不完整）" : ""}`;
});
const mediaLabel = (item: MediaItem) =>
  item.type === "animated" ? "GIF 动图" : item.type === "image" ? "图片" : "视频";
const variantFormat = (stream?: VideoStream) => stream?.container?.toUpperCase() || "";
const variantLabel = (item: MediaItem, variant: VideoStream) => {
  if (item.type === "image" || variant.container === "gif") {
    return [variantFormat(variant), videoDetails(variant)].filter(Boolean).join(" · ");
  }
  const repeated = item.progressiveStreams.some(
    (other) =>
      other.stream_key !== variant.stream_key &&
      videoQualityLabel(other) === videoQualityLabel(variant),
  );
  const label = videoQualityLabel(variant);
  return repeated && variant.width > 0 && variant.height > 0
    ? `${label} · ${variant.width} × ${variant.height}`
    : label;
};
const downloadLabel = computed(() =>
  single.value
    ? single.value.type === "animated"
      ? "下载动图"
      : `下载${mediaLabel(single.value)}`
    : `下载所选资源（${chosen.value.length}）`,
);
const toggle = (id: string) => {
  if (selected.value.has(id)) selected.value.delete(id);
  else selected.value.add(id);
};
const toggleAll = () => {
  selected.value = allSelected.value ? new Set() : new Set(props.items.map((item) => item.id));
};
const start = () =>
  emit(
    "download",
    chosen.value.flatMap(({ item, stream }) =>
      stream?.stream_key
        ? [{ PostID: item.postId, MediaID: item.id, StreamKey: stream.stream_key }]
        : [],
    ),
  );
</script>

<template>
  <ResourcePickerFrame scroll-body @close="emit('close')" @keydown.esc.stop="emit('close')">
    <p v-if="error" class="error-msg" role="alert">{{ error }}</p>
    <div
      v-if="hasMedia && hasArticle"
      class="media-parameter-segments mode-switch"
      role="group"
      aria-label="内容类型"
    >
      <button
        class="segmented-option"
        type="button"
        :aria-pressed="viewMode === 'media'"
        @click="viewMode = 'media'"
      >
        媒体资源（{{ items.length }}）
      </button>
      <button
        class="segmented-option"
        type="button"
        :aria-pressed="viewMode === 'article'"
        @click="viewMode = 'article'"
      >
        {{ article?.kind === "article" ? "文章归档" : "正文归档" }}
      </button>
    </div>

    <template v-if="viewMode === 'article' && article">
      <div class="article-header">
        <img
          v-if="articleCover"
          :src="articleCover"
          :alt="article.title || '文章封面'"
          class="article-cover"
        />
        <h2 v-if="article.title" class="article-title">{{ article.title }}</h2>
        <p class="article-meta">
          <span>{{ articleKindLabel }}</span>
          <span v-if="articleAuthor">{{ articleAuthor }}</span>
          <span v-if="articleDate">{{ articleDate }}</span>
          <span v-if="article.wordCount">{{ article.wordCount }} 字</span>
          <span>完整正文可归档</span>
        </p>
      </div>
      <article v-if="article.paragraphs?.length" class="article-preview" aria-label="正文预览">
        <p>{{ articlePreviewText }}</p>
        <small v-if="article.truncated" class="article-preview-note">
          上方仅展示部分预览，导出将保存完整正文。
        </small>
      </article>
    </template>

    <template v-else>
      <p v-if="unavailable" class="media-caption" role="status">
        有 {{ unavailable }} 项资源暂不可用
      </p>
      <template v-if="single">
        <p class="media-caption">
          {{
            [mediaLabel(single), variantFormat(single.progressiveStreams[0])]
              .filter(Boolean)
              .join(" · ")
          }}
        </p>
        <MediaQualityGrid>
          <MediaQualityCard
            v-for="stream in single.progressiveStreams"
            :key="stream.stream_key"
            :cover="single.coverUrl ? previewMap[single.coverUrl] : ''"
            :label="variantLabel(single, stream)"
            :details="videoDetails(stream)"
            :duration="formatDuration(single.durationSeconds)"
            :sizeLabel="formatMediaSize(stream.size, stream.size_estimate)"
            :selected="quality[single.id] === stream.stream_key"
            @select="quality[single.id] = stream.stream_key ?? ''"
          />
        </MediaQualityGrid>
      </template>
      <template v-else>
        <div class="media-toolbar">
          <span class="media-caption">{{ items.length }} 项媒体</span>
          <button
            type="button"
            class="select-all"
            role="checkbox"
            :aria-checked="allSelected ? 'true' : chosen.length ? 'mixed' : 'false'"
            @click="toggleAll"
          >
            <CircleCheck v-if="allSelected" :size="17" aria-hidden="true" />
            <CircleMinus v-else-if="chosen.length" :size="17" aria-hidden="true" />
            <Circle v-else :size="17" aria-hidden="true" />
            全选
          </button>
        </div>
        <MediaQualityGrid>
          <MediaQualityCard
            v-for="{ item, stream } in rows"
            :key="item.id"
            :cover="item.coverUrl ? previewMap[item.coverUrl] : ''"
            :label="stream ? variantLabel(item, stream) : mediaLabel(item)"
            :selectionLabel="`${mediaLabel(item)} ${item.index}`"
            :details="stream && videoDetails(stream)"
            :duration="formatDuration(item.durationSeconds)"
            :badge="item.type === 'animated' ? 'GIF' : undefined"
            :sizeLabel="formatMediaSize(stream?.size, stream?.size_estimate)"
            :selected="selected.has(item.id)"
            @select="toggle(item.id)"
          >
            <template v-if="item.progressiveStreams.length > 1" #label>
              <div class="quality-control">
                <SelectRoot
                  :modelValue="quality[item.id]"
                  @update:modelValue="(value) => (quality[item.id] = String(value))"
                >
                  <SelectTrigger
                    class="quality-trigger"
                    :aria-label="`${mediaLabel(item)} ${item.index}画质`"
                    :title="stream && videoDetails(stream)"
                  >
                    <SelectValue />
                    <ChevronDown :size="14" aria-hidden="true" />
                  </SelectTrigger>
                  <SelectPortal>
                    <SelectContent
                      class="media-quality-menu"
                      position="popper"
                      :sideOffset="6"
                      :collisionPadding="12"
                    >
                      <SelectViewport class="themed-scrollbar">
                        <SelectItem
                          v-for="variant in item.progressiveStreams"
                          :key="variant.stream_key"
                          :value="variant.stream_key!"
                          class="quality-item"
                        >
                          <SelectItemText>{{ variantLabel(item, variant) }}</SelectItemText>
                          <SelectItemIndicator><Check :size="14" /></SelectItemIndicator>
                        </SelectItem>
                      </SelectViewport>
                    </SelectContent>
                  </SelectPortal>
                </SelectRoot>
              </div>
            </template>
          </MediaQualityCard>
        </MediaQualityGrid>
      </template>
    </template>

    <template #footer>
      <div v-if="viewMode === 'article' && article" class="article-footer">
        <div class="article-format-row">
          <span>格式</span>
          <div class="media-parameter-segments" role="group" aria-label="导出格式">
            <button
              v-for="item in articleFormats"
              :key="item.id"
              class="segmented-option"
              type="button"
              :aria-pressed="articleFormat === item.id"
              @click="articleFormat = item.id"
            >
              {{ item.title }}
            </button>
          </div>
        </div>
        <button class="btn-primary article-export-btn" type="button" :disabled="busy" @click="exportArticle">
          {{ article.kind === "article" ? "导出文章" : "导出正文" }}
        </button>
      </div>
      <div v-else class="picker-footer" :class="{ 'with-total': !single }">
        <p v-if="!single" class="media-caption" aria-live="polite">
          已选 {{ chosen.length }} 项 · {{ total }}
        </p>
        <button class="btn-primary" :disabled="busy || !chosen.length" @click="start">
          {{ downloadLabel }}
        </button>
      </div>
    </template>
  </ResourcePickerFrame>
</template>

<style scoped>
.mode-switch {
  align-self: flex-start;
  flex-shrink: 0;
  margin-inline-start: 0;
}
.article-header {
  display: grid;
  gap: 8px;
  flex-shrink: 0;
}
.article-cover {
  width: 100%;
  max-height: 170px;
  object-fit: cover;
  border-radius: 8px;
  border: 1px solid var(--border);
}
.article-title {
  margin: 0;
  font-size: 18px;
  line-height: 1.35;
  color: var(--text-main);
  overflow-wrap: anywhere;
}
.article-meta {
  margin: 0;
  display: flex;
  flex-wrap: wrap;
  gap: 4px 10px;
  color: var(--text-sub);
  font-size: 13px;
}
.article-preview {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 12px 14px;
  border-radius: 8px;
  background: var(--input-bg);
  color: var(--text-main);
  line-height: 1.65;
  font-size: 14px;
}
.article-preview p {
  margin: 0;
  white-space: pre-line;
  overflow-wrap: anywhere;
}
.article-preview-note {
  color: var(--text-assist);
  font-size: 12px;
}
.article-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}
.article-format-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 8px;
  font-size: 13px;
  color: var(--text-sub);
}
.article-export-btn {
  width: auto;
  flex-shrink: 0;
  padding-inline: 16px;
}
.picker-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}
.picker-footer .btn-primary {
  width: 100%;
  justify-content: center;
  text-align: center;
}
.picker-footer.with-total .btn-primary {
  width: auto;
  white-space: nowrap;
}
.media-caption {
  margin: 0;
  color: var(--text-assist);
  font-size: 13px;
}
.media-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.select-all {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 4px 6px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--text-main);
  font: inherit;
  font-size: 13px;
  cursor: pointer;
}
.select-all:hover {
  background: var(--input-bg);
}
.select-all svg {
  color: var(--text-assist);
}
.select-all[aria-checked="true"] svg,
.select-all[aria-checked="mixed"] svg {
  color: var(--primary-hover);
}
.quality-control {
  max-width: 100%;
}
.quality-trigger {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  max-width: 100%;
  padding: 4px 7px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: inherit;
  font: inherit;
  cursor: pointer;
}
.quality-trigger:hover,
.quality-trigger[data-state="open"] {
  background: var(--input-bg);
}
.quality-trigger svg {
  flex-shrink: 0;
  color: var(--text-assist);
}
.quality-trigger > span {
  overflow: hidden;
  text-overflow: ellipsis;
}
:global(.media-quality-menu) {
  z-index: 1000;
  max-width: calc(100vw - 24px);
  max-height: var(--reka-select-content-available-height);
  padding: 4px;
  background: var(--card-bg);
  color: var(--text-main);
  border: 1px solid var(--border);
  border-radius: 8px;
  box-shadow: 0 6px 20px var(--shadow-color);
}
.quality-item {
  display: flex;
  justify-content: space-between;
  gap: 12px;
  padding: 7px 10px;
  border-radius: 4px;
  font-size: 13px;
  outline: none;
  cursor: pointer;
}
.quality-item[data-state="checked"] {
  background: var(--selection-bg);
  color: var(--selection-text);
}
.quality-item[data-highlighted] {
  background: var(--input-bg);
}
@media (max-width: 480px) {
  .picker-footer.with-total,
  .article-footer {
    flex-wrap: wrap;
  }
  .article-export-btn {
    margin-left: auto;
  }
}
</style>
