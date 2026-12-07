import { computed, ref, type Ref } from "vue";
import { DesktopService, type ArticleArchiveOptions, type Episode, type BookArchiveOptions, type BookSourceWork, type BookTextSource, type FileDownloadOptions, type LofterArchiveOptions, type MediaInfoResponse, type MediaSelection } from "../mygo";
import { audioKey, getUniqueVideoStreams } from "../utils/media";
import { extractCloudPasscode } from "../utils/url";
import { closeActiveActionMenu } from "./useActionMenu";
import { canUnlock, resolveParseTarget, type useCredentials } from "./useCredentials";
import type { GalleryCard, useDownloads } from "./useDownloads";
import { useMediaParser } from "./useMediaParser";
import { useMediaPreview } from "./useMediaPreview";
import { useMediaSelection } from "./useMediaSelection";

interface WorkflowOptions {
  credentials: Pick<ReturnType<typeof useCredentials>, "ensureInitialized" | "isInitialized" | "credentialError" | "getActiveAccountId" | "loginBilibili" | "loginQuark" | "loginBaidu" | "loginXunlei">;
  downloads: Pick<ReturnType<typeof useDownloads>, "submitting" | "doDownload">;
  downloadDirectory: Readonly<Ref<string>>;
  isHome: () => boolean;
  getAutoFilledPasscode?: (cleanedUrl: string) => string;
  onCapture: (cardId: string, preview?: string) => void;
}

export const isCollectionSite = (site: string) =>
  ["twitter", "bluesky", "instagram", "threads", "tiktok", "pinterest", "xiaohongshu"].includes(site);

