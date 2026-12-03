# 03.8C.0 Instagram 原生解析验证

基线为 `28fa25b`。2026-12-03 在 Windows 上用相同网络、无既有 Instagram 登录会话的条件比较三种方案。选用公开帖子，解析结果与媒体文件验证分别记录。工具耗时为单次观察，Go 栏只计网络请求和 HTML 解析，另两栏还包含进程启动。

## 结论

推荐**方案 B**。Go 从公开落地页读取完整媒体集合，负责图片及通过验证的直连视频。高画质或仅分离轨道的公开视频按需复用现有 yt-dlp，并以父帖和媒体项身份限定。同一 Reel 的直连文件实测为 480×854，yt-dlp 指定的 DASH 轨实际为 720×1280。一条普通视频的原生直连两次 CDN 超时，yt-dlp 选择同帖的分离轨道后成功得到含音轨的 MP4。图片、轮播顺序和默认直连下载仍由 Go 统一处理。

## 复现

从仓库根目录运行，示例使用报告中的真实公开帖子。

```powershell
go test ./test/instagram-poc
go vet ./test/instagram-poc
go run ./test/instagram-poc 'https://www.instagram.com/p/C_dm5PsPFwc/?igsh=example'
go run ./test/instagram-poc -verify 1 'https://www.instagram.com/p/BqvsDleB3lV/'
go run ./test/instagram-poc -verify 3 'https://www.instagram.com/p/C_dm5PsPFwc/'
```

PoC 仅请求 HTTPS 帖子落地页，支持 `/p/`、`/reel/` 和历史 `/tv/`，清除分享参数和片段。解析目标 shortcode 对应的 `xig_polaris_media.if_not_gated_logged_out`，保留 caption、作者、帖子与子项 shortcode、顺序、页面声明尺寸、封面候选、直连候选和内嵌 DASH 的轨道摘要。报告隐藏完整 CDN URL、签名、Cookie 与清单地址。登录跳转、访问验证、HTTP 403、HTTP 429、网络超时和缺少公开负载分别报告，并在原接口限制处停止。

`-verify` 按原始帖子序号验证一个媒体项。它在临时目录中流式下载该项的候选文件，图片完整解码并记录实际格式和尺寸，视频使用项目现有 ffprobe 检查容器、分辨率、编码、音轨和时长。结果区分声明与实测，文件校验后清理。选择图片时优先保留原构图，再比较分辨率。无分辨率的 `video_versions` 不按其 `type` 数值冒充画质。DASH 清单在 PoC 中仅解析轨道元数据。

