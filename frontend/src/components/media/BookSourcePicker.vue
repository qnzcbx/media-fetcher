<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { AlertTriangle, ChevronDown, ChevronRight, Circle, CircleCheck, CircleMinus, ExternalLink, LoaderCircle, Search, X } from "@lucide/vue";
import {
  DesktopService,
  type BookArchiveOptions,
  type BookSourceChapter,
  type BookSourceWork,
  type BookTextSource,
} from "../../mygo";
import ResourcePickerFrame from "./ResourcePickerFrame.vue";

const props = defineProps<{
  book: BookSourceWork;
  busy: boolean;
  switching?: boolean;
  discovering?: boolean;
  discoveryNotice?: string;
  error: string;
}>();
const emit = defineEmits<{
  close: [];
  archive: [value: BookArchiveOptions];
  switchSource: [sourceId: string, sourceUrl: string];
  discoverSources: [];
  cancelDiscover: [];
}>();

const formats = [
  { id: "epub", title: "EPUB" },
  { id: "txt", title: "TXT" },
  { id: "md", title: "Markdown" },
  { id: "docx", title: "DOCX" },
];

const format = ref("epub");
const page = ref(0);
const range = ref("");
const rangeError = ref(false);
const selected = ref(new Set<string>());
const pageSize = 80;

const isChapterAvailable = (item: BookSourceChapter) =>
  !item.locked &&
  !!item.id &&
  (!item.accessStatus || item.accessStatus === "available" || item.accessStatus === "authorized");

const statusLabel = (item: BookSourceChapter) => {
  if (item.accessStatus === "unknown") return "状态未知";
  if (item.accessStatus === "unavailable") return "不可用";
  if (item.locked || !item.id) return "不可访问";
  return "";
};

const available = computed(() => props.book.chapters.filter(isChapterAvailable));
const chosenCount = computed(() => available.value.filter((item) => selected.value.has(item.id)).length);
const allSelected = computed(() => available.value.length > 0 && chosenCount.value === available.value.length);
const pageCount = computed(() => Math.ceil(props.book.chapters.length / pageSize));
const rows = computed(() => props.book.chapters.slice(page.value * pageSize, (page.value + 1) * pageSize));
const hasMultipleSources = computed(() => (props.book.sources?.length ?? 0) > 1);
const showDiscoverAction = computed(() => !!props.book.hasSearchableSources);
const showOtherCandidates = ref(false);

const originalSource = computed(() =>
  (props.book.sources ?? []).find((item) => item.kind === "original"),
);
const allAlternatives = computed(() =>
  (props.book.sources ?? []).filter((item) => item.kind === "alternative"),
);
const primaryAlternatives = computed(() =>
  allAlternatives.value.filter(
    (item) => item.matchConfidence === "high" || !item.matchConfidence || item.active,
  ),
);
const otherAlternatives = computed(() =>
  allAlternatives.value.filter(
    (item) => item.matchConfidence && item.matchConfidence !== "high" && !item.active,
  ),
);
const hasPrimaryAlternatives = computed(() => primaryAlternatives.value.length > 0);

watch(
  () => props.book.origin?.sourceUrl || props.book.sourceUrl,
  () => {
    showOtherCandidates.value = false;
  },
);

function confidenceLabel(confidence?: string) {
  if (confidence === "high") return "高置信匹配";
  if (confidence === "mismatch") return "存在差异";
  if (confidence === "insufficient") return "待核对";
  return "";
}

function confidenceClass(confidence?: string) {
  if (confidence === "high") return "confidence-badge--high";
  if (confidence === "mismatch") return "confidence-badge--mismatch";
  return "confidence-badge--neutral";
}

watch(
  () => props.book,
  (next) => {
    selected.value = new Set(next.chapters.filter(isChapterAvailable).map((item) => item.id));
    page.value = 0;
    range.value = "";
    rangeError.value = false;
  },
  { immediate: true },
);

function toggle(item: BookSourceChapter) {
  if (!isChapterAvailable(item) || props.switching) return;
  const next = new Set(selected.value);
  if (next.has(item.id)) next.delete(item.id);
  else next.add(item.id);
  selected.value = next;
}

