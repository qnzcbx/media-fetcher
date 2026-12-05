<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from "vue";
import { PanelLeft, PanelLeftClose, SlidersHorizontal } from "@lucide/vue";
import { PopoverContent, PopoverPortal, PopoverRoot, PopoverTrigger } from "reka-ui";
import { DesktopService, type LocalDocument, type LocalBook } from "../../mygo";

const props = defineProps<{ token: string; epub: boolean }>();
const emit = defineEmits<{ external: [] }>();
const work = ref<LocalDocument>();
const book = ref<LocalBook>();
const bookChapter = ref(0);
const bookLoading = ref(false);
const bookError = ref("");
const bookProgress = ref(0);
let bookRequest = 0;
let positionTimer: ReturnType<typeof setTimeout> | undefined;
let restoreLayout: ResizeObserver | undefined;
let readingBlocks: HTMLElement[] = [];
const linearChapter = computed(() => {
  const order = book.value?.readingOrder ?? [];
  let position = 0;
  while (position + 1 < order.length && order[position + 1] <= bookChapter.value) position++;
  return position;
});
const previousChapter = computed(() => {
  const order = book.value?.readingOrder;
  if (!order || bookChapter.value <= order[0]) return undefined;
  return order[order[linearChapter.value] === bookChapter.value ? linearChapter.value - 1 : linearChapter.value];
});
const nextBookChapter = computed(() => book.value?.readingOrder.find((index) => index > bookChapter.value));
const blockSelector = "h1,h2,h3,h4,h5,h6,p,li,pre,figure,table,hr";
const positionsKey = "media-fetcher.reader-positions.v1";

type ReadingPosition = { chapter: number; fraction: number; updated: number; block?: number; offset?: number };

function positions(): Record<string, ReadingPosition> {
  try {
    const data: unknown = JSON.parse(localStorage.getItem(positionsKey) ?? "{}");
    return data && typeof data === "object" && !Array.isArray(data)
      ? data as Record<string, ReadingPosition> : {};
  } catch {
    return {};
  }
}

function recordBookPosition(persist = true) {
  const current = book.value;
  const scroll = readerScroll.value;
  if (!current || !scroll || bookLoading.value || !work.value) return;
  const distance = scroll.scrollHeight - scroll.clientHeight;
  const fraction = distance > 0 ? Math.max(0, Math.min(1, scroll.scrollTop / distance)) : 0;
  const awaitingImage = distance <= 0 && Array.from(contents.value?.querySelectorAll("img") ?? []).some((img) => !img.complete);
  bookProgress.value = Math.round((linearChapter.value + (distance <= 0 && !awaitingImage ? 1 : fraction)) * 100 / current.readingOrder.length);
  if (!persist) return;
  try {
    const position: ReadingPosition = { chapter: bookChapter.value, fraction, updated: Date.now() };
    if (scroll.scrollTop > 0) {
      const line = scroll.getBoundingClientRect().top + readingInset;
      const index = readingBlocks.findIndex((block) => block.getBoundingClientRect().bottom > line);
      const rect = readingBlocks[index]?.getBoundingClientRect();
      if (rect?.height) {
        position.block = index;
        position.offset = (line - rect.top) / rect.height;
      }
    }
    const entries = positions();
    entries[current.positionKey] = position;
    const recent = Object.entries(entries).filter(([, entry]) => Number.isFinite(entry?.updated))
      .sort((a, b) => b[1].updated - a[1].updated).slice(0, 100);
    localStorage.setItem(positionsKey, JSON.stringify(Object.fromEntries(recent)));
  } catch {
    // 本地存储不可用时仍允许阅读。
  }
}

function stopBookRestore() {
  restoreLayout?.disconnect();
  restoreLayout = undefined;
}

