<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from "vue";
import {
  ChevronLeft,
  Ellipsis,
  ExternalLink,
  File,
  FolderOpen,
  LoaderCircle,
  Trash2,
} from "@lucide/vue";
import { DesktopService, type LocalView } from "../mygo";
import { useActionMenu } from "../composables/useActionMenu";
import type { GalleryCard } from "../composables/useDownloads";
import { resolveSourceBrand } from "../utils/fileMetadata";
import { viewableSource } from "../utils/url";
import BrandIcon from "../components/icons/BrandIcon.vue";
import LocalMediaPlayer from "../components/viewer/LocalMediaPlayer.vue";
import LocalImageViewer from "../components/viewer/LocalImageViewer.vue";
import LocalReader from "../components/viewer/LocalReader.vue";
import "../styles/local-viewer.css";

const props = defineProps<{ card: GalleryCard; actionError?: string }>();
const emit = defineEmits<{ back: []; action: [card: GalleryCard, action: string] }>();
const back = ref<HTMLButtonElement>();
const menuButton = ref<HTMLButtonElement | null>(null);
const menuPanel = ref<HTMLElement | null>(null);
const {
  isOpen: menu,
  toggle,
  close,
} = useActionMenu({ menuRef: menuPanel, triggerRef: menuButton });
const view = ref<LocalView>();
const error = ref("");
const imageIndex = ref(0);
const imageActionError = ref("");
const leaving = ref(false);
let release = async () => {};
const brand = computed(() => resolveSourceBrand(props.card));
const source = computed(() => viewableSource(props.card.sourceUrl));
const reader = computed(() => props.card.kind === "document");
const renewalInterval = 5 * 60 * 1000;

async function action(kind: string) {
  close();
  imageActionError.value = "";
  if (kind === "file" && view.value?.kind === "image" && imageIndex.value !== view.value.index) {
    try {
      await DesktopService.openLocalImageFile(view.value.token, imageIndex.value);
    } catch (reason) {
      imageActionError.value = reason instanceof Error ? reason.message : "无法打开当前图片";
    }
    return;
  }
  emit("action", props.card, kind);
}

async function leave() {
  if (leaving.value) return;
  leaving.value = true;
  view.value = undefined;
  await release();
  emit("back");
}

onMounted(async () => {
  await nextTick();
  back.value?.focus();
});

watch(
  () => props.card.id,
  async (id, _, onCleanup) => {
    let current = true;
    let token = "";
    let renewal: ReturnType<typeof setTimeout> | undefined;
    let renewedAt = 0;
    let renewing = false;
    const renew = async () => {
      if (!token || renewing) return;
      clearTimeout(renewal);
      renewing = true;
      const opened = token;
      try {
        if (!(await DesktopService.renewLocalView(opened))) {
          if (token !== opened) return;
          token = "";
          view.value = undefined;
          error.value = "查看权限已失效，请返回后重新打开";
          window.removeEventListener("focus", renewOnFocus);
        } else {
          renewedAt = Date.now();
        }
      } catch {
        // 暂时的 IPC 失败由下一次续期重试，阅读位置和播放状态保持不动。
      } finally {
        renewing = false;
        if (token === opened) renewal = setTimeout(renew, renewalInterval);
      }
    };
    const renewOnFocus = () => {
      if (Date.now() - renewedAt >= renewalInterval) void renew();
    };
    const closeSession = async () => {
      const opened = token;
      token = "";
      clearTimeout(renewal);
      window.removeEventListener("focus", renewOnFocus);
      if (opened) await DesktopService.closeLocalView(opened).catch(() => {});
    };
    release = closeSession;
    onCleanup(() => {
      current = false;
      void closeSession();
    });
    view.value = undefined;
    error.value = "";
    try {
      const opened = await DesktopService.openLocalView(id);
      if (!current) {
        await DesktopService.closeLocalView(opened.token);
        return;
      }
      token = opened.token;
      renewedAt = Date.now();
      renewal = setTimeout(renew, renewalInterval);
      window.addEventListener("focus", renewOnFocus);
      imageIndex.value = opened.index;
      view.value = opened;
    } catch (reason) {
      if (current)
        error.value = reason instanceof Error ? reason.message : String(reason || "无法打开此文件");
    }
  },
  { immediate: true },
);
</script>

<template>
  <section class="local-viewer" aria-label="本地资源查看" @keydown.esc="close">
    <header class="viewer-toolbar" :class="{ 'viewer-toolbar--media': !reader }">
      <div class="viewer-toolbar-start">
        <button
          ref="back"
          class="viewer-command viewer-icon"
          type="button"
          title="返回"
          aria-label="返回"
          :disabled="leaving"
          @click="leave"
        >
          <ChevronLeft :size="21" />
        </button>
        <div v-if="reader" id="local-reader-outline-tools" class="viewer-reader-tools" />
      </div>
      <div v-if="!reader" class="viewer-title" :title="card.title">
        <BrandIcon v-if="brand" :name="brand.id" :size="19" variant="color" />
        <span>{{ card.title }}</span>
      </div>
      <div class="viewer-toolbar-end">
        <div id="local-reader-tools" class="viewer-reader-tools" />
        <button
          v-if="source"
          class="viewer-command viewer-icon"
          type="button"
          title="原网页"
          aria-label="原网页"
          @click="action('source')"
        >
          <ExternalLink :size="17" />
        </button>
        <button
          ref="menuButton"
          class="viewer-command viewer-icon"
          type="button"
          title="更多操作"
          aria-label="更多操作"
          :aria-expanded="menu"
          @click="toggle"
        >
          <Ellipsis :size="19" />
        </button>
        <div v-if="menu" ref="menuPanel" class="viewer-menu">
          <button type="button" @click="action('file')">
            <File :size="16" /> 使用系统程序打开
          </button>
          <button type="button" @click="action('folder')">
            <FolderOpen :size="16" /> 打开目录
          </button>
          <template v-if="source">
            <button type="button" @click="action('source')">
              <ExternalLink :size="16" /> 打开原网页
            </button>
            <button type="button" @click="action('copy')">复制原链接</button>
          </template>
          <button type="button" class="viewer-danger" @click="action('recycle')">
            <Trash2 :size="16" /> 删除
          </button>
        </div>
      </div>
    </header>
    <p v-if="imageActionError || actionError" role="alert" class="viewer-action-error">
      {{ imageActionError || actionError }}
    </p>
    <div v-if="error" class="viewer-empty" role="alert">
      {{ error }}
      <button class="viewer-command" type="button" @click="action('file')">使用系统程序打开</button>
    </div>
    <div v-else-if="!view" class="viewer-empty" role="status">
      <LoaderCircle class="viewer-spinner" :size="22" /> 正在读取本地文件
    </div>
    <LocalReader
      v-else-if="view.kind === 'document'"
      :token="view.token"
      @external="action('file')"
    />
    <LocalImageViewer
      v-else-if="view.kind === 'image'"
      v-model:index="imageIndex"
      :urls="view.urls"
      @external="action('file')"
    />
    <LocalMediaPlayer
      v-else-if="view.urls[0]"
      :src="view.urls[0]"
      :audio="view.kind === 'audio'"
      :card="card"
      @external="action('file')"
    />
  </section>
</template>
