# 本地开发

项目基于 Go 1.27.4、MyGo 0.10 和 Vue 3。当前桌面开发目标为 Windows amd64。使用 Node.js 22.x 和 pnpm 11.x。完整媒体测试需要 FFmpeg 和 ffprobe。YouTube 和 X 解析需要 yt-dlp，YouTube 还需要可用的 JavaScript 运行时。

## 常用命令

在仓库根目录执行。

```bash
pnpm install --frozen-lockfile
pnpm run mygo:dev
pnpm run mygo:generate
pnpm run mygo:build
pnpm run release:windows
```

修改 Go 桌面服务的 IPC 接口后，通过 `mygo:generate` 更新 `frontend/src/mygo.ts`。普通构建输出在 `build/windows-amd64/`。完整发布脚本校验并打包随附组件，生成安装器、便携 ZIP 和 `SHA256SUMS.txt`，输出到 `dist/windows-amd64/`。

## 自动化测试

```bash
go test -count=1 ./...
pnpm run test:downloads
pnpm run test:youtube
pnpm run test:credentials
pnpm run test:preferences
pnpm run test:runtime
pnpm run test:clipboard
pnpm run test:lifecycle
pnpm run test:creative-logo
pnpm run test:creative-logo:pkg
pnpm run build
```

## 运行组件

Windows 发布包随附 FFmpeg、ffprobe、yt-dlp 和 Deno。构建脚本和[第三方声明](../THIRD_PARTY_NOTICES.md)记录对应版本。

Go CLI 与桌面端共用 `core/runtime` 工具发现核心，统一按以下顺序解析：

1. **用户显式配置或环境变量覆盖**（`MEDIA_FETCHER_FFMPEG_PATH` / `MEDIA_FETCHER_FFPROBE_PATH` / `MEDIA_FETCHER_YTDLP_PATH` / `MEDIA_FETCHER_JS_RUNTIME_PATH` / `MEDIA_FETCHER_JS_RUNTIME`；显式路径无效时直接明确报错，绝不静默切换其他工具）
2. **安装包随附组件目录**（`<exeDir>\tools\`；FFmpeg 与 ffprobe 强制同目录配对发现，避免混用随包版本与系统版本）
3. **应用专用工具目录**（`%APPDATA%\media-fetcher\tools\`）
4. **系统 `PATH`**（普通源码开发无需强制下载完整随包组件，可直接复用本机 `PATH` 中的工具）

凭证由 Windows DPAPI 保护，各平台账号和匿名会话分别管理。历史、队列和缩略图位于 `%APPDATA%\media-fetcher\downloads\`，加密凭证位于 `%APPDATA%\media-fetcher\credentials\`。

## 项目架构

| 目录 | 职责 |
| --- | --- |
| `cmd/media-fetcher-app` | MyGo 桌面入口 |
| `cmd/media-fetcher-cli` | [命令行入口](cli.md) |
| `core` | 平台解析、账号会话、下载与封装、运行组件发现 |
| `internal/desktop` | IPC、任务队列、文件和历史管理、本地查看 |
| `pkg` | 文件发布、网络安全、Cookie 与凭证存储 |
| `frontend/src` | Vue 页面、组件和 IPC 调用 |
| `scripts`、`packaging` | Windows 构建、安装器及随附组件 |

Vue 通过 MyGo IPC 调用 Go 桌面服务，桌面端与 CLI 共用媒体核心。
