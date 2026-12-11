<script setup lang="ts">
import { computed, ref, watch } from "vue";
import RecycleConfirmation from "./components/download/RecycleConfirmation.vue";
import PartialExportConfirmation from "./components/download/PartialExportConfirmation.vue";
import DownloadTaskDetailModal from "./components/download/DownloadTaskDetailModal.vue";
import DownloadToast from "./components/common/DownloadToast.vue";
import LifecycleModal from "./components/common/LifecycleModal.vue";
import MediaCollectionGrid from "./components/media/MediaCollectionGrid.vue";
import ResourcePicker from "./components/media/ResourcePicker.vue";
import BookSourcePicker from "./components/media/BookSourcePicker.vue";
import FilePickerModal from "./components/media/FilePickerModal.vue";
import LofterPicker from "./components/media/LofterPicker.vue";
import CredentialModal from "./components/credential/CredentialModal.vue";
import BilibiliQRModal from "./components/credential/BilibiliQRModal.vue";
import DownloadGalleryDrawer from "./components/download/DownloadGalleryDrawer.vue";
import ArchiveBrowserModal from "./components/archive/ArchiveBrowserModal.vue";
import SettingsDrawer from "./components/settings/SettingsDrawer.vue";
import HomeView from "./views/HomeView.vue";
import DownloadsView from "./views/DownloadsView.vue";
import LocalViewerPage from "./views/LocalViewerPage.vue";
import type { SafeAccount } from "./mygo";
import { useAppLifecycle } from "./composables/useAppLifecycle";
import { providePlatformCapabilities } from "./composables/usePlatformCapabilities";
import { useAppNavigation } from "./composables/useAppNavigation";
import { useCredentials } from "./composables/useCredentials";
import { useDownloads, type GalleryCard } from "./composables/useDownloads";
import { useArchiveBrowser } from "./composables/useArchiveBrowser";
import { isCollectionSite, useMediaWorkflow } from "./composables/useMediaWorkflow";
import { usePreferences } from "./composables/usePreferences";
import { useCreativeLogoHost } from "./composables/useCreativeLogoHost";
import { useSmartClipboard } from "./composables/useSmartClipboard";
import { closeActiveActionMenu } from "./composables/useActionMenu";
import { pasteLinkFromTray } from "./utils/lifecycle";

const capabilities = providePlatformCapabilities();
const credentials = useCredentials();
const {
  accounts,
  logout,
  showAuthManage,
  showBiliQRModal,
  qrTitle,
  qrUrl,
  qrImageDataUrl,
  qrStatus,
  ensureInitialized,
  credentialError,
  loginBilibili,
  loginQuark,
  loginBaidu,
  loginXunlei,
  closeQRModal,
} = credentials;
const downloads = useDownloads();
const {
  isDownloading,
  cards,
  submitError,
  submitting,
  globalSpeed,
  toasts,
  dismissToast,
  detailsCard,
  openTaskDetails,
  closeTaskDetails,
  exportPartialConfirmation,
  exportingPartial,
  exportPartialError,
  requestExportPartial,
  confirmExportPartial,
  cancelExportPartial,
  act,
  resumeWithPasscode,
  removeMultiple,
  recycleMultiple,
  managementError,
  isRemoving,
  recycleConfirmation,
  confirmRecycle,
  refreshFileStates,
} = downloads;

const {
  preferences,
  resolvedTheme,
  setTheme,
  setCreativeLogoMode,
  setCreativeLogoArtwork,
  setDefaultAudioFormat,
  setDownloadDirectory,
  setAutoDetectClipboard,
  setCloseBehavior,
  setDownloadNotifications,
} = usePreferences();

