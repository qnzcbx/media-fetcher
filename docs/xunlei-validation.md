# 迅雷云盘原生接入、品牌图标统一与 CI 修复验证记录（Stage 04.2.D）

> 验证日期：2026-12-07  
> 阶段编号：Stage 04.2.D  
> 对比基线：`8d6d058047f6ae116c3273a76c3d1ee77b5c2788`（`MFetch.exe` = `21,913,600` 字节 / `20.9 MB`，安装包 = `101.7 MB`）

---

## 一、GitHub Actions 7Z CI 失败根因与修复验证（§3）

1. **失败根因**：原 `core/archive/archive_test.go` 中的 `TestSevenZipRealAndSplitVolumes` 在测试运行时调用宿主机 Windows 系统自带 `tar.exe --format 7zip` 现场打包 `.7z`。GitHub Actions Windows Runner 的系统 `tar.exe`（libarchive）在创建 7z 归档时触发内存访问冲突崩溃（`exit status 0xc0000005`），导致 CI 失败。
2. **修复方案**：
   - 彻底移除测试运行时对系统 `tar.exe` 的调用，改用仓库内确定性、真实、体积极小的 7z 样本 [`core/archive/testdata/sample.7z`](../core/archive/testdata/sample.7z)（`382` 字节，SHA-256 `17c282b72b47511b3fe609c6f4ce2fddfd8a82898ace1ccb5a62d2b05b4ae80c`）。
   - 单测完整校验固定样本 SHA-256、解压中文嵌套目录 `中文目录/nested/data.bin`（`104,000` 字节）与 `empty.txt`（`0` 字节）、3 分卷（`.7z.001`/`.7z.002`/`.7z.003`）零拷贝读取解压、删除中间卷 `.7z.002` 后的精确缺卷诊断（`MissingVolumes: ["split.7z.002"]` 与 `ErrMissingVolume`），以及上游官方 `bodgit/sevenzip` 的 `aes7z.7z` 加密样本校验。
   - 已同步记录生成方式与校验值到 [`docs/archive-validation.md`](archive-validation.md)。
3. **验证边界**：本地 `go test -count=1 ./core/archive/...` 已通过；**远程 GitHub Actions CI 需待用户推送代码后触发在线验证（本轮未推送）**。

---

## 二、百度网盘收口核查与文档脱敏（§4）

- 核查基线提交 `8d6d058` 中 [`core/extractor/baidu/`](../core/extractor/baidu/)、[`core/auth/baidu_qrcode.go`](../core/auth/baidu_qrcode.go) 及桌面端/前端链路，未发现明显协议缺陷或功能回归，按任务书要求未重写百度逻辑。
- 已完成 [`docs/baidu-validation.md`](baidu-validation.md) 脱敏：移除真实百度账号 ID、真实分享短链、真实提取码与具体分享作品标题，改为占位说明；未重写 Git 历史。

---

## 三、迅雷云盘参考项目审查结论（§5）

- 审查参考仓库：
  - `JcEvoX/CloudSearch`（commit `66a175b172ac3620a5e1baa07035fecedd7502b7`，`AGPL-3.0`）
  - `OpenListTeam/OpenList`（commit `ef02ff04f740cbf2811d25698e5442d9ddf8d105`，`AGPL-3.0`）
- **合规声明**：仅用于了解迅雷官方域名、接口语义与认证机制，**未复制任何 AGPL 源码、实现代码或注释**；本项目迅雷认证与提取器全部为独立编写的纯 Go 原生代码。
- **关键架构事实**：
  - 公开分享接口位于 `https://api-pan.xunlei.com/drive/v1/share` 与 `/drive/v1/share/detail`。
  - 认证与安全令牌接口位于 `https://xluser-ssl.xunlei.com`（OAuth2 Bearer `access_token` + `refresh_token` + `X-Captcha-Token` + `X-Device-Id` + `X-Client-Id` + `X-Client-Version`）。
  - 下载链路为标准官方临时转存流程：创建独立临时目录（`POST /drive/v1/files`）→ 转存目标文件（`POST /drive/v1/share/restore`）→ 获取直链（`GET /drive/v1/files/<id>`）→ 完成后清理本次临时目录（`POST /drive/v1/files:batchDelete`）。

