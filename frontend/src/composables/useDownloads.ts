import { computed, onMounted, onUnmounted, ref } from "vue";
import { downloadAPI } from "../api/download";
import type {
  DownloadParams,
  DownloadRecord,
  MediaInfoResponse,
  ProgressInfo,
  DeletePlan,
} from "../mygo";
import { isActiveStatus, isProcessingStage } from "../utils/downloadStatus";
import { decodeMediaError } from "../utils/parseError";
import type { MediaPreviews } from "./useMediaPreview";

type Request = Omit<DownloadParams, "TaskID">;
type CardSeed = Pick<GalleryCard, "kind" | "title" | "siteId" | "preview" | "resourceId" | "animated" | "itemId">;
export type GalleryCard = DownloadRecord & {
  itemId?: string;
  preview?: string;
  progress?: ProgressInfo;
  fileState?: string;
  canRecycle?: boolean;
  retry?: Request;
};

export function createDownloads(api = downloadAPI) {
  const cards = ref<GalleryCard[]>([]);
  const error = ref("");
  const removing = ref(false);
  const recycleConfirmation = ref<{
    ids: string[];
    names: string[];
    skipped: number;
    plan?: DeletePlan;
    deleteFiles: boolean;
  }>();
  const managementError = ref("");
  const active = ref<{
    id: string;
    accepted: boolean;
    cancelling: boolean;
    terminal: boolean;
    cards: GalleryCard[];
  }>();
  const isDownloading = computed(() => !!active.value);

  const handleProgress = (event: ProgressInfo) => {
    const task = active.value;
    if (!task || task.terminal || event.taskId !== task.id) return;

    if (!event.itemId) {
      if (!["finished", "partial", "error", "cancelled"].includes(event.stage)) return;
      task.terminal = true;
      for (const card of task.cards) {
        if (card.status === "done" || card.status === "failed") continue;
        card.status = event.stage === "cancelled" ? "cancelled" : "failed";
      }
      if (event.message) error.value = event.message;
      if (task.accepted) active.value = undefined;
      void refreshFileStates().catch(() => {});
      return;
    }

    const card = task.cards.find((item) => item.id === task.id + "-" + event.itemId);
    if (!card || card.status === "done" || card.status === "failed") return;
    if (event.stage === "item-skipped") {
      task.cards = task.cards.filter(item => item.id !== card.id);
      cards.value = cards.value.filter(item => item.id !== card.id);
    } else if (event.stage === "done" && event.record) {
      Object.assign(card, event.record, {
        retry: undefined,
        progress: undefined,
        preview: event.record.thumbnail ? undefined : card.preview,
      });
      if (event.message) error.value = event.message;
    } else if (event.stage === "item-error") {
      if (event.message) error.value = event.message;
      card.progress = event;
      card.status = "failed";
    } else {
      card.progress = event;
      if (!task.cancelling) card.status = "running";
    }
  };

  const start = async (
    params: Request,
    seeds: CardSeed[],
  ) => {
    if (active.value || !seeds.length) return;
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
          LofterArchive: archive && seed.itemId ? { ...archive, WorkIDs: [seed.itemId] } : archive,
        },
      };
    });
    active.value = { id, accepted: false, terminal: false, cancelling: false, cards: taskCards };
    const task = active.value;
    try {
      params = { ...params, OutputDir: await api.validateDirectory(params.OutputDir) };
      for (const card of task.cards) if (card.retry) card.retry.OutputDir = params.OutputDir;
      await api.start({ ...params, TaskID: id });
      task.accepted = true;
      cards.value = [...task.cards, ...cards.value];
      if (task.terminal) active.value = undefined;
      return task.cards;
    } catch (cause) {
      active.value = undefined;
      error.value = cause instanceof Error ? decodeMediaError(cause).message : "无法启动下载，请重试";
      return;
    }
  };

  const doDownload = async (
    params: Request,
    media: MediaInfoResponse,
    previews: MediaPreviews,
    onAccepted?: (card: GalleryCard) => void,
  ) => {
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

  const doCancel = async () => {
    const task = active.value;
    if (!task?.accepted || task.cancelling) return;
    task.cancelling = true;
    for (const card of task.cards) {
      if (card.status === "running" || card.status === "queued") card.status = "cancelling";
    }
    try {
      await api.cancel();
    } catch {
      if (active.value === task) {
        task.cancelling = false;
        for (const card of task.cards)
          if (card.status === "cancelling") card.status = card.progress ? "running" : "queued";
        error.value = "无法取消下载，请重试";
      }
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
      // 仅移除真正成功的记录，避免重启后失败记录重新出现。
      cards.value = cards.value.filter((card) => !removed.includes(card.id));
      if (removed.length < targets.length) {
        managementError.value = "部分记录移除失败，请重试";
      }
    } finally {
      removing.value = false;
    }
  };

  const act = async (card: GalleryCard, action: string) => {
    try {
      error.value = "";
      if (action === "file" || action === "folder") await refreshFileStates();
      if (action === "retry" && card.retry) {
        if (await start(card.retry, [card]))
          cards.value = cards.value.filter((item) => item.id !== card.id);
      } else if (action === "recycle") {
        await recycleMultiple([card.id]);
      } else if (action === "remove") {
        await recycleMultiple([card.id]);
      } else if (action === "copy") {
        await navigator.clipboard.writeText(card.sourceUrl);
      } else {
        await api.open(card.id, action);
      }
    } catch {
      managementError.value = "操作失败，请检查下载记录或本地文件";
    }
  };

  return {
    managementError,
    recycleConfirmation,
    confirmRecycle,
    refreshFileStates,
    recycleMultiple,
    cards,
    error,
    isDownloading,
    isRemoving: removing,
    handleProgress,
    doDownload,
    doCancel,
    loadHistory,
    act,
    removeMultiple,
  };
}

export const progressPercent = (progress?: ProgressInfo) => {
  if (!progress || isProcessingStage(progress.stage) || progress.stage === "publishing")
    return undefined;
  const total = progress.stage === "images" ? progress.total : progress.overallTotal;
  const downloaded = progress.stage === "images" ? progress.downloaded : progress.overallDownloaded;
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
    unsubscribe = downloadAPI.subscribe(state.handleProgress);
    void state.loadHistory();
  });
  onUnmounted(() => {
    unsubscribe?.();
    window.removeEventListener("focus", focus);
  });
  return state;
};
