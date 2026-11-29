<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import {
  ARTWORK_CATALOG,
  DEFAULT_BRAND,
  createArtworkById,
  type ArtworkId,
  type ArtworkInstance,
  type ArtworkResumeOptions,
  type BrandConfig,
  type RenderAtOptions,
  type ThemeMode,
} from "../src";
import ControlPopover from "./components/ControlPopover.vue";
import HomePreviewModal from "./components/HomePreviewModal.vue";

interface LogoLabBridge {
  catalog: readonly { id: ArtworkId; num: string; title: string; zh: string }[];
  selectArtwork: (id: ArtworkId) => void;
  setTheme: (next: ThemeMode) => void;
  setDebug: (next: boolean) => void;
  setSize: (w: number) => void;
  setLoop: (next: boolean) => void;
  setQuiet: (next: boolean) => void;
  setReducedMotion: (next: boolean) => void;
  setBrandName: (name: string) => void;
  enter: () => void;
  leave: () => void;
  suspend: () => void;
  resume: (opts?: ArtworkResumeOptions) => void;
  replay: () => void;
  triggerInteraction: () => void;
  openControls: (open: boolean) => void;
  openHomePreview: (open: boolean) => void;
  selectPreviewArtwork: (id: ArtworkId) => void;
  renderAt: (t: number, opts?: RenderAtOptions) => void;
  renderPreviewAt: (t: number, opts?: RenderAtOptions) => void;
  getPreviewLayoutMetrics: () => ReturnType<InstanceType<typeof HomePreviewModal>["getLayoutMetrics"]> | null;
  getState: () => Record<string, unknown>;
}

declare global {
  interface Window {
    __LOGO_LAB__?: LogoLabBridge;
  }
}

const prefersDark =
  typeof window !== "undefined" && window.matchMedia?.("(prefers-color-scheme: dark)").matches;
const prefersReduced =
  typeof window !== "undefined" && window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;

const activeId = ref<ArtworkId>("film-projector");
const previewId = ref<ArtworkId>("film-projector");
const theme = ref<ThemeMode>(prefersDark ? "dark" : "light");
const playing = ref(true);
const speed = ref(1);
const size = ref(600);
const loop = ref(true);
const debug = ref(false);
const quiet = ref(false);
const reducedMotion = ref(Boolean(prefersReduced));
const controlsOpen = ref(false);
const previewOpen = ref(false);
const brandNameInput = ref(DEFAULT_BRAND.name);

const brand = computed<BrandConfig>(() => ({
  ...DEFAULT_BRAND,
  name: brandNameInput.value.trim() || DEFAULT_BRAND.name,
}));

const activeMeta = computed(
  () => ARTWORK_CATALOG.find((item) => item.id === activeId.value) ?? ARTWORK_CATALOG[0]!,
);

const stageMountRef = ref<HTMLDivElement | null>(null);
const previewModalRef = ref<InstanceType<typeof HomePreviewModal> | null>(null);
const activeDescription = ref("");
const activePolicyLabel = ref("");
let stageInstance: ArtworkInstance | null = null;

function mountStage(id: ArtworkId): void {
  activeId.value = id;
  if (stageInstance) {
    stageInstance.destroy();
    stageInstance = null;
  }
  if (!stageMountRef.value) return;
  stageInstance = createArtworkById(id);
  // 不强制覆盖 loop：遵循每个作品自身的默认动画策略（例如 Handwriting 默认仅完整书写一次）
  stageInstance.mount(stageMountRef.value, {
    brand: brand.value,
    theme: theme.value,
    width: size.value,
    speed: speed.value,
    debug: debug.value,
    quiet: quiet.value,
    reducedMotion: reducedMotion.value,
    autoplay: playing.value && !previewOpen.value,
  });
  loop.value = stageInstance.getState().loop;
  activeDescription.value = stageInstance.description;
  activePolicyLabel.value =
    stageInstance.policy.idleMode === "static-after-entrance"
      ? "单次书写后静止（点击或重播再写）"
      : "持续轻静息";
}

function toggleTheme(): void {
  theme.value = theme.value === "dark" ? "light" : "dark";
}

function togglePlay(): void {
  playing.value = !playing.value;
  if (playing.value) stageInstance?.play();
  else stageInstance?.pause();
}

function handleReplay(): void {
  playing.value = true;
  stageInstance?.play();
  stageInstance?.replay();
}

function handleInteract(): void {
  playing.value = true;
  stageInstance?.play();
  stageInstance?.triggerInteraction();
}

