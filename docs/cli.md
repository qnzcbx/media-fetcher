# 命令行使用

CLI 与桌面端共用十七站装配、媒体下载、封装、文章归档、网盘通用文件下载和不可覆盖发布。同名文件自动顺延。批次部分成功时，CLI 保留已发布文件、列出成功与失败数并返回非零退出码。可在仓库根目录通过 `go run ./cmd/media-fetcher-cli` 或编译后的 `media-fetcher-cli` 运行：

Bilibili 和 YouTube 单视频可加上 `-resume` 保留可验证的轨道断点。中断后在相同输出位置重跑同一命令。指定轨道键可以固定已选规格。

LOFTER 专用参数为 `-format txt|md|docx|epub|images`、`-save separate|merge` 和 `-works 1,3,5`。参数放在链接前，作品序号从 1 开始，输出保持合集原序。普通图片帖省略格式时下载原图，文章和分别保存的合集默认导出 Markdown，合并合集默认导出 EPUB。图片合集按作品分别保存。合并 EPUB 可加 `-resume`，在同一输出位置重跑相同命令时沿用首次选择的作品并复用完整章节。

```bash
# 查看版本、运行组件状态与已保存的脱敏账号列表
go run ./cmd/media-fetcher-cli version
go run ./cmd/media-fetcher-cli runtime
go run ./cmd/media-fetcher-cli accounts

# 申请 Bilibili / 夸克网盘 / 百度网盘 / 迅雷云盘终端扫码登录（凭证经本机 DPAPI 加密保存）
go run ./cmd/media-fetcher-cli bili-qr
go run ./cmd/media-fetcher-cli quark-qr
go run ./cmd/media-fetcher-cli baidu-qr
go run ./cmd/media-fetcher-cli xunlei-qr

# 解析视频 / 帖子元数据及可用轨道（含 StreamKey）
go run ./cmd/media-fetcher-cli extract "https://www.youtube.com/watch?v=jNQXAC9IVRw"
go run ./cmd/media-fetcher-cli extract "https://www.youtube.com/shorts/ljj8nhLYt6A"
go run ./cmd/media-fetcher-cli extract -account ACCOUNT_ID "https://www.bilibili.com/video/BV1xx411c7mD"

# 下载完整视频（按编码自动无损封装 MP4 / WebM / MKV）
go run ./cmd/media-fetcher-cli download -output ".\downloads" "https://www.youtube.com/watch?v=jNQXAC9IVRw"

# X（Twitter）：下载公开帖子全部图片/视频/GIF，指定 /photo/N、/video/N，或用 -format 导出正文/长推文/X Articles
go run ./cmd/media-fetcher-cli extract "https://x.com/i2cjak/status/2012552153479389277"
go run ./cmd/media-fetcher-cli download -output ".\downloads" "https://x.com/perrypumas/status/894001459754180609"
go run ./cmd/media-fetcher-cli download -format epub -output ".\downloads" "https://x.com/i2cjak/status/2012552153479389277"

# Bluesky、Instagram、Threads 和 TikTok 按帖子顺序下载全部可用媒体，可用 -media 2 选择第 2 项
go run ./cmd/media-fetcher-cli download -output ".\downloads" "https://bsky.app/profile/bsky.app/post/3mnslrkd6ok2g"
go run ./cmd/media-fetcher-cli download -format epub -output ".\downloads" "https://bsky.app/profile/bsky.app/post/3n2m24be4e223"
go run ./cmd/media-fetcher-cli download -output ".\downloads" "https://www.instagram.com/p/C_dm5PsPFwc/"
go run ./cmd/media-fetcher-cli download -output ".\downloads" "https://www.threads.com/@zuck/post/DfihFPxkaZ1"

# Threads 支持 threads.com / threads.net /t /share，亦可用 -format 导出纯文本帖、图文帖或长文本附件
go run ./cmd/media-fetcher-cli extract "https://www.threads.com/@verge/post/DOOS4_rjtbR"
go run ./cmd/media-fetcher-cli download -format epub -output ".\downloads" "https://www.threads.com/@verge/post/DOOS4_rjtbR"

# $TikTokPostURL 为官方长链或短链，先用 extract 查看可用规格，再用 -video-key 精确选择
go run ./cmd/media-fetcher-cli extract $TikTokPostURL
go run ./cmd/media-fetcher-cli download -output ".\downloads" $TikTokPostURL

# 小红书：支持官方短链（xhslink.cn/o/、xhslink.com/o/）、带有效 xsec_token 的笔记链接及完整 App 分享文案
# 可下载多图原图、原画/多编码视频、实况照片静态图与动态 MP4（可用 -media 与 -video-key 精确选择），或用 -format 导出正文与图文归档
go run ./cmd/media-fetcher-cli extract "https://xhslink.cn/o/5c1xBSkztO5"
go run ./cmd/media-fetcher-cli download -output ".\downloads" "https://xhslink.cn/o/27gx6tx9hLp"
go run ./cmd/media-fetcher-cli download -video-key vid:origin -output ".\downloads" "https://xhslink.cn/o/TGkHwZTaVB"
go run ./cmd/media-fetcher-cli download -media 2 -output ".\downloads" "https://xhslink.cn/o/5c1xBSkztO5"
go run ./cmd/media-fetcher-cli download -format md -output ".\downloads" "https://xhslink.cn/o/5c1xBSkztO5"

# 按解析输出的 StreamKey 精确指定轨道（如 VP9 + Opus 无损封装 WebM）
go run ./cmd/media-fetcher-cli download -output ".\downloads" -video-key 242 -audio-key 250 "https://www.youtube.com/watch?v=jNQXAC9IVRw"

# 仅视频 / 仅音频（original | m4a | mp3）
go run ./cmd/media-fetcher-cli download -video-only -video-key 242 -output ".\downloads" "https://www.youtube.com/watch?v=jNQXAC9IVRw"
go run ./cmd/media-fetcher-cli download -audio-only -audio-format original -audio-key 250 -output ".\downloads" "https://www.youtube.com/watch?v=jNQXAC9IVRw"
go run ./cmd/media-fetcher-cli download -audio-only -audio-format mp3 -output ".\downloads" "https://www.bilibili.com/video/BV1xx411c7mD"

# 番茄小说：解析作品目录与章节访问状态，归档官方公开可访问章节（默认 EPUB）
go run ./cmd/media-fetcher-cli extract "https://fanqienovel.com/page/7276384138653862966"
go run ./cmd/media-fetcher-cli download -chapters 1-3 -format epub -output ".\downloads" -resume "https://fanqienovel.com/page/7276384138653862966"

# 晋江文学城：支持桌面与移动作品/章节链接，归档官方公开免费章节（默认 EPUB）
go run ./cmd/media-fetcher-cli extract "https://www.jjwxc.net/onebook.php?novelid=2368172"
go run ./cmd/media-fetcher-cli download -chapters 1-2 -format epub -output ".\downloads" -resume "https://www.jjwxc.net/onebook.php?novelid=2368172"

# 起点中文网：支持桌面、移动与旧版作品/章节链接，归档官方公开免费章节（默认 EPUB）
go run ./cmd/media-fetcher-cli extract "https://www.qidian.com/book/1010868264/"
go run ./cmd/media-fetcher-cli download -chapters 1-3 -format epub -output ".\downloads" -resume "https://www.qidian.com/book/1010868264/"

# QQ 阅读：支持桌面、移动作品/目录/章节链接，归档官方公开免费章节（默认 EPUB）
go run ./cmd/media-fetcher-cli extract "https://book.qq.com/book-detail/59745972"
go run ./cmd/media-fetcher-cli download -chapters 1-3 -format epub -output ".\downloads" -resume "https://book.qq.com/book-detail/59745972"

# 夸克网盘 / 百度网盘：匿名浏览分享目录（支持 -passcode 提取码与 -dir 子目录），扫码登录后按原目录层级下载文件或文件夹
go run ./cmd/media-fetcher-cli extract -passcode mJJ8 "https://pan.quark.cn/s/8d080634f207"
go run ./cmd/media-fetcher-cli extract -passcode mJJ8 -dir DIR_FID -page 1 "https://pan.quark.cn/s/8d080634f207"
go run ./cmd/media-fetcher-cli download -passcode mJJ8 -files 1,2 -output ".\downloads" -resume "https://pan.quark.cn/s/8d080634f207"
go run ./cmd/media-fetcher-cli download -passcode mJJ8 -files 1 -confirm-transfer -output ".\downloads" "https://pan.quark.cn/s/8d080634f207"

go run ./cmd/media-fetcher-cli extract -passcode 7k9P "https://pan.baidu.com/s/1xyZ987654321"
go run ./cmd/media-fetcher-cli extract -passcode 7k9P -dir "/子目录" -page 1 "https://pan.baidu.com/s/1xyZ987654321"
go run ./cmd/media-fetcher-cli download -passcode 7k9P -files 1 -confirm-transfer -output ".\downloads" -resume "https://pan.baidu.com/s/1xyZ987654321"

# 迅雷云盘：需先执行 xunlei-qr 扫码登录，登录后支持浏览、提取码校验与临时转存下载
go run ./cmd/media-fetcher-cli extract -passcode ab12 "https://pan.xunlei.com/s/VN_exampleShareID"
go run ./cmd/media-fetcher-cli download -passcode ab12 -files 1 -confirm-transfer -output ".\downloads" -resume "https://pan.xunlei.com/s/VN_exampleShareID"

# 本地压缩包：浏览目录或安全解压 ZIP / RAR / 7Z / TAR / TAR.GZ / GZIP 及分卷压缩包（不覆盖已有文件、保留原包）
go run ./cmd/media-fetcher-cli archive list ".\downloads\pack.7z.001"
go run ./cmd/media-fetcher-cli archive list -password "SECRET" -dir "docs" ".\downloads\locked.rar"
go run ./cmd/media-fetcher-cli archive extract ".\downloads\pack.zip"
go run ./cmd/media-fetcher-cli archive extract -output ".\out" -entries "docs/readme.txt,images" -password "SECRET" ".\downloads\locked.7z"
```

