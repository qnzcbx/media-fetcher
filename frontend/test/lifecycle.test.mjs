import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { createServer } from "vite";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(__dirname, "..");

const vite = await createServer({ root: "frontend", server: { middlewareMode: true, ws: false } });
try {
  const { pasteLinkFromTray } = await vite.ssrLoadModule("/src/utils/lifecycle.ts");

  // 1. 托盘「粘贴链接」：输入框已有内容时绝不覆盖，不读取剪贴板
  let readCalls = 0;
  let input = "https://existing-input.example/video";
  let handled = "";
  const kept = await pasteLinkFromTray({
    getInput: () => input,
    setInput: (val) => {
      input = val;
    },
    readClipboard: async () => {
      readCalls++;
      return { status: "ok", text: "https://youtu.be/jNQXAC9IVRw", message: "" };
    },
    markHandledText: (text) => {
      handled = text;
    },
  });
  assert.equal(kept.status, "kept-existing");
  assert.equal(input, "https://existing-input.example/video");
  assert.equal(readCalls, 0);

  // 2. 输入框为空时：提取单个受支持链接并清洗，记录指纹防止重复自动填入，不触发自动解析或下载
  input = "";
  const pasted = await pasteLinkFromTray({
    getInput: () => input,
    setInput: (val) => {
      input = val;
    },
    readClipboard: async () => {
      readCalls++;
      return {
        status: "ok",
        text: "推荐给你 https://youtu.be/jNQXAC9IVRw?si=track123 超好看",
        message: "",
      };
    },
    markHandledText: (text) => {
      handled = text;
    },
  });
  assert.equal(pasted.status, "pasted");
  assert.equal(pasted.url, "https://youtu.be/jNQXAC9IVRw");
  assert.equal(input, "https://youtu.be/jNQXAC9IVRw");
  assert.equal(readCalls, 1);
  assert.ok(handled.includes("youtu.be"));

  // 3. 刚被自动识别填入的同一链接，点击托盘「粘贴链接」不报误导性冲突提示
  const alreadyFilled = await pasteLinkFromTray({
    getInput: () => input,
    setInput: (val) => {
      input = val;
    },
    wasRecentlyAutoFilled: (cur) => cur === "https://youtu.be/jNQXAC9IVRw",
  });
  assert.equal(alreadyFilled.status, "already-filled");
  assert.equal(alreadyFilled.url, "https://youtu.be/jNQXAC9IVRw");

  // 4. 多链接、不支持域名、非文本/空剪贴板均安全忽略不覆盖输入框
  input = "";
  const multi = await pasteLinkFromTray({
    getInput: () => input,
    setInput: (val) => {
      input = val;
    },
    readClipboard: async () => ({
      status: "ok",
      text: "https://youtu.be/jNQXAC9IVRw https://www.bilibili.com/video/BV1xx411c7mD",
      message: "",
    }),
  });
  assert.equal(multi.status, "unsupported");
  assert.equal(input, "");

  const nonText = await pasteLinkFromTray({
    getInput: () => input,
    setInput: (val) => {
      input = val;
    },
    readClipboard: async () => ({
      status: "non-text",
      text: "",
      message: "剪贴板当前不是文本内容",
    }),
  });
  assert.equal(nonText.status, "empty-or-error");
  assert.equal(nonText.message, "剪贴板当前不是文本内容");
  assert.equal(input, "");

  // 5. 源码与组件契约验证：常规设置、关闭确认、生命周期装配和通知定位
  const settingsSrc = readFileSync(path.join(root, "src/components/settings/SettingsDrawer.vue"), "utf8");
  assert.match(settingsSrc, /<h3>常规<\/h3>/);
  assert.match(settingsSrc, /关闭主窗口时/);
  assert.match(settingsSrc, /隐藏至托盘/);
  assert.match(settingsSrc, /退出应用/);
  assert.match(settingsSrc, /每次询问/);
  assert.match(settingsSrc, /自动识别剪贴板链接/);
  assert.match(settingsSrc, /下载完成通知/);
  assert.doesNotMatch(settingsSrc, /开机自启/, "Stage 03.7C.2.2 must not add launch-at-startup UI");

  const modalSrc = readFileSync(path.join(root, "src/components/common/LifecycleModal.vue"), "utf8");
  assert.match(modalSrc, /关闭主窗口/);
  assert.match(modalSrc, /记住我的选择/);
  assert.match(modalSrc, /仍有下载任务进行中/);
  assert.match(modalSrc, /确认退出/);

  const appSrc = readFileSync(path.join(root, "src/App.vue"), "utf8");
  assert.match(appSrc, /useAppLifecycle\(\{/);
  assert.match(appSrc, /markWindowHidden/);
  const lifecycleSrc = readFileSync(path.join(root, "src/composables/useAppLifecycle.ts"), "utf8");
  assert.equal([...lifecycleSrc.matchAll(/events\.lifecycle\.on\(/g)].length, 1);
  assert.match(lifecycleSrc, /onUnmounted\(.*offLifecycle\?\.\(\)/);
  assert.match(lifecycleSrc, /syncLifecyclePreferences/);
  assert.match(lifecycleSrc, /setViewContext/);
  assert.match(lifecycleSrc, /confirmForceQuit/);

  const downloadsSrc = readFileSync(path.join(root, "src/views/DownloadsView.vue"), "utf8");
  assert.match(downloadsSrc, /highlightRecordId/);
  assert.match(downloadsSrc, /scrollIntoView/);

  console.log("系统托盘与桌面生命周期前端契约测试通过");
} finally {
  await vite.close();
}
