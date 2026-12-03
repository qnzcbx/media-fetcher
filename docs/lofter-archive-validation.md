# 03.9 LOFTER 作品与合集归档验证

基线 `62beece73224f37afa6efbea77904b2d876c0f86`，验证日期 2026-12-03。实测使用授权作品，记录仅保留身份、数量、协议与验证结果。测试夹具采用合成数据。

## 平台与接口

- 单篇沿用 `oldapi/post/detail.api`。原生类型 2 和 5 优先作为图片帖展示，类型 1 作为文章。正文仅取平台的 `content` 或图片帖独立的 `caption`，保留自然段、正文内图片位置和稳定 ID。独立图片列表在正文之后按平台顺序组织。同一原图出现在多处时，正文位置分别保留。
- 合集分享链接以 `collectionId` 为稳定身份。仅当单篇同时返回匹配的 `collectionId` 与 `postCollection.id` 时显示所属合集入口。分享页只提供首批摘要，原生列表通过 `postCollection.api` 的 `getCollectionDetail` 获取。实测正序 `order=1` 与分享页一致，返回字段 `offset` 为 `-1` 时请求偏移仍有效。按固定页长递进，结合原生数量、短页及去重后的前进情况结束，最多 500 篇。选择器只消费列表元数据，归档时才请求选定作品详情。
- 被删除、不可访问、未发布、付费限制或不受支持的条目保留其不可用状态。全部失败返回失败。分别保存保留成功作品；合并后若有失败项，文档标题文件名带「部分」，原位置记录缺失项和原因。
- 参考 [lofter-helper 76d91eb](https://github.com/SrakhiuMeow/lofter-helper/blob/76d91eb382082cc7c2ed685607e7970ef4325a74/scripts/lofter-collection.js)（脚本 GPLv3，GET 请求）、[lofter-getter f660725](https://github.com/SrakhiuMeow/lofter-getter/blob/f660725f28bdd255c8145f5141ab911c8d72d135/utils/get_by_api.py)（该版本未发现独立许可文件，POST 请求）、[LOFTER-Helper-Plus 3.4.2](https://github.com/HloYemi/LOFTER-Helper-Plus/blob/f071ef3f289cf4c799ac8dcff6748f0a49c2c69f/LOFTER-Helper-Plus.user.js)（MIT，POST 正序）及 [RSSHub 合集路由](https://github.com/DIYgod/RSSHub/blob/455dca25dbbf6ee9add9f830f1168ec7735f3360/lib/routes/lofter/collection.ts)（AGPL-3.0，POST 倒序）。本项目按实际响应独立实现，匿名样本无需凭证，沿用现有账号隔离机制。

## 文档与文件发布

| 格式 | 实现与验证 |
| --- | --- |
| TXT | 标准库写入 UTF-8，保留标题、作者、自然段与换行。图片不下载、不嵌入。 |
| Markdown | 使用 MIT 许可的 `html-to-markdown/v2 v2.5.2` 保留基础排版。图片与 HTML 共用离线相对路径 `assets/`。测试覆盖重新命名及图文次序。 |
| HTML | 使用标准库和已有 `x/net/html` 清理活动内容，仅保留正文、基础排版与本地图片。Chromium 离线打开实际样本并解码本地图像。 |
| DOCX | 使用 MIT 许可的 `docxgo/v2 v2.16.0`。该库为纯 Go，无生产期传递依赖，支持段落、样式、超链接与实际嵌图。较早的 `godocx v0.1.5` 同为 MIT 和纯 Go，本轮选用较新的版本及显式嵌图尺寸接口。标准 ZIP、XML、图片关系与 EMU 比例经检查。非 JPEG、PNG 的受支持图片会在文档工作区转换为 PNG，独立下载保留原图。 |

单文件沿用 `fsutil.PublishUnique`。多文件作品独占一个新目录，依次发布资源，最后发布主文档。同名文件、目录和其他用户内容保持原样。文档及图片分组以主文件登记历史，只有归档目录内容和身份与登记记录一致时才支持整体回收。使用既有 Windows 回收机制。

## 实测样本

| 样本 | 结果 |
| --- | --- |
| 单篇，作品 ID 17067887221 | 匿名接口返回类型 2，标题和作者可用，正文、摘要与说明均为空，有一张 HTTPS 原图，原图已下载。HEAD 未返回可确认的原图长度，选择器隐藏大小标签。响应中包含可验证的所属合集。显式执行 TXT、Markdown、HTML、DOCX 四种导出均成功，TXT 仅包含元数据，其他三种保有图片。 |
| 合集，ID 17339641 | 分享页首批 9 篇，原生列表以 15、15、15、1 四页返回 46 篇。合并 TXT 成功 46 篇、失败和未完成均为 0。全文解码为 UTF-8，逐章核对 46 个标题的先后顺序。按原序合并前三篇 DOCX 成功。CLI 以 3、1、2 选择分别保存时，Markdown 文件仍以 001、002、003 顺序输出。 |
| 桌面 Word | Word 16.0 以只读方式打开单篇 DOCX 与前三篇合并 DOCX。单篇有 1 张内嵌图片，OOXML 中图像比例与原图一致。合并样本有 33 页。合成图文夹具补充覆盖正文中插图、粗体、斜体及局部不可访问。 |

## 预览与界面

- Bilibili 公开视频 `BV1Q541167Qg` 与另一公共样本的 `pic` 为 HTTP，域名 `i1.hdslb.com`，在基线 HTTPS 校验处遭拒绝。可信 CDN 规范化后，实际 CDN 返回 HTTP 200、`image/jpeg`，Go 桌面服务完整解码 400 × 250 JPEG。该 BV 实际解析出 4 条视频轨和 3 条音轨。同一地址的 HTTP、HTTPS 和协议相对写法复用 Bilibili 的同一缓存键。普通 BV、PGC 剧集与季度回退、拒绝非可信域均有夹具。真实封面经桌面历史缩略图持久化，浏览器复查完整视频、仅视频、仅音频卡片及历史。
- Bilibili 和 LOFTER 的已知 CDN 共用 HTTPS 升级逻辑，保留缩略图尺寸、来源 Referer、代理优先级与受信任 CDN 的 TUN Fake-IP 支持。真实测试检查了当前机器的有效路径及离线代理路由夹具，未切换系统代理或 TUN 环境重验。LOFTER 外部图片只允许已解析单篇中的 HTTPS 地址进入预览，经受控公网直连及受限跳转。图片请求不携带登录凭证。无法安全下载或解码的图片按失败处理。
- Playwright 验证图片、纯文字、图文和合集的普通弹窗外框等高，窄窗口底栏可操作，内容单独滚动。图片复用极简公共卡片，只有大小及选中标记。验证图片与导出切换、合并参数、不可用作品和多选。首页和「我的下载」的来源图标分别增至 18px 和 17px。
- 共用错误契约把 500、502、503 归为网络／服务故障，保留状态码。部分成功的最终提示同时保留历史写入警告。

## 工程验收

- `gofmt`、`go test -count=1 ./...` 及最终改动的定向回归通过。媒体测试使用锁定的 FFmpeg 与 ffprobe `n9.0.2-39-g7adfbe40dc-20261031`。Windows 回收测试使用隔离文件夹及模拟操作。
- `CGO_ENABLED=0 go build ./...`、前端契约测试、TypeScript 检查和前端生产构建通过。MyGo 绑定连续两次生成哈希一致。Vite 保留既有分块体积提示。
- 新增两个直接 Go 模块及一个生产传递模块，LoFTER 导出无需附加运行时。同机 Windows AMD64 的 `go build` 产物与基线相比，桌面程序约增加 1.88 MiB，CLI 约增加 1.79 MiB。未打包安装程序。
- 全量 `go vet ./...` 仍有原 Windows 回收站实现中的 5 条 `unsafe.Pointer` 诊断，禁用这一分析器后其余检查通过。
- 真实作品的界面布局经合成条目的浏览器夹具复核，Bilibili 使用 Go 服务实际取得的公开封面。付费或私有作品、已登录 LOFTER 场景、切换真实代理或 TUN 后的在线行为及正式桌面打包未重测。
