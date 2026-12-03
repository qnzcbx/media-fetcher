<script setup lang="ts">
import RecycleConfirmation from "./components/download/RecycleConfirmation.vue";
import LifecycleModal, { type LifecycleModalMode } from "./components/common/LifecycleModal.vue";
import { ref, computed, watch, nextTick, onMounted, onUnmounted } from "vue";
import { isMyGo } from "mygo-runtime";
import AppHeader from "./components/home/AppHeader.vue";
import HomeCreativeLogo from "./components/home/HomeCreativeLogo.vue";
import LinkInput from "./components/home/LinkInput.vue";
import MediaParsingOverlay from "./components/home/MediaParsingOverlay.vue";
import SupportedSites from "./components/home/SupportedSites.vue";
import MediaCollectionGrid from "./components/media/MediaCollectionGrid.vue";
import ResourcePicker from "./components/media/ResourcePicker.vue";
import LofterPicker from "./components/media/LofterPicker.vue";
import CredentialModal from "./components/credential/CredentialModal.vue";
import BilibiliQRModal from "./components/credential/BilibiliQRModal.vue";
import DownloadGallery from "./components/download/DownloadGallery.vue";
import DownloadGalleryDrawer from "./components/download/DownloadGalleryDrawer.vue";
import SettingsDrawer from "./components/settings/SettingsDrawer.vue";
import DownloadsView from "./views/DownloadsView.vue";
import LocalViewerPage from "./views/LocalViewerPage.vue";

import {
  DesktopService,
  events,
  type Episode,
  type LifecycleEvent,
  type MediaInfoResponse,
  type SafeAccount,
  type MediaSelection,
} from "./mygo";
import { canUnlock, resolveParseTarget, useCredentials } from "./composables/useCredentials";
import { useMediaParser } from "./composables/useMediaParser";
import { useMediaPreview } from "./composables/useMediaPreview";
import { useMediaSelection } from "./composables/useMediaSelection";
import { useDownloads, type GalleryCard } from "./composables/useDownloads";
import { useMediaCapture } from "./composables/useMediaCapture";
import { usePreferences } from "./composables/usePreferences";
import { useCreativeLogoHost } from "./composables/useCreativeLogoHost";
import { useSmartClipboard } from "./composables/useSmartClipboard";
import { closeActiveActionMenu } from "./composables/useActionMenu";
import { pasteLinkFromTray } from "./utils/lifecycle";
import { getUniqueVideoStreams } from "./utils/media";

// Composables
const {
  accounts,
  logout,
  showAuthManage,
  showBiliQRModal,
  qrUrl,
  qrStatus,
  ensureInitialized,
  isInitialized,
  credentialError,
  getActiveAccountId,
  loginBilibili,
  closeQRModal,
} = useCredentials();

const {
  isParsing,
  parseError,
  episodeError,
  selectedEpisodeURL,
  parseEpisode,
  mediaInfo,
  parse,
  clearMediaInfo,
} = useMediaParser();
const { previewMap, loadPreviews } = useMediaPreview();
const {
  selectedVideoID,
  selectedVideoCodec,
  selectedVideoGroupKey,
  selectedVideoKey,
  selectedAudioID,
  selectedAudioKey,
  selectedImages,
  initSelection,
  toggleImage,
  toggleAllImages,
} = useMediaSelection();

const {
  isDownloading,
  cards,
  error: downloadError,
  doDownload,
  doCancel,
  act,
  removeMultiple,
  recycleMultiple,
  managementError,
  isRemoving,
  recycleConfirmation,
  confirmRecycle,
  refreshFileStates,
} = useDownloads();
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

