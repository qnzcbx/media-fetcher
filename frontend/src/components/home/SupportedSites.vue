<script setup lang="ts">
import type { BrandName } from "../../assets/brands";
import BrandIcon from "../icons/BrandIcon.vue";

const sites: { id: BrandName; label: string }[] = [
  { id: "bilibili", label: "Bilibili" },
  { id: "youtube", label: "YouTube" },
  { id: "twitter", label: "X" },
  { id: "bluesky", label: "Bluesky" },
  { id: "instagram", label: "Instagram" },
  { id: "tiktok", label: "TikTok" },
  { id: "lofter", label: "LOFTER" },
  { id: "fanqie", label: "番茄小说" },
  { id: "jjwxc", label: "晋江文学城" },
  { id: "qidian", label: "起点中文网" },
  { id: "qqreader", label: "QQ 阅读" },
];
</script>

<template>
  <ul class="supported-sites" aria-label="支持的平台">
    <li v-for="site in sites" :key="site.id" class="supported-site" :data-site="site.id">
      <span class="site-symbol">
        <span class="site-badge">
          <BrandIcon
            :name="site.id"
            :size="site.id === 'lofter' || site.id === 'fanqie' || site.id === 'jjwxc' || site.id === 'qidian' || site.id === 'qqreader' ? 20 : 17"
          />
        </span>
      </span>
      <span>{{ site.label }}</span>
    </li>
  </ul>
</template>

<style scoped>
.supported-sites {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: 10px 8px;
  margin: 12px 0 0;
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
}

[data-site="bilibili"] {
  --site-badge-background: var(--site-badge-bilibili);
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
[data-site="tiktok"] {
  --site-badge-background: var(--site-badge-tiktok);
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

[data-site="tiktok"] svg {
  filter: drop-shadow(-0.8px -0.6px 0 var(--site-badge-tiktok-cyan))
    drop-shadow(0.8px 0.6px 0 var(--site-badge-tiktok-pink));
}
</style>
