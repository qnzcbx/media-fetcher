<script setup lang="ts">
import { computed, ref, watch } from "vue";
import {
  AlertTriangle,
  ArrowLeft,
  Check,
  CheckCircle2,
  ChevronRight,
  Eye,
  EyeOff,
  File,
  FileArchive,
  FileAudio,
  FileImage,
  FileText,
  FileVideo,
  Folder,
  FolderOpen,
  KeyRound,
  Lock,
  PackageOpen,
  ShieldAlert,
  X,
} from "@lucide/vue";
import type { ArchiveInfo, ArchiveProgress, Entry } from "../../mygo";
import type { ExtractDestinationMode } from "../../composables/useArchiveBrowser";
import { archiveFormatLabel, formatEntrySize } from "../../utils/archive";
import { formatFileSize } from "../../utils/fileMetadata";
import { formatRate } from "../../utils/downloadStatus";
import { usePlatformCapabilities } from "../../composables/usePlatformCapabilities";

const capabilities = usePlatformCapabilities();
const props = defineProps<{
  open: boolean;
  loading: boolean;
  loadingDir: boolean;
  loadingMore: boolean;
  error: string;
  info: ArchiveInfo | null;
  needsPassword: boolean;
  passwordError: string;
  breadcrumbs: { name: string; path: string }[];
  items: Entry[];
  total: number;
  hasMore: boolean;
  selectedPaths: Set<string>;
  allCurrentSelected: boolean;
  destinationMode: ExtractDestinationMode;
  customDestDir: string;
  extractState: ArchiveProgress | null;
  isExtracting: boolean;
}>();

const emit = defineEmits<{
  close: [];
  submitPassword: [password: string];
  enterDir: [entry: Entry];
  navigateCrumb: [path: string];
  goUp: [];
  loadMore: [];
  toggleSelect: [entry: Entry];
  toggleSelectAll: [];
  "update:destinationMode": [mode: ExtractDestinationMode];
  chooseCustomDir: [];
  extractAll: [];
  extractSelected: [];
  cancelExtract: [];
  openOutputDir: [];
}>();

const passwordInput = ref("");
const showPassword = ref(false);

watch(
  () => [props.open, props.needsPassword] as const,
  ([isOpen, need]) => {
    if (!isOpen || !need) {
      passwordInput.value = "";
      showPassword.value = false;
    }
  },
);

const hasMissingVolumes = computed(
  () => Boolean(props.info?.missingVolumes && props.info.missingVolumes.length > 0),
);

const formatBadge = computed(() =>
  archiveFormatLabel(props.info?.format, props.info?.isMultiVolume),
);

const progressPercent = computed(() => {
  const st = props.extractState;
  if (!st || st.stage !== "running") return 0;
  if (st.indeterminate || st.totalBytes <= 0) return -1;
  return Math.max(0, Math.min(100, Math.round((st.extractedBytes / st.totalBytes) * 100)));
});

const selectedCount = computed(() => props.selectedPaths.size);

const resolveEntryIcon = (entry: Entry) => {
  if (!entry.extractable) return ShieldAlert;
  if (entry.kind === "directory") return Folder;
  const ext = (entry.name.split(".").pop() || "").toLowerCase();
  if (["zip", "rar", "7z", "tar", "gz", "bz2", "xz", "zst"].includes(ext)) return FileArchive;
  if (["mp4", "mkv", "mov", "webm", "m4v", "avi"].includes(ext)) return FileVideo;
  if (["mp3", "flac", "wav", "m4a", "aac", "ogg", "opus"].includes(ext)) return FileAudio;
  if (["jpg", "jpeg", "png", "webp", "gif", "bmp", "avif", "heic", "heif"].includes(ext)) return FileImage;
  if (["pdf", "txt", "md", "docx", "doc", "epub", "json", "xml"].includes(ext)) return FileText;
  return File;
};

