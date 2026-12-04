# Media Fetcher

Media Fetcher 是一款基于 **Go Core + MyGo (v0.10.0) + Vue 3** 构建的本地桌面媒体解析与下载工具。桌面端与 CLI 共用同一套站点解析、凭证隔离、HTTP 分块下载与 FFmpeg 无损封装核心，无需独立 HTTP 服务进程。

> **平台状态说明**：当前项目仅在 **Windows (amd64)** 上完成了完整的桌面端实机验收与打包构建。底层框架 MyGo v0.10.0 支持 macOS、Linux、Android 与 iOS，但**本项目尚未完成这些平台的适配与验证**。

---

## 应用截图

> 以下截图均来自当前版本界面：资源选择与下载管理为真实打包 Windows 桌面程序实测画面（测试样片采用 Blender Foundation 官方开源 CC 媒体），首页与解析遮罩展示了暗色主题下的交互状态。

| 首页与快捷下载菜单（Dark） | 首页慢速解析等待遮罩（Dark） |
| --- | --- |
| ![首页与快捷操作菜单](docs/screenshots/home-dark.png) | ![首页解析等待遮罩](docs/screenshots/parsing-overlay-dark.png) |

| 资源选择与高级设置（Light · 实机） | 详细下载管理与历史列表（Light · 实机） |
| --- | --- |
| ![资源选择与高级设置](docs/screenshots/resource-picker-light.png) | ![详细下载管理与历史列表](docs/screenshots/downloads-light.png) |

---

## 核心特性

- **多平台解析与分享文案识别**：直接粘贴完整链接或包含链接的中文分享文案，自动识别支持站点并过滤仿冒域名与追踪参数。
- **多容器无损封装（MP4 / WebM / MKV）**：
  - 完整视频与单视频轨道均严格使用 FFmpeg `-c copy` **无损封装、零静默转码**，并在原子发布前通过 `ffprobe` 校验容器格式、时长、轨道数与源轨编码一致性：
    - `AVC / HEVC / AV1` + `AAC / AC-3 / E-AC-3 / FLAC` → **MP4**（启用 `+faststart`）
    - `VP9 / VP8 / AV1` + `Opus / Vorbis` → **WebM**
    - 跨生态组合（如 `VP9 + AAC`、`AVC + Opus`）→ **MKV**
- **原始音频输出**：支持 **原始（Original）/ M4A / MP3** 三种音频输出模式。原始模式通过 `ffprobe` 探测真实编码并按需无损重封装（`AAC → .m4a`、`Opus → .opus`、`FLAC → .flac`、`E-AC-3 / AC-3 / MP3 → 对应格式`），不二次有损编码；仅在显式选择 `MP3` 或非 AAC 音轨转 `M4A` 时执行转码。
- **Go 下载引擎与后台队列**：
  - 支持入队、多任务并发、音视频双轨并行和按任务暂停、继续或取消。解析新链接和查看本地资源可与下载同时进行。
  - Range 能力由真实响应确认。可验证的服务器响应支持并行区间写入；服务器忽略 Range 时可从头使用完整请求。全局连接、主机连接、任务连接及 FFmpeg 处理使用独立上限。
  - 队列保存作品与规格选择。通过强 ETag、响应地址、总长度及本地区间 SHA-256 校验后可复用已落盘数据。媒体地址或表示变化时重新获取必要文件。用户主动暂停的任务恢复后仍保持暂停。
  - YouTube 可复用入队时保存的 90 秒内存解析快照；Bilibili、LOFTER 与其他需要会话的新鲜地址的平台在执行时重新解析。登录凭证仍由独立的凭证库管理。