对照工具使用 [gallery-dl 1.32.21 官方 PyPI wheel](https://pypi.org/project/gallery-dl/1.32.21/)（SHA-256 `f3f3e62bf3863cae6e1635045748c50fc51d52c111ca64b068d618e9334e8811`）、项目锁定的 yt-dlp `2026.11.23` 和系统 ffprobe `8.1.2`。gallery-dl 只从实验目录的 wheel 运行，沿用测试机已有 Python 和 Requests。两工具都忽略用户配置，gallery-dl 使用实验缓存路径，yt-dlp 关闭 Cookie 和缓存。在项目根目录可以用以下元数据参数重放对照。工具原始 JSON 含签名地址，只在进程内筛选并记录摘要。

```powershell
$sample = 'https://www.instagram.com/p/C_dm5PsPFwc/'
python -m pip --isolated download --index-url https://pypi.org/simple --no-deps --only-binary ':all:' --dest notes/instagram-check 'gallery-dl==1.32.21'
$env:PYTHONPATH = (Resolve-Path 'notes/instagram-check/gallery_dl-1.32.21-py3-none-any.whl').Path
$cache = Join-Path (Resolve-Path 'notes/instagram-check').Path 'gallery-cache.sqlite3'
$gallery = python -m gallery_dl --config-ignore -o "cache.file=$cache" -o extractor.retries=0 -o extractor.timeout=12 --dump-json $sample | ConvertFrom-Json -NoEnumerate
$yt = & 'resources/windows-amd64/tools/yt-dlp/yt-dlp.exe' --ignore-config --no-cookies --no-cookies-from-browser --no-cache-dir --retries 0 --extractor-retries 0 --socket-timeout 12 --skip-download --dump-single-json $sample | ConvertFrom-Json
$yt.entries | Select-Object id, width, height, acodec
```

## 当前上游实现

| 项目 | 访问及媒体选择 |
| --- | --- |
| gallery-dl | 单帖走 REST 媒体详情，使用 `carousel_media` 原顺序、`image_versions2.candidates`、`video_versions` 并按配置处理 DASH。对照 wheel 使用 `/api/v1/media/{id}/info/`，本机匿名响应为 401。该结果限定于此版本和路径。 [Codeberg 主线](https://codeberg.org/mikf/gallery-dl/src/branch/master/gallery_dl/extractor/instagram.py) |
| Instaloader | 主线的匿名单帖路径从公开页面载入 Polaris 数据，检查未登录访问字段。已登录路径另取 Web API 数据，可使用 iPhone 结构中的图片规格。轮播保留原项身份和顺序。它比较视频直连候选的 HEAD 文件长度，长度本身只能代表字节数。本阶段将其作为源码参考。 [帖子解析](https://github.com/instaloader/instaloader/blob/master/instaloader/structures.py#L409) · [会话与响应处理](https://github.com/instaloader/instaloader/blob/master/instaloader/instaloadercontext.py#L460) |
| yt-dlp | 已登录时可查媒体详情 API。匿名分支可用页面公开节点，并处理 `video_versions` 和 `video_dash_manifest`。轮播返回的是视频导向的播放列表，图片项可能产生空位置及错误，且仍可返回可用视频项。 [Instagram 提取器](https://github.com/yt-dlp/yt-dlp/blob/master/yt_dlp/extractor/instagram.py#L150) |

## 相同样本的匿名解析

gallery-dl 的七个样本均在 JSON 中报告 HTTP 401，耗时 2.17–7.89 秒，未返回媒体。退出码为 0 仍须检查 JSON 错误记录。yt-dlp 的图片错误代表此运行方式未生成图片下载规格，混合轮播仍返回视频项。

| 公开样本 | Go 原生 | yt-dlp |
| --- | --- | --- |
| [单图 BqvsDleB3lV](https://www.instagram.com/p/BqvsDleB3lV/) | 1 图，2.12 秒 | 没有视频，5.83 秒 |
| [多图 BoHk1haB5tM](https://www.instagram.com/p/BoHk1haB5tM/) | 5 图，原顺序，2.07 秒 | 5 个位置均无视频规格，7.06 秒 |
| [普通视频 Bqxp0VSBgJg](https://www.instagram.com/p/Bqxp0VSBgJg/) | 1 视频，1.80 秒；有直连候选和分离轨道 | 返回同一 ID，含 H.264、AAC 分离轨，5.52 秒 |
| [Reel Chunk8-jurw](https://www.instagram.com/reel/Chunk8-jurw/) | 1 视频，1.48 秒；声明为无声 | 同一 ID，含 720×1280 视频轨，5.20 秒 |
| [混合轮播 C_dm5PsPFwc](https://www.instagram.com/p/C_dm5PsPFwc/) | 图片、图片、视频，1.58 秒 | 前两项缺少视频规格。第三项 `C_dm0B_v8rR` 与 Go 一致，5.17 秒 |
| [历史 /tv/ BkQjCfsBIzi](https://www.instagram.com/tv/BkQjCfsBIzi/) | 首次连接失败，复测 1 视频，2.06 秒 | 1 视频，含 640×1136 视频轨及音轨，5.16 秒 |
| [三图 C-Ii4TQMSEo](https://www.instagram.com/p/C-Ii4TQMSEo/) | 3 图，原顺序，1.48 秒 | 3 个位置均无视频规格，4.78 秒 |

真实混合轮播的父帖 shortcode 为 `C_dm5PsPFwc`，子项依次为 `C_dm5IFvDlR`、`C_dm5IOvfHp`、`C_dm0B_v8rR`。复取时身份与顺序一致。形似有效但无法解析的测试 shortcode 返回 HTTP 200 页面且缺少对应公开负载，记录为 `no_public_media`。未在七个有效样本中观察到公共页面登录跳转或 HTTP 429，这两条错误路径由离线测试覆盖。

## 文件实测

| 样本和方案 | 实际文件 |
| --- | --- |
| 单图 Go | 13 个候选均完整解码，最大原构图 JPEG 1080×1350、383,468 字节。同帖还有 1080×1080 的方形裁切。 |
| 三图首项 Go | 14 个候选均完整解码，最大原构图 JPEG 1440×1286、256,911 字节。 |
| 混合轮播第 3 项 Go | 直连 MP4 720×900，H.264 + AAC，25.61 秒，4,156,594 字节。保存直连结果可同时获得画面和声音。 |
| Reel Go | 直连 MP4 480×854，H.264，4.97 秒，918,120 字节，符合页面无声声明。 |
| Reel yt-dlp | 下载 `dash-841320813455671v` 后实测 MP4 720×1280，H.264，4.97 秒，1,949,801 字节，只有视频轨。 |
| 普通视频 Go | 两次直连请求均在 CDN 超时，页面仍能提供对应的 DASH 视频轨和音轨。该直连文件未通过完整下载验证。 |
| 普通视频 yt-dlp | 下载 `dash-24794973400089963v+dash-627855756208737a` 并合并，实测 MP4 640×640，H.264 + AAC，34.32 秒，6,190,916 字节。 |

上述 DASH 规格可在同一公开页面的内嵌 XML 中找到，清晰度和音轨结论来自实际下载及 ffprobe。本轮未对历史 `/tv/` 样本下载文件，也未验证跨地区、登录账号、私密内容或授权受限内容。

## 03.8C.1 最小范围

1. 将已验证的公开页面解析提取为 Go 站点适配器。已有 `MediaItem.ProgressiveStreams` 足以承载直连图片和完整 MP4。每个图片项保留最高可用的原构图，视频规格只显示已验证的实际尺寸。父帖 shortcode 作 `PostID`，子项 shortcode 作 `MediaID`。只有能够跨重新解析唯一确认的媒体规格才分配 `StreamKey`，用真实表示 ID 或可唯一复验的规格组合。签名 URL、列表序号和 `type=101/102/103` 单独使用都无法证明是同一规格。
2. 在桌面和 CLI 现有集合分支中显式识别 Instagram，保留 X 的 MP4 验证与 Bluesky 的 CID 校验。Instagram 分支复用流式下载、限额、原子发布和取消，在发布前按实际内容校验图片或预期视频轨。继续复用 `MediaCollectionGrid.vue`、独立历史和重试记录。在线预览增加精确的 Instagram CDN 地址与跳转校验，本地视频封面沿用公共 FFmpeg 兜底。
3. 只为直连不足的明确视频规格按需调用 `core/extractor/ytdlp`，忽略配置和账号状态。先绑定原父帖，要求 `entry.id` 与 Go 解析的子项 shortcode 唯一匹配，再在该项内选择视频和音频。混合轮播中这一匹配已实测，其他轮播尚需同样验证。遇到空项、重复 ID、表示过期或平台访问拒绝时报告原因。可复用现有下载器和 FFmpeg 无损封装。若要在界面展示分离轨道规格，增加最小的媒体项组合规格或按 `StreamKey` 关联的下载计划。现有单地址规格可以继续承载直连，无需迁移既有站点。
4. 登录暂列为后续条件。若确有授权需求，优先评估由用户在官方页面手动登录取得的 Web 会话（`sessionid` 等同站点会话字段），复用 WebView 登录协调、按站点和账号隔离的 CookieJar 与 DPAPI 凭证存储；CDN 媒体请求继续隔离凭证。该流程尚未实测。Meta 的 Instagram Login API 面向受授权的专业账号，oEmbed 的用途是呈现嵌入内容。 [Instagram Login](https://developers.facebook.com/documentation/instagram-platform/instagram-api-with-instagram-login) · [Meta oEmbed 使用范围](https://developers.facebook.com/documentation/instagram-platform/oembed)
