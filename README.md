# Media Fetcher（MFetch）

MFetch 是一款多平台媒体下载与本地资源管理工具，支持视频、音频、图片和文章的解析、下载、归档与查看。

**Windows amd64** · Go · MyGo · Vue 3

## 应用截图

| 首页 | 资源选择 |
| --- | --- |
| ![MFetch 首页](docs/screenshots/home-dark.png) | ![选择视频和音轨](docs/screenshots/resource-picker-light.png) |

![我的下载](docs/screenshots/downloads-light.png)

## 核心功能

- 粘贴链接或分享文案，解析并下载九个平台的媒体与文学资源。
- 按可用规格选择画质、编码与音轨，支持单独提取视频或音频，以及无损封装。
- 多任务排队与并发下载，支持暂停、继续、断点续传和可选限速。
- 归档番茄小说与晋江文学城官方公开可访问章节、LOFTER 单篇文章和合集，以及本地 JSON 书源作品（内置开箱即用的文学搜索渠道用于按需查找备选来源，并支持在设置中管理内置与自定义书源），导出 TXT、Markdown、DOCX 或 EPUB，支持选章与章节级恢复，本地阅读器保存阅读位置。
- 在应用内播放已下载的视频和音频、查看图片与动图、阅读已归档文档。
- 管理下载历史和本地文件，支持浅色、深色与跟随系统主题。

## 支持平台

| 平台 | 可下载内容 | 使用限制 |
| --- | --- | --- |
| YouTube | 公开单视频和 Shorts，可选视频轨与音轨 | 使用匿名模式。播放列表、直播及登录后可见内容暂不支持 |
| Bilibili | 普通视频、分 P 和番剧，可选视频轨与音轨 | 可扫码登录，画质取决于当前账号的访问权限 |
| X（Twitter） | 公开帖子的直连 MP4、无声动图和多媒体资源 | 静态图片和直播暂不支持 |
| Bluesky | 公开帖子的图片、图集、视频和部分动图 | 仅有 HLS 的视频暂不支持。引用帖的媒体请打开原帖 |
| Instagram | 公开帖子和 Reels 的图片、视频与轮播 | Stories、登录后可见内容和主页批量下载暂不支持 |
| TikTok | 国际版公开单帖的视频与图片轮播 | 仅处理公开内容，保留原有水印 |
| LOFTER | 公开图片、图文文章与合集 | 合集最多 500 篇，可分别保存或按原顺序合并 |
| 番茄小说 | 官网作品页与章节页识别、完整目录与官方公开免费章节归档 | 仅归档官方公开可访问章节；锁定、付费及状态未知章节在目录中标示且不绕过 |
| 晋江文学城 | 桌面及移动作品页与章节页识别、完整分卷目录与公开免费章节归档（含作者有话说） | 仅归档匿名公开可访问免费章节；VIP 付费章、锁章及状态未知章节在目录中标示且不绕过 |

## 下载与安装

[GitHub Releases](https://github.com/qnzcbx/media-fetcher/releases) 目前没有公开版本。现在可以按照[本地开发指南](docs/development.md)从源码构建 Windows 程序。

发布后，安装版可按向导安装并创建快捷方式，便携版可解压后直接打开 `MFetch.exe`。运行桌面程序需要 Microsoft Edge WebView2。未签名的构建可能触发 SmartScreen 提示。从 Release 获取安装包或 ZIP 时，可用 PowerShell 的 `Get-FileHash -Algorithm SHA256` 对照同一版本的 `SHA256SUMS.txt`。

## 快速使用

1. 打开 MFetch，粘贴媒体链接或分享文案。
2. 解析后选择资源、画质、音轨或归档格式，再加入下载队列。
3. 在「我的下载」查看进度，暂停或继续任务，也可直接打开已完成的文件。
4. 在设置中更改下载目录、并发数或限速。带宽默认不限速。

如需使用 Bilibili 账号可访问的媒体规格，先在应用中扫码登录。Windows 上保存的账号凭证由 DPAPI 加密，各账号与匿名会话分别管理。

## CLI 与本地开发

在源码目录解析一个公开链接。

```bash
go run ./cmd/media-fetcher-cli extract "https://www.youtube.com/watch?v=jNQXAC9IVRw"
```

- [CLI 参数与使用示例](docs/cli.md)
- [本地开发、构建与运行组件](docs/development.md)
- [电子书验证记录](docs/ebook-validation.md)

## Roadmap

- 运行组件管理与更新。
- HLS 和 DASH Manifest 下载。
- 浏览器辅助解析。
- 跨平台桌面适配。

## 第三方声明与使用边界

请仅下载你有权访问和保存的内容，并遵守适用法律及平台条款。MFetch 的使用范围为当前具备访问权限的媒体，受 DRM 保护的内容暂不支持。

仓库目前未声明项目整体许可证。随附工具和品牌图标分别适用各自的许可，详见[第三方声明](THIRD_PARTY_NOTICES.md)及[许可证目录](licenses/README.md)。
