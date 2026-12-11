<script setup lang="ts">
import { X } from "@lucide/vue";
import BaseSheet from "../common/BaseSheet.vue";
import DownloadDirectorySetting from "./DownloadDirectorySetting.vue";
import DownloadEngineSettings from "./DownloadEngineSettings.vue";
import BookSourceSettings from "./BookSourceSettings.vue";
import RuntimeStatusSection from "./RuntimeStatusSection.vue";
import { usePlatformCapabilities } from "../../composables/usePlatformCapabilities";
import ThemeSelector from "./ThemeSelector.vue";
import {
  CREATIVE_LOGO_MODES,
  CREATIVE_LOGO_OPTIONS,
  DEFAULT_CREATIVE_LOGO_ARTWORK,
  DEFAULT_CREATIVE_LOGO_MODE,
} from "../../utils/creativeLogo";
import type {
  AudioFormat,
  CloseBehavior,
  CreativeLogoArtworkId,
  CreativeLogoMode,
  ThemePreference,
} from "../../utils/preferences";

const AUDIO_FORMATS: AudioFormat[] = ["original", "m4a", "mp3"];
const CLOSE_BEHAVIORS: { value: CloseBehavior; label: string }[] = [
  { value: "tray", label: "隐藏至托盘" },
  { value: "quit", label: "退出应用" },
  { value: "ask", label: "每次询问" },
];

const LOGO_MODE_HINTS: Record<CreativeLogoMode, string> = {
  daily: "按本地日期每日轮换一套动态字标，当天保持一致。",
  random: "每次启动应用随机展示一套动态字标，运行期间保持不变。",
  fixed: "固定展示所选动态字标，点击字标可触发专属互动。",
  static: "关闭首页动态效果，使用原始静态花体字标。",
};

withDefaults(
  defineProps<{
    open: boolean;
    downloadDirectory: string;
    theme: ThemePreference;
    creativeLogoMode?: CreativeLogoMode;
    creativeLogoArtwork?: CreativeLogoArtworkId;
    defaultAudioFormat: AudioFormat;
    autoDetectClipboard: boolean;
    closeBehavior?: CloseBehavior;
    downloadNotifications?: boolean;
    trayAvailable?: boolean;
    notificationsSupported?: boolean;
  }>(),
  {
    creativeLogoMode: DEFAULT_CREATIVE_LOGO_MODE,
    creativeLogoArtwork: DEFAULT_CREATIVE_LOGO_ARTWORK,
    closeBehavior: "ask",
    downloadNotifications: true,
    trayAvailable: true,
    notificationsSupported: true,
  },
);

const capabilities = usePlatformCapabilities();
const emit = defineEmits<{
  (e: "close"): void;
  (e: "update:downloadDirectory", value: string): void;
  (e: "update:theme", value: ThemePreference): void;
  (e: "update:creativeLogoMode", value: CreativeLogoMode): void;
  (e: "update:creativeLogoArtwork", value: CreativeLogoArtworkId): void;
  (e: "update:defaultAudioFormat", value: AudioFormat): void;
  (e: "update:autoDetectClipboard", value: boolean): void;
  (e: "update:closeBehavior", value: CloseBehavior): void;
  (e: "update:downloadNotifications", value: boolean): void;
}>();
</script>

