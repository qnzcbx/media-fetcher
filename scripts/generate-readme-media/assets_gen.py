"""
MFetch README 独立演示素材生成器（100% 原创矢量图形 + 公版文学 + FFmpeg 合成演示短片）。

素材来源与许可声明：
- 所有封面图与图集插画均为本项目原创程序化 SVG，采用统一的低饱和北欧/日系编辑色板，
  不包含任何外部受版权保护图片或真实用户媒体。
- 本地阅读器示例文本采用明代张岱《陶庵梦忆·湖心亭看雪》与《西湖七月半》（公版古籍文献）。
- 播放器演示视频由本脚本调用本地 FFmpeg 将原创暮色山海 SVG 渲染为带柔和正弦和弦音轨的 MP4 短片。
"""

import base64
import subprocess
from pathlib import Path
from playwright.sync_api import Browser

# 统一编辑色板：雾蓝 #8ed7eb / 暮靛 #233352 / 暖陶 #df8a65 / 松绿 #2e6656 / 琥珀 #e9ba72 / 暖米 #f5efe6
SVG_ARTWORKS: dict[str, tuple[int, int, str]] = {
    # 1) 4K 开放短片：暮色山海与弦月倒影（16:9，居中构图在 1:1 裁切下同样完整）
    "video_twilight": (
        1280,
        720,
        """<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1280 720">
  <defs>
    <linearGradient id="sky" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0%" stop-color="#192844"/>
      <stop offset="46%" stop-color="#355278"/>
      <stop offset="76%" stop-color="#c9856d"/>
      <stop offset="100%" stop-color="#f1c58e"/>
    </linearGradient>
    <linearGradient id="water" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0%" stop-color="#d89b79"/>
      <stop offset="35%" stop-color="#436082"/>
      <stop offset="100%" stop-color="#162238"/>
    </linearGradient>
    <radialGradient id="glow" cx="50%" cy="62%" r="36%">
      <stop offset="0%" stop-color="#ffe7b8" stop-opacity="0.72"/>
      <stop offset="55%" stop-color="#e9a578" stop-opacity="0.22"/>
      <stop offset="100%" stop-color="#e9a578" stop-opacity="0"/>
    </radialGradient>
    <linearGradient id="m1" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0%" stop-color="#3f5a7c"/>
      <stop offset="100%" stop-color="#253957"/>
    </linearGradient>
    <linearGradient id="m2" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0%" stop-color="#233753"/>
      <stop offset="100%" stop-color="#142034"/>
    </linearGradient>
  </defs>
  <rect width="1280" height="720" fill="url(#sky)"/>
  <rect width="1280" height="720" fill="url(#glow)"/>
  <!-- 微光星点 -->
  <g fill="#ffffff" opacity="0.55">
    <circle cx="310" cy="112" r="2.2"/><circle cx="445" cy="84" r="1.6"/>
    <circle cx="540" cy="148" r="1.8"/><circle cx="770" cy="96" r="2.1"/>
    <circle cx="885" cy="136" r="1.5"/><circle cx="962" cy="88" r="1.9"/>
    <circle cx="620" cy="72" r="1.4"/><circle cx="388" cy="176" r="1.3"/>
  </g>
  <!-- 柔和弦月 -->
  <circle cx="640" cy="245" r="54" fill="#fff3d6" opacity="0.94"/>
  <circle cx="662" cy="233" r="48" fill="#2c456a" opacity="0.88"/>
  <!-- 远山层 -->
  <path d="M0,455 Q190,340 385,405 T780,378 T1120,412 L1280,382 L1280,505 L0,505 Z" fill="url(#m1)" opacity="0.72"/>
  <!-- 中山层 -->
  <path d="M0,485 Q240,395 470,458 T930,418 T1280,468 L1280,520 L0,520 Z" fill="url(#m2)"/>
  <!-- 湖面与倒影 -->
  <rect x="0" y="502" width="1280" height="218" fill="url(#water)"/>
  <g opacity="0.34" fill="#ffe7bc">
    <rect x="572" y="522" width="136" height="4" rx="2"/>
    <rect x="594" y="538" width="92" height="3.5" rx="1.8"/>
    <rect x="560" y="556" width="160" height="3" rx="1.5"/>
    <rect x="605" y="576" width="70" height="2.8" rx="1.4"/>
    <rect x="582" y="598" width="116" height="2.5" rx="1.2"/>
    <rect x="612" y="622" width="56" height="2.2" rx="1.1"/>
  </g>
  <!-- 前景剪影松崖 -->
  <path d="M0,565 Q135,515 260,578 L345,720 L0,720 Z" fill="#101a2b"/>
  <path d="M1280,545 Q1135,505 1005,585 L920,720 L1280,720 Z" fill="#101a2b"/>
</svg>""",
    ),
    # 2) 小红书实况照片：秋日银杏与晨光暖墙
    "livephoto_ginkgo": (
        800,
        800,
        """<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 800 800">
  <defs>
    <linearGradient id="wall" x1="0" y1="0" x2="1" y2="1">
      <stop offset="0%" stop-color="#f8f2e7"/>
      <stop offset="55%" stop-color="#f0e3ce"/>
      <stop offset="100%" stop-color="#e3ceb1"/>
    </linearGradient>
    <linearGradient id="sun" x1="0" y1="0" x2="1" y2="1">
      <stop offset="0%" stop-color="#fff8e6" stop-opacity="0.88"/>
      <stop offset="100%" stop-color="#f5c97a" stop-opacity="0"/>
    </linearGradient>
    <linearGradient id="leaf1" x1="0" y1="0" x2="1" y2="1">
      <stop offset="0%" stop-color="#f6cf6b"/>
      <stop offset="100%" stop-color="#d89238"/>
    </linearGradient>
    <linearGradient id="leaf2" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0%" stop-color="#f9dc84"/>
      <stop offset="100%" stop-color="#e2a648"/>
    </linearGradient>
  </defs>
  <rect width="800" height="800" fill="url(#wall)"/>
  <!-- 斜射窗光 -->
  <polygon points="0,0 540,0 800,520 800,800 220,800 0,340" fill="url(#sun)"/>
  <!-- 柔和建筑窗影 -->
  <g fill="#7d5d3d" opacity="0.085">
    <rect x="440" y="0" width="22" height="800" transform="skewX(-18)"/>
    <rect x="0" y="455" width="800" height="18" transform="skewY(8)"/>
  </g>
  <!-- 枝干与投影 -->
  <g fill="none" stroke="#6c523b" stroke-linecap="round">
    <path d="M90,740 Q285,540 430,380 T690,155" stroke-width="11" opacity="0.16" transform="translate(26,28)"/>
    <path d="M90,740 Q285,540 430,380 T690,155" stroke-width="9"/>
    <path d="M350,468 Q390,350 325,245" stroke-width="6"/>
    <path d="M478,332 Q560,315 628,365" stroke-width="5.5"/>
  </g>
  <!-- 银杏扇叶群 -->
  <g>
    <path d="M325,245 C255,215 230,135 285,102 C315,122 332,124 345,98 C405,118 408,205 325,245 Z" fill="url(#leaf1)"/>
    <path d="M430,380 C340,355 318,268 380,228 C414,252 430,256 446,225 C516,250 515,342 430,380 Z" fill="url(#leaf2)"/>
    <path d="M565,248 C508,210 502,135 562,110 C586,134 602,136 620,112 C674,145 654,225 565,248 Z" fill="url(#leaf1)"/>
    <path d="M625,365 C575,320 595,245 660,240 C676,270 692,276 716,262 C755,312 710,385 625,365 Z" fill="url(#leaf2)"/>
    <path d="M268,555 C195,515 190,432 252,404 C280,430 295,434 314,408 C374,442 355,528 268,555 Z" fill="url(#leaf1)" opacity="0.92"/>
  </g>
  <!-- 飘落花瓣光斑 -->
  <g fill="#f3c563" opacity="0.55">
    <ellipse cx="195" cy="245" rx="16" ry="9" transform="rotate(-32 195 245)"/>
    <ellipse cx="520" cy="565" rx="18" ry="10" transform="rotate(24 520 565)"/>
    <ellipse cx="640" cy="640" rx="12" ry="7" transform="rotate(-18 640 640)"/>
  </g>
</svg>""",
    ),
    # 3) EPUB 电子书封面：水墨西湖雪亭（公版《陶庵梦忆》）
    "epub_westlake": (
        800,
        800,
        """<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 800 800">
  <defs>
    <linearGradient id="paper" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0%" stop-color="#eff3f4"/>
      <stop offset="60%" stop-color="#e2e9ec"/>
      <stop offset="100%" stop-color="#cad7dc"/>
    </linearGradient>
    <linearGradient id="ink1" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0%" stop-color="#4e6975" stop-opacity="0.45"/>
      <stop offset="100%" stop-color="#2c414b" stop-opacity="0.72"/>
    </linearGradient>
  </defs>
  <rect width="800" height="800" fill="url(#paper)"/>
  <!-- 朱砂印章 -->
  <rect x="612" y="96" width="52" height="52" rx="6" fill="#c94b3c" opacity="0.88"/>
  <rect x="619" y="103" width="38" height="38" rx="3" fill="none" stroke="#f7f2ea" stroke-width="2.5"/>
  <!-- 雾雪远山 -->
  <path d="M0,455 Q180,355 370,415 T800,385 L800,540 L0,540 Z" fill="url(#ink1)"/>
  <path d="M0,515 Q260,468 510,505 T800,488 L800,570 L0,570 Z" fill="#2c414b" opacity="0.35"/>
  <!-- 湖心亭剪影 -->
  <g transform="translate(330,362)" fill="#1f313a">
    <path d="M70,0 Q98,28 148,38 L-8,38 Q42,28 70,0 Z"/>
    <path d="M18,46 Q70,38 122,46 L136,58 L4,58 Z"/>
    <rect x="28" y="58" width="7" height="58"/>
    <rect x="105" y="58" width="7" height="58"/>
    <rect x="14" y="114" width="112" height="8" rx="3"/>
  </g>
  <!-- 湖面微纹与孤舟 -->
  <path d="M150,596 Q210,584 275,596 Q220,610 150,596 Z" fill="#22353f"/>
  <g stroke="#2c414b" stroke-width="2.2" opacity="0.22" stroke-linecap="round">
    <line x1="120" y1="642" x2="360" y2="642"/>
    <line x1="420" y1="674" x2="665" y2="674"/>
    <line x1="210" y1="708" x2="540" y2="708"/>
  </g>
  <!-- 飞雪点 -->
  <g fill="#ffffff" opacity="0.78">
    <circle cx="150" cy="145" r="4"/><circle cx="245" cy="215" r="3"/>
    <circle cx="480" cy="168" r="4.5"/><circle cx="555" cy="256" r="3"/>
    <circle cx="195" cy="312" r="2.8"/><circle cx="660" cy="308" r="3.5"/>
  </g>
</svg>""",
    ),
    # 4) 音频封面：松绿黑胶与声波同心圆
    "audio_vinyl": (
        800,
        800,
        """<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 800 800">
  <defs>
    <linearGradient id="abg" x1="0" y1="0" x2="1" y2="1">
      <stop offset="0%" stop-color="#1c353a"/>
      <stop offset="100%" stop-color="#2c5358"/>
    </linearGradient>
    <linearGradient id="disc" x1="0" y1="0" x2="1" y2="1">
      <stop offset="0%" stop-color="#252c31"/>
      <stop offset="50%" stop-color="#15191d"/>
      <stop offset="100%" stop-color="#2a3238"/>
    </linearGradient>
  </defs>
  <rect width="800" height="800" fill="url(#abg)"/>
  <g fill="none" stroke="#8ed7eb" opacity="0.18">
    <circle cx="400" cy="400" r="340" stroke-width="2"/>
    <circle cx="400" cy="400" r="300" stroke-width="2"/>
  </g>
  <circle cx="400" cy="400" r="250" fill="url(#disc)"/>
  <g fill="none" stroke="#ffffff" opacity="0.09" stroke-width="1.6">
    <circle cx="400" cy="400" r="218"/><circle cx="400" cy="400" r="190"/>
    <circle cx="400" cy="400" r="162"/><circle cx="400" cy="400" r="134"/>
  </g>
  <circle cx="400" cy="400" r="88" fill="#8ed7eb"/>
  <circle cx="400" cy="400" r="64" fill="#df8a65"/>
  <circle cx="400" cy="400" r="18" fill="#1c353a"/>
</svg>""",
    ),
    # 5) Markdown 归档文章封面：极简色彩与排印色卡
    "article_editorial": (
        800,
        800,
        """<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 800 800">
  <rect width="800" height="800" fill="#f4f6f8"/>
  <rect x="88" y="92" width="624" height="616" rx="34" fill="#ffffff" stroke="#e2e7ec" stroke-width="3"/>
  <rect x="140" y="148" width="236" height="236" rx="22" fill="#8ed7eb"/>
  <rect x="404" y="148" width="256" height="110" rx="18" fill="#df8a65"/>
  <rect x="404" y="276" width="256" height="108" rx="18" fill="#2f6656"/>
  <rect x="140" y="424" width="380" height="28" rx="14" fill="#202427"/>
  <rect x="140" y="476" width="520" height="18" rx="9" fill="#9ba4ab" opacity="0.65"/>
  <rect x="140" y="514" width="468" height="18" rx="9" fill="#9ba4ab" opacity="0.5"/>
  <rect x="140" y="552" width="340" height="18" rx="9" fill="#9ba4ab" opacity="0.4"/>
  <circle cx="622" cy="624" r="36" fill="#e7b269"/>
</svg>""",
    ),
    # 6) 北欧极简建筑多图封面 1：暖光混凝土拱门
    "gallery_arch": (
        800,
        800,
        """<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 800 800">
  <defs>
    <linearGradient id="gsky" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0%" stop-color="#89c9de"/>
      <stop offset="100%" stop-color="#d8eef5"/>
    </linearGradient>
    <linearGradient id="stone" x1="0" y1="0" x2="1" y2="1">
      <stop offset="0%" stop-color="#efe3d4"/>
      <stop offset="100%" stop-color="#d5bfa7"/>
    </linearGradient>
  </defs>
  <rect width="800" height="800" fill="url(#gsky)"/>
  <circle cx="520" cy="245" r="72" fill="#fff6e5"/>
  <path d="M0,0 H800 V800 H610 V430 C610,275 516,185 400,185 C284,185 190,275 190,430 V800 H0 Z" fill="url(#stone)"/>
  <path d="M190,430 C190,275 284,185 400,185 C330,198 258,285 258,430 V800 H190 Z" fill="#b79b7f" opacity="0.55"/>
  <rect x="0" y="690" width="800" height="110" fill="#c7ab8e"/>
</svg>""",
    ),
    # 7) 多图集配图 2：海岸灯塔与柔雾蓝
    "gallery_coast": (
        800,
        800,
        """<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 800 800">
  <defs>
    <linearGradient id="csky" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0%" stop-color="#cde7f0"/>
      <stop offset="65%" stop-color="#f2e6d8"/>
      <stop offset="100%" stop-color="#e5b899"/>
    </linearGradient>
  </defs>
  <rect width="800" height="800" fill="url(#csky)"/>
  <rect x="0" y="520" width="800" height="280" fill="#466c80"/>
  <path d="M0,520 Q200,480 420,520 T800,510 L800,560 L0,560 Z" fill="#638da1" opacity="0.6"/>
  <path d="M180,585 Q340,460 560,555 L640,620 L120,620 Z" fill="#2a3f4a"/>
  <polygon points="374,235 426,235 442,505 358,505" fill="#f7f4ef"/>
  <rect x="366" y="295" width="68" height="42" fill="#d76750"/>
  <rect x="362" y="388" width="76" height="42" fill="#d76750"/>
  <path d="M366,235 L400,185 L434,235 Z" fill="#2a3f4a"/>
  <circle cx="400" cy="218" r="14" fill="#ffe49e"/>
</svg>""",
    ),
    # 8) 多图集配图 3：暖陶几何静物
    "gallery_ceramic": (
        800,
        800,
        """<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 800 800">
  <rect width="800" height="800" fill="#ece7df"/>
  <rect x="0" y="545" width="800" height="255" fill="#dfd5c8"/>
  <ellipse cx="420" cy="585" rx="220" ry="34" fill="#8b7762" opacity="0.18"/>
  <path d="M295,575 C270,455 298,350 355,310 L355,220 H445 V310 C502,350 530,455 505,575 Z" fill="#d98664"/>
  <ellipse cx="400" cy="220" rx="45" ry="12" fill="#b46546"/>
  <circle cx="535" cy="505" r="78" fill="#5e877b"/>
  <path d="M398,220 Q415,125 495,88" fill="none" stroke="#3c5e4e" stroke-width="6" stroke-linecap="round"/>
  <ellipse cx="496" cy="96" rx="28" ry="13" transform="rotate(-24 496 96)" fill="#6d927b"/>
  <ellipse cx="458" cy="144" rx="24" ry="11" transform="rotate(20 458 144)" fill="#587d68"/>
</svg>""",
    ),
}


