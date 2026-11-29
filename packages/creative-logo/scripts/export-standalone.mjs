/**
 * 从 TypeScript + Vue 3 工程导出完全自包含的单文件 creative-logo-lab.html：
 * 使用 Vite JS API 以 IIFE 格式编译应用，并将 CSS 与 Parisienne.ttf Base64 内联，
 * 确保双击 file:// 直接离线预览无 CORS 或外链资源问题。
 */
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { build } from "vite";
import vue from "@vitejs/plugin-vue";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const rootDir = path.resolve(__dirname, "..");
const outDir = path.join(rootDir, ".standalone-tmp");

try {
  await build({
    root: rootDir,
    configFile: false,
    logLevel: "silent",
    plugins: [vue()],
    define: {
      "process.env.NODE_ENV": JSON.stringify("production"),
    },
    build: {
      outDir,
      emptyOutDir: true,
      assetsInlineLimit: 512 * 1024, // 内联 Parisienne.ttf (57KB) 为 Base64 Data URI
      cssCodeSplit: false,
      lib: {
        entry: path.join(rootDir, "demo", "main.ts"),
        name: "CreativeLogoLabApp",
        formats: ["iife"],
        fileName: () => "app.iife.js",
      },
      rollupOptions: {
        output: {
          inlineDynamicImports: true,
        },
      },
    },
  });

  const jsFile = path.join(outDir, "app.iife.js");
  const cssFiles = fs.readdirSync(outDir).filter((f) => f.endsWith(".css"));
  const jsCode = fs.readFileSync(jsFile, "utf8");
  let cssCode = cssFiles.map((f) => fs.readFileSync(path.join(outDir, f), "utf8")).join("\n");

  // 确保字体始终以内联 Data URI 形式存在（兜底任何路径形式）
  const fontB64 = fs
    .readFileSync(path.join(rootDir, "assets", "fonts", "Parisienne.ttf"))
    .toString("base64");
  if (!cssCode.includes("data:font/ttf;base64,") && !cssCode.includes("data:application/octet-stream;base64,")) {
    cssCode = `@font-face{font-family:"Parisienne";src:url("data:font/ttf;base64,${fontB64}") format("truetype");font-weight:normal;font-style:normal;font-display:swap;}\n${cssCode}`;
  }

  // 安全转义 </script> 防止 HTML 提前截断
  const safeJs = jsCode.replace(/<\/script/gi, "<\\/script");

  const html = `<!doctype html>
<html lang="zh-CN" data-theme="light">
<head>
  <meta charset="UTF-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1.0" />
  <title>Media Fetcher — Creative Logo Lab (Standalone)</title>
  <style>${cssCode}</style>
</head>
<body>
  <div id="app"></div>
  <script>${safeJs}</script>
</body>
</html>
`;

  const outHtml = path.join(rootDir, "creative-logo-lab.html");
  fs.writeFileSync(outHtml, html, "utf8");
  console.log(
    `Exported standalone HTML: ${outHtml} (${(Buffer.byteLength(html) / 1024).toFixed(1)} KB)`,
  );
} finally {
  fs.rmSync(outDir, { recursive: true, force: true });
}
