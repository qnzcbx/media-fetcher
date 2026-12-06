# Threads 原生接入与公开链路验证记录

本文档记录 Media Fetcher（阶段 `04.1.M.3`）接入 Meta **Threads**（`threads.com` / `threads.net`，`SiteID = "threads"`）的开源协议调研、公开链路对比、实测样本结果与访问边界结论。

## 1. 开源参考与许可证核查

本仓库所有 Threads 提取与归档代码均为纯 Go 独立原创实现（`core/extractor/threads/`），未复制任何第三方 GPL 代码，也未引入新增运行组件或外部依赖。调研阶段仅以协议与数据结构对照方式核查了以下上游仓库：

| 仓库 | Commit（日期） | 许可证 | 关键核查结论 |
| --- | --- | --- | --- |
| `paytonison/threads-loader` | `4f8540fd72a1a0e7c9766206ad5378ba95428bc3`（2026-08-07） | `GPL-3.0` | 仅在浏览器页面内拦截 GraphQL / DOM 获取媒体，参考 `post.code`、`carousel_media` 与 `image_versions2` 字段命名；零代码复用 |
| `tribixbite/yt-dlp-threads` | `3d52440bf8ab07efe8156ad725d0b91a7feeed72`（2026-11-22） | `Unlicense` | 直接匿名请求 `threads.com` HTML 并解析内嵌 `<script type="application/json" data-sjs>` 中的 `thread_items[].post`；确认 `video_versions` / `video_dash_manifest` / `image_versions2` 结构 |
| `meta/meta-embeds-for-wordpress` | `948c1a0807f4dca37d8c58ec729df06ecb6dfcca`（2026-06-12） | `GPL-2.0` | 使用 `https://graph.threads.com/oembed` + `embed.js`；核实 oEmbed 仅返回 `<blockquote>` 引用 HTML，不含原图/原视频直链 |
| `yt-dlp/yt-dlp`（#7523） | 2026-12 核查 | `Unlicense` | 议题仍为 Open，上游尚未合入 `yt_dlp/extractor/threads.py` |
| `mikf/gallery-dl`（#4281） | 2026-12 核查 | `GPL-2.0` | 议题仍为 Open，上游尚未合入 `gallery_dl/extractor/threads.py` |

## 2. 公开抓取链路对比与 Go / No-Go 结论

| 候选链路 | 匿名可达性 | 媒体与长文完整度 | 生产采用决策 |
| --- | --- | --- | --- |
| **直连标准页面 HTML（`Accept: text/html`）+ 内嵌 `<script type="application/json" data-sjs>`** | HTTP 200（无登录、无 Cookie、无 Bot UA 伪装） | 完整返回目标 `post` 对象：`image_versions2.candidates`、`video_versions`、`video_dash_manifest`（全文件 DASH MPD）、`carousel_media`、`text_fragments` 及 **`snippet_attachment_info`（完整未截断长文本附件）** | **采用（唯一主链路）** |
| `/embed` 与 `graph.threads.com/oembed` | HTTP 200 | `/embed`（约 56 KB）不含 `data-sjs` 完整 JSON；`oembed` 仅含 `<blockquote>` 片段 | 不采用 |
| ActivityPub（`Accept: application/activity+json`） | 匿名无签名 GET 返回 HTML | 仅覆盖主动开启联邦同步的极少数账号 | 不采用 |
| Threads Official Graph API | 需 OAuth App Review 与用户令牌 | 仅面向已授权创作者自身内容 | 不适用匿名公开单帖 |

**可行性判定：GO** —— 匿名纯 Go 标准 `GET` 即可稳定覆盖单图、多图 Carousel、直连 MP4 与 DASH 视频、混合媒体、纯文本帖及 Threads Text Attachment 完整长文，且媒体 CDN 全部落于 `*.cdninstagram.com` 与 `*.fbcdn.net`（HTTPS 签名直链）。

## 3. 真实公开样本端到端验收记录（2026-12-06）

使用 `CGO_ENABLED=0` 构建的 `media-fetcher-cli`（结合本地随附 `ffmpeg` / `ffprobe`、Pillow 与 W3C EPUBCheck 5.1.0）对以下真实公开 Threads 链接完成了端到端下载与格式校验：

