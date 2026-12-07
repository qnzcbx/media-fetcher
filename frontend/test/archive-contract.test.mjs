import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createServer } from "vite";

const vite = await createServer({ root: "frontend", server: { middlewareMode: true, ws: false } });
try {
  const {
    isKnownArchiveFilename,
    isArchiveCard,
    archiveFormatLabel,
    formatEntrySize,
  } = await vite.ssrLoadModule("/src/utils/archive.ts");

  // 1. 常见压缩包及分卷命名识别
  for (const name of [
    "demo.zip",
    "pack.rar",
    "data.7z",
    "release.tar.gz",
    "release.tgz",
    "single.gz",
    "pack.tar.xz",
    "pack.tar.zst",
    "bundle.7z.001",
    "bundle.zip.002",
    "movie.part1.rar",
    "legacy.r00",
    "split.z01",
  ]) {
    assert.equal(isKnownArchiveFilename(name), true, `${name} 应识别为压缩包`);
  }

  // 2. 电子书 / 办公文档容器绝不误判为普通压缩包
  for (const doc of ["book.epub", "report.docx", "sheet.xlsx", "deck.pptx", "plain.pdf", "video.mp4"]) {
    assert.equal(isKnownArchiveFilename(doc), false, `${doc} 不应归类为压缩包`);
  }

  assert.equal(isArchiveCard({ kind: "file", finalPath: "C:\\Downloads\\素材.7z.001" }), true);
  assert.equal(isArchiveCard({ kind: "document", finalPath: "C:\\Downloads\\book.epub", format: "epub" }), false);
  assert.equal(isArchiveCard({ kind: "file", finalPath: "C:\\Downloads\\report.docx", format: "docx" }), false);
  assert.equal(archiveFormatLabel("7z", true), "7Z 分卷");
  assert.equal(formatEntrySize({ kind: "directory", size: 0 }), "文件夹");
  assert.equal(formatEntrySize({ kind: "file", size: -1 }), "未知大小");
  assert.equal(formatEntrySize({ kind: "file", size: 0 }), "0 B");

  // 3. 契约静态检查：默认关闭自动解压、复用 ResourcePickerFrame、临时中转收归设置、不持久化解压密码、无伪暂停按钮
  const filePickerSrc = readFileSync("frontend/src/components/media/FilePickerModal.vue", "utf8");
  assert.match(filePickerSrc, /const autoExtract = ref\(false\)/, "自动解压必须默认关闭");
  assert.match(filePickerSrc, /下载完成后自动解压/);
  assert.match(filePickerSrc, /<ResourcePickerFrame/, "FilePickerModal 必须直接复用 ResourcePickerFrame");
  assert.doesNotMatch(filePickerSrc, /useTempTransfer|自动临时中转/, "FilePickerModal 不再保留常驻临时中转勾选框");

  const engineSettingsSrc = readFileSync("frontend/src/components/settings/DownloadEngineSettings.vue", "utf8");
  assert.match(engineSettingsSrc, /网盘临时中转/, "设置页必须包含网盘临时中转开关");
  assert.match(engineSettingsSrc, /直链不可用时，临时转存至个人网盘，下载结束后清理本次副本。/, "网盘临时中转说明文案须与约定一致");

  const archiveComposableSrc = readFileSync("frontend/src/composables/useArchiveBrowser.ts", "utf8");
  assert.doesNotMatch(archiveComposableSrc, /(?:localStorage|sessionStorage)\./, "解压密码严禁持久化到本地存储");

  const archiveModalSrc = readFileSync("frontend/src/components/archive/ArchiveBrowserModal.vue", "utf8");
  assert.match(archiveModalSrc, /取消解压/);
  assert.doesNotMatch(archiveModalSrc, /暂停解压/, "不支持真实暂停时不提供伪暂停按钮");

  const menuSrc = readFileSync("frontend/src/components/download/DownloadActionMenu.vue", "utf8");
  for (const label of ["查看压缩包", "解压", "解压到指定目录", "使用外部程序打开", "打开所在文件夹", "重试清理临时副本", "重新输入提取码"]) {
    assert.ok(menuSrc.includes(label), `DownloadActionMenu 缺少菜单项: ${label}`);
  }

  console.log("archive-contract.test.mjs passed");
} finally {
  await vite.close();
}
