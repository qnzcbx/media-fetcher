// MyGo 的普通 IPC 错误通过 Error.message 传递稳定错误码及显示文本。
export function decodeMediaError(error: unknown): { code?: string; message: string } {
  const raw = error instanceof Error ? error.message : String(error);
  const encoded = /^\[([a-z_]+)\] (.*)$/s.exec(raw);
  return { code: encoded?.[1], message: encoded?.[2] ?? raw };
}

export function parseErrorMessage(error: unknown): string {
  const { code, message } = decodeMediaError(error);
  if (
    code === "credential_expired" ||
    code === "resource_expired" ||
    code === "passcode_required" ||
    code === "passcode_invalid" ||
    code === "transfer_required" ||
    code === "cloud_capacity_exceeded" ||
    code === "rate_limit" ||
    code === "cancelled" ||
    code === "invalid_url" ||
    code === "output_failed"
  ) {
    return message;
  }
  if (message.includes("未找到 X 解析组件")) return "未找到 X 解析组件 yt-dlp，请检查应用工具目录。";
  if (/(?:^|: )X |此 X 帖子|所选 X 媒体/.test(message)) return message.split(": ").at(-1) ?? "X 解析失败";
  if (message.includes("未找到解析组件 yt-dlp")) return "未找到 YouTube 解析组件 yt-dlp，请按说明配置后重试。";
  if (message.includes("未找到兼容的 JavaScript 运行时") || message.includes("挑战求解失败")) return "未找到兼容的 JavaScript 运行时（QuickJS-NG / Node 22+ / Deno 2.3+）。";
  if (message.includes("解析超时")) return "解析超时，请检查网络连接后重试。";
  if (message.includes("百度网盘") || message.includes("夸克网盘")) {
    return message.replace(/^extractor:\s*[^：:]+[：:]\s*/i, "").trim() || "网盘资源访问失败，请重试。";
  }
  if (message.includes("人机校验") || message.includes("访问频率限制")) return "YouTube 触发访问频率限制或人机校验，请稍后重试。";
  if (message.includes("年龄限制")) return "该视频受年龄限制，当前暂不支持登录解析。";
  if (message.includes("私有视频")) return "该视频为私有视频，当前暂不支持下载。";
  if (message.includes("已删除")) return "该视频已删除或不可用。";
  if (message.includes("暂不支持直播流")) return "暂不支持直播流或待开播内容。";
  if (message.includes("暂不支持的流媒体协议")) return "当前视频仅提供暂不支持的流媒体协议。";
  if (message.includes("试看")) return "当前剧集仅提供试看资源。";
  if (message.includes("需要登录")) return "请先登录后重试。";
  if (message.includes("DRM")) return "暂不支持此 DRM 保护资源。";
  if (message.includes("不支持的媒体")) return "暂不支持当前媒体资源。";
  if (message.includes("地区")) return "当前资源受到地区访问限制。";
  if (message.includes("会员") || message.includes("-10403")) return "当前账号没有该资源的访问权限。";
  if (message.includes("不可播放")) return "当前视频不可播放。";
  if (code === "network") return "网络请求失败，请检查网络连接后重试。";
  if (code === "access_denied") return "站点拒绝访问该资源。";
  if (code === "unsupported_media") return "暂不支持当前媒体资源。";
  return "解析失败，请重试。";
}
