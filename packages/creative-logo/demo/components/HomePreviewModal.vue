<script setup lang="ts">
import { nextTick, onUnmounted, ref, watch } from "vue";
import {
  ARTWORK_CATALOG,
  createArtworkById,
  type ArtworkId,
  type ArtworkInstance,
  type BrandConfig,
  type RenderAtOptions,
  type ThemeMode,
} from "../../src";

const props = defineProps<{
  open: boolean;
  artworkId: ArtworkId;
  theme: ThemeMode;
  brand: BrandConfig;
  speed: number;
  quiet: boolean;
  reducedMotion: boolean;
}>();

const emit = defineEmits<{
  close: [];
  selectArtwork: [id: ArtworkId];
}>();

const mountRef = ref<HTMLDivElement | null>(null);
const linkText = ref("");
let instance: ArtworkInstance | null = null;

function destroyInstance(): void {
  if (instance) {
    instance.destroy();
    instance = null;
  }
}

function mountPreview(): void {
  destroyInstance();
  if (!props.open || !mountRef.value) return;
  instance = createArtworkById(props.artworkId);
  // 首页实景预览采用各作品正式默认策略（例如 Handwriting 仅完整书写一次后静止）
  instance.mount(mountRef.value, {
    brand: props.brand,
    theme: props.theme,
    width: 408,
    speed: props.speed,
    debug: false,
    quiet: Boolean(linkText.value.trim()) || props.quiet,
    reducedMotion: props.reducedMotion,
    autoplay: true,
  });
}

watch(
  () => [props.open, props.artworkId] as const,
  async ([isOpen]) => {
    if (!isOpen) {
      destroyInstance();
      return;
    }
    await nextTick();
    mountPreview();
  },
  { immediate: true },
);

watch(
  () => props.theme,
  (theme) => instance?.setTheme(theme),
);
watch(
  () => props.speed,
  (speed) => instance?.setSpeed(speed),
);
watch(
  () => [props.quiet, linkText.value] as const,
  ([quiet, text]) => instance?.setQuiet(Boolean(text.trim()) || quiet),
);
watch(
  () => props.reducedMotion,
  (reduced) => instance?.setReducedMotion(reduced),
);
watch(
  () => props.brand.name,
  () => {
    if (props.open) instance?.setBrand(props.brand);
  },
);

onUnmounted(() => {
  destroyInstance();
});

defineExpose({
  renderPreviewAt(t: number, opts?: RenderAtOptions) {
    instance?.renderAt(t, opts);
  },
  getLayoutMetrics() {
    const inputRect = document.querySelector(".home-preview-input-bar")?.getBoundingClientRect();
    const sitesRect = document.querySelector(".home-preview-sites")?.getBoundingClientRect();
    const galleryRect = document.querySelector(".home-preview-gallery")?.getBoundingClientRect();
    const logoRect = mountRef.value?.getBoundingClientRect();
    return {
      logo: logoRect ? { top: logoRect.top, height: logoRect.height } : null,
      inputTop: inputRect?.top ?? null,
      sitesTop: sitesRect?.top ?? null,
      galleryTop: galleryRect?.top ?? null,
    };
  },
});
</script>