function openPreview(open: boolean): void {
  previewOpen.value = open;
  if (open) {
    controlsOpen.value = false;
    previewId.value = activeId.value;
    stageInstance?.suspend();
  } else {
    stageInstance?.resume();
  }
}

function handleLoopToggle(next: boolean): void {
  loop.value = next;
  stageInstance?.setLoop(next);
}

watch(
  theme,
  (next) => {
    document.documentElement.dataset.theme = next;
    stageInstance?.setTheme(next);
  },
  { immediate: true },
);
watch(speed, (next) => stageInstance?.setSpeed(next));
watch(size, (next) => stageInstance?.setSize(next));
watch(debug, (next) => stageInstance?.setDebug(next));
watch(quiet, (next) => stageInstance?.setQuiet(next));
watch(reducedMotion, (next) => stageInstance?.setReducedMotion(next));
watch(
  () => brand.value.name,
  () => stageInstance?.setBrand(brand.value),
);

function onGlobalClick(): void {
  if (controlsOpen.value) controlsOpen.value = false;
}

function onKeyDown(e: KeyboardEvent): void {
  if (e.key === "Escape") {
    if (previewOpen.value) openPreview(false);
    else if (controlsOpen.value) controlsOpen.value = false;
  }
}

onMounted(() => {
  mountStage(activeId.value);
  document.addEventListener("click", onGlobalClick);
  document.addEventListener("keydown", onKeyDown);

  window.__LOGO_LAB__ = {
    catalog: ARTWORK_CATALOG.map((c) => ({ id: c.id, num: c.num, title: c.title, zh: c.zh })),
    selectArtwork: (id) => mountStage(id),
    setTheme: (next) => {
      theme.value = next === "dark" ? "dark" : "light";
      document.documentElement.dataset.theme = theme.value;
      stageInstance?.setTheme(theme.value);
    },
    setDebug: (next) => {
      debug.value = Boolean(next);
      stageInstance?.setDebug(debug.value);
    },
    setSize: (w) => {
      size.value = Number(w);
      stageInstance?.setSize(size.value);
    },
    setLoop: (next) => {
      handleLoopToggle(Boolean(next));
    },
    setQuiet: (next) => {
      quiet.value = Boolean(next);
      stageInstance?.setQuiet(quiet.value);
    },
    setReducedMotion: (next) => {
      reducedMotion.value = Boolean(next);
      stageInstance?.setReducedMotion(reducedMotion.value);
    },
    setBrandName: (name) => {
      brandNameInput.value = name;
      stageInstance?.setBrand(brand.value);
    },
    enter: () => {
      playing.value = true;
      stageInstance?.enter();
    },
    leave: () => {
      stageInstance?.leave();
    },
    suspend: () => {
      stageInstance?.suspend();
    },
    resume: (opts) => {
      stageInstance?.resume(opts);
    },
    replay: () => {
      handleReplay();
    },
    triggerInteraction: () => {
      handleInteract();
    },
    openControls: (open) => {
      controlsOpen.value = Boolean(open);
    },
    openHomePreview: (open) => openPreview(Boolean(open)),
    selectPreviewArtwork: (id) => {
      previewId.value = id;
    },
    renderAt: (t, opts = {}) => {
      playing.value = false;
      if (opts.theme) {
        theme.value = opts.theme;
        document.documentElement.dataset.theme = opts.theme;
      }
      if (opts.debug !== undefined) {
        debug.value = Boolean(opts.debug);
      }
      stageInstance?.renderAt(t, opts);
    },
    renderPreviewAt: (t, opts = {}) => {
      previewModalRef.value?.renderPreviewAt(t, opts);
    },
    getPreviewLayoutMetrics: () => previewModalRef.value?.getLayoutMetrics() ?? null,
    getState: () => ({
      activeId: activeId.value,
      previewId: previewId.value,
      theme: theme.value,
      playing: playing.value,
      speed: speed.value,
      size: size.value,
      loop: loop.value,
      debug: debug.value,
      quiet: quiet.value,
      reducedMotion: reducedMotion.value,
      instance: stageInstance?.getState() ?? null,
    }),
  };
});

onUnmounted(() => {
  document.removeEventListener("click", onGlobalClick);
  document.removeEventListener("keydown", onKeyDown);
  stageInstance?.destroy();
  stageInstance = null;
  delete window.__LOGO_LAB__;
});
</script>

