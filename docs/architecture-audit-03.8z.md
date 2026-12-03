# 03.8Z.1 多平台架构审计与回归基线

2026-12-03，Windows amd64。本地 HEAD 与审计基线 dc4cf240e3714ec403ed8b3958ba0c3392b03853 一致。开始时唯一可见的 Git 变更是工作区删除 docs/tiktok-validation.md。TikTok 与微信视频号的研究记录可在已忽略的 notes/ 中找到。本轮保留这些状态。cmd、core、internal、pkg、frontend 和 CI 配置均与审计基线一致。

## A. CLI 文件安全

用原始 CLI 验证参数退出码。另外用 Go build overlay 在临时副本中替换解析器注册入口，将合成资源交给未改动的下载、封装和文件发布逻辑。下载请求只到本地夹具服务。哨兵文件和输出目录均在独立临时目录。封装使用锁定版 FFmpeg 和 ffprobe。

| 核验项 | 证据与判定 |
| --- | --- |
| 双轨成功时同名文件 | **复现覆盖。** 预置 clip.mp4，CLI 退出 0，原字节被新的 MP4 替换。ffprobe 确认输出含 H.264 和 AAC。CLI 把最终路径交给 MuxVideoAudio，该函数对已经校验的临时输出执行 StrategyReplace。 |
| LOFTER 传统图集同名文件 | **复现覆盖。** 预置 fixture_still.png，返回成功和退出 0，原字节被网络夹具替换。底层 Downloader 在校验下载后以 StrategyReplace 发布。 |
| 第二轨失败与取消 | **复现残留。** 视频成功后，音轨 HTTP 404 或等待中收到定向 Windows 控制台中断，两次均退出 1，目录保留 clip.video.tmp。 |
| 封装失败 | **复现残留。** 使用有效视频和无法解码的音频，退出 1，原 clip.mp4 保持原字节，clip.video.tmp 和 clip.audio.tmp 均残留。未发现封装器自己的临时文件残留。 |
| 单轨发布冲突 | **未发现覆盖，复现清理及退出码缺陷。** 仅视频模式退出 1，保留原文件，同时残留视频输入和 .video-output-*；仅音频模式保留原文件和音频输入，打印发布失败却退出 0。Go 的 os.Exit 会跳过调用栈上的 defer。 |
| 其他退出码 | **复现。** 未提供下载／解析参数、站点不匹配、解析器错误、传统图集全失败均打印失败后退出 0。前两类输入检查和站点不匹配用原始编译产物验证；解析器错误与图集失败用夹具验证。 |
| 媒体集合与桌面发布 | **既有保护。** 桌面使用 publishUnique，已有测试保护同名文件。CLI 集合使用独立临时目录、顺延文件名及 StrategyNoOverwrite。后者若在检查后恰好出现同名文件，会返回发布错误。该竞争只经源码核对。 |