const handleSubmitPassword = () => {
  if (!passwordInput.value || props.loading) return;
  emit("submitPassword", passwordInput.value);
};

const handleRowClick = (entry: Entry) => {
  if (!entry.extractable) return;
  if (entry.kind === "directory") {
    emit("enterDir", entry);
  } else {
    emit("toggleSelect", entry);
  }
};
</script>

<template>
  <div v-if="open" class="modal-overlay" @click.self="!isExtracting && emit('close')">
    <div
      class="archive-modal"
      role="dialog"
      aria-modal="true"
      :aria-label="info?.name || '本地压缩包浏览'"
    >
      <header class="modal-header">
        <div class="header-badges">
          <span class="format-chip">
            <FileArchive :size="15" aria-hidden="true" />
            <span>{{ formatBadge }}</span>
          </span>
          <span v-if="info && info.fileSize > 0" class="meta-pill">
            {{ formatFileSize(info.fileSize) }}
          </span>
          <span v-if="info?.isMultiVolume" class="meta-pill">
            共 {{ info.volumeCount }} 卷
          </span>
          <span v-if="info?.encrypted" class="meta-pill tone-warning">
            <Lock :size="12" aria-hidden="true" />
            <span>已加密</span>
          </span>
        </div>
        <button
          type="button"
          class="close-btn"
          aria-label="关闭"
          :disabled="isExtracting"
          @click="emit('close')"
        >
          <X :size="20" />
        </button>
      </header>

      <div class="title-row">
        <h3 class="archive-title" :title="info?.path || info?.name">
          {{ info?.name || "正在打开压缩包..." }}
        </h3>
        <span v-if="info && info.entryCount >= 0" class="entry-count">
          {{ info.entryCount }} 项
        </span>
      </div>

      <!-- 缺失分卷提示 -->
      <section v-if="hasMissingVolumes" class="state-panel warning-panel">
        <div class="state-icon warning">
          <AlertTriangle :size="24" />
        </div>
        <p class="state-title">分卷不完整，无法浏览或解压</p>
        <p class="state-desc">
          缺少以下分卷文件，请确认全部分卷在同一目录后再试：
        </p>
        <div class="missing-list">
          <code v-for="vol in info?.missingVolumes" :key="vol">{{ vol }}</code>
        </div>
      </section>

      <!-- 密码输入区（加密目录头或解压需要密码） -->
      <section v-else-if="needsPassword" class="state-panel">
        <div class="state-icon">
          <KeyRound :size="24" />
        </div>
        <p class="state-title">该压缩包受密码保护</p>
        <p class="state-desc">密码仅用于本次解压，不会保存到本地磁盘。</p>
        <form class="password-form" @submit.prevent="handleSubmitPassword">
          <div class="password-field">
            <input
              v-model="passwordInput"
              :type="showPassword ? 'text' : 'password'"
              class="password-input"
              placeholder="请输入解压密码"
              autocomplete="off"
              spellcheck="false"
              :disabled="loading"
            />
            <button
              type="button"
              class="eye-btn"
              :aria-label="showPassword ? '隐藏密码' : '显示密码'"
              @click="showPassword = !showPassword"
            >
              <EyeOff v-if="showPassword" :size="15" />
              <Eye v-else :size="15" />
            </button>
          </div>
          <button
            type="submit"
            class="btn-primary"
            :disabled="!passwordInput || loading"
          >
            {{ loading ? "验证中..." : "确认" }}
          </button>
        </form>
        <p v-if="passwordError" class="inline-error" role="alert">
          {{ passwordError }}
        </p>
      </section>

      <!-- 目录浏览与解压主界面 -->
      <template v-else>
        <div class="dir-toolbar">
          <div class="dir-nav">
            <button
              type="button"
              class="nav-back-btn"
              :disabled="breadcrumbs.length <= 1 || loadingDir"
              title="返回上级目录"
              aria-label="返回上级目录"
              @click="emit('goUp')"
            >
              <ArrowLeft :size="16" />
            </button>
            <nav class="breadcrumbs" aria-label="压缩包目录路径">
              <template v-for="(node, idx) in breadcrumbs" :key="node.path">
                <ChevronRight v-if="idx > 0" :size="13" class="crumb-sep" aria-hidden="true" />
                <button
                  type="button"
                  class="crumb-btn"
                  :class="{ current: idx === breadcrumbs.length - 1 }"
                  :disabled="idx === breadcrumbs.length - 1"
                  :title="node.name"
                  @click="emit('navigateCrumb', node.path)"
                >
                  {{ node.name }}
                </button>
              </template>
            </nav>
          </div>

          <button
            type="button"
            class="select-all-btn"
            :disabled="items.length === 0 || loadingDir || isExtracting"
            @click="emit('toggleSelectAll')"
          >
            {{ allCurrentSelected ? "取消全选" : "全选当前页" }}
          </button>
        </div>

        <div class="entry-list themed-scrollbar">
          <div v-if="loading || loadingDir" class="list-placeholder">
            正在读取压缩包目录...
          </div>
          <div v-else-if="error && items.length === 0" class="list-placeholder error-text">
            {{ error }}
          </div>
          <div v-else-if="items.length === 0" class="list-placeholder">
            当前目录为空
          </div>
          <template v-else>
            <div
              v-for="entry in items"
              :key="entry.id"
              class="entry-row"
              :class="{
                selected: entry.path && selectedPaths.has(entry.path),
                unsafe: !entry.extractable,
              }"
              @click="handleRowClick(entry)"
            >
              <button
                type="button"
                class="row-check"
                :class="{
                  checked: entry.path && selectedPaths.has(entry.path),
                  disabled: !entry.extractable,
                }"
                :disabled="!entry.extractable || isExtracting"
                :aria-label="entry.path && selectedPaths.has(entry.path) ? `取消选择 ${entry.name}` : `选择 ${entry.name}`"
                @click.stop="emit('toggleSelect', entry)"
              >
                <Check v-if="entry.path && selectedPaths.has(entry.path)" :size="13" stroke-width="3" />
              </button>

              <component
                :is="resolveEntryIcon(entry)"
                :size="18"
                class="row-icon"
                :class="{
                  'is-folder': entry.kind === 'directory',
                  'is-unsafe': !entry.extractable,
                }"
                aria-hidden="true"
              />

              <div class="row-info">
                <span class="row-name" :title="entry.path || entry.rawPath || entry.name">
                  {{ entry.name }}
                </span>
                <span v-if="!entry.extractable" class="unsafe-tag" :title="entry.unsafeReason">
                  已拦截 · {{ entry.unsafeReason || "不安全路径" }}
                </span>
                <Lock
                  v-else-if="entry.encrypted"
                  :size="12"
                  class="row-lock"
                  title="加密文件"
                />
              </div>

              <span class="row-size">{{ formatEntrySize(entry) }}</span>

              <button
                v-if="entry.kind === 'directory' && entry.extractable"
                type="button"
                class="enter-dir-btn"
                title="进入目录"
                @click.stop="emit('enterDir', entry)"
              >
                <span>进入</span>
                <ChevronRight :size="14" />
              </button>
              <span v-else class="enter-dir-spacer" aria-hidden="true" />
            </div>

            <div v-if="hasMore" class="load-more-row">
              <button
                type="button"
                class="load-more-btn"
                :disabled="loadingMore"
                @click="emit('loadMore')"
              >
                {{ loadingMore ? "正在加载..." : `加载更多（已显示 ${items.length} / ${total} 项）` }}
              </button>
            </div>
          </template>
        </div>

        <!-- 解压目标选择 -->
        <div class="dest-row">
          <span class="dest-label">解压位置</span>
          <div class="dest-modes" role="radiogroup" aria-label="解压位置">
            <button
              type="button"
              class="mode-pill"
              :class="{ active: destinationMode === 'sibling' }"
              :disabled="isExtracting"
              @click="emit('update:destinationMode', 'sibling')"
            >
              同名文件夹
            </button>
            <button
              type="button"
              class="mode-pill"
              :class="{ active: destinationMode === 'current' }"
              :disabled="isExtracting"
              @click="emit('update:destinationMode', 'current')"
            >
              当前目录
            </button>
            <button
              v-if="capabilities.externalFiles"
              type="button"
              class="mode-pill"
              :class="{ active: destinationMode === 'custom' }"
              :disabled="isExtracting"
              @click="emit('chooseCustomDir')"
            >
              指定目录…
            </button>
          </div>
          <span
            v-if="destinationMode === 'custom' && customDestDir"
            class="custom-dir-path"
            :title="customDestDir"
          >
            {{ customDestDir }}
          </span>
        </div>

        <!-- 实时解压进度 / 结果反馈 -->
        <div v-if="extractState" class="progress-banner" :class="`stage-${extractState.stage}`">
          <template v-if="extractState.stage === 'queued' || extractState.stage === 'running'">
            <div class="progress-top">
              <span class="progress-entry" :title="extractState.currentEntry">
                {{ extractState.currentEntry ? `正在解压：${extractState.currentEntry}` : "准备解压..." }}
              </span>
              <span class="progress-metrics">
                <template v-if="extractState.totalEntries > 0">
                  {{ extractState.completedEntries }}/{{ extractState.totalEntries }} 项
                </template>
                <template v-if="extractState.extractedBytes > 0">
                  · {{ formatFileSize(extractState.extractedBytes) }}
                </template>
                <template v-if="extractState.speedBytesPerSec && extractState.speedBytesPerSec > 0">
                  · {{ formatRate(extractState.speedBytesPerSec) }}
                </template>
              </span>
            </div>
            <div class="progress-track">
              <div
                class="progress-fill"
                :class="{ indeterminate: progressPercent < 0 }"
                :style="progressPercent >= 0 ? { width: `${progressPercent}%` } : undefined"
              />
            </div>
            <div class="progress-actions">
              <span class="progress-hint">原压缩包将完整保留</span>
              <button type="button" class="btn-cancel-sm" @click="emit('cancelExtract')">
                取消解压
              </button>
            </div>
          </template>

          <template v-else-if="extractState.stage === 'done'">
            <div class="done-row">
              <CheckCircle2 :size="18" class="done-icon" />
              <div class="done-info">
                <span class="done-title">
                  解压完成，共 {{ extractState.extractedCount ?? 0 }} 个文件
                </span>
                <span class="done-path" :title="extractState.outputDir">
                  {{ extractState.outputDir }}
                </span>
              </div>
              <button v-if="capabilities.externalFiles" type="button" class="btn-open-dir" @click="emit('openOutputDir')">
                <FolderOpen :size="14" />
                <span>打开目录</span>
              </button>
            </div>
          </template>

          <template v-else-if="extractState.stage === 'cancelled'">
            <span class="status-note">已取消解压，原压缩包未受影响。</span>
          </template>

          <template v-else-if="extractState.stage === 'error'">
            <span class="status-note error-text">
              {{ extractState.errorMessage || "解压失败" }}
            </span>
          </template>
        </div>

        <p v-if="error && items.length > 0" class="inline-error footer-error" role="alert">
          {{ error }}
        </p>

        <footer class="modal-footer">
          <span class="footer-summary">
            {{ selectedCount > 0 ? `已选 ${selectedCount} 项 · 保留原压缩包` : "不会覆盖已有文件 · 保留原压缩包" }}
          </span>
          <div class="footer-buttons">
            <button
              v-if="selectedCount > 0"
              type="button"
              class="btn-secondary"
              :disabled="isExtracting || loading"
              @click="emit('extractSelected')"
            >
              解压所选 ({{ selectedCount }})
            </button>
            <button
              type="button"
              class="btn-primary"
              :disabled="isExtracting || loading || !info || items.length === 0"
              @click="emit('extractAll')"
            >
              <PackageOpen :size="16" />
              <span>{{ isExtracting ? "正在解压..." : "解压全部" }}</span>
            </button>
          </div>
        </footer>
      </template>
    </div>
  </div>
