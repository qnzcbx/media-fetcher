<script setup lang="ts">
import { onMounted, ref } from "vue";
import { DesktopService, type DownloadSettings } from "../../mygo";

const draft = ref<DownloadSettings>();
const speedMiB = ref(0);
const busy = ref(false);
const message = ref("");
const failed = ref(false);

onMounted(async () => {
  try {
    draft.value = await DesktopService.getDownloadSettings();
    speedMiB.value = draft.value.speedLimit / 1048576;
  } catch {
    failed.value = true;
    message.value = "无法读取下载引擎设置";
  }
});

async function save() {
  if (busy.value || !draft.value) return;
  busy.value = true;
  try {
    await DesktopService.setDownloadSettings({
      ...draft.value,
      speedLimit: Math.round(speedMiB.value * 1048576),
    });
    failed.value = false;
    message.value = "已保存";
  } catch {
    failed.value = true;
    message.value = "无法保存下载引擎设置";
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <form v-if="draft" class="engine-controls" @submit.prevent="save" @input="message = ''">
    <label>
      <span>同时下载任务数</span>
      <input v-model.number="draft.parallelTasks" type="number" min="1" max="4" step="1" required />
    </label>
    <label>
      <span>单文件连接数上限</span>
      <input v-model.number="draft.connections" type="number" min="1" max="4" step="1" required />
    </label>
    <label>
      <span>全局限速 <small>MiB/s，0 为不限速</small></span>
      <input v-model.number="speedMiB" type="number" min="0" max="1024" step="any" required />
    </label>
    <label>
      <span>自适应连接</span>
      <input v-model="draft.adaptive" type="checkbox" />
    </label>
    <label>
      <span>重启后自动继续队列</span>
      <input v-model="draft.autoResume" type="checkbox" />
    </label>
    <label class="setting-row-with-desc">
      <span class="setting-label-group">
        <span>网盘临时中转</span>
        <small>直链不可用时，临时转存至个人网盘，下载结束后清理本次副本。</small>
      </span>
      <input v-model="draft.cloudTempTransfer" type="checkbox" />
    </label>
    <label title="仅对用户显式配置的公网 HTTPS 本地书源生效，仍拒绝本地与私网地址">
      <span>本地书源兼容 TUN 网卡 <small>Fake IP</small></span>
      <input v-model="draft.allowBookSourceTun" type="checkbox" />
    </label>
    <div class="engine-actions">
      <button type="submit" :disabled="busy">保存设置</button>
      <span v-if="message" :role="failed ? 'alert' : 'status'">{{ message }}</span>
    </div>
  </form>
  <p v-else-if="message" role="alert">{{ message }}</p>
</template>

<style scoped>
.engine-controls { display: grid; gap: 10px; font-size: 13px; }
.engine-controls label, .engine-actions { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
.engine-controls .setting-row-with-desc { align-items: flex-start; }
.engine-controls .setting-label-group { display: flex; flex-direction: column; gap: 2px; min-width: 0; }
.engine-controls .setting-label-group small { line-height: 1.4; }
.engine-controls .setting-row-with-desc input { margin-top: 2px; flex-shrink: 0; }
.engine-controls input { accent-color: var(--primary); }
.engine-controls input[type="number"] {
  width: 76px;
  padding: 5px 6px;
  border: 1px solid var(--border);
  border-radius: 6px;
  color: var(--text-main);
  background: var(--input-bg);
}
.engine-controls small, .engine-actions span { color: var(--text-sub); }
.engine-actions { justify-content: flex-end; margin-top: 2px; }
.engine-actions button {
  padding: 6px 12px;
  border: 1px solid var(--border);
  border-radius: 7px;
  background: var(--input-bg);
  color: var(--text-main);
  cursor: pointer;
}
.engine-actions button:hover { background: var(--hover-bg); }
</style>
