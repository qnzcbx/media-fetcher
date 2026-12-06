# Pinterest 原生解析研究与验证记录（Stage 04.1.M.1）

## 1. 开源参考仓库核查

| 仓库 | 核查文件 | 固定 Commit | 许可证 | 技术参考要点（独立 Go 原生实现，未复制任何上游源码） |
| --- | --- | --- | --- | --- |
| [mikf/gallery-dl](https://github.com/mikf/gallery-dl) | `gallery_dl/extractor/pinterest.py` | `382b1c717eb5d0b856d6b4c66fa9bce6573a3cf9` (2026-02-17) | GPL-2.0（仅作协议/结构参考，严禁复制代码） | `api.pinterest.com/url_shortener/{code}/redirect/` 短链跳转、`PinResource/get/` 匿名 JSON 接口、`images.orig` / `story_pin_data` / `carousel_data` / `videos.video_list` 结构、贴纸/段落块过滤 |
| [yt-dlp/yt-dlp](https://github.com/yt-dlp/yt-dlp) | `yt_dlp/extractor/pinterest.py` | `bd0a66816934de70312eea1e71c59c13b401dc3a` (2025-03-05) | The Unlicense | 地区域名白名单、`/pin/{slug}--{id}` 识别、`field_set_key=unauth_react_main_pin` 参数、`videos.video_list` 与 `story_pin_data.pages[].blocks[].video.video_list` 视频组织及 `V_720P` / `V_EXP*` / HLS 区分 |

- 随包本地 `yt-dlp.exe` 版本：`2026.11.23`。经实测，Pinterest 公开 Pin 的原图、GIF、多图 Story/Carousel 与直连 MP4 视频（含 `V_720P` 及 `V_EXP3`–`V_EXP7` 多码率档位）均可通过纯 Go `net/http` 请求官方公开 `PinResource/get/` 接口直接获取，**本轮无需调用 yt-dlp 补充路线**。

## 2. Pinterest 实网数据组织方式

1. **分享短链（`pin.it`）**：
   - 实测 `https://pin.it/JiNmL8uct` 经历两跳：`HTTP 308 -> https://api.pinterest.com/url_shortener/JiNmL8uct/redirect/` → `HTTP 302 -> https://www.pinterest.com/pin/1107041152206328981/sent/?invite_code=...&sender=...&sfo=1`。
   - 适配器逐跳校验跳转域名仅允许 `pin.it` 与 Pinterest 官方主站/地区域名，剥离 Cookie/Authorization，并规范化为 `https://www.pinterest.com/pin/{pinId}/`。
2. **公开 Pin 数据接口**：
   - `GET https://www.pinterest.com/resource/PinResource/get/?source_url=/pin/{pinId}/&data={"options":{"id":"{pinId}","field_set_key":"unauth_react_main_pin"}}`
   - 携带 `X-Requested-With: XMLHttpRequest` 与 `X-Pinterest-PWS-Handler: www/pin/[id].js`，无需登录即可返回完整结构化 JSON：
     - **静态图 / GIF**：`images.orig`（`i.pinimg.com/originals/...jpg|png|webp|gif`）提供原图地址与宽高；`736x`/`564x`/`474x`/`236x` 用于轻量预览。
     - **直连 MP4 视频**：`videos.video_list` 或 `story_pin_data.pages[].blocks[].video.video_list` 中包含 `V_720P`、`V_EXP3`–`V_EXP7` 等 `v*.pinimg.com` 直连 HTTPS MP4，以及 `V_HLSV4` / `V_HLSV3_MOBILE`（`.m3u8`）。
     - **多页 Story Pin**：`story_pin_data.pages` 按原顺序包含多页 `story_pin_image_block` / `story_pin_video_block`；文本段落与贴纸块自动忽略。
     - **多图 Carousel Pin**：`carousel_data.carousel_slots` 按序包含多槽位图片，仅在 `HEAD` 实测确认有效图片响应时升级为 `/originals/`，否则严格回退到上游返回的最高分辨率版本。
     - **错误与受限状态**：不存在 Pin 返回 `HTTP 404` JSON（`code=50, "Pin not found."`），映射为 `ErrResourceExpired`；`401/403` 映射为 `ErrAPIDenied`；`429/503` 解析 `Retry-After` 映射为 `RateLimitError`；仅含 `.m3u8` 无直连 MP4 的视频映射为 `ErrUnsupportedMedia`（不保存播放列表文件）。

## 3. 实网下载与校验样本记录

| 形态 | 实测链接 | 规范 Pin ID | 下载文件与校验结果 |
| --- | --- | --- | --- |
| `pin.it` 短链 + 单图原图 | `https://pin.it/JiNmL8uct` | `1107041152206328981` | `FLY HIGH _ ...jpg` · JPEG `735×1040` · `108,482 B`（与 `images.orig` 一致） |
| 单档直连 MP4 视频（`V_720P`） | `https://www.pinterest.com/pin/2885187256207927/` | `2885187256207927` | `Dive into Serenity_...mp4` · `971,092 B` · `ffprobe`: `h264 720×1280` + `aac` · `7.987s` |
| 多档直连 MP4 Story 视频（`V_EXP7` vs `V_EXP3`） | `https://www.pinterest.com/pin/1084663891475263837/` | `1084663891475263837` | 高档 `V_EXP7`: `4,221,910 B` (`h264 640×1138 + aac, 14.9s`)；低档 `V_EXP3`: `1,402,592 B` (`h264 540×960 + aac, 14.9s`) |
| 多页 Story Pin（3 张原图，地区域名 `jp.pinterest.com`） | `https://jp.pinterest.com/pin/858146904010573850/` | `858146904010573850` | `gradient 01.jpg` (`225×400`, `3,530 B`)、`02.jpg` (`225×400`, `2,912 B`)、`03.jpg` (`675×1200`, `9,292 B`) |
| 仅 HLS 视频（边界负例） | `https://www.pinterest.com/pin/63824519713049795/` | `63824519713049795` | 准确拒绝，返回 `ErrUnsupportedMedia`（不保存 `.m3u8`） |

> 注：真实 `.gif` Pin 与 `carousel_data` 多图 Pin 的 JSON 结构与 CDN 文件均已在 `BaseSearchResource` 中确认，但其未登录搜索接口返回的是临时混淆 ID（`e1_...`），无法直接传给 `PinResource/get/`；因此在单测中已用真实 schema 完成完整可控回归验证，实网单 Pin GIF 与 Carousel 链接标注为「单测已覆盖，待实际公开数字 ID 样本进一步实网复核」。

## 4. Board（画板）可行性结论

- 实测匿名 `BoardResource/get/`（`mashal0407/cool-diys`）返回 `HTTP 200`（`pin_count: 8`），但 `BoardFeedResource/get/` 匿名结果存在截断（仅返回 6 项、`bookmark=None`）且列表项 `id` 为加密临时 ID（`e1_...`，不能直接用于单个 Pin 重解析），且大型画板与分区（`BoardSections`）需要独立分页浏览器、超出当前单帖 32 项 `MediaCollectionGrid` 选择契约。
- 按阶段边界评估，**本轮不实施 Board 下载**，仅保留上述调研结论，确保单 Pin 能力简洁可靠且零架构膨胀。
