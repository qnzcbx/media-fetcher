<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { DesktopService, type BookArchiveOptions, type BookSourceWork } from "../../mygo";
import ResourcePickerFrame from "./ResourcePickerFrame.vue";

const props = defineProps<{ book: BookSourceWork; busy: boolean; error: string }>();
const emit = defineEmits<{ close: []; archive: [value: BookArchiveOptions] }>();

const format = ref("epub");
const page = ref(0);
const range = ref("");
const rangeError = ref(false);
const selected = ref(new Set<string>());
const pageSize = 80;
const available = computed(() => props.book.chapters.filter((item) => !item.locked && item.id));
const pageCount = computed(() => Math.ceil(props.book.chapters.length / pageSize));
const rows = computed(() => props.book.chapters.slice(page.value * pageSize, (page.value + 1) * pageSize));

watch(() => props.book, () => {
  selected.value = new Set(available.value.map((item) => item.id));
  page.value = 0;
  range.value = "";
  rangeError.value = false;
  format.value = "epub";
}, { immediate: true });

function toggle(id: string) {
  if (selected.value.has(id)) selected.value.delete(id);
  else selected.value.add(id);
}

function selectRange() {
  const match = /^(\d+)(?:\s*-\s*(\d+))?$/.exec(range.value.trim());
  const start = Number(match?.[1]);
  const end = Number(match?.[2] ?? match?.[1]);
  rangeError.value = !match || start < 1 || end < start || end > props.book.chapters.length;
  if (rangeError.value) return;
  selected.value = new Set(props.book.chapters.slice(start - 1, end)
    .filter((item) => item.id && !item.locked).map((item) => item.id));
  page.value = Math.floor((start - 1) / pageSize);
}

function download() {
  if (!selected.value.size || props.busy) return;
  emit("archive", { Format: format.value, SourceID: props.book.sourceId, Revision: props.book.revision,
    ChapterIDs: available.value.filter((item) => selected.value.has(item.id)).map((item) => item.id) });
}
</script>

<template>
  <ResourcePickerFrame scroll-body @close="emit('close')" @keydown.esc.stop="emit('close')">
    <div class="book-heading">
      <img v-if="book.coverPreview" :src="book.coverPreview" alt="" />
      <h2>{{ book.title }}</h2>
      <p v-if="book.author">{{ book.author }}</p>
      <button type="button" class="btn-text" @click="DesktopService.openLocalDocumentLink(book.sourceUrl)">
        {{ book.sourceName }}
      </button>
    </div>
    <p v-if="book.description" class="book-intro">{{ book.description }}</p>
    <p v-if="error" class="error-msg" role="alert">{{ error }}</p>
    <div class="book-select">
      <button type="button" class="btn-text" @click="selected = new Set(available.map((item) => item.id))">全选</button>
      <button type="button" class="btn-text" @click="selected = new Set()">取消全选</button>
      <label>章节区间 <input v-model="range" placeholder="例如 2-12" @keydown.enter="selectRange" /></label>
      <button type="button" class="btn-text" @click="selectRange">应用</button>
      <span v-if="rangeError" role="alert">章节区间无效</span>
    </div>
    <ol class="chapters" :start="page * pageSize + 1">
      <li v-for="(row, index) in rows" :key="row.id || index">
        <label>
          <input type="checkbox" :checked="selected.has(row.id)" :disabled="row.locked || !row.id"
            @change="toggle(row.id)" />
          <span>{{ page * pageSize + index + 1 }}. {{ row.title }}</span>
          <small>{{ row.locked ? "不可访问" : row.volume }}</small>
        </label>
      </li>
    </ol>
    <div v-if="pageCount > 1" class="book-select">
      <button type="button" class="btn-text" :disabled="page === 0" @click="page--">上一页</button>
      <span>{{ page + 1 }} / {{ pageCount }}</span>
      <button type="button" class="btn-text" :disabled="page + 1 >= pageCount" @click="page++">下一页</button>
    </div>
    <template #footer>
      <div class="book-actions">
        <label>导出格式 <select v-model="format">
          <option value="epub">EPUB</option><option value="txt">TXT</option>
          <option value="md">Markdown</option><option value="docx">DOCX</option>
        </select></label>
        <button type="button" class="book-download" :disabled="busy || selected.size === 0" @click="download">
          下载（{{ selected.size }} / {{ book.chapters.length }} 章）
        </button>
      </div>
    </template>
  </ResourcePickerFrame>
</template>

<style scoped>
.book-heading { display: flex; align-items: baseline; flex-wrap: wrap; gap: 8px 16px; }
.book-heading img { width: 52px; height: 72px; border-radius: 6px; object-fit: contain; align-self: center; }
.book-heading h2, .book-heading p { margin: 0; }
.book-heading p, .book-intro, .chapters small { color: var(--text-assist); }
.book-intro { overflow-wrap: anywhere; }
.book-select, .book-actions { display: flex; align-items: center; flex-wrap: wrap; gap: 8px 12px; }
.book-actions { justify-content: space-between; width: 100%; }
.book-select input, select {
  max-width: 130px; padding: 5px 7px; border: 1px solid var(--border);
  border-radius: 6px; background: var(--input-bg); color: var(--text-main);
}
.chapters { padding: 0; list-style: none; }
.chapters label { display: flex; gap: 9px; align-items: baseline; padding: 8px 0; border-bottom: 1px solid var(--border); }
.chapters span { flex: 1; min-width: 0; overflow-wrap: anywhere; }
.chapters input { flex: none; accent-color: var(--primary); }
.book-download { padding: 8px 16px; border: 1px solid var(--border); border-radius: 8px; background: var(--selection-bg); color: var(--selection-text); }
.book-download:disabled { opacity: .6; }
</style>