</template>

<style scoped>
.modal-overlay {
  position: fixed;
  inset: 0;
  z-index: 130;
  display: flex;
  align-items: center;
  justify-content: center;
  background: var(--overlay-bg);
}

.archive-modal {
  display: flex;
  flex-direction: column;
  width: 680px;
  max-width: 90vw;
  max-height: min(640px, calc(100vh - 64px));
  background: var(--card-bg);
  border-radius: 16px;
  box-shadow: 0 8px 24px var(--shadow-color);
  overflow: hidden;
  color: var(--text-main);
}

.modal-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 16px 24px 8px;
}

.header-badges {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.format-chip {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  padding: 3px 9px;
  border-radius: 999px;
  background: var(--input-bg);
  color: var(--text-main);
  font-size: 12px;
  font-weight: 600;
}

.meta-pill {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 8px;
  border-radius: 999px;
  font-size: 12px;
  background: var(--input-bg);
  color: var(--text-sub);
}

.meta-pill.tone-warning {
  color: #b45309;
  background: rgba(245, 158, 11, 0.14);
}

:root[data-theme="dark"] .meta-pill.tone-warning {
  color: #fbbf24;
  background: rgba(245, 158, 11, 0.18);
}

.close-btn {
  display: flex;
  align-items: center;
  justify-content: center;
  border: 0;
  border-radius: 6px;
  padding: 6px 10px;
  background: none;
  color: var(--text-main);
  cursor: pointer;
  transition: background 0.2s;
}

.close-btn:hover:not(:disabled) {
  background: var(--input-bg);
}

.close-btn:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.title-row {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 12px;
  padding: 0 24px 12px;
}

.archive-title {
  margin: 0;
  font-size: 16px;
  font-weight: 600;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.entry-count {
  flex: none;
  font-size: 12px;
  color: var(--text-sub);
}

.state-panel {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 10px;
  padding: 36px 24px 40px;
  text-align: center;
}

.state-icon {
  display: grid;
  place-items: center;
  width: 48px;
  height: 48px;
  border-radius: 14px;
  background: var(--input-bg);
  color: var(--primary);
}

.state-icon.warning {
  color: #d97706;
  background: rgba(245, 158, 11, 0.14);
}

.state-title {
  margin: 0;
  font-size: 15px;
  font-weight: 600;
}

.state-desc {
  margin: 0;
  font-size: 13px;
  color: var(--text-sub);
  max-width: 420px;
}

.missing-list {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: 6px;
  margin-top: 6px;
}

.missing-list code {
  padding: 4px 10px;
  border-radius: 6px;
  background: var(--input-bg);
  border: 1px solid var(--border);
  font-size: 12px;
  color: var(--danger);
}

.password-form {
  display: flex;
  align-items: center;
  gap: 8px;
  width: min(360px, 100%);
  margin-top: 6px;
}

.password-field {
  flex: 1;
  display: flex;
  align-items: center;
  background: var(--input-bg);
  border: 1px solid var(--border);
  border-radius: 10px;
  padding-right: 4px;
}

.password-input {
  flex: 1;
  min-width: 0;
  border: 0;
  background: transparent;
  color: var(--text-main);
  padding: 9px 12px;
  font-size: 14px;
  outline: none;
}

.eye-btn {
  display: grid;
  place-items: center;
  width: 28px;
  height: 28px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--text-sub);
  cursor: pointer;
}

.eye-btn:hover {
  color: var(--text-main);
}

.dir-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 8px 16px;
  border-top: 1px solid var(--border);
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
  display: grid;
  place-items: center;
  width: 28px;
  height: 28px;
  flex: none;
  border: 1px solid var(--border);
  border-radius: 7px;
  background: var(--card-bg);
  color: var(--text-main);
  cursor: pointer;
}