// State
const currentView = ref<"home" | "downloads">("home");
const homeContent = ref<HTMLElement | null>(null);
const drawerOpen = ref(false);
const appContainer = ref<HTMLElement>();
const viewerId = ref("");
const viewerCard = computed(() => cards.value.find((card) => card.id === viewerId.value));
let previousScroll = 0;
let previousFocus: HTMLElement | null = null;
const closeViewer = async () => {
  viewerId.value = "";
  await nextTick();
  if (appContainer.value) appContainer.value.scrollTop = previousScroll;
  previousFocus?.focus({ preventScroll: true });
  previousFocus = null;
};
const handleDownloadAction = (card: GalleryCard, action: string) => {
  if (action === "view") {
    previousScroll = appContainer.value?.scrollTop ?? 0;
    previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    viewerId.value = card.id;
  } else {
    void act(card, action);
  }
};
watch(viewerCard, (card) => { if (!card && viewerId.value) void closeViewer(); });
const settingsOpen = ref(false);
const trayAvailable = ref(true);
const notificationsSupported = ref(true);
const lifecycleModalMode = ref<LifecycleModalMode>(null);
const lifecycleModalActiveDownload = ref(false);
const lifecycleModalBusy = ref(false);
const highlightedRecordId = ref("");
let highlightTimer: ReturnType<typeof setTimeout> | undefined;
const parsingSiteId = ref("");
const isPreparing = ref(false);
const pickerMedia = computed(() => (isPreparing.value || viewerCard.value ? null : mediaInfo.value));
const isHomeParsing = computed(
  () =>
    currentView.value === "home" && !pickerMedia.value && (isPreparing.value || isParsing.value),
);

const creativeLogoMode = computed(() => preferences.value.creativeLogoMode);
const creativeLogoArtwork = computed(() => preferences.value.creativeLogoArtwork);
const logoHost = useCreativeLogoHost({
  mode: creativeLogoMode,
  fixedArtwork: creativeLogoArtwork,
  currentView,
  isParsing: isHomeParsing,
});
const captureMedia = useMediaCapture(
  homeContent,
  computed(
    () =>
      currentView.value === "home" &&
      !logoHost.windowSuspended.value &&
      !drawerOpen.value &&
      !viewerCard.value &&
      !settingsOpen.value &&
      !showAuthManage.value &&
      lifecycleModalMode.value === null,
  ),
);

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
  () => isParsing.value || isPreparing.value || isDownloading.value || logoutBusy.value,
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

const url = ref("");
const episodeOptions = ref<Episode[]>([]);
let snapshot: { url: string; media: MediaInfoResponse } | undefined;

const autoDetectClipboardEnabled = computed(() => preferences.value.autoDetectClipboard);
const isClipboardCheckBlocked = computed(
  () =>
    !!viewerCard.value ||
    isPreparing.value ||
    isParsing.value ||
    Boolean(mediaInfo.value) ||
    showAuthManage.value ||
    showBiliQRModal.value ||
    lifecycleModalMode.value !== null,
);
const {
  autoFillNotice,
  clearAutoFillNotice,
  showFeedbackNotice,
  wasRecentlyAutoFilled,
  triggerCheck: triggerClipboardCheck,
  markWindowHidden,
  markUserCleared,
  markManualInput,
} = useSmartClipboard({
  autoDetectEnabled: autoDetectClipboardEnabled,
  currentView,
  inputUrl: url,
  isBusy: isClipboardCheckBlocked,
  onClearError: () => {
    parseError.value = "";
  },
});

const syncLifecyclePrefs = async () => {
  if (!isMyGo()) return;
  try {
    await DesktopService.syncLifecyclePreferences({
      closeBehavior: preferences.value.closeBehavior,
      downloadNotifications: preferences.value.downloadNotifications,
      downloadDirectory: preferences.value.downloadDirectory,
    });
  } catch {
    /* 生命周期同步失败不阻断前端交互。 */
  }
};

const syncViewContext = () => {
  if (!isMyGo()) return;
  void DesktopService.setViewContext(viewerCard.value ? "viewer" : currentView.value, drawerOpen.value && !viewerCard.value).catch(() => {});
};

const focusDownloadRecord = (recordId?: string) => {
  if (viewerCard.value) void closeViewer();
  drawerOpen.value = false;
  settingsOpen.value = false;
  lifecycleModalMode.value = null;
  currentView.value = "downloads";
  refreshFileStates();
  if (highlightTimer !== undefined) {
    clearTimeout(highlightTimer);
    highlightTimer = undefined;
  }
  highlightedRecordId.value = recordId || "";
  if (recordId) {
    highlightTimer = setTimeout(() => {
      highlightedRecordId.value = "";
      highlightTimer = undefined;
    }, 3600);
  }
};

const handleTrayPaste = async () => {
  if (viewerCard.value) await closeViewer();
  drawerOpen.value = false;
  settingsOpen.value = false;
  lifecycleModalMode.value = null;
  currentView.value = "home";
  const result = await pasteLinkFromTray({
    getInput: () => url.value,
    setInput: (value) => {
      parseError.value = "";
      url.value = value;
    },
    markHandledText: (text) => markManualInput(text),
    wasRecentlyAutoFilled,
  });
  if (result.message) {
    showFeedbackNotice(result.message);
  }
};

