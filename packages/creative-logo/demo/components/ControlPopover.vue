<script setup lang="ts">
const SIZES = [280, 420, 600, 760] as const;

defineProps<{
  open: boolean;
  playing: boolean;
  speed: number;
  size: number;
  brandName: string;
  loop: boolean;
  policyLabel: string;
  debug: boolean;
  quiet: boolean;
  reducedMotion: boolean;
}>();

const emit = defineEmits<{
  togglePlay: [];
  replay: [];
  interact: [];
  "update:speed": [value: number];
  "update:size": [value: number];
  "update:brandName": [value: string];
  "update:loop": [value: boolean];
  "update:debug": [value: boolean];
  "update:quiet": [value: boolean];
  "update:reducedMotion": [value: boolean];
}>();

function formatSpeed(val: number): string {
  return `${val.toFixed(2).replace(/\.00$/, "")}×`;
}
</script>

<template>
  <aside
    v-show="open"
    id="control-popover"
    class="control-popover"
    aria-label="动画与调试控制面板"
    @click.stop
  >
    <div class="ctrl-header">
      <span>动画控制</span>
      <span style="font-family: Consolas, monospace; font-size: 11px">600 × 200</span>
    </div>

    <div class="ctrl-btn-row">
      <button id="ctrl-play-pause" type="button" class="ctrl-btn" @click="emit('togglePlay')">
        {{ playing ? "暂停" : "播放" }}
      </button>
      <button id="ctrl-replay" type="button" class="ctrl-btn" @click="emit('replay')">重播</button>
      <button id="ctrl-interact" type="button" class="ctrl-btn" @click="emit('interact')">触发交互</button>
    </div>

    <div class="ctrl-field">
      <div class="ctrl-field-top">
        <label for="ctrl-speed">动画速度</label>
        <strong id="ctrl-speed-val">{{ formatSpeed(speed) }}</strong>
      </div>
      <input
        id="ctrl-speed"
        class="ctrl-range"
        type="range"
        min="0.25"
        max="2"
        step="0.25"
        :value="speed"
        @input="emit('update:speed', Number(($event.target as HTMLInputElement).value))"
      />
    </div>

    <div class="ctrl-field">
      <div class="ctrl-field-top"><span>展示尺寸</span></div>
      <div class="ctrl-segments" role="group" aria-label="展示尺寸">
        <button
          v-for="item in SIZES"
          :key="item"
          type="button"
          class="ctrl-seg"
          :data-size="item"
          :aria-pressed="size === item"
          @click="emit('update:size', item)"
        >
          {{ item }}
        </button>
      </div>
    </div>

    <div class="ctrl-field">
      <div class="ctrl-field-top">
        <label for="ctrl-brand-name">品牌字标（可替换验证）</label>
      </div>
      <input
        id="ctrl-brand-name"
        class="ctrl-text-input"
        type="text"
        maxlength="24"
        :value="brandName"
        @input="emit('update:brandName', ($event.target as HTMLInputElement).value)"
      />
    </div>

    <div class="ctrl-toggles">
      <label class="ctrl-toggle-row" :title="`当前默认策略：${policyLabel}`">
        <span>循环测试（实验）</span>
        <input
          id="ctrl-loop"
          type="checkbox"
          :checked="loop"
          @change="emit('update:loop', ($event.target as HTMLInputElement).checked)"
        />
      </label>
      <label class="ctrl-toggle-row">
        <span>调试辅助线</span>
        <input
          id="ctrl-debug"
          type="checkbox"
          :checked="debug"
          @change="emit('update:debug', ($event.target as HTMLInputElement).checked)"
        />
      </label>
      <label class="ctrl-toggle-row">
        <span>安静模式（输入/解析态）</span>
        <input
          id="ctrl-quiet"
          type="checkbox"
          :checked="quiet"
          @change="emit('update:quiet', ($event.target as HTMLInputElement).checked)"
        />
      </label>
      <label class="ctrl-toggle-row">
        <span>减弱动态（Reduced Motion）</span>
        <input
          id="ctrl-reduced"
          type="checkbox"
          :checked="reducedMotion"
          @change="emit('update:reducedMotion', ($event.target as HTMLInputElement).checked)"
        />
      </label>
    </div>
  </aside>
</template>
