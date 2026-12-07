# 本地压缩包浏览与解压技术选型及验证记录

> 验证日期：2026-12-06  
> 阶段编号：Stage 04.2.B  
> 核心架构：独立纯 Go 模块 [`core/archive/`](../core/archive/) + 公共路径安全模块 [`pkg/fsutil/path_safety.go`](../pkg/fsutil/path_safety.go)

## 1. 技术路线评估：纯 Go 原生 vs 外部 7-Zip 运行组件

本轮对比了纯 Go 原生解码方案与随包分发外部 7-Zip 二进制方案，最终采用 **100% 纯 Go（`CGO_ENABLED=0`）原生路线**，不引入任何外部 Windows EXE/DLL 或非自由 `unRAR` 许可风险：

| 对比维度 | 纯 Go 原生路线（本轮采用） | 外部 7-Zip 命令行路线（放弃） |
| --- | --- | --- |
| 覆盖格式 | ZIP（含 WinZip AES-128/192/256、ZipCrypto、GB18030 中文文件名、`.zip.001` 分卷）、7Z（LZMA/LZMA2/Deflate/BZip2/Zstd/Brotli/PPMd/BCJ/BCJ2、加密与加密头、`.7z.001` 分卷）、RAR4/RAR5（含加密文件、加密目录头 `-hp`、`.part1.rar`/`.r00` 分卷）、TAR / TAR.GZ / TGZ / GZIP / TAR.BZ2 / TAR.XZ / TAR.ZST | 覆盖面同样广，但完整 RAR5 需依赖非自由 unRAR 模块或 7-Zip 完整版（含 LGPL + unRAR 限制条款） |
| 许可证合规 | 全部采用宽松开源许可（Go 标准库 BSD-3-Clause、`bodgit/sevenzip` BSD-3-Clause、`nwaples/rardecode/v2` BSD-2-Clause、`yeka/zip` MIT） | 随包分发涉及 LGPL-2.1+ 与 unRAR 限制条款双重合规 |
| 密码与命令安全 | 密码仅驻留 Go 内存、随任务结束即刻释放，彻底杜绝命令行参数泄露、命令注入与临时进程残留 | 需通过参数/管道向子进程传递密码，存在进程列表暴露与参数注入风险 |
| Android ARM64 复用性 | 已实测 `GOOS=android GOARCH=arm64 CGO_ENABLED=0 go build ./core/... ./pkg/...` 直接编过，无 CGO | Windows EXE 无法跨平台复用到 Android |
| 体积增量 | 零额外运行组件与动态库，仅 Go 主程序编译增量 | 需随包附带数 MB 二进制与多份许可声明 |

### 引入的纯 Go 直接依赖清单

| Go 模块 | 固定版本 | 许可证 | 用途与说明 |
| --- | --- | --- | --- |
| `github.com/bodgit/sevenzip` | `v1.6.5` | BSD-3-Clause | 7Z 读取、密码解密、加密头识别、零拷贝 `io.ReaderAt` 多卷读取 |
| `github.com/nwaples/rardecode/v2` | `v2.4.6` | BSD-2-Clause | RAR4 / RAR5 目录浏览（`List`）、流式解压（`OpenReader`）、加密与加密头、原生分卷、符号链接/硬链接元数据识别 |
| `github.com/yeka/zip` | `v0.0.0-20231116150916-03d6312748a9` | MIT | ZIP 标准格式 + WinZip AES-128/192/256 + ZipCrypto 解密 + `io.ReaderAt` 多卷读取 |
| `github.com/klauspost/compress` | `v1.19.0` | BSD-3-Clause / Apache-2.0 / MIT | Zstd 与通用压缩流支持（同为 `sevenzip` 传递依赖） |
| `github.com/ulikunitz/xz` | `v0.5.15` | BSD-3-Clause | XZ 解压流支持（同为 `sevenzip` 传递依赖） |
| `github.com/pierrec/lz4/v4` | `v4.1.35` | BSD-3-Clause | 显式升级至未撤回版本（规避 `v4.1.27` 已知上游撤回缺陷） |

