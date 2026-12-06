import { computed, onMounted, onUnmounted, ref } from "vue";
import { downloadAPI } from "../api/download";
import type {
  DownloadParams,
  DownloadRecord,
  MediaInfoResponse,
  ProgressInfo,
  DeletePlan,
} from "../mygo";
import {
  canExportPartialProgress,
  formatDownloadErrorSummary,
  isActiveStatus,
  isProcessingStage,
} from "../utils/downloadStatus";
import { decodeMediaError } from "../utils/parseError";
import type { MediaPreviews } from "./useMediaPreview";

type Request = Omit<DownloadParams, "TaskID">;
type CardSeed = Pick<GalleryCard, "kind" | "title" | "siteId" | "preview" | "resourceId" | "animated" | "itemId" | "format">;
export type GalleryCard = DownloadRecord & {
  itemId?: string;
  restoredTask?: boolean;
  taskProgress?: ProgressInfo;
  preview?: string;
  progress?: ProgressInfo;
  fileState?: string;
  canRecycle?: boolean;
  retry?: Request;
};

export interface DownloadToastItem {
  id: string;
  key: string;
  taskId: string;
  cardId: string;
  title: string;
  summary: string;
  tone: "warning" | "error";
  canExportPartial?: boolean;
}

export interface PartialExportPrompt {
  taskId: string;
  cardId: string;
  title: string;
  total: number;
  ready: number;
  missing: number;
}

