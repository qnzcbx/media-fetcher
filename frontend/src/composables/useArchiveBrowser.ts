import { computed, onMounted, onUnmounted, ref } from "vue";
import { archiveAPI } from "../api/archive";
import type { ArchiveInfo, ArchiveProgress, Entry } from "../mygo";
import { decodeMediaError, parseErrorMessage } from "../utils/parseError";

export type ExtractDestinationMode = "sibling" | "custom" | "current";

export function useArchiveBrowser(api = archiveAPI) {
  const isOpen = ref(false);
  const loading = ref(false);
  const loadingDir = ref(false);
  const loadingMore = ref(false);
  const error = ref("");
  const archivePath = ref("");
  const info = ref<ArchiveInfo | null>(null);

  // 密码仅驻留当前会话内存，关闭弹窗即刻清空，绝不写入 localStorage/磁盘。
  const sessionPassword = ref("");
  const needsPassword = ref(false);
  const passwordError = ref("");
  const pendingExtractAfterUnlock = ref<{
    mode: ExtractDestinationMode;
    destinationDir: string;
    selectedPaths: string[];
  } | null>(null);

  const dirPath = ref("");
  const items = ref<Entry[]>([]);
  const total = ref(0);
  const page = ref(1);
  const hasMore = ref(false);
  const selectedPaths = ref<Set<string>>(new Set());

  const destinationMode = ref<ExtractDestinationMode>("sibling");
  const customDestDir = ref("");
  const activeJobId = ref("");
  const extractState = ref<ArchiveProgress | null>(null);

  const breadcrumbs = computed(() => {
    const nodes = [{ name: "根目录", path: "" }];
    if (!dirPath.value) return nodes;
    const parts = dirPath.value.split("/").filter(Boolean);
    let acc = "";
    for (const part of parts) {
      acc = acc ? `${acc}/${part}` : part;
      nodes.push({ name: part, path: acc });
    }
    return nodes;
  });

  const isExtracting = computed(
    () =>
      extractState.value?.stage === "queued" ||
      extractState.value?.stage === "running",
  );

  const resetSession = () => {
    loading.value = false;
    loadingDir.value = false;
    loadingMore.value = false;
    error.value = "";
    info.value = null;
    sessionPassword.value = "";
    needsPassword.value = false;
    passwordError.value = "";
    pendingExtractAfterUnlock.value = null;
    dirPath.value = "";
    items.value = [];
    total.value = 0;
    page.value = 1;
    hasMore.value = false;
    selectedPaths.value = new Set();
    destinationMode.value = "sibling";
    activeJobId.value = "";
    extractState.value = null;
  };

  const close = () => {
    isOpen.value = false;
    // 关闭即清理内存密码；若后台仍有解压任务，任务继续运行但不再保留密码副本。
    sessionPassword.value = "";
    passwordError.value = "";
    pendingExtractAfterUnlock.value = null;
  };

  const fetchDir = async (targetDir: string, targetPage: number, append: boolean) => {
    if (!archivePath.value) return;
    if (append) loadingMore.value = true;
    else loadingDir.value = true;
    error.value = "";
    try {
      const res = await api.listDirectory(
        archivePath.value,
        sessionPassword.value,
        targetDir,
        targetPage,
        200,
      );
      dirPath.value = res.dirPath || "";
      total.value = res.total;
      page.value = res.page;
      hasMore.value = res.hasMore;
      if (append) {
        const seen = new Set(items.value.map((it) => it.id));
        const merged = [...items.value];
        for (const entry of res.items ?? []) {
          if (!seen.has(entry.id)) {
            seen.add(entry.id);
            merged.push(entry);
          }
        }
        items.value = merged;
      } else {
        items.value = res.items ?? [];
      }
    } catch (e: unknown) {
      const decoded = decodeMediaError(e);
      if (
        decoded.code === "archive_password_required" ||
        decoded.code === "archive_password_invalid"
      ) {
        needsPassword.value = true;
        passwordError.value =
          decoded.code === "archive_password_invalid"
            ? "密码错误，请重新输入"
            : "";
      } else {
        error.value = parseErrorMessage(e);
      }
    } finally {
      loadingDir.value = false;
      loadingMore.value = false;
    }
  };

  const inspectAndLoad = async (
    loader: () => Promise<ArchiveInfo>,
    autoStartExtract?: { mode: ExtractDestinationMode; destinationDir?: string },
  ) => {
    resetSession();
    isOpen.value = true;
    loading.value = true;
    try {
      const res = await loader();
      info.value = res;
      archivePath.value = res.path;
      if (res.missingVolumes && res.missingVolumes.length > 0) {
        needsPassword.value = false;
        return;
      }
      if (res.needsPasswordToList) {
        needsPassword.value = true;
        if (autoStartExtract) {
          pendingExtractAfterUnlock.value = {
            mode: autoStartExtract.mode,
            destinationDir: autoStartExtract.destinationDir || "",
            selectedPaths: [],
          };
        }
        return;
      }
      await fetchDir("", 1, false);
      if (autoStartExtract) {
        destinationMode.value = autoStartExtract.mode;
        if (autoStartExtract.destinationDir) {
          customDestDir.value = autoStartExtract.destinationDir;
        }
        await startExtract(false);
      }
    } catch (e: unknown) {
      const decoded = decodeMediaError(e);
      if (
        decoded.code === "archive_password_required" ||
        decoded.code === "archive_password_invalid"
      ) {
        needsPassword.value = true;
        passwordError.value =
          decoded.code === "archive_password_invalid"
            ? "密码错误，请重新输入"
            : "";
      } else {
        error.value = parseErrorMessage(e);
      }
    } finally {
      loading.value = false;
    }
  };

  const openFromRecord = async (recordId: string) => {
    await inspectAndLoad(() => api.inspectDownload(recordId, ""));
  };

  const openFromPath = async (filePath: string) => {
    archivePath.value = filePath;
    await inspectAndLoad(() => api.inspect(filePath, ""));
  };

  const pickLocalArchive = async () => {
    try {
      const picked = await api.selectLocalArchive();
      if (!picked) return;
      await openFromPath(picked);
    } catch (e: unknown) {
      resetSession();
      isOpen.value = true;
      error.value = parseErrorMessage(e);
    }
  };

  const quickExtractRecord = async (
    recordId: string,
    chooseCustomDir: boolean,
  ) => {
    let destDir = "";
    let mode: ExtractDestinationMode = "sibling";
    if (chooseCustomDir) {
      try {
        const picked = await api.selectExtractDir(customDestDir.value);
        if (!picked) return;
        destDir = picked;
        mode = "custom";
      } catch (e: unknown) {
        resetSession();
        isOpen.value = true;
        error.value = parseErrorMessage(e);
        return;
      }
    }
    await inspectAndLoad(() => api.inspectDownload(recordId, ""), {
      mode,
      destinationDir: destDir,
    });
  };

  const submitPassword = async (pwd: string) => {
    const trimmed = pwd;
    if (!trimmed) {
      passwordError.value = "请输入解压密码";
      return;
    }
    passwordError.value = "";
    sessionPassword.value = trimmed;
    loading.value = true;
    try {
      if (info.value?.needsPasswordToList || !info.value) {
        const refreshed = await api.inspect(archivePath.value, trimmed);
        info.value = refreshed;
        if (refreshed.needsPasswordToList) {
          passwordError.value = "密码错误，请重新输入";
          return;
        }
        needsPassword.value = false;
        await fetchDir("", 1, false);
      } else {
        needsPassword.value = false;
      }

      if (pendingExtractAfterUnlock.value) {
        const plan = pendingExtractAfterUnlock.value;
        pendingExtractAfterUnlock.value = null;
        await runExtract(plan.mode, plan.destinationDir, plan.selectedPaths);
      }
    } catch (e: unknown) {
      const decoded = decodeMediaError(e);
      if (decoded.code === "archive_password_invalid") {
        needsPassword.value = true;
        passwordError.value = "密码错误，请核对后重新输入";
      } else {
        passwordError.value = parseErrorMessage(e);
      }
    } finally {
      loading.value = false;
    }
  };

  const enterDir = async (entry: Entry) => {
    if (entry.kind !== "directory" || !entry.path || loadingDir.value) return;
    await fetchDir(entry.path, 1, false);
  };

  const navigateCrumb = async (targetPath: string) => {
    if (targetPath === dirPath.value || loadingDir.value) return;
    await fetchDir(targetPath, 1, false);
  };

  const goUp = async () => {
    if (breadcrumbs.value.length <= 1 || loadingDir.value) return;
    const parent = breadcrumbs.value[breadcrumbs.value.length - 2];
    if (parent) await fetchDir(parent.path, 1, false);
  };

  const loadMore = async () => {
    if (loadingMore.value || !hasMore.value) return;
    await fetchDir(dirPath.value, page.value + 1, true);
  };

  const toggleSelect = (entry: Entry) => {
    if (!entry.extractable || !entry.path) return;
    const next = new Set(selectedPaths.value);
    if (next.has(entry.path)) next.delete(entry.path);
    else next.add(entry.path);
    selectedPaths.value = next;
  };

  const extractableCurrentItems = computed(() =>
    items.value.filter((it) => it.extractable && !!it.path),
  );

  const allCurrentSelected = computed(
    () =>
      extractableCurrentItems.value.length > 0 &&
      extractableCurrentItems.value.every((it) => selectedPaths.value.has(it.path)),
  );

  const toggleSelectAllCurrent = () => {
    const next = new Set(selectedPaths.value);
    if (allCurrentSelected.value) {
      for (const it of extractableCurrentItems.value) next.delete(it.path);
    } else {
      for (const it of extractableCurrentItems.value) next.add(it.path);
    }
    selectedPaths.value = next;
  };

  const chooseCustomDir = async () => {
    try {
      const picked = await api.selectExtractDir(customDestDir.value);
      if (picked) {
        customDestDir.value = picked;
        destinationMode.value = "custom";
      }
    } catch (e: unknown) {
      error.value = parseErrorMessage(e);
    }
  };

  const runExtract = async (
    mode: ExtractDestinationMode,
    destDir: string,
    selected: string[],
  ) => {
    if (!archivePath.value) return;
    error.value = "";
    if (mode === "custom" && !destDir) {
      await chooseCustomDir();
      destDir = customDestDir.value;
      if (!destDir) return;
    }
    try {
      const jobId = await api.startExtract({
        archivePath: archivePath.value,
        mode,
        destinationDir: mode === "custom" ? destDir : "",
        selectedPaths: selected,
        password: sessionPassword.value,
      });
      activeJobId.value = jobId;
      pendingExtractAfterUnlock.value = {
        mode,
        destinationDir: destDir,
        selectedPaths: selected,
      };
    } catch (e: unknown) {
      error.value = parseErrorMessage(e);
    }
  };

  const startExtract = async (onlySelected: boolean) => {
    if (isExtracting.value) return;
    const selected = onlySelected ? [...selectedPaths.value] : [];
    if (onlySelected && selected.length === 0) return;
    await runExtract(destinationMode.value, customDestDir.value, selected);
  };

  const cancelExtract = async () => {
    if (!activeJobId.value) return;
    try {
      await api.cancelExtract(activeJobId.value);
    } catch (e: unknown) {
      error.value = parseErrorMessage(e);
    }
  };

  const openOutputDir = async () => {
    const dir = extractState.value?.outputDir;
    if (!dir) return;
    try {
      await api.openOutputDir(dir);
    } catch (e: unknown) {
      error.value = parseErrorMessage(e);
    }
  };

  let unsubscribe: (() => void) | null = null;
  onMounted(() => {
    unsubscribe = api.subscribe((ev) => {
      // 如果这是当前弹窗对应的任务，或者后台自动解压触发了需要密码，则同步到弹窗视图。
      if (ev.jobId === activeJobId.value || (isOpen.value && ev.archivePath === archivePath.value)) {
        activeJobId.value = ev.jobId;
        extractState.value = ev;
        if (ev.stage === "password_required" || ev.stage === "password_invalid") {
          needsPassword.value = true;
          passwordError.value =
            ev.stage === "password_invalid"
              ? "解压密码错误，请重新输入"
              : "";
        } else if (ev.stage === "done" || ev.stage === "cancelled") {
          pendingExtractAfterUnlock.value = null;
        }
      } else if (ev.stage === "password_required" && !isOpen.value) {
        // 下载完成后自动解压遇到加密压缩包：弹出浏览框并引导用户输入密码。
        void openFromPath(ev.archivePath).then(() => {
          needsPassword.value = true;
          pendingExtractAfterUnlock.value = {
            mode: "sibling",
            destinationDir: "",
            selectedPaths: [],
          };
        });
      }
    });
  });
  onUnmounted(() => {
    unsubscribe?.();
    unsubscribe = null;
  });

  return {
    isOpen,
    loading,
    loadingDir,
    loadingMore,
    error,
    archivePath,
    info,
    needsPassword,
    passwordError,
    dirPath,
    breadcrumbs,
    items,
    total,
    hasMore,
    selectedPaths,
    allCurrentSelected,
    destinationMode,
    customDestDir,
    extractState,
    isExtracting,
    openFromRecord,
    openFromPath,
    pickLocalArchive,
    quickExtractRecord,
    submitPassword,
    enterDir,
    navigateCrumb,
    goUp,
    loadMore,
    toggleSelect,
    toggleSelectAllCurrent,
    chooseCustomDir,
    startExtract,
    cancelExtract,
    openOutputDir,
    close,
  };
}
