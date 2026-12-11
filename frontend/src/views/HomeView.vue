<script setup lang="ts">
import { computed, ref } from "vue";
import AppHeader from "../components/home/AppHeader.vue";
import HomeCreativeLogo from "../components/home/HomeCreativeLogo.vue";
import LinkInput from "../components/home/LinkInput.vue";
import MediaParsingOverlay from "../components/home/MediaParsingOverlay.vue";
import SupportedSites from "../components/home/SupportedSites.vue";
import DownloadGallery from "../components/download/DownloadGallery.vue";
import type { CreativeLogoHostController } from "../composables/useCreativeLogoHost";
import type { GalleryCard } from "../composables/useDownloads";
import { useMediaCapture } from "../composables/useMediaCapture";
import type { useMediaWorkflow } from "../composables/useMediaWorkflow";
import type { useSmartClipboard } from "../composables/useSmartClipboard";
import type { CreativeLogoMode } from "../utils/creativeLogo";
import type { ResolvedTheme } from "../utils/preferences";

const props = defineProps<{
  visible: boolean;
  isHomeParsing: boolean;
  captureEnabled: boolean;
  logoHost: CreativeLogoHostController;
  logoMode: CreativeLogoMode;
  theme: ResolvedTheme;
  workflow: Pick<ReturnType<typeof useMediaWorkflow>, "url" | "isPreparing" | "isParsing" | "parseError" | "mediaInfo" | "handleParse" | "parsingSiteId">;
  clipboard: Pick<ReturnType<typeof useSmartClipboard>, "autoFillNotice" | "clearAutoFillNotice" | "markManualInput" | "markUserCleared">;
  credentialError: string;
  cards: GalleryCard[];
  busy: boolean;
  downloadError: string;
}>();

const emit = defineEmits<{
  openCredentials: [];
  openSettings: [];
  openDrawer: [];
  openDownloads: [];
  action: [card: GalleryCard, action: string];
}>();

const { url, isPreparing, isParsing, parseError, mediaInfo, handleParse, parsingSiteId } = props.workflow;
const { autoFillNotice, clearAutoFillNotice, markManualInput, markUserCleared } = props.clipboard;
const homeContent = ref<HTMLElement | null>(null);
const capture = useMediaCapture(homeContent, computed(() => props.visible && props.captureEnabled));
defineExpose({ capture });
</script>

<template>
  <AppHeader v-show="visible" @openCredentials="emit('openCredentials')" @openSettings="emit('openSettings')" />

  <main v-show="visible" ref="homeContent" class="main-content" :class="{ 'no-downloads': cards.length === 0 }">
    <HomeCreativeLogo
      :mode="logoMode"
      :visible="visible"
      :resolvedLogo="logoHost.resolvedLogo.value"
      :theme="theme"
      :quiet="logoHost.quiet.value"
      :windowSuspended="logoHost.windowSuspended.value"
      :windowRestoreSeq="logoHost.windowRestoreSeq.value"
      :manualSwitchSeq="logoHost.manualSwitchSeq.value"
      :consumeHomeMountEntrance="logoHost.consumeHomeMountEntrance"
      :consumeWindowRestoreEntrance="logoHost.consumeWindowRestoreEntrance"
    />

    <LinkInput
      data-capture-source
      v-model="url"
      :isParsing="isPreparing || isParsing"
      @submit="
        clearAutoFillNotice();
        handleParse();
      "
      @pasteError="(msg) => (parseError = msg)"
      @pasteSuccess="
        (text) => {
          parseError = '';
          markManualInput(text);
        }
      "
      @clear="markUserCleared"
      @inputFocus="logoHost.onInputFocus"
      @inputBlur="logoHost.onInputBlur"
      @inputActivity="logoHost.onInputActivity"
    />

    <SupportedSites :historyCards="cards" />

    <div
      v-if="!mediaInfo && autoFillNotice"
      class="clipboard-feedback"
      role="status"
      aria-live="polite"
    >
      {{ autoFillNotice }}
    </div>

    <div class="error-msg" v-if="!mediaInfo && (parseError || credentialError)" role="alert">
      {{ parseError || credentialError }}
    </div>

    <DownloadGallery
      :cards="cards"
      :busy="busy"
      :error="downloadError"
      @action="(card, action) => emit('action', card, action)"
      @openDrawer="emit('openDrawer')"
      @openView="emit('openDownloads')"
    />
  </main>
  <MediaParsingOverlay :active="isHomeParsing && visible" :siteId="parsingSiteId" />
</template>

<style scoped>
.main-content {
  flex: 1;
  padding: 8px 20px 18px;
  max-width: 760px;
  margin: 0 auto;
  width: 100%;
  display: flex;
  flex-direction: column;
  transition: all 0.3s ease;
}

.main-content.no-downloads {
  margin-top: 3vh;
}

@media (max-width: 600px) {
  .main-content {
    box-sizing: border-box;
  }
}

.error-msg {
  color: var(--error-text);
  text-align: center;
  margin-top: 16px;
  background: var(--error-bg);
  padding: 10px;
  border-radius: 8px;
}

.clipboard-feedback {
  align-self: center;
  margin-top: 12px;
  padding: 5px 12px;
  border-radius: 999px;
  font-size: 12px;
  color: var(--selection-text);
  background: var(--selection-bg);
}
</style>
