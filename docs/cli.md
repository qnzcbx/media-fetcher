# 命令行使用

CLI 与桌面端共用七站装配、媒体下载、封装和不可覆盖发布。同名文件自动顺延。批次部分成功时，CLI 保留已发布文件、列出成功与失败数并返回非零退出码。可在仓库根目录通过 `go run ./cmd/media-fetcher-cli` 或编译后的 `media-fetcher-cli` 运行：

Bilibili 和 YouTube 单视频可加上 `-resume` 保留可验证的轨道断点。中断后在相同输出位置重跑同一命令。指定轨道键可以固定已选规格。

LOFTER 专用参数为 `-format txt|md|docx|epub|images`、`-save separate|merge` 和 `-works 1,3,5`。参数放在链接前，作品序号从 1 开始，输出保持合集原序。普通图片帖省略格式时下载原图，文章和分别保存的合集默认导出 Markdown，合并合集默认导出 EPUB。图片合集按作品分别保存。合并 EPUB 可加 `-resume`，在同一输出位置重跑相同命令时沿用首次选择的作品并复用完整章节。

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

## 参数参考

参数放在链接之前。运行 `go run ./cmd/media-fetcher-cli help` 查看命令列表，运行 `go run ./cmd/media-fetcher-cli download -help` 查看下载参数。

| 参数 | 用途 |
| --- | --- |
| `-output` | 输出目录，默认当前目录 |
| `-account`、`-require-auth` | 指定账号或要求使用有效登录凭证，适用于解析与下载 |
| `-media` | 多媒体帖的资源序号，从 1 开始。X 多资源帖需选定一项，也可使用帖子链接的 `/video/N` |
| `-video`、`-audio` | 从 0 开始选择轨道 |
| `-video-key`、`-audio-key` | 使用解析结果中的轨道键精确选择规格 |
| `-video-only`、`-audio-only` | 仅下载指定类型的轨道 |
| `-audio-format` | 音频输出，支持 `original`、`m4a`、`mp3` |
| `-resume` | 保留 Bilibili 或 YouTube 单视频的可验证断点，使用同一命令继续 |
| `-format`、`-save`、`-works` | 选择 LOFTER 导出格式、分别保存或合并，以及合集作品序号 |

[本地开发与运行组件](development.md)
