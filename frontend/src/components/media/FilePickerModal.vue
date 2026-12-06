<script setup lang="ts">
import { computed, ref, watch } from "vue";
import {
  ArrowLeft,
  Check,
  ChevronRight,
  Download,
  File,
  FileArchive,
  FileAudio,
  FileImage,
  FileText,
  FileVideo,
  Folder,
  KeyRound,
  LogIn,
  X,
} from "@lucide/vue";
import BrandIcon from "../icons/BrandIcon.vue";
import { listShareDirectory } from "../../api/media";
import type {
  FileDownloadOptions,
  FileItem,
  FileSelection,
  MediaInfoResponse,
} from "../../mygo";
import { formatFileSize } from "../../utils/fileMetadata";
import { parseErrorMessage } from "../../utils/parseError";

interface BreadcrumbNode {
  id: string;
  name: string;
}

interface DirCacheEntry {
  items: FileItem[];
  total: number;
  page: number;
  hasMore: boolean;
}

interface SelectedEntry {
  selection: FileSelection;
  size: number;
}

const props = defineProps<{
  media: MediaInfoResponse;
  passcode: string;
  busy: boolean;
  parsing: boolean;
  error: string;
  isLoggedIn: boolean;
}>();

const emit = defineEmits<{
  close: [];
  submitPasscode: [code: string];
  login: [];
  download: [options: FileDownloadOptions];
}>();

const share = computed(() => props.media.fileShare!);
const rootId = computed(() => share.value.rootId || "0");

const passcodeInput = ref(props.passcode || "");
const lastRejectedPasscode = ref("");
const useTempTransfer = ref(true);
const autoExtract = ref(false);

const breadcrumbs = ref<BreadcrumbNode[]>([{ id: rootId.value, name: "根目录" }]);
const dirCache = ref<Map<string, DirCacheEntry>>(new Map());
const loadingDir = ref(false);
const loadingMore = ref(false);
const dirError = ref("");
const selectedMap = ref<Map<string, SelectedEntry>>(new Map());

const currentDir = computed(() => breadcrumbs.value[breadcrumbs.value.length - 1] ?? { id: rootId.value, name: "根目录" });
const currentEntry = computed<DirCacheEntry>(() => {
  const cached = dirCache.value.get(currentDir.value.id);
  if (cached) return cached;
  if (currentDir.value.id === rootId.value) {
    return {
      items: share.value.items ?? [],
      total: share.value.total ?? (share.value.items?.length ?? 0),
      page: 1,
      hasMore: Boolean(share.value.hasMore),
    };
  }
  return { items: [], total: 0, page: 1, hasMore: false };
});

watch(
  () => [props.media.id, share.value.needsPasscode, share.value.items, props.passcode] as const,
  ([, needsPasscode, items, code], prev) => {
    const shareChanged = !prev || prev[0] !== props.media.id || prev[1] !== needsPasscode;
    if (code && code !== passcodeInput.value) {
      passcodeInput.value = code;
    }
    if (needsPasscode && share.value.passcodeError && passcodeInput.value.trim()) {
      lastRejectedPasscode.value = passcodeInput.value.trim();
    }
    if (shareChanged) {
      breadcrumbs.value = [{ id: rootId.value, name: "根目录" }];
      selectedMap.value = new Map();
      dirError.value = "";
      useTempTransfer.value = true;
      autoExtract.value = false;
    }
    const nextCache = new Map<string, DirCacheEntry>();
    nextCache.set(rootId.value, {
      items: items ?? [],
      total: share.value.total ?? (items?.length ?? 0),
      page: 1,
      hasMore: Boolean(share.value.hasMore),
    });
    dirCache.value = nextCache;
  },
  { immediate: true },
);

const platformLabel = computed(() => (share.value.siteId === "quark" ? "夸克网盘" : share.value.siteId));

const accessBadge = computed(() => {
  if (share.value.needsPasscode) return { label: "需要提取码", tone: "warning" };
  if (!props.isLoggedIn || share.value.needsLogin) return { label: "未登录 · 仅浏览", tone: "neutral" };
  return { label: "已登录 · 可下载", tone: "success" };
});

const canSubmitPasscode = computed(() => {
  const trimmed = passcodeInput.value.trim();
  return Boolean(trimmed) && !props.parsing && trimmed !== lastRejectedPasscode.value;
});

