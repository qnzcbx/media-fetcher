"""
MFetch README 演示截图与动效 GIF 可复用生成脚本（Stage 04.2.Z）。

用法（在仓库根目录执行，前置需已构建 frontend/dist）：
    pnpm run build
    python scripts/generate-readme-media/generate_readme_media.py

特点：
- 100% 独立 Mock IPC 环境，绝不触碰用户真实下载历史、账号、凭证或本地路径；
- 统一 1120x720 @ DPR 2 视口尺寸，清除悬浮提示与无关调试元素；
- 自动生成 9 张核心界面截图与 2 个轻量级动效 GIF 至 docs/screenshots/。
"""

import functools
import http.server
import json
import shutil
import socketserver
import subprocess
import tempfile
import threading
from pathlib import Path
from playwright.sync_api import sync_playwright

from assets_gen import build_demo_video_mp4, rasterize_artworks

SCRIPT_DIR = Path(__file__).resolve().parent
REPO_ROOT = SCRIPT_DIR.parent.parent
DIST_DIR = REPO_ROOT / "frontend" / "dist"
OUT_DIR = REPO_ROOT / "docs" / "screenshots"
OUT_DIR.mkdir(parents=True, exist_ok=True)

VIEWPORT = {"width": 1120, "height": 720}


class MultiRootHandler(http.server.SimpleHTTPRequestHandler):
    """同时托管正式 frontend/dist 与临时生成的演示媒体文件（/__demo__/）。"""

    demo_dir: Path

    def log_message(self, format, *args):
        pass

    def translate_path(self, path):
        if path.startswith("/__demo__/"):
            rel = path[len("/__demo__/") :].split("?", 1)[0]
            return str(self.demo_dir / rel)
        return super().translate_path(path)


def start_demo_server(dist_dir: Path, demo_dir: Path):
    handler = functools.partial(MultiRootHandler, directory=str(dist_dir))

    class BoundHandler(MultiRootHandler):
        def __init__(self, *a, **kw):
            self.demo_dir = demo_dir
            super().__init__(*a, directory=str(dist_dir), **kw)

    httpd = socketserver.TCPServer(("127.0.0.1", 0), BoundHandler)
    port = httpd.server_address[1]
    threading.Thread(target=httpd.serve_forever, daemon=True).start()
    return httpd, port