> 同步评估了 `github.com/mholt/archives v0.1.5`（MIT），因其缺少加密 ZIP 解密且引入十余种本项目不需要的归档编解码依赖，未选用。

## 2. 格式、加密与分卷能力矩阵

| 格式 / 场景 | 魔数探测 | 浏览目录（免预解压） | 选择性 / 全量解压 | 加密 / 加密头 | 分卷支持与缺卷识别 | 实测验证方式 |
| --- | --- | --- | --- | --- | --- | --- |
| `.zip` | `PK\x03\x04` 等 | 支持（含 GB18030 自动解码） | 支持 | WinZip AES-256 & ZipCrypto | 支持 `.zip.001`+ 零拷贝读取与缺卷精确报错 | Go 真实生成 ZIP + AES-256 + ZipCrypto + 3 分卷 + SHA-256 校验 |
| `.7z` | `7z\xbc\xaf\x27\x1c` | 支持 | 支持 | 支持 AES-256 加密与加密头识别 | 支持 `.7z.001`+ 零拷贝读取与缺卷精确报错 | 仓库内确定性真实样本 [`core/archive/testdata/sample.7z`](../core/archive/testdata/sample.7z) + 3 分卷（含缺卷诊断）+ 官方 `aes7z.7z` 加密样例 + SHA-256 |
| `.rar`（RAR4/RAR5） | `Rar!\x1a\x07\x00` / `\x01\x00` | 支持（`rardecode.List`） | 支持 | 支持文件加密与目录头加密（`-hp`） | 支持 `.part1.rar`+ / `.rar`+`.r00`+ 及缺卷报错 | RAR5 规范二进制真实样例（普通、文件加密、加密目录头、双分卷跨卷文件、缺卷）+ SHA-256 |
| `.tar` / `.tar.gz` / `.tgz` / `.tar.bz2` / `.tar.xz` / `.tar.zst` | 流内探测 `ustar` 头 | 支持 | 支持 | 不适用（格式无内置加密） | 单文件 | Go 真实 `.tar.gz` / `.tar.zst` + SHA-256 |
| 单文件 `.gz` | `\x1f\x8b`（非 tar） | 支持（如实标为未知大小 `-1`） | 支持 | 不适用 | 单文件 | Go 真实 `.gz` + SHA-256 |
| `.epub` / `.docx` 等文档容器 | 明确排除 | 保持既有阅读器/外部打开逻辑 | 不误当压缩包 | — | — | 单测与前端契约测试双重验证 |
| `.z01` + `.zip` 多磁盘跨盘索引 | 识别分卷与缺卷 | 返回清晰的不支持提示 | 明确返回 `ErrUnsupportedFormat` | — | 缺卷可诊断 | 诚实说明边界，不静默错解 |

## 3. 路径安全与解压隔离验证（`pkg/fsutil` + `core/archive`）

所有本地解压写入均通过 Go 1.27 内核级 `os.Root`（`fsutil.OpenSafeRoot` / `fsutil.EnsureSafeDirInRoot` / `fsutil.WriteUniqueInRoot`）约束在目标根目录之内，**先校验边界、符号链接、Windows 目录联接（`FILE_ATTRIBUTE_REPARSE_POINT`）与文件/目录类型冲突，再创建子目录或写文件**。

已通过自动化安全攻击测试（`pkg/fsutil/path_safety_test.go`、`core/archive/archive_test.go`）：