- **桌面下载管理**：
  - 首页快捷图库、下载抽屉和「我的下载」复用统一操作菜单，支持按任务操作、查看队列状态与汇总网速。设置可调同时下载任务数、文件连接上限、自适应连接、全局限速和重启自动继续。
  - 点击已完成的资源，在应用内播放本地视频和音频、查看图片与 GIF，或阅读 TXT、Markdown、HTML、DOCX 及带章节目录的合集。播放器提供进度、音量和倍速控制。原网页、系统程序与文件目录可从查看页打开，编码兼容性以当前 WebView2 运行时为准。[Windows 实测记录](docs/local-media-viewer-validation.md)
  - 统一互斥的「更多操作」菜单（支持外部点击、Escape、滚动、切换页签自动关闭）、适配 Light / Dark 主题的细长无箭头滚动条，以及延迟 `500ms` 触发的首页解析等待遮罩（避免快速解析闪烁）。
  - 历史记录保留原始媒体链接、实际文件大小与媒体时长；删除支持「仅移除记录」或经文件身份核验后安全移至 Windows 回收站。
- **Windows 代理路径统一**：Go HTTP 客户端与外部 `yt-dlp` 采用一致的代理优先级：**环境变量代理（`HTTPS_PROXY` / `HTTP_PROXY` / `ALL_PROXY` / `NO_PROXY`）→ Windows 系统代理（只读 `Internet Settings` 并遵守 `ProxyOverride` 绕过规则）→ 直连（兼容 TUN 虚拟网卡模式）**，不硬编码本地代理端口，也不修改系统全局网络设置。
  - Bluesky 对去中心化媒体使用经过 DNS 地址检查的 HTTPS 直连；平台自有端点兼容 TUN 虚拟 IP。独立 PDS 和 `did:web` 主机需要能解析并连通公网地址。
  - Instagram 的公开页面和 CDN 同样使用地址检查与受限跳转，其已知平台域名兼容 TUN 虚拟 IP。
  - TikTok 的公开页面、短链和 CDN 使用受限跳转。每个预览快照或下载批次维护独立的匿名会话，签名地址仅保留在 Go 内存中。

下载引擎的源码研究、Windows 实测截图与性能对照见[下载引擎验证记录](docs/download-engine-validation.md)。

---

## 支持站点与边界

| 站点 | 支持范围 | 限制说明 |
| --- | --- | --- |
| **YouTube** | 公开单视频（`youtube.com/watch?v=...`、`youtu.be/...`、`m.youtube.com/...`）与竖屏 Shorts（`/shorts/...`）；独立 HTTPS 视频轨（AVC / VP9 / AV1、按短边归档竖屏画质、区分帧率与 HDR/SDR）与独立音轨（AAC / Opus） | 仅支持匿名公开内容；不支持账号登录、私有/会员/年龄限制视频、DRM、直播/预告流、HLS/DASH Manifest 协议流、播放列表或频道批量下载 |
| **Bilibili** | 普通 BV 视频、分 P、番剧 EP 单集与 SS 剧集选择；匿名解析与本机扫码授权；支持实际返回的 AVC / HEVC / AV1、HDR / 杜比视界与 AAC / Hi-Res FLAC / Dolby 音轨 | 短链请先展开为完整链接；仅支持当前账号实际可访问的 DASH 资源，不支持 DRM、试看突破或批量下载 |
| **X（Twitter）** | 公开帖子 HTTPS MP4、竖屏、GIF 动图、`/video/N` 和多媒体连续下载。桌面保存原始 MP4，CLI 可提取单轨 | 匿名模式，仅支持可探测的直连 MP4。动图保存为无声 MP4。不支持静态图片、HLS、登录、Spaces 或直播 |
| **Bluesky** | Go 原生匿名解析。支持 Handle、DID 和 AT URI；单图、多图和 Gallery、视频、动图，以及引用帖自己附带的媒体。按帖子顺序多选下载，优先保存 PDS 存储的 Blob | Blob 是平台存储版本，可能已由上传端或平台处理。原图不可用时可使用 Bluesky CDN 全尺寸图。外链动图限 Tenor/GIPHY 的直连 GIF，不递归解析引用帖或第三方页面，不支持仅有 HLS 的视频或账号登录 |
| **Instagram** | Go 原生匿名解析 `/p/`、`/reel/` 和历史 `/tv/`；支持完整构图图片、视频和混合轮播按原顺序下载。完整 MP4 直连与静态 DASH 单文件轨道原生处理，分离音视频由 FFmpeg 无损封装 | 仅限公开媒体。原生规格不足或可恢复的网络故障时按媒体身份补充可下载规格。暂不支持 DRM、动态或多段 DASH、HLS、登录、主页批量下载及 Stories |
| **TikTok** | 匿名解析国际版公开视频、图片轮播和官方分享短链。桌面与 CLI 支持可验证的原始 MP4 规格和完整构图图片，保留平台水印 | 原生优先，符合条件时使用现有 yt-dlp 补充。当前范围为公开单帖和整文件，平台访问限制会直接反馈 |
| **LOFTER** | Go 原生解析公开图片帖、纯文字及图文文章和官方分享合集。支持原图多选下载，作品导出为 TXT、Markdown、HTML、DOCX，合集可分别保存或按原序合并 | 仅归档当前会话实际可访问的作品，最多 500 篇。Markdown 和 HTML 的图片使用随文档保存的本地资源，TXT 不嵌入图片。 |