<template>
  <BaseSheet
    :open="open"
    side="right"
    width="400px"
    title="设置"
    @update:open="(value) => !value && emit('close')"
  >
    <header class="settings-header">
      <h2>设置</h2>
      <button class="icon-btn" aria-label="关闭" @click="emit('close')">
        <X :size="20" />
      </button>
    </header>

    <div class="settings-content themed-scrollbar">
      <section class="settings-section">
        <h3>外观</h3>
        <ThemeSelector
          :modelValue="theme"
          @update:modelValue="(value) => emit('update:theme', value)"
        />

        <div class="setting-field logo-setting-field">
          <span class="toggle-title">首页字标</span>
          <div class="logo-mode-grid" role="group" aria-label="首页字标展示方式">
            <button
              v-for="option in CREATIVE_LOGO_MODES"
              :key="option.value"
              type="button"
              class="logo-choice-btn"
              :class="{ active: creativeLogoMode === option.value }"
              :aria-pressed="creativeLogoMode === option.value"
              @click="emit('update:creativeLogoMode', option.value)"
            >
              {{ option.label }}
            </button>
          </div>
          <p class="setting-hint">{{ LOGO_MODE_HINTS[creativeLogoMode] }}</p>

          <div
            v-if="creativeLogoMode === 'fixed'"
            class="logo-artwork-grid"
            role="group"
            aria-label="选择固定首页字标"
          >
            <button
              v-for="artwork in CREATIVE_LOGO_OPTIONS"
              :key="artwork.id"
              type="button"
              class="logo-artwork-btn"
              :class="{ active: creativeLogoArtwork === artwork.id }"
              :aria-pressed="creativeLogoArtwork === artwork.id"
              @click="emit('update:creativeLogoArtwork', artwork.id)"
            >
              {{ artwork.label }}
            </button>
          </div>
        </div>
      </section>

      <div class="settings-divider"></div>

      <section class="settings-section">
        <h3>下载偏好</h3>
        <div class="format-row media-parameter-row">
          <span>默认音频格式</span>
          <div class="format-switch media-parameter-segments" role="group" aria-label="默认音频格式">
            <button
              v-for="format in AUDIO_FORMATS"
              :key="format"
              type="button"
              class="segmented-option"
              :aria-pressed="defaultAudioFormat === format"
              @click="emit('update:defaultAudioFormat', format)"
            >
              {{ format === "original" ? "原始" : format.toUpperCase() }}
            </button>
          </div>
        </div>
        <DownloadDirectorySetting
          :modelValue="downloadDirectory"
          @update:modelValue="(value) => emit('update:downloadDirectory', value)"
        />
      </section>

      <div class="settings-divider"></div>

      <section class="settings-section">
        <h3>下载引擎</h3>
        <DownloadEngineSettings v-if="open" />
      </section>

      <div class="settings-divider"></div>

      <section class="settings-section">
        <h3>文学书源</h3>
        <BookSourceSettings v-if="open" />
      </section>

      <div class="settings-divider"></div>

      <section class="settings-section">
        <h3>常规</h3>

        <div class="general-group">
          <div v-if="capabilities.desktopWindow" class="setting-field">
            <span class="toggle-title">关闭主窗口时</span>
            <div class="close-behavior-segments media-parameter-segments" role="group" aria-label="关闭主窗口时">
              <button
                v-for="option in CLOSE_BEHAVIORS"
                :key="option.value"
                type="button"
                class="segmented-option"
                :aria-pressed="closeBehavior === option.value"
                :disabled="option.value === 'tray' && !trayAvailable"
                @click="emit('update:closeBehavior', option.value)"
              >
                {{ option.label }}
              </button>
            </div>
            <p v-if="!trayAvailable" class="setting-hint">
              当前系统托盘不可用，关闭主窗口将直接退出应用。
            </p>
          </div>

          <div class="toggle-row">
            <div class="toggle-copy">
              <span class="toggle-title">自动识别剪贴板链接</span>
            </div>
            <button
              type="button"
              role="switch"
              class="toggle-switch"
              :class="{ 'toggle-switch--on': autoDetectClipboard }"
              :aria-checked="autoDetectClipboard"
              aria-label="自动识别剪贴板链接"
              @click="emit('update:autoDetectClipboard', !autoDetectClipboard)"
            >
              <span class="toggle-thumb"></span>
            </button>
          </div>

          <div class="toggle-row">
            <div class="toggle-copy">
              <span class="toggle-title">下载完成通知</span>
              <span class="toggle-desc">
                {{
                  notificationsSupported
                    ? "窗口在后台时，任务完成后发送系统通知"
                    : "当前系统环境不支持原生通知"
                }}
              </span>
            </div>
            <button
              type="button"
              role="switch"
              class="toggle-switch"
              :class="{ 'toggle-switch--on': downloadNotifications }"
              :aria-checked="downloadNotifications"
              aria-label="下载完成通知"
              @click="emit('update:downloadNotifications', !downloadNotifications)"
            >
              <span class="toggle-thumb"></span>
            </button>
          </div>
        </div>
      </section>

      <div class="settings-divider"></div>

      <RuntimeStatusSection :open="open" />
    </div>
  </BaseSheet>
