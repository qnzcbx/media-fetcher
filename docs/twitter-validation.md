# X（Twitter）原生解析与图文文章归档验证记录（Stage 04.1.M.2）

## 1. 开源参考仓库与官方公开能力核查

| 来源 | 核查文件 / 路径 | 固定 Commit / 版本 | 许可证 | 技术参考要点（独立 Go 原生实现，未复制不兼容许可源码） |
| --- | --- | --- | --- | --- |
| [mikf/gallery-dl](https://github.com/mikf/gallery-dl) | `gallery_dl/extractor/twitter.py`、`gallery_dl/extractor/utils/twitter_article.py`、Issue #8995 | `974cdfee96eea8a30eb4aed7e6b2f5501d52d046`（2026-04-04） | GPL-2.0（仅作协议/结构参考，严禁复制代码） | 匿名访客令牌 + `TweetResultByRestId` GraphQL、`withArticleRichContentState` 参数、X Article `content_state`（Draft.js `blocks` / `entityMap` / `media_entities` / `cover_media`）结构与贴图原图 URL 组织 |
| [yt-dlp/yt-dlp](https://github.com/yt-dlp/yt-dlp) | `yt_dlp/extractor/twitter.py` | `4b91f5d702ca592fe25ff7047b082320b76b1166`（2026-11-22） | The Unlicense | 访客令牌激活（`api.x.com/1.1/guest/activate.json`）、GraphQL 与 Syndication 路线对比、直连 `video.twimg.com` MP4 变体与 `http-{bitrate/1000}` 规格键、错误分类 |
| 本地随包 `yt-dlp.exe` | `.mygo/dev/windows-amd64/tools/yt-dlp/yt-dlp.exe` | `2026.11.23` | The Unlicense | 作为卡片视频或 GraphQL 查询标识变更时的兜底辅助路线保留；原生可正常解析时不触发调用 |
| 官方公开接口评估 | `publish.twitter.com/oembed`、`cdn.syndication.twimg.com/tweet-result`、`docs.x.com` | 2026-12 实测 | — | `oEmbed` 仅返回 `<blockquote>` 与 `t.co` 短链，无媒体和全文；`Syndication` 对 X Articles 仅返回 `title` / `preview_text` / `cover_media`，不含 `content_state` 正文；官方 X API v2 需付费开发者凭证，本轮不引入 |

## 2. 原生 GraphQL 与 yt-dlp 视频路线对比实测

| 实测样本 | 原生 Go GraphQL 耗时与规格 | 随包 yt-dlp（2026.11.23）耗时与规格 | 结论 |
| --- | --- | --- | --- |
| 多视频帖 `1600649710662213632`（2 段视频） | `0.59s` · 2 项媒体，每项 3 档直连 MP4（`632k / 950k / 2176k`） | `3.48s` · 2 项媒体，每项 3 档直连 MP4（`632k / 950k / 2176k`） | 规格完全一致且解析提速约 **6 倍**，共用同一 `StreamKey` 规则 |
| 混合媒体帖 `1577855540407197696`（1 图 + 1 视频） | `0.56s` · 提取原图 `1536×1920` + 3 档直连 MP4（`632k / 950k / 2176k`）+ 完整正文 | `2.31s` · 仅返回 1 视频（丢弃图片与正文） | 原生路线覆盖面更全且无需依赖 `yt-dlp`；仅对卡片视频或 GraphQL Schema 失效保留 `yt-dlp` 辅助回退，遇到登录/限频/删除绝不绕行 |

## 3. 实网下载与产物校验记录

| 验收类别 | 实测链接 | 产物与校验结果 |
| --- | --- | --- |
| A. 单图原图 | `https://x.com/i/status/604341487988576256` | JPEG `480×758` · `57,862 B`（`name=orig` 实测校验通过） |
| A. 多图（4 张） | `https://x.com/perrypumas/status/894001459754180609` | 4 张原图完整按序保存：`2048×1536` (`560,558 B`, `542,711 B`)、`1536×2048` (`310,131 B`, `384,906 B`) |
| A. 显式 `/photo/3` | `https://x.com/perrypumas/status/894001459754180609/photo/3` | 精准定位第 3 项原图 `1536×2048` (`310,131 B`) |
| B. 多画质直连 MP4 视频 | `https://x.com/oshtru/status/1577855540407197696/video/2` | 高档 `-video 0`：`1,787,622 B`（`ffprobe`: `h264 720×900 + aac, 30.04s`）；低档 `-video 2`：`528,264 B`（`h264 320×400 + aac, 30.04s`） |
| B. Animated GIF | `https://x.com/GrimboGrim/status/1839019491835129889` | `97,460 B`（`ffprobe`: `h264 1280×578` 无声 MP4，`0.80s`，严格依据平台 `animated_gif` 类型标记） |
| C. 混合媒体（图 + 视频） | `https://x.com/oshtru/status/1577855540407197696` | 按原顺序分别保存图片 `1536×1920` (`352,102 B`) 与视频 `720×900` (`1,787,622 B`) |
| D. 普通纯文本帖 | `https://x.com/jack/status/20` | 导出 Markdown，完整保留作者 `@jack`、发布日期 `2006-03-22`、原始链接与正文 |
| D. 长推文（`note_tweet`） | `https://x.com/simonateba/status/1629193457112686592` | 读取完整 `note_tweet` 正文（而非截断的 280 字 `legacy.full_text`）并随包保存 `1500×844` 配图（`133,756 B`） |
| E. X Articles（完整富文本 + 封面 + 11 张正文插图） | `https://x.com/i2cjak/status/2012552153479389277`（*A Review of Upcoming KiCad V10 Features*，Article ID `2012545015642284033`） | Markdown（`4,504 B` + 12 张 `assets/` 图片）、DOCX（`1,338,386 B`，含 12 张 `word/media/` 内嵌图片）、EPUB（`1,420,317 B`，含封面与 11 张正文图片，通过 **W3C EPUBCheck 5.1.0 校验：0 fatals / 0 errors / 0 warnings / 0 infos** 与内置 `ebook.Open` 校验） |
| 边界负例：`/i/article/{id}` 直链 | `https://x.com/i/article/2013035974616387584` | 实测匿名访问返回 `HTTP 307` 登录重定向，无法匿名反查发布帖；适配器明确返回受限提示并引导粘贴发布帖链接，不假定 Article ID 等于帖子 ID |

## 4. 已知访问边界

- 仅支持公开可访问的单个状态帖及其附带的完整图片、直连 MP4 视频、GIF 动图、长推文与 X Articles；不绕过登录墙、受保护账号、年龄限制、私密内容或平台限频。
- X Articles 需通过发布帖链接（`https://x.com/{user}/status/{tweetId}`）进入，不猜测 Article ID 与 Tweet ID 的映射。
- 仅提供 HLS 而无直连 MP4 的视频、直播（Broadcast）、Spaces、用户主页/书签/搜索批量抓取不在本轮支持范围内。
