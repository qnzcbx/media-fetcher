<script setup lang="ts">
import { computed, ref } from "vue";
import BrandIcon from "../icons/BrandIcon.vue";
import { isImageBrand } from "../../assets/brands";
import {
  getSitesForCategory,
  SITE_CATEGORY_TABS,
  type HistorySiteRecord,
  type SiteCategoryId,
} from "../../utils/supportedSites";

const props = withDefaults(
  defineProps<{
    historyCards?: readonly HistorySiteRecord[];
  }>(),
  {
    historyCards: () => [],
  },
);

const activeCategory = ref<SiteCategoryId>("frequent");
const tabRefs = ref<HTMLButtonElement[]>([]);

const sites = computed(() => getSitesForCategory(activeCategory.value, props.historyCards));

const selectCategory = (id: SiteCategoryId) => {
  activeCategory.value = id;
};

const onTabKeydown = (event: KeyboardEvent, index: number) => {
  const count = SITE_CATEGORY_TABS.length;
  let next = -1;
  if (event.key === "ArrowRight") next = (index + 1) % count;
  else if (event.key === "ArrowLeft") next = (index - 1 + count) % count;
  else if (event.key === "Home") next = 0;
  else if (event.key === "End") next = count - 1;
  if (next < 0) return;
  event.preventDefault();
  activeCategory.value = SITE_CATEGORY_TABS[next].id;
  tabRefs.value[next]?.focus();
};
</script>

<template>
  <section class="supported-sites-block" aria-label="支持的平台分类">
    <div class="site-category-tabs" role="tablist" aria-label="平台分类">
      <button
        v-for="(tab, index) in SITE_CATEGORY_TABS"
        :key="tab.id"
        :ref="(el) => { if (el) tabRefs[index] = el as HTMLButtonElement; }"
        type="button"
        role="tab"
        class="category-tab"
        :class="{ active: activeCategory === tab.id }"
        :id="`site-tab-${tab.id}`"
        :aria-selected="activeCategory === tab.id"
        :aria-controls="`site-panel-${tab.id}`"
        :tabindex="activeCategory === tab.id ? 0 : -1"
        @click="selectCategory(tab.id)"
        @keydown="onTabKeydown($event, index)"
      >
        {{ tab.label }}
      </button>
    </div>

    <ul
      :id="`site-panel-${activeCategory}`"
      role="tabpanel"
      :aria-labelledby="`site-tab-${activeCategory}`"
      class="supported-sites"
      aria-label="支持的平台"
    >
      <li v-for="site in sites" :key="site.id" class="supported-site" :data-site="site.id">
        <span class="site-symbol">
          <span class="site-badge" :class="{ 'site-badge--image': isImageBrand(site.id) }">
            <BrandIcon
              :name="site.id"
              :size="isImageBrand(site.id) ? 28 : site.id === 'lofter' ? 20 : 17"
            />
          </span>
        </span>
        <span>{{ site.label }}</span>
      </li>
    </ul>
  </section>
</template>

<style scoped>
.supported-sites-block {
  display: flex;
  flex-direction: column;
  align-items: center;
  margin-top: 10px;
}

.site-category-tabs {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px;
  border-radius: 999px;
  background: var(--input-bg);
  border: 1px solid var(--border);
}

.category-tab {
  min-width: 48px;
  height: 24px;
  padding: 0 11px;
  border: 0;
  border-radius: 999px;
  background: transparent;
  color: var(--text-sub);
  font: inherit;
  font-size: 12px;
  font-weight: 500;
  line-height: 1;
  cursor: pointer;
  transition: background-color 0.16s ease, color 0.16s ease;
}

.category-tab:hover:not(.active) {
  color: var(--text-main);
}

.category-tab.active {
  background: var(--card-bg);
  color: var(--text-main);
  box-shadow: 0 1px 2px var(--shadow-color);
}

.category-tab:focus-visible {
  outline: 2px solid var(--focus-ring);
  outline-offset: 1px;
}

.supported-sites {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: 8px 8px;
  width: 100%;
  min-height: 60px;
  margin: 10px 0 0;
  padding: 0;
  list-style: none;
}

.supported-site {
  display: flex;
  flex: 0 0 64px;
  flex-direction: column;
  align-items: center;
  gap: 5px;
  color: var(--text-assist);
  font-size: 12px;
  line-height: 1.25;
  white-space: nowrap;
}

.site-symbol {
  display: grid;
  width: 40px;
  height: 40px;
  place-items: center;
  border-radius: 11px;
  background: var(--site-icon-mat);
}

.site-badge {
  display: grid;
  width: 28px;
  height: 28px;
  place-items: center;
  border-radius: 7px;
  background: var(--site-badge-background);
  color: var(--site-badge-mark, var(--site-icon-mark));
  overflow: hidden;
}

.site-badge--image {
  background: transparent;
}

[data-site="bilibili"] {
  --site-badge-background: var(--site-badge-bilibili-bg);
  --site-badge-mark: var(--site-badge-bilibili);
}
[data-site="youtube"] {
  --site-badge-background: var(--site-badge-youtube-bg);
  --site-badge-mark: var(--site-badge-youtube);
}
[data-site="twitter"] {
  --site-badge-background: var(--site-badge-x);
}
[data-site="bluesky"] {
  --site-badge-background: var(--site-badge-bluesky);
}
[data-site="instagram"] {
  --site-badge-background: var(--site-badge-instagram);
}
[data-site="threads"] {
  --site-badge-background: var(--site-badge-threads);
}
[data-site="tiktok"] {
  --site-badge-background: var(--site-badge-tiktok);
}
[data-site="pinterest"] {
  --site-badge-background: var(--site-badge-pinterest);
}
[data-site="xiaohongshu"] {
  --site-badge-background: var(--site-badge-xiaohongshu);
}
[data-site="lofter"] {
  --site-badge-background: var(--site-badge-lofter);
}
[data-site="fanqie"] {
  --site-badge-background: var(--site-badge-fanqie);
}
[data-site="jjwxc"] {
  --site-badge-background: var(--site-badge-jjwxc);
}
[data-site="qidian"] {
  --site-badge-background: var(--site-badge-qidian);
}
[data-site="qqreader"] {
  --site-badge-background: var(--site-badge-qqreader);
}
[data-site="quark"] {
  --site-badge-background: var(--site-badge-quark);
}
[data-site="baidu"] {
  --site-badge-background: var(--site-badge-baidu);
}
[data-site="xunlei"] {
  --site-badge-background: var(--site-badge-xunlei);
}

[data-site="tiktok"] svg {
  filter: drop-shadow(-0.8px -0.6px 0 var(--site-badge-tiktok-cyan))
    drop-shadow(0.8px 0.6px 0 var(--site-badge-tiktok-pink));
}
</style>
