# Android 首次构建与真机验证

阶段 05.0，2026-12-11。基线 `b4179f98a674f4b3d48dc69d15c9a6fd2d8488cb`。

## 构建环境

Android 与 Windows 共用 Go 核心和 Vue 3、TypeScript、Reka UI 前端。复用 Go 1.27.4、MyGo Go 模块与 CLI 0.10.0、mygo-runtime 0.10.0、pnpm、JDK 17.0.18、现有 Android SDK 与 NDK r28c（28.2.13676358）。

MyGo 模板使用 compileSdk 和 targetSdk 36、minSdk 26、AGP 8.12.0、Gradle 8.14.3 与 Java 17。SDK 中已有 Platform 36、Platform 37.0 和 Build-Tools 36.0.0。首次运行由 Wrapper 下载 Gradle 8.14.3，AGP 自动补齐它默认请求的 Build-Tools 35.0.0。ADB 使用 SDK 自带的 35.0.2。

## 在 Windows 上构建

以下 PowerShell 命令从仓库根目录运行。环境变量作用于当前会话。

```powershell
$env:JAVA_HOME = 'C:\tool\Java\jdk-17.0.18'
$env:ANDROID_HOME = "$env:LOCALAPPDATA\Android\Sdk"
$env:ANDROID_SDK_ROOT = $env:ANDROID_HOME
$env:ANDROID_NDK_HOME = "$env:ANDROID_HOME\ndk\28.2.13676358"
$env:NDK_HOME = $env:ANDROID_NDK_HOME
$env:Path = "$env:JAVA_HOME\bin;$env:ANDROID_HOME\platform-tools;$env:ANDROID_HOME\cmdline-tools\latest\bin;$env:Path"
$Adb = "$env:ANDROID_HOME\platform-tools\adb.exe"

pnpm exec mygo doctor
pnpm exec mygo devices
& $Adb devices -l

New-Item -Type Directory -Path .mygo/android -Force | Out-Null
Copy-Item scripts/mygo-gradlew.bat .mygo/android/gradlew.bat
pnpm run mygo:dev -platform android
# 结束开发会话后，再构建独立安装包。
pnpm run mygo:build -platform android/arm64
```

- MyGo 0.10.0 在 Windows 上调用 `.mygo/android/gradlew.bat`，但它内嵌的工程只有 Unix 启动脚本。仓库中的批处理文件调用模板自带的 Wrapper JAR。保留 MyGo 版本和上游模板，生成目录仍然由 Git 忽略。
- 首次开发构建因批处理文件缺失退出。原会话随后误以为 Android 宿主已经存在，增量更新时报 `run-as: unknown package: com.media.fetcher.dev`。首次构建失败后应重新启动 `mygo dev`，让 CLI 重新构建和安装开发宿主。
- AGP 下载 Build-Tools 35.0.0 时进度延迟显示。安装完成可检查 `$env:ANDROID_HOME/build-tools/35.0.0/package.xml`。开发构建期间的 Vite 端口是 5173，强制终止 CLI 后需确认旧 Vite 进程已退出。
- 正式构建首次因 Google Maven 的 TLS 握手失败停在 `:app:checkReleaseDuplicateClasses`，缺少 `androidx.lifecycle:lifecycle-common:2.6.2` JAR。此次在忽略目录 `.mygo/android` 用临时 Gradle init script，把相应 Google Maven 依赖交由 `https://maven.aliyun.com/repository/google` 的 HTTPS 镜像解析，与 Maven Central 一起使用。通过 Wrapper 的 `--init-script` 参数传入，版本和仓库配置文件保持原样。

### Google Maven 连接失败时

仅在会话需要时将下面的内容保存为 `.mygo/android/google-mirror.init.gradle`。

```groovy
beforeSettings { settings ->
    [settings.pluginManagement.repositories, settings.dependencyResolutionManagement.repositories].each { repos ->
        repos.mavenCentral()
        repos.maven {
            name = 'Google Maven mirror'
            url = uri('https://maven.aliyun.com/repository/google')
            content {
                includeGroupByRegex('com[.]android([.].*)?')
                includeGroupByRegex('androidx([.].*)?')
                includeGroupByRegex('com[.]google[.]android([.].*)?')
                includeGroupByRegex('com[.]google[.]testing[.]platform([.].*)?')
            }
        }
    }
}
```

```powershell
(Get-Content scripts/mygo-gradlew.bat -Raw).Replace(
    'GradleWrapperMain %*',
    'GradleWrapperMain --init-script "%~dp0google-mirror.init.gradle" %*'
) | Set-Content -Encoding ascii .mygo/android/gradlew.bat
pnpm run mygo:build -platform android/arm64
```

## 源码适配