## 参数参考

参数放在链接之前。运行 `go run ./cmd/media-fetcher-cli help` 查看命令列表，运行 `go run ./cmd/media-fetcher-cli download -help` 查看下载参数。

| 参数 | 用途 |
| --- | --- |
| `-output` | 输出目录，默认当前目录 |
| `-account`、`-require-auth` | 指定账号或要求使用有效登录凭证，适用于解析与下载 |
| `-media` | 多媒体帖的资源序号，从 1 开始。X 支持默认下载全部媒体，也可用 `-media` 或链接中的 `/photo/N`、`/video/N` 定位单项；适用于 X、Bluesky、Instagram、Threads、TikTok、Pinterest 与小红书 |
| `-video`、`-audio` | 从 0 开始选择轨道 |
| `-video-key`、`-audio-key` | 使用解析结果中的轨道键精确选择规格 |
| `-video-only`、`-audio-only` | 仅下载指定类型的轨道 |
| `-audio-format` | 音频输出，支持 `original`、`m4a`、`mp3` |
| `-resume` | 保留 Bilibili、YouTube 单视频、LOFTER 合并 EPUB、原生小说归档及网盘文件下载的可验证断点，使用同一命令继续 |
| `-passcode`、`-dir`、`-page`、`-files`、`-confirm-transfer`、`-cleanup-temp` | 网盘分享通用参数（夸克网盘 / 百度网盘 / 迅雷云盘）：分别指定分享提取码、浏览/下载子目录 ID（百度网盘为目录路径如 `/资料`）、目录分页、待下载序号或文件 ID、直链不可用时允许通过个人网盘临时中转下载，以及下载完成后是否自动清理本次临时副本（默认 `true`） |
| `-format`、`-save`、`-works` | 选择 LOFTER 导出格式、分别保存或合并，以及合集作品序号；X、Threads、Bluesky、小红书的正文/图文/长文帖，以及番茄小说、晋江文学城、起点中文网与 QQ 阅读也使用 `-format` |
| `-chapters` | 选择番茄小说、晋江文学城、起点中文网、QQ 阅读或本地书源的章节序号或区间（从 1 开始，如 `1,4-7`） |
| `-export-partial` | 文学归档部分章节失败时，显式将已成功获取的章节导出为「（选集）」（默认关闭，不自动输出残缺成品） |
| `archive list` / `archive extract` | 浏览或解压本地压缩包；支持 `-password`（仅本次内存使用）、`-dir`、`-page`、`-size`、`-output`、`-into-current`、`-entries` |