const handleSubmitPasscode = () => {
  const trimmed = passcodeInput.value.trim();
  if (!trimmed || props.parsing || trimmed === lastRejectedPasscode.value) return;
  emit("submitPasscode", trimmed);
};

const fetchDirectory = async (parentId: string, page: number, append: boolean) => {
  dirError.value = "";
  if (append) loadingMore.value = true;
  else loadingDir.value = true;
  try {
    const res = await listShareDirectory(
      props.media.sourceUrl || share.value.sourceUrl,
      props.media.usedAccountId || "",
      props.passcode || passcodeInput.value.trim(),
      parentId,
      page,
    );
    const prev = append ? dirCache.value.get(parentId)?.items ?? [] : [];
    const merged = [...prev];
    const seen = new Set(prev.map((item) => item.id));
    for (const item of res.items ?? []) {
      if (!seen.has(item.id)) {
        seen.add(item.id);
        merged.push(item);
      }
    }
    const nextCache = new Map(dirCache.value);
    nextCache.set(parentId, {
      items: merged,
      total: res.total,
      page: res.page,
      hasMore: res.hasMore,
    });
    dirCache.value = nextCache;
  } catch (e: unknown) {
    dirError.value = parseErrorMessage(e);
  } finally {
    loadingDir.value = false;
    loadingMore.value = false;
  }
};

const enterDirectory = async (item: FileItem) => {
  if (item.kind !== "directory" || loadingDir.value) return;
  breadcrumbs.value = [...breadcrumbs.value, { id: item.id, name: item.name }];
  if (!dirCache.value.has(item.id)) {
    await fetchDirectory(item.id, 1, false);
  }
};

const navigateBreadcrumb = async (index: number) => {
  if (index < 0 || index >= breadcrumbs.value.length - 1 || loadingDir.value) return;
  breadcrumbs.value = breadcrumbs.value.slice(0, index + 1);
  const targetId = breadcrumbs.value[index].id;
  if (!dirCache.value.has(targetId)) {
    await fetchDirectory(targetId, 1, false);
  }
};

const goUpDirectory = () => {
  if (breadcrumbs.value.length <= 1) return;
  void navigateBreadcrumb(breadcrumbs.value.length - 2);
};

const loadMore = () => {
  if (loadingMore.value || !currentEntry.value.hasMore) return;
  void fetchDirectory(currentDir.value.id, currentEntry.value.page + 1, true);
};

const buildRelativePath = (item: FileItem): string => {
  if (item.relativePath) return item.relativePath;
  const prefix = breadcrumbs.value
    .slice(1)
    .map((node) => node.name)
    .filter(Boolean);
  return [...prefix, item.name].join("/");
};

const toggleItem = (item: FileItem) => {
  const next = new Map(selectedMap.value);
  if (next.has(item.id)) {
    next.delete(item.id);
  } else {
    next.set(item.id, {
      selection: {
        id: item.id,
        parentId: item.parentId || currentDir.value.id,
        kind: item.kind,
        name: item.name,
        relativePath: buildRelativePath(item),
      },
      size: item.size,
    });
  }
  selectedMap.value = next;
};

const allCurrentSelected = computed(() => {
  const items = currentEntry.value.items;
  return items.length > 0 && items.every((item) => selectedMap.value.has(item.id));
});

const toggleSelectAllCurrent = () => {
  const items = currentEntry.value.items;
  if (!items.length) return;
  const next = new Map(selectedMap.value);
  if (allCurrentSelected.value) {
    for (const item of items) next.delete(item.id);
  } else {
    for (const item of items) {
      next.set(item.id, {
        selection: {
          id: item.id,
          parentId: item.parentId || currentDir.value.id,
          kind: item.kind,
          name: item.name,
          relativePath: buildRelativePath(item),
        },
        size: item.size,
      });
    }
  }
  selectedMap.value = next;
};

const selectionStats = computed(() => {
  let files = 0;
  let folders = 0;
  let knownBytes = 0;
  let hasUnknownSize = false;
  for (const entry of selectedMap.value.values()) {
    if (entry.selection.kind === "directory") {
      folders++;
      hasUnknownSize = true;
    } else {
      files++;
      if (entry.size >= 0) knownBytes += entry.size;
      else hasUnknownSize = true;
    }
  }
  return { total: files + folders, files, folders, knownBytes, hasUnknownSize };
});