function toggleAll() {
  if (!available.value.length || props.switching) return;
  selected.value = allSelected.value ? new Set() : new Set(available.value.map((item) => item.id));
}

function selectRange() {
  const tokens = range.value
    .split(/[，,]/)
    .map((part) => part.trim())
    .filter(Boolean);
  if (!tokens.length) {
    rangeError.value = true;
    return;
  }
  const picked = new Set<string>();
  let firstIndex = -1;
  for (const token of tokens) {
    const match = /^(\d+)(?:\s*-\s*(\d+))?$/.exec(token);
    const start = Number(match?.[1]);
    const end = Number(match?.[2] ?? match?.[1]);
    if (!match || start < 1 || end < start || end > props.book.chapters.length) {
      rangeError.value = true;
      return;
    }
    if (firstIndex < 0) firstIndex = start - 1;
    for (let i = start - 1; i < end; i++) {
      const ch = props.book.chapters[i];
      if (ch && isChapterAvailable(ch)) picked.add(ch.id);
    }
  }
  rangeError.value = false;
  selected.value = picked;
  if (firstIndex >= 0) page.value = Math.floor(firstIndex / pageSize);
}

function pickSource(source: BookTextSource) {
  if (source.active || props.switching || props.busy) return;
  emit("switchSource", source.sourceId, source.sourceUrl);
}

function download() {
  if (!chosenCount.value || props.busy || props.switching) return;
  emit("archive", {
    Format: format.value,
    SourceID: props.book.sourceId,
    Revision: props.book.revision,
    ActiveSourceURL: props.book.sourceUrl,
    ActiveSourceKind: props.book.activeSourceKind || "original",
    ChapterIDs: available.value.filter((item) => selected.value.has(item.id)).map((item) => item.id),
  });
}
</script>

