# Stage 04.2.E.1 — 小红书原生接入与迅雷异常路径收尾验证记录

- **阶段**：`04.2.E.1`
- **基线提交**：`e33fcd9f48efbd93f4d6f5671e53fa141be1ea96`（`feat(xunlei): add native cloud downloads, refresh brand icons and fix archive CI`）
- **验证日期**：2026-12-07
- **关联预研文档**：[xiaohongshu-research.md](xiaohongshu-research.md)
- **说明**：本文档严格区分 `04.2.E.0` 独立原型结果与本轮正式 MFetch 适配器（`core/extractor/xiaohongshu/` + `core/media/` + `cmd/media-fetcher-cli/` + `internal/desktop/` + 前端）的实际验证结果；所有临时访问令牌（`xsec_token`）与媒体签名参数均已脱敏。

---

## 1. 正式适配器采用的技术路线

- **纯 Go 原生适配器**：新增 [`core/extractor/xiaohongshu/`](../core/extractor/xiaohongshu/)（平台 ID：`xiaohongshu`），采用 `04.2.E.0` 实证验证的 **官方 Mobile H5 SSR 路线**（Go 标准库 `net/http` + 移动端 Safari UA），不依赖 Python、Playwright、`yt-dlp` 或任何逆向签名逻辑。
- **页面状态安全解析**：
  - 使用字符串感知的括号匹配提取 `window.__INITIAL_STATE__` 根对象，并按词法边界仅在 JSON 字符串字面量外部规范化非标准 JS 字面量（`undefined`、`new Map([])`、`new Set([])`、`NaN`、`Infinity`），避免破坏正文、标题或代码示例中的同名文本、转义字符与 Emoji；绝不执行页面任意 JavaScript。
  - 严格核验解析出的 `noteId` 与目标笔记 ID 一致，绝不误取推荐内容；页面读取上限 `8 MiB`、嵌套深度上限 `256`、单帖媒体数上限 `32`。
- **网络安全边界**：复用 `pkg/httpguard`，页面/短链请求限定官方域名（`xhslink.com`、`xhslink.cn`、`xiaohongshu.com`、`www.xiaohongshu.com`、`m.xiaohongshu.com`），媒体探测/预览/下载限定受信任官方 CDN（`*.xhscdn.com` 与 `ci.xiaohongshu.com`）并强制 HTTPS。

---

## 2. 实际链接支持范围

前后端（`core/extractor/xiaohongshu/url.go` 与 `frontend/src/utils/url.ts`）已同步支持：
- 官方分享短链：`http(s)://xhslink.com/o/<code>`、`http(s)://xhslink.cn/o/<code>`
- 完整笔记链接：`http(s)://(www.)xiaohongshu.com/explore/<24hex>`、`http(s)://(www.)xiaohongshu.com/discovery/item/<24hex>`
- 小红书 App 完整分享文案（例如：`伪装学渣|高清壁纸存档 “我最近发现... https://xhslink.cn/o/27gx6tx9hLp 戳进【小红书】阅读这篇分享笔记~`），自动提取唯一受支持链接并供智能剪贴板识别。
- 明确拒绝非单帖页面（如 `/explore` 裸首页、`/user/profile/<uid>` 作者主页及仿冒域名）。

---

## 3. 图片及原画视频支持情况（正式 CLI 实网落盘验收）

以下全部通过本轮正式编译产物 `media-fetcher-cli` 执行端到端下载，并以真实图像解码（`PIL` / Go `image.DecodeConfig`）、字节魔数与随包 `ffprobe` 校验：

