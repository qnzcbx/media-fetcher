import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(__dirname, "..");
const pkgDir = path.join(root, "dist-pkg");
const distDir = path.join(pkgDir, "dist");

const rootPkg = JSON.parse(fs.readFileSync(path.join(root, "package.json"), "utf8"));
const PKG_NAME = rootPkg.name || "@mfetch/creative-logo";
const PKG_VERSION = rootPkg.version || "0.1.0";
const TGZ_NAME = `mfetch-creative-logo-${PKG_VERSION}.tgz`;

const outArgIdx = process.argv.indexOf("--out");
const outDir =
  outArgIdx !== -1 && process.argv[outArgIdx + 1]
    ? path.resolve(process.cwd(), process.argv[outArgIdx + 1])
    : pkgDir;

const PKG_README = `# ${PKG_NAME}

框架无关的 Media Fetcher（MFetch）动态品牌字标正式组件包（v${PKG_VERSION}）。

## 包含作品（9 件）

1. \`film-projector\` — 电影放映机（V2-A 暖光精工，持续静息）
2. \`media-fishing\` — 媒体捕捞者（持续静息）
3. \`mechanical-logo\` — 机械字标（持续静息）
4. \`handwriting\` — 花体书写（单次入场完笔停帧）
5. \`botanical-logo\` — 草木成字（单次入场完笔停帧）
6. \`split-flap\` — 机械翻页牌（单次入场完笔停帧）
7. \`signal-capture\` — 声波捕获（单次入场完笔停帧）
8. \`darkroom-print\` — 暗房显影（单次入场完笔停帧）
9. \`origami-courier\` — 折纸信使（单次入场完笔停帧）

## 公开接口

\`\`\`ts
import {
  ARTWORK_CATALOG,
  ARTWORK_IDS,
  createArtworkById,
  getArtworkCatalog,
  getArtworkMeta,
  isValidArtworkId,
} from "${PKG_NAME}";

const instance = createArtworkById("film-projector");
instance.mount(containerElement, {
  theme: "light",
  width: 420,
  autoplay: true,
});
\`\`\`

## 字体说明

\`handwriting\` 作品使用 \`Parisienne\` 字体（SIL Open Font License 1.1，授权全文见 \`LICENSE-OFL-1.1.txt\`）。
如果宿主应用尚未加载 \`Parisienne\`，可按需引入 \`${PKG_NAME}/fonts.css\`；若宿主已加载（如 MFetch），无需重复引入。
`;

function runBin(cmd, args, cwd) {
  const isWin = process.platform === "win32";
  const bin = isWin && !cmd.endsWith(".cmd") && cmd !== "node" ? `${cmd}.cmd` : cmd;
  execFileSync(bin, args, { cwd, stdio: "inherit", shell: isWin });
}

// 1. 清理独立打包临时目录
fs.rmSync(pkgDir, { recursive: true, force: true });
fs.mkdirSync(distDir, { recursive: true });

// 2. 构建纯 ESM 产物（零 Vue / Demo）
runBin("pnpm", ["exec", "vite", "build", "--config", "vite.lib.config.ts"], root);

// 3. 生成严格 TypeScript 声明文件 (.d.ts)
runBin("pnpm", ["exec", "tsc", "-p", "tsconfig.lib.json", "--outDir", "dist-pkg/dist"], root);

// 4. 拷贝必要字体、样式表与授权文件
const fontOutDir = path.join(pkgDir, "assets", "fonts");
const styleOutDir = path.join(pkgDir, "styles");
fs.mkdirSync(fontOutDir, { recursive: true });
fs.mkdirSync(styleOutDir, { recursive: true });

fs.copyFileSync(
  path.join(root, "assets", "fonts", "Parisienne.ttf"),
  path.join(fontOutDir, "Parisienne.ttf"),
);
fs.copyFileSync(
  path.join(root, "styles", "fonts.css"),
  path.join(styleOutDir, "fonts.css"),
);
fs.copyFileSync(
  path.join(root, "LICENSE-OFL-1.1.txt"),
  path.join(pkgDir, "LICENSE-OFL-1.1.txt"),
);
fs.writeFileSync(path.join(pkgDir, "README.md"), PKG_README, "utf8");

const pkgJson = {
  name: PKG_NAME,
  version: PKG_VERSION,
  description: "Framework-agnostic animated SVG brand logo artworks for Media Fetcher (MFetch)",
  type: "module",
  sideEffects: false,
  main: "./dist/index.js",
  module: "./dist/index.js",
  types: "./dist/index.d.ts",
  exports: {
    ".": {
      types: "./dist/index.d.ts",
      import: "./dist/index.js",
    },
    "./fonts.css": "./styles/fonts.css",
    "./assets/fonts/Parisienne.ttf": "./assets/fonts/Parisienne.ttf",
  },
  files: [
    "dist",
    "styles",
    "assets",
    "LICENSE-OFL-1.1.txt",
    "README.md",
  ],
  license: "UNLICENSED",
};
fs.writeFileSync(path.join(pkgDir, "package.json"), `${JSON.stringify(pkgJson, null, 2)}\n`, "utf8");

// 5. 生成独立 tgz（默认输出至 packages/creative-logo/dist-pkg/，方便未来拆分仓库）
fs.mkdirSync(outDir, { recursive: true });
runBin("pnpm", ["pack", "--pack-destination", outDir], pkgDir);

const tgzPath = path.join(outDir, TGZ_NAME);
if (!fs.existsSync(tgzPath)) {
  throw new Error(`Expected tarball not found: ${tgzPath}`);
}

const stat = fs.statSync(tgzPath);
console.log(`\nPacked ${PKG_NAME}@${PKG_VERSION} -> ${tgzPath} (${(stat.size / 1024).toFixed(1)} KB)`);