const handleLifecycleEvent = (ev: LifecycleEvent) => {
  switch (ev.action) {
    case "open-home":
      if (viewerCard.value) void closeViewer();
      drawerOpen.value = false;
      settingsOpen.value = false;
      currentView.value = "home";
      break;
    case "tray-paste":
      void handleTrayPaste();
      break;
    case "open-downloads":
      focusDownloadRecord();
      break;
    case "open-download":
      focusDownloadRecord(ev.recordId);
      break;
    case "open-settings":
      settingsOpen.value = true;
      break;
    case "prompt-close":
      if (typeof ev.trayAvailable === "boolean") trayAvailable.value = ev.trayAvailable;
      lifecycleModalActiveDownload.value = Boolean(ev.activeDownload || isDownloading.value);
      lifecycleModalBusy.value = false;
      lifecycleModalMode.value = "close";
      break;
    case "prompt-quit-downloading":
      if (typeof ev.trayAvailable === "boolean") trayAvailable.value = ev.trayAvailable;
      lifecycleModalActiveDownload.value = true;
      lifecycleModalBusy.value = false;
      lifecycleModalMode.value = "quit-downloading";
      break;
    case "window-hidden":
      lifecycleModalMode.value = null;
      markWindowHidden();
      logoHost.onWindowSuspended();
      break;
    case "window-minimized":
      logoHost.onWindowSuspended();
      break;
    case "window-restored":
      logoHost.onWindowRestored();
      break;
  }
};

const handleCloseModalHide = async (remember: boolean) => {
  if (remember) {
    setCloseBehavior("tray");
  }
  lifecycleModalMode.value = null;
  if (!isMyGo()) return;
  if (remember) {
    await syncLifecyclePrefs();
  }
  await DesktopService.hideToTray().catch(() => {});
};

const handleCloseModalQuit = async (remember: boolean) => {
  if (remember) {
    setCloseBehavior("quit");
  }
  lifecycleModalMode.value = null;
  if (!isMyGo()) return;
  if (remember) {
    await syncLifecyclePrefs();
  }
  await DesktopService.requestQuit().catch(() => {});
};

const handleForceQuit = async () => {
  if (!isMyGo()) {
    lifecycleModalMode.value = null;
    return;
  }
  lifecycleModalBusy.value = true;
  try {
    await DesktopService.confirmForceQuit();
  } catch {
    lifecycleModalBusy.value = false;
  }
};

watch(
  () => [
    preferences.value.closeBehavior,
    preferences.value.downloadNotifications,
    preferences.value.downloadDirectory,
  ],
  () => {
    void syncLifecyclePrefs();
  },
);

watch([currentView, drawerOpen, viewerId], () => {
  syncViewContext();
});

let offLifecycle: (() => void) | undefined;

onMounted(() => {
  if (!isMyGo()) return;
  offLifecycle = events.lifecycle.on(handleLifecycleEvent);
  void syncLifecyclePrefs();
  syncViewContext();
  void DesktopService.getLifecycleState()
    .then((state) => {
      trayAvailable.value = state.trayAvailable;
      notificationsSupported.value = state.notificationsSupported;
    })
    .catch(() => {});
});

onUnmounted(() => {
  offLifecycle?.();
  if (highlightTimer !== undefined) {
    clearTimeout(highlightTimer);
    highlightTimer = undefined;
  }
});

const handleToggleAutoDetectClipboard = (enabled: boolean) => {
  setAutoDetectClipboard(enabled);
  if (enabled) {
    triggerClipboardCheck("enable");
  } else {
    clearAutoFillNotice();
  }
};

const openCredentials = () => {
  showAuthManage.value = true;
  void ensureInitialized();
};

const applyResult = (url: string, media: MediaInfoResponse) => {
  snapshot = { url: media.sourceUrl || url, media };
  initSelection(media);
  void loadPreviews(media);
};

const twitterID = /^[1-9][0-9]{0,19}$/;
const quickGifSelection = (media: MediaInfoResponse): MediaSelection | undefined => {
  if (media.siteId !== "twitter" || media.unavailableMedia !== 0 || media.mediaItems?.length !== 1)
    return;
  const item = media.mediaItems[0];
  if (item.type !== "animated" || !twitterID.test(item.postId) || !twitterID.test(item.id)) return;
  // 解析器已按实际分辨率、帧率和码率排序。
  const stream = item.progressiveStreams?.find(
    (candidate) =>
      candidate.container === "mp4" &&
      !!candidate.stream_key?.trim() &&
      candidate.stream_key.length <= 2048,
  );
  if (stream?.stream_key)
    return { PostID: item.postId, MediaID: item.id, StreamKey: stream.stream_key };
};