async function loadBookChapter(index: number, anchor = "", saved?: ReadingPosition, outlineID = "") {
  if (!book.value || index < 0 || index >= book.value.chapterCount) return;
  recordBookPosition();
  stopBookRestore();
  clearTimeout(positionTimer);
  const request = ++bookRequest;
  const token = props.token;
  bookLoading.value = true;
  bookError.value = "";
  linkError.value = false;
  try {
    const doc = work.value && index === bookChapter.value
      ? work.value : await DesktopService.readLocalBookChapter(token, index);
    if (request !== bookRequest || token !== props.token) return;
    work.value = doc;
    bookChapter.value = index;
    await nextTick();
    if (request !== bookRequest || token !== props.token) return;
    const scroll = readerScroll.value;
    readingBlocks = Array.from(contents.value?.querySelectorAll<HTMLElement>(blockSelector) ?? []);
    if (scroll) {
      const fraction = saved && Number.isFinite(saved.fraction) ? Math.max(0, Math.min(1, saved.fraction)) : 0;
      scroll.scrollTop = Math.max(0, scroll.scrollHeight - scroll.clientHeight) * fraction;
      const target = anchor ? contents.value?.querySelector<HTMLElement>("#" + CSS.escape(anchor))
        : Number.isInteger(saved?.block) ? readingBlocks[saved?.block ?? -1] : undefined;
      if (target) {
        const offset = saved && Number.isFinite(saved.offset) ? Math.max(-1, Math.min(1, saved.offset ?? 0)) : 0;
        const restore = () => {
          if (request !== bookRequest || token !== props.token) return;
          const rect = target.getBoundingClientRect();
          scroll.scrollTop += rect.top + rect.height * offset - scroll.getBoundingClientRect().top - readingInset;
        };
        restore();
        if (contents.value) {
          restoreLayout = new ResizeObserver(restore);
          restoreLayout.observe(contents.value);
        }
      }
    }
    activeChapter.value = outlineID || book.value?.contents.find((item) => item.chapter === index && (!anchor || item.anchor === anchor))?.id
      || book.value?.contents.find((item) => item.chapter === index)?.id || "";
    keepChapterVisible();
  } catch (reason) {
    if (request !== bookRequest || token !== props.token) return;
    const message = reason instanceof Error ? reason.message : String(reason || "无法读取此章节");
    if (work.value) bookError.value = message;
    else error.value = message;
  } finally {
    if (request === bookRequest && token === props.token) {
      bookLoading.value = false;
      recordBookPosition();
    }
  }
}
const error = ref("");
const linkError = ref(false);
const contents = ref<HTMLElement>();
const readerScroll = ref<HTMLElement>();
const outlineScroll = ref<HTMLElement>();
const outlineToggle = ref<HTMLButtonElement>();
const descriptionRef = ref<HTMLElement>();
const descriptionExpanded = ref(false);
const descriptionOverflow = ref(false);
const outlineOpen = ref(false);
const activeChapter = ref("");
const font = ref(17);
const leading = ref(1.8);
const width = ref(680);
const chapters = computed(() => book.value?.contents
  ?? ((work.value?.sections.length ?? 0) > 1 ? work.value?.sections ?? [] : []));
let headings: HTMLElement[] = [];
let scrollFrame = 0;
let outlineManualUntil = 0;
let outlineTarget: number | undefined;
let chapterJump: { id: string; top: number } | undefined;
const readingInset = 18;

watch(() => props.token, async (token, _, onCleanup) => {
  let current = true;
  onCleanup(() => { current = false; bookRequest++; stopBookRestore(); clearTimeout(positionTimer); });
  error.value = "";
  work.value = undefined;
  book.value = undefined;
  bookChapter.value = 0;
  bookProgress.value = 0;
  bookError.value = "";
  bookLoading.value = false;
  descriptionExpanded.value = false;
  descriptionOverflow.value = false;
  outlineOpen.value = false;
  try {
    if (props.epub) {
      const metadata = await DesktopService.openLocalBook(token);
      if (!current) return;
      book.value = metadata;
      const saved = positions()[metadata.positionKey];
      const restored = Number.isInteger(saved?.chapter) && saved.chapter >= 0 && saved.chapter < metadata.chapterCount;
      await loadBookChapter(restored ? saved.chapter : metadata.readingOrder[0], "", restored ? saved : undefined);
      return;
    }
    const doc = await DesktopService.readLocalDocument(token);
    if (current) work.value = doc;
  } catch (reason) {
    if (current) error.value = reason instanceof Error ? reason.message : String(reason || "无法读取作品");
  }
}, { immediate: true });

