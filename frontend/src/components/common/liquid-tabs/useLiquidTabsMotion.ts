import { nextTick, onBeforeUnmount, onMounted, ref, watch, type Ref } from "vue";
import {
  RECOMMENDED_PARAMS,
  SpringLensController,
  type LensSnapshot,
  type LiquidGlassParams,
  type TabBox,
} from "./springMotion";

export interface LiquidTabItem {
  readonly id: string;
  readonly label: string;
  readonly disabled?: boolean;
}

export interface UseLiquidTabsMotionOptions {
  items: Ref<readonly LiquidTabItem[]>;
  modelValue: Ref<string>;
  draggable: Ref<boolean>;
  onSelect: (id: string) => void;
  onSnapshot?: (snap: LensSnapshot) => void;
  onLayoutRefreshed?: () => void;
  onThemeChanged?: (isDark: boolean) => void;
}

const DRAG_THRESHOLD_PX = 6;
const CANCEL_VERTICAL_PX = 42;

export function useLiquidTabsMotion(options: UseLiquidTabsMotionOptions) {
  const trackRef = ref<HTMLElement | null>(null);
  const triggerMap = new Map<string, HTMLElement>();
  const boxes = ref<TabBox[]>([]);
  const isDark = ref(
    typeof document !== "undefined" && document.documentElement.dataset.theme === "dark",
  );
  const snapshot = ref<LensSnapshot>({
    state: "idle",
    x: 2,
    y: 2,
    width: 48,
    height: 24,
    velocityX: 0,
    scaleX: 1,
    scaleY: 1,
    liftY: 0,
    clarity: 0,
    landingFlash: 0,
    activeFrame: false,
    rafCount: 0,
  });

  const controller = new SpringLensController((snap) => {
    snapshot.value = snap;
    options.onSnapshot?.(snap);
  });
  controller.setParams(RECOMMENDED_PARAMS);

  let activePointerId: number | null = null;
  let pointerStartX = 0;
  let pointerStartY = 0;
  let dragGrabOffset = 0;
  let isDragging = false;
  let dragStartTabId = "";
  let suppressNextClick = false;
  let resizeObserver: ResizeObserver | null = null;
  let themeObserver: MutationObserver | null = null;
  let reducedMotionQuery: MediaQueryList | null = null;

  function setTriggerRef(id: string, el: unknown) {
    const dom = el as { $el?: HTMLElement } | HTMLElement | null;
    const resolved = dom && "$el" in dom ? (dom.$el ?? null) : (dom as HTMLElement | null);
    if (resolved) {
      triggerMap.set(id, resolved);
    } else {
      triggerMap.delete(id);
    }
  }

  function measureBoxes(): TabBox[] {
    const track = trackRef.value;
    if (!track || track.offsetWidth <= 0) return [];
    const list: TabBox[] = [];
    for (const tab of options.items.value) {
      const el = triggerMap.get(tab.id);
      if (!el || el.offsetWidth <= 0) continue;
      list.push({
        id: tab.id,
        left: el.offsetLeft,
        top: el.offsetTop,
        width: el.offsetWidth,
        height: el.offsetHeight,
      });
    }
    boxes.value = list;
    return list;
  }

  function findBox(id: string): TabBox | undefined {
    const list = boxes.value.length ? boxes.value : measureBoxes();
    return list.find((b) => b.id === id) ?? list[0];
  }

  function syncImmediate() {
    const list = measureBoxes();
    if (!list.length) return;
    const b = findBox(options.modelValue.value);
    if (b) {
      controller.snapTo(b);
      options.onLayoutRefreshed?.();
    }
  }

  function syncAnimated(id: string) {
    const list = measureBoxes();
    if (!list.length) return;
    const b = findBox(id);
    if (b) {
      controller.setTarget(b);
    }
  }

  function findNearestBoxByCenter(centerX: number): TabBox | undefined {
    const list = boxes.value.length ? boxes.value : measureBoxes();
    if (!list.length) return undefined;
    let best = list[0];
    let bestDist = Infinity;
    for (const b of list) {
      const c = b.left + b.width / 2;
      const d = Math.abs(c - centerX);
      if (d < bestDist) {
        bestDist = d;
        best = b;
      }
    }
    return best;
  }

  function resetPointerState(track: HTMLElement | null) {
    if (activePointerId !== null && track && track.hasPointerCapture?.(activePointerId)) {
      try {
        track.releasePointerCapture(activePointerId);
      } catch {
        // 忽略已释放的 pointer capture
      }
    }
    activePointerId = null;
    isDragging = false;
  }

  function handlePointerDown(e: PointerEvent) {
    if (!options.draggable.value) return;
    if (e.button !== 0 && e.pointerType === "mouse") return;
    if (activePointerId !== null) return;
    const track = trackRef.value;
    if (!track) return;

    const list = measureBoxes();
    if (!list.length) return;
    const activeBox = findBox(options.modelValue.value);
    if (!activeBox) return;

    activePointerId = e.pointerId;
    pointerStartX = e.clientX;
    pointerStartY = e.clientY;
    isDragging = false;
    dragStartTabId = options.modelValue.value;

    const trackRect = track.getBoundingClientRect();
    const localX = e.clientX - trackRect.left;
    const insideActive =
      localX >= activeBox.left && localX <= activeBox.left + activeBox.width;
    dragGrabOffset = insideActive ? localX - activeBox.left : activeBox.width / 2;

    controller.beginPress();
  }

  function handlePointerMove(e: PointerEvent) {
    if (activePointerId === null || e.pointerId !== activePointerId) return;
    const track = trackRef.value;
    if (!track) return;

    const dx = e.clientX - pointerStartX;
    const dy = e.clientY - pointerStartY;

    if (!isDragging) {
      if (Math.abs(dx) >= DRAG_THRESHOLD_PX && Math.abs(dx) >= Math.abs(dy) * 0.8) {
        isDragging = true;
        suppressNextClick = true;
        try {
          track.setPointerCapture(e.pointerId);
        } catch {
          // 忽略不支持捕获的场景
        }
      } else {
        return;
      }
    }

    if (Math.abs(dy) > CANCEL_VERTICAL_PX) {
      const originBox = findBox(dragStartTabId);
      resetPointerState(track);
      controller.endPressOrDrag(originBox, true);
      window.setTimeout(() => {
        suppressNextClick = false;
      }, 0);
      return;
    }

    const list = boxes.value;
    if (!list.length) return;
    const minLeft = list[0].left;
    const last = list[list.length - 1];
    const maxLeft = last.left;
    const trackRect = track.getBoundingClientRect();
    const localX = e.clientX - trackRect.left;
    const desiredLeft = localX - dragGrabOffset;
    const hovered = findNearestBoxByCenter(desiredLeft + snapshot.value.width / 2);
    const width = hovered ? hovered.width : snapshot.value.width;
    controller.updateDrag(desiredLeft, width, minLeft, maxLeft);
  }

  function handlePointerUp(e: PointerEvent) {
    if (activePointerId === null || e.pointerId !== activePointerId) return;
    const track = trackRef.value;
    const wasDragging = isDragging;
    resetPointerState(track);

    if (wasDragging) {
      const center = snapshot.value.x + snapshot.value.width / 2;
      const targetBox = findNearestBoxByCenter(center) ?? findBox(options.modelValue.value);
      if (targetBox) {
        controller.endPressOrDrag(targetBox, false);
        if (targetBox.id !== options.modelValue.value) {
          options.onSelect(targetBox.id);
        }
      }
      window.setTimeout(() => {
        suppressNextClick = false;
      }, 0);
    } else {
      const activeBox = findBox(options.modelValue.value);
      window.setTimeout(() => {
        if (options.modelValue.value === dragStartTabId && activeBox) {
          controller.endPressOrDrag(activeBox, false);
        }
      }, 0);
    }
  }

  function handlePointerCancel(e: PointerEvent) {
    if (activePointerId === null || e.pointerId !== activePointerId) return;
    const originBox = findBox(dragStartTabId) ?? findBox(options.modelValue.value);
    resetPointerState(trackRef.value);
    controller.endPressOrDrag(originBox, true);
    suppressNextClick = false;
  }

  function handleClickCapture(e: MouseEvent) {
    if (suppressNextClick) {
      e.preventDefault();
      e.stopPropagation();
      suppressNextClick = false;
    }
  }

  function handleVisibilityChange() {
    controller.setPageHidden(document.hidden);
  }

  function handleWindowBlur() {
    if (activePointerId !== null) {
      const originBox = findBox(dragStartTabId) ?? findBox(options.modelValue.value);
      resetPointerState(trackRef.value);
      controller.endPressOrDrag(originBox, true);
      suppressNextClick = false;
    }
  }

  function onReducedMotionChange() {
    controller.setReducedMotion(reducedMotionQuery?.matches ?? false);
  }

  function readThemeFromRoot() {
    const nextDark = document.documentElement.dataset.theme === "dark";
    if (nextDark !== isDark.value) {
      isDark.value = nextDark;
      options.onThemeChanged?.(nextDark);
    }
  }

  watch(
    () => options.modelValue.value,
    (nextId) => {
      syncAnimated(nextId);
    },
    { flush: "post" },
  );

  watch(
    () => options.items.value,
    async () => {
      await nextTick();
      syncImmediate();
    },
    { deep: true },
  );

  onMounted(async () => {
    await nextTick();
    if (typeof window !== "undefined") {
      reducedMotionQuery = window.matchMedia("(prefers-reduced-motion: reduce)");
      controller.setReducedMotion(reducedMotionQuery.matches);
      reducedMotionQuery.addEventListener("change", onReducedMotionChange);
      document.addEventListener("visibilitychange", handleVisibilityChange);
      window.addEventListener("blur", handleWindowBlur);
      window.addEventListener("pointermove", handlePointerMove);
      window.addEventListener("pointerup", handlePointerUp);
      window.addEventListener("pointercancel", handlePointerCancel);

      // 监听根节点 data-theme（不重复注册系统主题监听器，遵循 usePreferences 单一真源约束）
      readThemeFromRoot();
      themeObserver = new MutationObserver(readThemeFromRoot);
      themeObserver.observe(document.documentElement, {
        attributes: true,
        attributeFilter: ["data-theme"],
      });

      if (document.fonts?.ready) {
        void document.fonts.ready.then(() => syncImmediate());
      }
    }

    syncImmediate();
    if (trackRef.value && typeof ResizeObserver !== "undefined") {
      resizeObserver = new ResizeObserver(() => {
        const el = trackRef.value;
        if (!el || el.offsetWidth <= 0) {
          controller.setPageHidden(true);
          return;
        }
        controller.setPageHidden(document.hidden);
        syncImmediate();
      });
      resizeObserver.observe(trackRef.value);
    }
  });

  onBeforeUnmount(() => {
    controller.destroy();
    resizeObserver?.disconnect();
    themeObserver?.disconnect();
    reducedMotionQuery?.removeEventListener("change", onReducedMotionChange);
    document.removeEventListener("visibilitychange", handleVisibilityChange);
    window.removeEventListener("blur", handleWindowBlur);
    window.removeEventListener("pointermove", handlePointerMove);
    window.removeEventListener("pointerup", handlePointerUp);
    window.removeEventListener("pointercancel", handlePointerCancel);
  });

  function setParams(next: Partial<LiquidGlassParams>) {
    controller.setParams(next);
  }

  return {
    trackRef,
    isDark,
    snapshot,
    setTriggerRef,
    syncImmediate,
    setParams,
    handlePointerDown,
    handlePointerCancel,
    handleClickCapture,
  };
}