const twitterID = /^[1-9][0-9]{0,19}$/;
const quickGifSelection = (media: MediaInfoResponse): MediaSelection | undefined => {
  if (media.siteId !== "twitter" || media.unavailableMedia !== 0 || media.mediaItems?.length !== 1 || media.article)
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

export function useMediaWorkflow(options: WorkflowOptions) {
  const { ensureInitialized, isInitialized, credentialError, getActiveAccountId, loginBilibili, loginQuark, loginBaidu, loginXunlei } = options.credentials;
  const { submitting, doDownload } = options.downloads;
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
  const url = ref("");
  const fileSharePasscode = ref("");
  const episodeOptions = ref<Episode[]>([]);
  const parsingSiteId = ref("");
  const isPreparing = ref(false);
  const switchingSource = ref(false);
  const sourceSwitchError = ref("");
  const discoveringSources = ref(false);
  const discoveryNotice = ref("");
  const discoveredAlternatives = ref<BookTextSource[]>([]);
  let snapshot: { url: string; media: MediaInfoResponse } | undefined;

  const mergeBookSources = (book: BookSourceWork, extra: BookTextSource[]): BookSourceWork => {
    if (!extra.length) return book;
    const merged: BookTextSource[] = [];
    const seen = new Set<string>();
    const add = (item: BookTextSource) => {
      const key = `${item.sourceId}\0${item.sourceUrl}`;
      if (seen.has(key)) return;
      seen.add(key);
      const active =
        book.activeSourceKind === "alternative"
          ? item.kind === "alternative" && item.sourceId === book.sourceId && item.sourceUrl === book.sourceUrl
          : item.kind === "original";
      merged.push({ ...item, active });
    };
    if (book.sources?.length) {
      book.sources.forEach(add);
    } else {
      add({
        kind: "original",
        sourceId: book.origin?.siteId || book.sourceId,
        sourceName: book.origin?.sourceName || book.sourceName,
        sourceUrl: book.origin?.sourceUrl || book.sourceUrl,
        edition: book.edition,
        revision: book.revision,
        active: book.activeSourceKind !== "alternative",
      });
    }
    extra.forEach(add);
    const rank = (item: BookTextSource) => {
      if (item.kind === "original") return 0;
      if (item.matchConfidence === "high" || !item.matchConfidence) return 1;
      if (item.matchConfidence === "insufficient") return 2;
      return 3;
    };
    merged.sort((a, b) => rank(a) - rank(b));
    return merged.length > 1 ? { ...book, sources: merged } : book;
  };

  const selectVideo = (id: number, codec: string, groupKey: string, streamKey: string) => {
    selectedVideoID.value = id;
    selectedVideoCodec.value = codec;
    selectedVideoGroupKey.value = groupKey;
    selectedVideoKey.value = streamKey;
  };

  const selectAudio = (id: number, key: string) => {
    selectedAudioID.value = id;
    selectedAudioKey.value = key;
  };

  const applyResult = (url: string, media: MediaInfoResponse) => {
    snapshot = { url: media.sourceUrl || url, media };
    initSelection(media);
    void loadPreviews(media);
  };

  const handleParse = async () => {
    if (!url.value.trim() || isPreparing.value || isParsing.value) return;
    const input = url.value;
    let target = resolveParseTarget(input, getActiveAccountId);
    if (!target.url) {
      const raw = input.trim();
      isPreparing.value = true;
      let recognized = false;
      try {
        if (/^https:\/\/\S+$/.test(raw)) recognized = await DesktopService.matchBookSource(raw);
      } catch {
        // 普通不支持链接沿用原有提示。
      } finally {
        isPreparing.value = false;
      }
      if (input !== url.value) return;
      if (!recognized) {
        parseError.value = "请粘贴可识别的作品或媒体链接";
        return;
      }
      target = { url: raw, siteId: "booksource", accountId: "" };
    }

    closeActiveActionMenu();
    discoveringSources.value = false;
    discoveryNotice.value = "";
    discoveredAlternatives.value = [];
    void DesktopService.cancelBookSourceDiscovery?.();
    parsingSiteId.value = target.siteId;
    isPreparing.value = true;
    let captured: { cardId: string; preview?: string } | undefined;
    try {
      const ready = await ensureInitialized();
      if (!ready && (target.siteId === "bilibili" || target.siteId === "quark" || target.siteId === "baidu" || target.siteId === "xunlei")) {
        parseError.value = credentialError.value;
        return;
      }
      const extractedPasscode =
        target.siteId === "quark" || target.siteId === "baidu" || target.siteId === "xunlei"
          ? extractCloudPasscode(input, target.siteId) ||
            options.getAutoFilledPasscode?.(target.url) ||
            ""
          : "";
      fileSharePasscode.value = extractedPasscode;
      if (target.siteId !== "booksource") target = resolveParseTarget(input, getActiveAccountId);
      if (url.value === input) url.value = target.url;
      const res = await parse(target.url, target.accountId, () => true, false, extractedPasscode);
      if (res) {
        episodeOptions.value = res.episodes?.length && !res.videoStreams?.length ? res.episodes : [];
        applyResult(target.url, res);
        const selection =
          !submitting.value && options.isHome() && quickGifSelection(res);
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
    if (captured) options.onCapture(captured.cardId, captured.preview);
  };

  const closeResourcePicker = () => {
    snapshot = undefined;
    fileSharePasscode.value = "";
    episodeOptions.value = [];
    switchingSource.value = false;
    sourceSwitchError.value = "";
    discoveringSources.value = false;
    discoveryNotice.value = "";
    discoveredAlternatives.value = [];
    clearMediaInfo();
    void DesktopService.cancelBookSourceDiscovery?.();
    void DesktopService.clearExtractSnapshot?.();
  };

  const handleDiscoverBookSources = async () => {
    const original = snapshot;
    if (!original || !original.media.bookSource || discoveringSources.value || switchingSource.value || isParsing.value)
      return;
    const originURL = original.media.bookSource.origin?.sourceUrl || original.url;
    discoveringSources.value = true;
    sourceSwitchError.value = "";
    discoveryNotice.value = "";
    try {
      const res = await DesktopService.discoverBookSources(originURL);
      if (snapshot !== original || !snapshot.media.bookSource) return;
      const alts = (res.sources ?? []).filter((item) => item.kind === "alternative");
      if (alts.length > 0) {
        discoveredAlternatives.value = alts;
        const nextBook = mergeBookSources(snapshot.media.bookSource, alts);
        const updated = { ...snapshot.media, bookSource: nextBook };
        mediaInfo.value = updated;
        snapshot = { ...snapshot, media: updated };
        discoveryNotice.value =
          res.failedSources > 0
            ? `已找到 ${alts.length} 个备选来源（另有 ${res.failedSources} 个书源查询失败）`
            : `已找到 ${alts.length} 个备选来源，可点击切换后核对目录`;
      } else {
        discoveryNotice.value =
          res.failedSources > 0
            ? "未找到可用备选来源（部分本地书源查询失败）"
            : "未在已启用的本地书源中找到备选来源";
      }
    } catch (error) {
      if (snapshot === original && discoveringSources.value) {
        sourceSwitchError.value = error instanceof Error ? error.message : "查找备选来源失败，请重试";
      }
    } finally {
      discoveringSources.value = false;
    }
  };

  const handleCancelBookSourceDiscovery = () => {
    if (!discoveringSources.value) return;
    discoveringSources.value = false;
    discoveryNotice.value = "已取消查找备选来源";
    void DesktopService.cancelBookSourceDiscovery?.();
  };

  const handleSwitchBookSource = async (targetSourceID: string, targetURL: string) => {
    const original = snapshot;
    if (!original || !original.media.bookSource || switchingSource.value || isParsing.value) return;
    const originURL = original.media.bookSource.origin?.sourceUrl || original.url;
    if (discoveringSources.value) {
      discoveringSources.value = false;
      void DesktopService.cancelBookSourceDiscovery?.();
    }
    switchingSource.value = true;
    sourceSwitchError.value = "";
    try {
      const switched = await DesktopService.switchBookSource(originURL, targetSourceID, targetURL);
      if (snapshot !== original) return;
      if (switched.bookSource) {
        const refreshed = (switched.bookSource.sources ?? []).filter((item) => item.kind === "alternative");
        if (refreshed.length > 0 && discoveredAlternatives.value.length > 0) {
          discoveredAlternatives.value = discoveredAlternatives.value.map((prev) => {
            const match = refreshed.find(
              (cur) => cur.sourceId === prev.sourceId && cur.sourceUrl === prev.sourceUrl,
            );
            return match ? { ...prev, ...match } : prev;
          });
        }
      }
      const merged =
        switched.bookSource && discoveredAlternatives.value.length > 0
          ? { ...switched, bookSource: mergeBookSources(switched.bookSource, discoveredAlternatives.value) }
          : switched;
      mediaInfo.value = merged;
      applyResult(originURL, merged);
    } catch (error) {
      if (snapshot === original) {
        sourceSwitchError.value = error instanceof Error ? error.message : "切换正文来源失败，请重试";
      }
    } finally {
      switchingSource.value = false;
    }
  };

  const handleEpisode = async (episodeURL: string) => {
    if (!episodeOptions.value.some((ep) => ep.url === episodeURL)) return;
    snapshot = undefined;
    selectVideo(-1, "", "", "");
    selectAudio(-1, "");
    const res = await parseEpisode(episodeURL);
    if (res) applyResult(episodeURL, res);
  };

  const handleStartDownload = async (
    mode: string,
    format: string,
    archive?: LofterArchiveOptions,
    book?: BookArchiveOptions,
  ) => {
    if (
      isParsing.value ||
      !snapshot ||
      mediaInfo.value !== snapshot.media ||
      (selectedEpisodeURL.value && snapshot.url !== selectedEpisodeURL.value)
    )
      return;
    const original = snapshot;
    const { url, media } = original;

    const params = {
      Title: media.title,
      MediaID: media.id,
      SpeedLimit: 0,
      URL: book ? (media.bookSource?.origin?.sourceUrl || url) : url,
      MediaSelections: [],
      LofterArchive: archive,
      BookArchive: book,
      Mode: mode,
      AudioFormat: format,
      CoverPreview: media.bookSource?.coverPreview ?? previewMap.value[media.coverUrl] ?? "",
      PreviewURLs:
        mode === "images"
          ? (media.images ?? [])
              .filter((img) => selectedImages.value.includes(img.index))
              .map((img) => img.url)
          : [media.coverUrl],
      AccountID: media.usedAccountId,
      OutputDir: options.downloadDirectory.value,
      VideoID: archive || book || mode === "images" || mode === "audio" ? -1 : selectedVideoID.value,
      VideoCodec: archive || book || mode === "images" || mode === "audio" ? "" : selectedVideoCodec.value,
      VideoKey: archive || book || mode === "images" || mode === "audio" ? "" : selectedVideoKey.value,
      AudioKey: mode === "audio" || mode === "complete" ? selectedAudioKey.value : "",
      AudioID: archive || book || mode === "images" || mode === "video" ? -1 : selectedAudioID.value,
      SelectedImage: mode === "images" ? selectedImages.value : [],
    };

    if ((await doDownload(params, media, previewMap.value)) && snapshot === original && mediaInfo.value === media)
      closeResourcePicker();
  };

  const handleLofterCollection = async (url: string) => {
    const original = snapshot;
    if (!original || isParsing.value || original.media.lofterWork?.collectionUrl !== url) return;
    const result = await parse(url, original.media.usedAccountId, () => snapshot === original);
    if (result) applyResult(url, result);
  };

  const handleArticleArchive = async (archive: ArticleArchiveOptions) => {
    if (isParsing.value || !snapshot || mediaInfo.value !== snapshot.media) return;
    const original = snapshot;
    const { url, media } = original;
    if (!media.article) return;
    const coverKey = media.article.coverUrl || media.coverUrl;
    const params = {
      MediaSelections: [],
      ArticleArchive: archive,
      LofterArchive: undefined,
      BookArchive: undefined,
      Title: media.article.title || media.title,
      MediaID: media.id,
      SpeedLimit: 0,
      URL: url,
      Mode: "archive",
      AudioFormat: "",
      PreviewURLs: coverKey ? [coverKey] : [],
      CoverPreview: coverKey ? (previewMap.value[coverKey] ?? "") : "",
      AccountID: media.usedAccountId,
      OutputDir: options.downloadDirectory.value,
      VideoID: -1,
      VideoCodec: "",
      VideoKey: "",
      AudioID: -1,
      AudioKey: "",
      SelectedImage: [],
    };
    if ((await doDownload(params, media, previewMap.value)) && snapshot === original && mediaInfo.value === media)
      closeResourcePicker();
  };

  const handleCollectionDownload = async (
    selection: MediaSelection[],
    onAccepted?: (card: GalleryCard) => void,
  ) => {
    if (isParsing.value || !snapshot || mediaInfo.value !== snapshot.media) return;
    const original = snapshot;
    const { url, media } = original;
    if (!isCollectionSite(media.siteId)) return;
    const params = {
      MediaSelections: selection,
      LofterArchive: undefined,
      Title: media.title,
      MediaID: media.id,
      SpeedLimit: 0,
      URL: url,
      Mode: "complete",
      AudioFormat: "",
      PreviewURLs: media.mediaItems
        .filter((item) => selection.some((selected) => selected.MediaID === item.id))
        .map((item) => item.coverUrl),
      CoverPreview: "",
      AccountID: "",
      OutputDir: options.downloadDirectory.value,
      VideoID: -1,
      VideoCodec: "",
      VideoKey: "",
      AudioID: -1,
      AudioKey: "",
      SelectedImage: [],
    };
    if ((await doDownload(params, media, previewMap.value, onAccepted)) && snapshot === original && mediaInfo.value === media)
      closeResourcePicker();
  };

  const uniqueVideoStreams = computed(() => {
    if (!mediaInfo.value) return [];
    return getUniqueVideoStreams(mediaInfo.value.videoStreams || []);
  });

  const showUnlockCard = computed(() =>
    canUnlock(mediaInfo.value, isInitialized.value, getActiveAccountId("bilibili")),
  );

  const isFileShareLoggedIn = computed(() => {
    const siteId = mediaInfo.value?.fileShare?.siteId;
    return Boolean(siteId && isInitialized.value && getActiveAccountId(siteId));
  });

  const handleFileSharePasscode = async (code: string) => {
    const original = snapshot;
    if (!original || !original.media.fileShare || isParsing.value) return;
    const trimmed = code.trim();
    if (!trimmed) return;
    fileSharePasscode.value = trimmed;
    const accountId = getActiveAccountId(original.media.siteId) || original.media.usedAccountId;
    const res = await parse(original.url, accountId, () => snapshot === original, false, trimmed);
    if (res) applyResult(original.url, res);
  };

  const handleFileShareLogin = () => {
    const original = snapshot;
    const siteId = original?.media.fileShare?.siteId;
    const loginFn = siteId === "baidu" ? loginBaidu : siteId === "xunlei" ? loginXunlei : loginQuark;
    void loginFn(async (accountId, isCurrent) => {
      if (!original || !original.media.fileShare) return;
      const canApply = () =>
        isCurrent() && snapshot === original && mediaInfo.value === original.media;
      if (!canApply() || isParsing.value) return;
      const res = await parse(original.url, accountId, canApply, false, fileSharePasscode.value);
      if (res) applyResult(original.url, res);
    });
  };

  const handleFileShareDownload = async (fileDownload: FileDownloadOptions) => {
    if (isParsing.value || !snapshot || mediaInfo.value !== snapshot.media) return;
    const original = snapshot;
    const { url, media } = original;
    if (!media.fileShare) return;
    const accountId = getActiveAccountId(media.siteId) || media.usedAccountId;
    const params = {
      MediaSelections: [],
      ArticleArchive: undefined,
      LofterArchive: undefined,
      BookArchive: undefined,
      FileDownload: {
        ...fileDownload,
        passcode: fileDownload.passcode || fileSharePasscode.value,
      },
      Title: media.fileShare.title || media.title,
      MediaID: media.id,
      SpeedLimit: 0,
      URL: url,
      Mode: "file",
      AudioFormat: "",
      PreviewURLs: [],
      CoverPreview: "",
      AccountID: accountId,
      OutputDir: options.downloadDirectory.value,
      VideoID: -1,
      VideoCodec: "",
      VideoKey: "",
      AudioID: -1,
      AudioKey: "",
      SelectedImage: [],
    };
    if ((await doDownload(params, media, previewMap.value)) && snapshot === original && mediaInfo.value === media)
      closeResourcePicker();
  };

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
        const previousAudio = res.audioStreams?.find((audio) => audio.id === oldAudioId);
        if (previousAudio) selectAudio(previousAudio.id, audioKey(previousAudio));
      }
    });
  };

  return {
    url, fileSharePasscode, isFileShareLoggedIn, mediaInfo, isParsing, isPreparing, parsingSiteId, parseError, episodeError,
    switchingSource, sourceSwitchError, discoveringSources, discoveryNotice,
    episodeOptions, selectedEpisodeURL, previewMap, selectedImages, toggleImage, toggleAllImages,
    selectedVideoID, selectedVideoCodec, selectedVideoGroupKey, selectedVideoKey, selectedAudioID, selectedAudioKey,
    selectVideo, selectAudio, uniqueVideoStreams, showUnlockCard, handleParse, closeResourcePicker,
    handleEpisode, handleStartDownload, handleLofterCollection, handleCollectionDownload, handleArticleArchive,
    handleFileSharePasscode, handleFileShareLogin, handleFileShareDownload,
    handleSwitchBookSource, handleDiscoverBookSources, handleCancelBookSourceDiscovery, handleUnlock,
  };
}