const selectionSummaryText = computed(() => {
  const { total, files, folders, knownBytes, hasUnknownSize } = selectionStats.value;
  if (total === 0) return "请选择要下载的文件或文件夹";
  const parts: string[] = [];
  if (files > 0) parts.push(`${files} 个文件`);
  if (folders > 0) parts.push(`${folders} 个文件夹`);
  const sizePart =
    files > 0 && (knownBytes > 0 || !hasUnknownSize)
      ? ` · ${hasUnknownSize ? "已知大小 " : ""}${formatFileSize(knownBytes)}`
      : folders > 0
        ? " · 文件夹大小将在展开后统计"
        : "";
  return `已选 ${parts.join("、")}${sizePart}`;
});

const itemSizeText = (item: FileItem) => {
  if (item.kind === "directory") return "文件夹";
  if (item.size < 0) return "未知大小";
  return formatFileSize(item.size);
};

const resolveFileIcon = (item: FileItem) => {
  if (item.kind === "directory") return Folder;
  const ext = (item.extension || item.name.split(".").pop() || "").toLowerCase();
  if (["zip", "rar", "7z", "tar", "gz", "bz2", "xz"].includes(ext)) return FileArchive;
  if (["mp4", "mkv", "mov", "webm", "m4v", "avi"].includes(ext)) return FileVideo;
  if (["mp3", "flac", "wav", "m4a", "aac", "ogg", "opus"].includes(ext)) return FileAudio;
  if (["jpg", "jpeg", "png", "webp", "gif", "bmp", "avif"].includes(ext)) return FileImage;
  if (["pdf", "txt", "md", "docx", "doc", "epub"].includes(ext)) return FileText;
  return File;
};

const handleDownload = () => {
  if (selectionStats.value.total === 0 || props.busy || share.value.needsPasscode) return;
  emit("download", {
    passcode: props.passcode || passcodeInput.value.trim(),
    selections: [...selectedMap.value.values()].map((entry) => entry.selection),
    confirmTransfer: useTempTransfer.value,
    cleanupTempTransfer: useTempTransfer.value,
    transferDirName: useTempTransfer.value ? "MFetch 临时转存" : "MFetch 转存",
    autoExtract: autoExtract.value,
  });
};
</script>

