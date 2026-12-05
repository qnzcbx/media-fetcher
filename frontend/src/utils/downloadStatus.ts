import type { ProgressInfo } from "../mygo";

// 下载阶段与状态文案统一映射，避免封面遮罩与详细列表出现不同描述。
const STAGE_LABELS: Record<string, string> = {
  video: "下载视频",
  audio: "下载音频",
  images: "下载图片",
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
      return "网络中断 · 等待恢复";
    case "rate_limit":
      return "来源限频 · 等待恢复";
    case "chapter_failed":
      return "部分章节失败 · 等待恢复";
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
      return "部分失败";
    case "source_changed":
      return "规则已变";
    case "disk":
      return "写入异常";
    default:
      return "已暂停";
  }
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