const {
  currentView,
  drawerOpen,
  viewerId,
  viewerCard,
  highlightedRecordId,
  openHome,
  openDownloads,
  openDrawer,
  openViewer,
  closeViewer,
} = useAppNavigation(cards, refreshFileStates);
const settingsOpen = ref(false);
const homeView = ref<InstanceType<typeof HomeView>>();
const workflow = useMediaWorkflow({
  credentials,
  downloads,
  downloadDirectory: computed(() => preferences.value.downloadDirectory),
  isHome: () => currentView.value === "home",
  getAutoFilledPasscode: (cleanedUrl) => clipboard.getAutoFilledPasscode(cleanedUrl),
  onCapture: (cardId, preview) => {
    void homeView.value?.capture(cardId, preview);
  },
});
const {
  url,
  fileSharePasscode,
  isFileShareLoggedIn,
  mediaInfo,
  isParsing,
  isPreparing,
  parseError,
  episodeError,
  switchingSource,
  sourceSwitchError,
  discoveringSources,
  discoveryNotice,
  episodeOptions,
  selectedEpisodeURL,
  previewMap,
  selectedImages,
  selectedVideoID,
  selectedVideoCodec,
  selectedVideoGroupKey,
  selectedVideoKey,
  selectedAudioID,
  selectedAudioKey,
  uniqueVideoStreams,
  showUnlockCard,
  toggleImage,
  toggleAllImages,
  selectVideo,
  selectAudio,
  closeResourcePicker,
  handleEpisode,
  handleStartDownload,
  handleLofterCollection,
  handleCollectionDownload,
  handleArticleArchive,
  handleFileSharePasscode,
  handleFileShareLogin,
  handleFileShareDownload,
  handleSwitchBookSource,
  handleDiscoverBookSources,
  handleCancelBookSourceDiscovery,
  handleUnlock,
} = workflow;

const pickerMedia = computed(() =>
  isPreparing.value || viewerCard.value ? null : mediaInfo.value,
);
const isHomeParsing = computed(
  () =>
    currentView.value === "home" && !pickerMedia.value && (isPreparing.value || isParsing.value),
);
const logoHost = useCreativeLogoHost({
  mode: computed(() => preferences.value.creativeLogoMode),
  fixedArtwork: computed(() => preferences.value.creativeLogoArtwork),
  currentView,
  isParsing: isHomeParsing,
});

const {
  trayAvailable,
  notificationsSupported,
  lifecycleModalMode,
  lifecycleModalActiveDownload,
  lifecycleModalBusy,
  handleCloseModalHide,
  handleCloseModalQuit,
  handleForceQuit,
} = useAppLifecycle({
  preferences: computed(() => ({
    closeBehavior: preferences.value.closeBehavior,
    downloadNotifications: preferences.value.downloadNotifications,
    downloadDirectory: preferences.value.downloadDirectory,
  })),
  viewContext: computed(() => ({
    view: viewerCard.value ? "viewer" : currentView.value,
    drawerOpen: drawerOpen.value && !viewerCard.value,
  })),
  setCloseBehavior,
  isDownloading,
  openHome: () => {
    settingsOpen.value = false;
    openHome();
  },
  openDownloads: (id) => {
    settingsOpen.value = false;
    openDownloads(id);
  },
  openSettings: () => {
    settingsOpen.value = true;
  },
  pasteLink: handleTrayPaste,
  onWindowHidden: () => clipboard.markWindowHidden(),
  onWindowSuspended: logoHost.onWindowSuspended,
  onWindowRestored: logoHost.onWindowRestored,
});

const clipboard = useSmartClipboard({
  autoDetectEnabled: computed(() => preferences.value.autoDetectClipboard),
  currentView,
  inputUrl: url,
  isBusy: computed(
    () =>
      !!viewerCard.value ||
      isPreparing.value ||
      isParsing.value ||
      Boolean(mediaInfo.value) ||
      showAuthManage.value ||
      showBiliQRModal.value ||
      lifecycleModalMode.value !== null,
  ),
  onClearError: () => {
    parseError.value = "";
  },
});