.nav-back-btn:disabled {
  opacity: 0.4;
  cursor: default;
}

.breadcrumbs {
  display: flex;
  align-items: center;
  gap: 2px;
  overflow-x: auto;
  scrollbar-width: none;
}

.crumb-sep {
  flex: none;
  color: var(--text-sub);
}

.crumb-btn {
  flex: none;
  max-width: 140px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  border: 0;
  border-radius: 6px;
  padding: 3px 6px;
  background: transparent;
  color: var(--text-sub);
  font-size: 12.5px;
  cursor: pointer;
}

.crumb-btn:hover:not(:disabled) {
  background: var(--hover-bg);
  color: var(--text-main);
}

.crumb-btn.current {
  color: var(--text-main);
  font-weight: 600;
  cursor: default;
}

.select-all-btn {
  flex: none;
  border: 0;
  background: transparent;
  color: var(--selection-text);
  font-size: 12.5px;
  font-weight: 500;
  cursor: pointer;
  padding: 4px 6px;
}

.select-all-btn:disabled {
  opacity: 0.4;
  cursor: default;
}

.entry-list {
  flex: 1;
  min-height: 200px;
  max-height: 330px;
  overflow-y: auto;
}

.list-placeholder {
  display: grid;
  place-items: center;
  min-height: 180px;
  font-size: 13px;
  color: var(--text-sub);
  padding: 20px;
}

