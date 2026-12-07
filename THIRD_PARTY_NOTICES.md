# 第三方组件与素材声明

## 一、Windows 完整发布包随附运行组件

Media Fetcher Windows (amd64) 完整发布包在 `tools/` 目录随附以下独立外部命令行程序（Go 主程序仅通过 `os/exec` 进程级调用，不链接第三方编解码或解析库）。完整许可全文、依赖清单与可实际获取的固定版本对应源码说明均随包附带于 `licenses/` 目录。

| 组件 | 固定版本 | 上游来源与原始归档 | 实际分发许可 | 对应源码与许可材料 |
| --- | --- | --- | --- | --- |
| **FFmpeg / ffprobe** | `n9.0.2-39-g7adfbe40dc` (`autobuild-2026-10-31-12-59`) | [BtbN/FFmpeg-Builds](https://github.com/BtbN/FFmpeg-Builds) (`ffmpeg-n9.0.2-39-g7adfbe40dc-win64-lgpl-shared-9.0.zip`) | **LGPL-3.0-or-later**（共享库形式，支持用户替换同 ABI 动态库） | `licenses/ffmpeg/LICENSE-LGPL-3.0.txt`、`licenses/ffmpeg/SOURCE.md` |
| **yt-dlp** | `2026.11.23` | [yt-dlp/yt-dlp](https://github.com/yt-dlp/yt-dlp) (`yt-dlp_win.zip`，经官方 GPG 公钥 `AC0CBBE6848D6A873464AF4E57CF65933B5A7581` 验签) | **项目源码：The Unlicense；官方 PyInstaller 构建整体包含 GPLv3+ / GPL-2.0-or-later 等组件（如 PyInstaller / mutagen），以及 Python (PSF-2.0)、OpenSSL 3 (Apache-2.0)、certifi (MPL-2.0)、yt-dlp-ejs (Unlicense / Meriyah ISC / Astring MIT) 等，须按 GPLv3+ 实际许可义务处理** | `licenses/yt-dlp/LICENSE-UNLICENSE.txt`、`LICENSE-GPL-3.0.txt`、`LICENSE-GPL-2.0.txt`、`SOURCE.md` 及 `tools/yt-dlp/_internal/THIRD_PARTY_LICENSES.txt` |
| **Deno** | `v2.9.8` | [denoland/deno](https://github.com/denoland/deno) (`deno-x86_64-pc-windows-msvc.zip`) | **MIT License** | `licenses/deno/LICENSE-MIT.txt`、`licenses/deno/SOURCE.md` |

## 二、Arcticons 品牌图标

| 图标 | 署名 | 原始素材 | 本项目调整 |
| --- | --- | --- | --- |
| arcticons:lofter | Donnnno 与 Arcticons 贡献者 | [Iconify 条目](https://icon-sets.iconify.design/arcticons/lofter/) | 转为结构化 SVG 数据，默认描边调整为 3.0，增加可选绿色 |

素材来自 [Arcticons](https://github.com/Arcticons-Team/Arcticons)，按 [Iconify 集合数据](https://github.com/iconify/icon-sets/blob/master/json/arcticons.json) 于 2026-11-25 收录，使用集合中公布的署名。原始路径和 48 × 48 坐标系保持不变。

原图标与本项目调整版均按 [Creative Commons Attribution-ShareAlike 4.0 International](https://creativecommons.org/licenses/by-sa/4.0/) 提供。[许可全文](https://creativecommons.org/licenses/by-sa/4.0/legalcode)。此声明适用于所列图标素材。平台标识用于标明支持的服务，未表示官方合作关系。

## 三、字体资产

| 字体 | 版权归属 | 许可协议 | 说明 |
| --- | --- | --- | --- |
| **Parisienne** (`Parisienne.ttf`) | Copyright (c) 2012 Brian J. Bonislawsky DBA Astigmatic (AOETI), with Reserved Font Name "Parisienne" | **SIL Open Font License 1.1** ([OFL-1.1](https://openfontlicense.org)) | 用于首页静态花体字标与 `@mfetch/creative-logo` 组件包 `handwriting` 作品（包内附完整 `LICENSE-OFL-1.1.txt`） |

Bilibili 与 YouTube 标识取自 [Simple Icons](https://github.com/simple-icons/simple-icons/tree/develop/icons)（`bilibili.svg`、`youtube.svg`，[CC0-1.0](https://github.com/simple-icons/simple-icons/blob/develop/LICENSE.md)），保留原始路径与 24 × 24 `viewBox`，颜色沿用应用主题。商标权归相应权利人。

X 标识取自 [Simple Icons](https://github.com/simple-icons/simple-icons/blob/develop/icons/x.svg)，项目代码以 [CC0-1.0](https://github.com/simple-icons/simple-icons/blob/develop/LICENSE.md) 发布，图标保持原始 path 和 viewBox，颜色继承应用主题。商标权归相应权利人。

Bluesky 蝴蝶标识取自 [Simple Icons](https://simpleicons.org/?q=bluesky)，使用相同的 CC0-1.0 项目许可，保留原始路径与 viewBox。浅色和深色主题使用 [Bluesky 品牌色板](https://bsky.social/about/support/branding)中的蓝色。商标权归 Bluesky Social PBC。

Instagram 标识取自 [Simple Icons](https://github.com/simple-icons/simple-icons/blob/develop/icons/instagram.svg)（CC0-1.0 项目），保留原始路径与 viewBox，颜色沿用应用主题。商标权归相应权利人。

TikTok 标识取自 [Simple Icons](https://github.com/simple-icons/simple-icons/blob/develop/icons/tiktok.svg)（CC0-1.0 项目），保留原始路径与 viewBox，颜色沿用应用主题。商标权归相应权利人。

Pinterest 标识取自 [Simple Icons](https://github.com/simple-icons/simple-icons/blob/develop/icons/pinterest.svg)（CC0-1.0 项目），保留原始路径与 viewBox，颜色沿用应用主题。商标权归相应权利人。

Threads 标识取自 [Simple Icons](https://github.com/simple-icons/simple-icons/blob/develop/icons/threads.svg)（CC0-1.0 项目），保留原始路径与 viewBox，颜色沿用应用主题。商标权归相应权利人。

### 国内平台官方品牌标识（本地静态资产）

以下国内文学与网盘平台的入口及状态标识均采用各平台真实公开品牌图标并静态打包在 `frontend/src/assets/brands/logos/`（不发起任何运行时外链请求），**仅用于客观标明本应用支持解析/下载的目标服务平台，不代表任何官方背书或合作关系；全部商标与标识权利归各自权利人所有**：

| 平台 | 本地文件与格式 | 来源渠道与链接 | 权利与许可说明 |
| --- | --- | --- | --- |
| **番茄小说** (`fanqie`) | `frontend/src/assets/brands/logos/fanqie.png` (`128×128` PNG) | Apple App Store 中国区官方应用图标（`com.dragon.read`） | 官方品牌标识，商标权归北京臻鼎科技有限公司 / 字节跳动关联主体所有 |
| **晋江文学城** (`jjwxc`) | `frontend/src/assets/brands/logos/jjwxc.png` (`128×128` PNG) | Apple App Store 中国区官方应用图标（`com.jieruitech1.JINGJIANG-iOS`） | 官方品牌标识，商标权归晋江原创网络科技有限公司所有 |
| **起点中文网** (`qidian`) | `frontend/src/assets/brands/logos/qidian.png` (`128×128` PNG) | [luestr/IconResource](https://github.com/luestr/IconResource/blob/main/App_icon/120px/QiDian.png) 收录的起点官方无活动角标图标 | 官方品牌标识，商标权归上海玄霆娱乐信息科技有限公司 / 阅文集团所有 |
| **QQ 阅读** (`qqreader`) | `frontend/src/assets/brands/logos/qqreader.png` (`128×128` PNG) | [book.qq.com](https://book.qq.com/) 官网导航品牌图标（裁剪左侧独立企鹅阅读标识） | 官方品牌标识，商标权归深圳市腾讯计算机系统有限公司 / 阅文集团所有 |
| **夸克网盘** (`quark`) | `frontend/src/assets/brands/logos/quark.png` (`128×128` PNG) | [sooyaaabo/IconLibrary](https://github.com/sooyaaabo/IconLibrary/blob/main/App/QuarkCloudDrive-01.png) 收录的夸克网盘官方透明云标 | 官方品牌标识，商标权归广州动悦信息技术有限公司 / 阿里巴巴集团关联主体所有 |
| **百度网盘** (`baidu`) | `frontend/src/assets/brands/logos/baidu.png` (`128×128` PNG) | Apple App Store 中国区官方应用图标（`com.baidu.netdisk`） | 官方品牌标识，商标权归百度网讯科技 / 北京度友科技有限公司所有 |
| **迅雷云盘** (`xunlei`) | `frontend/src/assets/brands/logos/xunlei.png` (`128×128` PNG) | Apple App Store 中国区官方应用图标（`com.xunlei.mvideo`） | 官方品牌标识，商标权归深圳市迅雷网络技术有限公司所有 |
| **小红书** (`xiaohongshu`) | `frontend/src/assets/brands/logos/xiaohongshu.png` (`128×128` PNG) | Apple App Store 中国区官方应用图标（`com.xingin.discover`） | 官方品牌标识，商标权归行吟信息科技（上海）有限公司所有 |

## 四、LOFTER 导出与本地阅读

- [html-to-markdown v2.5.2](https://github.com/JohannesKaufmann/html-to-markdown/tree/v2.5.2) · Copyright (c) 2018 Johannes Kaufmann
- [dom v0.3.1](https://github.com/JohannesKaufmann/dom/tree/v0.3.1) · Copyright (c) 2024 Johannes Kaufmann
- [docxgo v2.16.0](https://github.com/mmonterroca/docxgo/tree/v2.16.0) · Copyright (c) 2024-2026 Misael Monterroca
- [Goldmark v1.8.2](https://github.com/yuin/goldmark/tree/v1.8.2) · Copyright (c) 2019 Yusuke Inuzuka

docxgo 含来自 MIT 许可前序项目的部分组件。

- Copyright (c) 2023 Fumiama Minamoto (源文雨)
- Copyright (c) 2021 Gonzalo Fernandez-Victorio
- Copyright (c) 2021 Basement Crowd Ltd
- Copyright (c) 2020 gingfrederik

**MIT License**

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.

## 五、本地压缩包纯 Go 解析与解压库

本项目的本地压缩包浏览与解压能力（`core/archive/`）采用纯 Go 开源依赖（`CGO_ENABLED=0`），不随包分发任何外部解压 EXE/DLL 或非自由 `unRAR` 源码：

| 组件 | 固定版本 | 版权归属 | 许可协议 |
| --- | --- | --- | --- |
| [bodgit/sevenzip](https://github.com/bodgit/sevenzip) | `v1.6.5` | Copyright (c) 2020 Matt Dainty | **BSD-3-Clause** |
| [nwaples/rardecode/v2](https://github.com/nwaples/rardecode) | `v2.4.6` | Copyright (c) 2015 Nicholas Waples | **BSD-2-Clause** |
| [yeka/zip](https://github.com/yeka/zip) | `v0.0.0-20231116150916-03d6312748a9` | Copyright (c) 2015 Alex Mullins & The Go Authors | **MIT License** |
| [klauspost/compress](https://github.com/klauspost/compress) | `v1.19.0` | Copyright (c) 2012-2026 Klaus Post & The Go Authors | **BSD-3-Clause / Apache-2.0 / MIT** |
| [ulikunitz/xz](https://github.com/ulikunitz/xz) | `v0.5.15` | Copyright (c) 2014-2025 Ulrich Kunitz | **BSD-3-Clause** |
| [pierrec/lz4/v4](https://github.com/pierrec/lz4) | `v4.1.35` | Copyright (c) 2015-2025 Pierre Curto | **BSD-3-Clause** |
| [andybalholm/brotli](https://github.com/andybalholm/brotli) | `v1.2.2` | Copyright (c) 2009, 2010, 2013-2016 by the Brotli Authors | **MIT License** |
| [stangelandcl/ppmd](https://github.com/stangelandcl/ppmd) | `v0.1.1` | Copyright (c) 2024 Christian Stangeland | **MIT License** |
| [spf13/afero](https://github.com/spf13/afero) | `v1.15.0` | Copyright (c) 2014 Steve Francia | **Apache-2.0** |
| [hashicorp/golang-lru/v2](https://github.com/hashicorp/golang-lru) | `v2.0.7` | Copyright (c) HashiCorp, Inc. | **MPL-2.0** |
