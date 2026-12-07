import { ref, onUnmounted } from "vue";
import {
  getAccounts,
  logoutAccount,
  generateBiliQRCode,
  pollBiliQRCode,
  generateQuarkQRCode,
  pollQuarkQRCode,
  generateBaiduQRCode,
  pollBaiduQRCode,
  generateXunleiQRCode,
  pollXunleiQRCode,
} from "../api/credential";
import type { MediaInfoResponse, SafeAccount } from "../mygo";
import { extractSupportedURL, getSiteIdFromURL } from "../utils/url";

export const isValidAccount = (account: SafeAccount) => account.status === "active";
export const findActiveAccount = (accounts: SafeAccount[], siteId: string) =>
  accounts.find((account) => account.siteId === siteId && account.isActive && isValidAccount(account));

export function createCredentialState(query: typeof getAccounts, remove = logoutAccount) {
  const accounts = ref<SafeAccount[]>([]);
  const isInitialized = ref(false);
  const credentialError = ref("");
  let pending: Promise<boolean> | undefined;

  const fetchAccounts = () => pending ??= Promise.resolve().then(query).then((result) => {
    accounts.value = result ?? [];
    isInitialized.value = true;
    credentialError.value = "";
    return true;
  }).catch(() => {
    isInitialized.value = false;
    credentialError.value = "无法读取凭证，请重试。";
    return false;
  }).finally(() => { pending = undefined; });

  const logout = async (account: SafeAccount) => {
    if (pending) await pending;
    try {
      await remove(account.siteId, account.accountId);
    } catch (error) {
      // 删除失败也可能已撤销内存会话，刷新后仍明确返回失败。
      await fetchAccounts();
      throw error;
    }
    accounts.value = accounts.value.filter((item) => item.siteId !== account.siteId || item.accountId !== account.accountId);
    const refreshed = await fetchAccounts();
    if (!refreshed) throw new Error("本地凭证已退出，但账号列表刷新失败，请重新打开凭证管理。");
  };

  const ensureInitialized = () => pending ?? (isInitialized.value ? Promise.resolve(true) : fetchAccounts());
  const getActiveAccountId = (siteId: string) =>
    isInitialized.value ? findActiveAccount(accounts.value, siteId)?.accountId ?? "" : "";

  return { logout, accounts, isInitialized, credentialError, fetchAccounts, ensureInitialized, getActiveAccountId };
}

export function resolveParseTarget(input: string, getAccountId: (site: string) => string) {
  const url = extractSupportedURL(input);
  const siteId = getSiteIdFromURL(url);
  return { url, siteId, accountId: siteId ? getAccountId(siteId) : "" };
}

export const canUnlock = (media: MediaInfoResponse | null, initialized: boolean, accountId: string) =>
  media?.siteId === "bilibili" && media.isAnonymous && initialized && !accountId;

const credentials = createCredentialState(getAccounts);

