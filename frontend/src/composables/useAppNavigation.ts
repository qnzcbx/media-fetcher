import { computed, nextTick, onUnmounted, ref, useTemplateRef, watch, type Ref } from "vue";
import type { GalleryCard } from "./useDownloads";

export function useAppNavigation(cards: Readonly<Ref<GalleryCard[]>>, refreshFileStates: () => void) {
  const currentView = ref<"home" | "downloads">("home");
  const drawerOpen = ref(false);
  const appContainer = useTemplateRef<HTMLElement>("appContainer");
  const viewerId = ref("");
  const viewerCard = computed(() => cards.value.find((card) => card.id === viewerId.value));
  const highlightedRecordId = ref("");
  let highlightTimer: ReturnType<typeof setTimeout> | undefined;
  let viewerOrigin: { scrollTop: number; focus: HTMLElement | null } | undefined;

  function openViewer(id: string) {
    const active = document.activeElement;
    const row = currentView.value === "downloads"
      ? appContainer.value?.querySelector<HTMLElement>(`[data-record-id="${CSS.escape(id)}"]`)
      : null;
    viewerOrigin = {
      scrollTop: appContainer.value?.scrollTop ?? 0,
      focus: active instanceof HTMLElement && (!row || row.contains(active)) ? active : row ?? null,
    };
    viewerId.value = id;
  }

  async function closeViewer() {
    const id = viewerId.value;
    const origin = viewerOrigin;
    viewerOrigin = undefined;
    viewerId.value = "";
    if (!origin) return;
    const from = currentView.value;
    await nextTick();
    if (viewerId.value || currentView.value !== from) return;
    if (appContainer.value) appContainer.value.scrollTop = origin.scrollTop;
    const focus = origin.focus?.isConnected ? origin.focus : drawerOpen.value && id
      ? document.querySelector<HTMLElement>(`.drawer-content [data-download-card-id="${CSS.escape(id)}"] .cover`)
      : null;
    focus?.focus({ preventScroll: true });
  }

  function leaveCurrentView() {
    viewerOrigin = undefined;
    viewerId.value = "";
    drawerOpen.value = false;
  }

  function openHome() {
    leaveCurrentView();
    currentView.value = "home";
  }

  function openDownloads(recordId = "") {
    leaveCurrentView();
    currentView.value = "downloads";
    refreshFileStates();
    clearTimeout(highlightTimer);
    highlightedRecordId.value = recordId;
    if (recordId) {
      highlightTimer = setTimeout(() => { highlightedRecordId.value = ""; }, 3600);
    }
  }

  function openDrawer() {
    drawerOpen.value = true;
    refreshFileStates();
  }

  watch(viewerCard, (card) => { if (!card && viewerId.value) void closeViewer(); });
  onUnmounted(() => clearTimeout(highlightTimer));

  return { currentView, drawerOpen, viewerCard, viewerId, highlightedRecordId, openHome, openDownloads, openDrawer, openViewer, closeViewer };
}