export function createDownloads(api = downloadAPI) {
  const cards = ref<GalleryCard[]>([]);
  const error = ref("");
  const submitError = ref("");
  const removing = ref(false);
  const recycleConfirmation = ref<{
    ids: string[];
    names: string[];
    skipped: number;
    plan?: DeletePlan;
    deleteFiles: boolean;
  }>();
  const managementError = ref("");
  const toasts = ref<DownloadToastItem[]>([]);
  const detailsCardId = ref<string | null>(null);
  const detailsCard = computed(() =>
    detailsCardId.value ? cards.value.find((card) => card.id === detailsCardId.value) : undefined,
  );
  const exportPartialConfirmation = ref<PartialExportPrompt>();
  const exportingPartial = ref(false);
  const exportPartialError = ref("");
  const active = ref(new Map<string, { terminal: boolean; cards: GalleryCard[] }>());
  const submitting = ref(false);
  const isDownloading = computed(() => [...active.value.values()].some(task =>
    !task.terminal && task.cards.some(card => isActiveStatus(card.status) && card.status !== "paused")));
  const globalSpeed = computed(() => [...active.value.values()].reduce((speed, task) => {
    const card = task.cards.find(card => card.status === "running");
    return speed + (card?.taskProgress?.bytesPerSecond ?? 0);
  }, 0));
  const dismissed = new Set<string>();
  const pendingTaskEvents = new Map<string, ProgressInfo>();
  const seenToastKeys = new Set<string>();
  const toastTimers = new Map<string, ReturnType<typeof setTimeout>>();

  const dismissToast = (id: string) => {
    const timer = toastTimers.get(id);
    if (timer) {
      clearTimeout(timer);
      toastTimers.delete(id);
    }
    toasts.value = toasts.value.filter((item) => item.id !== id);
  };

  const clearToastDedupeForTask = (taskId: string) => {
    for (const key of seenToastKeys) {
      if (key.startsWith(taskId + ":")) seenToastKeys.delete(key);
    }
  };

  const pushDownloadToast = (
    taskId: string,
    card: GalleryCard | undefined,
    event: ProgressInfo,
    tone: "warning" | "error",
  ) => {
    const reasonKey = event.errorCode || event.pauseReason || event.stage;
    const dedupeKey = `${taskId}:${event.stage}:${reasonKey}`;
    if (seenToastKeys.has(dedupeKey)) return;
    seenToastKeys.add(dedupeKey);
    const id = `${dedupeKey}:${Date.now()}`;
    const cardTitle = card?.title?.trim() || "下载任务";
    const title =
      event.stage === "paused" && event.archiveTotal > 0
        ? `《${cardTitle}》部分章节未完成`
        : event.stage === "partial"
          ? `《${cardTitle}》部分下载未完成`
          : `《${cardTitle}》下载失败`;
    const summary = formatDownloadErrorSummary(event);
    const next: DownloadToastItem = {
      id,
      key: dedupeKey,
      taskId,
      cardId: card?.id ?? taskId,
      title,
      summary,
      tone,
      canExportPartial: canExportPartialProgress(event.stage === "paused" ? "paused" : card?.status, event),
    };
    const trimmed = toasts.value.filter((item) => item.taskId !== taskId);
    while (trimmed.length >= 3) {
      const oldest = trimmed.shift();
      if (oldest) {
        const timer = toastTimers.get(oldest.id);
        if (timer) {
          clearTimeout(timer);
          toastTimers.delete(oldest.id);
        }
      }
    }
    toasts.value = [...trimmed, next];
    const timer = setTimeout(() => dismissToast(id), 7000);
    const maybeNodeTimer = timer as unknown as { unref?: () => void };
    if (typeof maybeNodeTimer.unref === "function") {
      maybeNodeTimer.unref();
    }
    toastTimers.set(id, timer);
  };

  const clearAllToastTimers = () => {
    for (const timer of toastTimers.values()) clearTimeout(timer);
    toastTimers.clear();
  };

  const syncTasks = async () => {
    if (!api.tasks) return;
    for (const task of (await api.tasks()) ?? []) {
      if (active.value.has(task.taskId) || dismissed.has(task.taskId)) continue;
      const pending = pendingTaskEvents.get(task.taskId);
      pendingTaskEvents.delete(task.taskId);
      if ((pending?.stage ?? task.stage) === "finished") continue;
      const card = {
        id: task.taskId, taskId: task.taskId, siteId: task.siteId,
        title: task.title, kind: task.kind, sourceUrl: task.sourceUrl,
        createdAt: task.createdAt, completedAt: "", finalPath: "", thumbnail: "",
        preview: task.coverPreview || "",
        status: task.stage, resourceId: 0, codec: "", restoredTask: true,
      };
      active.value.set(task.taskId, { terminal: false, cards: [card] });
      cards.value = [active.value.get(task.taskId)!.cards[0], ...cards.value];
      // 恢复既有任务快照时不重弹历史失败通知，避免切换视图或重启后误骚扰。
      handleProgress(pending ?? { ...task.progress, taskId: task.taskId, itemId: "", stage: task.stage }, { silentToast: true });
    }
  };

  const recordOutput = (record: DownloadRecord) => {
    if (cards.value.some(card => card.id === record.id)) return;
    cards.value = [record, ...cards.value];
  };

  const handleProgress = (event: ProgressInfo, options?: { silentToast?: boolean }) => {
    const task = active.value.get(event.taskId);
    if (!task) {
      if (event.record && event.stage === "done") recordOutput(event.record);
      else if (!event.itemId && !dismissed.has(event.taskId)) {
        if (event.stage === "finished") {
          dismissed.add(event.taskId);
          pendingTaskEvents.delete(event.taskId);
        } else {
          const shouldLoad = !pendingTaskEvents.has(event.taskId);
          pendingTaskEvents.set(event.taskId, event);
          if (shouldLoad) void syncTasks().catch(() => pendingTaskEvents.delete(event.taskId));
        }
      }
      return;
    }
    if (task.terminal) return;

    if (!event.itemId) {
      if (["finished", "partial", "error", "cancelled"].includes(event.stage)) {
        task.terminal = true;
        for (const card of task.cards) {
          if (card.status === "done" || card.status === "failed") continue;
          card.status = event.stage === "cancelled" ? "cancelled" : "failed";
          card.taskProgress = event;
        }
        if (event.stage === "finished") {
          cards.value = cards.value.filter(card => card.taskId !== event.taskId || card.status === "done");
        }
        dismissed.add(event.taskId);
        active.value.delete(event.taskId);
        if (event.message) error.value = event.message;
        if (!options?.silentToast && (event.stage === "error" || event.stage === "partial")) {
          const primaryCard = task.cards.find((c) => c.status === "failed") ?? task.cards[0];
          pushDownloadToast(event.taskId, primaryCard, event, event.stage === "partial" ? "warning" : "error");
        }
        void refreshFileStates().catch(() => {});
      } else {
        if (event.stage === "queued" || event.stage === "running") {
          clearToastDedupeForTask(event.taskId);
        }
        for (const card of task.cards) {
          if (card.status === "done" || card.status === "failed") continue;
          if (event.stage === "queued") card.progress = undefined;
          card.status = event.stage;
          card.taskProgress = event;
          if (card.restoredTask || !card.progress && event.overallTotal > 0) card.progress = event;
        }
        if (
          !options?.silentToast &&
          event.stage === "paused" &&
          event.pauseReason &&
          event.pauseReason !== "user"
        ) {
          pushDownloadToast(event.taskId, task.cards[0], event, "warning");
        }
      }
      return;
    }

    const card = task.cards.find((item) => item.id === event.taskId + "-" + event.itemId);
    if (!card) {
      if (event.stage === "done" && event.record) recordOutput(event.record);
      return;
    }
    if (card.status === "done") return;
    if (event.stage === "item-skipped") {
      task.cards = task.cards.filter(item => item.id !== card.id);
      cards.value = cards.value.filter(item => item.id !== card.id);
    } else if (event.stage === "done" && event.record) {
      Object.assign(card, event.record, {
        retry: undefined,
        progress: undefined,
        taskProgress: undefined,
        preview: event.record.thumbnail ? undefined : card.preview,
      });
      if (event.message) error.value = event.message;
    } else if (event.stage === "item-error") {
      if (event.message) error.value = event.message;
      card.progress = event;
      card.status = "failed";
    } else {
      card.progress = event;
      if (card.status === "queued") card.status = "running";
    }
  };

  const start = async (
    params: Request,
    seeds: CardSeed[],
  ) => {
    if (submitting.value || !seeds.length) return;
    submitting.value = true;
    submitError.value = "";
    error.value = "";
    const id = Array.from(crypto.getRandomValues(new Uint8Array(16)), (byte) =>
      byte.toString(16).padStart(2, "0"),
    ).join("");
    const createdAt = new Date().toISOString();
    const taskCards = seeds.map((seed, index) => {
      const selected = params.MediaSelections?.[index];
      const archive = params.LofterArchive;
      const itemId = seed.itemId ?? (archive ? "document" : selected?.MediaID ?? (seed.kind === "image" ? seed.resourceId : "media"));
      return {
        ...seed,
        id: `${id}-${itemId}`,
        taskId: id,
        sourceUrl: "",
        finalPath: "",
        thumbnail: "",
        createdAt,
        completedAt: "",
        status: "queued",
        codec: params.VideoCodec,
        progress: undefined,
        retry: {
          ...params,
          MediaSelections: selected ? [selected] : [],
          SelectedImage: !archive && !selected && seed.kind === "image" ? [seed.resourceId] : [],
          PreviewURLs: !archive && !selected && seed.kind === "image" ? params.PreviewURLs?.slice(index, index + 1) ?? [] : params.PreviewURLs,
          LofterArchive: archive && seed.itemId ? { ...archive, WorkIDs: [seed.itemId] } : archive,
        },
      };
    });
    active.value.set(id, { terminal: false, cards: taskCards });
    const task = active.value.get(id)!;
    try {
      params = { ...params, OutputDir: await api.validateDirectory(params.OutputDir) };
      for (const card of task.cards) if (card.retry) card.retry.OutputDir = params.OutputDir;
      await api.start({ ...params, TaskID: id });
      cards.value = [
        ...task.cards.filter(card => card.status === "done" || card.taskProgress?.stage !== "finished"),
        ...cards.value,
      ];
      return task.cards;
    } catch (cause) {
      active.value.delete(id);
      submitError.value = cause instanceof Error ? decodeMediaError(cause).message : "无法启动下载，请重试";
      error.value = submitError.value;
      return;
    } finally {
      submitting.value = false;
    }
  };

  const doDownload = async (
    params: Request,
    media: MediaInfoResponse,
    previews: MediaPreviews,
    onAccepted?: (card: GalleryCard) => void,
  ) => {
    params = { ...params, Title: media.title, MediaID: media.id };
    if (params.FileDownload) {
      const selections = params.FileDownload.selections ?? [];
      if (!selections.length) return false;
      const hasDirectory = selections.some((sel) => sel.kind === "directory");
      const seeds: CardSeed[] = hasDirectory
        ? [{
            siteId: media.siteId,
            title: media.fileShare?.title || media.title,
            kind: "file",
            resourceId: 1,
            itemId: "file-batch",
          }]
        : selections.map((sel, index) => ({
            siteId: media.siteId,
            title: sel.name || media.title,
            kind: "file",
            resourceId: index + 1,
            itemId: sel.id,
          }));
      return !!(await start(params, seeds));
    }
    if (params.BookArchive) {
      const preview = params.CoverPreview || media.bookSource?.coverPreview || previews[media.coverUrl] || "";
      return !!(await start(params, [{
        siteId: media.siteId,
        title: media.title,
        kind: "document",
        format: params.BookArchive.Format,
        preview,
        resourceId: 1,
        itemId: "document",
      }]));
    }
    if (params.ArticleArchive) {
      const coverKey = media.article?.coverUrl || media.coverUrl;
      const preview = params.CoverPreview || (coverKey ? previews[coverKey] : "") || "";
      return !!(await start(params, [{
        siteId: media.siteId,
        title: media.article?.title || media.title,
        kind: "document",
        format: params.ArticleArchive.format,
        preview,
        resourceId: 1,
        itemId: "document",
      }]));
    }
    const archive = params.LofterArchive;
    if (archive) {
      const kind = archive.Format === "images" ? "image" : "document";
      if (!media.lofterCollection || archive.Merge) {
        return !!(await start(params, [{ siteId: media.siteId, title: media.title, kind, resourceId: 1 }]));
      }
      return !!(await start(params, media.lofterCollection.works
        .filter(item => archive.WorkIDs.includes(item.id))
        .map(item => ({ siteId: media.siteId, title: item.title, kind, resourceId: 1, itemId: item.id }))));
    }
    const collection = params.MediaSelections;
    if (collection?.length) {
      const seeds = collection.flatMap((selected) => {
        const item = media.mediaItems?.find(
          (item) => item.postId === selected.PostID && item.id === selected.MediaID,
        );
        const stream = item?.progressiveStreams.find(
          (stream) => stream.stream_key === selected.StreamKey,
        );
        return item && stream
          ? [
              {
                siteId: media.siteId,
                title: item.title,
                animated: item.type === "animated",
                kind: item.type === "image" || stream.container === "gif" ? "image" : "video",
                resourceId: stream.id,
                preview: previews[item.coverUrl],
              },
            ]
          : [];
      });
      if (seeds.length !== collection.length) return false;
      const accepted = await start(params, seeds);
      const firstCard = accepted?.[0];
      if (firstCard) onAccepted?.(firstCard);
      return !!accepted;
    }
    const shared = { siteId: media.siteId, title: media.title };
    return !!(await start(
      params,
      media.images?.length
        ? media.images
            .filter((image) => params.SelectedImage.includes(image.index))
            .map((image) => ({
              ...shared,
              kind: "image",
              resourceId: image.index,
              preview: previews[image.url],
            }))
        : [
            {
              ...shared,
              kind: params.Mode === "audio" ? "audio" : "video",
              resourceId: params.VideoID < 0 ? params.AudioID : params.VideoID,
              preview: previews[media.coverUrl],
            },
          ],
    ));
  };

  const doCancel = async (taskId: string) => {
    try {
      await api.cancel(taskId);
    } catch (cause) {
      managementError.value = cause instanceof Error ? cause.message : "无法取消下载，请重试";
    }
  };

  let stateGeneration = 0;
  const refreshFileStates = async () => {
    if (!api.fileStates) return;
    const generation = ++stateGeneration;
    const result = await api.fileStates(
      cards.value.filter((card) => card.status === "done").map((card) => card.id),
    );
    if (generation !== stateGeneration) return;
    for (const state of result ?? []) {
      const card = cards.value.find((card) => card.id === state.id);
      if (card) {
        card.fileState = state.status;
        card.canRecycle = state.canRecycle;
      }
    }
  };
  const recycleMultiple = async (ids: string[]) => {
    if (removing.value) return;
    managementError.value = "";
    const targets = cards.value.filter(
      (card) => ids.includes(card.id) && !isActiveStatus(card.status),
    );
    if (!targets.length) return;
    removing.value = true;
    try {
      const plan = await api.prepareDeletion(targets.map((card) => card.id));
      recycleConfirmation.value = {
        ids: targets.map((card) => card.id),
        names: targets.map((card) => card.finalPath?.split(/[\\/]/).pop() || card.title),
        skipped: plan.skipped,
        plan,
        deleteFiles: plan.targets.length > 0,
      };
    } catch {
      managementError.value = "无法检查待删除文件，请重试";
    } finally {
      removing.value = false;
    }
  };
  const confirmRecycle = async () => {
    const confirmation = recycleConfirmation.value;
    if (!confirmation || removing.value) return;
    if (!confirmation.deleteFiles) {
      await removeMultiple(confirmation.ids);
      recycleConfirmation.value = undefined;
      return;
    }
    removing.value = true;
    ++stateGeneration;
    try {
      const results = await api.executeDeletion(confirmation.plan!.token);
      const removed = results.filter((item) => item.status === "recycled").map((item) => item.id);
      cards.value = cards.value.filter((card) => !removed.includes(card.id));
      managementError.value = results
        .filter((item) => item.status !== "recycled" && item.status !== "cancelled")
        .map((item) => item.message)
        .filter(Boolean)
        .join("；");
      recycleConfirmation.value = undefined;
    } catch (cause) {
      managementError.value = cause instanceof Error ? cause.message : "文件操作失败，请重试";
    } finally {
      removing.value = false;
      await refreshFileStates().catch(() => {});
    }
  };

  const loadHistory = async () => {
    try {
      const history = await api.history();
      const known = new Set(cards.value.map((card) => card.id));
      cards.value = [...cards.value, ...(history ?? []).filter((card) => !known.has(card.id))];
      await refreshFileStates();
    } catch {
      error.value = "无法读取下载历史";
    }
  };

  const dismissUnlistedTasks = async (taskIds: Iterable<string>, removed: Set<string>) => {
    for (const taskId of taskIds) {
      if (!cards.value.some(card => card.taskId === taskId && card.status !== "done" && !removed.has(card.id))) {
        await api.dismiss?.(taskId).catch(() => {});
      }
    }
  };

  const removeMultiple = async (ids: string[]) => {
    if (removing.value) return;
    // 只处理当前存在且允许移除的记录，活动任务跳过。
    const targets = cards.value.filter(
      (card) => ids.includes(card.id) && !isActiveStatus(card.status),
    );
    if (!targets.length) return;
    removing.value = true;
    error.value = "";
    const removed: string[] = [];
    try {
      for (const card of targets) {
        try {
          await api.remove(card.id);
          removed.push(card.id);
        } catch {
          // 单条失败保留记录，等待用户重试。
        }
      }
      const removedIDs = new Set(removed);
      const removedTasks = new Set(targets.filter(card => removedIDs.has(card.id) && card.status !== "done").map(card => card.taskId));
      await dismissUnlistedTasks(removedTasks, removedIDs);
      // 仅移除真正成功的记录，避免重启后失败记录重新出现。
      cards.value = cards.value.filter((card) => !removedIDs.has(card.id));
      if (removed.length < targets.length) {
        managementError.value = "部分记录移除失败，请重试";
      }
    } finally {
      removing.value = false;
    }
  };

  const openTaskDetails = (card: GalleryCard) => {
    detailsCardId.value = card.id;
  };

  const closeTaskDetails = () => {
    detailsCardId.value = null;
  };

  const requestExportPartial = (card: GalleryCard) => {
    const progress = card.taskProgress;
    if (!canExportPartialProgress(card.status, progress) || !progress) return;
    exportPartialError.value = "";
    const total = progress.archiveTotal || progress.archiveReady;
    const ready = progress.archiveReady;
    exportPartialConfirmation.value = {
      taskId: card.taskId,
      cardId: card.id,
      title: card.title || "文学作品",
      total,
      ready,
      missing: Math.max(0, total - ready),
    };
  };

  const cancelExportPartial = () => {
    if (exportingPartial.value) return;
    exportPartialConfirmation.value = undefined;
    exportPartialError.value = "";
  };

  const confirmExportPartial = async () => {
    const prompt = exportPartialConfirmation.value;
    if (!prompt || exportingPartial.value || !api.exportPartial) return;
    exportingPartial.value = true;
    exportPartialError.value = "";
    try {
      await api.exportPartial(prompt.taskId);
      exportPartialConfirmation.value = undefined;
      if (detailsCardId.value === prompt.cardId) {
        detailsCardId.value = null;
      }
      await refreshFileStates().catch(() => {});
    } catch (cause) {
      const decoded = decodeMediaError(cause);
      exportPartialError.value = decoded.message || "导出已获取章节失败，已保留本地缓存，请稍后重试。";
    } finally {
      exportingPartial.value = false;
    }
  };

  const act = async (card: GalleryCard, action: string) => {
    try {
      error.value = "";
      if (action === "details") {
        openTaskDetails(card);
        return;
      }
      if (action === "export-partial") {
        requestExportPartial(card);
        return;
      }
      if (action === "file" || action === "folder") await refreshFileStates();
      if (action === "cancel") {
        await doCancel(card.taskId);
      } else if (action === "pause") {
        await api.pause(card.taskId);
      } else if (action === "resume") {
        for (const item of active.value.get(card.taskId)?.cards ?? []) {
          if (item.status === "failed") item.status = "paused";
        }
        await api.resume(card.taskId);
      } else if (action === "retry" && card.restoredTask) {
        await api.retry(card.taskId);
        cards.value = cards.value.filter((item) => item.id !== card.id);
        await syncTasks();
      } else if (action === "retry" && card.retry) {
        if (await start(card.retry, [card])) {
          await dismissUnlistedTasks([card.taskId], new Set([card.id]));
          cards.value = cards.value.filter((item) => item.id !== card.id);
        }
      } else if (action === "retry-cleanup") {
        await api.retryTempCleanup?.(card.id);
        cards.value = cards.value.map((item) =>
          item.id === card.id ? { ...item, cleanupWarning: "" } : item,
        );
      } else if (action === "recycle") {
        await recycleMultiple([card.id]);
      } else if (action === "remove") {
        await recycleMultiple([card.id]);
      } else if (action === "copy") {
        await navigator.clipboard.writeText(card.sourceUrl);
      } else {
        await api.open(card.id, action);
      }
    } catch (cause) {
      const decoded = decodeMediaError(cause);
      managementError.value = decoded.message || "操作失败，请检查下载记录或本地文件";
    }
  };

  const resumeWithPasscode = async (taskId: string, passcode: string) => {
    if (!api.resumeWithPasscode) return;
    await api.resumeWithPasscode(taskId, passcode);
    cards.value = cards.value.filter((item) => item.taskId !== taskId || item.status === "done");
    await syncTasks();
  };

  return {
    managementError,
    recycleConfirmation,
    confirmRecycle,
    refreshFileStates,
    recycleMultiple,
    toasts,
    dismissToast,
    clearAllToastTimers,
    detailsCard,
    openTaskDetails,
    closeTaskDetails,
    exportPartialConfirmation,
    exportingPartial,
    exportPartialError,
    requestExportPartial,
    confirmExportPartial,
    cancelExportPartial,
    cards,
    error,
    submitError,
    isDownloading,
    submitting,
    globalSpeed,
    syncTasks,
    isRemoving: removing,
    handleProgress,
    doDownload,
    doCancel,
    loadHistory,
    act,
    resumeWithPasscode,
    removeMultiple,
  };
}