<template>
  <div class="modal-overlay" @click.self="!busy && emit('close')">
    <div class="picker-modal" role="dialog" aria-modal="true" :aria-label="share.title || '网盘文件选择'">
      <header class="picker-header">
        <div class="header-main">
          <span class="site-chip" :data-site="share.siteId">
            <BrandIcon v-if="share.siteId === 'quark'" name="quark" :size="15" />
            <span>{{ platformLabel }}</span>
          </span>
          <span class="status-pill" :class="`tone-${accessBadge.tone}`">{{ accessBadge.label }}</span>
        </div>
        <button
          type="button"
          class="close-btn"
          aria-label="关闭"
          :disabled="busy"
          @click="emit('close')"
        >
          <X :size="18" />
        </button>
      </header>

      <div class="share-title-row">
        <h3 class="share-title" :title="share.title || media.title">{{ share.title || media.title || "网盘分享" }}</h3>
      </div>

      <!-- 提取码输入区 -->
      <section v-if="share.needsPasscode" class="passcode-panel">
        <div class="passcode-icon">
          <KeyRound :size="24" />
        </div>
        <p class="passcode-hint">该网盘分享受提取码保护，请输入提取码以浏览文件列表。</p>
        <form class="passcode-form" @submit.prevent="handleSubmitPasscode">
          <input
            v-model="passcodeInput"
            type="text"
            class="passcode-input"
            placeholder="请输入 4 位提取码"
            autocomplete="off"
            spellcheck="false"
            maxlength="12"
            :disabled="parsing"
          />
          <button type="submit" class="btn-primary passcode-btn" :disabled="!canSubmitPasscode">
            {{ parsing ? "验证中..." : "验证提取码" }}
          </button>
        </form>
        <p v-if="share.passcodeError || error" class="inline-error" role="alert">
          {{ share.passcodeError || error }}
        </p>
      </section>

      <!-- 目录浏览与文件选择区 -->
      <template v-else>
        <div v-if="!isLoggedIn || share.needsLogin" class="login-banner">
          <span class="login-banner-text">当前为匿名浏览模式，下载夸克网盘文件需要先登录夸克账号。</span>
          <button type="button" class="login-banner-btn" @click="emit('login')">
            <LogIn :size="14" />
            <span>扫码登录</span>
          </button>
        </div>

        <div class="dir-toolbar">
          <div class="dir-nav">
            <button
              type="button"
              class="nav-back-btn"
              :disabled="breadcrumbs.length <= 1 || loadingDir"
              title="返回上级目录"
              aria-label="返回上级目录"
              @click="goUpDirectory"
            >
              <ArrowLeft :size="16" />
            </button>
            <nav class="breadcrumbs" aria-label="目录路径">
              <template v-for="(node, idx) in breadcrumbs" :key="node.id">
                <ChevronRight v-if="idx > 0" :size="13" class="crumb-sep" aria-hidden="true" />
                <button
                  type="button"
                  class="crumb-btn"
                  :class="{ current: idx === breadcrumbs.length - 1 }"
                  :disabled="idx === breadcrumbs.length - 1"
                  :title="node.name"
                  @click="navigateBreadcrumb(idx)"
                >
                  {{ node.name }}
                </button>
              </template>
            </nav>
          </div>

          <div class="dir-actions">
            <button
              type="button"
              class="select-all-btn"
              :disabled="currentEntry.items.length === 0 || loadingDir"
              @click="toggleSelectAllCurrent"
            >
              {{ allCurrentSelected ? "取消全选当前页" : "全选当前页" }}
            </button>
          </div>
        </div>

        <div class="file-list themed-scrollbar">
          <div v-if="loadingDir" class="list-placeholder">正在加载目录内容...</div>
          <div v-else-if="dirError" class="list-placeholder error-text">
            <span>{{ dirError }}</span>
            <button type="button" class="retry-btn" @click="fetchDirectory(currentDir.id, 1, false)">重试</button>
          </div>
          <div v-else-if="currentEntry.items.length === 0" class="list-placeholder">当前目录为空</div>
          <template v-else>
            <div
              v-for="item in currentEntry.items"
              :key="item.id"
              class="file-row"
              :class="{ selected: selectedMap.has(item.id) }"
              @click="toggleItem(item)"
            >
              <button
                type="button"
                class="row-check"
                :class="{ checked: selectedMap.has(item.id) }"
                :aria-label="selectedMap.has(item.id) ? `取消选择 ${item.name}` : `选择 ${item.name}`"
                @click.stop="toggleItem(item)"
              >
                <Check v-if="selectedMap.has(item.id)" :size="13" stroke-width="3" />
              </button>

              <component
                :is="resolveFileIcon(item)"
                :size="18"
                class="row-icon"
                :class="{ 'is-folder': item.kind === 'directory' }"
                aria-hidden="true"
              />

              <div class="row-info">
                <span class="row-name" :title="item.name">{{ item.name }}</span>
              </div>

              <span class="row-size">{{ itemSizeText(item) }}</span>

              <button
                v-if="item.kind === 'directory'"
                type="button"
                class="enter-dir-btn"
                title="进入文件夹"
                :aria-label="`进入文件夹 ${item.name}`"
                @click.stop="enterDirectory(item)"
              >
                <span>进入</span>
                <ChevronRight :size="14" />
              </button>
              <span v-else class="enter-dir-spacer" aria-hidden="true" />
            </div>

            <div v-if="currentEntry.hasMore" class="load-more-row">
              <button type="button" class="load-more-btn" :disabled="loadingMore" @click="loadMore">
                {{ loadingMore ? "正在加载更多..." : `加载更多（当前已加载 ${currentEntry.items.length} / ${currentEntry.total} 项）` }}
              </button>
            </div>
          </template>
        </div>

        <label class="transfer-opt">
          <input v-model="useTempTransfer" type="checkbox" :disabled="busy" />
          <span class="transfer-opt-body">
            <span class="transfer-opt-title">直链不可用时自动临时中转并清理</span>
            <span class="transfer-opt-desc">优先免转存直下；若夸克拦截直链，则借用网盘「MFetch 临时转存」中转并在结束后清理本次副本。</span>
          </span>
        </label>

        <label class="transfer-opt transfer-opt--compact">
          <input v-model="autoExtract" type="checkbox" :disabled="busy" />
          <span class="transfer-opt-body">
            <span class="transfer-opt-title">下载完成后自动解压（保留原压缩包）</span>
            <span class="transfer-opt-desc">默认关闭；仅在压缩包及所需分卷完整下载后自动解压到同名文件夹，解压失败不影响下载结果。</span>
          </span>
        </label>

        <p v-if="error" class="inline-error footer-error" role="alert">{{ error }}</p>

        <footer class="picker-footer">
          <span class="selection-summary">{{ selectionSummaryText }}</span>
          <button
            type="button"
            class="btn-primary download-btn"
            :disabled="selectionStats.total === 0 || busy"
            @click="handleDownload"
          >
            <Download :size="16" />
            <span>{{ busy ? "正在提交..." : "下载所选文件" }}</span>
          </button>
        </footer>
      </template>
    </div>
  </div>
