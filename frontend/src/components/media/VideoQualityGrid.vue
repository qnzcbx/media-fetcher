<script setup lang="ts">
import MediaQualityCard from "./MediaQualityCard.vue";
import MediaQualityGrid from "./MediaQualityGrid.vue";
import { computed } from "vue";
import type { AudioStream } from "../../mygo";
import type { MediaPreviews } from "../../composables/useMediaPreview";
import { pickVideoStreamForGroup, videoDetails, videoQualityLabel, videoSizeLabel, type UniqueVideoStream } from "../../utils/media";

const props = defineProps<{
  videoStreams: UniqueVideoStream[];
  previewMap: MediaPreviews;
  coverUrl: string;
  selectedVideoID: number;
  selectedVideoGroupKey?: string;
  selectedVideoKey?: string;
  selectedVideoCodec: string;
  showUnlockCard?: boolean;
  progressive?: boolean;
  audioStream?: AudioStream;
  complete?: boolean;
}>();

const emit = defineEmits<{
  (e: "select", id: number, codec: string, groupKey: string, streamKey: string): void;
  (e: "unlock"): void;
}>();

const cards = computed(() => props.videoStreams.map(item => {
  const stream = pickVideoStreamForGroup(item, props.selectedVideoCodec);
  const displayed = item.streams.find(track => props.selectedVideoKey && track.stream_key === props.selectedVideoKey) ?? stream;
  return { item, stream, displayed };
}));
</script>

<template>
  <MediaQualityGrid>
    <MediaQualityCard
      v-if="showUnlockCard"
      :cover="coverUrl ? previewMap[coverUrl] : ''"
      label="点击解锁高品质"
      locked
      accent-label
      @select="emit('unlock')"
    />

    <MediaQualityCard
      v-for="{ item, stream, displayed } in cards"
      :key="item.groupKey"
      :cover="coverUrl ? previewMap[coverUrl] : ''"
      :label="videoQualityLabel(item.stream)"
      :sizeLabel="complete && !audioStream ? undefined : videoSizeLabel(displayed, audioStream, progressive)"
      :details="videoDetails(displayed)"
      :selected="selectedVideoGroupKey ? selectedVideoGroupKey === item.groupKey : selectedVideoID === item.stream.id"
      @select="emit('select', stream.id, stream.codec, item.groupKey, stream.stream_key ?? '')"
    />
  </MediaQualityGrid>
</template>