> YouTube 和 X 使用 `yt-dlp` 提取元数据与可用媒体规格。Instagram 和 TikTok 优先原生解析，符合条件时用 `yt-dlp` 补充媒体规格。Go Core 负责下载媒体文件、校验 Range 响应、断点恢复、进度汇报和调用 FFmpeg 封装。

LOFTER 普通图片帖默认下载原图，具有正文时可手动切换至作品导出。文字和图文文章默认进入作品导出，单篇响应确认所属合集时可手动打开。合集部分失败时，分别保存保留已发布作品，合并文档标记缺失篇目，以「部分」命名输出。[LOFTER 归档验证记录](docs/lofter-archive-validation.md)

---

## 下载与安装（Windows）

从仓库的 **GitHub Releases** 页面获取最新 Windows (amd64) 完整随包构建产物（**开箱即用，无需自行安装 Node.js、Python、FFmpeg、ffprobe 或 yt-dlp，也无需修改系统 PATH**）：

- **安装包**：`mfetch-setup-<version>-amd64.exe`（NSIS 当前用户级安装向导，应用名与快捷方式为 `MFetch`，内置完整运行组件与 Microsoft Edge WebView2 运行时缺失引导；卸载不会删除用户已下载的媒体文件）
- **便携版**：`mfetch-<version>-windows-amd64-portable.zip`（包含完整运行组件与许可证文件，解压至任意目录——支持中文与空格路径——直接运行 `MFetch.exe`）
- **完整性校验**：`SHA256SUMS.txt`（下载后可在 PowerShell 中运行 `Get-FileHash <文件名> -Algorithm SHA256` 核对）

> **当前发布限制说明**：
> - Windows 构建产物暂未配置代码签名证书，首次运行可能触发 Windows SmartScreen 提示，请务必通过 `SHA256SUMS.txt` 核对文件哈希。
> - 安装程序在检测到系统缺失 Microsoft Edge WebView2 Runtime 时，会引导从 Microsoft 官方地址下载并校验签名的 Evergreen Bootstrapper；若本机已安装 WebView2，则不会重复安装，卸载时亦绝不卸载系统 WebView2。
> - 暂未内置应用或运行组件在线自动更新器；可在「设置 → 运行组件」中查看当前组件版本、可用状态与来源（内置 / 系统 / 用户指定）。

---

## 运行组件与发现优先级

Windows 完整发布包在构建阶段通过 `scripts/fetch-bundled-tools-windows.ps1` 自动校验并随附以下固定版本组件（**不提交进 Git**）：