async function handleTrayPaste() {
  const result = await pasteLinkFromTray({
    getInput: () => url.value,
    setInput: (value) => {
      parseError.value = "";
      url.value = value;
    },
    markHandledText: clipboard.markManualInput,
    wasRecentlyAutoFilled: clipboard.wasRecentlyAutoFilled,
  });
  if (result.message) clipboard.showFeedbackNotice(result.message);
}

const captureEnabled = computed(
  () =>
    !logoHost.windowSuspended.value &&
    !drawerOpen.value &&
    !settingsOpen.value &&
    !showAuthManage.value &&
    lifecycleModalMode.value === null,
);
const galleryError = computed(
  () => (recycleConfirmation.value ? "" : managementError.value),
);

const archiveBrowser = useArchiveBrowser();
const passcodePromptCard = ref<GalleryCard | null>(null);
const passcodePromptInput = ref("");
const passcodePromptError = ref("");
const passcodePromptBusy = ref(false);

async function submitTaskPasscode() {
  const card = passcodePromptCard.value;
  const code = passcodePromptInput.value.trim();
  if (!card || !code || passcodePromptBusy.value) return;
  passcodePromptBusy.value = true;
  passcodePromptError.value = "";
  try {
    await resumeWithPasscode(card.taskId, code);
    passcodePromptCard.value = null;
    passcodePromptInput.value = "";
  } catch (e: unknown) {
    passcodePromptError.value = e instanceof Error ? e.message : "提交提取码失败";
  } finally {
    passcodePromptBusy.value = false;
  }
}

function handleDownloadAction(card: GalleryCard, action: string) {
  if (action === "archive-view") {
    void archiveBrowser.openFromRecord(card.id);
    return;
  }
  if (action === "archive-extract") {
    void archiveBrowser.quickExtractRecord(card.id, false);
    return;
  }
  if (action === "archive-extract-to") {
    void archiveBrowser.quickExtractRecord(card.id, true);
    return;
  }
  if (action === "reenter-passcode") {
    passcodePromptCard.value = card;
    passcodePromptInput.value = "";
    passcodePromptError.value = "";
    return;
  }
  if (action === "view") {
    if (card.kind === "file") void act(card, "file");
    else openViewer(card.id);
  } else {
    void act(card, action);
  }
}

function handleOpenToastDetails(toast: { cardId: string; taskId: string; id: string }) {
  dismissToast(toast.id);
  const found =
    cards.value.find((card) => card.id === toast.cardId) ??
    cards.value.find((card) => card.taskId === toast.taskId);
  if (found) openTaskDetails(found);
}

// 切换页面、打开抽屉或弹窗时统一收起已展开的更多操作菜单。
watch(
  [currentView, drawerOpen, viewerId, settingsOpen, showAuthManage, mediaInfo, lifecycleModalMode],
  () => {
    closeActiveActionMenu();
  },
);

const logoutTarget = ref<SafeAccount>();
const logoutBusy = ref(false);
const logoutError = ref("");
const accountBusy = computed(
  () => isParsing.value || isPreparing.value || logoutBusy.value,
);
const requestLogout = (account: SafeAccount) => {
  if (accountBusy.value) return;
  logoutError.value = "";
  logoutTarget.value = account;
};
const confirmLogout = async () => {
  const account = logoutTarget.value;
  if (!account || accountBusy.value) return;
  logoutBusy.value = true;
  logoutError.value = "";
  // 即使磁盘清理失败，旧 Jar 也可能已撤销，先使资源快照失效。
  if (
    mediaInfo.value?.siteId === account.siteId &&
    mediaInfo.value.usedAccountId === account.accountId
  )
    closeResourcePicker();
  closeQRModal();
  try {
    await logout(account);
    logoutTarget.value = undefined;
  } catch (error) {
    logoutError.value = error instanceof Error ? error.message : "退出失败，请重试。";
  } finally {
    logoutBusy.value = false;
  }
};

