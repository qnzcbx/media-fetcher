import { ref } from "vue";
import { fetchPreviewBase64 } from "../api/media";
import type { MediaInfoResponse } from "../mygo";

// 未请求完成时键不存在，空字符串表示封面不可用。
export type MediaPreviews = Record<string, string | undefined>;

export const useMediaPreview = () => {
  const previewMap = ref<MediaPreviews>({});
  let generation = 0;

  const loadPreviews = async (media: MediaInfoResponse) => {
    const current = ++generation;
    previewMap.value = {};
    const urls = new Set([media.coverUrl, media.article?.coverUrl ?? "", ...(media.mediaItems ?? []).map(item => item.coverUrl), ...(media.images ?? []).map((item) => item.url)]);
    await Promise.all([...urls].filter(Boolean).map(async (url) => {
      try {
        const preview = await fetchPreviewBase64(url, media.siteId);
        if (generation === current) {
          previewMap.value[url] = preview?.startsWith("data:image/") ? preview : "";
        }
      } catch {
        if (generation === current) previewMap.value[url] = "";
      }
    }));
  };

  return { previewMap, loadPreviews };
};