<template>
  <ResourcePickerFrame scroll-body @close="emit('close')" @keydown.esc.stop="emit('close')">
    <p v-if="error" class="error-msg" role="alert">{{ error }}</p>

    <div class="work-header">
      <img v-if="book.coverPreview" class="book-cover" :src="book.coverPreview" alt="" />
      <div class="work-heading">
        <h2>{{ book.title }}</h2>
        <p class="work-meta">
          <span v-if="book.author">{{ book.author }}</span>
          <span v-if="book.status">{{ book.status }}</span>
          <span>共 {{ book.chapters.length }} 章</span>
          <span>可归档 {{ available.length }} 章</span>
          <span v-if="book.edition">{{ book.edition }}</span>
        </p>
        <button
          type="button"
          class="source-link"
          @click="DesktopService.openLocalDocumentLink(book.sourceUrl)"
        >
          <span>{{ book.sourceName }}</span>
          <ExternalLink :size="13" />
        </button>
      </div>
    </div>

    <p v-if="book.description" class="book-intro">{{ book.description }}</p>

    <div
      v-if="!hasMultipleSources && (showDiscoverAction || discovering || discoveryNotice)"
      class="source-discover-bar"
    >
      <button
        v-if="!discovering"
        type="button"
        class="discover-btn"
        :disabled="busy || switching"
        @click="emit('discoverSources')"
      >
        <Search :size="14" />
        <span>查找备选来源</span>
      </button>
      <button
        v-else
        type="button"
        class="discover-btn discover-btn--cancel"
        @click="emit('cancelDiscover')"
      >
        <LoaderCircle :size="14" class="spin" />
        <span>正在查找…</span>
        <X :size="13" />
      </button>
      <span v-if="discoveryNotice" class="discover-notice" role="status">{{ discoveryNotice }}</span>
    </div>

    <p v-if="!hasMultipleSources && book.matchWarning" class="source-warning" role="status">
      <AlertTriangle :size="15" />
      <span>{{ book.matchWarning }}</span>
    </p>

    <section v-if="hasMultipleSources" class="source-section" aria-label="正文来源">
      <div class="source-section__header">
        <strong>正文来源</strong>
        <div class="source-section__actions">
          <span v-if="switching" class="source-switching" role="status">
            <LoaderCircle :size="14" class="spin" />
            正在读取来源目录…
          </span>
          <button
            v-else-if="discovering"
            type="button"
            class="discover-btn discover-btn--compact discover-btn--cancel"
            @click="emit('cancelDiscover')"
          >
            <LoaderCircle :size="13" class="spin" />
            <span>取消查找</span>
          </button>
          <button
            v-else-if="showDiscoverAction"
            type="button"
            class="discover-btn discover-btn--compact"
            :disabled="busy || switching"
            @click="emit('discoverSources')"
          >
            <Search :size="13" />
            <span>查找备选来源</span>
          </button>
        </div>
      </div>
      <p v-if="discoveryNotice" class="discover-notice" role="status">{{ discoveryNotice }}</p>
      <div class="source-list" role="radiogroup" aria-label="正文来源">
        <div
          v-if="originalSource"
          class="source-card"
          :class="{ 'source-card--active': originalSource.active }"
        >
          <button
            type="button"
            class="source-card__select"
            role="radio"
            :aria-checked="originalSource.active"
            :disabled="switching || busy"
            @click="pickSource(originalSource)"
          >
            <CircleCheck v-if="originalSource.active" :size="18" class="selected-mark" />
            <Circle v-else :size="18" class="unselected-mark" />
            <span class="source-card__body">
              <span class="source-card__title">
                <strong>原始平台</strong>
                <small>来自作品原始发布平台</small>
              </span>
              <span class="source-card__meta">
                <span>{{ originalSource.sourceName }}</span>
                <span v-if="originalSource.edition">· {{ originalSource.edition }}</span>
                <span v-if="originalSource.chapterCount">· {{ originalSource.chapterCount }} 章</span>
              </span>
            </span>
          </button>
          <button
            type="button"
            class="source-card__open"
            :title="originalSource.sourceUrl"
            aria-label="在浏览器中查看来源"
            @click.stop="DesktopService.openLocalDocumentLink(originalSource.sourceUrl)"
          >
            <ExternalLink :size="14" />
          </button>
        </div>

        <div v-if="allAlternatives.length > 0" class="alt-group-header">
          <strong>备选来源</strong>
          <small>来自网络数据，请自行甄别</small>
        </div>

        <div
          v-for="source in primaryAlternatives"
          :key="source.sourceId + ':' + source.sourceUrl"
          class="source-card"
          :class="{ 'source-card--active': source.active }"
        >
          <button
            type="button"
            class="source-card__select"
            role="radio"
            :aria-checked="source.active"
            :disabled="switching || busy"
            @click="pickSource(source)"
          >
            <CircleCheck v-if="source.active" :size="18" class="selected-mark" />
            <Circle v-else :size="18" class="unselected-mark" />
            <span class="source-card__body">
              <span class="source-card__title">
                <strong>{{ source.sourceName }}</strong>
                <span
                  v-if="confidenceLabel(source.matchConfidence)"
                  class="confidence-badge"
                  :class="confidenceClass(source.matchConfidence)"
                >
                  {{ confidenceLabel(source.matchConfidence) }}
                </span>
              </span>
              <span class="source-card__meta">
                <span v-if="source.title">《{{ source.title }}》</span>
                <span v-if="source.author">· {{ source.author }}</span>
                <span v-if="source.edition">· {{ source.edition }}</span>
                <span v-if="source.chapterCount">· {{ source.chapterCount }} 章</span>
                <span v-if="source.matchNote">· {{ source.matchNote }}</span>
              </span>
            </span>
          </button>
          <button
            type="button"
            class="source-card__open"
            :title="source.sourceUrl"
            aria-label="在浏览器中查看来源"
            @click.stop="DesktopService.openLocalDocumentLink(source.sourceUrl)"
          >
            <ExternalLink :size="14" />
          </button>
        </div>

        <div v-if="otherAlternatives.length > 0" class="other-candidates">
          <button
            v-if="hasPrimaryAlternatives"
            type="button"
            class="other-candidates__toggle"
            :aria-expanded="showOtherCandidates"
            @click="showOtherCandidates = !showOtherCandidates"
          >
            <ChevronDown v-if="showOtherCandidates" :size="14" />
            <ChevronRight v-else :size="14" />
            <span>其他待核对候选（{{ otherAlternatives.length }}）</span>
          </button>
          <div v-if="!hasPrimaryAlternatives || showOtherCandidates" class="source-list">
            <div
              v-for="source in otherAlternatives"
              :key="source.sourceId + ':' + source.sourceUrl"
              class="source-card"
              :class="{ 'source-card--active': source.active }"
            >
              <button
                type="button"
                class="source-card__select"
                role="radio"
                :aria-checked="source.active"
                :disabled="switching || busy"
                @click="pickSource(source)"
              >
                <CircleCheck v-if="source.active" :size="18" class="selected-mark" />
                <Circle v-else :size="18" class="unselected-mark" />
                <span class="source-card__body">
                  <span class="source-card__title">
                    <strong>{{ source.sourceName }}</strong>
                    <span
                      v-if="confidenceLabel(source.matchConfidence)"
                      class="confidence-badge"
                      :class="confidenceClass(source.matchConfidence)"
                    >
                      {{ confidenceLabel(source.matchConfidence) }}
                    </span>
                  </span>
                  <span class="source-card__meta">
                    <span v-if="source.title">《{{ source.title }}》</span>
                    <span v-if="source.author">· {{ source.author }}</span>
                    <span v-if="source.edition">· {{ source.edition }}</span>
                    <span v-if="source.chapterCount">· {{ source.chapterCount }} 章</span>
                    <span v-if="source.matchNote">· {{ source.matchNote }}</span>
                  </span>
                </span>
              </button>
              <button
                type="button"
                class="source-card__open"
                :title="source.sourceUrl"
                aria-label="在浏览器中查看来源"
                @click.stop="DesktopService.openLocalDocumentLink(source.sourceUrl)"
              >
                <ExternalLink :size="14" />
              </button>
            </div>
          </div>
        </div>
      </div>
      <p v-if="book.matchWarning" class="source-warning" role="status">
        <AlertTriangle :size="15" />
        <span>{{ book.matchWarning }}</span>
      </p>
    </section>

    <div class="chapter-toolbar">
      <button
        class="select-all"
        type="button"
        :disabled="!available.length || switching"
        :aria-pressed="allSelected"
        @click="toggleAll"
      >
        <CircleCheck v-if="allSelected" :size="18" class="selected-mark" />
        <CircleMinus v-else-if="chosenCount > 0" :size="18" class="selected-mark" />
        <Circle v-else :size="18" />
        <span>{{ allSelected ? "取消全选" : "全选可归档" }}</span>
        <small>{{ chosenCount }} / {{ available.length }}</small>
      </button>

      <div class="range-box">
        <label class="range-label">
          <span>章节区间</span>
          <input
            v-model="range"
            :disabled="switching"
            placeholder="例如 1-10"
            @keydown.enter.prevent="selectRange"
          />
        </label>
        <button type="button" class="toolbar-btn" :disabled="switching" @click="selectRange">应用</button>
        <span v-if="rangeError" class="range-error" role="alert">区间无效</span>
      </div>
    </div>

    <ul class="chapter-list">
      <li v-for="(row, index) in rows" :key="row.id || `${page}-${index}`">
        <button
          type="button"
          class="chapter-row"
          :aria-pressed="isChapterAvailable(row) && selected.has(row.id)"
          :disabled="!isChapterAvailable(row) || switching"
          @click="toggle(row)"
        >
          <span class="chapter-content">
            <strong>{{ page * pageSize + index + 1 }}. {{ row.title }}</strong>
            <small v-if="row.volume">{{ row.volume }}</small>
          </span>
          <small v-if="!isChapterAvailable(row)" class="chapter-status">{{ statusLabel(row) }}</small>
          <CircleCheck v-else-if="selected.has(row.id)" :size="19" class="selected-mark chapter-check" />
          <Circle v-else :size="19" class="chapter-check" />
        </button>
      </li>
    </ul>

    <div v-if="pageCount > 1" class="chapter-pagination">
      <button type="button" class="toolbar-btn" :disabled="page === 0 || switching" @click="page--">上一页</button>
      <span class="page-indicator">{{ page + 1 }} / {{ pageCount }}</span>
      <button type="button" class="toolbar-btn" :disabled="page + 1 >= pageCount || switching" @click="page++">下一页</button>
    </div>

    <template #footer>
      <div class="archive-footer">
        <div class="archive-parameters">
          <div class="parameter">
            <span>格式</span>
            <div class="media-parameter-segments" role="group" aria-label="导出格式">
              <button
                v-for="item in formats"
                :key="item.id"
                class="segmented-option"
                type="button"
                :aria-pressed="format === item.id"
                @click="format = item.id"
              >
                {{ item.title }}
              </button>
            </div>
          </div>
        </div>
        <button
          type="button"
          class="btn-primary archive-button"
          :disabled="busy || switching || chosenCount === 0"
          @click="download"
        >
          下载（{{ chosenCount }} / {{ book.chapters.length }} 章）
        </button>
      </div>
    </template>
  </ResourcePickerFrame>