</template>

<style scoped>
.settings-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 20px 24px;
  background: var(--card-bg);
  border-bottom: 1px solid var(--border);
}

.settings-header h2 {
  font-size: 20px;
  margin: 0;
  font-weight: 500;
}

.icon-btn {
  background: none;
  border: none;
  color: var(--text-main);
  cursor: pointer;
  display: flex;
  align-items: center;
  padding: 4px;
  border-radius: 6px;
}

.icon-btn:hover {
  background: var(--hover-bg);
}

.icon-btn:focus-visible {
  outline: 2px solid var(--focus-ring);
  outline-offset: 1px;
}

.settings-content {
  flex: 1;
  overflow-y: auto;
  padding: 24px;
}

.settings-section h3 {
  margin: 0 0 14px;
  font-size: 14px;
  font-weight: 500;
  color: var(--text-sub);
}

.settings-section + .settings-section {
  margin-top: 24px;
}

.settings-divider {
  height: 1px;
  margin: 24px 0;
  background: var(--border);
}

.general-group {
  display: flex;
  flex-direction: column;
  gap: 18px;
}

.setting-field {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.logo-setting-field {
  margin-top: 18px;
}

.logo-mode-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
}

.logo-artwork-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 6px;
  margin-top: 2px;
}

.logo-choice-btn,
.logo-artwork-btn {
  padding: 9px 10px;
  border: 1px solid var(--border);
  border-radius: 9px;
  background: transparent;
  color: var(--text-main);
  font: inherit;
  font-size: 13px;
  text-align: center;
  cursor: pointer;
  transition: background-color 0.16s ease, border-color 0.16s ease, color 0.16s ease;
}

.logo-artwork-btn {
  padding: 7px 10px;
  font-size: 12.5px;
}

.logo-choice-btn:hover,
.logo-artwork-btn:hover {
  background: var(--hover-bg);
}

.logo-choice-btn:focus-visible,
.logo-artwork-btn:focus-visible {
  outline: 2px solid var(--focus-ring);
  outline-offset: 1px;
}

.logo-choice-btn.active,
.logo-artwork-btn.active {
  background: var(--selection-bg);
  border-color: var(--selection-bg);
  color: var(--selection-text);
  font-weight: 500;
}

.close-behavior-segments {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  width: 100%;
}

.close-behavior-segments .segmented-option {
  text-align: center;
  white-space: nowrap;
}

.close-behavior-segments .segmented-option:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.setting-hint,
.toggle-desc {
  display: block;
  margin: 0;
  font-size: 12px;
  line-height: 1.5;
  color: var(--text-sub);
}

.toggle-desc {
  margin-top: 3px;
}

.toggle-row {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
}

.toggle-copy {
  flex: 1;
  min-width: 0;
}

.toggle-title {
  display: block;
  font-size: 14px;
  font-weight: 500;
  color: var(--text-main);
}

.toggle-switch {
  position: relative;
  flex-shrink: 0;
  width: 42px;
  height: 24px;
  margin-top: 2px;
  padding: 2px;
  border: 1px solid var(--border);
  border-radius: 999px;
  background: var(--input-bg);
  cursor: pointer;
  transition: background-color 0.18s ease, border-color 0.18s ease;
}

.toggle-switch--on {
  background: var(--primary);
  border-color: var(--primary-hover);
}

.toggle-switch:focus-visible {
  outline: 2px solid var(--focus-ring);
  outline-offset: 2px;
}

.toggle-thumb {
  display: block;
  width: 18px;
  height: 18px;
  border-radius: 50%;
  background: var(--card-bg);
  box-shadow: 0 1px 2px var(--shadow-color);
  transform: translateX(0);
  transition: transform 0.18s ease;
}

.toggle-switch--on .toggle-thumb {
  transform: translateX(18px);
}

</style>