def build_mock_ipc_script(base_url: str, artworks: dict[str, dict[str, str]], video_filename: str) -> str:
    """构造完整且与 frontend/src/mygo.ts 严格匹配的独立 Mock IPC 注入脚本。"""
    now_iso = "2026-12-07T14:20:00Z"

    # 9 条演示下载记录：完整覆盖 视频 / 实况照片 / EPUB / ZIP / 音频 / Markdown归档 / 多图 / 网盘普通文件 / 7Z
    # 前 4 条展示在首页「我的下载」卡片区，统一美学封面与类型搭配
    records = [
        {
            "id": "demo-video",
            "taskId": "task-demo-video",
            "siteId": "bilibili",
            "kind": "video",
            "title": "山海暮色 · 开放短片 4K 演示片段",
            "sourceUrl": "https://www.bilibili.com/video/BV1Demo4K0001",
            "finalPath": "C:/DemoDownloads/山海暮色_4K60fps_演示片段.mp4",
            "thumbnail": "demo-video",
            "createdAt": "2026-12-07T14:15:00Z",
            "completedAt": "2026-12-07T14:16:12Z",
            "status": "done",
            "resourceId": 120,
            "codec": "hevc",
            "format": "mp4",
            "durationSeconds": 12,
            "fileSize": 184_600_000,
        },
        {
            "id": "demo-livephoto",
            "taskId": "task-demo-livephoto",
            "siteId": "xiaohongshu",
            "kind": "image",
            "animated": True,
            "title": "秋日银杏与晨光 · 实况摄影笔记",
            "sourceUrl": "https://www.xiaohongshu.com/explore/670000000000000000000001",
            "finalPath": "C:/DemoDownloads/秋日银杏与晨光_实况01.jpg",
            "thumbnail": "demo-livephoto",
            "createdAt": "2026-12-07T14:08:00Z",
            "completedAt": "2026-12-07T14:08:15Z",
            "status": "done",
            "resourceId": 1,
            "codec": "",
            "format": "jpg",
            "fileSize": 6_420_000,
        },
        {
            "id": "demo-epub",
            "taskId": "task-demo-epub",
            "siteId": "qidian",
            "kind": "document",
            "title": "陶庵梦忆（明·张岱 公版精校）",
            "sourceUrl": "https://book.qidian.com/info/demo-classic-01",
            "finalPath": "C:/DemoDownloads/陶庵梦忆_公版精校.epub",
            "thumbnail": "demo-epub",
            "createdAt": "2026-12-07T13:52:00Z",
            "completedAt": "2026-12-07T13:52:40Z",
            "status": "done",
            "resourceId": 0,
            "codec": "",
            "format": "epub",
            "fileSize": 1_850_000,
        },
        {
            "id": "demo-archive",
            "taskId": "task-demo-archive",
            "siteId": "quark",
            "kind": "file",
            "title": "开放演示素材包 · 摄影与排印样本.zip",
            "sourceUrl": "https://pan.quark.cn/s/DemoShare001",
            "finalPath": "C:/DemoDownloads/开放演示素材包_摄影与排印样本.zip",
            "thumbnail": "",
            "createdAt": "2026-12-07T13:40:00Z",
            "completedAt": "2026-12-07T13:41:05Z",
            "status": "done",
            "resourceId": 0,
            "codec": "",
            "format": "zip",
            "fileSize": 134_620_000,
        },
        {
            "id": "demo-audio",
            "taskId": "task-demo-audio",
            "siteId": "youtube",
            "kind": "audio",
            "title": "雨夜 Lo-Fi 钢琴即兴 · 原创音轨",
            "sourceUrl": "https://www.youtube.com/watch?v=DemoAudio01",
            "finalPath": "C:/DemoDownloads/雨夜LoFi钢琴即兴_无损演示.m4a",
            "thumbnail": "demo-audio",
            "createdAt": "2026-12-07T13:18:00Z",
            "completedAt": "2026-12-07T13:18:22Z",
            "status": "done",
            "resourceId": 251,
            "codec": "aac",
            "format": "m4a",
            "durationSeconds": 222,
            "fileSize": 14_280_000,
        },
        {
            "id": "demo-article",
            "taskId": "task-demo-article",
            "siteId": "twitter",
            "kind": "document",
            "title": "桌面端色彩系统与排印细节笔记",
            "sourceUrl": "https://x.com/demo_editorial/status/100000001",
            "finalPath": "C:/DemoDownloads/桌面端色彩系统与排印细节笔记.md",
            "thumbnail": "demo-article",
            "createdAt": "2026-12-07T12:55:00Z",
            "completedAt": "2026-12-07T12:55:06Z",
            "status": "done",
            "resourceId": 0,
            "codec": "",
            "format": "md",
            "fileSize": 48_200,
        },
        {
            "id": "demo-multiimage",
            "taskId": "task-demo-multiimage",
            "siteId": "pinterest",
            "kind": "image",
            "title": "北欧极简建筑光影图集（6P）",
            "sourceUrl": "https://www.pinterest.com/pin/demo-arch-001",
            "finalPath": "C:/DemoDownloads/北欧极简建筑光影图集_01.png",
            "thumbnail": "demo-multiimage",
            "createdAt": "2026-12-07T12:30:00Z",
            "completedAt": "2026-12-07T12:30:18Z",
            "status": "done",
            "resourceId": 1,
            "codec": "",
            "format": "png",
            "fileSize": 15_520_000,
        },
        {
            "id": "demo-cloudfile",
            "taskId": "task-demo-cloudfile",
            "siteId": "baidu",
            "kind": "file",
            "title": "开源字体与界面排版规范手册.pdf",
            "sourceUrl": "https://pan.baidu.com/s/1DemoManual001",
            "finalPath": "C:/DemoDownloads/开源字体与界面排版规范手册.pdf",
            "thumbnail": "",
            "createdAt": "2026-12-07T11:48:00Z",
            "completedAt": "2026-12-07T11:48:35Z",
            "status": "done",
            "resourceId": 0,
            "codec": "",
            "format": "pdf",
            "fileSize": 19_080_000,
        },
        {
            "id": "demo-7z",
            "taskId": "task-demo-7z",
            "siteId": "xunlei",
            "kind": "file",
            "title": "Blender 开放场景工程归档.7z",
            "sourceUrl": "https://pan.xunlei.com/s/DemoScene7z001",
            "finalPath": "C:/DemoDownloads/Blender开放场景工程归档.7z",
            "thumbnail": "",
            "createdAt": "2026-12-07T11:10:00Z",
            "completedAt": "2026-12-07T11:12:04Z",
            "status": "done",
            "resourceId": 0,
            "codec": "",
            "format": "7z",
            "fileSize": 258_400_000,
        },
    ]

    thumbs = {
        "demo-video": artworks["video_twilight"]["dataUrl"],
        "demo-livephoto": artworks["livephoto_ginkgo"]["dataUrl"],
        "demo-epub": artworks["epub_westlake"]["dataUrl"],
        "demo-audio": artworks["audio_vinyl"]["dataUrl"],
        "demo-article": artworks["article_editorial"]["dataUrl"],
        "demo-multiimage": artworks["gallery_arch"]["dataUrl"],
    }

    preview_by_url = {
        "https://demo.invalid/cover/video.png": artworks["video_twilight"]["dataUrl"],
        "https://demo.invalid/img/live-1.png": artworks["livephoto_ginkgo"]["dataUrl"],
        "https://demo.invalid/img/live-2.png": artworks["gallery_arch"]["dataUrl"],
        "https://demo.invalid/img/live-3.png": artworks["gallery_coast"]["dataUrl"],
        "https://demo.invalid/img/live-4.png": artworks["gallery_ceramic"]["dataUrl"],
    }

    # 1) 媒体资源选择器数据（Bilibili 4K 多编码视频 + 无损/高清音轨）
    extract_video = {
        "type": "video",
        "siteId": "bilibili",
        "id": "BV1Demo4K0001",
        "title": "山海暮色 · 开放短片 4K 60fps 色彩演示",
        "author": "MFetch 演示工作室",
        "coverUrl": "https://demo.invalid/cover/video.png",
        "sourceUrl": "https://www.bilibili.com/video/BV1Demo4K0001",
        "seasonTitle": "",
        "episodeTitle": "",
        "isAnonymous": False,
        "usedAccountId": "demo-bili",
        "unavailableMedia": 0,
        "mediaItems": [],
        "episodes": [],
        "images": [],
        "videoStreams": [
            {
                "id": 120, "stream_key": "v-4k-hevc", "quality_group_key": "q-2160p",
                "quality_label": "4K 超清", "width": 3840, "height": 2160, "codec": "hev1.1.6.L150",
                "frame_rate": "60fps", "container": "mp4", "bandwidth": 14_800_000, "size": 184_600_000, "need_auth": False,
            },
            {
                "id": 120, "stream_key": "v-4k-av1", "quality_group_key": "q-2160p",
                "quality_label": "4K 超清", "width": 3840, "height": 2160, "codec": "av01.0.12M.08",
                "frame_rate": "60fps", "container": "mp4", "bandwidth": 11_200_000, "size": 142_300_000, "need_auth": False,
            },
            {
                "id": 116, "stream_key": "v-1080p60-hevc", "quality_group_key": "q-1080p60",
                "quality_label": "1080P 60帧", "width": 1920, "height": 1080, "codec": "hev1.1.6.L123",
                "frame_rate": "60fps", "container": "mp4", "bandwidth": 6_400_000, "size": 78_500_000, "need_auth": False,
            },
            {
                "id": 80, "stream_key": "v-1080p-avc", "quality_group_key": "q-1080p",
                "quality_label": "1080P 高清", "width": 1920, "height": 1080, "codec": "avc1.640028",
                "frame_rate": "30fps", "container": "mp4", "bandwidth": 3_800_000, "size": 46_200_000, "need_auth": False,
            },
            {
                "id": 64, "stream_key": "v-720p-avc", "quality_group_key": "q-720p",
                "quality_label": "720P 高清", "width": 1280, "height": 720, "codec": "avc1.64001F",
                "frame_rate": "30fps", "container": "mp4", "bandwidth": 2_100_000, "size": 25_400_000, "need_auth": False,
            },
        ],
        "audioStreams": [
            {"id": 30251, "stream_key": "a-flac", "quality": "Hi-Res 无损", "codec": "flac", "container": "flac", "bandwidth": 960_000, "size": 18_400_000},
            {"id": 30280, "stream_key": "a-192k", "quality": "192K 立体声", "codec": "mp4a.40.2", "container": "m4a", "bandwidth": 192_000, "size": 3_800_000},
            {"id": 30232, "stream_key": "a-128k", "quality": "128K 标准", "codec": "mp4a.40.2", "container": "m4a", "bandwidth": 128_000, "size": 2_450_000},
        ],
    }

    # 2) 图文及文章归档选择器（小红书多图 + 实况照片 + 完整正文归档）
    extract_article = {
        "type": "collection",
        "siteId": "xiaohongshu",
        "id": "demo-xhs-001",
        "title": "秋日银杏与晨光 · 实况摄影与调色笔记",
        "author": "林间光影志（演示）",
        "coverUrl": "https://demo.invalid/img/live-1.png",
        "sourceUrl": "https://www.xiaohongshu.com/explore/demo-live-001",
        "seasonTitle": "",
        "episodeTitle": "",
        "isAnonymous": True,
        "usedAccountId": "",
        "unavailableMedia": 0,
        "episodes": [],
        "videoStreams": [],
        "audioStreams": [],
        "images": [],
        "article": {
            "id": "demo-xhs-001",
            "kind": "note",
            "title": "秋日银杏与晨光 · 实况摄影与调色笔记",
            "author": "林间光影志（演示）",
            "sourceUrl": "https://www.xiaohongshu.com/explore/670000000000000000000001",
            "coverUrl": "https://demo.invalid/img/live-1.png",
            "wordCount": 684,
            "paragraphs": [
                "立冬前后的上午九点，低角度日光斜穿过窗格，银杏叶片在暖灰墙面上投下柔和层次。",
                "这组演示笔记包含实况静态原图、实况动态视频轨，以及两张极简建筑光影对照图，可按需批量保存媒体或一键归档为 Markdown / EPUB / DOCX。",
            ],
            "complete": True,
            "defaultFormat": "md",
        },
        "mediaItems": [
            {
                "id": "m-live-img", "postId": "demo-xhs-001", "index": 0, "type": "image",
                "title": "实况 01 · 银杏晨光（静态原图）", "coverUrl": "https://demo.invalid/img/live-1.png",
                "durationSeconds": 0, "sourceUrl": "https://demo.invalid/img/live-1.png",
                "progressiveStreams": [
                    {"id": 1, "stream_key": "live-1-jpg", "quality_label": "原图 JPEG", "width": 2048, "height": 2048, "codec": "jpeg", "container": "jpg", "bandwidth": 0, "size": 3_480_000, "need_auth": False},
                    {"id": 2, "stream_key": "live-1-heic", "quality_label": "原图 HEIC", "width": 2048, "height": 2048, "codec": "heic", "container": "heic", "bandwidth": 0, "size": 1_920_000, "need_auth": False},
                ],
            },
            {
                "id": "m-live-mov", "postId": "demo-xhs-001", "index": 1, "type": "video",
                "title": "实况 01 · 银杏微风（动态实况 MP4）", "coverUrl": "https://demo.invalid/img/live-1.png",
                "durationSeconds": 3, "sourceUrl": "https://demo.invalid/img/live-1.png",
                "progressiveStreams": [
                    {"id": 3, "stream_key": "live-1-mp4", "quality_label": "实况动态 1080P", "width": 1440, "height": 1440, "codec": "h264", "container": "mp4", "animated": True, "has_audio": True, "bandwidth": 4_200_000, "size": 2_940_000, "need_auth": False},
                ],
            },
            {
                "id": "m-arch", "postId": "demo-xhs-001", "index": 2, "type": "image",
                "title": "配图 02 · 暖光拱门建筑", "coverUrl": "https://demo.invalid/img/live-2.png",
                "durationSeconds": 0, "sourceUrl": "https://demo.invalid/img/live-2.png",
                "progressiveStreams": [
                    {"id": 4, "stream_key": "arch-png", "quality_label": "高清原图", "width": 1600, "height": 1600, "codec": "png", "container": "png", "bandwidth": 0, "size": 2_610_000, "need_auth": False},
                ],
            },
            {
                "id": "m-coast", "postId": "demo-xhs-001", "index": 3, "type": "image",
                "title": "配图 03 · 海岸灯塔与柔雾", "coverUrl": "https://demo.invalid/img/live-3.png",
                "durationSeconds": 0, "sourceUrl": "https://demo.invalid/img/live-3.png",
                "progressiveStreams": [
                    {"id": 5, "stream_key": "coast-png", "quality_label": "高清原图", "width": 1600, "height": 1600, "codec": "png", "container": "png", "bandwidth": 0, "size": 2_380_000, "need_auth": False},
                ],
            },
            {
                "id": "m-ceramic", "postId": "demo-xhs-001", "index": 4, "type": "image",
                "title": "配图 04 · 暖陶与桉树叶静物", "coverUrl": "https://demo.invalid/img/live-4.png",
                "durationSeconds": 0, "sourceUrl": "https://demo.invalid/img/live-4.png",
                "progressiveStreams": [
                    {"id": 6, "stream_key": "ceramic-png", "quality_label": "高清原图", "width": 1600, "height": 1600, "codec": "png", "container": "png", "bandwidth": 0, "size": 2_120_000, "need_auth": False},
                ],
            },
        ],
    }

    # 3) 网盘文件选择器（夸克网盘多级目录 + 自动解压压缩包）
    extract_cloud = {
        "type": "file_share",
        "siteId": "quark",
        "id": "demo-share-001",
        "title": "开放设计素材与文档归档（演示分享）",
        "author": "",
        "coverUrl": "",
        "sourceUrl": "https://pan.quark.cn/s/demo-share-001",
        "seasonTitle": "",
        "episodeTitle": "",
        "isAnonymous": False,
        "usedAccountId": "demo-quark",
        "unavailableMedia": 0,
        "mediaItems": [],
        "episodes": [],
        "videoStreams": [],
        "audioStreams": [],
        "images": [],
        "fileShare": {
            "siteId": "quark",
            "shareId": "demo-share-001",
            "title": "开放设计素材与文档归档（演示分享）",
            "rootId": "0",
            "sourceUrl": "https://pan.quark.cn/s/DemoShare001",
            "needsPasscode": False,
            "needsLogin": False,
            "total": 6,
            "hasMore": False,
            "items": [
                {"id": "f-dir-1", "parentId": "0", "name": "01_原创插画与封面样本", "kind": "directory", "size": 0, "modifiedAt": 1765080000, "downloadable": True},
                {"id": "f-dir-2", "parentId": "0", "name": "02_公版文学与排印测试", "kind": "directory", "size": 0, "modifiedAt": 1765076400, "downloadable": True},
                {"id": "f-zip", "parentId": "0", "name": "开放演示素材包_摄影与排印样本.zip", "kind": "file", "extension": "zip", "size": 134_620_000, "modifiedAt": 1765072800, "downloadable": True},
                {"id": "f-mp4", "parentId": "0", "name": "山海暮色_4K60fps_演示片段.mp4", "kind": "file", "extension": "mp4", "size": 184_600_000, "modifiedAt": 1765069200, "downloadable": True},
                {"id": "f-pdf", "parentId": "0", "name": "开源字体与界面排版规范手册.pdf", "kind": "file", "extension": "pdf", "size": 19_080_000, "modifiedAt": 1765065600, "downloadable": True},
                {"id": "f-flac", "parentId": "0", "name": "雨夜LoFi钢琴即兴_无损演示.flac", "kind": "file", "extension": "flac", "size": 31_450_000, "modifiedAt": 1765062000, "downloadable": True},
            ],
        },
    }

    # 4) 本地阅读器公版文学数据（明·张岱《陶庵梦忆》）
    local_book = {
        "title": "陶庵梦忆",
        "author": "（明）张岱",
        "language": "zh-CN",
        "description": "明末清初小品文经典（公版古籍演示样本）",
        "cover": artworks["epub_westlake"]["dataUrl"],
        "readingOrder": [0, 1, 2],
        "chapterCount": 3,
        "positionKey": "demo-epub-taoan",
        "contents": [
            {"id": "ch-0", "title": "卷三 · 湖心亭看雪", "level": 1, "chapter": 0, "anchor": "sec-0"},
            {"id": "ch-1", "title": "卷七 · 西湖七月半", "level": 1, "chapter": 1, "anchor": "sec-1"},
            {"id": "ch-2", "title": "卷四 · 虎丘中秋夜", "level": 1, "chapter": 2, "anchor": "sec-2"},
        ],
    }

    chapter_0_html = """
    <h1 id="sec-0">卷三 · 湖心亭看雪</h1>
    <p>崇祯五年十二月，余住西湖。大雪三日，湖中人鸟声俱绝。是日更定矣，余拏一小舟，拥毳衣炉火，独往湖心亭看雪。雾凇沆砀，天与云与山与水，上下一白。湖上影子，惟长堤一痕、湖心亭一点、与余舟一芥、舟中人两三粒而已。</p>
    <p>到亭上，有两人铺毡对坐，一童子烧酒炉正沸。见余，大喜曰：“湖中焉得更有此人！”拉余同饮。余强饮三大白而别。问其姓氏，是金陵人，客此。及下船，舟子喃喃曰：“莫说相公痴，更有痴似相公者！”</p>
    <h2>编者演示注记</h2>
    <p>本文选自明代张岱《陶庵梦忆》（公版古籍），用于演示 MFetch 本地电子书阅读器的目录大纲、中文排版行距、字号调节与阅读进度记忆能力。</p>
    """

    # 5) 压缩包浏览与解压模拟数据
    archive_info = {
        "path": "C:/DemoDownloads/开放演示素材包_摄影与排印样本.zip",
        "requestedPath": "C:/DemoDownloads/开放演示素材包_摄影与排印样本.zip",
        "name": "开放演示素材包_摄影与排印样本.zip",
        "format": "zip",
        "fileSize": 134_620_000,
        "entryCount": 14,
        "totalUncompressedSize": 168_940_000,
        "encrypted": False,
        "needsPasswordToList": False,
        "isMultiVolume": False,
        "volumeCount": 1,
        "volumes": ["开放演示素材包_摄影与排印样本.zip"],
        "missingVolumes": [],
        "solid": False,
    }
    archive_root_entries = [
        {"id": "e1", "name": "covers", "path": "covers", "parentPath": "", "kind": "directory", "size": 0, "compressedSize": 0, "modifiedAt": 1765072800, "extractable": True},
        {"id": "e2", "name": "docs", "path": "docs", "parentPath": "", "kind": "directory", "size": 0, "compressedSize": 0, "modifiedAt": 1765072500, "extractable": True},
        {"id": "e3", "name": "audio", "path": "audio", "parentPath": "", "kind": "directory", "size": 0, "compressedSize": 0, "modifiedAt": 1765072200, "extractable": True},
        {"id": "e4", "name": "山海暮色_4K演示静帧.png", "path": "山海暮色_4K演示静帧.png", "parentPath": "", "kind": "file", "size": 8_420_000, "compressedSize": 7_980_000, "modifiedAt": 1765071900, "extractable": True},
        {"id": "e5", "name": "陶庵梦忆_公版精校.epub", "path": "陶庵梦忆_公版精校.epub", "parentPath": "", "kind": "file", "size": 1_850_000, "compressedSize": 1_410_000, "modifiedAt": 1765071600, "extractable": True},
        {"id": "e6", "name": "palette-tokens.json", "path": "palette-tokens.json", "parentPath": "", "kind": "file", "size": 6_420, "compressedSize": 2_180, "modifiedAt": 1765071200, "extractable": True},
        {"id": "e7", "name": "README.md", "path": "README.md", "parentPath": "", "kind": "file", "size": 4_280, "compressedSize": 1_960, "modifiedAt": 1765071000, "extractable": True},
    ]

    payload = {
        "records": records,
        "thumbs": thumbs,
        "previewByUrl": preview_by_url,
        "extractVideo": extract_video,
        "extractArticle": extract_article,
        "extractCloud": extract_cloud,
        "localBook": local_book,
        "chapter0Html": chapter_0_html,
        "archiveInfo": archive_info,
        "archiveRootEntries": archive_root_entries,
        "videoUrl": f"{base_url}/__demo__/{video_filename}",
        "nowIso": now_iso,
    }

    return f"""
(() => {{
  const DEMO = {json.dumps(payload, ensure_ascii=False)};
  const fileStates = DEMO.records.map(r => ({{ id: r.id, status: "ready", canRecycle: true, message: "" }}));
  const accounts = [
    {{ siteId: "bilibili", accountId: "demo-bili", name: "示例账号", avatarUrl: "", status: "active", isActive: true }},
    {{ siteId: "quark", accountId: "demo-quark", name: "示例网盘", avatarUrl: "", status: "active", isActive: true }},
  ];
  const runtimeStatus = {{
    ytdlp: {{ key: "ytdlp", name: "yt-dlp", available: true, version: "2026.11", source: "bundled", kind: "binary", detail: "可用", path: "C:/Demo/bin/yt-dlp.exe", pairPath: "" }},
    jsRuntime: {{ key: "jsRuntime", name: "Deno", available: true, version: "2.5", source: "bundled", kind: "binary", detail: "可用", path: "C:/Demo/bin/deno.exe", pairPath: "" }},
    ffmpeg: {{ key: "ffmpeg", name: "FFmpeg", available: true, version: "8.1", source: "bundled", kind: "binary", detail: "可用", path: "C:/Demo/bin/ffmpeg.exe", pairPath: "" }},
  }};
  const downloadSettings = {{
    parallelTasks: 3, connections: 4, adaptive: true, speedLimit: 0,
    autoResume: true, allowBookSourceTun: false, cloudTempTransfer: true,
  }};
  const lifecycleState = {{
    trayAvailable: true, closeBehavior: "ask", downloadNotifications: true,
    notificationsSupported: true, hasActiveDownload: false,
  }};

  async function dispatch(method, args = []) {{
    switch (method) {{
      case "DesktopService.DownloadHistory": return DEMO.records;
      case "DesktopService.GetDownloadTasks": return [];
      case "DesktopService.GetDownloadFileStates": return fileStates;
      case "DesktopService.GalleryThumbnail": return DEMO.thumbs[args[0]] || "";
      case "DesktopService.FetchPreviewBase64": return DEMO.previewByUrl[args[0]] || "";
      case "DesktopService.GetAccounts": return accounts;
      case "DesktopService.GetRuntimeStatus": return runtimeStatus;
      case "DesktopService.GetDownloadSettings": return downloadSettings;
      case "DesktopService.GetLifecycleState": return lifecycleState;
      case "DesktopService.GetDefaultDownloadDirectory": return "C:/DemoDownloads";
      case "DesktopService.ValidateDownloadDirectory": return args[0] || "C:/DemoDownloads";
      case "DesktopService.ListBookSources": return [];
      case "DesktopService.GetClipboardSignalState": return {{ seq: 0, watching: false }};
      case "DesktopService.Extract":
      case "DesktopService.ExtractWithPasscode": {{
        const url = String(args[0] || "");
        if (url.includes("xiaohongshu")) return DEMO.extractArticle;
        if (url.includes("quark")) return DEMO.extractCloud;
        return DEMO.extractVideo;
      }}
      case "DesktopService.ListShareDirectory":
        return {{ parentId: args[3] || "0", items: DEMO.extractCloud.fileShare.items, total: 6, page: 1, hasMore: false }};
      case "DesktopService.OpenLocalView": {{
        const id = args[0];
        if (id === "demo-epub") {{
          return {{ token: "tok-epub", kind: "document", urls: [], index: 0, book: true }};
        }}
        if (id === "demo-video") {{
          return {{ token: "tok-video", kind: "video", urls: [DEMO.videoUrl], index: 0, book: false }};
        }}
        return {{ token: "tok-other", kind: "image", urls: [DEMO.thumbs["demo-livephoto"]], index: 0, book: false }};
      }}
      case "DesktopService.OpenLocalBook": return DEMO.localBook;
      case "DesktopService.ReadLocalBookChapter":
        return {{ html: DEMO.chapter0Html, sections: [{{ id: "sec-0", title: "卷三 · 湖心亭看雪", level: 1 }}] }};
      case "DesktopService.RenewLocalView": return true;
      case "DesktopService.CloseLocalView": return;
      case "DesktopService.InspectDownloadArchive":
      case "DesktopService.InspectArchive":
        return DEMO.archiveInfo;
      case "DesktopService.ListArchiveDirectory":
        return {{ dirPath: args[2] || "", items: DEMO.archiveRootEntries, total: DEMO.archiveRootEntries.length, page: 1, pageSize: 200, hasMore: false }};
      default:
        return null;
    }}
  }}

  window.mygo = {{
    locale: "zh-CN",
    dir: "ltr",
    on: () => () => {{}},
    once: () => () => {{}},
    channel: () => ({{ id: "demo-ch", close: () => {{}} }}),
    call: (method, ...args) => dispatch(method, args),
    callWith: (method, args) => dispatch(method, args),
  }};
}})();
"""