</template>

<style scoped>
.work-header {
  display: flex;
  align-items: flex-start;
  gap: 14px;
  flex-shrink: 0;
}
.book-cover {
  width: 56px;
  height: 76px;
  border-radius: 7px;
  object-fit: cover;
  border: 1px solid var(--border);
  flex-shrink: 0;
  background: var(--input-bg);
}
.work-heading {
  min-width: 0;
  flex: 1;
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
  gap: 4px 10px;
  color: var(--text-sub);
  font-size: 13px;
}
.source-link {
  margin-top: 6px;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 2px 0;
  border: 0;
  background: transparent;
  color: var(--text-assist);
  font-size: 12px;
  cursor: pointer;
}
.source-link:hover {
  color: var(--primary);
}
.book-intro {
  margin: 0;
  color: var(--text-sub);
  font-size: 13px;
  line-height: 1.55;
  white-space: pre-line;
  overflow-wrap: anywhere;
  display: -webkit-box;
  -webkit-line-clamp: 4;
  line-clamp: 4;
  -webkit-box-orient: vertical;
  overflow: hidden;
  flex-shrink: 0;
}

.source-discover-bar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 10px;
  flex-shrink: 0;
}
.discover-btn {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 6px 11px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--input-bg);
  color: var(--text-main);
  font-size: 12.5px;
  cursor: pointer;
  transition: border-color 140ms ease, background-color 140ms ease, color 140ms ease;
}
.discover-btn:hover:not(:disabled) {
  border-color: var(--primary);
  color: var(--primary);
  background: var(--hover-bg);
}
.discover-btn:disabled {
  opacity: 0.6;
  cursor: default;
}
.discover-btn--compact {
  padding: 4px 9px;
  font-size: 12px;
}
.discover-btn--cancel {
  border-color: var(--primary);
  color: var(--primary);
}
.discover-notice {
  margin: 0;
  color: var(--text-sub);
  font-size: 12px;
  line-height: 1.4;
}
.source-section__actions {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}
.confidence-badge {
  display: inline-flex;
  align-items: center;
  padding: 1px 6px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 500;
  line-height: 1.5;
}
.confidence-badge--high {
  background: var(--selection-soft);
  color: var(--primary);
}
.confidence-badge--neutral {
  background: var(--hover-bg);
  color: var(--text-sub);
}
.confidence-badge--mismatch {
  background: var(--warning-bg);
  color: var(--warning-text);
}

