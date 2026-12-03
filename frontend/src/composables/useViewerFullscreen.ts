import { onBeforeUnmount, ref, type Ref } from "vue";
import { currentWindow, isMyGo } from "mygo-runtime";

export function useViewerFullscreen(root: Ref<HTMLElement | null | undefined>) {
  const fullscreen = ref(false);
  const native = isMyGo();
  let switching = false;
  let disposed = false;

  const syncFullscreen = () => { fullscreen.value = document.fullscreenElement === root.value; };
  const toggleFullscreen = async () => {
    if (switching || !root.value) return;
    switching = true;
    try {
      if (native) {
        await currentWindow.toggleFullScreen();
        fullscreen.value = !fullscreen.value;
        if (disposed && fullscreen.value) await currentWindow.toggleFullScreen();
        else if (fullscreen.value) root.value?.focus({ preventScroll: true });
      } else if (document.fullscreenElement === root.value) {
        await document.exitFullscreen();
      } else {
        await root.value.requestFullscreen();
      }
    } catch {
      // 系统全屏不可用时可以继续在窗口内查看。
    } finally {
      switching = false;
    }
  };
  const exitOnEscape = (event: KeyboardEvent) => {
    if (event.key === "Escape" && fullscreen.value) {
      event.preventDefault();
      void toggleFullscreen();
    }
  };

  window.addEventListener("keydown", exitOnEscape);
  onBeforeUnmount(() => {
    disposed = true;
    window.removeEventListener("keydown", exitOnEscape);
    if (fullscreen.value && !switching) void toggleFullscreen();
  });

  return { fullscreen, syncFullscreen, toggleFullscreen };
}