watch([chapters, contents, readerScroll], ([sections, body, scroll], _, onCleanup) => {
  if (book.value) return;
  const ids = new Set(sections.map((section) => section.id));
  headings = Array.from(body?.querySelectorAll<HTMLElement>("[id]") ?? []).filter((node) => ids.has(node.id));
  activeChapter.value = headings[0]?.id ?? "";
  chapterJump = undefined;
  if (!body || !scroll || !headings.length) return;
  const resize = new ResizeObserver(queueChapterSync);
  resize.observe(body);
  resize.observe(scroll);
  onCleanup(() => resize.disconnect());
}, { flush: "post" });

function measureDescriptionOverflow() {
  const el = descriptionRef.value;
  if (!el || !book.value?.description) {
    descriptionOverflow.value = false;
    return;
  }
  if (descriptionExpanded.value) {
    const lineHeight = parseFloat(getComputedStyle(el).lineHeight) || 24;
    const stillOverflows = el.scrollHeight > lineHeight * 5 + 2;
    descriptionOverflow.value = stillOverflows;
    if (!stillOverflows) descriptionExpanded.value = false;
    return;
  }
  descriptionOverflow.value = el.scrollHeight > el.clientHeight + 1;
}

watch(
  [descriptionRef, () => book.value?.description, descriptionExpanded, bookChapter],
  ([el], _, onCleanup) => {
    measureDescriptionOverflow();
    if (!el) return;
    const resize = new ResizeObserver(() => measureDescriptionOverflow());
    resize.observe(el);
    onCleanup(() => resize.disconnect());
  },
  { flush: "post" },
);

onBeforeUnmount(() => {
  recordBookPosition();
  bookRequest++;
  stopBookRestore();
  clearTimeout(positionTimer);
  cancelAnimationFrame(scrollFrame);
});

function keepChapterVisible() {
  const list = outlineScroll.value;
  if (!list || performance.now() < outlineManualUntil) return;
  const selected = list.querySelector<HTMLElement>('[aria-current="location"]');
  if (!selected) return;
  const frame = list.getBoundingClientRect();
  const item = selected.getBoundingClientRect();
  const delta = item.top < frame.top ? item.top - frame.top - 6
    : item.bottom > frame.bottom ? item.bottom - frame.bottom + 6 : 0;
  if (delta !== 0) {
    list.scrollTop += delta;
    outlineTarget = list.scrollTop;
  }
}

function onOutlineScroll() {
  const top = outlineScroll.value?.scrollTop;
  if (top !== undefined && outlineTarget !== undefined && Math.abs(top - outlineTarget) <= 1) {
    outlineTarget = undefined;
    return;
  }
  outlineTarget = undefined;
  outlineManualUntil = performance.now() + 1400;
}

function queueChapterSync() {
  if (scrollFrame) return;
  scrollFrame = requestAnimationFrame(() => {
    scrollFrame = 0;
    if (book.value) {
      recordBookPosition(false);
      clearTimeout(positionTimer);
      positionTimer = setTimeout(recordBookPosition, 200);
      return;
    }
    const scroll = readerScroll.value;
    if (!scroll || !headings.length) return;
    if (chapterJump && Math.abs(scroll.scrollTop - chapterJump.top) <= 1) {
      keepChapterVisible();
      return;
    }
    chapterJump = undefined;
    const line = scroll.getBoundingClientRect().top + readingInset + 6;
    let current = headings[0];
    for (const heading of headings) {
      if (heading.getBoundingClientRect().top > line) break;
      current = heading;
    }
    if (scroll.scrollTop > 0 && scroll.scrollHeight - scroll.clientHeight - scroll.scrollTop <= 1) {
      current = headings[headings.length - 1];
    }
    activeChapter.value = current.id;
    void nextTick(keepChapterVisible);
  });
}