| 验收项 | 输入样本 | 正式 MFetch CLI 落盘文件 | 实测字节数 | 格式 / 像素 / `ffprobe` 校验结果 |
| :--- | :--- | :--- | ---: | :--- |
| **A. 用户 6 图壁纸（完整 App 分享文案）** | `https://xhslink.cn/o/27gx6tx9hLp`（《伪装学渣\|高清壁纸存档》） | `伪装学渣_高清壁纸存档 01.jpg` ~ `06.jpg`（全部 6 张） | 1,196,506 B ~ 2,644,129 B（合计 11.66 MB） | 6/6 真原图 JPEG：`2000×2978`、`2000×4326`×2、`2000×4313`、`2000×1500`、`2000×2000` |
| **B. 原始 PNG 下载** | `https://xhslink.cn/o/80hyqh3GRmQ`（`-media 3`） | `又去体验10号线新车喽，乘客视觉说句真话 03.png` | 3,986,589 B（3.80 MB） | 原始无损 **PNG `2640×1440`**（保持原始 PNG，未强制转 JPEG） |
| **C1/D1. 用户竖屏视频（原画 + 兼容 H.264）** | `https://xhslink.cn/o/TGkHwZTaVB`（《何意味？（以前的照片了）》） | 原画（`vid:origin`）：`何意味？（以前的照片了）.mp4`<br>兼容（`vid:h264:259`）：`何意味？（以前的照片了）.mp4` | **18,895,819 B**（18.02 MB）<br>3,817,650 B（3.64 MB） | 原画：`hevc (Main)` **1080×1440** 30fps + `aac (LC)` 44.1kHz 2ch，10.133s<br>兼容：`h264 (High)` 720×960 30fps + `aac (HE-AAC)` 44.1kHz 2ch，10.133s |
| **C2/D2. 横屏 1080P HDR 视频（原画）** | `http://xhslink.com/o/8bEsbYC7apd`（《小红书杜比全景声测试》） | 原画（`vid:origin`）：`小红书杜比全景声测试.mp4` | **7,352,235 B**（7.01 MB） | `hevc (Main 10)` **1920×1080** 24fps `yuv420p10le` **HLG HDR (`arib-std-b67`)** + `eac3` 48kHz 6ch 5.1，52.958s（UI 标签严格标注 `原画 1080P HDR`，不凭 JSON 臆造 Atmos 标签） |
| **H. 无标题笔记** | `http://xhslink.com/o/hYvzwiPRWm`（`6ad4aa8a...`） | `extract` 验证 | — | 从首自然段截断生成 ≤41 字简洁标题，识别原画 1080P（309 MB）+ 720P H.264 + 720P HEVC |
| **I. 失效与缺失参数错误提示** | 裸链 `xiaohongshu.com/explore/6b0e3714...` & 失效短链 `xhslink.com/o/xxxx` | `extract` 均返回非零退出码 | — | 裸链提示「链接缺少有效访问参数，请从小红书重新复制分享链接」；失效短链提示「链接可能已失效，请从小红书重新复制分享链接」，均不泄露内部令牌 |

- **协议与安全细节**：
  - 兼容 `originVideoKey` 返回 `Content-Type: application/octet-stream` 的实际 MP4（以 `ftyp` 魔数 + `ffprobe` 校验为准）。
  - 识别 `video.media.video.drmType != 0` 与 `video.mediaV2.video.drm_type != 0` 受保护视频，拒绝进入普通直链下载。
  - `video.mediaV2` 已用于精确获取原画宽高、时长与 HDR 标志；其中发现的外挂 `.srt` 字幕信息暂留记录，不扩张公共字幕契约。
  - 下载过程保留原始音视频编码不做无必要转码；相同分辨率的不同编码规格（如 `720P HEVC` 与 `720P H.264`）保留独立可选规格，主备 CDN 合并为 `BackupURLs`。

---

## 4. 原图与降级版本的实际区别

- **轻量前缀探测（避免列表阶段全量下载）**：`Extract` 仅对 `sns-img-bd.xhscdn.com/<fileId>` 发起 `Range: bytes=0-65535`（64 KB）探测，依据真实魔数与图像头（含纯 Go ISO-BMFF `ispe` 盒子解析）识别实际格式与分辨率，并取 `Content-Range` 总字节数。
- **真实格式与分级标注**：
  - 原图为 JPEG / PNG / WebP：`img:raw` 标注「原图 / 实况原图」，保留原始上传格式与全分辨率。
  - 原图为 **HEIC**（在用户提供的实况混排样本 `6b03ef05...` 中首次实测确认）：`img:raw` 标注「实况原图（HEIC）」保留真实 `.heic` 文件，同时额外提供 `img:ci:jpeg` 标注「实况静态 JPEG（兼容转码）」（`ci.xiaohongshu.com/<fileId>?imageView2/format/jpeg`，同分辨率），绝不将转码图冒充原图；桌面端本地查看器亦已支持 `.heic`/`.heif` 应用内直接查看（通过随包 FFmpeg 在内存中按需合成 Tile Grid 并解码为 JPEG 展示，会话内缓存且不修改磁盘原文件）。
  - 当 `sns-img-bd` 不可达时：回退至页面 `H5_DTL` 并诚实标注「标准图 / 实况标准图」及真实 1080px 尺寸，绝不冒充原图。

---

## 5. 实况照片真实支持范围（V1 资源获取）

