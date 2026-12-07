# 小红书（Xiaohongshu）媒体与图文抓取技术预研报告

- **阶段**：`04.2.E.0`（技术预研与独立原型验证）
- **调研与实验日期**：2026-12-07
- **实验环境**：Windows amd64、Go 标准库 `net/http`（零 CGO）、Python 3、随包 `ffprobe` / `ffmpeg`、随包 `yt-dlp 2026.11.23`、Playwright Chromium
- **代码边界声明**：本阶段仅在 Git 忽略目录 `experiments/xiaohongshu/` 下完成独立原型验证，未修改任何正式 MFetch 源码、依赖配置或站点注册。本文档所有 URL 签名参数（`xsec_token`、`sign`）与会话标识均已脱敏处理。

---

## A. 技术路线调查

### A.1 参考开源项目核查

以下项目均于 2026-12-07 直接核查仓库状态、默认分支提交、许可证及核心实现源码：

| 参考项目 | 核查版本 / Commit | 活跃状态 | 许可证 | 核心技术路线 | 已知能力 | 已知局限 |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| [JoeanAmier/XHS-Downloader](https://github.com/JoeanAmier/XHS-Downloader) | `v2.9` / `1bfab502478f`（2026-12-06） | 活跃维护（13.5k+ stars） | **GPL-3.0**（强传染，不可直接照搬源码至非 GPL 闭源/宽松许可模块） | `curl_cffi`（Chrome 指纹模拟）直连抓取笔记 HTML，正则提取 `window.__INITIAL_STATE__`，同时兼容 PC 端 `note.noteDetailMap` 与移动端 `noteData.data.noteData`；按 `fileId` 拼接 `sns-img-bd.xhscdn.com` / `ci.xiaohongshu.com` 取原图，按 `imageList[].stream` 取实况，按 `video.consumer.originVideoKey` 与 `video.media.stream` 取视频 | 图文原图、多图、视频、实况照片、`xhslink.com`/`xhslink.cn` 短链解析、正文/元数据提取、支持可选 Cookie | 强依赖 Python + `curl_cffi`；不适配 Android 原生 Go 嵌入；GPL-3.0 协议限制直接集成；裸链接无 `xsec_token` 仍会受限 |
| [yt-dlp/yt-dlp](https://github.com/yt-dlp/yt-dlp)（MFetch 随包 `2026.11.23`） | `8a9aca706742` / 本地随包 `2026.11.23` | 活跃维护 | Unlicense（PyInstaller 打包产物含 GPLv3+ 组件） | 内置 `XiaoHongShuIE` 提取器：仅匹配 `xiaohongshu.com/(explore\|discovery/item)/<id>`，以桌面端 UA 抓取 HTML 解析 PC `window.__INITIAL_STATE__` 中的视频流 | 可解析带有效 `xsec_token` 的完整视频笔记 URL | **实测不支持** `xhslink.com/o/` 与 `xhslink.cn/o/` 短链（桌面 UA 跳转 `/login` 报错 `Unsupported URL`）；不支持纯图文笔记、不支持实况照片、不导出正文；单次调用约 2.2s；在实测 4K 竖屏样本上仅拿到 720×960 转码流而非原画 |
| [ReaJason/xhs](https://github.com/ReaJason/xhs) | `f4b62d9f8e40`（最后推送 2025-07-01） | 半停滞（2.2k+ stars） | **MIT** | 提供两条路径：1) 签名 Web API（`POST /api/sns/web/v1/feed`，需外部 JS/Playwright 生成 `x-s`/`x-t` 签名）；2) HTML SSR 解析 `window.__INITIAL_STATE__` | 社区对签名 API 与 SSR 字段结构有完整参考 | 签名 API 强依赖登录态 + 前端逆向/无头浏览器签名，易触发风控且维护成本高 |
| [NanmiCoder/MediaCrawler](https://github.com/NanmiCoder/MediaCrawler) | `fbfab856a391`（2026-12-05 已归档清空） | **已归档（`archived=true`）** | 无标准 OSI 许可证 | 原采用 Playwright 驱动浏览器登录并抓取 | 仅剩 `README.md` 与 `assets/`，核心源码已清空 | 不可复用；重度浏览器自动化架构不适合轻量级客户端与 Android |
| [mikf/gallery-dl](https://github.com/mikf/gallery-dl) | `ba971ee32512` | 活跃维护 | **GPL-2.0** | 多站点图库抓取框架 | 核查 `gallery_dl/extractor/__init__.py` 及目录确认：**未内置小红书提取器**（`xiaohongshu`/`xhs`/`redbook` 均 404） | 不具备小红书解析能力 |
| Go 生态相关项目（`putyy/res-downloader`、`arnoldhao/xiadown` 等） | 2026-12-07 核查 | 中低活跃 | Apache-2.0 等 | `res-downloader` 为本地 MITM 代理嗅探器（非独立链接提取器）；其余多为小规模 HTML SSR 封装 | 可作为 Go 侧参考方向 | 代理嗅探模式侵入系统网络配置，不符合 MFetch「粘贴链接直接解析」的安全与交互契约 |

### A.2 小红书前端与媒体访问机制结论

经过实测验证，小红书当前（2026-12）对单条公开笔记的访问策略呈现明显的 **UA 分流 + `xsec_token` 绑定** 特征：

1. **短链解析与 `xsec_token` 机制**：
   - 官方 App 分享短链包含 `http(s)://xhslink.com/o/<code >` 与 `http(s)://xhslink.cn/o/<code>` 两种主域名（App 分享文案常带有中文前后缀）。
   - 短链经 `302` 重定向至 `https://www.xiaohongshu.com/discovery/item/<24位hex noteId>?...&xsec_source=app_share&xsec_token=<REDACTED>...`。
   - **`xsec_token` 为必要访问上下文**：对同一条公开有效笔记，剥离 `xsec_token` 后访问裸链接 `/discovery/item/<id>` 或 `/explore/<id>`，无论桌面端还是移动端 UA，均稳定被服务端重定向至 `/404/sec_...` 或 `/404`。
   - **`xsec_token` 具有时效性**：历史较久（数月前）的分享短链会在跳转后落入 `/404/sec_...`，近期有效分享链则可正常访问。
2. **移动端 H5 SSR vs 桌面端 SSR 关键差异（核心突破）**：
   - 使用**桌面端 Chrome UA** 匿名请求有效短链或带 `xsec_token` 的完整链接，**100%（4/4 对照样本）被强制跳转至 `/login`**；即便先用匿名 Playwright 访问 `/login` 拿到游客 Cookie（`a1`、`web_session`、`webId`、`sec_poison_id` 等），访问桌面端解析链接仍跳转至 `/login`。
   - 使用**移动端 iOS Safari UA** 匿名请求同一批有效短链/完整链接（**零 Cookie、零登录、零无头浏览器、纯 Go `net/http`**），**稳定返回 HTTP 200**，页面 HTML 中直接内嵌完整的服务端渲染状态对象 `window.__INITIAL_STATE__.noteData.data.noteData`（包含完整正文、作者、时间戳、话题标签、全部原图 `fileId`、实况视频流 `imageList[].stream`、视频 `originVideoKey` 与多码率 `video.media.stream`、以及 `video.mediaV2` 字幕信息）。
3. **非单帖入口的匿名边界**：
   - 匿名访问 `/explore` 首页（桌面 UA）跳转 `/login`。
   - 匿名访问公开作者主页 `/user/profile/<uid>`：桌面 UA 跳转 `/login`，移动端 UA 跳转 `/website-login/captcha`（人机验证门禁）。遵循研究红线，**不尝试任何绕过**，明确作者主页/合集不在匿名路线能力范围内。

---

## B. 实验记录

### B.1 样本池与端到端校验层级

本轮共收集并匿名探测了 **27+ 条真实公开小红书分享链接**（来源：GitHub 近期公开 Issue/PR 中的分享链 + 用户提供的真实 App 分享测试文案），并**严格区分以下 6 个验证层级**：

1. 接口/短链可达（HTTP 302 展开）
2. 页面可访问（HTTP 200 且未落入 `/login`、`/404`、`/captcha`）
3. 元数据解析成功（`window.__INITIAL_STATE__.noteData.data.noteData` 结构化反序列化）
4. 媒体地址取得（原图 `fileId`、实况 `stream`、视频 `originVideoKey` 及 `media.stream`）
5. 实际文件下载落盘（纯 Go `net/http` 原型 `experiments/xiaohongshu/go_probe.go` 写入磁盘）
6. 文件完整性及格式校验成功（魔数检测 + `PIL`/Go `image.DecodeConfig` 真实像素解析 + 随包 `ffprobe` 音视频流校验 + 人工视觉核对水印与实况一致性）

**样本总体探测统计**：
- 近期公开池（25 条有效格式短链 + 1 条旧期验证链 + 1 条用户实测链）：
  - **22 条全部完成 L1–L3 匿名解析成功**（耗时 **532ms – 901ms**，含 `xhslink.com/o/` 10 条、`xhslink.cn/o/` 12 条；涵盖普通图文 15 条、视频 7 条、实况照片 1 条、无标题笔记 3 条）。
  - **失效/删除/过期对照样本**：
    - `https://xhslink.com/o/xxxx`、`https://xhslink.cn/o/4235Gc6lgNO` -> 展开失败或 `noteData` 为空（已删除/不存在）。
    - 8 条较早历史分享链（如 `xhslink.com/o/7Xtk2DWIZxf`、`xhslink.cn/o/85G7D1EwMwr` 等） -> 重定向 `/404/sec_...`（`xsec_token` 失效/安全拦截）。
    - 4 条有效笔记剥离 `xsec_token` 后的裸链接 -> **4/4 全部跳转 `/404/sec_...` 或 `/404`**。

### B.2 重点样本真实文件落盘与 `ffprobe` / 图像完整性记录

以下 6 条代表性真实样本均使用**纯 Go `net/http` 独立原型**（零 Cookie、零登录、零第三方库）完成真实文件落盘与完整校验：

#### 1) 视频笔记（横屏 1080p 10-bit HLG HDR + 杜比全景声）
- **样本**：`noteId=6a255d48000000003503a29e`（`http://xhslink.com/o/8bEsbYC7apd`，标题《小红书杜比全景声测试》）
- **页面解析耗时**：**673 ms**（HTTP 200，HTML 63,567 B）
- **视频实测下载与 `ffprobe` 校验结果**：

| 规格来源 | CDN 路径模式 | 实测字节数 | `Content-Type` / 魔数 | `ffprobe` 视频轨 | `ffprobe` 音频轨 | 时长 |
| :--- | :--- | ---: | :--- | :--- | :--- | :---: |
| **`originVideoKey`（原画）** | `https://sns-video-bd.xhscdn.com/<key>` | **7,352,235 B**（7.01 MB） | `video/mp4` / `iso-bmff(mp42)` | `hevc (Main 10)` **1920×1080** 24fps `yuv420p10le` **HLG HDR (`bt2020nc`/`arib-std-b67`)** | **`eac3` (Dolby Digital Plus + Dolby Atmos)** 48kHz **6ch 5.1** 768kbps | 52.958s |
| `media.stream.h265` (`309`) | `sns-video-v6.xhscdn.com/..._309.mp4?sign=<REDACTED>` | 928,659 B | `video/mp4` / `iso-bmff(isom)` | `hevc (Main)` 1280×720 24fps `yuv420p` SDR `bt709` | `aac (HE-AAC)` 48kHz 2ch 96kbps | 52.960s |
| `media.stream.h264` (`259`) | `sns-video-v6.xhscdn.com/..._259.mp4?sign=<REDACTED>` | 638,980 B | `video/mp4` / `iso-bmff(isom)` | `h264 (High)` 1280×720 24fps `yuv420p` SDR `bt709` | `aac (HE-AAC)` 48kHz 2ch 64kbps | 52.960s |

- **附加发现**：`video.mediaV2` JSON 字符串中还包含多语种外挂字幕 `.srt` 地址（`zh-CN`、`en-US`、`source`）；`sns-video-hw.xhscdn.com` 在该样本上出现读取超时（30s），而 `sns-video-bd.xhscdn.com` 14.2s 完整落盘，验证了主备 CDN 策略的必要性。封面图通过 `sns-img-bd` 取得 `2246×1685`（259,115 B，JPEG），视觉检查**无平台水印**。

#### 2) 竖屏 4K 60fps 长正文视频笔记（含 Emoji 与话题标签）
- **样本**：`noteId=6aecaf0e000000001a02aea7`（`http://xhslink.com/o/AQdmW7rqPPN`，标题《我复刻了真正的液态玻璃！（附使用教程）》，正文 541 字）
- **页面解析耗时**：**532 ms**（HTTP 200，HTML 66,401 B）
- **视频实测下载与 `ffprobe` 校验结果**：

| 规格来源 | 实测字节数 | `Content-Type` / 魔数 | `ffprobe` 视频轨 | `ffprobe` 音频轨 | 时长 |
| :--- | ---: | :--- | :--- | :--- | :---: |
| **`originVideoKey`（`sns-video-bd` 与 `sns-video-hw` 字节完全一致）** | **23,312,603 B**（22.23 MB） | `application/octet-stream` / `iso-bmff(isom)` | `h264 (High)` **2160×2880（竖屏 4K）** **60fps** `yuv420p` 4.73Mbps | `aac (LC)` 48kHz 2ch 192kbps | 39.400s |
| `media.stream.h264` (`259`)（也是 `yt-dlp` 最高画质） | 2,190,090 B（2.09 MB） | `video/mp4` / `iso-bmff(isom)` | `h264 (High)` 720×960 60fps `yuv420p` 444kbps | `aac (HE-AAC)` 48kHz 2ch 64kbps | 39.400s |
| `media.stream.h265` (`520`) | 2,053,602 B（1.96 MB） | `video/mp4` / `iso-bmff(isom)` | `hevc (Main)` 720×960 60fps `yuv420p` 417kbps | `aac (HE-AAC)` 48kHz 2ch 96kbps | 39.400s |

- **关键工程发现**：`originVideoKey` 的 HTTP 响应头可能返回 **`Content-Type: application/octet-stream`**（非 `video/mp4`），正式接入时必须以 MP4 `ftyp` 魔数与 `ffprobe` 为准，不得因 MIME 为 `octet-stream` 误拒。另外，所有实测视频流均为**音视频已复用直连 MP4**，无需额外 DASH/HLS 混流即可直接播放。

#### 3) 实况照片（Live Photo）专项实测
- **样本**：`noteId=6aedf887000000002a0120d5`（`http://xhslink.com/o/8PkGCH285Sa`，标题《14号线导视图更新》）
- **页面解析耗时**：**541 ms**（HTTP 200，HTML 58,163 B）
- **真实资源模型确认**：小红书实况照片在 `imageList[i]` 中以**同对象双轨**形式表达：
  - 布尔标识：`imageList[i].livePhoto === true`
  - **静态原图轨**：通过 `imageList[i].fileId` 构造 `https://sns-img-bd.xhscdn.com/<fileId>`
    - 实测落盘：**9,548,638 B（9.11 MB）**，**5712×4284** JPEG（对比 `H5_DTL` 仅 1080×810 / 179 KB），**无水印**。
  - **动态视频轨**：通过 `imageList[i].stream.h264[0].masterUrl`（`streamType: 19`，`streamDesc: "WEB_LIVEPHOTO_19"`，`backupUrls` 位于 `sns-bak-v1.xhscdn.com`）
    - 实测落盘：**533,723 B（521 KB）**，MP4（`iso-bmff(isom)`）。
    - `ffprobe` 结果：`h264 (High)` **1440×1080**，**1.950s**，2,189 kbps，`yuvj420p`，`bt709`，**无音频轨（`audioChannels: 0`）**。
- **同源一致性核验**：使用随包 `ffmpeg` 从 `img_01_live_h264_0.mp4` 中段（`t=0.9s`）抽帧并与 5712×4284 静态原图进行人工视觉比对，确认两者为同一机位、同一时刻拍摄的北京地铁 14 号线站台导视图实况（动态帧可见站台乘客小幅移动），且**静态图与动态片段均无平台水印**。

#### 4) 多图与原图版本对比（含 4K 12 图壁纸 + 用户实测 6 图壁纸 + 5 图长正文）
- **样本 A（用户提供 App 分享文案）**：`noteId=6b0e3714000000002c01ed3b`（`https://xhslink.cn/o/27gx6tx9hLp`，标题《伪装学渣|高清壁纸存档》，6 图混合竖图/长图/横图/方图），纯 Go 耗时 **879 ms**，全部 6 图落盘校验通过。
- **样本 B（12 图 4K 高清壁纸）**：`noteId=6a1ed95000000000360188d1`（`http://xhslink.com/o/2L8cLIr8AEm`，标题《〔4k高清壁纸〕蔚蓝海岸》，12 图），纯 Go 耗时 **648 ms**，全部 12 图落盘校验通过。
- **样本 C（5 图长正文图文归档验证）**：`noteId=6afacd08000000002b01f391`（`https://xhslink.cn/o/80hyqh3GRmQ`，标题《又去体验10号线新车喽，乘客视觉说句真话》，320 字 + 5 图），纯 Go 耗时 **605 ms**。

**同一图片不同 CDN 变体实测对比**：

| 图片样本 | `H5_PRV`（缩略图） | `H5_DTL` / `img.url`（页面默认） | `ci.xiaohongshu.com` `?format/webp` | `ci.xiaohongshu.com` `?format/jpeg` | `ci.xiaohongshu.com` `?format/png` | **`sns-img-bd.xhscdn.com/<fileId>`（真原图）** |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| 实况静态图 (`6aedf887...` #1) | 240×180 JPEG (8 KB) | 1080×810 JPEG (176 KB) | 5712×4284 WebP (1.36 MB) | 5712×4284 JPEG (1.93 MB) | 5712×4284 PNG (18.75 MB) | **5712×4284 JPEG (9.11 MB，未重压缩)** |
| 4K 壁纸 (`6a1ed950...` #1) | 240×520 JPEG (9 KB) | 1080×2339 JPEG (376 KB) | 2416×5232 WebP (640 KB) | 2416×5232 JPEG (888 KB) | 2416×5232 PNG (10.54 MB) | **2416×5232 PNG (12.66 MB，保留原始 PNG)** |
| 用户壁纸 (`6b0e3714...` #1) | 240×357 JPEG (19 KB) | 1080×1608 JPEG (493 KB) | 2000×2978 WebP (698 KB) | 2000×2978 JPEG (933 KB) | 2000×2978 PNG (6.35 MB) | **2000×2978 JPEG (1.95 MB，未重压缩)** |
| 长正文图文 (`6afacd08...` #3) | — | 1080×589 JPEG (98 KB) | — | — | — | **2640×1440 PNG (3.80 MB，保留原始 PNG)** |

**结论**：
- 页面默认 `img.url` / `H5_DTL` 会被平台统一缩放到宽度 `1080px` 并有损压缩；
- **`https://sns-img-bd.xhscdn.com/<fileId>`** 可匿名直连取回**上传者原始格式（JPEG 或 PNG）与完整分辨率（最高实测 5712×4284），无平台水印且无二次重编码**；
- `ci.xiaohongshu.com/<fileId>?imageView2/format/<fmt>` 为服务端按需转码地址，适合作为格式转换备选或主节点失败时的 fallback。
- 个别视频封面（如 `6aecaf0e...`）JSON 声明 `2160×2880` 而实际图文件为 `1440×1920`，故下载后需读取真实图像头校验宽高与扩展名。

#### 5) 完整正文与独立 Markdown 归档验证
- 实测样本覆盖：541 字长教程（含编号列表、自然段落、Emoji `✨`、`#tag`）、320 字纯文字感想、App 表情标记（`[流汗R][海豚R]`）、小红书话题格式（`#伪装学渣[话题]#`）、以及**真实无标题笔记**（`title == ""`，3 条样本验证必须区分真实标题与由正文首句生成的回退标题）。
- **无截断 & 无评论混入**：`noteData.desc` 为完整作者正文，不包含任何评论区文本；评论数据位于独立字段，不会污染正文。
- **独立归档产物验证**：已针对 `6afacd08000000002b01f391` 在 `experiments/xiaohongshu/archive_sample/6afacd08000000002b01f391/` 下生成 `note.md`（1,561 B）及按原帖顺序落盘的 5 张原图 `assets/img_01.jpg` ~ `img_05.jpg`（其中 `img_03.png` 自动识别并保留原始 PNG 2640×1440 / 3.99 MB），验证标题、作者、发布/更新时间、自然段落与媒体顺序完全一致。

### B.3 多路线对照实测（4 条代表性样本）

| 对照路线 | 实况样本 (`6aedf887`) | 4K 12 图 (`6a1ed950`) | 长文视频 (`6aecaf0e`) | 长文 5 图 (`6afacd08`) | 平均解析耗时 |
| :--- | :---: | :---: | :---: | :---: | :---: |
| **纯 Go Mobile H5 SSR（短链匿名）** | **OK**（541ms，原图+实况 MP4） | **OK**（648ms，12 图原图） | **OK**（532ms，4K 60fps 原画+双流） | **OK**（605ms，5 图+完整正文） | **~580 ms** |
| **Desktop UA HTTP（短链/带 token 完整链）** | FAIL（跳 `/login`） | FAIL（跳 `/login`） | FAIL（跳 `/login`） | FAIL（跳 `/login`） | ~950 ms |
| **裸链接无 `xsec_token`（Mobile / Desktop）** | FAIL（`/404/sec_...`） | FAIL（`/404/sec_...`） | FAIL（`/404/sec_...`） | FAIL（`/404/sec_...`） | ~1,000 ms |
| **随包 `yt-dlp 2026.11.23`（短链）** | FAIL（`Unsupported URL`） | FAIL（`Unsupported URL`） | FAIL（`Unsupported URL`） | — | ~4,300 ms |
| **随包 `yt-dlp 2026.11.23`（已展开完整链）** | FAIL（无视频流） | FAIL（无视频流） | 部分 OK（仅 720×960，丢 4K 原画） | — | ~2,480 ms |
| **匿名 Playwright Chromium（Desktop）** | — | — | FAIL（携带游客 Cookie 仍跳 `/login`） | — | 冷启+加载 **~6,300 ms** |

---

## C. 能力矩阵

| 能力项 | 评估结论 | 实际证据与边界说明 |
| :--- | :---: | :--- |
| **普通图文** | **GO** | 15 条公开图文样本通过纯 Go Mobile H5 SSR 100% 解析成功，实际落盘通过魔数与 `PIL`/Go 图像校验，无水印。 |
| **原图** | **GO** | `sns-img-bd.xhscdn.com/<fileId>` 实测取回上传者原始格式（JPEG/PNG）及完整像素（最高实测 5712×4284 / 13.28 MB），远超页面默认 `H5_DTL` 1080px 缩略图。 |
| **多图** | **GO** | 实测 5 图、6 图（用户样本）、12 图（4K 壁纸）均完整按 `imageList` 顺序提取并逐一落盘，保留原始序号。 |
| **视频** | **GO** | 实测横屏 1080p HDR 杜比全景声与竖屏 4K 60fps 两条不同视频笔记，直连 MP4 音视频完整，`ffprobe` 校验通过，无需 mux。 |
| **多画质** | **GO** | 实测同一视频可同时提供 `originVideoKey` 原画流 + `video.media.stream.{h264,h265}` 多编码/多分辨率兼容流，清晰度与体积差异经 `ffprobe` 实证。 |
| **实况照片（Live Photo）** | **有限 GO** | **资源获取（A 静态图 / B 动态 MP4 / C 关联双轨）已实证可行**：在真实样本 `6aedf887000000002a0120d5` 上同时落盘 5712×4284 原图与 1440×1080 1.95s MP4 并视觉验证同源。**局限**：1) 仅验证了 1 条无音频单图实况样本，尚未验证含音频实况及「普通图+实况混排」样本；2) 本地查看器按住播放交互（D）与系统原生 Apple/Android Live Photo 封装（E）属后续独立呈现能力。 |
| **完整正文** | **GO** | 实测 541 字长文、320 字感想、无标题笔记、Emoji、话题标签（`#xxx[话题]#`）均从 `noteData.desc` 完整获取，无摘要截断，无评论混入。 |
| **图文归档** | **GO** | 已生成独立 `note.md` + `assets/` 归档验证正文、元数据与多图顺序；可直接映射至 MFetch 现有 `ArticleWork` 与 `ArchiveArticle`（TXT/Markdown/DOCX/EPUB）。 |
| **匿名访问** | **有限 GO** | 对**当前有效的官方分享短链**（`xhslink.com/o/`、`xhslink.cn/o/`）及**携带有效 `xsec_token` 的笔记链接**，纯 Go 移动端 H5 SSR 完全支持匿名访问；**但不支持**无 `xsec_token` 的裸链接、过期分享链、私密/仅登录可见笔记，以及作者主页/搜索页。 |
| **正常账号授权** | **尚未验证** | 已通过 Playwright 被动观测到官方网页登录入口 `/login` 的真实二维码接口（`/api/sns/web/v1/login/qrcode/create`、`/api/sns/web/v1/login/activate`）及会话 Cookie（`web_session`、`a1` 等），但发现其 API 受前端签名风控保护；本轮未接入用户真实账号验证登录态对裸链接或受限笔记的放行范围。 |

---

## D. 正式实施建议与 MFetch 正式集成预案

### D.1 候选技术路线 16 维度评估对比

| 评估维度 | 路线 A：纯 Go Mobile H5 SSR（推荐主路线） | 路线 B：正常账号 WebView 登录 + Cookie 抓取 | 路线 C：Playwright / 无头浏览器渲染 | 路线 D：随包 `yt-dlp` | 路线 E：第三方/自托管（如 `XHS-Downloader`） | 路线 F：纯 Go 主路线 + 可选 WebView 登录兜底（远期） |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| **图片支持** | 完整（原图 JPEG/PNG + 多图 + 备选转码） | 完整 | 完整 | 不支持 | 完整 | 完整 |
| **视频支持** | 完整（`originVideoKey` 原画 + 多编码流） | 完整 | 完整 | 仅带 token 视频（易失原画） | 完整 | 完整 |
| **实况照片支持** | 完整获取（静态原图 + 动态 MP4 双轨） | 完整获取 | 完整获取 | 不支持 | 完整获取 | 完整获取 |
| **完整正文支持** | 完整（标题/正文/时间/话题/无截断） | 完整 | 完整 | 不支持 | 完整 | 完整 |
| **匿名访问能力** | **强**（有效分享短链/带 `xsec_token` 链接零登录） | 无（依赖登录） | 弱（实测桌面游客 Cookie 仍跳 `/login`） | 弱（短链失败） | 中（底层同样依赖 SSR） | **强**（默认匿名，仅受限场景提示） |
| **登录需求** | V1 无需登录（依赖用户粘贴有效分享链） | 必须登录 | 桌面端仍需登录 | 否（但短链失败） | 可选 | V1 无需登录；V2 按需扩展 |
| **稳定性** | **高**（仅依赖官方 H5 分享页 SSR，无逆向签名） | 中（Cookie 会过期，且有账号风控风险） | 低（DOM/反爬检测敏感） | 低（不支持短链与图文） | 中（依赖上游更新） | **高** |
| **解析耗时** | **~0.5–0.9 s** | ~1–2 s（另加首次扫码） | **~5–8 s** | ~2.2–7 s | ~1–2 s（另加进程启动） | ~0.5–0.9 s |
| **下载完整性** | **高**（原图 + 原画直连 + 魔数/`ffprobe` 校验） | 高 | 高 | 仅标清/转码视频 | 高 | 高 |
| **外部依赖** | **零新增依赖**（仅 Go stdlib + 既有 FFmpeg） | Windows 依赖 WebView2；Android 需系统 WebView | 需捆绑 Chromium（150MB+） | 已有随包 `yt-dlp` | 需捆绑 Python + `curl_cffi` | V1 零新增依赖 |
| **程序体积** | **几乎零增量**（< 200 KB） | 增量小（复用现有 `WebViewLoginCoordinator`） | +150–300 MB | 无新增 | +80–150 MB | V1 < 200 KB |
| **维护成本** | **低**（仅维护 SSR JSON 字段与 CDN 白名单） | 中高（需维护登录态与账号安全策略） | 高 | 低（但能力严重不足） | 中高（跨语言进程管理 + 升级同步） | 低（按阶段演进） |
| **许可证** | **完全自主（项目自有许可）** | 完全自主 | Apache-2.0（Playwright） | Unlicense / GPLv3+ | **GPL-3.0（强传染风险）** | **完全自主** |
| **用户隐私** | **最优**（不收集账号凭证，不外传链接） | 需本地安全保管 Cookie | 较高本地缓存暴露面 | 优 | 优（本地）/ 差（第三方服务） | 优（凭证仅在用户主动授权时启用） |
| **Windows 适用性** | **原生适用** | 适用（可复用现有 WebView 登录） | 适用但过重 | 部分适用 | 较重 | 原生适用 |
| **Android ARM64 适用性** | **完全原生适用**（纯 Go、零 CGO、零外部二进制） | 需原生 Android WebView 桥接 | **不适用** | **不适用** | **不适用** | V1 完全原生适用 |

### D.2 推荐技术方案与 `04.2.E.1` 正式实施范围建议

- **推荐主路线**：**路线 A（纯 Go Mobile H5 SSR 原生解析器）**，架构上直接对齐 MFetch 现有的 `core/extractor/threads/` 纯 Go SSR 解析器。
- **不采用路线**：不采用 `yt-dlp` 作为小红书主方案（短链、图文、实况、正文、4K 原画均不满足）；不引入 Playwright / Python / `curl_cffi` / GPL-3.0 外部工具；V1 不强绑账号登录或逆向签名 API。
- **建议纳入 `04.2.E.1` 的核心能力**：
  1. **链接清洗与识别**：支持直接粘贴小红书 App 分享文案，自动提取 `xhslink.com/o/...`、`xhslink.cn/o/...`、`xiaohongshu.com/explore/...`、`xiaohongshu.com/discovery/item/...`；**严格保留 `xsec_token` 与 `xsec_source`**（不落盘至公开日志/归档源链中）。
  2. **普通图文 / 多图 / 真原图**：默认提供 `sns-img-bd.xhscdn.com/<fileId>` 原始无水印原图（自动识别真实 PNG/JPEG/WebP 魔数与宽高），并以 `ci.xiaohongshu.com` 或 `H5_DTL` 作为降级备选；支持与 `MediaCollectionGrid` 相同的全选/单项选择。
  3. **视频笔记与多画质选择**：同时暴露 `originVideoKey` 原画流（按实测支持 1080p HDR / 4K 60fps / 杜比全景声，`sns-video-bd` 为主、`sns-video-hw` 为备）及 `video.media.stream.{h264,h265}` 多画质兼容流；兼容 `Content-Type: application/octet-stream` 并通过 MP4 魔数校验。
  4. **实况照片（资源获取 V1）**：自动识别 `imageList[i].livePhoto === true` 且存在 `stream.*` 时，在 `MediaItems` 中以**成对相邻媒体项**暴露（`图 NN（原图）` 为 `MediaTypeImage`，`图 NN（实况动态）` 为 `MediaTypeVideo`），用户可单独下载静态原图、单独下载动态 MP4 或一键全选下载一组关联媒体，**无需破坏现有公共媒体契约**。
  5. **完整正文与图文归档**：填充 `MediaInfo.Article`（`ArticleWork`），保留标题（明确区分无标题笔记）、作者、发布/更新时间、话题标签与自然段落，**直接复用**现有 `core/media/article_archive.go` 导出 **TXT / Markdown（含本地 `assets/`） / DOCX / EPUB**。
  6. **明确清晰的错误分层**：区分「链接不含有效访问令牌（`xsec_token`）或已过期（`/404/sec_`）」「笔记不存在或已删除」「需要登录或触发安全验证（`/login`、`/captcha`）」「暂不支持的作者主页/合集链接」，给出可操作提示（例如提示从 App 重新复制分享链接）。

### D.3 MFetch 架构复用预案（基于源码核查）

已只读核查 `core/extractor/model.go`、`core/extractor/{threads,instagram,bluesky,tiktok}/`、`core/media/{sites,collection,article_archive}.go`、`core/auth/webview_login.go`、`frontend/src/components/media/{MediaCollectionGrid,ResourcePickerFrame}.vue`、`frontend/src/components/viewer/` 与 `frontend/src/assets/brands/index.ts`、`BrandIcon.vue`：

| 架构检查点 | 预案结论 | 具体复用与最小改动说明 |
| :--- | :--- | :--- |
| **是否需要新增 Extractor** | **是** | 新增 `core/extractor/xiaohongshu/` 包（参考 `core/extractor/threads/` 结构：URL 清洗与解析、Mobile H5 SSR 抓取与 JS `undefined` 规范化、媒体与原图/原画组装、CDN 白名单校验与下载器、`ArticleWork` 构建及单元测试）。在 `core/media/sites.go` 注册并加入 `IsCollectionSite`、`CleanSource`、`ValidateSelections`、`CollectionFetcher`、`ArticleImageDownloader`。 |
| **是否需要新增 `MediaType`** | **否（V1 不需要）** | 现有 `MediaTypeImage`、`MediaTypeVideo`、`MediaTypeDocument` 已完全覆盖普通图文、视频、纯正文及 V1 实况成对输出。不为尚未实现的原生 Live Photo 封装提前膨胀公共枚举。 |
| **实况照片能否通过现有契约表达** | **是（V1 资源获取层）** | 通过现有 `MediaItems` 的成对条目（同一 `Index` 或顺序编号，明确标题后缀 `原图` / `实况动态`，共享封面预览）即可零改动接入 `MediaCollectionGrid.vue` 实现单选与批量下载。未来若要做本地按住播放（D）或原生封装（E），再在独立阶段评估为 `MediaItem` 增加可选关联字段 `LiveGroupID`。 |
| **是否需要扩展 `ArticleWork`** | **否** | 现有 `ArticleWork` 字段（`ID`、`Kind`、`Title`、`Author`、`AuthorHandle`、`SourceURL`、`CoverURL`、`PublishedAt`、`UpdatedAt`、`WordCount`、`Paragraphs`、`Truncated`、`Complete`、`DefaultFormat`、`HTML`、`Images`）已完整覆盖小红书笔记正文、元数据与多图插图归档；`MediaCollectionGrid.vue` 已内置「媒体资源 / 正文归档」双模式切换条。注：视频/实况笔记归档时，正文文档仅嵌入静态封面/原图并附文字标注，不强行将 MP4 塞入 EPUB/DOCX。 |
| **是否需要额外运行组件** | **否** | 纯 Go 标准库 `net/http` + `golang.org/x/image/webp`（仓库已引入）+ 既有随包 FFmpeg，Windows 与 Android ARM64 均零新增二进制。 |
| **是否需要账号管理入口** | **V1 否；V2 可选** | V1 纯匿名支持所有有效分享短链与带 `xsec_token` 笔记链接，不新增登录 UI 与 Cookie 存储。若后续用户确有「解析无 `xsec_token` 桌面裸链 / 受限笔记」需求，可复用现有 `core/auth/webview_login.go` 的 `WebViewLoginCoordinator` 增加 `xiaohongshu: https://www.xiaohongshu.com/login` 隔离 WebView 登录（避免逆向签名接口）。 |
| **是否需要修改本地查看器** | **V1 否** | 现有 `LocalImageViewer.vue`、`LocalMediaPlayer.vue`、`LocalReader.vue` 已支持浏览落盘的 JPEG/PNG/WebP 原图、MP4 视频（含实况动态 MP4）与 Markdown/EPUB 归档。实况按住播放交互留待后续专项评估。 |
| **品牌图标方案** | **复用 `BrandIcon.vue` 图片模式** | 在 `04.2.E.1` 接入阶段采用真实小红书官方应用图标（风格对齐 `fanqie`/`baidu`/`xunlei` 的 `style: "image"` + `imageBackdrop: "full"`），并在 `frontend/src/assets/brands/index.ts` 与首页支持站点列表中登记。 |

---

## E. 尚未解决的问题（分类清单）

| 问题分类 | 具体事项 | 当前状态与后续处理建议 |
| :--- | :--- | :--- |
| **实际技术障碍** | 1) 无 `xsec_token` 的裸链接（`/explore/<id>`、`/discovery/item/<id>`）在匿名 HTTP 下 100% 跳转 `/404/sec_...` 或 `/404`；2) 桌面端 UA 匿名请求即使带有效 `xsec_token` 也跳转 `/login`；3) 匿名访问作者主页 `/user/profile/<uid>` 触发 `/login` 或 `/website-login/captcha`。 | 已明确边界：V1 仅采用 Mobile H5 SSR 支持有效分享短链/带令牌单帖，不尝试绕过门禁。 |
| **需要用户授权** | 正常登录账号（通过官方 WebView 扫码登录后获取 `web_session` 等 Cookie）是否能稳定放行裸链接、桌面端受限笔记或高画质流，以及长期使用的风控频率边界。 | 需在后续阶段经用户明确授权真实账号后单独验证，当前标记为「尚未验证」。 |
| **缺少测试样本** | 1) 含音频轨道的实况照片（本轮样本 `6aedf887` 的 `WEB_LIVEPHOTO_19` 轨为无声）；2) 同一笔记内「普通静态图 + 多张实况照片」混排样本；3) HEIC/AVIF 原图上传样本；4) 带 `@用户提及`（`atUserList` 非空）及超长万字图文笔记。 | 建议在 `04.2.E.1` 开发前由用户补充 1–2 条有声/混排实况分享链接以完善解析单测。 |
| **上游能力限制** | 1) 分享短链内嵌的 `xsec_token` 存在时效性，数月前旧链会失效返回 `/404/sec_`；2) 个别 CDN 节点（如 `sns-video-hw`）偶发读取超时；3) `originVideoKey` 的 `Content-Type` 可能为 `application/octet-stream` 且不保证永远开放无鉴权访问（需始终保留 `video.media.stream.*` 作为可靠回退）。 | 需在正式 extractor 中设计主备 CDN 切换、魔数校验及清晰的令牌过期提示。 |
| **工程成本** | 1) 在本地查看器实现类似 iOS/小红书 App 的「按住图片播放实况」交互（能力 D）；2) 生成 Apple Photos（HEIC+MOV 同 `ContentIdentifier`）或 Android Motion Photo（XMP 嵌入 MP4）原生相册识别文件（能力 E）。 | 明确与资源获取解耦，不阻塞 `04.2.E.1`；待 V1 稳定后再决定是否立项。 |
| **尚未充分研究** | 1) `video.mediaV2` 中发现的多语种外挂字幕（`.srt`）是否普遍存在及是否需要接入字幕下载；2) 长时间高频批量下载单 IP 下的限流阈值（429/验证码触发率）；3) WebView 登录态在 Android 端的 Cookie 桥接细节。 | 纳入 `04.2.E.1` 灰度观察或 `04.2.E.2` 专项评估，不提前下定论。 |