export const progressPercent = (progress?: ProgressInfo) => {
  if (!progress || isProcessingStage(progress.stage) || progress.stage === "publishing")
    return undefined;
  const total = progress.stage === "images" || progress.stage === "file" ? (progress.total || progress.overallTotal) : progress.overallTotal;
  const downloaded = progress.stage === "images" || progress.stage === "file" ? (progress.downloaded || progress.overallDownloaded) : progress.overallDownloaded;
  return total > 0 && downloaded < total
    ? Math.floor(Math.max(0, Math.min(1, downloaded / total)) * 100)
    : undefined;
};

export const useDownloads = () => {
  const state = createDownloads();
  let unsubscribe: (() => void) | undefined;
  let lastFocus = 0;
  const focus = () => {
    if (Date.now() - lastFocus < 2000) return;
    lastFocus = Date.now();
    void state.refreshFileStates().catch(() => {});
  };
  onMounted(() => {
    window.addEventListener("focus", focus);
    unsubscribe = downloadAPI.subscribe((event) => state.handleProgress(event));
    void state.loadHistory();
    void state.syncTasks().catch(() => {});
  });
  onUnmounted(() => {
    unsubscribe?.();
    state.clearAllToastTimers();
    window.removeEventListener("focus", focus);
  });
  return state;
};
