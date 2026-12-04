# 文学平台可行性研究

核对日期 2026-12-04。源码结论以表中 commit 为准。站点页面核对只涉及公开元数据和目录。面向读者开放在线阅读、提供客户端缓存、允许第三方归档是三种不同授权，接入结论以平台与作品权利人允许的用途为准。

## 国内平台

| 平台与结论 | 链接、元数据和目录 | 正文、授权与失败条件 | Go 接入成本和现有组件复用 |
| --- | --- | --- | --- |
| **番茄小说 · CONDITIONAL GO** | 官网作品页和阅读页使用作品 ID、章节 ID。Go 参考实现从作品页的页面状态读取简介、作者和封面，再用目录响应按卷或顺序收集章节。发现页单独取榜单数据，与单册归档解耦。 | 官网展示公共书目信息。目前未找到面向第三方的授权电子书下载或正文渠道。锁章和付费内容需要明确排除。页面状态结构变更、字体映射、请求频率限制，以及把服务端失败误判为空章，均影响可用性。拒绝第三方正文服务与受限章回退。 | 元数据与目录可用 Go 和现有 HTTP 客户端，复杂度中。取得明确授权后，正文进入公共作品模型，按作品调度。匿名主线无需浏览器或 Rust 组件，任何登录能力均需按平台授权重新验证。[番茄官网](https://fanqienovel.com/) · [榜单](https://fanqienovel.com/rank/1_1) |
| **晋江文学城 · CONDITIONAL GO** | 作品页使用 `novelid`，移动端书籍与章节路径可交叉识别。Python 实现合并正文入口、作品信息与章节目录，区分免费、付费和锁定状态。TS 版同时使用书页 DOM 和客户端会话。 | 官网有匿名公开章节，页面可读性本身不能确认归档许可。明确授权的公开章节可从官网正文读取。VIP 依赖登录与购买，存在限购、章节锁定、下架、登录页和登录状态变化。历史客户端接口与字体处理不纳入。 | 公共页可用 Go 识别与解析，兼顾字符编码和缺失状态，复杂度中。归档复用作品模型和任务队列。此次没有获授权的登录验证，先不引入移动端 Token 或浏览器工具链。[版权说明](https://help.jjwxc.net/index.php?c_id=198) · [用户注册协议](https://www.jjwxc.net/register/registerRule.php) |
| **长佩文学 · NO-GO** | 官网作品链接可提取作品 ID。TS 适配器从网页版请求作品详情与章节列表，并分别依据付费、购买及锁定字段筛选目录。榜单和分类页能确认公开发现入口。 | 当前未确认平台允许的成品书下载或归档正文接口。公开目录应按公开元数据处理，付费章需要账号和购买状态。网页交互依赖站内会话，接口变动、登录失效和风控都可能中断。 | Go 可做链接和公共元数据验证，完整接入复杂度中高。公共模型和队列可复用。浏览器或平台会话能否合法用于导出，仍需取得平台确认。[官网](https://www.gongzicp.com/) · [分类](https://www.gongzicp.com/home/indexType) |
| **起点中文网 · NO-GO（当前网络）** | Go 适配器区分作品和章节 URL，从作品页解析元数据及 HTML 目录，并对照移动页和目录响应；发现实现另外解析榜单与书单。TS 版在浏览器会话解析卷、章和 VIP 状态。 | 免费试读、付费章和授权归档分别对待。公开试读页可用于验证解析，面向第三方的归档渠道仍需确认。付费阅读需登录和有效购买记录，亦可能遇到字体处理、目录裁剪、请求风控及下架。 | 授权的公开书目和试读范围可用 Go，复杂度中。按卷排序后映射现有章节列表，复用任务队列。付费内容不在接入范围，暂不引入浏览器及字体运行组件。[官网](https://www.qidian.com/) · [用户服务协议](https://acts.qidian.com/pact/user_pact.html) |

上述 CONDITIONAL GO 限于已验证的公开入口和元数据用途。当前证据尚不足以实现完整章节归档及产品入口。对于 401、403、429、验证页或不一致的购买状态，明确呈现权限或暂时不可用，按原顺序保留缺章信息。限频沿用任务及平台的退避约束，站点解析和书籍导出分开。

## 少量实测

| 平台 | 官方样本与网络结果 | 能确认的范围 |
| --- | --- | --- |
| 番茄 | 作品长链返回 HTTP 200，UTF-8。页面含书目信息、服务端初始状态和 60 个可见章节链接。[作品页](https://fanqienovel.com/page/7698101499833879577) | 作品身份、公开书目和部分目录结构可用。短链、完整目录、受限章分类与允许归档的完整正文未确认。 |
| 晋江 | 官方索引样本明确展示作者、简介、连载状态、多卷目录与锁章。当前直连返回 HTTP 200，但其响应未提供可确认的同一书页结构。[作品页](https://www.jjwxc.net/onebook.php?novelid=64399) | 普通书页和章节 URL 具有可识别的 ID。直连正文、完整性及合法归档授权未确认。独立测试需要对照响应声明检测编码。 |
| 起点 | 同一公开作品的桌面样本返回 HTTP 202 且无有效书目，移动版返回 HTTP 403 拦截页。[桌面作品页](https://www.qidian.com/book/1010868264/) | 已核对作品链接结构。当前直连未取得完整书目、目录及正文。 |
| 长佩 | 官方分类页直连返回 HTTP 200，但原始响应无可用的作品或章节链接。[官方分类页](https://www.gongzicp.com/home/indexType) | 可确认公开入口。匿名直连的单册完整目录、可保存内容与授权均待验证。 |
| AO3 | 官方说明确认 Download 菜单提供含当前全部已开放章节的 EPUB。此前公开页 HTTP 429，说明页 HTTP 403。本轮授权样本直连 20 秒超时，常规浏览器工具随后因站点安全策略拒绝访问。 | 未取得作品页、官方 EPUB 菜单及文件，未列入正式支持。授权测试链接与正文均留在本地验证范围。[AO3 下载说明](https://archive.transformativeworks.org/faq/downloading-fanworks?language_id=de) |

## 源码核对

| 仓库快照 | 实际查看的文件与发现 |
| --- | --- |
| [go-novel-dl · fa5f177](https://github.com/guohuiyuan/go-novel-dl/tree/fa5f177406609094ec6abb6b2e455ea485d2787b)，AGPL-3.0 | `internal/site/{fanqienovel,fanqienovel_discovery,qidian,qidian_discovery}.go` 与对应测试覆盖网址识别、匿名页面、目录和发现页。起点把锁章保留在目录并排除下载。 `internal/model/book.go`、`internal/exporter/exporter.go` 以稳定作品及章节 ID 组织内容；`internal/web/library_cache_test.go` 涉及本地库缓存。可以参考按计划分开获取章节的职责，独立实现。 |
| [novel-downloader · fd5fa5a](https://github.com/404-novel-project/novel-downloader/tree/fd5fa5af174e06c650935f14273aaca5224163b2)，AGPL-3.0 | `src/rules/special/original/{fanqie,fanqieApi,jjwxc,gongzicp,qidian}.ts` 组合 DOM、站内响应和用户脚本网络能力；`src/main/{Book,Chapter}.ts` 组织章节、队列、失败和权限状态；`src/save/epub.ts` 负责组装 EPUB。番茄规则包含第三方正文回退，起点和晋江还有会话、字体分支，均不用于 MFetch。 |
| [Tomato-Novel-Downloader · c202969](https://github.com/zhongbai2333/Tomato-Novel-Downloader/tree/c202969127ff71f1c35dae0bfb9f304c1e101fab)，MIT | `src/download/{models,plan,downloader,third_party}.rs` 将作品 ID、网页目录、可选客户端来源和批量任务分开；`src/book_parser/{book_manager,epub_generator,finalize_epub}.rs` 管理本地章节、缓存与最终输出。Cargo 的功能开关还会引入独立客户端源码，变量来源和授权需要分别审计。复用章节稳定 ID 的思路即可。 |
| [jjwxc-novel-crawler · 4b2a648](https://github.com/zhufree/jjwxc-novel-crawler/tree/4b2a648717910695118b0ef66d53602cd6095d7c)，快照未找到明确源码许可证 | `api.py` 拉书目、章节数据和可选网页简介，`chapter.py` 对目录进行分类排序；`downloader.py`、`models.py` 组织失败、配置和正文，`EPUB2.py`、`EPUB3.py` 打包不同代际目录。历史客户端协议、Token 和字符处理分支只记录为维护成本。 |
| [Fanqie-novel-Downloader · fe649f1](https://github.com/POf-L/Fanqie-novel-Downloader/tree/fe649f19e4b6c61087b0aaaff292bdecae07d8e4) | 远端只有 main 源码分支。此快照的 `CONTRIBUTING.md` 说明应用源码未在公开仓库提供。可见 `scripts/prepare-release-assets.py`、`scripts/publish-stable-channel.py` 等只负责发行，书架、阅读、正文上游、缓存与授权均无法由此快照验证。 |

MFetch 共享作品身份、题名、作者、来源、简介、语言、封面、顺序章节、分卷及本地资源。当前用 LOFTER 合集验证章节级检查点，正文和图片以校验值复用。权限、章节抓取和会话仍由平台适配器负责。参考项目没有引入为依赖，也未复制实现。

