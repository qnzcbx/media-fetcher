import { computed, onUnmounted, ref, watch, type Ref } from "vue";
import {
  AUTO_REPLAY_COOLDOWN_MS,
  createAutoReplayGate,
  getLocalDateKey,
  pickRandomArtworkId,
  resolveCreativeLogo,
  type CreativeLogoArtworkId,
  type CreativeLogoMode,
  type ResolvedCreativeLogo,
} from "../utils/creativeLogo";

export interface UseCreativeLogoHostOptions {
  readonly mode: Ref<CreativeLogoMode>;
  readonly fixedArtwork: Ref<CreativeLogoArtworkId>;
  readonly currentView: Ref<"home" | "downloads">;
  readonly isParsing: Ref<boolean>;
  readonly cooldownMs?: number;
}

export interface CreativeLogoHostController {
  readonly resolvedLogo: Ref<ResolvedCreativeLogo>;
  readonly quiet: Ref<boolean>;
  readonly windowSuspended: Ref<boolean>;
  readonly windowRestoreSeq: Ref<number>;
  readonly manualSwitchSeq: Ref<number>;
  readonly consumeHomeMountEntrance: () => boolean;
  readonly consumeWindowRestoreEntrance: () => boolean;
  readonly onWindowSuspended: () => void;
  readonly onWindowRestored: () => void;
  readonly onInputFocus: () => void;
  readonly onInputBlur: () => void;
  readonly onInputActivity: () => void;
  readonly refreshDailyBoundary: () => void;
  readonly setTestDateOverride: (date: Date | null) => void;
}

const TYPING_SETTLE_MS = 1800;

/**
 * MFetch 首页创意字标宿主调度器（由 App.vue 唯一创建）：
 * - 负责单次启动随机作品稳定性（应用运行期内固定，托盘恢复不重抽）
 * - 负责跨日边界安全刷新（仅在进入首页或恢复至首页且非安静状态时更新，绝不在输入/解析时突切）
 * - 负责跨页面往返与窗口恢复共享的 10 秒自动入场冷却门控
 * - 负责输入与解析期间的 Quiet 安静模式状态聚合
 */
export function useCreativeLogoHost(
  options: UseCreativeLogoHostOptions,
): CreativeLogoHostController {
  const sessionRandomArtwork = pickRandomArtworkId();
  const autoReplayGate = createAutoReplayGate(options.cooldownMs ?? AUTO_REPLAY_COOLDOWN_MS);

  let testDateOverride: Date | null = null;
  const nowDate = () => (testDateOverride ? new Date(testDateOverride.getTime()) : new Date());

  const activeDate = ref<Date>(nowDate());
  const windowSuspended = ref(false);
  const windowRestoreSeq = ref(0);
  const manualSwitchSeq = ref(0);

  const inputFocused = ref(false);
  const recentlyTyped = ref(false);
  let typingTimer: ReturnType<typeof setTimeout> | undefined;

  const clearTypingTimer = () => {
    if (typingTimer !== undefined) {
      clearTimeout(typingTimer);
      typingTimer = undefined;
    }
  };

  const quiet = computed(() => options.isParsing.value || inputFocused.value || recentlyTyped.value);

  const resolvedLogo = computed<ResolvedCreativeLogo>(() =>
    resolveCreativeLogo({
      mode: options.mode.value,
      fixedArtwork: options.fixedArtwork.value,
      sessionRandomArtwork,
      date: activeDate.value,
    }),
  );

  // 仅在安全边界刷新自然日（进入首页或从托盘/最小化恢复至首页且非安静模式），避免输入或观看时突切。
  const refreshDailyBoundary = () => {
    if (options.mode.value !== "daily") return;
    if (quiet.value) return;
    const latest = nowDate();
    if (getLocalDateKey(latest) !== getLocalDateKey(activeDate.value)) {
      activeDate.value = latest;
    }
  };

  // 从下载页切回首页时检查跨日更新
  watch(options.currentView, (next, prev) => {
    if (next === "home" && prev === "downloads") {
      refreshDailyBoundary();
    }
  });

  // 用户在设置中主动切换展示模式或固定作品时，绕过自动冷却立即生效并触发新作品入场
  watch([options.mode, options.fixedArtwork], () => {
    autoReplayGate.reset();
    manualSwitchSeq.value += 1;
    if (options.mode.value === "daily") {
      activeDate.value = nowDate();
    }
  });

  const consumeHomeMountEntrance = (): boolean => {
    if (quiet.value) return false;
    return autoReplayGate.tryConsume(Date.now());
  };

  const consumeWindowRestoreEntrance = (): boolean => {
    if (quiet.value) return false;
    return autoReplayGate.tryConsume(Date.now());
  };

  const onWindowSuspended = () => {
    windowSuspended.value = true;
  };

  const onWindowRestored = () => {
    windowSuspended.value = false;
    if (options.currentView.value !== "home") return;
    refreshDailyBoundary();
    windowRestoreSeq.value += 1;
  };

  const onInputFocus = () => {
    inputFocused.value = true;
  };

  const onInputBlur = () => {
    inputFocused.value = false;
    recentlyTyped.value = false;
    clearTypingTimer();
  };

  const onInputActivity = () => {
    recentlyTyped.value = true;
    clearTypingTimer();
    typingTimer = setTimeout(() => {
      recentlyTyped.value = false;
      typingTimer = undefined;
    }, TYPING_SETTLE_MS);
  };

  const setTestDateOverride = (date: Date | null) => {
    testDateOverride = date ? new Date(date.getTime()) : null;
  };

  onUnmounted(() => {
    clearTypingTimer();
  });

  return {
    resolvedLogo,
    quiet,
    windowSuspended,
    windowRestoreSeq,
    manualSwitchSeq,
    consumeHomeMountEntrance,
    consumeWindowRestoreEntrance,
    onWindowSuspended,
    onWindowRestored,
    onInputFocus,
    onInputBlur,
    onInputActivity,
    refreshDailyBoundary,
    setTestDateOverride,
  };
}
