import type { ProgressInfo } from "../mygo";

// 下载阶段与状态文案统一映射，避免封面遮罩与详细列表出现不同描述。
const STAGE_LABELS: Record<string, string> = {
  video: "下载视频",
  audio: "下载音频",
  images: "下载图片",
  file: "下载文件",
  muxing: "合并中",
  remuxing: "封装中",
  transcoding: "转码中",
  processing: "处理文件中",
  archiving: "获取章节",
  publishing: "生成文件中",
  paused: "已暂停",
  pausing: "暂停中",
  queued: "等待下载",
  cancelling: "取消中",
};

// 这些阶段没有可靠的整体进度，不能虚构百分比。
export const isProcessingStage = (stage?: string) =>
  ["processing", "muxing", "remuxing", "transcoding", "publishing"].includes(stage ?? "");

export const stageLabel = (stage?: string) => STAGE_LABELS[stage ?? ""] ?? "下载中";

export const pauseReasonLabel = (reason?: string) => {
  switch (reason) {
    case "network":
      return "网络中断 · 可继续";
    case "rate_limit":
      return "来源限频 · 可继续";
    case "chapter_failed":
      return "部分章节未完成 · 可继续";
    case "partial_blocked":
      return "部分章节未完成";
    case "source_changed":
      return "书源规则已变化";
    case "disk":
      return "本地存储异常";
    default:
      return "已暂停";
  }
};

export const shortPauseLabel = (reason?: string) => {
  switch (reason) {
    case "network":
    case "rate_limit":
      return "等待恢复";
    case "chapter_failed":
    case "partial_blocked":
      return "部分未完成";
    case "source_changed":
      return "规则已变";
    case "disk":
      return "写入异常";
    default:
      return "已暂停";
  }
};

export const errorCodeLabel = (code?: string) => {
  switch (code) {
    case "network":
      return "网络连接异常，请检查网络后重试";
    case "rate_limit":
      return "来源请求过于频繁，请稍后重试";
    case "credential_expired":
      return "登录状态已失效，请重新登录";
    case "passcode_required":
      return "该分享需要提取码，请重新解析并输入提取码";
    case "passcode_invalid":
      return "提取码不正确，请检查后重试";
    case "transfer_required":
      return "该文件暂不支持直接分享下载，需要先转存到个人网盘后下载";
    case "cloud_capacity_exceeded":
      return "个人网盘剩余空间不足，无法转存下载";
    case "resource_expired":
      return "资源链接已失效，请重新解析";
    case "content_protected":
      return "该内容受平台保护，暂不支持直接归档";
    case "access_denied":
      return "来源暂不允许访问该内容";
    case "unsupported_media":
      return "暂不支持下载当前媒体类型";
    case "runtime_unsupported":
      return "此操作所需的外部运行组件尚未适配 Android";
    case "runtime_unavailable":
      return "所需运行组件不可用，请查看设置中的运行组件状态";
    case "output_failed":
      return "文件保存失败，请检查下载目录和磁盘空间";
    case "cancelled":
      return "操作已取消";
    case "invalid_url":
      return "无法识别该链接";
    default:
      return "下载失败，请稍后重试";
  }
};

// 将进度对象收敛为面向用户的简短中文摘要，绝不把原始 extractor 错误链直接露出到界面。
export const formatDownloadErrorSummary = (progress?: ProgressInfo): string => {
  if (!progress) return "下载失败，请稍后重试";
  const raw = (progress.message ?? "").replace(/^\[[a-z_]+\]\s*/i, "").trim();
  const looksRawTechnical =
    !raw ||
    /\bextractor:/i.test(raw) ||
    /https?:\/\//i.test(raw) ||
    /context (canceled|deadline exceeded)/i.test(raw);
  if (!looksRawTechnical) {
    return raw;
  }
  if (progress.archiveTotal > 0 && progress.archiveReady > 0) {
    return `部分章节未完成，已获取 ${progress.archiveReady} / ${progress.archiveTotal} 章`;
  }
  if (progress.errorCode) {
    return errorCodeLabel(progress.errorCode);
  }
  if (progress.pauseReason && progress.pauseReason !== "user") {
    return pauseReasonLabel(progress.pauseReason);
  }
  return "下载失败，请稍后重试";
};

export const canExportPartialProgress = (status?: string, progress?: ProgressInfo) =>
  status === "paused" && Boolean(progress?.canExportPartial) && (progress?.archiveReady ?? 0) > 0;

export const canResumeProgress = (status?: string, progress?: ProgressInfo) =>
  status === "paused" && progress?.pauseReason !== "partial_blocked" && progress?.canResume !== false;

export const hasTaskErrorDetails = (status?: string, taskProgress?: ProgressInfo, progress?: ProgressInfo) => {
  const p = taskProgress ?? progress;
  if (status === "failed") return true;
  if (status === "paused") {
    return Boolean(
      p?.archiveTotal ||
      p?.errorCode ||
      p?.errorDetail ||
      (p?.pauseReason && p.pauseReason !== "user"),
    );
  }
  return Boolean(p?.errorCode || p?.errorDetail);
};

// 活动任务不可加入移除选择。
export const isActiveStatus = (status?: string) =>
  ["queued", "running", "processing", "paused", "pausing", "cancelling"].includes(status ?? "");

export const formatMegabytes = (bytes: number) =>
  `${Math.floor((bytes / 1048576) * 10) / 10} MB`;

// 详细列表的进度副标题：处理阶段使用统一文案，其余展示真实字节进度。
export const progressText = (progress?: ProgressInfo) => {
  if (!progress || isProcessingStage(progress.stage)) return "";
  const total = progress.stage === "images" ? progress.total : progress.overallTotal;
  const downloaded = progress.stage === "images" ? progress.downloaded : progress.overallDownloaded;
  return total > 0 && downloaded < total ? Math.floor(downloaded / total * 100) + "%" : "";
};

export const formatRate = (bytes: number) =>
  bytes >= 1048576 ? (bytes / 1048576).toFixed(1) + " MiB/s" : Math.round(bytes / 1024) + " KiB/s";

export const taskTransferText = (progress?: ProgressInfo, chapters = false) => {
  if (!progress) return "";
  const { overallDownloaded, overallTotal, bytesPerSecond, completedItems, archiveReady, archiveTotal, archiveFailed } = progress;
  const parts: string[] = [];
  if (bytesPerSecond > 0) parts.push(formatRate(bytesPerSecond));
  if (archiveTotal > 0) {
    const base = chapters ? `已成功 ${archiveReady} / ${archiveTotal} 章` : `已收录 ${archiveReady} / ${archiveTotal} 篇`;
    parts.push(archiveFailed ? `${base} · 失败 ${archiveFailed}` : base);
  } else if (completedItems > 0) parts.push("已完成 " + completedItems + " 项");
  if (bytesPerSecond > 0 && overallTotal > overallDownloaded) {
    const seconds = Math.ceil((overallTotal - overallDownloaded) / bytesPerSecond);
    parts.push(seconds < 60 ? "约 " + seconds + " 秒" : "约 " + Math.ceil(seconds / 60) + " 分钟");
  }
  return parts.join(" · ");
};