</template>

<style scoped>
.modal-overlay {
  position: fixed;
  inset: 0;
  z-index: 120;
  display: grid;
  place-items: center;
  padding: 16px;
  background: var(--overlay-bg);
  backdrop-filter: blur(4px);
}

.picker-modal {
  display: flex;
  flex-direction: column;
  width: min(680px, 100%);
  max-height: min(640px, calc(100vh - 32px));
  background: var(--card-bg);
  border: 1px solid var(--border);
  border-radius: 16px;
  box-shadow: 0 20px 50px var(--shadow-color);
  overflow: hidden;
  color: var(--text-main);
}

.picker-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 14px 18px 8px;
}

.header-main {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.site-chip {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 3px 9px;
  border-radius: 999px;
  background: var(--input-bg);
  color: var(--text-main);
  font-size: 12px;
  font-weight: 500;
}

.status-pill {
  padding: 3px 8px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 500;
}
.status-pill.tone-success {
  background: var(--success-bg);
  color: var(--success-text);
}
.status-pill.tone-warning {
  background: var(--warning-bg);
  color: var(--warning-text);
}
.status-pill.tone-neutral {
  background: var(--input-bg);
  color: var(--text-sub);
}

.close-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 32px;
  height: 32px;
  border: 0;
  border-radius: 8px;
  background: transparent;
  color: var(--text-sub);
  cursor: pointer;
}
.close-btn:hover:not(:disabled) {
  background: var(--hover-bg);
  color: var(--text-main);
}

.share-title-row {
  padding: 0 18px 12px;
  border-bottom: 1px solid var(--border);
}

.share-title {
  margin: 0;
  font-size: 16px;
  font-weight: 600;
  line-height: 1.35;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.passcode-panel {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 14px;
  padding: 32px 24px 36px;
  text-align: center;
}

.passcode-icon {
  display: grid;
  place-items: center;
  width: 48px;
  height: 48px;
  border-radius: 14px;
  background: var(--selection-soft);
  color: var(--primary-text);
}

.passcode-hint {
  margin: 0;
  font-size: 14px;
  color: var(--text-sub);
}

.passcode-form {
  display: flex;
  gap: 10px;
  width: min(360px, 100%);
}

.passcode-input {
  flex: 1;
  min-width: 0;
  height: 38px;
  padding: 0 12px;
  border: 1px solid var(--border);
  border-radius: 9px;
  background: var(--input-bg);
  color: var(--text-main);
  font-size: 14px;
}
.passcode-input:focus {
  outline: 2px solid var(--focus-ring);
  outline-offset: -1px;
}

.passcode-btn {
  height: 38px;
  padding: 0 16px;
  white-space: nowrap;
}

.login-banner {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 18px;
  background: var(--selection-soft);
  border-bottom: 1px solid var(--border);
  font-size: 13px;
}

.login-banner-text {
  color: var(--text-main);
}

.login-banner-btn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 6px 12px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--card-bg);
  color: var(--text-main);
  font-size: 12px;
  font-weight: 500;
  cursor: pointer;
  white-space: nowrap;
}
.login-banner-btn:hover {
  background: var(--hover-bg);
}

.dir-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 10px 18px;
  border-bottom: 1px solid var(--border);
  background: var(--bg-color);
}

.dir-nav {
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
  flex: 1;
}

.nav-back-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  flex-shrink: 0;
  border: 1px solid var(--border);
  border-radius: 7px;
  background: var(--card-bg);
  color: var(--text-main);
  cursor: pointer;
}
.nav-back-btn:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}

.breadcrumbs {
  display: flex;
  align-items: center;
  gap: 3px;
  min-width: 0;
  overflow-x: auto;
  scrollbar-width: none;
}

.crumb-sep {
  color: var(--text-sub);
  flex-shrink: 0;
}

