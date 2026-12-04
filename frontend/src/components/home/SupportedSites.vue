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
];
</script>

<template>
  <ul class="supported-sites" aria-label="支持的平台">
    <li v-for="site in sites" :key="site.id" class="supported-site" :data-site="site.id">
      <span class="site-symbol">
        <span class="site-badge">
          <BrandIcon :name="site.id" :size="site.id === 'bilibili' || site.id === 'youtube' || site.id === 'lofter' ? 23 : 19" />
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
  gap: 12px;
  margin: 16px 0 0;
  padding: 0;
  list-style: none;
}

.supported-site {
  display: flex;
  flex: 0 0 68px;
  flex-direction: column;
  align-items: center;
  gap: 7px;
  color: var(--text-assist);
  font-size: 12px;
}

.site-symbol {
  display: grid;
  width: 44px;
  height: 44px;
  place-items: center;
  border-radius: 12px;
  background: var(--site-icon-mat);
  transition: background-color 160ms ease;
}

.supported-site:hover .site-symbol {
  background: color-mix(in srgb, var(--site-icon-mat), var(--primary) 24%);
}

.site-badge {
  display: grid;
  width: 32px;
  height: 32px;
  place-items: center;
  border-radius: 8px;
  background: var(--site-badge-background);
  color: var(--site-icon-mark);
}

[data-site="bilibili"] { --site-badge-background: var(--site-badge-bilibili); }
[data-site="youtube"] { --site-badge-background: var(--site-badge-youtube); }
[data-site="twitter"] { --site-badge-background: var(--site-badge-x); }
[data-site="bluesky"] { --site-badge-background: var(--site-badge-bluesky); }
[data-site="instagram"] { --site-badge-background: var(--site-badge-instagram); }
[data-site="tiktok"] { --site-badge-background: var(--site-badge-tiktok); }
[data-site="lofter"] { --site-badge-background: var(--site-badge-lofter); }

[data-site="tiktok"] svg {
  filter: drop-shadow(-0.8px -0.6px 0 var(--site-badge-tiktok-cyan))
    drop-shadow(0.8px 0.6px 0 var(--site-badge-tiktok-pink));
}
</style>