export const useCredentials = () => {
  const showAuthManage = ref(false);
  const showBiliQRModal = ref(false);
  const qrTitle = ref("登录 Bilibili");
  const qrUrl = ref("");
  const qrImageDataUrl = ref("");
  const qrStatus = ref("");
  let pollTimer: ReturnType<typeof setTimeout> | undefined;
  let session = 0;

  const stopPolling = () => {
    session++;
    clearTimeout(pollTimer);
  };
  const closeQRModal = () => {
    stopPolling();
    showBiliQRModal.value = false;
  };

  const startQRLogin = async (
    config: {
      siteId: string;
      title: string;
      scanPrompt: string;
      missingAccountError: string;
      pollIntervalMs?: number;
      generate: () => Promise<{ qrcodeKey: string; url: string; imageDataUrl?: string }>;
      poll: (key: string) => Promise<{ state: string; message: string }>;
    },
    onSuccess?: (accountId: string, isCurrent: () => boolean) => Promise<void>,
  ) => {
    stopPolling();
    const id = session;
    const isCurrent = () => id === session;
    showAuthManage.value = false;
    qrTitle.value = config.title;
    showBiliQRModal.value = true;
    qrStatus.value = "申请二维码中...";
    qrUrl.value = "";
    qrImageDataUrl.value = "";

    const poll = async (key: string) => {
      try {
        const res = await config.poll(key);
        if (!isCurrent()) return;
        qrStatus.value = res.message;
        if (res.state === "confirmed") {
          // 先等旧查询结束，再读取扫码成功后的凭证。
          await credentials.ensureInitialized();
          if (!isCurrent()) return;
          const refreshed = await credentials.fetchAccounts();
          if (!isCurrent()) return;
          const accountId = credentials.getActiveAccountId(config.siteId);
          if (!refreshed || !accountId) {
            qrStatus.value = credentials.credentialError.value || config.missingAccountError;
            stopPolling();
            return;
          }
          await onSuccess?.(accountId, isCurrent);
          if (isCurrent()) closeQRModal();
        } else if (res.state === "expired" || res.state === "failed" || res.state === "cancelled") {
          stopPolling();
        } else {
          pollTimer = setTimeout(() => void poll(key), config.pollIntervalMs ?? 3000);
        }
      } catch {
        if (!isCurrent()) return;
        qrStatus.value = "扫码状态查询失败，请重新登录。";
        stopPolling();
      }
    };

    try {
      const res = await config.generate();
      if (!isCurrent()) return;
      qrUrl.value = res.url;
      qrImageDataUrl.value = res.imageDataUrl ?? "";
      qrStatus.value = config.scanPrompt;
      void poll(res.qrcodeKey);
    } catch {
      if (!isCurrent()) return;
      qrStatus.value = "二维码申请失败，请重试。";
      stopPolling();
    }
  };

  const loginBilibili = (onSuccess?: (accountId: string, isCurrent: () => boolean) => Promise<void>) =>
    startQRLogin(
      {
        siteId: "bilibili",
        title: "登录 Bilibili",
        scanPrompt: "请使用手机 Bilibili App 扫描二维码",
        missingAccountError: "未找到有效的 Bilibili 活动账号",
        generate: generateBiliQRCode,
        poll: pollBiliQRCode,
      },
      onSuccess,
    );

  const loginQuark = (onSuccess?: (accountId: string, isCurrent: () => boolean) => Promise<void>) =>
    startQRLogin(
      {
        siteId: "quark",
        title: "登录夸克网盘",
        scanPrompt: "请使用手机夸克 App 扫描二维码",
        missingAccountError: "未找到有效的夸克网盘活动账号",
        generate: generateQuarkQRCode,
        poll: pollQuarkQRCode,
      },
      onSuccess,
    );

  const loginBaidu = (onSuccess?: (accountId: string, isCurrent: () => boolean) => Promise<void>) =>
    startQRLogin(
      {
        siteId: "baidu",
        title: "登录百度网盘",
        scanPrompt: "请使用手机百度网盘 / 百度 App 扫描二维码",
        missingAccountError: "未找到有效的百度网盘活动账号",
        pollIntervalMs: 2000,
        generate: generateBaiduQRCode,
        poll: pollBaiduQRCode,
      },
      onSuccess,
    );

  const loginXunlei = (onSuccess?: (accountId: string, isCurrent: () => boolean) => Promise<void>) =>
    startQRLogin(
      {
        siteId: "xunlei",
        title: "登录迅雷云盘",
        scanPrompt: "请使用手机迅雷 App 扫描二维码确认登录",
        missingAccountError: "未找到有效的迅雷云盘活动账号",
        pollIntervalMs: 2000,
        generate: generateXunleiQRCode,
        poll: pollXunleiQRCode,
      },
      onSuccess,
    );

  void credentials.ensureInitialized();
  onUnmounted(stopPolling);

  return {
    ...credentials,
    showAuthManage,
    showBiliQRModal,
    qrTitle,
    qrUrl,
    qrImageDataUrl,
    qrStatus,
    loginBilibili,
    loginQuark,
    loginBaidu,
    loginXunlei,
    closeQRModal,
  };
};