<template>
  <div
    v-if="open"
    id="home-preview-modal"
    class="preview-backdrop"
    role="dialog"
    aria-modal="true"
    aria-label="Media Fetcher 首页预览"
    @click.self="emit('close')"
  >
    <div class="preview-dialog">
      <div class="preview-bar">
        <span class="preview-bar-title">Media Fetcher 首页布局预览（固定字标槽位，零跳动）</span>
        <div id="preview-switcher" class="preview-switcher">
          <button
            v-for="item in ARTWORK_CATALOG"
            :key="item.id"
            type="button"
            class="preview-pill"
            :class="{ 'is-active': artworkId === item.id }"
            :aria-pressed="artworkId === item.id"
            @click="emit('selectArtwork', item.id)"
          >
            {{ item.num }} {{ item.zh }}
          </button>
        </div>
        <button id="preview-close" type="button" class="preview-close" aria-label="关闭首页预览" @click="emit('close')">
          ×
        </button>
      </div>

      <div class="home-preview-canvas">
        <div class="home-preview-top-icons" aria-hidden="true">
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8">
            <circle cx="7.5" cy="15.5" r="5.5" />
            <path d="m21 2-9.6 9.6M15.5 7.5 19 11" />
          </svg>
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8">
            <circle cx="12" cy="12" r="3" />
            <path
              d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9c.26.604.852.997 1.51 1H21a2 2 0 0 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1Z"
            />
          </svg>
        </div>

        <div class="home-preview-logo-slot">
          <div id="preview-logo-mount" ref="mountRef"></div>
        </div>
        <p id="preview-subtitle" class="home-preview-subtitle">{{ brand.subtitle }}</p>

        <div class="home-preview-input-bar">
          <input
            id="preview-link-input"
            v-model="linkText"
            type="text"
            placeholder="你的链接"
            aria-label="链接输入框预览"
          />
          <span class="preview-input-icon" aria-hidden="true">
            <svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8">
              <rect x="8" y="2" width="8" height="4" rx="1" />
              <path d="M16 4h2a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2h2" />
            </svg>
          </span>
          <span class="preview-input-icon preview-input-icon--go" aria-hidden="true">
            <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
              <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
              <polyline points="7 10 12 15 17 10" />
              <line x1="12" y1="15" x2="12" y2="3" />
            </svg>
          </span>
        </div>

        <div class="home-preview-sites" aria-label="支持平台">
          <span class="site-chip">
            <svg width="16" height="16" viewBox="0 0 48 48" fill="none" stroke="#00a1d6" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round">
              <rect width="35.733" height="26.558" x="6.134" y="9.403" rx="6.753" />
              <path d="m17.483 4.5l2.925 4.903m-7.149 12.282l6.824-2.726M30.517 4.5l-2.925 4.903m7.149 12.282l-6.824-2.726m1.137 5.957c-.582 1.472-1.15 2.54-2.527 2.54c-1.074 0-1.666-.498-2.527-1.836c-.861 1.338-1.453 1.836-2.527 1.836c-1.377 0-1.945-1.068-2.527-2.54" />
            </svg>
            Bilibili
          </span>
          <span class="site-chip">
            <svg width="16" height="16" viewBox="0 0 48 48" fill="none" stroke="#ff0000" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round">
              <path d="M43.2 14.5a5.02 5.02 0 0 0-3.53-3.55C36.56 10.1 24 10.1 24 10.1s-12.56 0-15.67.85A5.02 5.02 0 0 0 4.8 14.5C4 17.64 4 24 4 24s0 6.36.8 9.5a5.02 5.02 0 0 0 3.53 3.55c3.11.85 15.67.85 15.67.85s12.56 0 15.67-.85a5.02 5.02 0 0 0 3.53-3.55C44 30.36 44 24 44 24s0-6.36-.8-9.5Z" />
              <path d="M20 29.8V18.2L30.4 24L20 29.8Z" />
            </svg>
            YouTube
          </span>
          <span class="site-chip">
            <svg width="16" height="16" viewBox="0 0 48 48" fill="none" stroke="#2dbe60" stroke-width="3" stroke-linecap="round" stroke-linejoin="round">
              <path d="m21.074 29.336l-.162-20.194c.201-3.091-6.673-7.562-8.24-4.2l.162 22.294c-.104 6.994 4.915 6.81 8.24 7.27h10.824c5.004-.1 7.402 7.39 4.523 8.077l-8.4.162c-3.18-.093-5.614-1.387-6.463-3.877" />
            </svg>
            LOFTER
          </span>
        </div>

        <section class="home-preview-gallery" aria-label="下载内容示例">
          <div class="home-preview-gallery-head">
            <h3>我的下载</h3>
            <span style="font-size: 12px; color: var(--mf-sub)">查看全部 ›</span>
          </div>
          <div class="home-preview-grid">
            <div class="mock-card mock-card--1">
              <span class="mock-badge">
                <svg width="13" height="13" viewBox="0 0 48 48" fill="none" stroke="#fff" stroke-width="3">
                  <path d="M43.2 14.5a5.02 5.02 0 0 0-3.53-3.55C36.56 10.1 24 10.1 24 10.1s-12.56 0-15.67.85A5.02 5.02 0 0 0 4.8 14.5C4 17.64 4 24 4 24s0 6.36.8 9.5a5.02 5.02 0 0 0 3.53 3.55c3.11.85 15.67.85 15.67.85s12.56 0 15.67-.85a5.02 5.02 0 0 0 3.53-3.55C44 30.36 44 24 44 24s0-6.36-.8-9.5Z" />
                  <path d="M20 29.8V18.2L30.4 24L20 29.8Z" />
                </svg>
              </span>
              <span>Cinema Short 4K.mp4</span>
            </div>
            <div class="mock-card mock-card--2">
              <span class="mock-badge">
                <svg width="13" height="13" viewBox="0 0 48 48" fill="none" stroke="#fff" stroke-width="3">
                  <rect width="35.733" height="26.558" x="6.134" y="9.403" rx="6.753" />
                  <path d="m17.483 4.5l2.925 4.903m13.034-4.903-2.925 4.903" />
                </svg>
              </span>
              <span>Acoustic Session.m4a</span>
            </div>
            <div class="mock-card mock-card--3">
              <span class="mock-badge">
                <svg width="13" height="13" viewBox="0 0 48 48" fill="none" stroke="#fff" stroke-width="3.5">
                  <path d="m21.074 29.336l-.162-20.194c.201-3.091-6.673-7.562-8.24-4.2l.162 22.294c-.104 6.994 4.915 6.81 8.24 7.27h10.824" />
                </svg>
              </span>
              <span>Illustration Set.jpg</span>
            </div>
            <div class="mock-card mock-card--4">
              <span class="mock-badge">
                <svg width="13" height="13" viewBox="0 0 48 48" fill="none" stroke="#fff" stroke-width="3">
                  <path d="M43.2 14.5a5.02 5.02 0 0 0-3.53-3.55C36.56 10.1 24 10.1 24 10.1s-12.56 0-15.67.85A5.02 5.02 0 0 0 4.8 14.5C4 17.64 4 24 4 24s0 6.36.8 9.5a5.02 5.02 0 0 0 3.53 3.55c3.11.85 15.67.85 15.67.85s12.56 0 15.67-.85a5.02 5.02 0 0 0 3.53-3.55C44 30.36 44 24 44 24s0-6.36-.8-9.5Z" />
                  <path d="M20 29.8V18.2L30.4 24L20 29.8Z" />
                </svg>
              </span>
              <span>Field Recording.mp4</span>
            </div>
          </div>
        </section>
      </div>
    </div>
  </div>
</template>