const handleParse = async () => {
  if (!url.value.trim() || isPreparing.value || isParsing.value) return;
  const input = url.value;
  let target = resolveParseTarget(input, getActiveAccountId);
  if (!target.url) {
    parseError.value = "未找到支持的链接 (Bilibili / YouTube / X / LOFTER)";
    return;
  }

  closeActiveActionMenu();
  parsingSiteId.value = target.siteId;
  isPreparing.value = true;
  let captured: { cardId: string; preview?: string } | undefined;
  try {
    const ready = await ensureInitialized();
    if (!ready && target.siteId === "bilibili") {
      parseError.value = credentialError.value;
      return;
    }
    target = resolveParseTarget(input, getActiveAccountId);
    if (url.value === input) url.value = target.url;
    const res = await parse(target.url, target.accountId);
    if (res) {
      episodeOptions.value = res.episodes?.length && !res.videoStreams?.length ? res.episodes : [];
      applyResult(target.url, res);
      const selection =
        !isDownloading.value && currentView.value === "home" && quickGifSelection(res);
      if (selection) {
        await handleCollectionDownload([selection], (card) => {
          captured = { cardId: card.id, preview: previewMap.value[res.mediaItems[0].coverUrl] };
        });
      }
    }
  } finally {
    isPreparing.value = false;
    parsingSiteId.value = "";
  }
  if (captured) void captureMedia(captured.cardId, captured.preview);
};

const closeResourcePicker = () => {
  snapshot = undefined;
  episodeOptions.value = [];
  clearMediaInfo();
  void DesktopService.clearExtractSnapshot?.();
};

const handleEpisode = async (episodeURL: string) => {
  if (!episodeOptions.value.some((ep) => ep.url === episodeURL)) return;
  snapshot = undefined;
  selectedVideoID.value = -1;
  selectedVideoCodec.value = "";
  selectedVideoGroupKey.value = "";
  selectedVideoKey.value = "";
  selectedAudioID.value = -1;
  selectedAudioKey.value = "";
  const res = await parseEpisode(episodeURL);
  if (res) applyResult(episodeURL, res);
};

const handleStartDownload = async (
  mode: string,
  format: string,
  archive?: import("./mygo").LofterArchiveOptions,
) => {
  if (
    isParsing.value ||
    !snapshot ||
    mediaInfo.value !== snapshot.media ||
    (selectedEpisodeURL.value && snapshot.url !== selectedEpisodeURL.value)
  )
    return;
  const { url, media } = snapshot;

  const params = {
    URL: url,
    MediaSelections: [],
    LofterArchive: archive,
    Mode: mode,
    AudioFormat: format,
    CoverPreview: previewMap.value[media.coverUrl] ?? "",
    PreviewURLs:
      mode === "images"
        ? (media.images ?? [])
            .filter((img) => selectedImages.value.includes(img.index))
            .map((img) => img.url)
        : [media.coverUrl],
    AccountID: media.usedAccountId,
    OutputDir: preferences.value.downloadDirectory,
    VideoID: archive || mode === "images" || mode === "audio" ? -1 : selectedVideoID.value,
    VideoCodec: archive || mode === "images" || mode === "audio" ? "" : selectedVideoCodec.value,
    VideoKey: archive || mode === "images" || mode === "audio" ? "" : selectedVideoKey.value,
    AudioKey: mode === "audio" || mode === "complete" ? selectedAudioKey.value : "",
    AudioID: archive || mode === "images" || mode === "video" ? -1 : selectedAudioID.value,
    SelectedImage: mode === "images" ? selectedImages.value : [],
  };

  if ((await doDownload(params, media, previewMap.value)) && mediaInfo.value === media)
    closeResourcePicker();
};

const handleLofterCollection = async (url: string) => {
  const original = snapshot;
  if (!original || isParsing.value || original.media.lofterWork?.collectionUrl !== url) return;
  const result = await parse(url, original.media.usedAccountId, () => snapshot === original);
  if (result) applyResult(url, result);
};