.source-section {
  display: grid;
  gap: 8px;
  flex-shrink: 0;
  padding: 10px 12px;
  border: 1px solid var(--border);
  border-radius: 10px;
  background: var(--input-bg);
}
.source-section__header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  font-size: 13px;
}
.source-switching {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  color: var(--text-sub);
  font-size: 12px;
}
.source-list {
  display: grid;
  gap: 7px;
}
.alt-group-header {
  display: flex;
  align-items: baseline;
  gap: 8px;
  padding-top: 2px;
}
.alt-group-header strong {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--text-main);
}
.alt-group-header small {
  font-size: 11.5px;
  color: var(--text-sub);
}
.other-candidates {
  display: grid;
  gap: 6px;
}
.other-candidates__toggle {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  justify-self: start;
  padding: 2px 4px;
  border: 0;
  background: transparent;
  color: var(--text-sub);
  font-size: 12px;
  cursor: pointer;
}
.other-candidates__toggle:hover {
  color: var(--primary);
}
.source-card {
  display: flex;
  align-items: center;
  gap: 6px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--card-bg);
  transition: border-color 140ms ease, background-color 140ms ease;
}
.source-card--active {
  border-color: var(--primary);
  background: var(--selection-soft);
}
.source-card__select {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 9px 10px;
  border: 0;
  background: transparent;
  color: var(--text-main);
  text-align: left;
  cursor: pointer;
}
.source-card__select:disabled {
  opacity: 0.7;
  cursor: default;
}
.source-card__select > svg {
  flex-shrink: 0;
  margin-top: 2px;
}
.source-card__body {
  min-width: 0;
  display: grid;
  gap: 3px;
}
.source-card__title {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 4px 8px;
}
.source-card__title strong {
  font-size: 13px;
  font-weight: 600;
}
.source-card__title small {
  color: var(--text-sub);
  font-size: 12px;
}
.source-card__meta {
  display: flex;
  flex-wrap: wrap;
  gap: 2px 6px;
  color: var(--text-assist);
  font-size: 12px;
  overflow-wrap: anywhere;
}
.source-card__open {
  flex-shrink: 0;
  display: grid;
  place-items: center;
  width: 30px;
  height: 30px;
  margin-right: 6px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--text-sub);
  cursor: pointer;
}
.source-card__open:hover {
  color: var(--primary);
  background: var(--hover-bg);
}
.source-warning {
  margin: 0;
  display: flex;
  align-items: flex-start;
  gap: 6px;
  padding: 7px 9px;
  border-radius: 7px;
  background: var(--warning-bg);
  color: var(--warning-text);
  font-size: 12px;
  line-height: 1.45;
}
.source-warning > svg {
  flex-shrink: 0;
  margin-top: 1px;
}

