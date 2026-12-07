<script setup lang="ts">
import { LogOut } from "@lucide/vue";
import BrandIcon from "../icons/BrandIcon.vue";
import BaseModal from "../common/BaseModal.vue";
import { computed } from "vue";
import type { SafeAccount } from "../../mygo";

const props = defineProps<{
  accounts: SafeAccount[];
  credentialError: string;
  busy?: boolean;
}>();

const account = computed(
  () =>
    props.accounts.find((item) => item.siteId === "bilibili" && item.isActive) ??
    props.accounts.find((item) => item.siteId === "bilibili"),
);
const quarkAccount = computed(
  () =>
    props.accounts.find((item) => item.siteId === "quark" && item.isActive) ??
    props.accounts.find((item) => item.siteId === "quark"),
);
const baiduAccount = computed(
  () =>
    props.accounts.find((item) => item.siteId === "baidu" && item.isActive) ??
    props.accounts.find((item) => item.siteId === "baidu"),
);
const xunleiAccount = computed(
  () =>
    props.accounts.find((item) => item.siteId === "xunlei" && item.isActive) ??
    props.accounts.find((item) => item.siteId === "xunlei"),
);

defineEmits<{
  (e: "close"): void;
  (e: "logout", account: SafeAccount): void;
  (e: "loginBilibili"): void;
  (e: "loginQuark"): void;
  (e: "loginBaidu"): void;
  (e: "loginXunlei"): void;
}>();
</script>

<template>
  <BaseModal title="凭证管理" @close="$emit('close')">
    <p v-if="credentialError" class="cred-error" role="alert">{{ credentialError }}</p>
    <div class="auth-list">
      <div class="auth-card">
        <h4 class="auth-heading">
          <BrandIcon name="bilibili" :size="18" variant="color" />
          <span>Bilibili</span>
        </h4>
        <div v-if="account" class="auth-status active">
          <span>{{ account.name }} ({{ account.status === "active" ? "已登录" : "已过期" }})</span>
          <button
            class="logout-button"
            :disabled="busy"
            title="退出此账号"
            aria-label="退出此账号"
            @click="$emit('logout', account)"
          >
            <LogOut :size="18" />
          </button>
        </div>
        <div v-else class="auth-action">
          <button
            class="btn-primary auth-btn"
            @click="$emit('loginBilibili')"
          >
            登录 Bilibili
          </button>
        </div>
      </div>

      <div class="auth-card">
        <h4 class="auth-heading">
          <BrandIcon name="quark" :size="18" />
          <span>夸克网盘</span>
        </h4>
        <div v-if="quarkAccount" class="auth-status active">
          <span>{{ quarkAccount.name }} ({{ quarkAccount.status === "active" ? "已登录" : "已过期" }})</span>
          <button
            class="logout-button"
            :disabled="busy"
            title="退出此账号"
            aria-label="退出夸克网盘账号"
            @click="$emit('logout', quarkAccount)"
          >
            <LogOut :size="18" />
          </button>
        </div>
        <div v-else class="auth-action">
          <button
            class="btn-primary auth-btn"
            @click="$emit('loginQuark')"
          >
            扫码登录夸克网盘
          </button>
        </div>
      </div>

      <div class="auth-card">
        <h4 class="auth-heading">
          <BrandIcon name="baidu" :size="18" />
          <span>百度网盘</span>
        </h4>
        <div v-if="baiduAccount" class="auth-status active">
          <span>{{ baiduAccount.name }} ({{ baiduAccount.status === "active" ? "已登录" : "已过期" }})</span>
          <button
            class="logout-button"
            :disabled="busy"
            title="退出此账号"
            aria-label="退出百度网盘账号"
            @click="$emit('logout', baiduAccount)"
          >
            <LogOut :size="18" />
          </button>
        </div>
        <div v-else class="auth-action">
          <button
            class="btn-primary auth-btn"
            @click="$emit('loginBaidu')"
          >
            扫码登录百度网盘
          </button>
        </div>
      </div>

      <div class="auth-card">
        <h4 class="auth-heading">
          <BrandIcon name="xunlei" :size="18" />
          <span>迅雷云盘</span>
        </h4>
        <div v-if="xunleiAccount" class="auth-status active">
          <span>{{ xunleiAccount.name }} ({{ xunleiAccount.status === "active" ? "已登录" : "已过期" }})</span>
          <button
            class="logout-button"
            :disabled="busy"
            title="退出此账号"
            aria-label="退出迅雷云盘账号"
            @click="$emit('logout', xunleiAccount)"
          >
            <LogOut :size="18" />
          </button>
        </div>
        <div v-else class="auth-action">
          <button
            class="btn-primary auth-btn"
            @click="$emit('loginXunlei')"
          >
            扫码登录迅雷云盘
          </button>
        </div>
      </div>
    </div>
  </BaseModal>
</template>

<style scoped>
.cred-error {
  margin: 0 0 12px;
  font-size: 13px;
  color: var(--danger);
}
.auth-list {
  display: flex;
  flex-direction: column;
  gap: 12px;
  max-height: min(62vh, 460px);
  overflow-y: auto;
  padding-right: 2px;
}
.auth-card {
  text-align: left;
  background: var(--input-bg);
  padding: 14px 16px;
  border-radius: 8px;
}
.auth-heading {
  display: grid;
  grid-template-columns: 18px 1fr;
  align-items: center;
  gap: 8px;
  line-height: 20px;
  margin: 0 0 10px 0;
  font-size: 15px;
}
.auth-btn {
  width: 100%;
  justify-content: center;
}
.logout-button {
  border: none;
  background: transparent;
  color: var(--text-sub);
  padding: 6px;
  cursor: pointer;
  display: inline-flex;
  border-radius: 6px;
}
.logout-button:hover:not(:disabled) {
  color: var(--danger);
}
.logout-button:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}
.logout-button:focus-visible {
  outline: 2px solid var(--focus-ring);
}
.auth-status {
  font-size: 14px;
  color: var(--text-sub);
}
.auth-status.active {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  color: var(--selection-text);
  font-weight: 500;
}
</style>
