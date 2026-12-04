# EPUB 归档与阅读验证

日期为 2026-12-04。基线为 `3c872281`。文学平台的实际访问结果、参考源码与授权边界见[文学平台可行性研究](novel-platform-research.md)。

## 实现与边界

- LOFTER 新归档支持 TXT、Markdown、DOCX、EPUB。合并合集默认选 EPUB，保留原序。主动选章的选集在文件名和题名中标记，简介保留原文，正文不添加收录范围说明；下载失败的作品保留缺章提示并标为部分输出。封面随书打包，封面请求单独失败时保留正文并提示。文件由 `fsutil.PublishUnique` 发布。
- 桌面队列和 CLI 的 LOFTER 合并 EPUB 支持章节级恢复。CLI 同一命令的选章按稳定 ID 固定。正文和插图写入独立任务工作区，以 SHA-256 校验后复用，正文和图片都校验通过才算完成。多个合并合集共享正文请求间隔和服务端退避。触发限流或单章临时错误仍未恢复时，桌面任务暂停并保留已完成章节，带 `-resume` 的 CLI 可重跑同一命令。稳定不可访问的章节按部分输出处理。未取得新平台正文授权前，章节缓存只接入有现成归档链路的 LOFTER。
- 本地阅读通过下载历史进入。支持 EPUB 3 导航和常见 EPUB 2 NCX，按 Spine 加载当前章，分卷显示，保留上下章、跨章链接与锚点。阅读位置关联历史 ID、文件身份和 ZIP 中央目录指纹。退出时释放文件句柄和本地资源会话。
- EPUB 阅读白名单只保留基础正文和已登记的图片。远程资源、出版物 CSS 及主动内容不会进入 WebView。当前支持可重排版、单卷 ZIP，未实现 ZIP64、加密、固定布局和 SVG。容器限制为 512 MiB、8,192 条目、1 GiB 声明解压总量，章节上限 4 MiB，图片上限 32 MiB、约 3,355 万像素。
- 本机旧队列检查结果为 0 条 HTML 导出任务。其他工作区若存在旧任务，启动时明确报告清退数量，并先恢复已发布文件的有效回执。现有 HTML 文档及其图片继续由原阅读通道打开。

## 依赖取舍

EPUB 使用 Go 的 `archive/zip`、`encoding/xml` 和已有 `golang.org/x/net/html`。前端沿用 Vue 阅读器、应用主题以及 MyGo 会话，Go 和前端运行依赖均未增加。EPUBCheck 和独立阅读器只用于验证。[EPUB 3.3](https://www.w3.org/TR/epub-33/) · [Reading Systems](https://www.w3.org/TR/epub-rs-33/)

| 参考 | 实际核对与取舍 |
| --- | --- |
| [Foliate JS](https://github.com/johnfactotum/foliate-js/tree/78914aef4466eb960965702401634c2cb348e9b1) | MIT。核对 `78914ae` 的 `epub.js`，浏览器端包含容器读取、资源重写和分章机制。当前继续使用已有后端会话和 Vue 布局。 |
| [epub.js](https://github.com/futurepress/epub.js/tree/eee359d0790002115a1156a9833c54f4bcd44c1d) | BSD-2-Clause，核对 `eee359d` 的 `src/epub.js` 与 0.3.93，另有 0.5 预发布标签。整套浏览器渲染需额外运行代码和资源隔离适配。 |
| [bmaupin/go-epub](https://github.com/bmaupin/go-epub/tree/99ba2eb5b887cf59e7b7af50803386a2fd81ea0d) · [go-shiori/go-epub](https://github.com/go-shiori/go-epub/tree/822e45c00a3a1df0a4e878a001b0827278c61295) | MIT。原项目已停止维护，核对 2023 年快照及维护分支 v1.2.1。都偏重生成，依赖 UUID、MIME 检测和 data URL 组件。当前 EPUB 输出需要控制输入资源和 ZIP 写法，纯 Go 实现同时覆盖阅读端。 |
| [EPUBCheck](https://github.com/w3c/epubcheck) | 5.3.0 用于 EPUB 3.3。另用 5.4.0 复核 EPUB 3.4 规则。Java 与验证器不进用户包。 |

## 验收

| 范围 | 结果 |
| --- | --- |
| 标准检查 | 用实际 LOFTER 归档函数生成合成的无封面纯文字单篇、含图单篇和有封面的 46 篇合集。EPUBCheck 5.3.0 均为零错误、零警告，同类样本也通过 5.4.0。独立分卷选集样本一并通过 5.3.0 的正文与跨章链接检查。 |
| 独立阅读器 | SumatraPDF 3.6.1 打开并识别 46 篇合集。MuPDF 独立读取三本书并实际渲染页面，识别合集的 46 条目录。 |
| Go 夹具 | 验证 3,000 章的分卷目录与末章按需加载、EPUB 2 NCX、非线性章节链接、图片会话注销、危险 ZIP 拒绝、同名发布、缺章与缺封面、限流暂停后复用以及 CLI 目录变化后的原选章。TXT、Markdown、DOCX 导出与旧 HTML 阅读回归通过。 |
| 浏览器 | Playwright 使用 IPC 模拟验证 EPUB 格式选择、310 章下按需加载、目录与正文链接跳转、上一章与下一章、明暗主题及重新打开后的篇内位置恢复。前端契约脚本通过。 |
| 构建 | Go 全量测试、`CGO_ENABLED=0 go build ./...`、MyGo IPC、TypeScript 和 Vite 生产构建、Windows amd64 桌面构建均执行。按同一 Windows 构建口径，程序从 17,253,376 字节到 17,413,632 字节，约增加 157 KiB，Vite 主 JavaScript 从 565.82 kB 到约 570.82 kB。 |
| 验证限制 | Windows 缺少 GCC，Go 竞态检测未运行。全量 `go vet` 仍报告既有 `recycle_sink_windows.go` 的 `unsafe.Pointer` 警告，新增核心与 CLI 定向 vet 通过。真实 LOFTER 46 篇样本本轮以合成夹具验收。国内小说平台和授权 AO3 样本未通过完整链路，未启用站点入口。 |


独立源码复审覆盖 EPUB 安全边界、章节缓存、共享退避、任务终态和旧 HTML 回执。发现的问题已修复并重跑定向测试。