- **用户实况混排样本实测**：`https://xhslink.cn/o/5c1xBSkztO5`（《live调色盘也太适合记录秋天了🎨》，`6b03ef05000000002303e39a`，**9 张实况照片 + 1 张普通静态图混排**，共解析出 19 项有序 `MediaItems`）。
- **资源模型与命名实证**：
  - 同一实况照片输出相邻两项资源，具有独立稳定 ID 且共享同源哈希（如 `img-01-e7731036` 与 `live-01-e7731036`）、顺序唯一 `Index`（`1..19`），基础文件名配对无冲突：
    - `live调色盘也太适合记录秋天了🎨 01.heic`（608,940 B，`ftypheic` 真原图）
    - `live调色盘也太适合记录秋天了🎨 01.jpg`（641,851 B，JPEG `2160×2880` 兼容图）
    - `live调色盘也太适合记录秋天了🎨 01_live.mp4`（693,508 B，`h264 High` `1080×1440` 60fps，2.300s）
  - 时长单位严格按毫秒转为秒（`2300ms → 2.3s`），音频轨道状态按 `audioChannels`/`audioDuration`/`audioBitrate`/`audioCodec` 动态判定（单测已覆盖有声与无声实况两种路径）。
- **本轮明确不包含**：本地查看器按住播放交互、Apple Photos 原生 Live Photo 封装、Android Motion Photo 封装（留待后续独立评估）。

---

## 6. 正文及四种文档格式的真实验收

基于用户提供的 704 字实况长文笔记（`https://xhslink.cn/o/5c1xBSkztO5`），直接复用 `extractor.ArticleWork` 与 `core/media/article_archive.go`，通过正式 `media-fetcher-cli download -format <fmt>` 生成并校验全部四种格式：

| 输出格式 | 实际产物路径（位于独立验证目录） | 实测大小 | 完整性与内容校验 |
| :--- | :--- | ---: | :--- |
| **TXT** | `live调色盘也太适合记录秋天了🎨.txt` | 2,579 B | 保留完整正文、Emoji、自然段落与清洗后 `#话题`，无评论混入，无 `xsec_token` |
| **Markdown** | `live调色盘也太适合记录秋天了🎨/live调色盘也太适合记录秋天了🎨.md` + `assets/` | 3,370 B + 11 图 | 自动将 HEIC 静态图映射为同分辨率兼容 JPEG（最高 `4416×5888`），10 张正图 + 封面全部按序落盘并附实况动态片段说明 |
| **DOCX** | `live调色盘也太适合记录秋天了🎨.docx` | 15,853,739 B | ZIP 22 条目，11 张嵌入高清图，`testzip()` CRC 校验零错误 |
| **EPUB** | `live调色盘也太适合记录秋天了🎨.epub` | 15,882,043 B | ZIP 18 条目，11 张嵌入高清图，`testzip()` CRC 零错误且通过 MFetch 内置 `checkExportedEPUB` 结构校验 |

---

## 7. 访问上下文与下载恢复机制

- **输入与清洗**：`CleanSource` 与前端 `cleanSupportedURL` 保留官方短链（`xhslink.cn/o/`、`xhslink.com/o/`），对完整链接仅保留必需的 `xsec_token` 与 `xsec_source`，裁剪无关追踪参数。
- **隐私与脱敏**：CLI 输出、文章归档 `ArticleWork.SourceURL`、桌面端持久化历史 `DownloadRecord.SourceURL` 均通过 `SafeCanonicalURL` 或 `RedactURL` 剥离 `xsec_token` 与签名参数，绝不落盘或打印敏感令牌。
- **刷新与恢复**：`xiaohongshu.DownloadBatch` 优先复用用户输入的官方短链作为重解析来源；遇到主 CDN 失败自动尝试 `BackupURLs`，遇到签名过期（401/403/410）执行单次重新解析并按 `PostID + MediaID + StreamKey` 精确匹配；若访问令牌或短链已过期，明确提示「链接可能已失效，请从小红书重新复制分享链接」。

---

## 8. 依赖与运行组件变化

- **Go 依赖（`go.mod` / `go.sum`）**：**零新增**。
- **前端依赖（`package.json` / `pnpm-lock.yaml`）**：**零新增**。
- **随包运行组件（`tools/`）**：**零新增**（仅复用既有随包 FFmpeg/ffprobe）。
- **本地静态资产**：仅新增 1 个本地官方品牌图标 `frontend/src/assets/brands/logos/xiaohongshu.png`（128×128 PNG，**6.45 kB**），已于 `THIRD_PARTY_NOTICES.md` 登记来源与权利声明。

---

## 9. Windows 与 Android ARM64 核心编译与全量测试