const handleToggleAutoDetectClipboard = (enabled: boolean) => {
  setAutoDetectClipboard(enabled);
  if (enabled) {
    clipboard.triggerCheck("enable");
  } else {
    clipboard.clearAutoFillNotice();
  }
};

const openCredentials = () => {
  if (!capabilities.value.credentialStorage) return;
  showAuthManage.value = true;
  void ensureInitialized();
};
</script>

<template>
  <RecycleConfirmation
    :action="
      logoutTarget
        ? {
            title: '退出账号',
            name:
              logoutTarget.name ||
              (logoutTarget.siteId === 'quark'
                ? '夸克网盘'
                : logoutTarget.siteId === 'baidu'
                  ? '百度网盘'
                  : logoutTarget.siteId === 'xunlei'
                    ? '迅雷云盘'
                    : 'Bilibili'),
            description: '退出后将清除本地登录凭证。',
            confirmLabel: '退出',
          }
        : undefined
    "
    :busy="accountBusy"
    :error="logoutError"
    @cancel="
      logoutTarget = undefined;
      logoutError = '';
    "
    @confirm="confirmLogout"
  />
  <RecycleConfirmation
    :confirmation="recycleConfirmation"
    :busy="isRemoving"
    :error="managementError"
    @cancel="recycleConfirmation = undefined"
    @confirm="confirmRecycle"
  />
  <DownloadTaskDetailModal
    :card="detailsCard"
    :busy="isRemoving || exportingPartial"
    @close="closeTaskDetails"
    @resume="
      (card) => {
        closeTaskDetails();
        void act(card, 'resume');
      }
    "
    @exportPartial="
      (card) => {
        closeTaskDetails();
        requestExportPartial(card);
      }
    "
  />
  <PartialExportConfirmation
    :prompt="exportPartialConfirmation"
    :busy="exportingPartial"
    :error="exportPartialError"
    @cancel="cancelExportPartial"
    @confirm="confirmExportPartial"
  />
  <DownloadToast
    :toasts="toasts"
    @dismiss="dismissToast"
    @openDetails="handleOpenToastDetails"
  />
  <LifecycleModal
    :mode="lifecycleModalMode"
    :activeDownload="lifecycleModalActiveDownload"
    :trayAvailable="trayAvailable"
    :busy="lifecycleModalBusy"
    @cancel="lifecycleModalMode = null"
    @hideToTray="handleCloseModalHide"
    @quitApp="handleCloseModalQuit"
    @confirmForceQuit="handleForceQuit"
  />

  <div
    ref="appContainer"
    class="app-container"
    :class="{
      'themed-scrollbar': !viewerCard,
      'app-container--downloads': currentView === 'downloads' || viewerCard,
      'app-container--viewer': viewerCard,
    }"
  >
    <HomeView
      v-if="currentView === 'home'"
      ref="homeView"
      :visible="!viewerCard"
      :isHomeParsing="isHomeParsing"
      :captureEnabled="captureEnabled"
      :workflow="workflow"
      :clipboard="clipboard"
      :logoHost="logoHost"
      :logoMode="preferences.creativeLogoMode"
      :theme="resolvedTheme"
      :credentialError="credentialError"
      :cards="cards"
      :busy="isRemoving"
      :downloadError="drawerOpen ? '' : galleryError"
      @openCredentials="openCredentials"
      @openSettings="settingsOpen = true"
      @openDrawer="openDrawer"
      @openDownloads="openDownloads()"
      @action="handleDownloadAction"
    />

    <Transition name="fade-view">
      <DownloadsView
        v-if="currentView === 'downloads'"
        v-show="!viewerCard"
        :cards="cards"
        :busy="isRemoving"
        :error="galleryError"
        :globalSpeed="globalSpeed"
        :highlightRecordId="highlightedRecordId"
        @action="handleDownloadAction"
        @back="openHome"
        @openLocalArchive="archiveBrowser.pickLocalArchive()"
        @removeSelected="removeMultiple"
        @recycleSelected="recycleMultiple"
      />
    </Transition>

    <LocalViewerPage
      v-if="viewerCard"
      :key="viewerCard.id"
      :card="viewerCard"
      :action-error="recycleConfirmation ? '' : managementError"
      @back="closeViewer"
      @action="handleDownloadAction"
    />

    <DownloadGalleryDrawer
      :open="drawerOpen && !viewerCard"
      :cards="cards"
      :busy="isRemoving"
      :error="galleryError"
      @action="handleDownloadAction"
      @close="drawerOpen = false"
      @removeSelected="removeMultiple"
      @recycleSelected="recycleMultiple"
    />

    <SettingsDrawer
      :open="settingsOpen"
      :theme="preferences.theme"
      :creativeLogoMode="preferences.creativeLogoMode"
      :creativeLogoArtwork="preferences.creativeLogoArtwork"
      :downloadDirectory="preferences.downloadDirectory"
      @update:downloadDirectory="setDownloadDirectory"
      :defaultAudioFormat="preferences.defaultAudioFormat"
      :autoDetectClipboard="preferences.autoDetectClipboard"
      :closeBehavior="preferences.closeBehavior"
      :downloadNotifications="preferences.downloadNotifications"
      :trayAvailable="trayAvailable"
      :notificationsSupported="notificationsSupported"
      @close="settingsOpen = false"
      @update:theme="setTheme"
      @update:creativeLogoMode="setCreativeLogoMode"
      @update:creativeLogoArtwork="setCreativeLogoArtwork"
      @update:defaultAudioFormat="setDefaultAudioFormat"
      @update:autoDetectClipboard="handleToggleAutoDetectClipboard"
      @update:closeBehavior="setCloseBehavior"
      @update:downloadNotifications="setDownloadNotifications"
    />

    <MediaCollectionGrid
      v-if="pickerMedia && (isCollectionSite(pickerMedia.siteId) || pickerMedia.article)"
      :items="pickerMedia.mediaItems ?? []"
      :unavailable="pickerMedia.unavailableMedia"
      :article="pickerMedia.article"
      :previewMap="previewMap"
      :busy="submitting"
      :error="submitError"
      @close="closeResourcePicker"
      @download="handleCollectionDownload"
      @archive="handleArticleArchive"
    />

    <FilePickerModal
      v-else-if="pickerMedia?.fileShare"
      :media="pickerMedia"
      :passcode="fileSharePasscode"
      :busy="submitting"
      :parsing="isParsing"
      :error="parseError || submitError"
      :isLoggedIn="isFileShareLoggedIn"
      @close="closeResourcePicker"
      @submitPasscode="handleFileSharePasscode"
      @login="handleFileShareLogin"
      @download="handleFileShareDownload"
    />

    <BookSourcePicker
      v-else-if="pickerMedia?.bookSource"
      :book="pickerMedia.bookSource"
      :busy="submitting"
      :switching="switchingSource"
      :discovering="discoveringSources"
      :discoveryNotice="discoveryNotice"
      :error="sourceSwitchError || submitError"
      @close="closeResourcePicker"
      @switchSource="handleSwitchBookSource"
      @discoverSources="handleDiscoverBookSources"
      @cancelDiscover="handleCancelBookSourceDiscovery"
      @archive="handleStartDownload('archive', '', undefined, $event)"
    />

    <LofterPicker
      v-else-if="pickerMedia?.lofterWork || pickerMedia?.lofterCollection"
      :media="pickerMedia"
      :previewMap="previewMap"
      :selectedImages="selectedImages"
      :busy="submitting"
      :parsing="isParsing"
      :error="parseError || submitError"
      @close="closeResourcePicker"
      @openCollection="handleLofterCollection"
      @toggleImage="toggleImage"
      @toggleAllImages="toggleAllImages(pickerMedia.images ?? [])"
      @downloadImages="handleStartDownload('images', '')"
      @archive="handleStartDownload('archive', '', $event)"
    />

    <!-- Resource Selection Modal -->
    <ResourcePicker
      :episodes="episodeOptions"
      :episodeBusy="isParsing"
      :selectedEpisodeURL="selectedEpisodeURL"
      @retryEpisode="handleEpisode(selectedEpisodeURL)"
      @selectEpisode="handleEpisode"
      v-else-if="pickerMedia"
      :mediaInfo="pickerMedia"
      :parseError="episodeError || parseError || credentialError || submitError"
      :downloadBusy="submitting"
      :previewMap="previewMap"
      :selectedVideoID="selectedVideoID"
      :selectedVideoCodec="selectedVideoCodec"
      :selectedVideoGroupKey="selectedVideoGroupKey"
      :selectedVideoKey="selectedVideoKey"
      :selectedAudioID="selectedAudioID"
      :selectedAudioKey="selectedAudioKey"
      :uniqueVideoStreams="uniqueVideoStreams"
      :showUnlockCard="capabilities.credentialStorage && showUnlockCard"
      :defaultAudioFormat="preferences.defaultAudioFormat"
      @close="closeResourcePicker"
      @startDownload="handleStartDownload"
      @update:selectedVideo="selectVideo"
      @update:selectedAudio="selectAudio"
      @unlock="handleUnlock"
    />

    <!-- Auth Manage Modal -->
    <CredentialModal
      v-if="showAuthManage"
      :accounts="accounts"
      :credentialError="credentialError"
      :busy="accountBusy"
      @logout="requestLogout"
      @close="showAuthManage = false"
      @loginBilibili="() => loginBilibili()"
      @loginQuark="() => loginQuark()"
      @loginBaidu="() => loginBaidu()"
      @loginXunlei="() => loginXunlei()"
    />

    <!-- Auth QR Modal -->
    <BilibiliQRModal
      v-if="showBiliQRModal"
      :title="qrTitle"
      :qrUrl="qrUrl"
      :qrImageDataUrl="qrImageDataUrl"
      :qrStatus="qrStatus"
      @close="closeQRModal"
    />

    <!-- Local Archive Browser Modal -->
    <ArchiveBrowserModal
      :open="archiveBrowser.isOpen.value"
      :loading="archiveBrowser.loading.value"
      :loadingDir="archiveBrowser.loadingDir.value"
      :loadingMore="archiveBrowser.loadingMore.value"
      :error="archiveBrowser.error.value"
      :info="archiveBrowser.info.value"
      :needsPassword="archiveBrowser.needsPassword.value"
      :passwordError="archiveBrowser.passwordError.value"
      :breadcrumbs="archiveBrowser.breadcrumbs.value"
      :items="archiveBrowser.items.value"
      :total="archiveBrowser.total.value"
      :hasMore="archiveBrowser.hasMore.value"
      :selectedPaths="archiveBrowser.selectedPaths.value"
      :allCurrentSelected="archiveBrowser.allCurrentSelected.value"
      :destinationMode="archiveBrowser.destinationMode.value"
      :customDestDir="archiveBrowser.customDestDir.value"
      :extractState="archiveBrowser.extractState.value"
      :isExtracting="archiveBrowser.isExtracting.value"
      @close="archiveBrowser.close()"
      @submitPassword="archiveBrowser.submitPassword($event)"
      @enterDir="archiveBrowser.enterDir($event)"
      @navigateCrumb="archiveBrowser.navigateCrumb($event)"
      @goUp="archiveBrowser.goUp()"
      @loadMore="archiveBrowser.loadMore()"
      @toggleSelect="archiveBrowser.toggleSelect($event)"
      @toggleSelectAll="archiveBrowser.toggleSelectAllCurrent()"
      @update:destinationMode="archiveBrowser.destinationMode.value = $event"
      @chooseCustomDir="archiveBrowser.chooseCustomDir()"
      @extractAll="archiveBrowser.startExtract(false)"
      @extractSelected="archiveBrowser.startExtract(true)"
      @cancelExtract="archiveBrowser.cancelExtract()"
      @openOutputDir="archiveBrowser.openOutputDir()"
    />

    <!-- Passcode Re-entry Modal for Restarted Quark Tasks -->
    <div
      v-if="passcodePromptCard"
      class="passcode-reentry-overlay"
      @click.self="!passcodePromptBusy && (passcodePromptCard = null)"
    >
      <div class="passcode-reentry-card" role="dialog" aria-modal="true" aria-label="重新输入提取码">
        <h3>重新输入提取码</h3>
        <p>为保障隐私，应用重启后不保存提取码。请输入「{{ passcodePromptCard.title }}」的提取码以继续下载。</p>
        <form class="passcode-reentry-form" @submit.prevent="submitTaskPasscode">
          <input
            v-model="passcodePromptInput"
            type="text"
            placeholder="请输入提取码"
            autocomplete="off"
            spellcheck="false"
            maxlength="12"
            :disabled="passcodePromptBusy"
          />
          <button type="submit" :disabled="!passcodePromptInput.trim() || passcodePromptBusy">
            {{ passcodePromptBusy ? "恢复中..." : "继续下载" }}
          </button>
        </form>
        <p v-if="passcodePromptError" class="passcode-reentry-error" role="alert">
          {{ passcodePromptError }}
        </p>
      </div>
    </div>
  </div>