.entry-row {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 9px 16px;
  border-bottom: 1px solid var(--border);
  cursor: pointer;
  transition: background-color 0.14s ease;
}

.entry-row:hover {
  background: var(--hover-bg);
}

.entry-row.selected {
  background: var(--selection-soft);
}

.entry-row.unsafe {
  opacity: 0.72;
  cursor: not-allowed;
}

.row-check {
  display: grid;
  place-items: center;
  width: 18px;
  height: 18px;
  flex: none;
  border-radius: 5px;
  border: 1.5px solid var(--border);
  background: var(--card-bg);
  color: var(--primary-text);
  cursor: pointer;
  padding: 0;
}

.row-check.checked {
  background: var(--primary);
  border-color: var(--primary);
}

.row-check.disabled {
  opacity: 0.35;
  cursor: not-allowed;
}

.row-icon {
  flex: none;
  color: var(--text-sub);
}

.row-icon.is-folder {
  color: var(--primary);
}

.row-icon.is-unsafe {
  color: var(--danger);
}

.row-info {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  gap: 6px;
}

.row-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 13.5px;
}

.row-lock {
  flex: none;
  color: var(--text-sub);
}

.unsafe-tag {
  flex: none;
  font-size: 11px;
  color: var(--danger);
  background: rgba(239, 68, 68, 0.1);
  padding: 1px 6px;
  border-radius: 5px;
}