.crumb-btn {
  max-width: 140px;
  padding: 3px 6px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--text-sub);
  font-size: 13px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  cursor: pointer;
}
.crumb-btn:hover:not(:disabled) {
  background: var(--hover-bg);
  color: var(--text-main);
}
.crumb-btn.current {
  color: var(--text-main);
  font-weight: 500;
  cursor: default;
}

.select-all-btn {
  padding: 5px 10px;
  border: 1px solid var(--border);
  border-radius: 7px;
  background: var(--card-bg);
  color: var(--text-main);
  font-size: 12px;
  cursor: pointer;
  white-space: nowrap;
}
.select-all-btn:hover:not(:disabled) {
  background: var(--hover-bg);
}
.select-all-btn:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.file-list {
  flex: 1;
  min-height: 180px;
  overflow-y: auto;
  padding: 6px 10px;
}

.list-placeholder {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 10px;
  min-height: 160px;
  color: var(--text-sub);
  font-size: 13px;
}

.retry-btn {
  padding: 5px 12px;
  border: 1px solid var(--border);
  border-radius: 7px;
  background: var(--card-bg);
  color: var(--text-main);
  font-size: 12px;
  cursor: pointer;
}

.file-row {
  display: flex;
  align-items: center;
  gap: 10px;
  min-height: 44px;
  padding: 6px 10px;
  border-radius: 9px;
  cursor: pointer;
  transition: background-color 0.14s ease;
}
.file-row:hover {
  background: var(--hover-bg);
}
.file-row.selected {
  background: var(--selection-soft);
}

.row-check {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 20px;
  height: 20px;
  flex-shrink: 0;
  border: 1.5px solid var(--border);
  border-radius: 6px;
  background: var(--card-bg);
  color: var(--primary-text);
  cursor: pointer;
}
.row-check.checked {
  border-color: var(--primary);
  background: var(--primary);
}

.row-icon {
  flex-shrink: 0;
  color: var(--text-sub);
}
.row-icon.is-folder {
  color: #4e6ef2;
}

.row-info {
  flex: 1;
  min-width: 0;
}

.row-name {
  display: block;
  font-size: 14px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.row-size {
  flex-shrink: 0;
  font-size: 12px;
  color: var(--text-sub);
  font-variant-numeric: tabular-nums;
  min-width: 64px;
  text-align: right;
}

.enter-dir-btn {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  min-height: 28px;
  padding: 0 8px;
  border: 1px solid var(--border);
  border-radius: 7px;
  background: var(--card-bg);
  color: var(--text-main);
  font-size: 12px;
  cursor: pointer;
  flex-shrink: 0;
}
.enter-dir-btn:hover {
  background: var(--hover-bg);
}

.enter-dir-spacer {
  width: 54px;
  flex-shrink: 0;
}

.load-more-row {
  display: flex;
  justify-content: center;
  padding: 10px 0 6px;
}

.load-more-btn {
  padding: 7px 16px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--input-bg);
  color: var(--text-main);
  font-size: 12px;
  cursor: pointer;
}
.load-more-btn:hover:not(:disabled) {
  background: var(--hover-bg);
}

.transfer-opt {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  padding: 10px 18px;
  border-top: 1px solid var(--border);
  background: var(--bg-color);
  font-size: 12px;
  line-height: 1.45;
  color: var(--text-sub);
  cursor: pointer;
}
.transfer-opt input {
  margin-top: 3px;
  flex-shrink: 0;
}
.transfer-opt-body {
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.transfer-opt-title {
  color: var(--text-main);
  font-weight: 500;
}
.transfer-opt-desc {
  color: var(--text-sub);
  font-size: 11.5px;
  line-height: 1.45;
}

.inline-error {
  margin: 0;
  font-size: 13px;
  color: var(--danger);
}

.footer-error {
  padding: 8px 18px 0;
}

.picker-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 12px 18px;
  border-top: 1px solid var(--border);
  background: var(--card-bg);
}

.selection-summary {
  font-size: 13px;
  color: var(--text-sub);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.download-btn {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 36px;
  padding: 0 16px;
  white-space: nowrap;
  flex-shrink: 0;
}

@media (max-width: 540px) {
  .picker-footer {
    flex-direction: column;
    align-items: stretch;
  }
  .download-btn {
    justify-content: center;
  }
  .login-banner {
    flex-direction: column;
    align-items: flex-start;
  }
}
</style>