| 类别 | 实测链接 | 解析与下载结果 | 独立工具验证 |
| --- | --- | --- | --- |
| 单图帖 | `https://www.threads.com/@threads/post/DgifrpYEmWa` | 1 张原图（`330,916` B） | Pillow：`JPEG 819×1024` |
| 多图轮播（Carousel） | `https://www.threads.com/@zuck/post/DfihFPxkaZ1` | 2 张独立原图（`189,994` B / `248,842` B） | Pillow：2 × `WEBP 2000×1500`（按实际格式自动命名） |
| 视频（`threads.net` + `/t/` + 多清晰度） | `https://www.threads.net/@kfury/post/DaGcWDwj8tW` & `https://www.threads.com/t/DaGcWDwj8tW` | `-video 0` 直连 MP4（`892,661` B）；`-video 1` 全文件 DASH 音视频无损混流（`267,505` B） | `ffprobe`：`q0` `h264 1280×712 + aac 44100Hz`（11.50s，345 帧）；`q1` `h264 640×356 + aac 44100Hz`（11.50s，345 帧） |
| 混合轮播（图 + 视频） | `https://www.threads.com/@newyorker/post/DXSNCSllqea` | 1 图（`779,456` B）+ 1 静音视频（`1,647,245` B） | Pillow `JPEG 1440×1919`；`ffprobe` `h264 720×960`（7.00s） |
| `/share/` 短链跳转 | `https://www.threads.com/share/BBkykdNbKs` | 自动跟踪同域重定向并规范化至 `DgArqLFkbE2` | CLI `extract` 正常输出正文元数据（102 字） |
| 纯文本帖 | `https://www.threads.com/@threads/post/DgihijxEgKm` | 默认归档 Markdown（`339` B） | 含标题、作者 `@threads`、发布日期与原文链接 |
| **长文本附件（Text Attachment）** | `https://www.threads.com/@verge/post/DOOS4_rjtbR` | `snippet_attachment_info` 完整未截断（约 8,889 字符 / 1,785 词），导出 MD（`9,162` B）、DOCX（`8,983` B）、EPUB（`2,158` B） | ZIP 校验通过；**W3C EPUBCheck 5.1.0**：`0 fatals / 0 errors / 0 warnings` |
| 图文帖文档导出 | `https://www.threads.com/@zuck/post/DfihFPxkaZ1` | `-format md`（2 张本地 `assets/` 图）、DOCX（`8,062,190` B，内嵌 2 张 `word/media/` 图）、EPUB（`8,054,489` B） | ZIP 校验通过；**W3C EPUBCheck 5.1.0**：`0 fatals / 0 errors / 0 warnings` |
| 不存在 / 受限帖子 | `https://www.threads.com/@zuck/post/NONEXISTENT99999` | 返回非零退出码并提示需登录或内容受限 | 未静默降级、未误抓页面其他帖子 |

## 4. 已知边界与诚实说明

1. **目标隔离**：Threads 公开帖子页的 `data-sjs` 常同时包含回复与推荐帖；解析器严格按 `post.code == targetCode` 匹配目标帖（若为 `/share/` 短链则先按最终重定向 URL 提取 `targetCode`），绝不静默回退到页面中的其他帖子，也不会将 `quoted_post` 引用帖正文或媒体混入当前帖子。
2. **动图（GIPHY）实测边界**：`core/extractor/threads` 已实现 `giphy_media_info.first_party_cdn_proxied_images` 解析与 `MediaTypeAnimated` 识别，并在单元测试中验证通过；本次公开采样未捕获到现成的公开 GIPHY 样本帖，因此该分支仅完成了可控单元测试验证，未在真实在线 GIPHY 帖子上执行下载。
3. **不支持范围**：私密账号、登录可见帖、已删除/Tombstone 帖、受 DRM 保护或分段流（`SegmentTemplate`/`SegmentList`）视频、回复串整链与作者主页批量下载均明确拒绝或暂不支持，不尝试绕过登录墙与反爬限制。
4. **Carousel 上限与过期刷新**：单帖媒体遵循公共 32 项上限，超出部分明确计入 `UnavailableMedia` 不静默丢弃；签名媒体地址失效（HTTP 403/410）时，`DownloadBatch` 在单次任务内至多刷新一次最新帖子页重新定位媒体。

## 5. 视频重复规格调查与修复记录（Stage 04.1.M.4）

针对用户反馈样本 `https://www.threads.com/@lunlunah.jr/post/DgkXPZxkwrk`（此前展示两项无法区分的 `718P · 1244×718 · 14.4 MB` 及一项 `358P`）：

1. **实测根因**：分别下载两项 718P 规格并用 `ffprobe` 比对后确认，一项来自 `video_dash_manifest`（`dash:18233709157334225v:18233709097334225a`，`15,072,289` B），另一项来自 `video_versions` 直连 MP4（`mp4:33e5a42a...`，`15,090,245` B）。二者底层音视频基本流完全一致：视频均为 `h264 High (avc1.64001f)` `1244×718` 30fps `2523674 bps`（1407 帧，46.90s），音频均为 `HE-AAC (mp4a.40.5)` 44.1kHz stereo `43483 bps`（1012 帧），仅存在 MP4 封装开销差异（约 0.12%）。此前 `directVideo` 探测未采集 `bit_rate`，`mergeVariants` 仅比对 `StreamKey` 与 URL，未能识别等价直连与 DASH 规格。
2. **修复方式**：
   - 扩展 `core/downloader/output.go` 的 `MediaProbe` 采集流级 `bit_rate`（512 KB 前缀即可从 MP4 `moov/trak` 精确读取）。
   - `mergeVariants` 新增严格等价判定 `equivalentVideoVariant`：仅在规范化视频编码、宽高、帧率、音轨有无、音频编码、视频码率（≤5% 容器误差）、音频码率（≤max(8%, 4000 bps)）及文件大小（≤5%）均匹配时才判定等价，绝不单凭分辨率或近似大小合并；等价时优先保留直连 MP4 以免除 FFmpeg 混流开销，并同步收敛 `DownloadPlans`。
   - 对同分辨率但编码、码率或音轨确有差异的规格全部保留，并通过 `disambiguateVideoLabels` 自动追加编码/码率/无声区分标签。
3. **修复后实测**：重新解析 `DgkXPZxkwrk` 收敛为两档：`718p`（直连 MP4，`15,090,245` B）与 `358p`（DASH 无损混流，`4,172,486` B，实测 `h264 620×358` + `aac` 1407 帧 46.90s）。