| 组件 | 固定版本 | 用途 | 默认随包位置 |
| --- | --- | --- | --- |
| **FFmpeg & ffprobe** | `n9.0.2-39-g7adfbe40dc` (`BtbN` LGPL Shared) | 全站点无损封装（MP4 / WebM / MKV）、单轨封装、M4A/MP3 转码、封装校验与时长读取 | `<安装目录>\tools\ffmpeg\`（`ffmpeg.exe`、`ffprobe.exe` 及 LGPL 共享 DLL，不含 `ffplay.exe`） |
| **yt-dlp** | `2026.11.23`（官方目录版 `yt-dlp_win.zip`） | 提取 YouTube 和 X 的元数据与媒体规格，按需补充 Instagram 和 TikTok 的媒体规格。Go Core 执行媒体下载 | `<安装目录>\tools\yt-dlp\` |
| **Deno** | `v2.9.8`（官方 Windows x64） | 供 `yt-dlp` 求解 YouTube EJS 挑战（同时兼容 Node.js ≥ 22 与 QuickJS-NG ≥ 0.12） | `<安装目录>\tools\deno.exe` |

Go CLI 与桌面端共用 `core/runtime` 工具发现核心，统一按以下顺序解析：

1. **用户显式配置或环境变量覆盖**（`MEDIA_FETCHER_FFMPEG_PATH` / `MEDIA_FETCHER_FFPROBE_PATH` / `MEDIA_FETCHER_YTDLP_PATH` / `MEDIA_FETCHER_JS_RUNTIME_PATH` / `MEDIA_FETCHER_JS_RUNTIME`；显式路径无效时直接明确报错，绝不静默切换其他工具）
2. **安装包随附组件目录**（`<exeDir>\tools\`；FFmpeg 与 ffprobe 强制同目录配对发现，避免混用随包版本与系统版本）
3. **应用专用工具目录**（`%APPDATA%\media-fetcher\tools\`）
4. **系统 `PATH`**（普通源码开发无需强制下载完整随包组件，可直接复用本机 `PATH` 中的工具）

---

## CLI 使用说明

CLI 与桌面端共用七站装配、媒体下载、封装和不可覆盖发布。同名文件自动顺延。批次部分成功时，CLI 保留已发布文件、列出成功与失败数并返回非零退出码。可在仓库根目录通过 `go run ./cmd/media-fetcher-cli` 或编译后的 `media-fetcher-cli` 运行：

Bilibili 和 YouTube 单视频可加上 `-resume` 保留可验证的轨道断点。中断后在相同输出位置重跑同一命令。指定轨道键可以固定已选规格。

LOFTER 专用参数为 `-format txt|md|html|docx|images`、`-save separate|merge` 和 `-works 1,3,5`。参数放在链接前，作品序号从 1 开始，输出保持合集原序。普通图片帖省略格式时下载原图，文章和合集默认导出 Markdown。图片合集按作品分别保存。

```bash
# 查看版本、运行组件状态与已保存的脱敏账号列表
go run ./cmd/media-fetcher-cli version
go run ./cmd/media-fetcher-cli runtime
go run ./cmd/media-fetcher-cli accounts

# 申请 Bilibili 终端扫码登录（凭证经本机 DPAPI 加密保存）
go run ./cmd/media-fetcher-cli bili-qr

# 解析视频 / 帖子元数据及可用轨道（含 StreamKey）
go run ./cmd/media-fetcher-cli extract "https://www.youtube.com/watch?v=jNQXAC9IVRw"
go run ./cmd/media-fetcher-cli extract "https://www.youtube.com/shorts/ljj8nhLYt6A"
go run ./cmd/media-fetcher-cli extract -account ACCOUNT_ID "https://www.bilibili.com/video/BV1xx411c7mD"

# 下载完整视频（按编码自动无损封装 MP4 / WebM / MKV）
go run ./cmd/media-fetcher-cli download -output ".\downloads" "https://www.youtube.com/watch?v=jNQXAC9IVRw"

# Bluesky、Instagram 和 TikTok 按帖子顺序下载全部可用媒体，可用 -media 2 选择第 2 项
go run ./cmd/media-fetcher-cli download -output ".\downloads" "https://bsky.app/profile/bsky.app/post/3mnslrkd6ok2g"
go run ./cmd/media-fetcher-cli download -output ".\downloads" "https://www.instagram.com/p/C_dm5PsPFwc/"

# $TikTokPostURL 为官方长链或短链，先用 extract 查看可用规格，再用 -video-key 精确选择
go run ./cmd/media-fetcher-cli extract $TikTokPostURL
go run ./cmd/media-fetcher-cli download -output ".\downloads" $TikTokPostURL

