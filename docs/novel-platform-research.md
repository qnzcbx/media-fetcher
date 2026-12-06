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


## 04.1.N 书源扩展 · 2026-12-05

| 参考 | 核对结果 |
| --- | --- |
| [go-novel-dl · fa5f177](https://github.com/guohuiyuan/go-novel-dl/tree/fa5f177406609094ec6abb6b2e455ea485d2787b) | AGPL-3.0。`internal/site/registry.go` 按站点工厂及 host 路由，请求实现与站点配置分开。`internal/cli/search.go` 保留多源候选并按选择下载。`internal/model/book.go` 以站点和作品 ID 定位归档与章节。 |
| [LegadoTeam/legado · 330e606](https://github.com/LegadoTeam/legado/tree/330e606c4d57e08adc056ff8ab7a4132c784da9a) | GPL-3.0，保有 Legado 源码和包名。原始 gedoor 默认分支现只发布公告。`data/entities/BookSource.kt` 独立保存搜索、作品、目录、正文、请求及会话设置。`model/analyzeRule/{AnalyzeRule,AnalyzeUrl}.kt` 处理不同规则语法、编码与相对地址，`model/webBook/BookChapterList.kt` 和 `BookContent.kt` 处理目录及正文分页。 |
| [zsyo/go-novel · cc92397](https://github.com/zsyo/go-novel/tree/cc923972c15d164818590d274d5bbc464351dce1) | AGPL-3.0。`internal/model/rule.go` 定义以 So Novel 为目标的 JSON 字段。`internal/core/{extractor,book_parser,chapter_downloader}.go` 分开实现 HTML CSS/XPath 提取、目录、分页正文和下载。其字段和执行范围与 MFetch 都有差异，不能互换配置。 |
| [novel-downloader · fd5fa5a](https://github.com/404-novel-project/novel-downloader/tree/fd5fa5af174e06c650935f14273aaca5224163b2) | AGPL-3.0。继续参考 `src/rules/special/original` 内各站专用规则、`src/main/{Book,Chapter}.ts` 的任务状态和 `src/save/epub.ts` 的输出边界。 |

本轮采用窄范围 JSON 规则，独立实现 HTML 标签、类、ID、组合及后代选择，支持同站相对链接、目录和单章分页、锁章、UTF-8/GBK/GB18030。源码使用已有 `x/net` 与 HTTPS 公网传输守卫，运行依赖和许可证清单均无新增。路由保留原生适配器，桌面仅加载用户放入配置目录的规则，CLI 显式选择文件。内容版本由书源 ID、规则指纹、作品 URL 和章节 ID 确认。遇到重叠规则要求明确配置，当前没有已验证的同作跨源匹配数据，界面展示当前正文来源。

两套独立 HTML 夹具覆盖作品信息、目录、分卷、重复项、锁章及正文分页；归档验证覆盖四种格式、章节缓存复用、来源隔离和同名发布。Windows 实际队列和前端走同一归档核心。阶段入口与示例见[本地文学书源用法](cli.md#本地文学书源)。

真实来源验证中，作者官网公开提供 Little Brother 的 HTML 下载，实际读到下载页与公开 HTML。当前 Windows DNS 将该域名解析到 TUN 的合成地址，应用公网传输层拒绝连接，未完成生产客户端的真实归档。没有新增内置规则或平台。[作者下载页及保存许可](https://craphound.com/littlebrother/download/)

用户在本机验证了 go-novel-dl 的番茄书目及免费章节下载。这条证据用于评估原生路线。本轮没有重新执行相同下载，也没有把第三方程序的结果标成 MFetch 支持。晋江、起点、长佩和 AO3 沿用上述实测边界。

验收覆盖 Go 全量、书源核心 80.4% 语句覆盖、前端契约、TypeScript、Vite、MyGo IPC 和 Windows amd64 构建。Playwright 使用前端模拟验证 7、10、12 个品牌的布局、明暗主题及选章面板。合成书源 EPUB 通过 EPUBCheck 5.3.0 零错误、零警告校验，MuPDF 解析了分卷目录并渲染正文。按 04.1.E 最终程序体积对比，Windows 主程序从 17,413,632 字节增长到 18,267,136 字节，约增加 834 KiB。新增规则未引入运行依赖。

## 04.1.N.1 番茄小说原生接入与真实书源归档 · 2026-12-05

- **番茄小说原生接入（GO，仅限官方公开可访问章节）**：新增独立 Go 适配器 `core/extractor/fanqie`，使用 `net/http` + `httpguard` 接入官方作品页（`/page/{bookId}`）、章节阅读页（`/reader/{itemId}`，反查所属作品）及完整目录接口（`/api/reader/directory/detail`）。目录按上游实际字段（`isChapterLock`、`needPay`、`isPaidPublication`、`isPaidStory`）区分可访问、锁定、状态未知与不可用章节，不硬编码章节数量。锁定与未知状态章节在发出正文请求前直接拒绝，不绕过付费/锁章，不依赖第三方正文服务。官方阅读页公开字体 `dc027189e0ba4cd.otf`（SourceHanSansSC 子集，SIL OFL 1.1）对应的 362 个私用区字形码点已由公开字体独立对照还原；若字体版本变化或出现未映射私用区码点、跨作品错章或试读截断，直接报错拒绝保存。
- **真实番茄实测**：对真实样本《我不是戏神》（`https://fanqienovel.com/page/7276384138653862966`，三九音域）完成书目解析、1,928 章分卷目录识别（10 章可归档，1,918 章锁定）、章节链接反查、第 11 锁章拒绝，以及第 1-3 章 EPUB（含官方封面与分卷导航）及第 1 章 TXT/Markdown/DOCX 真实归档；EPUB 通过 EPUBCheck 5.3.0 零错误零警告校验与 MFetch 本地阅读器解析。未对全书 1,928 章发起批量下载。
- **第一个真实规则书源归档**：以中文维基文库（`zh.wikisource.org`，公共领域 / CC BY-SA 4.0）《西遊記》（吳承恩，100 回）完成实网规则验证。针对真实 HTML 站点最小扩展了 `exclude` 正文去噪选择器与 `<dl>/<dt>/<dd>` 诗句转换，成功归档第 1-3 回 EPUB（零噪音正文、EPUBCheck 5.3.0 零错误零警告、MFetch 本地阅读器打开与 `-resume` 复跑验证）。前端 Hash 路由站点（如 `bqg693.cc`）仅作架构观察，未纳入内置来源。
- **原始平台与备选来源切换**：作品身份与当前正文来源分离，仅在本地显式声明作品绑定（`alternates`）时于小说选择器展示互斥的“原始平台 / 备选来源”切换区；切换时重新读取目标来源目录，核对作者与书名差异提示，不混合版本，下载任务与历史记录固定实际正文来源。单源作品隐藏切换区。本轮采用可控双源夹具完成切换与隔离验证，真实同作双源实网链路待后续补充。
- **网络与公共预算**：`httpguard` 细分 `ErrTunFakeIP` 与一般非公网错误并复用环境变量/系统只读代理；自定义书源默认拒绝 TUN Fake IP，提供桌面设置与 CLI `-allow-tun-fakeip` 显式开启（仍禁止本地域名与私网 IP）。番茄与自定义书源正文请求均接入公共 `downloader.Do` 连接预算、限速与流量统计。
- **工程与体积**：Go 全量测试、前端 9 项契约测试、`go vet ./core/... ./pkg/... ./cmd/...`、`CGO_ENABLED=0 go build ./...`、`mygo generate`、TypeScript + Vite 构建与 Windows amd64 桌面构建均通过。未新增任何 Go 或前端运行依赖；`MFetch.exe` 从 `18,267,136` 字节增至 `18,383,360` 字节（约 `+113.5 KiB`）。
- **剩余事项**：AO3、晋江、起点、长佩仍维持既有边界；官方番茄分享短链待取得真实可用样本后再补充；真实同作双源实网切换与桌面视觉细节待用户验收。

## 04.1.N.2 动态书源解析与备选来源发现 · 2026-12-05

- **动态文学站点结构调研**：调研四类常见结构并核对前端 Hash 路由样本（`https://www.bqg693.cc/#/book/341/`，仅作架构研究，不建规则、不抓正文）：
  1. 服务端静态 HTML（如维基文库、Standard Ebooks）——由既有 CSS 选择器覆盖；
  2. 静态 HTML 内嵌 JSON（`<script type="application/json">` 或 `window.__INITIAL_STATE__ = {...}`）——纯 Go 可在无 JS 运行时条件下安全定位与解析；
  3. 独立 JSON API（作品/目录/正文分别返回结构化 JSON）——纯 Go 有限点分路径可直接提取；
  4. 前端 Hash 路由 SPA（页面主入口为最小壳 HTML 如 `<div id="app"></div>`，通过 `#/book/{id}/` 驱动客户端请求后端接口）。样本 `/js/read.js` 确认其采用 `#/book/{id}/` 路由并打包了 `CryptoJS`（含 `Hasher`/`SHA1`）用于前端接口处理。结论：**明文 JSON 接口的 Hash 路由 SPA、内嵌 JSON 与独立 JSON API 均可在纯 Go 规则内受控覆盖**；需要执行客户端混淆 JS、加密算法、无头浏览器或绕过反爬/验证的站点明确划在纯 Go 书源边界之外，不引入 JS 引擎与浏览器运行时。
- **规则最小扩展（独立实现，未复制 AGPL/GPL 源码）**：继续以受控 JSON 规则为基线（沿用既有参考快照 `go-novel-dl · fa5f177`、`Legado · 330e606`、`zsyo/go-novel · cc92397`、`novel-downloader · fd5fa5a` 的架构分层经验，独立编写全部 Go/TS 代码），新增：
  - 有限点分 JSON 路径（仅字母/数字/下划线与 `.` 分隔，拒绝函数调用、通配符与完整 JSONPath，响应体积 ≤ 4 MiB、嵌套深度 ≤ 32）；
  - `dataFormat: "json"`、`embedScript` / `embedVar` 内嵌 JSON 提取、`bookFragment` Hash 路由命名捕获、`bookApi` / `tocApi` / `chapterApi`、模板安全渲染（拒绝路径穿越与协议注入）及 `chapterId` / `chapterTitle` / `status`；
  - 可选 `search` 区块（支持 JSON / HTML 搜索与 `urlTemplate`，单源最多 12 条，严格经 `Matches()` 与同域 HTTPS 守卫过滤）。
- **按需备选来源发现与诚实作品匹配**：新增 `core/media/book_source_discovery.go` 与 `DesktopService.DiscoverBookSources` / `CancelBookSourceDiscovery`。严格**按需触发、可随时取消**（最多查 8 个已启用可搜索书源，并发上限 2，单源 10 秒超时，单源失败隔离）；解析作品时绝不自动全网扫描。匹配分级严格区分 `high`（书名与作者一致）、`insufficient`（标题一致但缺作者，提示待核对）、`mismatch`（同名异作者，显式告警存在差异）与 `unrelated`（过滤），绝不把仅同名等同为同一作品。切换至发现的备选源后强制重新读取目标真实目录，绝不复用原平台目录，历史与下载固定实际正文来源。
- **桌面轻量书源管理与 UI**：设置抽屉新增「本地文学书源」区块，支持导入 `.json`（复用 `booksource.LoadWithOptions` 严格校验与热重载）、列表展示启用/搜索状态、启用/停用切换（`.state.json` 持久化，停用后立即退出匹配/搜索/下载）、删除本地配置与打开目录；不做在线书源市场、不内置第三方规则、不做可视化规则编辑器。`BookSourcePicker.vue` 保留单源隐藏多源区块规则，仅在存在可搜索书源时展示「查找备选来源」按需入口，并沿用固定文案「原始平台 / 来自作品原始发布平台」与「备选来源 / 来自网络数据，请自行甄别」及匹配置信度徽章。
- **真实开放许可跨站双源实网验证**：
  - 中文维基文库（`zh.wikisource.org`，MediaWiki JSON 搜索 API）：CLI `book search` 实网搜“朝花夕拾”返回《朝花夕拾》条目；
  - 真实开放许可双源（`Standard Ebooks (CC0)` HTML 搜索 + XHTML 章节 与 `English Wikisource (Public Domain)` JSON 搜索 API + HTML 章节，同一公有领域作品《Dracula》）：实网解析 Standard Ebooks 27 章目录 -> 在线按需发现 English Wikisource 候选并因缺少作者诚实标为 `insufficient` -> 互斥切换并重新加载英文维基文库 27 章真实目录 -> 双源各自归档第 1-2 章生成 EPUB（`27,496 B` 与 `27,590 B`），两份 EPUB 均以 `0 fatals / 0 errors / 0 warnings / 0 infos` 通过 EPUBCheck 5.3.0，并被 MFetch 本地阅读器（`core/ebook.Open`）正常解析目录与正文；
  - 默认 TUN Fake IP 保护实网复核：未显式传入 `-allow-tun-fakeip` 时明确拦截，不放宽任何 SSRF/本地/私网保护；番茄小说单元测试回归通过。
- **本地可控夹具验证**：新增 `core/booksource/structured_test.go`、`core/media/book_source_test.go` 与 `internal/desktop/book_source_test.go`，覆盖 Hash 路由 SPA + 独立 JSON API、`<script>` 与 `window.__STATE__` 内嵌 JSON、目录/正文分页、路径穿越拒绝、嵌套深度上限、搜索取消、单源失败隔离、同名异作者与缺作者分类、规则变更拒绝、来源缓存隔离、导入/停用/删除热重载。
- **工程检查与产物对比**：`gofmt`、全量 `go test -count=1 ./...`、`go vet ./core/... ./pkg/... ./cmd/...`、`CGO_ENABLED=0 go build ./...`、前端 9 项契约测试、`mygo generate`、`vue-tsc` + Vite 构建、Playwright 明暗主题交互与截图验收、Windows amd64 `pnpm run mygo:build` 全部通过。未新增任何 Go 或前端运行时依赖；`build/windows-amd64/MFetch.exe` 从 `18,383,360` 字节增至 `18,500,096` 字节（约 `+114 KiB`）。

## 04.1.N.3 内置文学搜索渠道与备选来源实用化 · 2026-12-05

- **参考项目专项研究（`go-novel-dl · fa5f1774`，AGPL-3.0，独立实现、未复制源码）**：
  - 核查 `internal/site/{registry,biquge345,biquge_common,fsshu}.go` 及三个渠道的实网页面结构：
    - `biquge5`（`https://www.biquge5.com`）与 `fsshu`（`https://www.fsshu.com`，带 `/biquge/` 前缀）：共享同构模板——`GET /search.php?q=...` 返回 `<dl>` 卡片（书名含 `[分类]` 前缀，作者位于 `<dd class="book_other">` 文本前缀）、书页元数据位于 `<meta property="og:novel:*">`、目录按 `index_2..N.html` 分页（注意 `<script>` 中含 `index_99999.html` 占位符，必须仅解析 `<a class="page-link">`）、正文按 `{cid}_2..k.html` 分页并包裹于 `<article>`；
    - `biquge345`（`https://www.xbiquge345.com`）：使用 `POST /s.php` 表单搜索（附带会话 Cookie 软限流，连续搜索可能进入约 17–35 秒冷却返回空列表）、单页全量目录（`ul.info a`）与 `#txt` 正文（含固定分页提示、站点域名广告与重复章节标题行）。
  - **规则 vs 原生 Go 边界**：由于 `POST` 表单、独立匿名会话 CookieJar、`og:*` 元数据、分类前缀剥离、多页数字目录分页（需规避脚本里的 `index_99999.html`）与多页正文拼接/去噪超出受控静态 JSON 规则的合理范围，本轮不盲目扩张规则引擎，而是独立编写精简 Go 原生内置提供方，并与自定义 JSON 书源共用统一的 `BookProvider`、`BookSources`、`DiscoverBookSources`、`SwitchBookSource`、缓存隔离与归档流水线。
- **开箱即用内置搜索渠道与冲突防护**：
  - 随应用内置 `biquge5`、`fsshu`、`biquge345` 三个后台搜索渠道（`Builtin=true`，`DirectMatch=false`，不抢占首页直链入口，不增加首页平台图标，无需向 AppData 拷贝文件）；
  - 全新空配置目录启动即默认启用；支持在「设置 → 文学书源」中区分「内置来源 / 自定义来源」、停用/启用任意内置渠道（`.state.json` 持久化），且明确禁止物理删除内置来源；
  - 导入自定义 JSON 书源时，若与内置/既有书源 ID 冲突或域名重叠，明确报错拒绝，绝不静默覆盖；
  - 全部内置渠道复用 `httpguard` 同域 HTTPS 守卫、`downloader.Do` 公共预算/限速与默认关闭的 TUN Fake IP 策略，零凭证泄露。
- **真实候选匹配与排序改进**：
  - 在 `ClassifyWorkMatch` 中增加分类前缀剥离、续集/衍生/SEO 拼接标题识别（如《凡人修仙传仙界篇》《我不是戏神陈伶赵乙》降级为 `insufficient` 提醒核对；异作者衍生/同人如《十日终焉我成魔》《凡人修仙传之鸿蒙道种》直接过滤；纯同名异作者保留并显式标为 `mismatch`）；单源已命中 `high` 匹配时对该来源额外 `insufficient` 条目做温和收敛（最多保留 1 条），避免 SEO 拼接变体刷屏。
  - 备选卡片保留固定文案「原始平台 / 来自作品原始发布平台」与「备选来源 / 来自网络数据，请自行甄别」，补充展示候选书名、作者与加载目录后的真实章节数。
- **实网开箱即用与归档验证**：
  - **全新空目录开箱即用**：不导入任何 JSON，自动加载 3 个内置渠道并实网解析番茄《我不是戏神》（1,928 章）→ 按需发现 3 个渠道正作（`high` 置顶）→ 切源重读 `biquge345` 1,926 章完整目录；
  - **真实候选匹配**：《十日终焉》（过滤《十日终焉我成魔》，命中 `biquge5`/`fsshu` 正作）与《凡人修仙传》（命中正作 `high`，续集《凡人修仙传仙界篇》标 `insufficient`，过滤异作者衍生）均符合预期；
  - **真实公有领域归档**：通过内置渠道 `biquge5` 搜索发现公有领域《西游记》（吴承恩，`/1_1303/`，自动过滤 10+ 衍生同人）→ 切源读取分页目录（101 章正序）→ 归档第 1–2 回生成 `西游记（选集）.epub`（`30,165 B`），通过 **EPUBCheck 5.3.0**（`0 fatals / 0 errors / 0 warnings / 0 infos`）与 MFetch 本地阅读器（`core/ebook.Open`）校验。
- **工程检查与产物对比**：`gofmt`、全量 `go test -count=1 ./...`、`go vet ./core/... ./pkg/... ./cmd/...`、`CGO_ENABLED=0 go build ./...`、前端 9 项契约测试、`mygo generate`、`vue-tsc` + Vite 构建、Playwright 明暗主题交互与截图验收、Windows amd64 `pnpm run mygo:build` 全部通过。未新增任何 Go 或前端运行时依赖；`build/windows-amd64/MFetch.exe` 从 `18,500,096` 字节增至 `18,599,936` 字节（约 `+97.5 KiB`）。
- **已知访问与边界限制**：
  - `biquge345` 的 `/s.php` 存在会话级软限流冷却（短时间连续检索可能返回空结果，其他渠道不受影响）；
  - 本机使用 TUN 虚拟网卡（Fake IP `198.18.0.0/15`）时，需在设置中显式开启「本地书源兼容 TUN 网卡」或配置代理；
  - 本轮不收录付费/登录站，不对未确认授权的作品执行正文全本抓取。

## 04.1.N.3.Z 文学归档稳定性与章节下载调度修复 · 2026-12-05

- **真实问题定位（番茄《我在精神病院学斩神》2,033 章桌面实测诊断）**：
  - **目录切换出错与超时**：旧 `builtinHTTP` 内部 `gate=1` 将 21 页目录强制串行（`biquge5` 12.07s、`fsshu` 52.29s 超时）；同时 `fsshu` 章节链接带字母前缀 `c`（`/biquge/0_956/c993195.html`），被旧纯数字正则全部过滤；
  - **异常暂停与丢错**：`ArchiveBookSource` 串行且无瞬时重试/局部失败隔离，任一章瞬时失败即中止整书归档，且 `download_queue.go` 统一用固定文案覆盖真实错误并丢失暂停原因；同时 `snapshot.go` 未保存 `BookSource` 快照导致切源与下载每次重拉目录；
  - **分页正文截断风险**：`biqugePagedProvider.Body` 后续分页失败直接 `break` 返回部分正文并可能写入成功缓存；
  - **长篇限制与内存**：旧 300,000 DOM 节点一刀切会拦断 2,000+ 章长篇且将全部章节 DOM 驻留内存；
  - **候选与卡片 UI**：《我在精神病院学斩神百度百科》进入候选列表；`useDownloads.ts` 创建书源卡片漏传封面且 `download_queue.go` 暂停/重启未持久化封面；无封面文档卡片居中标题与居中状态遮罩重叠。
- **核心修复**：
  - **分页正文完整性与旧缓存隔离**：`biqugePagedProvider` / `biquge345Provider` 规则指纹升级至 `v2` 自动隔离旧版不完整缓存；分页正文严格从 DOM `<a>` 追踪下一页，后续页失败/空正文/正文重复/容器缺失/超过 16 页上限一律显式报错，绝不写入成功检查点；目录分页超限（120 页）与章节超限（5,000 章）明确报错绝不静默截断，修复 `fsshu` 的 `c` 前缀章节链接匹配；
  - **公共章节归档流水线（`core/media/book_source.go` + `core/ebook/write.go` + `lofter_docx.go`）**：保留 MFetch 逐章检查点、完整成品门槛与重启恢复优势，新增：持久检查点预扫描（恢复零重复请求）、仅对可恢复瞬时网络错误有限重试（最多 2 次，遵守 `Retry-After` 且可取消）、局部失败隔离 + 连续 5 次网络故障/3 次限频自动熔断、有界并发（`biquge*` 2 worker，严格服从 `downloader.Do` 公共预算与限速）、按原目录严格保序，以及 `ebook.Work.ChapterLoader` 流式 EPUB / `bufio.Writer` 流式 TXT & Markdown / 按需 DOCX 导出（单册纯文本上限 128 MiB），并增加 EPUB 封面预校验防止损坏封面阻塞正文归档；
  - **目录快照复用与错误语义**：修复 `snapshot.go` 保存文学目录快照、`SwitchBookSource` 非破坏性切源（失败保留原快照）、任务入队冻结后端校验的 `catalog.json`（含 SHA-256 校验，恢复前仍强制复核书源启用与规则指纹），并新增 `ProgressInfo.PauseReason` 区分用户主动暂停与网络/限频/章节失败暂停，完整保留原始错误链；
  - **候选筛选与卡片修复**：过滤百科/简介/书评/同人等非正文条目，高置信要求归一化作者严格相等；`BookSourcePicker.vue` 收敛公共备选说明并默认折叠「其他待核对候选」；修复 `useDownloads.ts` 与 `DownloadTask.CoverPreview` 封面持久化，重构 `DownloadCard.vue` / `DownloadProgressOverlay.vue` 消除无封面文档卡片标题与状态遮罩重叠。
- **验证与实测结果**：
  - **实网复测《我在精神病院学斩神》**（仅公开书目与目录，未抓商业正文）：`biquge345` `1.346s`（2,045 章）、`biquge5` `7.669s`（2,033 章）、`fsshu` `4.869s`（2,033 章），《我在精神病院学斩神百度百科》已过滤；
  - **可控故障注入与 2,000 章实测**：新增 [book_archive_resilience_test.go](file:///C:/Code_Home/2_projects/media-fetcher/core/media/book_archive_resilience_test.go) 与桌面端重启恢复测试，覆盖瞬时重试、局部失败隔离、断网熔断、`Retry-After` 等待与取消、分页残缺/重复拒绝、目录失败与超限、损坏缓存重取、文件名冲突顺延、暂停重启零重复拉目录；性能对照（100 章 × 15ms 延迟）：串行 `2.999s` vs 2 并发 `1.442s`（~2.08×），全缓存复用 `292ms`/`319ms` 且零网络请求；2,000 章长篇流式 EPUB（`1,042,118 B`，7.73 MB 原文）堆内存仅 `4.4 MiB`（峰值系统内存 `21.0 MiB`），以 `0 fatals / 0 errors / 0 warnings / 0 infos` 通过 **EPUBCheck 5.3.0** 与 `core/ebook.Open` 首/中/末章校验，并复用缓存完成 TXT/Markdown/DOCX 验证与 5,000 章边界检查；
  - **竞态检测说明**：本机 Windows 环境未安装 `gcc`（`cgo: C compiler "gcc" not found`），因此未能在本地执行 `go test -race`，已在代码层面通过互斥锁与不可变快照保护共享状态；
  - **工程检查与构建**：`gofmt`、全量 19 个 Go 包测试、`go vet ./core/... ./pkg/... ./cmd/...`、`CGO_ENABLED=0 go build ./...`、9 项前端契约测试、`mygo generate`、`vue-tsc` + Vite、Playwright 无封面卡片防重叠/暂停原因/折叠候选截图验收与 Windows amd64 `pnpm run mygo:build` 全部通过；零新增依赖，`MFetch.exe` 从 `18,599,936` 字节增至 `18,674,688` 字节（约 `+73 KiB`）。

## 04.1.N.4 晋江文学城原生接入与文学归档体验优化 · 2026-12-05

- **参考项目与晋江站点实测研究（独立实现，未复制 AGPL/无协议源码）**：
  - 只读核查 `zhufree/jjwxc-novel-crawler`（`4b2a648`，未声明开源协议）、`404-novel-project/novel-downloader`（`30c48da` / `fd5fa5a`，AGPL-3.0）及 `guohuiyuan/go-novel-dl`（`fa5f177`，确认无晋江实现），明确排除所有历史 Android API、DES/AES 网页解密、登录 Token 与 OCR 字体映射分支。
  - **关键实网发现**：`www.jjwxc.net` 桌面页在部分缓存节点会直接下发 `Content-Encoding: gzip`（魔数 `1f 8b`）且主体采用 `GB18030` 编码（HTTP 头常省略 charset）；此前调研因客户端关闭自动解压导致读到压缩二进制。统一执行有界 gzip 解压 + `GB18030`/UTF-8 解码后，桌面书页（`table#oneboolt`、`itemprop="articleSection"/"author"/"updataStatus"`、`#novelintro`、`.noveldefaultimage`、`b.volumnfont`、`<tr itemprop="chapter">`）与免费阅读页（`div.noveltext` / `#paragraph_comment_content`、`<script id="note_str">` 作者有话说）均可纯 Go 稳定解析；同时核实 `i9-static.jjwxc.net` 封面存在响应头声明 `image/jpeg` 但实际为 PNG 字节的情况，封面 MIME 严格以 `image.DecodeConfig` 真实结果为准；VIP 章节匿名请求会 `302` 重定向至 `my.jjwxc.net/onebook_vip.php`，锁章页返回“被作者或网站管理员锁定或删除”，不存在作品返回“该文不存在或者已经删除”。
- **晋江文学城原生接入（`GO`，仅限官方匿名公开免费章节）**：
  - 新增独立 Go 提取器 `core/extractor/jjwxc`（注册为第 9 个原生平台，零新增依赖），支持桌面（`www.jjwxc.net/onebook.php?novelid=...[&chapterid=...]`）与移动（`m.jjwxc.net/book2/...`、`wap.jjwxc.net/book2/...`）链接识别与规范化，严格按页面真实状态区分 `available`、`locked`（锁章/VIP）与 `unknown`，绝不硬编码免费章节数；VIP/锁章/未知状态在发出正文请求前即被硬拒绝；复用既有 `BookSourceWork`、目录快照、章节缓存、队列、TXT/MD/DOCX/EPUB 导出、LocalReader、CLI 与 `BookSourcePicker.vue`；
  - **实网验证**：对《魔道祖师》（`novelid=2368172`，完结，126 章：24 可归档 / 102 VIP 不可访问）桌面与移动章节页及《晋江文栏特效代码》（`novelid=64399`，连载，72 章多卷：69 可归档 / 3 锁章 `[锁]`）完成解析；真实归档第 1–2 免费章为 EPUB（`214,924 B`，含官方 PNG 封面与作者有话说）及第 1 章 TXT/Markdown/DOCX，EPUB 通过 **EPUBCheck 5.3.0**（`0 fatals / 0 errors / 0 warnings / 0 infos`）与 MFetch `core/ebook.Open` 校验，第 25 VIP 章明确拒绝；实网验证《魔道祖师》通过 `DiscoverBookSources` 发现 `biquge345` / `fsshu` 高置信备选源并切换至 `biquge345`（238 章），高置信切源后优先保留原站晋江封面。
- **章节下载分阶段剖析与性能优化**：
  - 先在本地可控 TLS 服务器与 2,000 章归档上做分阶段剖析，定位三大瓶颈：① `ArchiveBookSource` 阶段一对未下载章节逐章创建空子目录并 `OpenRoot`；② `ebook.CheckpointChapter` 对纯文本章节逐章 `f.Sync()` 触发数千次 NTFS 刷盘阻塞；③ `builtinHTTP` 固定 `minSpacing=80ms` + 2 worker + `httpguard` 默认 `MaxIdleConnsPerHost=2` 限制高并发吞吐与长连接复用，且 `waitSlot` 先于 `gate` 存在并发穿透 `Retry-After` 风险。
  - 优化措施：阶段一一次性扫描已有子目录、按需创建章节目录；纯文本检查点保留临时文件原子发布 + SHA-256 校验并移除逐章 `f.Sync()`；`httpguard` 统一设置 `MaxIdleConnsPerHost=8`；`builtinHTTP` 修复 `gate`/冷却重查顺序、支持 `Accept-Encoding: gzip` 有界解压与自适应温和节流（默认 4 并发 / `35ms` 起跑间隔，遇 429/503 自动倍增退避并严格遵守 `Retry-After`），`parseBoundedHTML` 收敛为单次解析计数。
  - **优化前后对比**：2,000 章零网络本地归档从 `27.466s` 降至 `15.821s`（`-42.4%`，堆内存 `5.5 MiB`）；RTT=25ms 80 章从 `6.96s`（`11.5 ch/s`）提升至 `3.38s`（`23.7 ch/s`，`2.06×`）；RTT=120ms 32 章从 1-worker `4.248s`（`7.5 ch/s`）/ 2-worker `3.010s`（`10.6 ch/s`）提升至 4-worker `1.517s`（`21.1 ch/s`，比 2-worker 快 `1.98×`，仅 4 次 TLS 握手、28 次连接复用）。
- **四项工程与 UI 体验修复**：
  - **并发进度严格单调**：`ArchiveBookSource` 改为在独立 `progressMu` 下串行发射最新单调进度（不持有业务锁 `mu`），确保 `Ready` 绝不回退且 `Publishing` 不会被迟到事件覆盖；
  - **EPUB 封面总像素统一校验**：在 `core/ebook` 导出统一 `ValidImageConfig` / `ValidImageBytes`，与 `validEPUBCoverBytes` 对齐最大宽高及总像素数（`MaxImagePixels`）并拦截截断坏图，不合法封面自动跳过不阻断正文归档；
  - **高置信切源原站封面优先**：`extractSnapshot` 持久保留最初验证的原站封面（同步放宽 `boundedCoverPreview` 至 `512 KiB` 覆盖真实 200KB+ 封面），高置信同作切源优先保留原站封面贯穿卡片、队列、重启恢复、历史与 EPUB；原平台无封面时回退备选封面；不匹配候选不强行套用原封面；
  - **下载列表加载圈与九平台整合**：`DownloadListItem.vue` 向 `DownloadProgressOverlay.vue` 传递 `:hasCover` 与 `compact`，为 `.spinner` 增加 `flex-shrink: 0; aspect-ratio: 1` 与列表紧凑尺寸 `22×22px`，移除列表缩略图重复书名与活动态底层占位图标重叠；首页接入第 9 个平台「晋江文学城」（原创 MIT 几何书卷图标，不新增第三方依赖），Playwright 验证 1100×760 明暗双主题单行居中、零纵向滚动条、列表加载圈 `22×22px`（`diff = 0`）与 `prefers-reduced-motion` 正常。
- **工程检查与产物对比**：`gofmt`、全量 20 个 Go 包离线单元测试、`go vet ./core/... ./pkg/... ./cmd/...`、`CGO_ENABLED=0 go build ./...`、9 项前端契约测试、`mygo generate`、`vue-tsc` + Vite、Playwright 截图与几何断言、Windows amd64 `pnpm run mygo:build` 全部通过；本机仍无 `gcc`（未执行 `go test -race`）；零新增 Go/前端依赖，`build/windows-amd64/MFetch.exe` 从 `18,674,688` 字节增至 `18,772,480` 字节（约 `+95.5 KiB`）。

## 04.1.N.5 长佩与起点实网评估、起点原生接入与文学体验收尾 · 2026-12-06

- **长佩文学（`gongzicp`，结论：`NO-GO`）**：
  - 只读参考 `404-novel-project/novel-downloader`（`30c48da`，AGPL-3.0）后开展实网独立验证（样本 `novel-273600`《有名》）。
  - 实测结果：`www.gongzicp.com` 与 `m.gongzicp.com` 作品页/阅读页均返回 `4,950 B` 纯前端 Vue SPA 壳（零 SSR 书目/目录/正文），`wap.gongzicp.com` TLS 握手超时；匿名 `webapi/novel/novelInfo` 与 `chapterGetList` 返回 HTTP 200 JSON（书目、分卷、付费/锁章状态齐全），但 `webapi/novel/chapterGetInfo` 即便针对完全免费的第 1 章（`chapterPrice=0`、`chapter_ispay=0`，含 `m.gongzicp.com` 与 `renderType=0` 参数复核），其 `chapterInfo.content` 仍返回客户端 AES-CBC 密文（Base64）。
  - 依据本阶段红线（不引入客户端协议/密钥破解、不将元数据/目录解析冒充正文归档），长佩定性为 `NO-GO`，**不接入正式支持平台，不加入首页图标**。
- **起点中文网（`qidian`，结论：`GO`，仅限官方公开免费章节）**：
  - 只读参考 `404-novel-project/novel-downloader`（`30c48da`）与 `guohuiyuan/go-novel-dl`（`fa5f177`，均为 AGPL-3.0）后独立实测：`www.qidian.com` 桌面直连仍返回 HTTP 202 风控探针，但官方公开移动端 SSR 页 `https://m.qidian.com/book/{id}/`、`/book/{id}/catalog/`、`/chapter/{id}/{cid}/` 在标准 Go HTTP/1.1（`httpguard`）下稳定返回 HTTP 200 及完整 `<script id="vite-plugin-ssr_pageContext">` JSON 与明文免费正文（`cES=0`、`fEnS=0`、`vipStatus=0`），官方封面 `https://bookcover.yuewen.com/qdbimg/349573/{id}/600` 稳定返回 HTTP 200 JPEG；VIP 章节匿名页返回 `vipStatus=1, isBuy=0` 的截断试读片段，不存在作品返回 HTTP 404。
  - 新增独立 Go 提取器 `core/extractor/qidian`（注册为第 10 个原生平台，零新增依赖），支持 `www.qidian.com`、`qidian.com`、`m.qidian.com`、`book.qidian.com/info/{id}` 与 `vipreader.qidian.com/chapter/{id}/{cid}` 链接解析；严格依据目录 `vS` / `sS` 标记免费与 VIP 锁定章（绝不硬编码免费章数），并在发请求前与正文解析时双重拦截 VIP 试读、加密章（`cES/fEnS != 0`）、风控 202 与字数严重不足片段；严格遵循 `httpguard` 域名白名单、`downloader.Do` 与 `Retry-After` 退避约束。
  - **实网验证**：对《诡秘之主》（`1010868264`，已完结，1,418 章：130 章可归档 / 1,288 章 VIP 锁定）桌面作品链接与移动章节链接完成解析；归档第 1–3 免费章生成 `诡秘之主（选集）.epub`（`230,924 B`，含 211,988 B 官方封面与分卷导航）及第 1–2 章 TXT/Markdown/DOCX，EPUB 以 `0 fatals / 0 errors / 0 warnings / 0 infos` 通过 **EPUBCheck 5.3.0** 与 MFetch `core/ebook.Open` 校验；第 131 VIP 章被明确拒绝；实网验证 `DiscoverBookSources` 发现 `biquge5` / `fsshu` 高置信备选源（并将续集《诡秘之主2宿命之环》降级为 `insufficient`），切换至 `biquge5`（1,453 章）后优先保留起点原站封面。
- **原生文学平台公共分派收敛**：在 `core/extractor` 定义最小可选扩展契约 `BookChapterSource` 与 `NativeBookExtractor`（`fanqie`、`jjwxc`、`qidian` 统一实现，不强迫非小说平台实现、不新增第二注册表、不保留废弃双轨旧接口），在 `core/media/sites.go` 新增 `IsNativeBookSite`；消除了 `internal/desktop/book_source.go`、`internal/desktop/output.go` 与 `cmd/media-fetcher-cli/main.go` 中按平台复制的 `fanqie`/`jjwxc` 类型分派与直接导入。
- **晋江 `Retry-After` 修复与统一限流错误**：将 `RateLimitError` 与 `ParseRetryAfter`（支持整数秒、HTTP-date 与非法值默认回退）下沉至 `core/extractor/errors.go`，修复 `core/media/book_source.go` 中 `retryDelayForError` 缩短合法 `Retry-After` 的边界；修复 `core/extractor/jjwxc/jjwxc.go` 在 429/503 时不再写死 `3s`，完整解析并遵守 `Retry-After` 冷却期（长冷却直接返回可恢复 `*extractor.RateLimitError` 绝不提前发请求、等待冷却期间支持上下文取消），并同步覆盖到 `qidian`；在 `jjwxc_test.go` 与 `qidian_test.go` 补充针对性回归测试。
- **说明（§9 章节缓存恢复语义核查）**：按用户本轮明确指示跳过，不扩大改动范围。
- **EPUB 阅读器长简介折叠与首页 10 平台布局**：
  - `frontend/src/components/viewer/LocalReader.vue` 对超长作品简介默认按 5 行折行收起（保留合理段落换行 `white-space: pre-line`），仅在真实纵向溢出时显示「展开简介 / 收起」轻量按钮，切书时自动重置，短简介不展示多余按钮，不影响目录、跳章、阅读位置恢复及导出的 EPUB 元数据；
  - 首页新增第 10 个正式平台「起点中文网」（原创 MIT 几何图标、`--site-badge-qidian: #d62828`），将 `HomeView.vue` 主内容最大宽度温和调整至 `760px`、`SupportedSites.vue` 横向间距微调至 `8px`，不压缩图标或字号、不动创意字标；Playwright 实测 1100×760 明暗双主题单行居中、零纵向滚动条（`760 / 760`），640×760 窄窗自然 2 行折行且零横向溢出，长/短简介切换与切书重置全部通过。
- **工程检查与产物对比**：`gofmt`、全量 21 个 Go 包离线单元测试、`go vet ./core/... ./pkg/... ./cmd/...`、`CGO_ENABLED=0 go build ./...`、9 项前端契约测试、`mygo generate`（`frontend/src/mygo.ts` 无漂移）、`vue-tsc` + Vite、Playwright 截图与断言、Windows amd64 `pnpm run mygo:build` 全部通过；本机未安装 `gcc`（未运行 `go test -race`）；零新增 Go/前端运行依赖，`build/windows-amd64/MFetch.exe` 从 `18,772,480` 字节增至 `18,844,160` 字节（约 `+70.0 KiB`）。

## 04.1.N.5.Z 长佩文学正文解析可行性复查与部分支持接入 · 2026-12-06

- **三层机制实网拆解（样本 `https://www.gongzicp.com/novel-273600.html`《有名》及 `read-1896248.html`）**：
  1. **服务端访问控制（免费 vs 付费）**：由服务端严格控制。免费章（`cid=1896248` / `1896253`）匿名返回 `chapterPrice=0, chapter_ispay=0, isSub=1, number=3674` 与 `14,892` 字节 Base64 密文；付费章（`cid=1953142`）服务端直接置零 `number=0` 并返回 16 字节空密文块（`24` 字节 Base64），未登录用户无法从服务端拿到付费正文。
  2. **客户端正文加密（内容保护）**：官方网页与移动页均为 `4,950 B` 纯 Vue SPA，`robots.txt` 禁止 `/read-*.html` 且页面无官方导出/下载功能；即便免费公开章节，`webapi/novel/chapterGetInfo` 的 `chapterInfo.content` 仍强制使用 AES-CBC 加密，由官方 SPA 客户端解密渲染。按本轮红线，不提取、不内置长佩客户端保护密钥，不解除内容保护。
  3. **独立反机器人滑块校验（阿里云验证码 2.0）**：Playwright 实测正常打开 `read-1896248.html` 时，SPA 请求 `chapterGetInfo` 返回 `check: 2`，随即加载 `AliyunCaptcha.js`（`cloudauth-device-dualstack.cn-shanghai.aliyuncs.com`、`captcha-open.aliyuncs.com`）拦截正文渲染直至人工完成滑动验证；纯 HTTP 连续匿名请求约 5 次后，服务端同样直接返回 `check: 2, number: 0` 与空密文 `K0+6A7kw8NJQDwGfBBGjKg==`。
- **技术路线评估**：
  - **纯 Go 原生正文归档**：因无官方明文/导出渠道，且受客户端 AES-CBC 内容保护与约 5 次后的服务端 `check: 2` 限频门控，**不可行**（保留自建合成密钥单元测试验证 Go 标准库 AES-CBC/UTF-8/HTML 处理能力，生产代码零密钥）。
  - **复用现有 MyGo v0.10.0 / WebView2**：源码审计 `github.com/egoist/mygo@v0.10.0` 确认其已具备 `PageOptions.Untrusted`（拒绝 IPC、丢弃 >4 KiB 消息、隔离跨站导航与弹窗）、`NewEphemeralSession()`、`Page.EvalContext`、`OnDOMReady` 及独立窗口生命周期；但长佩无官方导出入口，依赖 WebView2 读取渲染正文仍属浏览器脚本注入规避内容保护，且会反复触发阿里云滑块、引入独立 WebView2 渲染进程 CPU/内存开销并破坏 CLI 一致性，投入收益失衡，**停止采用**。
  - **最终结论：`B — 部分支持`**：长佩公开 `webapi/novel/novelInfo`、`chapterGetList`、`chapterGetInfo`（即便在 `check: 2` 下仍稳定返回 `novelInfo.id` 反查作品 ID）及官方封面 CDN `resourcecp-cdn.gongzicp.com` 均可在纯 Go `httpguard` HTTP/1.1 下无破解稳定工作，且无需改动 `NativeBookExtractor` 公共契约。
- **本轮实际实施与验证**：
  - 新增 [gongzicp.go](file:///C:/Code_Home/2_projects/media-fetcher/core/extractor/gongzicp/gongzicp.go) 与 [gongzicp_test.go](file:///C:/Code_Home/2_projects/media-fetcher/core/extractor/gongzicp/gongzicp_test.go)（含自建合成密钥 AES-CBC 处理验证测试与 `Retry-After` 回归测试），注册至 `core/media/sites.go` 与 `core/media/preview.go`；
  - 支持桌面/移动作品页（`novel-{id}.html`、`/novel/index/id/{id}`）与章节页（`read-{cid}.html` 反查作品）链接识别、书名/作者/状态/简介/官方封面及完整分卷目录；免费公开章如实标为 `unavailable`（「不可用」），付费/锁章标为 `locked`（「不可访问」），`BodyForBook` 直接拒绝原站正文归档且不发正文请求；
  - [BookSourcePicker.vue](file:///C:/Code_Home/2_projects/media-fetcher/frontend/src/components/media/BookSourcePicker.vue) 仅微调 5 行在单源场景展示 `book.matchWarning` 明确提示「长佩文学原站正文受内容保护与访问校验限制，暂不支持直接归档；可点击『查找备选来源』查看其他可用来源」；**未将长佩加入首页 `SupportedSites.vue` 正式支持平台与 README 正式支持表**；
  - **实网验证**：CLI 实网解析 `novel-273600.html` 与 `m.gongzicp.com/read-1896248.html`（《有名》，木更木更，已完结，94 章，可归档 0 章），`download` 命令拒绝直接归档（退出码 1）；桌面实网测试 `TestLiveGongzicpPartialDiscover` 验证官方封面预览（`20,847 B`）→ 按需发现 `fsshu`（`high` 置信，《有名》/木更木更）→ 切源读取 77 章目录且保留长佩原站封面（`keptOriginCover=true`）；Playwright 核验明暗双主题选择器提示、禁用下载按钮、状态标签及首页维持 10 个正式平台；
  - **工程与产物**：`gofmt`、`go vet ./core/... ./pkg/... ./cmd/...`、`CGO_ENABLED=0 go build ./...`、定向 Go 测试（`gongzicp` / `media` / `desktop` / `cli`）、`vue-tsc` + Vite、`test:clipboard` + `test:downloads` 与 `pnpm run mygo:build` 全部通过；零新增依赖，`frontend/src/mygo.ts` 无漂移，`build/windows-amd64/MFetch.exe` 从 `18,844,160` 字节增至 `18,898,432` 字节（约 `+53.0 KiB`）。

## 04.1.N.6 QQ 阅读原生接入与实网归档验证 · 2026-12-06

- **参考项目核查（`guohuiyuan/go-novel-dl · fa5f1774`，AGPL-3.0，独立实现、未复制源码）**：
  - 核查 `internal/site/qqreader.go` 及对应测试：其识别 `book.qq.com` 与 `ubook.reader.qq.com` 下的 `/book-detail/{bid}`、`/book-chapter/{bid}` 与 `/book-read/{bid}/{cid}`，通过官方公开 JSON 接口 `/api/book/detail`、`/api/book/detail/chapters`、`/api/book/read` 获取详情、完整目录与正文，依据 `free == 1`、`authStatus`、`encrypt`/`fontEncrypt` 区分公开免费章与受限章；付费/会员章仅允许在外部自行配置 Cookie 时访问，不涉及浏览器运行时或解密破解。
- **QQ 阅读实网可行性核验与与起点结构差异（样本 `https://book.qq.com/book-detail/59745972`《急急如律令》与 `25065098`《重生之女将星》）**：
  - 虽与起点同属阅文体系（详情中带 `brand` 与内部 `cbid`/`ccid`），但公开 Web 接口、ID 体系、目录与封面 CDN 完全独立：起点走 `m.qidian.com` SSR（`vite-plugin-ssr_pageContext`）、嵌套分卷 `vs[].cs[]` 与 `bookcover.yuewen.com`；QQ 阅读直接提供纯 JSON 接口 `https://book.qq.com/api/book/detail?bid=`、`/api/book/detail/chapters?bid=`、`/api/book/read?bid=&cid=`，使用 8 位 `bid` + 顺序 `cid`、扁平章节数组与腾讯云封面 CDN `wfqqreader-1252317822.image.myqcloud.com/cover/{last3}/{bid}/t5_{bid}.jpg`。
  - **免费章实测**：在标准 Go HTTP/1.1（`httpguard`）下稳定返回 HTTP 200 JSON，免费章（`free=1, authStatus=1, chapterVipFlag=0, encrypt=false, fontEncrypt=false, onlyMonthRead=false, showGotoApp=0`）直接返回完整明文正文（多以 `\r\n` 分段，部分书目为 HTML 段落），零加密、零字体混淆、零登录与滑块拦截。
  - **付费/会员与不存在边界**：付费章（如第 60 章 `cid=60`）虽返回 HTTP 200 且 `code=0`，但 `authStatus=0, chapterVipFlag=1, chapterPrice=15`，`content` 仅为约 203 字截断试读；不存在作品返回 HTTP 200 `code=0` 但 `title=""`、`totalChapters=0`。
- **最终结论：`A — GO`（正式接入为第 11 个支持平台）**：
  - 新增独立 Go 提取器 [qqreader.go](file:///C:/Code_Home/2_projects/media-fetcher/core/extractor/qqreader/qqreader.go) 与离线单测 [qqreader_test.go](file:///C:/Code_Home/2_projects/media-fetcher/core/extractor/qqreader/qqreader_test.go)，直接实现既有 `NativeBookExtractor` 与 `BookChapterSource` 契约，零新增公共接口与注册表；支持 `book.qq.com`、`www.book.qq.com`、`ubook.reader.qq.com` 与旧移动链接 `ubook.qq.com/5/intro.html?bid=...`；
  - 严格依据 `free == 1` / `purchased == 1` 分类章节（不硬编码免费数，过滤「封面页」等纯图占位项），发请求前与正文解析时多重拦截付费/会员/仅 App/加密/风控与字数严重不足试读，复用 `httpguard`、`downloader.Do`、`Retry-After` 与保守串行并发（`ArchiveConcurrency=1`）；
  - 前端接入为第 11 个正式支持平台「QQ 阅读」（原创 MIT 几何书本图标、`--site-badge-qqreader: #1677ff`），沿用现有首页响应式布局与 `BookSourcePicker.vue`，不缩小图标与字号、不提前做首页分类。
- **实网端到端验收**：
  - CLI 实网解析《急急如律令》作品页（`book-detail/59745972`）与章节页（`book-read/59745972/1`）：342 章（64 章可归档 / 278 章不可访问）；归档第 1–3 章生成 `急急如律令（选集）.epub`（`38,503 B`，含 `19,422 B` 官方封面）及第 1–2 章 `.txt`（`18,738 B`）、`.md`（`18,747 B`）、`.docx`（`18,974 B`）；第 60 付费章被明确拒绝（退出码 1）；
  - **EPUBCheck 5.3.0**：`0 fatals / 0 errors / 0 warnings / 0 infos`；
  - **LocalReader 与按需发现**（`TestLiveQQReaderBookSourceSwitch`）：`core/ebook.Open` 正常读取封面、3 项大纲与首章正文；`DiscoverBookSources` 发现同名异作者候选（《急急如律令》/ 九包子）并准确标为 `mismatch` 不误用原站封面；Playwright 核验 11 平台明暗主题与零横向溢出。
- **工程检查与产物对比**：`gofmt`、`go vet ./core/... ./pkg/... ./cmd/...`、`CGO_ENABLED=0 go build ./...`、全部 22 个 Go 包测试、`vue-tsc` + Vite、`test:clipboard` / `test:downloads` / `test:preferences` / `test:creative-logo`、Playwright 截图核验与 `pnpm run mygo:build` 全部通过；零新增依赖，`frontend/src/mygo.ts` 无漂移，`build/windows-amd64/MFetch.exe` 从 `18,898,432` 字节增至 `18,957,312` 字节（约 `+57.5 KiB`）。

---

## 阶段 `04.1.N.7` 复核记录：QQ 阅读章节状态、AO3 实测结论与异常归档

### 1. QQ 阅读上架后免费章节失败原因实测确认

对用户复现的真实样本《急急如律令》（`59745972`，公开标记 64 章）与《捞尸人》（`51637401`，公开标记 113 章）逐项核查目录接口 `/api/book/detail/chapters` 与正文接口 `/api/book/read`：

- 目录接口仅返回 `chapterName`、`cid`、`free`、`publishTime`、`purchased`，不含任何加密或 VIP 卷标记。
- 所有**首次出现付费章之前**的 `free=1` 章节（《急急如律令》前 59 章、《捞尸人》前 30 章）均返回 `authStatus=1, chapterVipFlag=0, encrypt=false, fontEncrypt=false, fontResponse=null` 与完整明文正文。
- 所有**进入 VIP 卷之后**的 `free=1` 公告/番外/请假条（《急急如律令》后 5 章如目录第 65 项、《捞尸人》后 83 章如 `cid=64 《求月票!》`、`cid=69 《抱歉，请假睡觉。》`），虽然价格为 0 且 `authStatus=1`，但正文接口实际返回 `chapterVipFlag=1, encrypt=true, fontEncrypt=true`，正文为 Base64 加密密文，且 `fontResponse` 携带真实阅文防盗版 CSS/随机 TTF/WOFF2 字体混淆载荷。
- 因此本阶段**保留**全部真实加密与权限拦截语义，仅加固 `fontResponse` / `checkRisk` / `userCheckRisk` 对空对象/`false`/`0`/空串等无害默认值的判定，并将加密/字体保护归类为 `extractor.ErrContentProtected`；同时修正 `core/media/book_source.go` 中错误章节编号错用选章下标与并发回包顺序漂移问题，改按真实目录顺序与真实标题报告且不再对公告/番外虚构 `第 X 章` 前缀。

### 2. AO3（Archive of Our Own）官方电子书下载实测结论：**NO-GO（受 Cloudflare 机器人风控阻断）**

- 实测 `https://archiveofourown.org/` 首页返回 `HTTP 200`，但所有作品页与官方下载端点在 Python 与 Go 原生 HTTP 客户端下均被 Cloudflare 拦截：
  - `GET https://archiveofourown.org/faq/downloading-fanworks` → `HTTP 429`（`Server: cloudflare`，无 `Retry-After`）
  - `GET https://archiveofourown.org/works/1000?view_adult=true` → `HTTP 429`（`Server: cloudflare`）
  - `GET https://archiveofourown.org/works/1095479?view_adult=true` → `HTTP 429`（`Server: cloudflare`）
  - `GET https://archiveofourown.org/downloads/1000/work.epub` → `HTTP 429`（Python）/ 响应头超时（Go）
  - 响应正文明确提示 Cloudflare 机器人校验拦截（*"The bot servers are currently overloaded, please try again later. You are seeing this page because our systems think you may be a robot."*）。
- 按本项目安全与边界原则（不绕过反机器人校验、不引入浏览器自动化运行时、不为无法完整交付正文/电子书的平台新建部分支持适配器），AO3 结论为 **NO-GO**，不接入代码，不加入首页「书籍」分类。

### 3. 文学部分失败保留缓存、显式确认导出与下载错误体系

- 文学归档出现部分章节失败时（无论剩余章节是瞬时网络/限频失败，还是不可恢复的加密/访问限制），只要已有已校验成功章节，任务停留在可决策暂停态（`partial_blocked` / `chapter_failed` / `network` / `rate_limit`），保留任务工作目录、冻结 `catalog.json` 与已缓存章节；绝不自动发布不完整成品。
- 用户可在任务菜单或任务详情弹窗中主动选择「导出已获取章节」，经显式二次确认后仅使用本地已校验缓存按原目录顺序与分卷结构生成「（选集）」并原子发布、写入历史，发布成功后再清理工作目录；CLI 同步新增显式 opt-in 参数 `-export-partial`（默认关闭）。
- 建立统一结构化下载错误分类、脱敏技术详情、应用内非阻塞浮动通知（按任务/阶段/错误码去重，历史恢复与切换页面不重复弹窗）与任务详情弹窗；首页新增居中轻量分类标签「常用 / 媒体 / 书籍」（`LOFTER` 同时归属媒体与书籍，分类仅作展示分组，绝不限制跨分类链接解析）。
- 工程产物对照：`build/windows-amd64/MFetch.exe` 为 `19,014,656` 字节（较 `d5a2525` 基线 `18,957,312` 字节增加 `+57,344` 字节 / 约 `+56.0 KiB`），零新增 Go 或前端依赖。

---

## 阶段 `04.1.M.1` 文学专项收尾结论

- **正式原生文学平台（4 个，全部保留）**：番茄小说、晋江文学城、起点中文网、QQ 阅读，连同 `NativeBookExtractor`、`BookChapterSource`、配置驱动书源、内置搜索渠道、备选来源发现与切换、章节缓存、部分失败保留缓存及主动导出、本地阅读器全部保留。
- **长佩文学（`gongzicp`）**：因原站免费正文受客户端加密保护与独立反机器人校验限制、部分支持模式过度依赖第三方备选搜索，已在阶段 `04.1.M.1` 从正式运行代码移除；原始源码及单元测试完整归档至 `notes/archived-extractors/gongzicp/`（`.go.txt` 后缀，不参与 Go 构建与测试），且不删除任何既有用户文件或下载历史。
- **AO3 与经典文学书源**：AO3 因 Cloudflare 反机器人 `HTTP 429` 阻断暂缓；经典公版文学平台（维基文库、Standard Ebooks、Project Gutenberg 等）另行安排，不在本轮实施。