def webm_to_gif(webm_path: Path, gif_path: Path, crop: str, width: int, fps: int = 20, start_sec: float = 0.0):
    """使用 FFmpeg 两遍调色板优化输出高清晰度且体积紧凑的 GIF。"""
    vf_base = f"fps={fps},{crop},scale={width}:-1:flags=lanczos"
    palette = webm_path.with_suffix(".palette.png")
    ss_args = ["-ss", f"{start_sec:.2f}"] if start_sec > 0 else []
    subprocess.run(
        ["ffmpeg", "-y", *ss_args, "-i", str(webm_path), "-vf", f"{vf_base},palettegen=max_colors=96:stats_mode=diff", str(palette)],
        check=True,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )
    subprocess.run(
        [
            "ffmpeg",
            "-y",
            *ss_args,
            "-i",
            str(webm_path),
            "-i",
            str(palette),
            "-lavfi",
            f"{vf_base} [x]; [x][1:v] paletteuse=dither=bayer:bayer_scale=3:diff_mode=rectangle",
            str(gif_path),
        ],
        check=True,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )
    palette.unlink(missing_ok=True)


def set_theme_and_prefs(page, theme: str):
    page.evaluate(
        """(t) => {
          localStorage.setItem('media-fetcher.preferences.v1', JSON.stringify({
            downloadDirectory: 'C:/DemoDownloads',
            theme: t,
            creativeLogoMode: 'fixed',
            creativeLogoArtwork: 'botanical-logo',
            defaultAudioFormat: 'm4a',
            autoDetectClipboard: false,
            closeBehavior: 'ask',
            downloadNotifications: true,
          }));
          document.documentElement.dataset.theme = t;
        }""",
        theme,
    )