- **路径穿越（Zip Slip）**：`../zipslip.txt`、`sub/../../zipslip2.txt` -> 返回 `ErrUnsafeArchivePath`，目标根目录外零文件创建，绝不改名掩盖。
- **绝对路径与盘符 / UNC**：`/etc/passwd`、`C:\Windows\evil.dll`、`\\server\share\evil.txt` -> 严格拒绝。
- **NTFS ADS 与 Windows 保留设备名**：`normal.txt:ads_stream`、`dir/CON.txt`、`NUL` -> 严格拒绝。
- **符号链接与硬链接条目**：ZIP / TAR / RAR5 中的 symlink、hardlink、Windows junction -> 严格拒绝，不创建任何链接。
- **宿主机目录联接逃逸**：在目标目录内预先用 `mklink /J` 构造指向根目录外的目录联接，解压 `sub/escape.txt` 时在创建目录/写文件前直接拒绝，根目录外零目录、零文件产生。
- **不覆盖已有文件 & 保留原包**：默认解压到同级独立文件夹（同名自动顺延 `(1)`）；自定义/当前目录遇同名文件自动顺延，既有用户文件内容 100% 保持原样；无论成功、失败或取消，原压缩包与所有分卷绝不被修改或删除。
- **资源边界与取消**：校验最大条目数（默认 `50,000`）、单文件上限（`64 GiB`）、总解压上限（`256 GiB`）、磁盘可用空间（`AvailableDiskBytes`）与异常膨胀率保护；支持 `context.Context` 实时取消，无 `.mfetch-tmp-*` 残余文件。

## 4. 确定性 7Z 测试样本说明（Stage 04.2.D CI 修复）

GitHub Actions Windows Runner 的系统 `tar.exe`（libarchive）在打包 `--format 7zip` 时出现访问冲突崩溃（`exit status 0xc0000005`），为彻底消除测试对宿主机外部命令行为的依赖，`TestSevenZipRealAndSplitVolumes` 已切换为仓库内固定真实 `.7z` 样本：

- **样本路径**：[`core/archive/testdata/sample.7z`](../core/archive/testdata/sample.7z)
- **文件大小**：`382` 字节
- **SHA-256**：`17c282b72b47511b3fe609c6f4ce2fddfd8a82898ace1ccb5a62d2b05b4ae80c`
- **生成方式**：使用本地 `bsdtar -a --format 7zip -cf sample.7z 中文目录/nested/data.bin empty.txt` 一次生成并提交入库；其中 `中文目录/nested/data.bin` 为 `bytes.Repeat([]byte("SEVENZIP-REAL-CONTENT-0123456789-中文验证内容\n"), 2000)`（`104,000` 字节，SHA-256 `1fcadc1952b92ad53b8c82964ab91a7a412d06db64351968c2a44b3add3444b6`），`empty.txt` 为 `0` 字节空文件。
- **测试覆盖**：单文件校验（SHA-256 与中文嵌套目录）、3 分卷（`.7z.001`/`.7z.002`/`.7z.003`）零拷贝读取解压、删除中间卷 `.7z.002` 后的精确缺卷诊断（`MissingVolumes: ["split.7z.002"]` 与 `ErrMissingVolume`），以及上游官方 `bodgit/sevenzip` 模块内的 `aes7z.7z` 加密样例（缺密码/错密码/正确密码）。

## 5. 平台与构建验证结果

- `go vet ./core/... ./pkg/... ./cmd/media-fetcher-cli/...`：通过。
- `CGO_ENABLED=0 go build ./core/... ./pkg/... ./internal/... ./cmd/media-fetcher-cli/...`：通过。
- `GOOS=android GOARCH=arm64 CGO_ENABLED=0 go build ./core/... ./pkg/...`：通过（零 CGO、零 Windows 专属依赖）。
- 桌面端与 CLI：`ArchiveBrowserModal`（浅色/深色主题、根目录/子目录面包屑、多选、加密提示、目标目录、实时进度与取消、完成态打开目录）、操作菜单与 `DownloadsView` 独立“打开压缩包”入口均已通过 Playwright 视觉核验与前端契约测试；`media-fetcher-cli archive list|extract` 单测通过。
