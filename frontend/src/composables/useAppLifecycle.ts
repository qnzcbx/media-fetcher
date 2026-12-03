import { onMounted, onUnmounted, ref, watch, type Ref } from "vue";
import { isMyGo } from "mygo-runtime";
import { DesktopService, events, type LifecycleEvent, type LifecyclePreferences } from "../mygo";
import type { LifecycleModalMode } from "../components/common/LifecycleModal.vue";

interface AppLifecycleOptions {
  preferences: Readonly<Ref<LifecyclePreferences>>;
  viewContext: Readonly<Ref<{ view: string; drawerOpen: boolean }>>;
  isDownloading: Readonly<Ref<boolean>>;
  setCloseBehavior: (behavior: "tray" | "quit") => void;
  openHome: () => void;
  openDownloads: (recordId?: string) => void;
  openSettings: () => void;
  pasteLink: () => Promise<void>;
  onWindowHidden: () => void;
  onWindowSuspended: () => void;
  onWindowRestored: () => void;
}

export function useAppLifecycle(options: AppLifecycleOptions) {
  const trayAvailable = ref(true);
  const notificationsSupported = ref(true);
  const lifecycleModalMode = ref<LifecycleModalMode>(null);
  const lifecycleModalActiveDownload = ref(false);
  const lifecycleModalBusy = ref(false);

  const syncLifecyclePrefs = async () => {
    if (isMyGo()) await DesktopService.syncLifecyclePreferences(options.preferences.value).catch(() => {});
  };

  const syncViewContext = () => {
    if (!isMyGo()) return;
    const { view, drawerOpen } = options.viewContext.value;
    void DesktopService.setViewContext(view, drawerOpen).catch(() => {});
  };

  const handleLifecycleEvent = (ev: LifecycleEvent) => {
    switch (ev.action) {
      case "open-home":
        options.openHome();
        break;
      case "tray-paste":
        lifecycleModalMode.value = null;
        options.openHome();
        void options.pasteLink();
        break;
      case "open-downloads":
      case "open-download":
        lifecycleModalMode.value = null;
        options.openDownloads(ev.recordId);
        break;
      case "open-settings":
        options.openSettings();
        break;
      case "prompt-close":
      case "prompt-quit-downloading":
        if (typeof ev.trayAvailable === "boolean") trayAvailable.value = ev.trayAvailable;
        lifecycleModalActiveDownload.value = ev.action === "prompt-quit-downloading" ||
          Boolean(ev.activeDownload || options.isDownloading.value);
        lifecycleModalBusy.value = false;
        lifecycleModalMode.value = ev.action === "prompt-close" ? "close" : "quit-downloading";
        break;
      case "window-hidden":
        lifecycleModalMode.value = null;
        options.onWindowHidden();
        options.onWindowSuspended();
        break;
      case "window-minimized":
        options.onWindowSuspended();
        break;
      case "window-restored":
        options.onWindowRestored();
        break;
    }
  };

  const handleCloseModalHide = async (remember: boolean) => {
    if (remember) {
      options.setCloseBehavior("tray");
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
      options.setCloseBehavior("quit");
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

  watch(options.preferences, () => { void syncLifecyclePrefs(); });
  watch(options.viewContext, syncViewContext);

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

  onUnmounted(() => { offLifecycle?.(); });

  return {
    trayAvailable, notificationsSupported, lifecycleModalMode, lifecycleModalActiveDownload,
    lifecycleModalBusy, handleCloseModalHide, handleCloseModalQuit, handleForceQuit,
  };
}