function chapter(id: string) {
  if (book.value) {
    const item = book.value.contents.find((entry) => entry.id === id);
    if (item) void loadBookChapter(item.chapter, item.anchor, undefined, id);
    return;
  }
  const scroll = readerScroll.value;
  const heading = headings.find((node) => node.id === id);
  if (!scroll || !heading) return;
  scroll.scrollTop += heading.getBoundingClientRect().top - scroll.getBoundingClientRect().top - readingInset;
  chapterJump = { id, top: scroll.scrollTop };
  activeChapter.value = id;
}

function readingAnchor(scroll: HTMLElement) {
  const body = contents.value;
  if (!body || scroll.scrollTop <= 0) return;
  const viewport = scroll.getBoundingClientRect();
  const y = viewport.top + readingInset;
  const x = body.getBoundingClientRect().left + parseFloat(getComputedStyle(body).paddingLeft) + 8;
  // 以正文当前可见文字为锚点，目录展开导致长段落重新折行时仍停留在原文附近。
  const caret = document.caretRangeFromPoint(x, y + readingInset);
  if (caret?.startContainer.nodeType === Node.TEXT_NODE && body.contains(caret.startContainer)) {
    const rect = caret.getBoundingClientRect();
    if (rect.height && rect.bottom > viewport.top && rect.top < y + readingInset) {
      return () => caret.getBoundingClientRect().top - rect.top;
    }
  }
  const blocks = body.querySelectorAll(blockSelector);
  const block = Array.from(blocks).find((node) => node.getBoundingClientRect().bottom > y);
  if (!block) return;
  const rect = block.getBoundingClientRect();
  const fraction = rect.height > 0 ? Math.max(0, (y - rect.top) / rect.height) : 0;
  return () => {
    const next = block.getBoundingClientRect();
    return next.top - rect.top + (next.height - rect.height) * fraction;
  };
}

async function setOutline(open: boolean, restoreFocus = false) {
  if (open === outlineOpen.value) return;
  const scroll = readerScroll.value;
  const restore = scroll ? readingAnchor(scroll) : undefined;
  outlineOpen.value = open;
  await nextTick();
  if (scroll && restore) scroll.scrollTop += restore();
  if (open) {
    outlineManualUntil = 0;
    outlineTarget = undefined;
    keepChapterVisible();
  } else if (restoreFocus) {
    outlineToggle.value?.focus({ preventScroll: true });
  }
  queueChapterSync();
}

function dismissOutline(event: KeyboardEvent) {
  if (outlineOpen.value) {
    event.stopPropagation();
    void setOutline(false, true);
  }
}
async function link(event: MouseEvent) {
  if (!(event.target instanceof Element)) return;
  const anchor = event.target.closest("a");
  if (!anchor) return;
  event.preventDefault();
  if (book.value && anchor.dataset.readerChapter !== undefined) {
    await loadBookChapter(Number(anchor.dataset.readerChapter), anchor.dataset.readerAnchor);
    return;
  }
  const url = anchor.dataset.readerLink;
  if (!url) return;
  linkError.value = false;
  try {
    await DesktopService.openLocalDocumentLink(url);
  } catch {
    linkError.value = true;
  }
}
</script>