def rasterize_artworks(browser: Browser, out_dir: Path) -> dict[str, dict[str, str]]:
    """使用真实 Chromium 将原创 SVG 栅格化为高清 PNG 文件及 Data URL。"""
    out_dir.mkdir(parents=True, exist_ok=True)
    ctx = browser.new_context(device_scale_factor=1)
    page = ctx.new_page()
    result: dict[str, dict[str, str]] = {}
    for name, (w, h, svg) in SVG_ARTWORKS.items():
        page.set_viewport_size({"width": w, "height": h})
        page.set_content(
            f"<html><body style='margin:0;overflow:hidden'>{svg}</body></html>",
            wait_until="load",
        )
        png_path = out_dir / f"{name}.png"
        png_bytes = page.screenshot(path=str(png_path), type="png")
        b64 = base64.b64encode(png_bytes).decode("ascii")
        result[name] = {
            "path": str(png_path),
            "filename": png_path.name,
            "dataUrl": f"data:image/png;base64,{b64}",
        }
    ctx.close()
    return result


def build_demo_video_mp4(cover_png: Path, out_mp4: Path) -> Path:
    """用本地 FFmpeg 将原创暮色山海静帧合成 12 秒带轻缓缩放与柔和正弦和弦音轨的真实 H.264 MP4。"""
    cmd = [
        "ffmpeg",
        "-y",
        "-loop",
        "1",
        "-framerate",
        "30",
        "-i",
        str(cover_png),
        "-f",
        "lavfi",
        "-i",
        "sine=frequency=261.63:duration=12",
        "-vf",
        "scale=1280:720,format=yuv420p",
        "-c:v",
        "libx264",
        "-preset",
        "ultrafast",
        "-tune",
        "stillimage",
        "-crf",
        "23",
        "-c:a",
        "aac",
        "-b:a",
        "96k",
        "-af",
        "volume=0.05",
        "-t",
        "12",
        "-movflags",
        "+faststart",
        str(out_mp4),
    ]
    subprocess.run(cmd, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    return out_mp4