- MyGo 把应用的 `filesDir` 设为 Go 的 `HOME`。Android 首次下载会创建 `$HOME/Downloads`，任务工作目录和历史仍使用 `$HOME/.media-fetcher/downloads`。下载目标需要位于私有下载目录内。路径检查拒绝越界和私有目录内的符号链接。
- Android 使用 MyGo 提供的 `https://mfetchmedia.localhost` 映射展示已下载文件，继续使用当前历史关联、查看会话和文件身份检查。
- REDMI 的 shell 测试环境拒绝用硬链接发布原图。Android 的 `fsutil` 使用同目录 `renameat2(RENAME_NOREPLACE)` 原子发布，保留同名避让和现有文件，替换操作继续使用系统 `rename`。
- Android 文件操作保留应用内查看，系统回收站和外部目录选择暂不可用。
- 真机首屏出现页面横向滚动条。首页在 600 CSS 像素及以下将内边距计入容器宽度，并允许链接输入框收缩以保留操作按钮空间。

## APK 与设备

| 项目 | 结果 |
| --- | --- |
| APK | `build/android/mfetch-1.0.0.apk`，24,340,204 字节（23.2 MiB） |
| AAB | `build/android/mfetch-1.0.0.aab`，10,583,785 字节 |
| 包名与版本 | `com.media.fetcher`，1.0.0，versionCode 10000 |
| SDK | min 26，target 36 |
| ABI | `arm64-v8a`，APK 内仅有 `lib/arm64-v8a/libmygoapp.so` |
| 签名 | `apksigner` 验证通过，使用 Android Debug 证书与 APK Signature Scheme v2 |
| APK SHA-256 | `397eab07d9c5f085e7e71c7801a39c7f3d45edd3b65cf5353fa735ce45ed2138` |
| 测试设备 | REDMI K80 Pro，型号 24122RKC7C，Android 16 / API 36，`arm64-v8a` |
| WebView | `com.google.android.webview` 157.0.8103.50 |

首次安装曾收到 `INSTALL_FAILED_USER_RESTRICTED`，点击曾收到 `INJECT_EVENTS` 权限错误。设备授权后，`adb install -r` 首次安装和后续覆盖安装都成功，`am start -W` 报告冷启动成功。应用日志确认已加载 ARM64 Go 共享库及 Android WebView，系统托盘不可用时降级运行。

真机实测四组分类标签包含共 17 个入口。设置页读取 Go 返回的 `/data/user/0/com.media.fetcher/files/Downloads`，验证了 Go IPC。深色主题可切换。链接输入框能调起系统键盘，系统返回可收起键盘。宽度修复版上横向划动前后输入框边界一致，首页横向滚动条消失。

图片界面流程在链接输入后因 MFetch 离开前台中断。应用内预览、下载历史、WebView 图片查看和单实例行为仍需完成验收。首页截图需要在输入框清空后重新留档。

## 真机 Go 后端验证

在 REDMI K80 Pro 上通过 SDK ADB 运行同一份 Go 后端编译出的 ARM64 测试程序。测试进程使用设备临时目录模拟 `HOME`，并关闭系统下载通知，测试结束后清理文件。

- 首先尝试 ESA Space Science 的公开 Bluesky 图帖，手机网络连接 Bluesky API 超时。随后使用项目已有的公开 [LOFTER 样本](https://duzou85951.lofter.com/post/4d0c4f36_2bf8c0ca0)，通过现有接口完成链接解析、预览、原图下载、文件落盘和下载历史读取。原图为 4,551,027 字节的 JPEG。
- `OpenLocalView` 成功创建图片会话并返回 Android HTTPS 映射地址。APK 还需实测 WebView 对该会话的加载和显示。
- `TestAndroidPrivateDownloadDirectory` 在设备上通过，覆盖默认目录创建、越界路径和符号链接。七项文件发布测试通过，覆盖并发同名任务、保留既有文件、失败和取消。
- ZIP 测试在设备上通过，覆盖浏览、选择性解压、加密、GBK 文件名和分卷。普通直连 MP4、Markdown 和 EPUB 的 Android 应用内流程待验证。

## Windows 回归

- `CGO_ENABLED=0 go build -p 2 ./...`、`go test -p 2 ./...` 和 9 项前端契约测试通过。第一次 Go 全量测试出现一项 Twitter 批次时序断言失败，单独重跑及限并发全量重跑均已通过。
- `go vet ./...` 仍报告 `internal/desktop/recycle_sink_windows.go` 中 5 处既有 `unsafe.Pointer` 诊断。

## 后续适配

1. 评估 MyGo Secrets 与 Android Keystore，接入现有凭证接口后做账号隔离和删除测试。当前 Android 使用拒绝写入的占位 Vault。
2. 使用私有目录存储任务产物，再按需通过 MediaStore、SAF 或系统分享菜单导出。使用 SAF 时保存 URI 授权并考虑其失效情况。
3. 根据持续下载需求评估前台服务、通知权限、进程回收后的队列恢复，以及安卓分享菜单入口。
4. 先确认可发行的 ARM64 FFmpeg、ffprobe 和可用编解码器，再评估 yt-dlp 依赖的 Python、Node.js 运行环境。按能力检测结果启用对应入口。
5. 用真机数据检查 WebView 渲染、滚动和播放性能，随后完善 safe-area、键盘避让、返回行为及触控手势。
