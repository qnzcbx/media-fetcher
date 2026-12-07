# 百度网盘原生接入、真实分享故障修复与交互统一验证记录（04.2.C / 04.2.C.1）

> 记录日期：2026-12-07  
> 综合结论：**GO（纯 Go 原生官方路线实网全链路验收通过：真实扫码登录、带提取码/无提取码/错提取码解析、目录浏览与子目录进入、临时转存、官方直链解析、39 B 与 7.4 MB 真实文件完整下载落盘校验，以及下载后云端临时副本自动清理均已实测通过）**

---

## 1. Stage 04.2.C.1 实机失败根因与修复记录

### 1.1 复现场景与原始现象
- 实测链接：`https://pan.baidu.com/s/19aOgDnPFtPRYZlh3Uvwn-A`（带提取码 `?pwd=afa4`）
- 修复前现象：桌面端首页提示「站点拒绝访问该资源。」；CLI 复现原始错误为：
  `extractor: 接口拒绝访问或返回错误：百度网盘目录列表返回非预期响应（HTTP 200）`
- 实际失败步骤：
  1. `POST https://pan.baidu.com/share/verify?surl=9aOgDnPFtPRYZlh3Uvwn-A` 返回 `HTTP 200`，`errno: 0`，正常签发 `randsk`（长度 54）。
  2. `GET https://pan.baidu.com/rest/2.0/xpan/share?method=list&shorturl=9aOgDnPFtPRYZlh3Uvwn-A&page=1&num=100&root=1&sekey=...` 返回 `HTTP 200`，`errno: 0`，**但接口在根目录（`root=1`）中将 `fs_id`、`isdir`、`size`、`server_mtime` 编码为 JSON 字符串（如 `"fs_id":"814715321934593","isdir":"1","size":"0"`），而在子目录（`root=0`）中又编码为 JSON 数字（如 `"fs_id":322783568178368,"isdir":0,"size":39`）**。原代码结构体对上述字段使用了强类型 `int64`/`int`，导致 `json.Unmarshal` 失败并误抛 `ErrAPIDenied`。
  3. 当不传提取码调用 `xpan/share?method=list` 时，真实线上返回 `{"errno":-9,"newno":"100000010001","show_msg":"提取码验证失败，请重试"}`；当向 `/share/verify` 传入错误提取码时也返回 `{"errno":-9,"err_msg":""}`。原代码将 `-9` 一律归类为 `ErrResourceExpired`（分享失效），未能触发提取码输入态。
  4. 前端 `frontend/src/utils/parseError.ts` 此前将 `[access_denied]` 一刀切折叠为「站点拒绝访问该资源。」，且未透传 `passcode_required` / `passcode_invalid` / `transfer_required` / `cloud_capacity_exceeded` / `rate_limit`，同时把包含「人机校验」的网盘报错误判成了 YouTube 提示。

### 1.2 实施修复
- **`core/extractor/baidu/baidu.go`**：
  - 引入 `flexInt64`（自定义 `UnmarshalJSON`），同时兼容 JSON 数字、数字字符串与空值，覆盖分享根目录/子目录列表、配额与转存响应。
  - 精准区分 `errno=-9/-12` 的提取码缺失/错误语义与 `errno=105/140/-7/31066` 的分享失效语义；透出脱敏后的百度可读提示词。
  - 新增 `resolveWebBDSToken`：优先通过网页官方接口 `/api/gettemplatevariable?fields=["bdstoken"]`（及 `/disk/main` 兜底）获取并按账号缓存真实 `bdstoken`，仅在无网页接口的本地单元测试回退 `md5(BDUSS)`。
  - 建立纯官方三级下载链接解析：主路线 PCS `locatedownload`，备选路线 A `pan.baidu.com/rest/2.0/xpan/multimedia?method=filemetas&dlink=1`（2026 网页登录态实测有效），备选路线 B `pan.baidu.com/api/filemetas?dlink=1`；下载请求头使用 `User-Agent: pan.baidu.com` 与百度域 Cookie 隔离。
  - 自动剥离分享者在个人网盘中的隐藏上级目录前缀（`rootHiddenPrefix`）与完整路径标题，使本地落盘层级与分享可见目录一致。
- **`frontend/src/utils/parseError.ts`**：放行网盘提取码/转存/容量/频控等结构化错误码，并对百度/夸克网盘保留脱敏后的具体中文原因，不再统一显示为「站点拒绝访问该资源。」。

---

## 2. 参考项目核对与路线评估结论

本轮只读调研了 5 个公开仓库（**严禁复制任何 AGPL 代码**）：