---

## 四、迅雷云盘实网可行性探测与结论（§6）

- **总体结论**：**有限 GO**（官方纯 HTTP 扫码登录与 `captcha_token` 初始化已实网验证可行，已完整实现纯 Go 提取器、桌面端/CLI/前端全链路及受控契约测试；因本机无个人迅雷账号扫码，真实登录后的分享目录/转存/实文件下载待用户实机扫码验收）。
- **实网在线探测结果（2026-12-07）**：
  1. `POST https://xluser-ssl.xunlei.com/v1/auth/device/code`（官方账号中心扫码客户端 `client_id: "XW5SkOhLDjnOZP7J"`, `scope: ""`）：实网返回 `HTTP 200`，签发 `device_code`、`user_code`、`expires_in: 120`、`interval: 2`、授权范围 `user pan profile offline` 以及官方短链 `short_uri_complete`（302 跳转至有效的 `https://i.xunlei.com/center/account/personal/qrcode-login/`，实测 HTTP `200`；此前使用 `Xqp0kJBXWhwaTpB6` 直接申请设备码会跳往已废弃的 `/__/auth/device/` 返回 nginx 404，已按实机反馈修复，并在扫码确认后通过官方 OAuth2 PKCE `/v1/user/authorize` + `/v1/auth/token` 自动换取 `Xqp0kJBXWhwaTpB6` 云盘令牌）。
  2. `POST https://xluser-ssl.xunlei.com/v1/auth/token`（`grant_type: "urn:ietf:params:oauth:grant-type:device_code"`）：实网返回 `HTTP 400` `{"error":"authorization_pending","error_code":4050}`，符合标准 RFC 8628 设备码轮询状态机。
  3. `POST https://xluser-ssl.xunlei.com/v1/shield/captcha/init`（`client_id: "Xqp0kJBXWhwaTpB6"`）：实网返回 `HTTP 200` 与有效 `captcha_token`（`expires_in: 300`），未触发人工校验挑战。
  4. 匿名访问 `GET https://api-pan.xunlei.com/drive/v1/share`、`/drive/v1/about`、`GET https://xluser-ssl.xunlei.com/v1/user/me`：实网确认分别返回 `400 captcha_invalid` / `401 unauthenticated`；即迅雷云盘**不支持匿名浏览或下载分享，必须登录官方迅雷账号**。

---

## 五、迅雷官方登录接入与安全边界（§8、§12）

- **登录方式**：纯 Go 官方 OAuth2 设备码扫码登录（[`core/auth/xunlei_qrcode.go`](../core/auth/xunlei_qrcode.go)），零浏览器运行时、零 CGO、兼容 Windows 桌面端、CLI（`media-fetcher-cli xunlei-qr`）与 Android ARM64。
- **加密存储与防明文泄露**：
  - `access_token`、`refresh_token`、`captcha_token`、`device_id`、`client_id`、`client_version` 均存储在 `CredentialService` 的加密 `PersistentCookieJar`（Windows DPAPI Vault 加密 `.cred` 文件）中，绑定内部虚拟键 `https://xunlei.mfetch.internal/`，**绝不写入明文 `accounts_meta.json`**，也**永远不会作为 HTTP Cookie 发往任何外部主机**。
  - `accounts_meta.json` 仅保存非敏感元数据（`login_method`、`client_id`、`device_id`）。