# 按解析输出的 StreamKey 精确指定轨道（如 VP9 + Opus 无损封装 WebM）
go run ./cmd/media-fetcher-cli download -output ".\downloads" -video-key 242 -audio-key 250 "https://www.youtube.com/watch?v=jNQXAC9IVRw"

# 仅视频 / 仅音频（original | m4a | mp3）
go run ./cmd/media-fetcher-cli download -video-only -video-key 242 -output ".\downloads" "https://www.youtube.com/watch?v=jNQXAC9IVRw"
go run ./cmd/media-fetcher-cli download -audio-only -audio-format original -audio-key 250 -output ".\downloads" "https://www.youtube.com/watch?v=jNQXAC9IVRw"
go run ./cmd/media-fetcher-cli download -audio-only -audio-format mp3 -output ".\downloads" "https://www.bilibili.com/video/BV1xx411c7mD"
```

常用 `download` 参数：`-output`（输出目录）、`-account`（账号 ID）、`-require-auth`（强制登录不降级）、`-video` / `-audio`（按序号选择）、`-video-key` / `-audio-key`（按平台 `StreamKey` 精确匹配）、`-video-only`、`-audio-only`、`-audio-format original|m4a|mp3`。

---

## 本地开发与测试

### 环境要求

- **Go**：与 `go.mod` 一致（当前 `1.27.4`）
- **Node.js**：`22.x`（本项目验证于 `v22.22.2`）
- **pnpm**：`11.x`（本项目验证于 `11.1.2`）
- **FFmpeg & ffprobe**：需位于 `PATH` 中，确保完整封装、单轨探测与桌面输出测试全部实际运行而不被跳过

### 常用开发命令

```bash
# 安装前端与 MyGo CLI 依赖（严格锁定版本）
pnpm install --frozen-lockfile

# 启动热重载开发模式（Vite + MyGo 桌面窗口）
pnpm run mygo:dev

# 更新 Go ↔ TypeScript IPC 绑定（修改 DesktopService 导出方法后执行）
pnpm run mygo:generate

# 普通开发构建（不强制下载随包运行时，仅编译可执行文件与开发用安装器）
pnpm run mygo:build

# 完整发布构建（自动拉取并校验随包组件 → 测试 → MyGo 打包 → 白名单与空 PATH 验收 → 便携 ZIP + SHA256SUMS）
pnpm run release:windows
```

完整发布构建产物位于 `dist/windows-amd64/`：
- `dist/windows-amd64/mfetch-setup-1.0.0-amd64.exe`（含随包运行时与 WebView2 引导的 NSIS 安装包）
- `dist/windows-amd64/mfetch-1.0.0-windows-amd64-portable.zip`（含完整随包运行时与许可证的便携版）
- `dist/windows-amd64/SHA256SUMS.txt` 与 `dist/windows-amd64/THIRD_PARTY_NOTICES.md`

### 自动化测试

```bash
# Go 核心与桌面服务全量测试（不依赖本机登录态或实网下载）
go test -count=1 ./core/... ./internal/... ./pkg/... ./test/... ./cmd/media-fetcher-cli

# 前端五套契约回归测试
pnpm run test:youtube
pnpm run test:downloads
pnpm run test:credentials
pnpm run test:preferences
pnpm run test:runtime

# TypeScript 类型检查与 Vite 前端构建
pnpm run build
```

---

## 项目架构

Vue 前端通过 MyGo IPC 直接绑定调用 Go 侧 `DesktopService`（`frontend/src/mygo.ts` 由 `pnpm run mygo:generate` 自动生成，请勿手改），不启动独立 HTTP API Server。

```text
cmd/
  media-fetcher-app/     MyGo 桌面端入口
  media-fetcher-cli/     命令行入口（与桌面端共用 core）
core/
  auth/                  凭证会话管理、站点信任域名隔离与 Windows 系统代理兼容
  extractor/             统一媒体模型与站点解析器（bilibili / youtube / lofter）
  downloader/            安全流式与分块 Range 下载器、MP4/WebM/MKV 无损封装与 ffprobe 校验