const isCollectionSite = (site: string) =>
  ["twitter", "bluesky", "instagram", "tiktok"].includes(site);

const handleCollectionDownload = async (
  selection: MediaSelection[],
  onAccepted?: (card: GalleryCard) => void,
) => {
  if (isParsing.value || !snapshot || mediaInfo.value !== snapshot.media) return;
  const { url, media } = snapshot;
  if (!isCollectionSite(media.siteId)) return;
  const params = {
    MediaSelections: selection,
    LofterArchive: undefined,
    URL: url,
    Mode: "complete",
    AudioFormat: "",
    PreviewURLs: media.mediaItems
      .filter((item) => selection.some((selected) => selected.MediaID === item.id))
      .map((item) => item.coverUrl),
    CoverPreview: "",
    AccountID: "",
    OutputDir: preferences.value.downloadDirectory,
    VideoID: -1,
    VideoCodec: "",
    VideoKey: "",
    AudioID: -1,
    AudioKey: "",
    SelectedImage: [],
  };
  if ((await doDownload(params, media, previewMap.value, onAccepted)) && mediaInfo.value === media)
    closeResourcePicker();
};

const uniqueVideoStreams = computed(() => {
  if (!mediaInfo.value) return [];
  return getUniqueVideoStreams(mediaInfo.value.videoStreams || []);
});

const showUnlockCard = computed(() =>
  canUnlock(mediaInfo.value, isInitialized.value, getActiveAccountId("bilibili")),
);

const handleUnlock = () => {
  const original = snapshot;
  if (!original || !showUnlockCard.value || isParsing.value) return;
  void loginBilibili(async (accountId, isCurrent) => {
    const canApply = () =>
      isCurrent() && snapshot === original && mediaInfo.value === original.media;
    if (!canApply() || isParsing.value) return;
    const oldAudioId = selectedAudioID.value;
    const res = await parse(original.url, accountId, canApply, !!selectedEpisodeURL.value);
    if (res) {
      applyResult(original.url, res);
      if (res.audioStreams?.some((audio) => audio.id === oldAudioId)) {
        const audio = res.audioStreams.find((audio) => audio.id === oldAudioId)!;
        selectedAudioID.value = audio.id;
        selectedAudioKey.value = `${audio.id}|${audio.codec}|${audio.kind ?? ""}`;
      }
    }
  });
};
</script>