- **域名隔离与续期边界**：
  - `core/auth/service.go` 为 `"xunlei"` 配置严格受信任域白名单（`xunlei.com`、`sandai.net`、`xlpan.com`）；CDN 实际下载使用完全隔离的匿名客户端，绝不向第三方 CDN 转发 `Authorization: Bearer` 凭据。
  - 令牌临近过期或遇 401 时执行**受限单次** `refresh_token` 续期并自动加密落盘；遇 `captcha_invalid` 时执行**受限单次** `captcha/init` 刷新；若触发风控人工校验链接则返回 `auth.ErrXunleiCaptchaChallenge` 提示用户，不死循环、不绕过验证码。
  - 登出时立即吊销本地会话并物理删除 `.cred` 加密文件，已撤销的 `http.Client` 后续请求立即被阻断。

---

## 六、迅雷提取器、全栈接入与凭证管理精简（§7、§9、§10、补充任务）

- **纯 Go 提取器**：[`core/extractor/xunlei/`](../core/extractor/xunlei/) 实现完整 `extractor.FileShareExtractor` 契约（`Extract`、`ListShareDirectory`、`ExpandFileSelections`、`ResolveFileDownload`、`CleanupTransfer`）：
  - 支持 `https://pan.xunlei.com/s/<id>`、`?pwd=` 及显式中文标签提取码解析；明确拒绝 `magnet:`、`ed2k://`、`thunder://` 与非分享页；`CleanSource` 严格剥离 `?pwd=` 防止提取码进入历史/队列/日志。
  - 未登录时返回 `NeedsLogin=true`，桌面端 `FilePickerModal` 自动呈现“需要登录 + 扫码登录迅雷云盘”门禁态，扫码完成后自动重解析进入文件目录。
  - 使用 `flexInt64` 兼容字符串/数字混用的文件大小与网盘配额字段；遵循 `CloudTempTransfer` 开关与显式转存确认（`TransferRequirement` + 容量校验 `ErrCloudCapacityExceeded`）；临时目录按账号与任务严格隔离，清理仅允许删除本任务创建的目录。
- **凭证管理弹窗精简（补充任务）**：
  - 已从 [`frontend/src/components/credential/CredentialModal.vue`](../frontend/src/components/credential/CredentialModal.vue) 移除“LOFTER 匿名模式（当前未配置凭证）”占位卡片，仅保留真实支持账号登录的平台（Bilibili、夸克网盘、百度网盘、迅雷云盘）并支持长列表内部滚动。
  - LOFTER 后端匿名解析与导出下载链路 100% 保持不变。

---

## 七、国内平台真实品牌图标替换与视觉核验（§11）

- 已将以下 7 个国内平台的模拟几何占位图标全部替换为本地静态打包的真实官方品牌图标（`128×128` PNG，存于 `frontend/src/assets/brands/logos/`，零运行时外链请求），并同步将首页 Bilibili 徽标调整为白底蓝标（`#ffffff` 底 + `#00a1d6` 蓝标）：
  1. **番茄小说 (`fanqie`)** — Apple App Store CN 官方图标（无促销角标）
  2. **晋江文学城 (`jjwxc`)** — Apple App Store CN 官方图标
  3. **起点中文网 (`qidian`)** — `luestr/IconResource` 官方无活动角标图标（规避 App Store 季节性促销字样）
  4. **QQ 阅读 (`qqreader`)** — `book.qq.com` 官网导航独立企鹅阅读标识（烘焙纯白安全边距，规避 App Store 周年庆促销字样）
  5. **夸克网盘 (`quark`)** — `sooyaaabo/IconLibrary` 官方蓝绿云标（烘焙纯白安全边距）
  6. **百度网盘 (`baidu`)** — Apple App Store CN 官方图标
  7. **迅雷云盘 (`xunlei`)** — Apple App Store CN 官方蜂鸟图标
