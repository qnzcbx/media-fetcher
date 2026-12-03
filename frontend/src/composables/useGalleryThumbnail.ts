import { computed, onMounted, onUnmounted, ref, watch, type Ref } from "vue";
import { downloadAPI } from "../api/download";
import type { GalleryCard } from "./useDownloads";

export function useGalleryThumbnail(card: () => GalleryCard, target: Ref<HTMLElement | null>) {
  const visible = ref(false);
  const thumbnail = ref("");
  const imageFailed = ref(false);
  let observer: IntersectionObserver | undefined;
  onMounted(() => {
    if (!target.value || typeof IntersectionObserver === "undefined") {
      visible.value = true;
      return;
    }
    observer = new IntersectionObserver((entries) => {
      if (!entries.some((entry) => entry.isIntersecting)) return;
      visible.value = true;
      observer?.disconnect();
    });
    observer.observe(target.value);
  });
  onUnmounted(() => observer?.disconnect());

  const canRequest = computed(() => {
    const record = card();
    return record.status === "done" && (!!record.thumbnail ||
      record.kind === "video" && record.fileState !== "missing" && record.fileState !== "unavailable");
  });
  watch([visible, () => card().id, () => card().thumbnail, canRequest], async ([shown, id, , ready], _, onCleanup) => {
    let current = true;
    onCleanup(() => { current = false; });
    thumbnail.value = "";
    if (!shown || !ready) return;
    try {
      const data = await downloadAPI.thumbnail(id);
      if (current && data?.startsWith("data:image/")) thumbnail.value = data;
    } catch {
      // 保留卡片的占位与现有下载状态。
    }
  });

  const coverSource = computed(() => {
    const preview = card().preview;
    return thumbnail.value || (preview?.startsWith("data:image/") ? preview : "");
  });
  watch(coverSource, () => { imageFailed.value = false; });
  return { coverSource, imageFailed };
}
