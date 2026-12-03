import { nextTick, onUnmounted, watch, type Ref } from "vue";

export function useMediaCapture(home: Ref<HTMLElement | null>, enabled: Readonly<Ref<boolean>>) {
  let cleanup: (() => void) | undefined;
  let generation = 0;

  const stop = () => {
    generation++;
    cleanup?.();
  };
  watch(enabled, visible => { if (!visible) stop(); }, { flush: "sync" });
  onUnmounted(stop);

  return async (cardId: string, preview?: string) => {
    stop();
    const current = generation;
    const motion = window.matchMedia("(prefers-reduced-motion: reduce)");
    await nextTick();
    if (current !== generation || !enabled.value || motion.matches || document.hidden) return;

    const source = home.value?.querySelector<HTMLElement>("[data-capture-source]");
    const card = home.value?.querySelector<HTMLElement>(`[data-download-card-id="${CSS.escape(cardId)}"]`);
    const target = card?.querySelector<HTMLElement>(".cover");
    if (!source || !card || !target || !target.animate) return;

    const from = source.getBoundingClientRect();
    const to = target.getBoundingClientRect();
    const targetX = to.left + to.width / 2;
    const targetY = to.top + to.height / 2;
    if (!from.width || !to.width || from.bottom <= 0 || from.top >= window.innerHeight ||
      targetX < 0 || targetX >= window.innerWidth || targetY < 0 || targetY >= window.innerHeight) return;

    const scale = Math.min(0.58, from.width * 0.24 / to.width);
    const startY = from.bottom + 8 + to.height * scale / 2;
    if (startY >= targetY) return;
    const dx = from.left + from.width / 2 - targetX;
    const dy = startY - targetY;
    const bend = Math.min(38, Math.abs(dy) * 0.23);
    const transform = (x: number, y: number, angle: number, size: number) =>
      `translate(${x}px, ${y}px) rotate(${angle}deg) scale(${size})`;

    // 临时封面附在真实卡片上，首页布局移动时终点会跟随卡片。
    const tile = document.createElement("div");
    tile.setAttribute("aria-hidden", "true");
    const appearance = getComputedStyle(target);
    Object.assign(tile.style, {
      position: "absolute", inset: "0", zIndex: "2", pointerEvents: "none",
      display: "grid", placeItems: "center", overflow: "hidden",
      border: appearance.border, borderRadius: appearance.borderRadius,
      backgroundColor: appearance.backgroundColor, color: appearance.color,
      boxShadow: "0 6px 16px var(--shadow-color)",
    });

    const placeholder = target.querySelector(".placeholder")?.cloneNode(true);
    if (placeholder) tile.append(placeholder);
    const imageSource = target.querySelector("img")?.src || preview;
    if (imageSource?.startsWith("data:image/")) {
      const image = document.createElement("img");
      image.alt = "";
      Object.assign(image.style, { position: "absolute", inset: "0", width: "100%", height: "100%", objectFit: "cover" });
      image.src = imageSource;
      tile.append(image);
    }

    card.append(tile);
    const animation = tile.animate([
      { offset: 0, transform: transform(dx, dy, -2, scale * 0.85), opacity: 0 },
      { offset: 0.17, transform: transform(dx, dy, -2, scale), opacity: 0.98 },
      { offset: 0.53, transform: transform(dx * 0.53 + bend, dy * 0.4, 2, scale + (1 - scale) * 0.51), opacity: 0.93 },
      { offset: 0.84, transform: transform(0, 0, 0, 1), opacity: 0.22 },
      { offset: 1, transform: "none", opacity: 0 },
    ], { duration: 720, easing: "cubic-bezier(0.22, 0.65, 0.34, 1)" });

    const listeners = new AbortController();
    const visibility = new IntersectionObserver(entries => {
      if (entries.some(entry => !entry.isIntersecting)) stop();
    });
    const finish = () => {
      if (cleanup !== finish) return;
      cleanup = undefined;
      listeners.abort();
      visibility.disconnect();
      animation.cancel();
      tile.remove();
    };
    cleanup = finish;
    visibility.observe(target);
    const options = { signal: listeners.signal };
    document.addEventListener("visibilitychange", () => { if (document.hidden) stop(); }, options);
    window.addEventListener("resize", stop, options);
    motion.addEventListener("change", stop, options);
    void animation.finished.then(finish, finish);
  };
}