internal/desktop/        DesktopService、下载历史与缩略图、回收站删除计划、YouTube 短 TTL 快照
pkg/                     Windows DPAPI 凭证保险库、持久化 CookieJar 与原子文件发布工具
frontend/src/
  api/                   IPC 调用封装
  components/            首页、资源选择、凭证、设置与下载管理组件
  composables/           凭证、解析、预览、选择、下载状态与统一菜单交互
  views/                 独立下载管理页（DownloadsView）
  utils/                 链接识别、媒体分组/容器决策、错误映射与偏好工具
  styles/                Light / Dark 设计变量与全局基础样式
  mygo.ts                MyGo 自动生成的 IPC 绑定
.github/workflows/       Windows CI 与 Release 草稿自动化工作流
```

---

## 安全与数据存储

- **凭证加密与隔离**：Windows 账号凭证使用当前用户作用域的 **DPAPI** 加密保存；各站点与账号的 CookieJar 相互隔离，跨站重定向自动剥离 `Cookie` 与 `Authorization`；匿名解析与 YouTube 解析均使用独立匿名会话，不读取浏览器 Cookie 或用户 `yt-dlp` 配置。
- **本地数据目录**：历史记录与缩略图保存在 `%APPDATA%\media-fetcher\downloads\`，加密凭证保存在 `%APPDATA%\media-fetcher\credentials\`，`yt-dlp` 缓存保存在 `%APPDATA%\media-fetcher\cache\yt-dlp\`。
- **合规边界**：仅用于下载用户有权访问的公开或已授权内容，不实现 DRM 破解、付费内容绕过或访问控制规避。

---

## 平台支持现状

| 平台 | 当前状态 | 说明 |
| --- | --- | --- |
| **Windows (amd64)** | **正式支持（已实机验收）** | 完整桌面 GUI、CLI、DPAPI 凭证存储、回收站安全删除、系统代理读取与 NSIS/便携版构建均已验证 |
| **macOS** | 暂未适配 | MyGo v0.10.0 框架支持 macOS，但本项目尚未完成 Keychain 凭证存储、回收站、签名公证及实机验证 |
| **Linux** | 暂未适配 | MyGo v0.10.0 框架支持 Linux，但本项目尚未完成 Secret Service 凭证存储、回收站及实机验证 |
| **Android / iOS** | 暂未适配 | MyGo v0.10.0 框架支持移动端，但本项目核心依赖本地文件系统、外部 FFmpeg / yt-dlp 与桌面交互，尚未规划移动端迁移 |

---

## Roadmap

以下为后续规划方向（当前版本尚未实现）：

- **yt-dlp 受控应用内更新**：基于已预留的 `core/runtime.ManagedResolver` 接口，支持 GPG 验签、自检与失败自动回滚，应对站点策略变更而无需频繁全量发版。
- **Media Lite 轻量 FFmpeg 裁剪构建**：在保留全部容器无损封装与音频转码能力前提下裁剪视频编码器与重型滤镜，将安装包体积进一步压缩。
- **跨平台桌面适配**：逐步补齐 macOS / Linux 的系统凭证保险库、回收站删除、系统代理与打包测试。
- **发布工程完善**：评估代码签名证书配置，消除 Windows SmartScreen 首次拦截提示。

---

## 第三方声明

- Windows 完整发布包随附的第三方运行组件（FFmpeg/ffprobe LGPL-3.0-or-later、yt-dlp 官方 PyInstaller 构建及其内置依赖含 GPLv3+/GPL-2.0-or-later 组件、Deno MIT）的完整许可证原文、依赖清单与固定版本对应源码地址均收录于 [licenses/README.md](licenses/README.md) 与 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。
- 本项目使用的 Bilibili、LOFTER 与 YouTube 线性品牌图标均源自 [Arcticons](https://github.com/Arcticons-Team/Arcticons)，按 [CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/) 许可提供，详见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。

X CLI 示例：`media-fetcher-cli extract https://x.com/i/status/1600649710662213632`。下载可以指定 `/video/2`，也可以用 `download -media 2` 选择帖子列表中的第 2 项。`-video 0` 选择首个格式，`-video-only` 或 `-audio-only -audio-format original` 可提取单轨。
