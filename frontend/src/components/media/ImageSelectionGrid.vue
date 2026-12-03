<script setup lang="ts">
import { Circle, CircleCheck, CircleMinus } from "@lucide/vue";
import type { ImageItem } from "../../mygo";
import type { MediaPreviews } from "../../composables/useMediaPreview";
import { formatFileSize } from "../../utils/fileMetadata";
import MediaQualityCard from "./MediaQualityCard.vue";
import MediaQualityGrid from "./MediaQualityGrid.vue";

defineProps<{ images: ImageItem[]; previewMap: MediaPreviews; selectedImages: number[] }>();
const emit = defineEmits<{ toggle: [index: number]; toggleAll: [] }>();
</script>

<template>
  <div class="image-selection-wrapper">
    <button
      class="image-select-all"
      type="button"
      :aria-pressed="selectedImages.length === images.length"
      @click="emit('toggleAll')"
    >
      <CircleCheck v-if="selectedImages.length === images.length" :size="18" />
      <CircleMinus v-else-if="selectedImages.length" :size="18" />
      <Circle v-else :size="18" />
      <span>全选</span>
      <small>{{ selectedImages.length }}/{{ images.length }}</small>
    </button>
    <MediaQualityGrid>
      <MediaQualityCard
        v-for="image in images"
        :key="image.index"
        cover-only
        label=""
        :selection-label="`选择图片 ${image.index}`"
        :cover="image.url ? previewMap[image.url] : ''"
        :size-label="image.size ? formatFileSize(image.size) : undefined"
        :selected="selectedImages.includes(image.index)"
        @select="emit('toggle', image.index)"
      />
    </MediaQualityGrid>
  </div>
</template>

<style scoped>
.image-select-all {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  margin: 0 0 12px;
  padding: 3px 0;
  color: var(--text-main);
  border: 0;
  background: transparent;
  cursor: pointer;
}
.image-select-all:hover {
  color: var(--primary);
}
.image-select-all small {
  margin-left: 4px;
  color: var(--text-sub);
}
</style>