<template>
  <header class="lab-header">
    <div class="lab-title-group">
      <h1 class="lab-title">Creative Logo Lab</h1>
      <span class="lab-badge">Media Fetcher</span>
    </div>

    <div class="lab-actions">
      <button
        id="btn-theme"
        type="button"
        class="tool-btn"
        :aria-pressed="theme === 'dark'"
        title="切换深浅色主题"
        @click="toggleTheme"
      >
        <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <circle cx="12" cy="12" r="4" />
          <path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41" />
        </svg>
        <span class="btn-label">{{ theme === "dark" ? "浅色" : "深色" }}</span>
      </button>

      <button
        id="btn-controls"
        type="button"
        class="tool-btn"
        :aria-expanded="controlsOpen"
        aria-controls="control-popover"
        @click.stop="controlsOpen = !controlsOpen"
      >
        <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <line x1="4" y1="21" x2="4" y2="14" />
          <line x1="4" y1="10" x2="4" y2="3" />
          <line x1="12" y1="21" x2="12" y2="12" />
          <line x1="12" y1="8" x2="12" y2="3" />
          <line x1="20" y1="21" x2="20" y2="16" />
          <line x1="20" y1="12" x2="20" y2="3" />
          <line x1="1" y1="14" x2="7" y2="14" />
          <line x1="9" y1="8" x2="15" y2="8" />
          <line x1="17" y1="16" x2="23" y2="16" />
        </svg>
        <span>控制面板</span>
      </button>

      <button
        id="btn-preview"
        type="button"
        class="tool-btn tool-btn--primary"
        :aria-expanded="previewOpen"
        aria-controls="home-preview-modal"
        @click="openPreview(true)"
      >
        <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <rect x="3" y="4" width="18" height="14" rx="2" />
          <path d="M8 20h8M12 18v2" />
        </svg>
        <span>首页预览</span>
      </button>

      <ControlPopover
        :open="controlsOpen"
        :playing="playing"
        :speed="speed"
        :size="size"
        :brandName="brandNameInput"
        :loop="loop"
        :policyLabel="activePolicyLabel"
        :debug="debug"
        :quiet="quiet"
        :reducedMotion="reducedMotion"
        @togglePlay="togglePlay"
        @replay="handleReplay"
        @interact="handleInteract"
        @update:speed="speed = $event"
        @update:size="size = $event"
        @update:brandName="brandNameInput = $event"
        @update:loop="handleLoopToggle($event)"
        @update:debug="debug = $event"
        @update:quiet="quiet = $event"
        @update:reducedMotion="reducedMotion = $event"
      />
    </div>
  </header>

  <main class="lab-main">
    <nav id="artwork-switcher" class="artwork-switcher" role="tablist" aria-label="创意字标作品切换">
      <button
        v-for="item in ARTWORK_CATALOG"
        :key="item.id"
        type="button"
        role="tab"
        class="art-tab"
        :class="{ 'is-active': activeId === item.id }"
        :data-artwork="item.id"
        :aria-selected="activeId === item.id"
        @click="mountStage(item.id)"
      >
        <span class="art-tab-num">{{ item.num }}</span>
        <span class="art-tab-name">{{ item.zh }}</span>
        <span class="art-tab-en">{{ item.title }}</span>
      </button>
    </nav>

    <section id="logo-stage-wrapper" class="stage-wrapper" :class="{ 'is-debug': debug }" aria-label="创意字标主舞台">
      <div id="logo-stage-mount" ref="stageMountRef" class="logo-stage-mount"></div>
      <div id="stage-subtitle" class="stage-subtitle">{{ brand.subtitle }}</div>
    </section>

    <div class="artwork-caption">
      <div class="caption-head">
        <span id="artwork-meta-num" class="caption-num">{{ activeMeta.num }}</span>
        <span id="artwork-meta-title">{{ activeMeta.title }} · {{ activeMeta.zh }}</span>
      </div>
      <p id="artwork-meta-desc" class="caption-desc">{{ activeDescription }}</p>
      <p id="artwork-meta-hint" class="caption-hint">{{ activeMeta.hint }}</p>
    </div>
  </main>

  <HomePreviewModal
    ref="previewModalRef"
    :open="previewOpen"
    :artworkId="previewId"
    :theme="theme"
    :brand="brand"
    :speed="speed"
    :quiet="quiet"
    :reducedMotion="reducedMotion"
    @close="openPreview(false)"
    @selectArtwork="previewId = $event"
  />
</template>
