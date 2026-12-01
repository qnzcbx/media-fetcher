# `@mfetch/creative-logo` — Media Fetcher 动态品牌字标正式组件包

`packages/creative-logo` 是 **Media Fetcher（MFetch）** 首页九套动态品牌字标的正式单一源码目录，通过仓库根目录 `pnpm-workspace.yaml` 以 `@mfetch/creative-logo`（`workspace:*`）直接供 MFetch 主前端消费。

核心渲染、运动学与生命周期引擎保持 **100% 框架无关**（运行时零 Vue / React 依赖），同时自带独立 Vue 3 预览 Demo、单文件离线 HTML 导出及独立 `.tgz` 打包脚本，方便日常调试与未来拆分独立仓库。

## 作品清单（9 件）

1. **01 · `film-projector`（电影放映机 · V2-A 暖光精工）**：2.5D 铸造机身、拉丝五孔双卷盘（27:20 差速比）、多层光学镜头与羽化暖金光束显影（持续静息）。
2. **02 · `media-fishing`（媒体捕捞者）**：坐在字标上的小人抛竿入水并轮换捕捞音符 / 照片 / 视频 / 文件徽章（持续静息）。
3. **03 · `mechanical-logo`（机械字标）**：铆接铸铁工字横梁、竖直活塞缸字母 `I`、带齿黄铜字母 `C` 与四齿轮 + 同步带 + 双曲柄滑块传动系统（持续静息）。
4. **04 · `handwriting`（花体书写）**：基于 `Parisienne.ttf` 实测校准的 16 笔连续手写路径与复古黄铜钢笔尖（单次入场完笔停帧）。
5. **05 · `botanical-logo`（草木成字）**：双种子先后破土抽芽、变宽藤蔓、地面微弱生命接力波动与叶片花苞编织成字（单次入场完笔停帧）。
6. **06 · `split-flap`（机械翻页牌）**：香槟黄铜开放笼架 + 12 组独立翻页模块与真实 0°→180° 翻片物理投影（单次入场完笔停帧）。
7. **07 · `signal-capture`（声波捕获）**：自由多频声波经采样分流、逐点折叠形变锁定为三股交织线束字标（单次入场完笔停帧）。
8. **08 · `darkroom-print`（暗房显影）**：复古即时成像相机闪光拍摄并侧向吐出实体相纸，经 114 块不均匀化学显影与模糊收束显现完整字标（单次入场完笔停帧，显影后卸载模糊/遮罩滤镜）。
9. **09 · `origami-courier`（折纸信使）**：折纸飞机沿轨迹掠过并停驻，程序化斜接纸带四边形沿共享折痕依次展开成 `MEDIA FETCHER`（单次入场完笔停帧）。

## 目录结构

```text
packages/creative-logo/
├─ package.json              # @mfetch/creative-logo Workspace 配置与 exports
├─ LICENSE-OFL-1.1.txt       # Parisienne 字体 SIL OFL 1.1 授权全文
├─ tsconfig.json             # 严格 TypeScript 配置
├─ tsconfig.lib.json         # 核心库 .d.ts 类型声明输出配置
├─ vite.config.ts            # 独立 Demo Vite 构建配置
├─ vite.lib.config.ts        # 独立 ESM 库打包配置（零 Vue / Demo）
├─ index.html                # 独立 Demo 入口页
├─ assets/fonts/
│  └─ Parisienne.ttf         # 花体字标字体资源
├─ styles/
│  └─ fonts.css              # 可选字体样式导出（@mfetch/creative-logo/fonts.css）
├─ src/                      # 100% 框架无关核心源码与 7 件作品
│  ├─ index.ts               # 公开入口（直接供 Vite / TypeScript Workspace 消费）
│  ├─ core/                  # types / brand / anchors / geometry / lifecycle
│  └─ artworks/              # 7 个作品独立子目录
├─ demo/                     # 独立 Vue 3 交互调试 Demo（不进入主应用构建）
├─ scripts/
│  ├─ export-standalone.mjs  # 导出单文件离线 HTML（creative-logo-lab.html）
│  └─ pack-package.mjs       # 独立打包纯 ESM + .d.ts + 许可 .tgz（预留拆仓使用）
└─ tests/
   └─ core-and-lifecycle.test.ts
```

## 常用命令（在仓库根目录执行）

| 命令 | 说明 |
| --- | --- |
| `pnpm --filter @mfetch/creative-logo dev` | 启动独立 Demo 开发服务器（支持热更新） |
| `pnpm --filter @mfetch/creative-logo test` | 运行 Vitest 核心数学、运动学与生命周期单测 |
| `pnpm --filter @mfetch/creative-logo typecheck` | 执行严格 TypeScript 类型检查（Demo + 核心库） |
| `pnpm --filter @mfetch/creative-logo build` | 类型检查 + Demo 构建 + `.d.ts` 生成 + 离线 HTML 导出 |
| `pnpm --filter @mfetch/creative-logo export:html` | 仅导出单文件离线 `creative-logo-lab.html` |
| `pnpm --filter @mfetch/creative-logo pack:pkg` | 打包纯 ESM + 类型声明 + OFL 许可的独立 `.tgz`（输出至 `dist-pkg/`，便于未来拆分仓库） |

## MFetch 主应用消费方式

MFetch 根目录 `package.json` 通过 `"@mfetch/creative-logo": "workspace:*"` 直接引用本组件：

- **直接消费 TypeScript 源码**：`exports["."]` 指向 `./src/index.ts`，Vite 开发态修改 `packages/creative-logo/src/**` 自动触发热更新（HMR），`vue-tsc -b frontend` 与 `vite build frontend` 在全新 Git checkout 后无需预先编译子包即可直接通过。
- **字体资源去重**：MFetch 前端已在 `frontend/src/styles/fonts.css` 加载单份 `Parisienne.ttf`，主应用不重复引入 `@mfetch/creative-logo/fonts.css`。