- 来源、链接、格式与商标归属声明已全部登记至 [`THIRD_PARTY_NOTICES.md`](../THIRD_PARTY_NOTICES.md)。
- **Playwright 视觉走查（已逐张人工审查截图）**：
  - 覆盖 6 组核心场景：首页书籍页（浅色）、首页网盘页（浅色/深色）、下载历史卡片与列表（含 7 平台小角标）、迅雷 `FilePickerModal`、精简后 `CredentialModal`、以及 Bilibili 白底蓝标调整后的首页常用页。
  - 走查过程中发现并即时修复了 2 处真实视觉缺陷：① `DownloadCard.vue` / `DownloadListItem.vue` 中全局 `img` 选择器导致角标图标左上角偏移（已改为 `.cover > img` 并取消全彩图标双层灰底）；② `BrandIcon.vue` 中 `padding: 10%` 在 Flex 列表行中按父容器宽度展开导致夸克图标失真（已将白底留白烘焙进 `quark.png` / `qqreader.png` 资产并移除百分比 padding）。

---

## 八、自动化测试、跨平台编译与产物增量（§14–§15）

### 严格区分验证层级

| 验证层级 | 范围与结论 |
| --- | --- |
| **源码实现** | 7z 固定样本测试修复、百度文档脱敏、迅雷官方 OAuth2 设备码认证 + 纯 Go 提取器 + 全栈接入、凭证弹窗精简、7 国内平台真实品牌图标 + Bilibili 白底蓝标、文档与许可声明更新 |
| **受控自动化测试** | **全部通过**：`gofmt`、`go vet ./core/... ./pkg/... ./cmd/media-fetcher-cli/...`、`go test -count=1 ./...`（含 `core/archive`、`core/auth`、`core/extractor/xunlei`、`core/media`、`internal/desktop`、`cmd/media-fetcher-cli` 全部 26 个测试包）、前端全部 10 项测试套件（`test:downloads`、`test:archive`、`test:credentials`、`test:preferences`、`test:creative-logo`、`test:creative-logo:pkg`、`test:youtube`、`test:runtime`、`test:clipboard`、`test:lifecycle`） |
| **跨平台编译** | **通过**：`CGO_ENABLED=0 go build ./core/... ./pkg/... ./internal/... ./cmd/media-fetcher-cli/...` 与 `GOOS=android GOARCH=arm64 CGO_ENABLED=0 go build ./core/... ./pkg/...` 均零错误通过 |
| **真实线上探测** | **通过**：已实网验证 `xluser-ssl.xunlei.com/v1/auth/device/code`（`XW5SkOhLDjnOZP7J` -> `i.xunlei.com/center/account/personal/qrcode-login/` 200）、`/v1/auth/token` 设备码轮询、PKCE `/v1/user/authorize` 换取 `Xqp0kJBXWhwaTpB6` 令牌、`/v1/shield/captcha/init`（含 `1.93.43` 链式 `captcha_sign`），并在用户实机扫码登录后实网验证通过带提取码的真实迅雷公开分享目录解析（敏感信息已脱敏，未入库） |
| **真实文件下载 & 用户实机验收** | **扫码登录、真实加密分享解析与真实 31.2 MB FLAC 文件端到端下载已实机通过**（实测发现并修复 2 处线上差异：① 根目录条目自带分享者私人 `parent_id` 导致 `/drive/v1/share/detail` 返回 `code=7`，已规范为分享树内 `parentDirID`；② 本人分享文件触发 `file_restore_own`，已支持直取 `/drive/v1/files/<id>` 免转存下载；并补齐智能剪贴板内存暂存提取码，不把 `?pwd=` 暴露在输入框）；他人分享的临时转存与自动清理已通过受控全链路单测，待用户后续使用他人分享链接补充实机体验 |
| **远程 GitHub Actions CI 验收** | **待推送后触发**：本轮按要求不执行 Git 提交、推送或 Release 发布 |

### 构建产物与体积对比

| 产物 | 基线（`8d6d058`） | Stage 04.2.D | 增量 |
| --- | --- | --- | --- |
| `build/windows-amd64/MFetch.exe` | `21,913,600` 字节（`20.9 MB`） | 见最新构建输出（约 `22.13 MB` / `21.1 MB`） | 约 `+0.21 MB`（`+1.0%`） |
| `build/windows-amd64/mfetch-setup-1.0.0-amd64.exe` | `101.7 MB` | `101.8 MB` | `+0.1 MB` |