def close_dialog(page):
    """稳健关闭当前任意弹窗，避免遮罩拦截后续点击。"""
    dlg = page.locator('[role="dialog"]')
    if dlg.count() == 0:
        return
    close_btn = page.locator('[role="dialog"] button[aria-label="关闭"], [role="dialog"] button[title="关闭"], [role="dialog"] .close-btn').first
    if close_btn.count() > 0:
        close_btn.click(force=True)
    else:
        page.keyboard.press("Escape")
    try:
        dlg.first.wait_for(state="hidden", timeout=2000)
    except Exception:
        page.locator(".modal-overlay").first.click(position={"x": 8, "y": 8}, force=True)
    page.wait_for_timeout(200)


def main():
    assert DIST_DIR.exists(), f"请先执行 pnpm run build，未找到 {DIST_DIR}"
    tmp_dir = Path(tempfile.mkdtemp(prefix="mfetch-readme-demo-"))
    generated: list[str] = []

    try:
        with sync_playwright() as p:
            browser = p.chromium.launch(headless=True)

            # 1) 生成原创 SVG 封面 PNG 与真实可播放演示 MP4
            artworks = rasterize_artworks(browser, tmp_dir)
            video_mp4 = build_demo_video_mp4(Path(artworks["video_twilight"]["path"]), tmp_dir / "demo-twilight.mp4")

            httpd, port = start_demo_server(DIST_DIR, tmp_dir)
            base_url = f"http://127.0.0.1:{port}"
            mock_script = build_mock_ipc_script(base_url, artworks, video_mp4.name)

            try:
                # 统一 1120x720 @ DPR 2 截图上下文
                ctx = browser.new_context(viewport=VIEWPORT, device_scale_factor=2)
                ctx.add_init_script(mock_script)
                ctx.add_init_script(
                    """localStorage.setItem('media-fetcher.preferences.v1', JSON.stringify({
                      downloadDirectory: 'C:/DemoDownloads',
                      theme: 'light',
                      creativeLogoMode: 'fixed',
                      creativeLogoArtwork: 'botanical-logo',
                      defaultAudioFormat: 'm4a',
                      autoDetectClipboard: false,
                      closeBehavior: 'ask',
                      downloadNotifications: true,
                    }));"""
                )
                page = ctx.new_page()
                errors: list[str] = []
                page.on("pageerror", lambda e: errors.append(str(e)))
                page.goto(base_url + "/", wait_until="networkidle")
                page.wait_for_selector(".gallery .tile")
                # 等待首页草木成字创意字标全部字母完全绘制落定
                page.wait_for_timeout(7200)
                page.mouse.move(0, 0)

                # [1] 首页浅色主题
                page.screenshot(path=str(OUT_DIR / "home-light.png"))
                generated.append("home-light.png")

                # [2] 首页深色主题
                set_theme_and_prefs(page, "dark")
                page.wait_for_timeout(350)
                page.mouse.move(0, 0)
                page.screenshot(path=str(OUT_DIR / "home-dark.png"))
                generated.append("home-dark.png")

                # 切回浅色主题继续截取核心功能弹窗与子页
                set_theme_and_prefs(page, "light")
                page.wait_for_timeout(250)

                # [3] 媒体资源选择器（Bilibili 4K 多编码 + 音轨）
                inp = page.get_by_role("textbox", name="你的链接")
                inp.fill("https://www.bilibili.com/video/BV1Demo4K0001")
                page.get_by_role("button", name="下载", exact=True).click()
                page.wait_for_selector('[role="dialog"]')
                page.wait_for_timeout(350)
                page.mouse.move(0, 0)
                page.screenshot(path=str(OUT_DIR / "resource-picker-light.png"))
                generated.append("resource-picker-light.png")
                close_dialog(page)

                # [4] 图文及文章归档选择器（小红书多图 + 实况 + 正文归档）
                inp.fill("https://www.xiaohongshu.com/explore/670000000000000000000001")
                page.get_by_role("button", name="下载", exact=True).click()
                page.wait_for_selector('[role="dialog"]')
                page.wait_for_timeout(380)
                page.mouse.move(0, 0)
                page.screenshot(path=str(OUT_DIR / "article-archive-picker-light.png"))
                generated.append("article-archive-picker-light.png")
                close_dialog(page)

                # [5] 网盘文件选择器（夸克网盘目录浏览 + 勾选文件）
                inp.fill("https://pan.quark.cn/s/DemoShare001")
                page.get_by_role("button", name="下载", exact=True).click()
                page.wait_for_selector('[role="dialog"]')
                page.wait_for_timeout(350)
                # 勾选两项文件，展示真实选中汇总与自动解压选项
                zip_row = page.locator('[role="dialog"] :text("开放演示素材包")').first
                if zip_row.count() > 0:
                    zip_row.click(force=True)
                    page.wait_for_timeout(120)
                page.mouse.move(0, 0)
                page.screenshot(path=str(OUT_DIR / "cloud-file-picker-light.png"))
                generated.append("cloud-file-picker-light.png")
                close_dialog(page)
                inp.fill("")

                # [6] 压缩包浏览及解压界面（从首页第 4 张 ZIP 卡片点击打开）
                page.locator(".gallery .tile").nth(3).locator(".cover").click()
                page.wait_for_selector('[role="dialog"]')
                page.wait_for_timeout(380)
                page.mouse.move(0, 0)
                page.screenshot(path=str(OUT_DIR / "archive-browser-light.png"))
                generated.append("archive-browser-light.png")
                close_dialog(page)

                # [7] 本地阅读器（点击首页第 3 张公版 EPUB 卡片）
                page.locator(".gallery .tile").nth(2).locator(".cover").click()
                page.wait_for_selector(".local-viewer")
                page.wait_for_timeout(450)
                # 展开左侧目录大纲，展示更丰富的阅读器形态
                toc_btn = page.locator('.local-viewer button[title*="目录"], .local-viewer button[aria-label*="目录"]').first
                if toc_btn.count() > 0:
                    toc_btn.click()
                    page.wait_for_timeout(260)
                page.mouse.move(0, 0)
                page.screenshot(path=str(OUT_DIR / "local-reader-light.png"))
                generated.append("local-reader-light.png")
                page.get_by_role("button", name="返回").click()
                page.wait_for_timeout(260)

                # [8] 音视频播放器（深色模式更突出画面质感；点击首页第 1 张 4K 短片卡片）
                set_theme_and_prefs(page, "dark")
                page.wait_for_timeout(220)
                page.locator(".gallery .tile").nth(0).locator(".cover").click()
                page.wait_for_selector(".local-viewer video")
                page.wait_for_function("() => { const v = document.querySelector('.local-viewer video'); return v && v.readyState >= 1; }")
                # 精准定位到 00:05 处并移除焦点框，呈现干净的进度条与完整画面
                page.evaluate("""() => new Promise(resolve => {
                  const v = document.querySelector('.local-viewer video');
                  if (document.activeElement instanceof HTMLElement) document.activeElement.blur();
                  if (!v) return resolve();
                  v.pause();
                  const done = () => { v.dispatchEvent(new Event('timeupdate')); resolve(); };
                  v.addEventListener('seeked', done, { once: true });
                  v.currentTime = 5.0;
                  setTimeout(done, 500);
                })""")
                page.wait_for_timeout(220)
                page.mouse.move(0, 0)
                page.screenshot(path=str(OUT_DIR / "media-player-dark.png"))
                generated.append("media-player-dark.png")
                page.get_by_role("button", name="返回").click()
                page.wait_for_timeout(260)

                # [9] 我的下载列表（浅色模式完整展示全部 9 种资源类型）
                set_theme_and_prefs(page, "light")
                page.wait_for_timeout(220)
                page.get_by_role("button", name="打开详细管理页").click()
                page.wait_for_selector(".downloads-view .list-item")
                page.wait_for_timeout(450)
                page.mouse.move(0, 0)
                page.screenshot(path=str(OUT_DIR / "downloads-light.png"))
                generated.append("downloads-light.png")

                ctx.close()

                # [10] 录制 Liquid Glass Tabs 动效 GIF（轻量高流畅度，紧裁首页 Tabs + 图标区）
                vid_tabs_dir = tmp_dir / "vid_tabs"
                vid_tabs_dir.mkdir(exist_ok=True)
                vt_ctx = browser.new_context(
                    viewport={"width": 960, "height": 640},
                    device_scale_factor=1,
                    record_video_dir=str(vid_tabs_dir),
                    record_video_size={"width": 960, "height": 640},
                )
                vt_ctx.add_init_script(mock_script)
                vt_ctx.add_init_script(
                    """localStorage.setItem('media-fetcher.preferences.v1', JSON.stringify({
                      downloadDirectory: 'C:/DemoDownloads', theme: 'light',
                      creativeLogoMode: 'static', creativeLogoArtwork: 'botanical-logo',
                      defaultAudioFormat: 'm4a', autoDetectClipboard: false,
                      closeBehavior: 'ask', downloadNotifications: true,
                    }));"""
                )
                vt_page = vt_ctx.new_page()
                vt_page.goto(base_url + "/", wait_until="networkidle")
                vt_page.wait_for_selector(".liquid-tabs-track")
                vt_page.wait_for_timeout(300)
                tb = vt_page.locator(".supported-sites-block").bounding_box()
                # 录制前移走光标避免遮挡，依次演示远跳、邻跳、快速连点与返回
                for tid, wait_ms in [("cloud", 620), ("media", 560), ("books", 560), ("frequent", 680)]:
                    vt_page.click(f'[data-tab-id="{tid}"]')
                    vt_page.wait_for_timeout(wait_ms)
                vt_path = Path(vt_page.video.path())
                vt_ctx.close()

                crop_y = max(0, int(tb["y"] - 26))
                crop_h = min(640 - crop_y, int(tb["height"] + 54))
                crop_w = 680
                crop_x = (960 - crop_w) // 2
                webm_to_gif(
                    vt_path,
                    OUT_DIR / "liquid-tabs-motion.gif",
                    crop=f"crop={crop_w}:{crop_h}:{crop_x}:{crop_y}",
                    width=560,
                    fps=20,
                    start_sec=0.25,
                )
                generated.append("liquid-tabs-motion.gif")

                # [11] 录制首页更多菜单弹性展开与收回动效 GIF（单一主体按钮变形为菜单并收回）
                vid_menu_dir = tmp_dir / "vid_menu"
                vid_menu_dir.mkdir(exist_ok=True)
                vm_ctx = browser.new_context(
                    viewport={"width": 960, "height": 680},
                    device_scale_factor=1,
                    record_video_dir=str(vid_menu_dir),
                    record_video_size={"width": 960, "height": 680},
                )
                vm_ctx.add_init_script(mock_script)
                vm_ctx.add_init_script(
                    """localStorage.setItem('media-fetcher.preferences.v1', JSON.stringify({
                      downloadDirectory: 'C:/DemoDownloads', theme: 'light',
                      creativeLogoMode: 'static', creativeLogoArtwork: 'botanical-logo',
                      defaultAudioFormat: 'm4a', autoDetectClipboard: false,
                      closeBehavior: 'ask', downloadNotifications: true,
                    }));"""
                )
                vm_page = vm_ctx.new_page()
                vm_page.goto(base_url + "/", wait_until="networkidle")
                vm_page.wait_for_selector(".gallery .tile")
                vm_page.wait_for_timeout(350)
                gb = vm_page.locator(".gallery").bounding_box()
                # 演示：悬停卡片 2 -> 按钮变形展开菜单 -> 移开鼠标停留 -> 收回为按钮 -> 切换卡片 3 展开再收回
                t1 = vm_page.locator(".gallery .tile").nth(1)
                t2 = vm_page.locator(".gallery .tile").nth(2)
                t1.hover()
                vm_page.wait_for_timeout(240)
                t1.locator(".more").click()
                vm_page.wait_for_timeout(820)
                vm_page.mouse.move(40, 40)
                vm_page.wait_for_timeout(260)
                vm_page.keyboard.press("Escape")
                vm_page.wait_for_timeout(560)
                t2.hover()
                vm_page.wait_for_timeout(220)
                t2.locator(".more").click()
                vm_page.wait_for_timeout(780)
                vm_page.keyboard.press("Escape")
                vm_page.wait_for_timeout(560)
                vm_path = Path(vm_page.video.path())
                vm_ctx.close()

                m_crop_y = max(0, int(gb["y"] + 28))
                m_crop_h = min(680 - m_crop_y, 290)
                m_crop_w = 720
                m_crop_x = (960 - m_crop_w) // 2
                webm_to_gif(
                    vm_path,
                    OUT_DIR / "elastic-menu-motion.gif",
                    crop=f"crop={m_crop_w}:{m_crop_h}:{m_crop_x}:{m_crop_y}",
                    width=560,
                    fps=20,
                    start_sec=0.35,
                )
                generated.append("elastic-menu-motion.gif")

                summary = {
                    "generated": [
                        {"file": name, "bytes": (OUT_DIR / name).stat().st_size}
                        for name in generated
                    ],
                    "pageErrors": errors,
                }
                print(json.dumps(summary, ensure_ascii=False, indent=2))
            finally:
                httpd.shutdown()
                browser.close()
    finally:
        shutil.rmtree(tmp_dir, ignore_errors=True)


if __name__ == "__main__":
    main()
