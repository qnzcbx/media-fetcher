<script setup lang="ts">
defineProps<{
  embedded?: boolean;
}>();
</script>

<template>
  <div class="hero" :class="{ 'hero--embedded': embedded }">
    <h1>Media Fetcher</h1>
  </div>
</template>

<style scoped>
.hero {
  text-align: center;
  margin-bottom: 26px;
}

.hero--embedded {
  margin-bottom: 0;
  width: 100%;
  height: 100%;
  display: flex;
  align-items: center;
  justify-content: center;
}

.hero h1 {
  font-size: 64px;
  font-family: 'Parisienne', "Georgia", "Times New Roman", cursive;
  margin: 0 0 12px 0;
  font-weight: normal;
  color: var(--text-main);
  line-height: 1.18;
}

.hero--embedded h1 {
  margin: 0;
  font-size: clamp(46px, 6.8vw, 64px);
}
</style>