.row-size {
  flex: none;
  font-size: 12px;
  color: var(--text-sub);
  font-variant-numeric: tabular-nums;
}

.enter-dir-btn {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  border: 0;
  border-radius: 6px;
  padding: 4px 6px;
  background: transparent;
  color: var(--text-sub);
  font-size: 12px;
  cursor: pointer;
}

.enter-dir-btn:hover {
  background: var(--input-bg);
  color: var(--primary);
}

.enter-dir-spacer {
  width: 46px;
  flex: none;
}

.load-more-row {
  display: flex;
  justify-content: center;
  padding: 10px;
}

.load-more-btn {
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 6px 14px;
  background: var(--card-bg);
  color: var(--text-main);
  font-size: 12.5px;
  cursor: pointer;
}

.dest-row {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  padding: 10px 18px;
  border-top: 1px solid var(--border);
  background: var(--bg-color);
}

.dest-label {
  font-size: 12.5px;
  color: var(--text-sub);
  flex: none;
}

.dest-modes {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.mode-pill {
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 4px 10px;
  background: var(--card-bg);
  color: var(--text-sub);
  font-size: 12px;
  cursor: pointer;
}

.mode-pill.active {
  border-color: var(--primary);
  color: var(--selection-text);
  background: var(--selection-bg);
  font-weight: 500;
}

.custom-dir-path {
  flex: 1;
  min-width: 140px;
  font-size: 12px;
  color: var(--text-sub);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.progress-banner {
  padding: 10px 18px;
  border-top: 1px solid var(--border);
  background: var(--input-bg);
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.progress-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  font-size: 12px;
}

.progress-entry {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: var(--text-main);
}

.progress-metrics {
  flex: none;
  color: var(--text-sub);
  font-variant-numeric: tabular-nums;
}

.progress-track {
  height: 5px;
  border-radius: 999px;
  background: var(--border);
  overflow: hidden;
}

.progress-fill {
  height: 100%;
  background: var(--primary);
  border-radius: 999px;
  transition: width 0.14s ease;
}

.progress-fill.indeterminate {
  width: 38%;
  animation: slide-indeterminate 1.2s ease-in-out infinite;
}

@keyframes slide-indeterminate {
  0% { transform: translateX(-100%); }
  100% { transform: translateX(300%); }
}

.progress-actions {
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.progress-hint {
  font-size: 11.5px;
  color: var(--text-sub);
}

.btn-cancel-sm {
  border: 1px solid var(--border);
  border-radius: 6px;
  padding: 3px 9px;
  background: var(--card-bg);
  color: var(--danger);
  font-size: 12px;
  cursor: pointer;
}

.done-row {
  display: flex;
  align-items: center;
  gap: 10px;
}

.done-icon {
  flex: none;
  color: #16a34a;
}

.done-info {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.done-title {
  font-size: 13px;
  font-weight: 600;
}

.done-path {
  font-size: 11.5px;
  color: var(--text-sub);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.btn-open-dir {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  flex: none;
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 6px 11px;
  background: var(--card-bg);
  color: var(--text-main);
  font-size: 12.5px;
  cursor: pointer;
}

.btn-open-dir:hover {
  border-color: var(--primary);
  color: var(--primary);
}

.status-note {
  font-size: 12.5px;
  color: var(--text-sub);
}

.inline-error {
  margin: 0;
  font-size: 12.5px;
  color: var(--danger);
}

.footer-error {
  padding: 8px 18px 0;
}

.error-text {
  color: var(--danger);
}

.modal-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 16px 24px;
  border-top: 1px solid var(--border);
}

@media (max-height: 480px), (max-width: 520px) {
  .archive-modal {
    max-height: calc(100vh - 24px);
  }
  .modal-header {
    padding: 12px 16px 6px;
  }
  .title-row {
    padding: 0 16px 10px;
  }
  .modal-footer {
    padding: 12px 16px;
    flex-direction: column;
    align-items: stretch;
  }
  .footer-buttons {
    justify-content: flex-end;
  }
}

.footer-summary {
  font-size: 12px;
  color: var(--text-sub);
}

.footer-buttons {
  display: flex;
  align-items: center;
  gap: 8px;
}

.btn-primary,
.btn-secondary {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  border-radius: 10px;
  padding: 8px 15px;
  font-size: 13.5px;
  font-weight: 500;
  cursor: pointer;
}

.btn-primary {
  border: 0;
  background: var(--primary);
  color: var(--primary-text);
  font-weight: 600;
}

.btn-primary:hover:not(:disabled) {
  background: var(--primary-hover);
}

.btn-primary:disabled {
  opacity: 0.45;
  cursor: default;
}

.btn-secondary {
  border: 1px solid var(--border);
  background: var(--card-bg);
  color: var(--text-main);
}

.btn-secondary:hover:not(:disabled) {
  background: var(--hover-bg);
}

.btn-secondary:disabled {
  opacity: 0.45;
  cursor: default;
}
</style>
