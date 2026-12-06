# 夸克网盘原生接入与实网/受控验证记录

> 验证日期：2026-12-06  
> 阶段编号：Stage 04.2.A  
> 结论分级：**GO（需登录账号）**（已完成真实夸克扫码登录、免转存分享直链下载与 Range 206 真链实测，以及转存临时中转 + 专属子目录自动清理的受控回归验证）

## 1. 参考项目调研与许可证核对

本阶段仅对以下开源项目的协议行为与数据结构进行研究，**严禁且未复制任何 AGPL 源码**，所有 Go 适配器、二维码认证与前端代码均为独立编写：

| 参考仓库 | 核对 Commit / 日期 | 实际许可证 | 核对要点与本实现差异 |
| --- | --- | --- | --- |
| `JcEvoX/CloudSearch` | `66a175b172ac` (2026-11-12) | **AGPL-3.0** | 核对了夸克 PC 分享接口（`/share/sharepage/token`、`/share/sharepage/detail`、`/share/sharepage/save`、`/1/clouddrive/file/download`）、扫码登录域名 `uop.quark.cn`、`pdir_fid` 归属注意事项及夸克 `md5` 字段不可直接当作整文件 MD5 的实测教训；MFetch 采用纯 Go 独立实现并强制显式转存确认与禁止自动删云端文件 |
| `OpenListTeam/OpenList` | `ef02ff04f740cbf2811d25698e5442d9ddf8d105` (2026-11-28) | **AGPL-3.0** | 核对了 `drivers/quark_uc` 针对个人网盘目录与 `file/download` 的 `QuarkPC` 客户端标识和请求头约束；明确区分了个人网盘驱动与公开分享链接协议，不混用两者边界 |

## 2. 实网协议验证结果（2026-12-06）

以下请求均直接访问夸克官方线上接口（`uop.quark.cn`、`drive-pc.quark.cn`），未进行任何绕过或伪造：

| 测试项 | 官方接口 | 实测响应 | 结论 |
| --- | --- | --- | --- |
| 官方二维码登录申请 | `GET https://uop.quark.cn/cas/ajax/getTokenForQrcodeLogin?client_id=532&v=1.2&request_id=...` | HTTP `200`，`status: 2000000`，返回 32 位有效 `token` | 官方纯 HTTP 扫码登录入口可用，无需内嵌浏览器 |
| 无效/不存在分享 | `POST https://drive-pc.quark.cn/1/clouddrive/share/sharepage/token` (`pwd_id=invalidshare000`) | HTTP `404`，`code: 41006`，`message: "分享不存在"` | 准确映射为资源失效，不误判成功 |
| 需提取码但未提供 | `POST .../share/sharepage/token` (`pwd_id=8d080634f207`, `passcode=""`) | HTTP `200`，`code: 41008`，`message: "需要提取码"` | 准确返回 `NeedsPasscode: true`，弹出提取码输入 |
| 错误提取码 | `POST .../share/sharepage/token` (`pwd_id=8d080634f207`, `passcode="0000"`) | HTTP `200`，`code: 41007`，`message: "提取码错误"` | 准确返回 `PasscodeError`，前端阻止重复提交同一错误码 |
| 正确提取码换取 `stoken` | `POST .../share/sharepage/token` (`pwd_id=8d080634f207`, `passcode="mJJ8"`) | HTTP `200`，`code: 0`，返回标题与 44 位 `stoken` | 匿名提取码解锁正常 |
| 无提取码公开分享 | `POST .../share/sharepage/token` (`pwd_id=ab580c0dab5b`) | HTTP `200`，`code: 0`，返回标题与 `stoken` | 匿名公开分享解锁正常 |
| 匿名根目录与多级子目录分页浏览 | `GET https://drive-pc.quark.cn/1/clouddrive/share/sharepage/detail` | HTTP `200`，`code: 0`，正确返回文件与目录元数据、大小及分页字段（实测 50 项目录与多级子目录） | 匿名多级浏览稳定；同时核实根目录条目返回的 `pdir_fid` 为分享者私密物理父 ID，适配器严格保留逻辑 `parentID="0"` |
| 匿名游客获取普通文件下载地址 | `POST https://drive-pc.quark.cn/1/clouddrive/file/download` (10 MB `.7z.001` / 6.5 MB `.pdf`) | HTTP `401`，`code: 31001`，`message: "require login [pc web guest only allows single image]"` | 证实夸克普通文件下载需要登录账号；系统识别后返回 `ErrCredentialExpired` 并引导官方扫码登录 |
| 已登录账号免转存直链下载（单文件） | `https://pan.quark.cn/s/f63cecd58856`（`1小时学完Rust基础语法.pdf`，6.5 MB） | 扫码登录 + `stoken`/`share_fid_token` 配对校验后直链命中 `dl-pc-zb.drive.quark.cn`，`HTTP 206` Range 正常，CLI 完整下载 `6,787,638` 字节（文件头 `%PDF-`），**零云端转存** | 证实常规分享文件登录即可免转存直链下载 |
| 已登录账号免转存直链探测（多文件目录） | `https://pan.quark.cn/s/ea9adf90591e`（7 文件目录，首文件 12.2 MB `.mp3`） | 展开子目录后直链命中 `dl-pc-zb.pds.quark.cn`，`HTTP 206 bytes 0-15/12760364`，**零云端转存** | 多文件目录展开与直链 Range 正常 |

