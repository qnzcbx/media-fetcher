# 05.1 跨平台应用服务与移动端验收

基线 `86235c5775be26f7e9b71b975d6d0ec24baa884e`。

## 应用服务与 IPC

- 应用入口使用 `internal/app.AppService` 和 `NewAppService`。账号、解析、下载队列、历史、文件管理和阅读器仍由这一套 Go 服务提供。
- 通过 `pnpm run mygo:generate` 重新生成 `frontend/src/mygo.ts`。Vue、前端契约测试、浏览器测试的 IPC 模拟和 README 素材脚本使用同一个服务名。
- `GetPlatformCapabilities` 提供窗口、外部文件、回收站、凭证持久化和前台剪贴板限制。Android 设置隐藏窗口关闭策略和外部目录操作，下载管理可移除记录并保留文件。默认下载目录仍在应用私有空间内。
- Android 手动粘贴保留标题、链接、提取码之间的分隔，自动识别仅在应用前台尝试读取剪贴板。现有 Vault 拒绝明文持久化，未接入安全存储的平台不开放扫码登录入口。
- Android 的 yt-dlp、JavaScript 运行时和 FFmpeg / ffprobe 报告「尚未适配」。Windows 继续区分组件缺失、配置无效和执行失败。纯 Go 图片下载、历史、阅读器和 ZIP 功能独立于这些外部工具。

## 移动分享入口核对

前端和 Go 使用同一份 17 站分享样本进行路由回归。CLI 的解析和下载命令接受整段分享文案。Bilibili 与 Instagram 的短链只跟随白名单内站点跳转，小红书继续使用现有短链解析器和笔记访问控制。

| 站点 | 已核对的入口 |
| --- | --- |
| Bilibili | 新增 `b23.tv/<短码>`，展开到 BV 或番剧；已有视频和番剧直链。保留跳转的分 P，短链显式 `p` 优先。实测任务样本解析为 `BV1HWCtzkEzD`。 |
| YouTube | 已有 `youtu.be`、移动端视频和 Shorts。 |
| X | 已有 `x.com`、`twitter.com`、移动站状态链接及文章入口。 |
| Bluesky | 已有 `bsky.app` 帖子及 `at://` 帖子地址。 |
| Instagram | 新增 `/share/<短码>`、`/share/p/<短码>`、`/share/reel/<短码>`，保留已有帖子和 Reel 路径。实测一个公开分享地址返回站内 Reel 跳转。目标帖子访问仍受 Instagram 的公开访问条件限制。 |
| Threads | 已有帖子、`/t/` 和 `/share/`。 |
| TikTok | 已有 `vm.tiktok.com`、`vt.tiktok.com` 和 `/t/`。 |
| Pinterest | 已有 `pin.it` 和地区站点 Pin 链接。 |
| 小红书 | `xhslink.com`、`xhslink.cn` 新增 `/a/`，保留 `/o/`、笔记长链及必要访问参数。公开旧短链样本在当前网络返回首页，笔记落地由固定响应回归覆盖。 |
| LOFTER | 已有作品和合集的 HTTP(S) 分享入口。 |
| 番茄小说 | 已有 `/page/` 书目、`/reader/` 章节入口。 |
| 晋江文学城 | 已有桌面 `onebook.php`、移动 `/book2/`。 |
| 起点中文网 | 已有移动书目、目录及章节链接。 |
| QQ 阅读 | 已有移动书目、章节和 `ubook.qq.com/5/intro.html` 分享入口。 |
| 夸克网盘 | 已有 `pan.quark.cn/s/`。 |
| 百度网盘 | 已有 `/s/1…` 与 `/share/init?surl=…`。 |
| 迅雷云盘 | 已有 `pan.xunlei.com/s/`。 |

三家网盘保留 URL 的 `pwd` 或文案中明确标识的提取码，显式传入的提取码优先。多链接文案只使用选中 URL 自身的 `pwd`。剪贴板自动识别遇到多个不同资源时等待用户选择。

## 电脑端业务验证与手机待验收项

- Windows CLI 实际解析了任务给出的 B 站分享文案，用 05.0 的公开 LOFTER 样本下载两张 JPEG（4,551,027 字节和 4,302,744 字节），并导出一份带两个图像资源的 Markdown。
- 固定响应覆盖短链失效、网络错误、无效跳转、跳转次数和分 P。应用服务测试涵盖目录校验、本地图片和文档会话、资源范围及权限失效。
- 本轮执行时 SDK ADB 未列出手机。旧版本在 REDMI K80 Pro 的安装和 Go 后端验证见 [05.0 记录](android-bringup.md)。
- 新 APK 待验收的手机流程包括手动与系统粘贴、剪贴板回到前台、Go IPC、图片预览与队列、私有目录落盘、重启后历史、`https://mfetchmedia.localhost` 图片显示和应用内文档阅读。

## 构建与回归

- `pnpm run mygo:build -platform android/arm64` 通过，Android ARM64 应用服务测试程序已通过交叉编译。[复用的 05.0 工具链与 Gradle Wrapper](android-bringup.md#在-windows-上构建)
- APK 位于 `build/android/mfetch-1.0.0.apk`，24,328,524 字节（23.2 MiB）。包名 `com.media.fetcher`，versionCode 10000，minSdk 26，targetSdk 36，原生库 ABI 仅 `arm64-v8a`。
- APK 通过 `apksigner verify` 和 16 KiB 对齐检查，使用与 05.0 相同的 Android Debug 证书。APK SHA-256 为 `ed7ef9a5757262a42a860ca26212ef6ca365fe59524bba990fe0024b11a675e7`。
- `go test -p 2 ./...`、`pnpm run build`、9 项前端契约测试，以及 Windows `CGO_ENABLED=0 go build -p 2 ./...` 通过。Windows 可执行文件和安装器统一输出到 `build/windows-amd64/`。
- `go vet -p 2 ./...` 仍报告迁移后的 `internal/app/recycle_sink_windows.go` 中 5 处既有的 `unsafe.Pointer` 诊断。

## 后续

优先在同签名手机上覆盖安装，分别用 B 站分享文案和已验证的 LOFTER 图文走一遍应用内流程。确认手机端闭环后，再分别安排 Keystore、外部工具和文件导出适配。