[本地开发与运行组件](development.md)

## 本地文学书源

把已核对保存权限的网站配置成一个本地 JSON 文件。桌面端默认内置了可直接使用的文学搜索渠道（用于按需查找备选来源），可在「设置 → 文学书源」中查看、停用/启用内置来源，或导入、停用、删除自定义 JSON 书源与打开配置目录（位于 Windows 的 `%APPDATA%\media-fetcher\book-sources`，导入后立即生效，无需重启）。重叠规则须先明确选定一份。命令行直接用 `-source` 指定自定义 JSON 文件。

```json
{
  "id": "my-library",
  "name": "作者书库",
  "base": "https://books.example",
  "bookPath": "/works/[a-z0-9-]+",
  "language": "zh-CN",
  "title": "main h1",
  "author": ".author",
  "description": ".intro",
  "cover": "img.cover",
  "entries": ".chapter",
  "chapterLink": "a",
  "volume": ".volume",
  "locked": ".locked",
  "tocNext": "a.next-catalog",
  "body": "article.text",
  "chapterNext": "a.next-page"
}
```

示例域名和选择器需要替换为实际作品站点。HTML 选择器支持标签、类、ID、组合和简单后代关系。可选 `toc` 从作品页提取单独目录的链接，`chapterPath` 限定目录中的章节路径，`exclude` 排除正文容器内的导航或编辑节点，`blocked` 标记站点的拒绝页面，`encoding` 可指定 UTF-8、GBK 或 GB18030，`edition` 与 `alternates` 可显式声明版本说明及原始作品的备选绑定。