.chapter-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 12px;
  flex-shrink: 0;
}
.select-all {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 3px 0;
  border: 0;
  background: transparent;
  color: var(--text-main);
  font-size: 13px;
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
.select-all small {
  color: var(--text-sub);
}
.range-box {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 8px;
  font-size: 13px;
}
.range-label {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: var(--text-sub);
}
.range-label input {
  width: 112px;
  padding: 5px 8px;
  border: 1px solid var(--border);
  border-radius: 6px;
  background: var(--input-bg);
  color: var(--text-main);
  font-size: 13px;
}
.toolbar-btn {
  padding: 5px 10px;
  border: 1px solid var(--border);
  border-radius: 6px;
  background: var(--card-bg);
  color: var(--text-main);
  font-size: 12px;
  cursor: pointer;
}
.toolbar-btn:not(:disabled):hover {
  background: var(--hover-bg);
}
.toolbar-btn:disabled {
  opacity: 0.5;
  cursor: default;
}
.range-error {
  color: var(--danger);
  font-size: 12px;
}

.chapter-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: grid;
  gap: 7px;
  flex-shrink: 0;
}
.chapter-row {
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
.chapter-row:not(:disabled):hover {
  background: var(--input-bg);
}
.chapter-row[aria-pressed="true"] {
  border-color: var(--primary);
}
.chapter-row:disabled {
  cursor: default;
  color: var(--text-sub);
  background: var(--input-bg);
}
.chapter-content {
  flex: 1;
  min-width: 0;
  display: grid;
  gap: 2px;
  overflow-wrap: anywhere;
}
.chapter-content strong {
  font-size: 14px;
  font-weight: 500;
}
.chapter-content small {
  color: var(--text-sub);
  font-size: 12px;
}
.chapter-status {
  flex-shrink: 0;
  white-space: nowrap;
  color: var(--text-sub);
  font-size: 12px;
}
.chapter-check {
  flex-shrink: 0;
}
.selected-mark {
  color: var(--primary);
}
.unselected-mark {
  color: var(--text-sub);
}

.chapter-pagination {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 12px;
  flex-shrink: 0;
}
.page-indicator {
  color: var(--text-sub);
  font-size: 13px;
  font-variant-numeric: tabular-nums;
}

.archive-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  width: 100%;
}
.archive-parameters {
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
}
.archive-button {
  width: auto;
  flex-shrink: 0;
  padding-inline: 16px;
}
.spin {
  animation: book-spin 1s linear infinite;
}
@keyframes book-spin {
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