## 3. 受控 HTTP 集成与单元测试验证

由于实机尚未登录用户个人夸克账号，所有需要登录态及可重复故障注入的链路均通过本地受控 HTTP 测试服务器与单元测试完成验证：

- **`core/extractor/quark/quark_test.go`**：
  - 分享链接清洗（剥离 `?pwd=` 与追踪参数）与显式提取码解析；
  - 路径安全：`../`、绝对路径、盘符、Windows 保留名（`CON`/`NUL`/`AUX` 等）、非法字符、大小写冲突去重、超长路径；
  - 匿名浏览、提取码缺失（`41008`）/错误（`41007`）/正确解锁、多级目录分页展开与去重；
  - 已登录用户直下优先；直下受限时检查云盘配额并返回 `*extractor.TransferRequirement`；
  - 方案 B 临时中转与自动清理：开启 `CleanupTempTransfer` 时为单次下载在「MFetch 临时转存」下新建专属 `tr_*` 子目录，下载完成后自动清理且严格拒绝删除非本实例创建的目录；关闭清理时保留云端副本且零删除调用；
  - 下载节点 Cookie 作用域隔离（`quarkDownloadJar`）：确保 `dl-pc*.quark.cn` 携带会话 Cookie，第三方域名严禁泄漏。
- **`core/auth/quark_qrcode_test.go`**：
  - 扫码登录全状态机（等待扫码 → 已扫码待确认 → 确认换取 `service_ticket` → 验证账号身份 → 写入加密 `CredentialService`）；
  - Cookie 严格限定 `quark.cn` / `*.quark.cn`，绝不外泄至第三方域。
- **`core/media/file_download_test.go`**：
  - 3 MiB 文件复用公共 `core/downloader/` 引擎完成 HTTP Range 206 分段下载与 SHA-256 完整性校验；
  - 首链返回 HTTP 403 时有界刷新下载地址并在身份/大小一致时续传成功；
  - 多级子目录层级保留、`fsutil.PublishUnique` 不覆盖既有成品、已完成项跳过及路径穿越拦截。
- **`internal/desktop/file_share_test.go`**：
  - 桌面端 `validateDownload`、`ExtractWithPasscode`、`ListShareDirectory`、`TransferRequirement` 错误分类、敏感凭证/提取码日志脱敏，以及 `queue.json` 持久化绝不落盘明文提取码。

## 4. 实机验证进展与访问限制说明

1. **已完成实机验证**：真实夸克 App 官方二维码扫码登录、凭证 DPAPI 落盘与配额读取、匿名浏览与提取码验证、以及已登录状态下常规分享的免转存直链下载与 HTTP 206 分段（6.5 MB PDF 完整落盘校验 `%PDF-`；12.2 MB MP3 子目录展开及 Range 206 探测通过）。
2. **已知服务端限制**：
   - 夸克对非 SVIP 账号的较大文件存在明显的服务端带宽限速（通常 10-20 MB 以内小文件可达较快突发速度，更大文件会受服务端限速策略回落）；MFetch 遵循正常平台并发规则（单任务最高 4 并发自适应，支持 4 MiB 检查点断点续传与暂停/继续），不突破会员或风控限制。
   - 若遇到少数服务端不提供分享直链的文件，默认通过「MFetch 临时转存」专属子目录中转并在结束后自动清理临时副本。