| 参考项目 | 许可证 | 最近更新 | 核心路线区分与结论 |
| --- | --- | --- | --- |
| `qjfoidnh/BaiduPCS-Go` | Apache-2.0 | 2026-09 | Cookie（`BDUSS`/`STOKEN`）登录 + 网页分享转存（`/share/transfer`）+ PCS `locatedownload` / `pan` 下载。与本项目纯 Go 路线一致。 |
| `Youwillrememberme/bdcli` | MIT | 2026-07 | 明确区分网页登录态 Cookie（用于 `share/verify → share/list → share/transfer → filemanager delete` + `/disk/main` 取真实 `bdstoken`）与开放平台 OAuth `access_token`（用于 PCS 文件管理）；证实下载 `dlink` 需标准 UA `pan.baidu.com`。 |
| `hmjz100/LinkSwift`（含 Issue #532 / PR #533） | AGPL-3.0 | 2026-11 | 2026-10-21 Issue #532 揭示百度新版分享页 `disk-share-v2` 的 `/api/sharedownload` 会返回加密 `list` 字符串或 118/113；其确认的合规非破解路线为「`/share/transfer` 临时转存 → `/rest/2.0/xpan/multimedia?method=filemetas&dlink=1` 获取 `d.pcs.baidu.com` 直链，并在下载完成后再清理临时目录」。 |
| `baidu-netdisk/bdpan-storage` | Apache-2.0 | 2026-11 | 百度官方 AI Agent Skill，配套闭源 `bdpan` CLI（v3.9.0+），提供 `windows-amd64` / `darwin` / `linux` 安装器，无 Android 移动库支持；其文件操作严格限制在 `/apps/bdpan/` 应用目录，依赖浏览器授权链路。仅作官方能力对照，不引入随包二进制组件。 |
| `JcEvoX/CloudSearch` | AGPL-3.0 | 2026-11 | 存在两条独立路线：① **账号路线**（`baidu_download_resolver.dart` + `baidu_local_preview.dart`，优先自建中继 `ASTERLINK_BAIDU_RELAY_API_URL`、本地兜底走 Android 客户端参数直连）；② **公益解析路线**（`baidu_public_parser.dart`，调用第三方站点 `mf.dg22.top`）。 |

### 第三方解析可行性评估结论
- 因**纯 Go 官方原生路线（路线 A）已在本机真实链接上完整跑通解析、目录浏览、临时转存、文件下载与自动清理**，当前**无需引入任何第三方远程解析站或自建中继服务**。
- 第三方公益解析站存在提交分享链接/提取码给第三方、共享账号池随时失效/风控、隐私边界不可控等固有风险；本项目坚持不向任何第三方服务发送用户分享链接、提取码、Cookie、`BDUSS` 或 `STOKEN`。

---

## 3. 真实线上全链路验收记录（2026-12-07）

测试账号：本机经桌面端百度官方 Passport 二维码扫码登录并由 Windows DPAPI 加密保存的真实账号（`baidu:2029255037`，状态 `active`）。  
测试分享：`https://pan.baidu.com/s/19aOgDnPFtPRYZlh3Uvwn-A?pwd=afa4`。

| 验证项 | 类别 | 实测结果 |
| --- | --- | --- |
| 匿名未带提取码访问 `xpan/share?method=list` | 真实线上 | 返回 `errno=-9`（`show_msg="提取码验证失败，请重试"`），准确映射为 `ErrPasscodeRequired` |
| 错误提取码 `0000` 访问 `/share/verify` | 真实线上 | 返回 `errno=-9`，准确提示「提取码错误，请核对后重新输入」 |
| 正确提取码 `afa4` 解析根目录 | 真实线上 | 成功解析分享标题与根目录文件夹 `盗l墓笔记ltlxltl百度l网l盘l资l源` |
| 进入子目录列举文件 | 真实线上 | 成功列出 4 个文件（39 B / 7.4 MB / 51 B / 54 B），兼容字符串/数字混合 JSON |
| 真实下载小文件（`39 B`）+ 临时转存与清理 | 真实线上 | 完整下载落盘 `39 bytes`（SHA256 `AC2BEA2D1D78F494...`），UTF-8 内容完整可读，退出码 0，云端临时目录自动清理无告警 |
| 真实下载大文件（`7.4 MB`）+ 临时转存与清理 | 真实线上 | 完整下载落盘 `7,801,405 bytes`（SHA256 `994D867628B2B5DA...`），100.0% 完整，隐藏上级路径已剥离，退出码 0，云端临时目录自动清理无告警 |

*速率说明*：大文件下载速率由百度网盘官方服务及当前账号权益决定，本项目不绕过限速、会员校验或人机验证码。

---

## 4. 通用文件交互优化、04-2B 收尾与自动化验证汇总

- **交互与设置**：`DownloadSettings.CloudTempTransfer`（默认开启，设置页文案「直链不可用时，临时转存至个人网盘，下载结束后清理本次副本。」）统一作用于夸克与百度；`FilePickerModal.vue` 直接复用 `ResourcePickerFrame.vue` 并移除常驻临时中转框；`ArchiveBrowserModal.vue` 外壳尺寸与 `ResourcePickerFrame.vue` 对齐；Playwright 浅色 / 深色 / 480px 窄屏全套视觉对比通过。
- **04-2B 遗留收尾**：`core/archive` 透传 `ctx`/条目上限并改用原子 `os.Mkdir`；`core/media/file_download.go` 增加 `OnCleanupError` 在失败/取消路径上报云端清理告警；`.github/workflows/ci.yml` 增加 `pnpm run test:archive`。
- **源码检查、受控测试与交叉编译**：
  - `gofmt`、`go vet ./core/... ./pkg/... ./cmd/media-fetcher-cli/...`、`CGO_ENABLED=0 go build`、`GOOS=android GOARCH=arm64 CGO_ENABLED=0 go build ./core/... ./pkg/...` 全部通过。
  - `go test -count=1 ./core/... ./internal/... ./pkg/... ./cmd/media-fetcher-cli/...` 全量 29 个测试包通过（本机无 `gcc`，未开启 `-race`）。
  - 前端 9 项契约测试与 `vue-tsc` + `vite build` 全部通过。
  - `pnpm run mygo:build` 重新打包 `MFetch.exe` 与安装程序通过，零新增第三方依赖。