</template>

<style>
/* Global styles 在 main.ts */
.app-container {
  overflow-y: auto;
  height: 100vh;
  position: relative;
  scrollbar-gutter: stable;
  background: var(--bg-color);
  display: flex;
  flex-direction: column;
  transition: background-color 0.18s ease;
}
/* 独立下载页由内部 .list-container 负责滚动，避免外层与列表双重滚动条。 */
.app-container--downloads {
  overflow-y: hidden;
}
.app-container--viewer {
  scrollbar-gutter: auto;
}
.fade-view-enter-active,
.fade-view-leave-active {
  transition:
    opacity 0.22s ease,
    transform 0.22s ease;
}

.fade-view-leave-active {
  position: absolute;
  top: 0;
  left: 0;
  width: 100%;
}

.fade-view-enter-from,
.fade-view-leave-to {
  opacity: 0;
  transform: translateY(10px);
}
.passcode-reentry-overlay {
  position: fixed;
  inset: 0;
  z-index: 140;
  display: grid;
  place-items: center;
  padding: 16px;
  background: var(--overlay-bg);
  backdrop-filter: blur(4px);
}
.passcode-reentry-card {
  width: min(400px, 100%);
  padding: 20px;
  border-radius: 14px;
  background: var(--card-bg);
  border: 1px solid var(--border);
  box-shadow: 0 20px 50px var(--shadow-color);
  color: var(--text-main);
}
.passcode-reentry-card h3 {
  margin: 0 0 8px;
  font-size: 16px;
}
.passcode-reentry-card p {
  margin: 0 0 14px;
  font-size: 13px;
  color: var(--text-sub);
  line-height: 1.5;
}
.passcode-reentry-form {
  display: flex;
  gap: 8px;
}
.passcode-reentry-form input {
  flex: 1;
  min-width: 0;
  padding: 8px 12px;
  border-radius: 9px;
  border: 1px solid var(--border);
  background: var(--input-bg);
  color: var(--text-main);
  font-size: 14px;
}
.passcode-reentry-form button {
  padding: 8px 14px;
  border-radius: 9px;
  border: 0;
  background: var(--primary);
  color: var(--primary-text);
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
}
.passcode-reentry-form button:disabled {
  opacity: 0.45;
  cursor: default;
}
.passcode-reentry-error {
  margin-top: 10px !important;
  margin-bottom: 0 !important;
  color: var(--danger) !important;
}
</style>