- `go vet ./core/... ./cmd/... ./pkg/...`：通过。
- Go 全量测试（`core/...`、`cmd/...`、`pkg/...`、`internal/...`）：全部通过（含 `core/extractor/xiaohongshu`、`core/extractor/xunlei`、`core/media` 17 站注册与预览边界测试）。
- `CGO_ENABLED=0` Windows amd64 构建（`media-fetcher-cli` 与 `media-fetcher-app`）：通过。
- `GOOS=android GOARCH=arm64 CGO_ENABLED=0 go build ./core/... ./pkg/... ./cmd/media-fetcher-cli`：通过。
- 前端全部 9 项契约测试 + `@mfetch/creative-logo` Vitest（11 项） + `vue-tsc -b frontend` + `vite build frontend`：全部通过。
- Playwright 无头 Chromium UI 验收（针对真实 `frontend/dist` 构建产物）：通过（覆盖首页「媒体」分类 128×128 小红书官方图标、明暗双主题、实况静态图 HEIC/JPG 切换与动态 MP4 独立选择、正文归档模式切换、视频多规格卡片与下载历史品牌角标，零 `pageerror`）。

---

## 10. 迅雷异常路径修复情况

- **问题根因**：`core/extractor/xunlei/xunlei.go` 中 `ResolveFileDownload` 在新建隔离临时目录并完成云端转存后，若后续 `fetchRestoredDownloadURL` 失败会直接返回错误；外层 `core/media/file_download.go` 因尚未拿到 `FileDownloadPlan.TempTransferDirFID`，可能导致本次临时副本残留。此外，`restoreFileToTempDir` 失败时清理报错被忽略。
- **修复内容**：
  - 追踪 `createdNow` 标记：仅当本次调用新建隔离临时目录且尚未向调用方交付 `FileDownloadPlan` 时，若 `fetchRestoredDownloadURL` 失败立即调用 `CleanupTransfer` 回滚清理本次临时目录并清除失效转存缓存；若清理亦失败，返回同时保留原始错误与清理告警的组合错误。
  - `restoreFileToTempDir` 失败后执行清理时，如清理失败同样保留原始错误与清理告警。
  - 已有转存记录的刷新/恢复路径（`createdNow == false`）保持交由外层 `file_download.go` 的清理归属管理，不破坏暂停、刷新与断点恢复流程，绝不触碰非本任务创建的用户云盘目录。
- **定向验证**：`core/extractor/xunlei/xunlei_test.go` 新增 `TestResolveFileDownloadCleanupOnFailurePaths`（4 项子测试全部通过）。

---

## 11. 主程序及安装包实际体积变化（预研预测 vs 正式实测）

| 产物 | 基线（`e33fcd9f` / `docs/xunlei-validation.md`） | 04.2.E.0 预研预测 | 04.2.E.1 正式实测 | 实际变化 |
| :--- | :--- | :--- | :--- | :--- |
| `MFetch.exe`（`-ldflags "-s -w -H windowsgui"`，`CGO_ENABLED=0`，无 `.syso` 资源段纯 Go 构建） | 约 `22.13 MB`（`mygo build` 含图标/manifest 资源段） | `< +200 KB` | **`21,229,568` 字节（`20.25 MB`）**（未裁剪调试符号为 `30,109,184` 字节 / `28.71 MB`；`media-fetcher-cli` 为 `21,127,680` 字节 / `20.15 MB`） | 符合预期（零新增 Go/前端依赖，仅新增纯 Go 解析包与 `6.45 kB` 本地图标） |
| `frontend/dist` 小红书静态图标 | — | — | `6.45 kB` | `+6.45 kB` |
| Windows 安装包（`mfetch-setup-1.0.0-amd64.exe`） | `101.7–101.8 MB` | 几乎无变化 | 待用户本地执行 `pnpm run release:windows` 打包确认 | 预计 `< +0.1 MB` |

---

## 12. 尚未验证的能力及用户待验收事项

1. **尚未验证的能力**：
   - **含真实音频轨道的实况照片实网样本**：本轮用户提供的 9 实况混排样本与前期单图实况样本的 `WEB_LIVEPHOTO_19` 轨均无音频；代码中已按 `audioChannels`/`audioDuration`/`audioBitrate`/`audioCodec` 动态处理有声实况并通过单元测试，待实际遇到有声实况笔记时再补实网复核。
   - **正常登录账号授权路径**：本轮严格按匿名公开分享链接设计，未接入小红书登录态，因此「登录后能否访问无 `xsec_token` 裸链接或受限笔记」仍属未验证项。
2. **用户待验收事项**：
   - 使用桌面端实际粘贴多图壁纸、视频、实况混排分享文案，验收图标展示、资源勾选、HEIC/JPG 切换、视频多画质（原画 / HEVC / H.264）、正文归档（TXT/MD/DOCX/EPUB）与本地查看器体验。
   - 按需执行 `pnpm run release:windows` 完成本地安装包打包验证。
