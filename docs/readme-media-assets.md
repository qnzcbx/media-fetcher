# README 演示素材说明与复现指南

本文档记录 MFetch 桌面端 README 展示截图与动效录屏的生成方式、演示数据覆盖范围及素材来源许可。

> **演示数据声明**：`docs/screenshots/` 中用于 README 展示的新版截图与动效均基于**真实未修改的 MFetch 前端构建产物（`frontend/dist`）**与**独立 Mock IPC 演示环境**在真实 Chromium 浏览器中渲染生成，不读取或修改用户真实下载历史，不包含任何真实账号、本地路径、私人分享链接、提取码或凭证。演示结果仅用于界面与交互展示，**不作为真实联网解析或下载成功的验收依据**。

## 生成脚本与独立演示环境

脚本位于 [`scripts/generate-readme-media/`](../scripts/generate-readme-media/)，不引入任何正式产品依赖，也不向正式前端或运行环境注入模拟数据：

- `scripts/generate-readme-media/assets_gen.py`：生成 8 幅统一配色风格的原创矢量封面（经浏览器栅格化为 PNG）及 1 段本地 FFmpeg 合成的 12 秒 720p H.264/AAC 可播放演示视频，全部写入系统临时目录并在脚本退出时自动清理。
- `scripts/generate-readme-media/generate_readme_media.py`：启动临时本地静态服务器托管 `frontend/dist`，通过 Playwright `add_init_script` 注入与 `frontend/src/mygo.ts` 接口一致的 `window.mygo` Mock IPC，以统一窗口尺寸（`1120×720`，`deviceScaleFactor=2`）采集全部静态截图与动效帧，并通过 FFmpeg 2-pass 调色板编码生成轻量化 GIF。

### 复现步骤

在仓库根目录执行：

```powershell
# 1. 构建当前正式前端产物
Set-Location frontend
pnpm run build
Set-Location ..

# 2. 在独立 Mock 环境中重新生成全部桌面端截图与动效
python scripts/generate-readme-media/generate_readme_media.py
```

前置要求：本机已安装 `pnpm`、Python Playwright（含 Chromium）及 `ffmpeg`。

### 后续 Android 版本复用说明

`scripts/generate-readme-media/assets_gen.py` 中的原创封面与合成音视频、`generate_readme_media.py` 中的 `build_mock_ipc_script()` 模拟数据集均与桌面窗口尺寸解耦。未来更新 Android 版本 README 时，可直接复用同一套 Mock 数据集与封面素材，仅新增移动端视口预设（如 `390×844`）与对应输出文件名即可。

## 演示记录覆盖范围

Mock 环境内置 9 条模拟下载记录（均使用虚构 `C:/DemoDownloads/...` 路径与占位链接），完整覆盖以下 8 类资源形态：

| 记录 ID | 类型覆盖 | 平台 | 演示标题 | 格式 |
| --- | --- | --- | --- | --- |
| `demo-video` | 视频 | Bilibili | 山海暮色 · 开放短片 4K 演示片段 | MP4（HEVC） |
| `demo-livephoto` | 实况照片 | 小红书 | 秋日银杏与晨光 · 实况摄影笔记 | JPG + 实况动态 |
| `demo-epub` | EPUB 电子书 | 起点中文网 | 陶庵梦忆（明·张岱 公版精校） | EPUB |
| `demo-archive` | ZIP 压缩包 | 夸克网盘 | 开放演示素材包 · 摄影与排印样本.zip | ZIP |
| `demo-audio` | 音频 | YouTube | 雨夜 Lo-Fi 钢琴即兴 · 原创音轨 | M4A（AAC） |
| `demo-article` | Markdown 图文归档 | X（Twitter） | 桌面端色彩系统与排印细节笔记 | Markdown |
| `demo-multiimage` | 图片及多图资源 | Pinterest | 北欧极简建筑光影图集（6P） | PNG（多图） |
| `demo-cloudfile` | 网盘普通文件 | 百度网盘 | 开源字体与界面排版规范手册.pdf | PDF |
| `demo-7z` | 7Z 压缩包 | 迅雷云盘 | Blender 开放场景工程归档.7z | 7Z |

此外，在「本地压缩包浏览与解压」及「网盘文件选择器」交互演示中同时展示多级目录结构、ZIP/RAR/7Z 归档与普通文件混合选区。

## 产出的展示素材清单

全部输出位于 `docs/screenshots/`：

| 文件 | 说明 | 规格 |
| --- | --- | --- |
| `home-light.png` | 首页浅色主题（完整创意字标、Liquid Glass 分类导航、4 张统一风格卡片） | `2240×1440` PNG |
| `home-dark.png` | 首页深色主题 | `2240×1440` PNG |
| `resource-picker-light.png` | 媒体资源选择器（画质、编码与音轨组合选择） | `2240×1440` PNG |
| `article-archive-picker-light.png` | 图文、实况照片与正文归档选择器 | `2240×1440` PNG |
| `cloud-file-picker-light.png` | 网盘分享目录浏览与文件选择器（含自动解压选项） | `2240×1440` PNG |
| `downloads-light.png` | 我的下载列表（覆盖多平台多类型模拟记录） | `2240×1440` PNG |
| `local-reader-light.png` | 本地电子书阅读器（目录侧栏 + 排印正文） | `2240×1440` PNG |
| `media-player-dark.png` | 应用内音视频播放器（深色模式） | `2240×1440` PNG |
| `archive-browser-light.png` | 本地压缩包浏览与解压弹窗 | `2240×1440` PNG |
| `liquid-tabs-motion.gif` | 首页 Liquid Glass 分类标签切换动效 | `560px` 宽 · 20fps GIF（约 425 KB） |
| `elastic-menu-motion.gif` | 卡片「更多」按钮单主体弹性变形展开与收回动效 | `560px` 宽 · 20fps GIF（约 609 KB） |

## 素材来源与许可记录

本次演示未引入任何需要第三方版权授权的外部图片、视频或商业字体：

| 素材类别 | 具体内容 | 来源 | 许可 / 权利状态 |
| --- | --- | --- | --- |
| 8 幅演示封面插画 | 山海暮色、秋日银杏、西湖水墨亭、松林黑胶唱片、编排色卡笔记、极简建筑拱廊、海岸灯塔、静物陶瓶 | 由本项目 `scripts/generate-readme-media/assets_gen.py` 内置原创 SVG 代码程序化绘制 | 本项目自制原创演示素材 |
| 演示播放视频 | 12 秒 `1280×720` H.264/AAC MP4（缓慢推镜画面 + 纯音正弦音频） | 由本机 `ffmpeg` 基于上述原创封面即时合成 | 本项目自制原创演示素材 |
| 本地阅读器示例正文 | 《陶庵梦忆·卷三 湖心亭看雪》节选（明·张岱，1597–1689） | 中国明代古典散文名篇 | 公有领域（Public Domain） |
| 平台品牌图标 | 首页及列表中展示的各平台图标 | 沿用仓库既有内置图标资源 | 遵循仓库 [`THIRD_PARTY_NOTICES.md`](../THIRD_PARTY_NOTICES.md) 与 [`licenses/README.md`](../licenses/README.md) |
