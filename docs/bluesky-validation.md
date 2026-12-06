# Bluesky 正文、富文本与图文归档验证记录

本文档记录 Media Fetcher（阶段 `04.1.M.4`）在既有 Bluesky 公开 AppView 媒体提取能力之上补齐普通正文、UTF-8 富文本（`facets`）与图文文档归档的实现边界及真实公开样本验收结果。

## 1. 协议与数据边界

- **数据源**：继续沿用官方公开 AppView API（`https://public.api.bsky.app/xrpc/app.bsky.feed.getPostThread`）与既有匿名访问限制（`!no-unauthenticated` / `!hide` / `!takedown`）。未新增任何抓取路线或运行依赖。
- **正文与媒体解耦**：纯文本帖、纯引用帖与普通外链帖直接产出 `extractor.ArticleWork`（`Type = document`，默认 Markdown），**不触发无意义的 PDS 发现或 Blob 探测**；图文帖同时产出 `MediaItems` 与 `ArticleWork`，复用公共媒体与正文归档选择器，无新增 IPC 变更。
- **UTF-8 字节偏移富文本（`facets`）**：严格按 AT Protocol 规范以 UTF-8 字节边界（`byteStart` / `byteEnd`）解析 `app.bsky.richtext.facet#link`、`#mention` 与 `#tag`；校验范围边界、UTF-8 字符起始边界、重叠区间及链接协议白名单（拒绝 `javascript:` 等危险协议），异常 facet 忽略而不截断或破坏原文。
- **时间与身份**：发布时间取 `record.createdAt`（不冒用 AppView `indexedAt`）；归档保留作者名称、Handle、DID 与原始帖子链接。
- **引用、外链与视频**：引用帖仅保留引用来源链接，绝不并入引用作者正文或下载引用帖媒体；外链卡片仅保留安全链接与摘要，不抓取目标网页、不将外链缩略图当成帖子原图；视频帖正常支持原视频下载，并在文档归档中保留原帖视频引用说明。
- **插图下载安全边界**：`core/media/article_archive.go` 调用 `bluesky.ArticleImageClient` 与 `bluesky.VerifyArticleImage`，完整保留自托管 PDS 公网 IP 校验、DID/CID 校验、**PDS Blob 下载后的 CIDv1 SHA-256 哈希核验**、`cdn.bsky.app` 路径限制与重定向边界。

## 2. 真实公开样本端到端验收记录（2026-12-06）

| 类别 | 实测链接 | 归档 / 下载结果 | 独立校验 |
| --- | --- | --- | --- |
| 纯文本帖 | `https://bsky.app/profile/jay.bsky.team/post/3mvjnvtfw4s2c` | 默认 Markdown（`393` B）+ TXT（`312` B）；完整正文、日期 `2026-09-15` 与 DID | 无需 PDS 探测；无截断 |
| Emoji 富文本帖 | `https://bsky.app/profile/bsky.app/post/3mzg7hgxgqk26` | Markdown（`659` B）+ EPUB（`2,411` B） | **W3C EPUBCheck 5.1.0**：`0 fatals / 0 errors / 0 warnings` |
| 图文帖（含 `alt` 文本）+ 原图下载回归 | `https://bsky.app/profile/bsky.app/post/3n2m24be4e223` | TXT / Markdown（含本地 `assets/` 图与 `alt` 说明）/ DOCX / EPUB；原图媒体下载 `1,216,309` B | Pillow：`JPEG 2400×2400`；DOCX ZIP 内嵌图片完整；**W3C EPUBCheck 5.1.0**：`0 fatals / 0 errors / 0 warnings` |
| 视频 + 超链接 `facet` 帖 + 原视频回归 | `https://bsky.app/profile/bsky.app/post/3n2opitxdyc2j` | Markdown（`805` B，保留超链接与「附件视频」引用）；原视频下载 `2,269,702` B | `ffprobe`：`h264 1080×1728`（9.80s） |
| 引用帖（含 Emoji） | `https://bsky.app/profile/bsky.app/post/3n3fbpqxoj227` | Markdown（`470` B），保留 `引用帖子` 原帖链接与 DID，未混入引用作者正文 | 引用隔离核验通过 |

## 3. 已知边界

- 不支持 Bluesky 用户主页批量下载、回复串整链抓取及外部独立长文平台（如 Standard.site / Leaflet）。
- 仅提供 HLS 而无公开 Blob 的视频仍不支持媒体下载，但帖子文字正文仍可正常归档并明确提示视频媒体不可用。
- 本次公开采样未通过已禁用的匿名 `searchPosts` 接口捕获现成中文实网样本；中文、4 字节 Emoji、组合字符（`e\u0301`）、多语言混排、多链接与异常偏移已在 `core/extractor/bluesky/article_test.go` 中完成全面单元测试覆盖。