<template>
  <RecycleConfirmation
    :action="
      logoutTarget
        ? {
            title: '退出账号',
            name: logoutTarget.name || 'Bilibili',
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

  <div ref="appContainer" class="app-container" :class="{ 'app-container--downloads': currentView === 'downloads' || viewerCard, 'app-container--viewer': viewerCard }">
    <template v-if="currentView === 'home'">
      <AppHeader v-show="!viewerCard" @openCredentials="openCredentials" @openSettings="settingsOpen = true" />

      <main v-show="!viewerCard" ref="homeContent" class="main-content" :class="{ 'no-downloads': cards.length === 0 }">
        <HomeCreativeLogo
          :mode="preferences.creativeLogoMode"
          :resolvedLogo="logoHost.resolvedLogo.value"
          :theme="resolvedTheme"
          :quiet="logoHost.quiet.value"
          :windowSuspended="logoHost.windowSuspended.value"
          :windowRestoreSeq="logoHost.windowRestoreSeq.value"
          :manualSwitchSeq="logoHost.manualSwitchSeq.value"
          :consumeHomeMountEntrance="logoHost.consumeHomeMountEntrance"
          :consumeWindowRestoreEntrance="logoHost.consumeWindowRestoreEntrance"
        />

        <LinkInput
          data-capture-source
          v-model="url"
          :isParsing="isPreparing || isParsing"
          @submit="
            clearAutoFillNotice();
            handleParse();
          "
          @pasteError="(msg) => (parseError = msg)"
          @pasteSuccess="
            (text) => {
              parseError = '';
              markManualInput(text);
            }
          "
          @clear="markUserCleared"
          @inputFocus="logoHost.onInputFocus"
          @inputBlur="logoHost.onInputBlur"
          @inputActivity="logoHost.onInputActivity"
        />

        <SupportedSites />

        <div
          v-if="!mediaInfo && autoFillNotice"
          class="clipboard-feedback"
          role="status"
          aria-live="polite"
        >
          {{ autoFillNotice }}
        </div>

        <div class="error-msg" v-if="!mediaInfo && (parseError || credentialError)" role="alert">
          {{ parseError || credentialError }}
        </div>

        <DownloadGallery
          :cards="cards"
          :busy="isDownloading || isRemoving"
          :error="drawerOpen ? '' : downloadError || (recycleConfirmation ? '' : managementError)"
          @action="handleDownloadAction"
          @cancel="doCancel"
          @openDrawer="
            drawerOpen = true;
            refreshFileStates();
          "
          @openView="
            currentView = 'downloads';
            refreshFileStates();
          "
        />
      </main>
      <MediaParsingOverlay :active="isHomeParsing && !viewerCard" :siteId="parsingSiteId" />
    </template>

    <Transition name="fade-view">
      <DownloadsView
        v-if="currentView === 'downloads'"
        v-show="!viewerCard"
        :cards="cards"
        :busy="isDownloading || isRemoving"
        :error="downloadError || (recycleConfirmation ? '' : managementError)"
        :highlightRecordId="highlightedRecordId"
        @action="handleDownloadAction"
        @cancel="doCancel"
        @back="currentView = 'home'"
        @removeSelected="removeMultiple"
        @recycleSelected="recycleMultiple"
      />
    </Transition>

    <LocalViewerPage v-if="viewerCard" :key="viewerCard.id" :card="viewerCard" :action-error="recycleConfirmation ? '' : managementError" @back="closeViewer" @action="handleDownloadAction" />

    <DownloadGalleryDrawer
      :open="drawerOpen && !viewerCard"
      :cards="cards"
      :busy="isDownloading || isRemoving"
      :error="downloadError || (recycleConfirmation ? '' : managementError)"
      @action="handleDownloadAction"
      @cancel="doCancel"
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
      v-if="pickerMedia && isCollectionSite(pickerMedia.siteId)"
      :items="pickerMedia.mediaItems"
      :unavailable="pickerMedia.unavailableMedia"
      :previewMap="previewMap"
      :busy="isDownloading"
      :error="downloadError"
      @close="closeResourcePicker"
      @download="handleCollectionDownload"
    />

    <LofterPicker
      v-else-if="pickerMedia?.lofterWork || pickerMedia?.lofterCollection"
      :media="pickerMedia"
      :previewMap="previewMap"
      :selectedImages="selectedImages"
      :busy="isDownloading"
      :parsing="isParsing"
      :error="parseError || downloadError"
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
      :parseError="episodeError || parseError || credentialError || downloadError"
      :downloadBusy="isDownloading"
      :previewMap="previewMap"
      :selectedVideoID="selectedVideoID"
      :selectedVideoCodec="selectedVideoCodec"
      :selectedVideoGroupKey="selectedVideoGroupKey"
      :selectedVideoKey="selectedVideoKey"
      :selectedAudioID="selectedAudioID"
      :selectedAudioKey="selectedAudioKey"
      :uniqueVideoStreams="uniqueVideoStreams"
      :showUnlockCard="showUnlockCard"
      :defaultAudioFormat="preferences.defaultAudioFormat"
      @close="closeResourcePicker"
      @startDownload="handleStartDownload"
      @update:selectedVideo="
        (id, codec, groupKey, streamKey) => {
          selectedVideoID = id;
          selectedVideoCodec = codec;
          selectedVideoGroupKey = groupKey;
          selectedVideoKey = streamKey;
        }
      "
      @update:selectedAudio="
        (id, key) => {
          selectedAudioID = id;
          selectedAudioKey = key;
        }
      "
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
    />

    <!-- Auth QR Modal -->
    <BilibiliQRModal
      v-if="showBiliQRModal"
      :qrUrl="qrUrl"
      :qrStatus="qrStatus"
      @close="closeQRModal"
    />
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
.main-content {
  flex: 1;
  padding: 18px 20px 24px;
  max-width: 720px;
  margin: 0 auto;
  width: 100%;
  display: flex;
  flex-direction: column;
  transition: all 0.3s ease;
}

.main-content.no-downloads {
  margin-top: 4vh;
}

.error-msg {
  color: var(--error-text);
  text-align: center;
  margin-top: 16px;
  background: var(--error-bg);
  padding: 10px;
  border-radius: 8px;
}

.clipboard-feedback {
  align-self: center;
  margin-top: 12px;
  padding: 5px 12px;
  border-radius: 999px;
  font-size: 12px;
  color: var(--selection-text);
  background: var(--selection-bg);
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
</style>