<template>
  <Teleport v-if="chapters.length" to="#local-reader-outline-tools">
    <button ref="outlineToggle" class="viewer-command viewer-icon reader-outline-toggle"
      type="button" title="目录" aria-label="目录" :aria-expanded="outlineOpen"
      aria-controls="local-reader-outline" @click="setOutline(!outlineOpen)" @keydown.esc="dismissOutline">
      <PanelLeft :size="18" />
    </button>
  </Teleport>
  <Teleport v-if="work" to="#local-reader-tools">
    <PopoverRoot>
      <PopoverTrigger class="viewer-command viewer-icon" type="button" title="阅读设置" aria-label="阅读设置"><SlidersHorizontal :size="17" /></PopoverTrigger>
      <PopoverPortal>
        <PopoverContent class="reader-popover reader-settings" align="end" :side-offset="7">
          <label>字号 <output>{{ font }} px</output><input v-model.number="font" type="range" min="14" max="26" /></label>
          <label>行高 <output>{{ leading }}</output><input v-model.number="leading" type="range" min="1.4" max="2.4" step="0.1" /></label>
          <label>正文宽度 <output>{{ width }} px</output><input v-model.number="width" type="range" min="480" max="900" step="20" /></label>
        </PopoverContent>
      </PopoverPortal>
    </PopoverRoot>
  </Teleport>
  <div v-if="error" class="viewer-empty" role="alert">
    {{ error }}
    <button class="viewer-command" type="button" @click="emit('external')">使用系统程序打开</button>
  </div>
  <div v-else-if="!work" class="viewer-empty" role="status">正在读取作品…</div>
  <div v-else class="reader-layout" @keydown.esc="dismissOutline">
    <aside v-if="outlineOpen" id="local-reader-outline" class="reader-outline" aria-labelledby="reader-outline-title">
      <header class="reader-outline-header">
        <h2 id="reader-outline-title">目录</h2>
        <button class="viewer-command viewer-icon" type="button" title="收起目录" aria-label="收起目录" @click="setOutline(false, true)">
          <PanelLeftClose :size="17" />
        </button>
      </header>
      <nav ref="outlineScroll" class="reader-outline-list themed-scrollbar" aria-label="章节" @scroll.passive="onOutlineScroll">
        <ol>
          <li v-for="section in chapters" :key="section.id">
            <button type="button" :title="section.title" :aria-current="section.id === activeChapter ? 'location' : undefined"
              :style="{ paddingInlineStart: (10 + (section.level - 1) * 12) + 'px' }" @click="chapter(section.id)">
              <span>{{ section.title }}</span>
            </button>
          </li>
        </ol>
      </nav>
    </aside>
    <div class="reader-main">
    <section ref="readerScroll" class="reader-scroll themed-scrollbar" aria-label="作品正文" tabindex="0"
      :aria-busy="bookLoading" @scroll.passive="queueChapterSync" @wheel.passive="stopBookRestore"
      @touchstart.passive="stopBookRestore" @pointerdown="stopBookRestore" @keydown="stopBookRestore"
      @load.capture="queueChapterSync">
      <header v-if="book && bookChapter === book.readingOrder[0]" class="reader-book-heading">
        <img v-if="book.cover" :src="book.cover" alt="" />
        <div class="reader-book-meta">
          <h1>{{ book.title }}</h1>
          <p v-if="book.author" class="reader-book-author">{{ book.author }}</p>
          <p
            v-if="book.description"
            ref="descriptionRef"
            class="reader-book-description"
            :class="{ 'is-collapsed': !descriptionExpanded }"
          >{{ book.description }}</p>
          <button
            v-if="book.description && descriptionOverflow"
            type="button"
            class="reader-description-toggle"
            :aria-expanded="descriptionExpanded"
            @click="descriptionExpanded = !descriptionExpanded"
          >{{ descriptionExpanded ? "收起" : "展开简介" }}</button>
        </div>
      </header>
      <p v-if="bookError" class="viewer-action-error" role="alert">{{ bookError }}</p>
      <p v-if="linkError" class="viewer-action-error" role="alert">无法打开链接</p>
      <!-- HTML 由 Go 白名单清理。图片只有当前文档登记的本地资源。 -->
      <article ref="contents" class="reader-body" :style="{ '--reading-width': width + 'px', fontSize: font + 'px', lineHeight: leading }"
        @click="link" @auxclick.prevent v-html="work.html" />
    </section>
    <nav v-if="book" class="reader-book-nav" aria-label="电子书阅读进度">
      <button class="viewer-command" type="button" :disabled="previousChapter === undefined || bookLoading"
        @click="previousChapter !== undefined && loadBookChapter(previousChapter)">上一章</button>
      <span>{{ linearChapter + 1 }} / {{ book.readingOrder.length }} · {{ bookProgress }}%</span>
      <button class="viewer-command" type="button" :disabled="nextBookChapter === undefined || bookLoading"
        @click="nextBookChapter !== undefined && loadBookChapter(nextBookChapter)">下一章</button>
    </nav>
    </div>
  </div>
