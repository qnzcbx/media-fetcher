import { readClipboardText, type NormalizedClipboardResult } from "./clipboard";
import { extractSingleSupportedURL } from "./url";

export type TrayPasteStatus =
  | "pasted"
  | "already-filled"
  | "kept-existing"
  | "unsupported"
  | "empty-or-error";

export interface TrayPasteResult {
  status: TrayPasteStatus;
  url: string;
  message: string;
}

export interface TrayPasteOptions {
  getInput: () => string;
  setInput: (value: string) => void;
  readClipboard?: () => Promise<NormalizedClipboardResult>;
  markHandledText?: (text: string) => void;
  wasRecentlyAutoFilled?: (currentInput: string) => boolean;
}

/**
 * 托盘菜单「粘贴链接」显式触发动作：
 * - 不修改自动识别剪贴板开关
 * - 输入框已有内容时绝不覆盖
 * - 仅提取单个受支持媒体链接并填入，绝不自动解析或自动下载
 */
export const pasteLinkFromTray = async (
  options: TrayPasteOptions,
): Promise<TrayPasteResult> => {
  const existing = options.getInput().trim();
  if (existing !== "") {
    if (options.wasRecentlyAutoFilled?.(existing)) {
      return {
        status: "already-filled",
        url: existing,
        message: "已粘贴剪贴板中的链接",
      };
    }
    return {
      status: "kept-existing",
      url: "",
      message: "输入框已有内容，未覆盖",
    };
  }

  const res = await (options.readClipboard ?? readClipboardText)();

  // 异步读取期间如果用户已经输入了内容，同样绝不覆盖。
  if (options.getInput().trim() !== "") {
    return {
      status: "kept-existing",
      url: "",
      message: "输入框已有内容，未覆盖",
    };
  }

  if (res.status !== "ok" || !res.text.trim()) {
    return {
      status: "empty-or-error",
      url: "",
      message: res.message || "剪贴板为空或无法读取",
    };
  }

  const candidate = extractSingleSupportedURL(res.text);
  options.markHandledText?.(res.text);
  if (!candidate) {
    return {
      status: "unsupported",
      url: "",
      message: "剪贴板中未找到单个受支持的媒体链接",
    };
  }

  options.setInput(candidate);
  return {
    status: "pasted",
    url: candidate,
    message: "已粘贴剪贴板中的链接",
  };
};