定位参见 [CLI 执行](../cmd/media-fetcher-cli/main.go#L306)、[CLI 集合](../cmd/media-fetcher-cli/media_collection.go)、[底层下载](../core/downloader/downloader.go#L603)、[封装发布](../core/downloader/muxer.go)、[桌面输出](../internal/desktop/output.go)、[文件替换策略](../pkg/fsutil/publish.go)。

## B. 封面预览安全

| 平台 | 初始 URL 与重定向 | 公网、代理与凭证 | 内容与缓存 |
| --- | --- | --- | --- |
| Bilibili | 直接接收调用方 URL，通常拼接缩略图尺寸。匿名客户端限制 10 次跳转，跨站剥离请求头，允许继续跳转。 | 应用代理链，无拨号前公网检查。新匿名 Jar 与已保存账号隔离。 | 状态及 2 MiB 限额，缺少图片解码与 MIME 比对。全局缓存只以原 URL 为键。 |
| LOFTER | 直接接收 URL，改写缩略图查询参数。重定向同 Bilibili。 | 同 Bilibili。 | 同 Bilibili。 |
| YouTube | 直接接收 URL，重定向同 Bilibili。 | 同 Bilibili。 | 同 Bilibili。 |
| X | 初始地址限 HTTPS 的 pbs.twimg.com，跳转重新检查 CDN 且最多 5 次。 | 应用代理链，无拨号前公网检查。使用新匿名 Jar。 | 状态及大小检查，缺少完整图片验证。共用 URL 缓存。 |
| Bluesky | 初始 URL 与跳转均检查 HTTPS、固定 CDN 和相应封面路径，最多 5 次。 | httpguard 直连，经 DNS 检查后拨号，可对平台域放行 TUN fake-IP。预览无账号 Jar。 | 校验 MIME、尺寸和完整解码。检查 URL 后查全局缓存。 |
| Instagram | 初始地址和跳转限制在 HTTPS 媒体 CDN，最多 4 次。 | httpguard 直连及按域 fake-IP，媒体客户端无账号 Jar，跳转剥离显式 Cookie 和 Authorization。 | 校验 MIME、尺寸和完整解码。检查 URL 后查全局缓存。 |
| TikTok | 仅接收当前预览批次生成的封面键。批次内部检查 CDN 地址；跳转检查 CDN、次数及可比较的图片对象身份。 | httpguard 直连及按域 fake-IP。媒体客户端可使用本批专属 Jar，跳转删除显式凭证头，Jar 仍按自身域规则供给。无全局账号 Cookie。 | 校验 MIME、尺寸和完整解码。封面键及地址留在当前批次，随清除或过期回收。 |

**实测。** 本地服务声明 image/png、返回普通文本，传统预览将其包装为图片数据，严格验证器拒绝。一个服务实例上，用相同 URL 依次请求 Bilibili、LOFTER、YouTube 和未知站点，只收到首个网络请求，其余命中同一缓存。夹具未收到 Cookie 或 Authorization；X、Bluesky、Instagram 和 TikTok 均拒绝该不适用的本地地址或封面键。账号撤销、跨站头部清理、Bluesky CDN 跳转和 TikTok 预览生命周期另有既有离线测试。

**源码确认及边界。** Bilibili、LOFTER、YouTube 与未知站点共用宽松入口，缺少各自的初始地址边界和已验证的公网拨号限制。共享缓存也缺少站点键和验证级别隔离，本轮未构造跨平台有效 CDN 的缓存案例。应用代理优先环境变量及 NO_PROXY，其次 Windows 系统代理，之后直连。httpguard 专用客户端保持直连、HTTP/1.1 和平台域 fake-IP 例外。仅核对本地模拟与策略测试，未验证本机真实代理/TUN 数据平面，未探测局域网。后续先收敛可接受地址、响应验证和缓存键，再按站点保留现有传输策略。

定位参见 [桌面预览](../internal/desktop/service.go#L234)、[图片验证](../internal/desktop/thumbnail.go#L39)、[账号客户端](../core/auth/service.go#L379)、[应用代理](../core/auth/proxy.go)、[公网传输](../pkg/httpguard/transport.go)。

## C. 下载任务终态

通过临时 overlay 在事件发射前加观察钩子，用本地 HTTP 夹具分别执行 LOFTER 图集与 X 媒体集合，托盘使用既有假通知器。历史故障用 Windows 文件句柄保留 history.json 可读但禁止替换。前端使用合成事件直接核对 useDownloads，未启动 GUI。

| 场景 | 后端事件与副作用 | 前端表现 |
| --- | --- | --- |
| 全部成功 | 每项 done 后组级 finished。两份文件，一条完成通知。 | 卡片全部 done，任务结束。 |
| 部分成功 | done、item-error、finished。只发布并记录成功项，发送一条成功项完成通知。 | 保留成功卡片，失败卡片可重试，显示失败提示。 |
| 全部单项失败 | item-error、item-error、finished。无文件及托盘完成通知。 | 全部卡片失败。组级 finished 当前只表示循环结束，单看它无法识别全失败。 |
| 中途取消 | 已发布项保留，未完成项随组级 cancelled 结束。无完成通知。 | 已发布卡片保留 done，未完成卡片为 cancelled。 |
| 发布后历史写入失败 | 两份输出保留，两个 done 都带「文件已下载，历史记录保存失败」，随后 finished。仍有一条完成通知。 | 当次卡片为 done 并展示警告，历史未落盘，重启后不能从历史恢复卡片。 |
| 组级流程报错 | 解析整体失败或传统单文件流程失败会走组级 error，非取消错误才进入此分支。源码确认；前端用合成事件验证。 | 尚未终结的卡片改为 failed，并显示组级错误。 |

未观察到每项重复弹系统通知。通知由 taskID 去重，并受窗口焦点、下载页查看状态和设置控制。部分失败通知文案只描述已完成项。LOFTER 与集合都可能在全失败时发送 finished，因此后续如需明确组结果，最小改动是使两条循环使用一致的成功／失败计数，只有全失败改成组级 error，保留现有 cancel、单项重试及已发布文件历史失败语义。定位参见 [开始和收尾](../internal/desktop/service.go#L454)、[单文件记录](../internal/desktop/service.go#L939)、[集合执行](../internal/desktop/media_collection.go#L72)、[托盘](../internal/desktop/tray.go#L732)、[前端状态](../frontend/src/composables/useDownloads.ts#L45)。

## D. 错误传递与快照

- **已复现错误归类。** 把 ErrCredentialExpired 与 ErrResourceExpired 的实际文本及「解析失败」包装文本送入前端 parseErrorMessage，四次均得到「登录已失效，请重新登录」。泛化的「已过期」先命中凭证分支。MyGo v0.10.0 的 IPC 会序列化 err.Error()，桥接层拒绝 Promise 时使用该文本构造 CallError。Go sentinel 或 %w 链不会跨这个接口保留。部分应用包装本身还使用 %v。最小修复应优先区分明确的媒体失效文案，仅凭证失效提示登录。
- **已复现新快照被清除。** 本地服务挂起旧 YouTube 快照的轨道请求，另一轮正常 Extract 存入不同链接的新快照。旧请求返回 HTTP 410 后走一次重新解析，期间 ClearExtractSnapshot 无条件清掉新快照。观测到两次界面解析和一次旧下载重解析，新快照查询失效。只需要一个下载与一次解析重叠。后续按原快照引用或代次有条件清除，可保留现有 90 秒 TTL、签名有效期检查、精确轨道匹配和单次回退。
- 旧任务清除时也会取消当前 TikTok 待解析或关闭预览批次。该跨站影响经源码确认，本轮未构造此组合。多下载任务并发有现有拒绝测试，未扩展并发场景。

定位参见 [错误定义](../core/extractor/errors.go)、[前端提示](../frontend/src/utils/parseError.ts)、[下载回退](../internal/desktop/service.go#L855)、[快照生命周期](../internal/desktop/snapshot.go)。IPC 实现对照锁定版 [Go 错误编码](https://github.com/egoist/mygo/blob/v0.10.0/ipc.go#L447) 和 [JS 拒绝 Promise](https://github.com/egoist/mygo/blob/v0.10.0/packages/bridge/src/runtime.ts#L348)。

## E. 平台与架构职责

两个入口均以 Bilibili、YouTube、X、Bluesky、Instagram、TikTok、LOFTER 的顺序向 Registry 注册。Registry 调用各自的 Match。前端和历史还要整理展示或来源 URL，职责与 Extractor 的访问校验不同。

| 平台 | 链接与身份 | 下载与需保留的行为 |
| --- | --- | --- |
| Bilibili | BV / 分 P，以及 PGC 剧集独立解析。 | 原生分离轨，匿名与账号路径、分集重拉、试看／权限／DRM 检查。 |
| YouTube | watch / Shorts / youtu.be 归一，保留单视频 ID。 | yt-dlp 提供元数据，Go 按轨道键下载，FFmpeg Stream Copy。桌面短 TTL 快照与一次明确回退。 |
| X | 推文 ID 与 /video/N 链接，媒体项 ID 和 StreamKey 分开。 | yt-dlp 补元数据，下载 CDN 与封面 CDN 分开。桌面可多选，CLI 选单项，可指定仅音频或视频。 |
| Bluesky | AT URI／bsky.app 解析，DID、帖子和 blob 身份。 | PDS 与 CDN 不同，按媒体来源校验文件、限制大小并保持顺序。 |
| Instagram | p / reel / tv 路径归一，校验 shortcode 和媒体身份。 | 原生发现与按需补充候选，支持独立视频音轨及封装。批次在同一媒体和规格上刷新计划。 |
| TikTok | 视频／图集及受限重定向的短链，清洗来源 URL；图集保留平台原序号。 | 批次持有会话、预览键与隐含媒体计划；刷新要匹配原媒体及规格。不能按数组下标替代平台图集序号。 |
| LOFTER | 博客子域及博文 ID；图片顺序有独立索引。 | 传统 Images 分支保留图片主备地址，桌面支持选图，CLI 按现有图集流程下载。 |

| 职责 | 当前共享与差异 |
| --- | --- |
| 模型 | MediaInfo 保存整篇资源、站点、账号和传统轨道。MediaItem 表示独立媒体，ProgressiveStreams 提供规格。VideoStream、AudioStream 带轨道选择键，ImageItem 保留传统图集。MediaDownloadPlan 描述图片、完整 MP4、无声轨或分轨，挂在集合项的 DownloadPlans 并保留在 Go 内部，TikTok 还在批次内部保留实际候选。 |
| 下载、选择与重解析 | Downloader 和封装工具已共享。Desktop/CLI 重复传统轨道主备下载、命名及部分集合调度。桌面按任务请求精确匹配身份和规格，CLI 还支持人工选择及命令行序号，两者参数语义有差异。Instagram 和 TikTok 的批次包装重复，但补充数据、媒体指纹、会话与刷新机制不同。 |
| 发布与历史 | pkg/fsutil 共享独占创建或原子替换。桌面 publishUnique 实施顺延和取消检查，且独立写入历史和缩略图。CLI 集合另有类似的安全顺延，CLI 传统路径仍混用覆盖或拒绝同名。历史的原子替换和用户媒体的发布用途要分别保留。 |
| 状态与取消 | DesktopService 串行任务、context、任务和媒体事件、托盘聚合；CLI 使用进程退出及控制台信号。各自保留边界，核心只传输取消、错误和进度。 |
| 运行组件 | core/runtime 配对发现 FFmpeg/ffprobe 并定位 yt-dlp 和 JS 运行时；core/extractor/ytdlp 用可取消命令、限额和 stderr URL 脱敏。平台保留所需参数、严格媒体识别和回退条件。 |

来源参见 [站点注册与选择](../core/extractor/extractor.go)、[模型](../core/extractor/model.go)、[媒体计划](../core/downloader/media_plan.go)、[运行发现](../core/runtime/runtime.go)、[外部进程](../core/extractor/ytdlp/run.go)。

## 回归基线

| 检查 | 结果 |
| --- | --- |
| 版本和 CI | Go 1.27.4、Node 22.22.2、pnpm 11.1.2、MyGo v0.10.0，前端使用已有锁定依赖，未更新 lockfile。CI 日常用系统 FFmpeg，发行脚本使用锁定的 BtbN LGPL Shared 工具。 |
| 锁定工具的 Go 回归 | go test -count=1 ./core/... ./internal/... ./pkg/... ./test/...。14 个有测试的包通过，internal/desktop 失败，另有 3 个无测试包。七站离线解析、下载器、fsutil 通过。Bilibili 带真实凭证的手动诊断按原条件跳过。合成音视频启用了 TestIntegration_MuxVideoAudio_RealFFmpeg，成功，MP4/WebM/MKV 无损封装测试也通过。 |
| 锁定工具来源 | build/windows-amd64/tools/ffmpeg 中实际使用的 FFmpeg、ffprobe 均为 n9.0.2-39-g7adfbe40dc-20261031，两者 SHA-256 与 scripts/bundled-tools-windows.json 一致。用显式环境变量指向此配对。 |
| 桌面基线失败及对照 | TestGalleryVideoThumbnailFallbackAndRepair 与 TestTwitterBatchOrderCancellationAndHistory 的两个子例均缺缩略图。锁定 FFmpeg 运行实际抽帧过滤链报 No such filter: blackframe。ExtractVideoFrame 只在首轮无数据且无错误时回退，缺滤镜的错误直接返回。改用 C:/tool/ffmpeg/bin 的系统 FFmpeg/ffprobe 8.1.2-full_build-www.gyan.dev 后，仅重跑这两个既有用例，均通过。媒体文件交付与缩略图故障分开记录，保留原测试断言。 |
| 前端 | CI 的 9 个 pnpm 测试脚本通过，其中 creative-logo 包内 11 个用例通过。creative-logo 类型检查及 pnpm exec vue-tsc -b frontend 通过。合成终态与错误文本对照另行完成。 |
| CLI | CGO_ENABLED=0，go build -o 临时目录/media-fetcher-cli.exe ./cmd/media-fetcher-cli 通过。隔离 fixture 覆盖、失败及取消实验未加入默认 CI。 |
| 未执行 | 七站实网、真实账号诊断、真实代理/TUN、原生通知 GUI、安装包／发版和全项目额外构建。 |

## 下一阶段的最小修改面

1. **03.8Z.2 文件发布与 CLI。** 把 desktop publishUnique 中与桌面目录提示无关的同卷暂存、独占创建与冲突顺延收敛到一个公共实现。保留桌面已有目录错误反馈，CLI 集合也用相同发布原语。CLI 传统图集和单／双轨在任务临时目录完成下载及封装，再发布到目标目录。MuxVideoAudio 保留对内部暂存文件的替换行为，调用者负责避免把用户最终路径传给它。
2. 让 CLI 下载与解析处理函数返回错误或退出码，main 在处理函数返回后统一退出。清理随函数返回执行，统一处理缺参、全失败、部分失败与取消的退出码。图集保留已成功文件。回归覆盖同名保全、后缀顺延、第二轨失败、封装失败、取消和退出码。本阶段无需重新设计媒体模型或下载算法。
3. 后续独立处理封面 URL、内容、缓存隔离，以及组结果与快照所有权。锁定 FFmpeg 缺滤镜列为发行基线缺陷，可单独用现有普通抽帧路径作降级并重跑两条失败用例，不混入 CLI 发布变更。仅在后续出现实际共享需求时继续收敛调度与平台批次入口。

本轮只新增此报告，未更改生产代码、默认 CI 或锁文件。

## 03.8Z.2 实施与验收

本轮以 dc4cf240e3714ec403ed8b3958ba0c3392b03853 为生产代码基线，保留上文的 03.8Z.1 复现记录。开始时工作区已删除 docs/tiktok-validation.md，研究记录在忽略的 notes/ 中，本轮未操作这些文件。

### 文件发布

pkg/fsutil 的 PublishUnique 接收已校验的常规源文件和目标路径，要求目标父目录已存在。它在目标卷独占创建暂存文件，分块复制并检查取消，刷盘、关闭后按 StrategyCreateNew 原子发布。只对系统确认的同名冲突顺延，返回实际路径。复制失败、发布失败或发布前取消会尝试删除自身暂存。源文件由调用者管理。Windows 将 ERROR_ALREADY_EXISTS 和 ERROR_FILE_EXISTS 识别为冲突，其余错误直接返回。StrategyReplace 继续供下载器、封装器和应用数据使用。桌面包装保留目录校验和异常映射。

### CLI

传统双轨、单轨及 LOFTER 图集在系统临时目录内完成传输和处理；集合保留逐项独立工作目录。用户输出目录只接收发布结果。发布前目录失效会返回错误，成功、失败或正常取消经 defer 清理本任务目录。批次按原顺序处理，保留已发布文件，并分别输出成功、失败和因取消未完成的数量。

命令处理函数先返回结果，main 再退出。成功、帮助和版本查询返回 0，参数、解析、下载、封装、发布、部分成功与取消返回 1。控制台中断通过 signal.NotifyContext 进入清理流程。强制杀进程、断电或系统崩溃仍可能留下临时目录。未加入启动时清理或恢复机制。

### 定向测试

| 检查 | 结果 |
| --- | --- |
| pkg/fsutil | 通过。覆盖首次发布、多级顺延、原文件内容、同步起跑的并发竞争、非冲突错误、缺少源和暂存创建后取消。Windows 原子替换的既有测试通过。 |
| CLI 持久离线回归 | 通过。子进程经同一命令分发执行本地夹具。校验双轨、音频、视频及 LOFTER 图片的同名顺延、原文件 SHA-256、实际路径及音视频轨道。覆盖音轨失败、封装失败、发布目录失效、取消、图集及集合部分／全部失败、缺参、无效链接、解析失败和查询退出码。夹具核对最终文件和临时目录内容。 |
| Windows 控制台中断 | 另用独立测试进程组，等待第一轨成功与第二轨开始后发送 Ctrl+Break。进程返回 1，输出和任务临时目录均无遗留。原始 CLI 编译产物的帮助、版本、缺参和无效链接退出码亦通过。 |
| 公共下载器及封装 | core/downloader 包通过，含临时合成双轨触发的真实 FFmpeg 集成测试。 |
| Desktop | 同名保护、目录移除、文件身份／删除保护、桌面媒体输出和取消测试通过。全包仅 TestGalleryVideoThumbnailFallbackAndRepair 和 TestTwitterBatchOrderCancellationAndHistory 的两个子例继续因随包 FFmpeg 缺 blackframe 而失败，无新增失败。保留原断言。 |
| Windows CLI 编译 | CGO_ENABLED=0 编译通过。未构建完整安装包，未重复实网、前端或 GUI 验收。 |

FFmpeg 与 ffprobe 均使用 build/windows-amd64/tools/ffmpeg 的 BtbN LGPL Shared n9.0.2-39-g7adfbe40dc-20261031，两者 SHA-256 与锁文件匹配。未使用系统 FFmpeg 覆盖桌面基线结果。已知缩略图基线留给 03.8Z.2B；预览边界、任务终态、过期错误与快照问题保留在后续范围。

### 本轮变更文件

- pkg/fsutil/publish_unique.go、pkg/fsutil/publish_windows.go 和 pkg/fsutil/publish_unique_test.go 实现并验证公共安全发布。
- internal/desktop/output.go 复用公共发布，保留桌面目录错误映射。
- cmd/media-fetcher-cli/main.go、cmd/media-fetcher-cli/media_collection.go 和 cmd/media-fetcher-cli/main_test.go 收敛 CLI 暂存、发布、退出码和回归测试。
- docs/architecture-audit-03.8z.md 追加本节。

## 03.8Z.3 实施与验收

本轮以 `361b4ff02d87d89a667bfada1a3572bdbe677d0f` 为基线。03.8Z.1 的复现证据及 03.8Z.2 的验收记录保留在上文。

### 调用关系

| 入口 | 基线 | 本轮 |
| --- | --- | --- |
| 解析 | Desktop 和 CLI 分别装配七个解析器，并分别判断集合站点 | 两个入口调用 `core/media.NewRegistry`。共用集合站点判断、来源地址清理和下载批次开启及关闭。前端链接识别继续服务界面交互，后端负责访问校验。 |
| 集合下载 | Desktop 和 CLI 分别匹配规格、准备临时文件、分发站点执行并统计单项结果 | Desktop 校验作品、媒体和规格，CLI 保留交互选项。共用规格匹配、单项临时目录、站点下载策略、校验和发布，按原顺序统计结果。 |
| 普通下载 | 两个入口分别处理主备地址、轨道文件、单轨输出及封装 | 两个入口将选定轨道交给公共下载与封装逻辑，LOFTER 复用图集单项传输。继续使用 `fsutil.PublishUnique` 原子发布，Desktop 保留历史、缩略图和通知，CLI 保留输出和退出码。 |
| IPC 与前端 | 集合下载同时接受 `TwitterMedia` 和 `MediaSelections`，轨道展示夹带执行数据 | 只接受 `MediaSelections`。删除旧字段、校验分支和调用方。视频及音频 URL、备用地址、请求头和分块参数留在 Go，LOFTER 保留界面使用的预览地址。按实际文件结果展示组状态并重试单项。 |

各站继续使用原有权限与质量策略。保留 Bilibili 分 P 和 PGC 选集、Bilibili 和 YouTube 独立音视频选轨、X 音视频输出模式、Bluesky 来源与文件校验，以及 Instagram 和 TikTok 各自的刷新、补充解析、身份检查和匿名会话。图片集合继续使用已有规格结构和精确 `StreamKey`。凭证存储、账号隔离、后台下载和单活动任务策略沿用既有机制。

### 已关闭的缺陷

- 随包 FFmpeg 缺少 `blackframe` 时，使用 `signalstats` 判断亮度。滤镜缺失或前三秒找不到合适帧时尝试普通抽帧。三种路径共用六秒预算，保持协议、容器、像素和线程限制，输入错误及取消继续返回失败。
- 预览初始地址和跳转均限制在各站认可的 HTTPS 资源范围。受控直连通过 `httpguard` 校验拨号地址，保留受信任的 TUN Fake-IP。使用既有环境变量和系统代理选路时，远端 DNS 由代理负责，应用侧保障收敛到可信域和跳转限制。图片响应校验 MIME、格式、大小、像素及完整解码，缓存按站点和资源地址隔离，命中前仍校验访问范围。TikTok 继续由当前批次验证封面令牌和管理 CookieJar。
- 下载失败只使该任务使用的快照失效。旧 YouTube 下载的失败不会清除后来保存的 YouTube 快照，也不会中断正在解析或已建立预览批次的 TikTok。
- 组级结果分别记录成功、失败和未完成数量，明确区分全成功、部分成功、全失败及取消。历史保存失败单独计为警告，已发布文件保留。IPC 使用稳定错误码区分凭证失效、资源过期、网络、接口拒绝、不支持、取消和输出错误，前端删除宽泛的文本回退。

### 验证与结果

| 检查 | 结果 |
| --- | --- |
| 随包媒体工具 | FFmpeg 和 ffprobe 均使用锁定的 BtbN LGPL Shared `n9.0.2-39-g7adfbe40dc-20261031`，两者 SHA-256 核对通过。临时合成音视频轨道用于真实 FFmpeg 封装测试。原 `TestGalleryVideoThumbnailFallbackAndRepair` 和 `TestTwitterBatchOrderCancellationAndHistory` 均通过，保留原断言。 |
| Go 离线回归 | `go test -count=1 ./...` 通过。覆盖七站、CLI、文件发布与取消、精确规格、平台刷新、图片校验和缓存、代理与受控直连、交错快照、任务终态及历史写入失败。依赖真实账号的 `TestBilibiliPGCDiagnostic` 按现有条件跳过。 |
| 静态检查和构建 | Go 文件已执行 gofmt，`CGO_ENABLED=0 go build ./...` 通过。`go vet ./...` 仍在基线 Windows 回收站代码 `internal/desktop/recycle_sink_windows.go` 报出 5 条 `unsafe.Pointer` 诊断。关闭该分析器后其余检查通过。 |
| 前端和绑定 | 前端契约测试、TypeScript 检查、生产构建均通过。MyGo 连续两次生成结果一致。生产构建保留 Vite 的分块体积提示。 |
| CI | 将既有 CLI 回归加入原 Windows CI 和发布构建脚本的 Go 测试命令。README 同步记录共享流程和 CLI 部分成功的退出行为。 |
| 实网和未验证环境 | 一次 YouTube 公共 CDN 封面请求返回 HTTP 200，JPEG 解码为 480×360。其余站点的线上预览和下载、真实系统代理及 TUN、Windows GUI、正式安装包本轮未复验。 |

当前仍有上述回收站静态检查诊断。改动留在工作区，供独立源码复审。