</template>

<style scoped>
.reader-layout { position: relative; display: flex; flex: 1; min-height: 0; }
.reader-main { flex: 1; min-width: 0; min-height: 0; display: flex; flex-direction: column; }
.reader-scroll { flex: 1; min-width: 0; min-height: 0; overflow: auto; }
.reader-outline-toggle[aria-expanded="true"] {
  background: var(--selection-soft);
  color: var(--text-main);
}
.reader-outline {
  display: flex;
  flex: 0 0 clamp(240px, 26vw, 272px);
  flex-direction: column;
  min-width: 0;
  background: var(--card-bg);
  border-inline-end: 1px solid var(--border);
}
.reader-outline-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 9px 10px 7px 18px;
}
.reader-outline-header h2 { margin: 0; font-size: 14px; font-weight: 600; }
.reader-outline-list { flex: 1; min-height: 0; overflow: auto; overscroll-behavior: contain; padding: 0 5px 9px 8px; }
.reader-outline-list ol { margin: 0; padding: 0; list-style: none; }
.reader-outline-list button {
  width: 100%;
  padding: 7px 8px;
  color: var(--text-assist);
  background: transparent;
  border: 0;
  border-radius: 7px;
  text-align: start;
  font: inherit;
  font-size: 13px;
  line-height: 1.45;
  cursor: pointer;
}
.reader-outline-list button span {
  display: -webkit-box;
  overflow: hidden;
  overflow-wrap: anywhere;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
}
.reader-outline-list button:hover { color: var(--text-main); background: var(--hover-bg); }
.reader-outline-list button[aria-current="location"] { color: var(--selection-text); background: var(--selection-bg); }
.reader-outline-list button:focus-visible { outline: 2px solid var(--focus-ring); outline-offset: -2px; }
@media (prefers-reduced-motion: no-preference) {
  .reader-outline-header, .reader-outline-list { animation: reader-outline-enter 190ms ease-out both; }
}
@keyframes reader-outline-enter {
  from { opacity: 0; transform: translateX(-5px); }
  to { opacity: 1; transform: translateX(0); }
}
@media (max-width: 800px) {
  .reader-outline {
    position: absolute;
    inset: 0 auto 0 0;
    z-index: 5;
    width: min(272px, 76vw);
    box-shadow: 8px 0 24px var(--shadow-color);
  }
}
.reader-body {
  --reader-gutter: clamp(16px, 4vw, 42px);
  box-sizing: border-box;
  width: min(calc(var(--reading-width) + var(--reader-gutter) * 2), 100%);
  margin: 0 auto;
  padding: 30px var(--reader-gutter) 76px;
  overflow-wrap: anywhere;
}
.reader-body :deep(p) { margin: 0 0 1.1em; white-space: pre-wrap; }
.reader-body :deep(h1), .reader-body :deep(h2), .reader-body :deep(h3), .reader-body :deep(h4), .reader-body :deep(h5), .reader-body :deep(h6) {
  line-height: 1.35; margin: 1.6em 0 .65em; scroll-margin: 18px; font-weight: 650;
}
.reader-body :deep(h1) { font-size: 1.65em; }
.reader-body :deep(h2) { font-size: 1.36em; }
.reader-body :deep(h3) { font-size: 1.16em; }
.reader-body :deep(div > h1:first-child), .reader-body :deep(article > h1:first-child) { margin-top: 0; }
.reader-body :deep(img) { display: block; max-width: 100%; height: auto; margin: 14px auto; border-radius: 6px; }
.reader-body :deep(a[data-reader-link]), .reader-body :deep(a[data-reader-chapter]) { color: inherit; text-decoration: underline; text-decoration-color: var(--primary-hover); text-underline-offset: .18em; }
.reader-body :deep(blockquote) { border-left: 2px solid var(--border); margin: 1em 0; padding: .15em 0 .15em 1em; color: var(--text-assist); }
.reader-body :deep(blockquote p:last-child) { margin-bottom: 0; }
.reader-body :deep(ul), .reader-body :deep(ol) { margin: .7em 0 1.1em; padding-inline-start: 1.5em; }
.reader-body :deep(hr) { border: 0; border-top: 1px solid var(--border); margin: 1.7em 0; }
.reader-body :deep(pre) { white-space: pre-wrap; background: var(--input-bg); padding: 10px; border-radius: 7px; }
.reader-body :deep(figure) { margin: 1em 0; }
.reader-book-heading {
  max-width: 680px;
  margin: 28px auto 0;
  padding: 0 24px;
  display: flex;
  gap: 20px;
  align-items: flex-start;
}
.reader-book-heading img { width: min(22vw, 112px); max-height: 160px; object-fit: contain; flex-shrink: 0; }
.reader-book-meta { flex: 1; min-width: 0; }
.reader-book-heading h1 { margin: 0; font-size: 1.45rem; }
.reader-book-heading p { color: var(--text-assist); overflow-wrap: anywhere; }
.reader-book-author { margin: 6px 0 0; font-size: 14px; }
.reader-book-description {
  margin: 8px 0 0;
  font-size: 14px;
  line-height: 1.65;
  white-space: pre-line;
}
.reader-book-description.is-collapsed {
  display: -webkit-box;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 5;
  overflow: hidden;
}
.reader-description-toggle {
  display: inline-flex;
  align-items: center;
  margin-top: 6px;
  padding: 2px 8px;
  margin-inline-start: -8px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--primary-hover);
  font: inherit;
  font-size: 13px;
  font-weight: 500;
  line-height: 1.5;
  cursor: pointer;
  transition: background-color 0.16s ease, color 0.16s ease;
}
.reader-description-toggle:hover {
  background: var(--hover-bg);
  color: var(--text-main);
}
.reader-description-toggle:focus-visible {
  outline: 2px solid var(--focus-ring);
  outline-offset: 1px;
}
.reader-book-nav {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 14px;
  padding: 7px 16px;
  border-top: 1px solid var(--border);
  color: var(--text-assist);
  font-size: 13px;
}
.reader-body :deep(table) { display: block; overflow-x: auto; border-collapse: collapse; }
.reader-body :deep(th), .reader-body :deep(td) { border: 1px solid var(--border); padding: 4px 8px; }
.reader-body :deep(figcaption) { color: var(--text-assist); font-size: .9em; text-align: center; }
</style>

<style>
.reader-popover { z-index: 20; color: var(--text-main); background: var(--card-bg); border: 1px solid var(--border); border-radius: 10px; box-shadow: 0 8px 24px var(--shadow-color); }
.reader-settings { width: min(220px, calc(100vw - 24px)); display: grid; gap: 9px; padding: 12px; }
.reader-settings label { display: grid; grid-template-columns: 1fr auto; font-size: 13px; }
.reader-settings input { grid-column: span 2; width: 100%; margin: 4px 0; accent-color: var(--primary-hover); }
.reader-settings output { color: var(--text-assist); }
</style>