结构化与动态页面规则支持：设置 `dataFormat: "json"` 后，各字段改用受控点分 JSON 路径（仅字母、数字、下划线与 `.`），可搭配 `bookFragment`（匹配前端 Hash 路由并命名捕获变量）、`bookApi` / `tocApi` / `chapterApi`（独立 JSON 接口模板）、`embedScript` / `embedVar`（提取 HTML 内嵌 JSON，不执行 JS）以及 `chapterId` / `chapterTitle` / `status`。可选 `search` 对象声明单源搜索（支持 `format: "json"` 或 `"html"`、`url` 含 `{query}`、结果提取路径/选择器及 `urlTemplate`），用于在桌面端按需查找备选来源或命令行 `book search`。若本机使用 TUN 虚拟网卡导致 DNS 返回 Fake IP（`198.18.0.0/15`），可在桌面设置或 CLI 显式传入 `-allow-tun-fakeip` 启用兼容（仍拒绝本地与私网地址）。

```powershell
go run ./cmd/media-fetcher-cli book search -source .\my-library.json -allow-tun-fakeip "关键词"
go run ./cmd/media-fetcher-cli book inspect -source .\my-library.json "https://books.example/works/sample"
go run ./cmd/media-fetcher-cli book download -source .\my-library.json -allow-tun-fakeip -chapters 1,4-7 -format epub -output .\downloads -resume "https://books.example/works/sample"
```

`-chapters` 从 1 开始，省略时选择可下载章节。TXT、Markdown、DOCX 和 EPUB 使用同一正文。使用 `-resume` 后，在同一输出位置重跑相同命令可复用已校验的章节。桌面存档后可从下载历史阅读和打开来源页面。书源为匿名配置，使用同域 HTTPS。纯文本正文支持基本排版，站内 JPEG/PNG 封面可随 EPUB 保存。规则不支持自定义脚本、凭证及内嵌正文图片。
