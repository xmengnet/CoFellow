#!/usr/bin/env python3
"""生成 CoFellow 官方插件的品牌图标。

为什么单独写这个脚本而不是手放 PNG：
- 图标要同时出现在两个仓库（CoFellow 内置插件包 + 市场仓库 packages/），
  用脚本生成才能保证两边逐字节一致，也便于统一调色；
- 插件会被重新生成多次，手绘 PNG 无法追溯。

产物：
  internal/plugin/builtinicons/<name>.png     随二进制分发（go:embed，离线可见）
  dist/plugin-icons/<name>.svg / .png         市场站点上传用的独立素材

视觉口径（2026-12-10 重做）：
- 每条目一套**浅色双色渐变底**（periwinkle / mint / peach / lilac…），
  对齐原版 ZCode 商店的亮色 squircle，而不是过去统一的深靛蓝；
- 图形用 8px 圆头描边 + 高饱和主色，保证 20px（侧栏）与 48px（商店列表）
  都还能认出是什么；
- 顶部一层很淡的高光弧，让卡片有「贴纸」质感但不引入滤镜
  （librsvg 对 feDropShadow/feInnerShadow 支持不完整，纯渐变最稳）。

刻意不用 SVG filter：rsvg-convert 与 magick 两条栅格化路径都只保证渐变与
裁剪一致，滤镜在其中一个后端会静默丢失，导致两端图标不一致。
"""

from __future__ import annotations

import argparse
import subprocess
import sys
from pathlib import Path

# 每个图标的主题：底色渐变两端、图标主色主/副、以及可选的强调色。
# 底色一律取同色系相近的两个明度，避免跨色渐变在深色主题下显脏。
PALETTES = {
    "periwinkle": ("#E8EDFF", "#D3DDFF", "#2F4BD6", "#7C9CFF", "#FFC66B"),
    "mint": ("#E4F7EF", "#CFEDE0", "#0E9F6E", "#5FD3A6", "#2F4BD6"),
    "peach": ("#FFF0E4", "#FFDFC7", "#C2410C", "#FF9A62", "#2F4BD6"),
    "lilac": ("#F1E9FF", "#E1D3FF", "#6D28D9", "#A98BFF", "#FF7AB6"),
    "sky": ("#E4F2FF", "#CCE4FF", "#0369A1", "#56A8F5", "#FFC66B"),
}

# 图标定义：(<插件名>, <调色板名>, <128×128 视图内的图形 SVG 片段>)
ICONS: list[tuple[str, str, str]] = [
    (
        # cofellow-git：主干 + 一个分叉，节点用三色区分「已合入 / 进行中」
        "cofellow-git",
        "periwinkle",
        """
        <path d="M44 30 V98" stroke="{main}" stroke-width="9" stroke-linecap="round" fill="none"/>
        <path d="M44 74 C44 58 84 64 84 44" stroke="{main}" stroke-width="9"
              stroke-linecap="round" fill="none"/>
        <circle cx="44" cy="30" r="12" fill="{accent}"/>
        <circle cx="44" cy="98" r="12" fill="{main}"/>
        <circle cx="84" cy="44" r="12" fill="{sub}"/>
        """,
    ),
    (
        # cofellow-review：放大镜 + 勾，勾用绿色表示「通过」
        "cofellow-review",
        "sky",
        """
        <circle cx="56" cy="56" r="30" stroke="{main}" stroke-width="9" fill="none"/>
        <path d="M78 78 L104 104" stroke="{sub}" stroke-width="11" stroke-linecap="round"/>
        <path d="M43 56 L52 65 L70 45" stroke="{good}" stroke-width="8"
              stroke-linecap="round" stroke-linejoin="round" fill="none"/>
        """,
    ),
    (
        # cofellow-project-doctor：心形 + 心跳折线
        "cofellow-project-doctor",
        "mint",
        """
        <path d="M64 104 L36 76 C22 62 30 38 48 38 C56 38 62 43 64 48
                 C66 43 72 38 80 38 C98 38 106 62 92 76 Z"
              stroke="{main}" stroke-width="9" stroke-linejoin="round" fill="none"/>
        <path d="M39 66 H53 L60 53 L70 80 L77 66 H91" stroke="{good}" stroke-width="7"
              stroke-linecap="round" stroke-linejoin="round" fill="none"/>
        """,
    ),
    (
        # cofellow-search：地球经纬 + 指针（联网检索，不是一个放大镜，避免和 review 撞）
        "cofellow-search",
        "sky",
        """
        <circle cx="64" cy="64" r="34" stroke="{main}" stroke-width="8" fill="none"/>
        <ellipse cx="64" cy="64" rx="15" ry="34" stroke="{main}" stroke-width="7" fill="none"/>
        <path d="M30 64 H98" stroke="{main}" stroke-width="7" stroke-linecap="round"/>
        <path d="M84 30 L104 12" stroke="{sub}" stroke-width="8" stroke-linecap="round"/>
        <circle cx="104" cy="12" r="8" fill="{accent}"/>
        """,
    ),
    (
        # cofellow-guide：摊开的书 + 索引星
        "cofellow-guide",
        "peach",
        """
        <path d="M62 34 C50 26 34 26 26 32 V96 C34 90 50 90 62 98"
              stroke="{main}" stroke-width="8" stroke-linejoin="round" fill="none"/>
        <path d="M66 34 C78 26 94 26 102 32 V96 C94 90 78 90 66 98"
              stroke="{main}" stroke-width="8" stroke-linejoin="round" fill="none"/>
        <path d="M64 50 L70 64 L84 70 L70 76 L64 90 L58 76 L44 70 L58 64 Z" fill="{sub}"/>
        """,
    ),
    (
        # cofellow-plugin-creator：拼图块 + 加号
        "cofellow-plugin-creator",
        "lilac",
        """
        <path d="M34 46 H58 A10 10 0 1 1 78 46 H98 V70 A10 10 0 1 0 98 90 V98 H34 Z"
              stroke="{main}" stroke-width="8" stroke-linejoin="round" fill="none"/>
        <path d="M52 72 V92 M42 82 H62" stroke="{sub}" stroke-width="8" stroke-linecap="round"/>
        """,
    ),
    (
        # cofellow-skill-creator：星芒 + 中心亮点（把工作流固化成一个可复用单元）
        "cofellow-skill-creator",
        "lilac",
        """
        <path d="M64 24 L74 54 L104 64 L74 74 L64 104 L54 74 L24 64 L54 54 Z"
              stroke="{main}" stroke-width="8" stroke-linejoin="round" fill="none"/>
        <circle cx="64" cy="64" r="11" fill="{sub}"/>
        <path d="M104 24 L110 30" stroke="{sub}" stroke-width="6" stroke-linecap="round"/>
        <path d="M24 104 L18 110" stroke="{sub}" stroke-width="6" stroke-linecap="round"/>
        """,
    ),
]


def svg_document(bg_top: str, bg_bottom: str, body: str) -> str:
    """把图形片段包成完整 SVG：浅色渐变 squircle + 顶部高光 + 内容。"""
    return f"""<svg xmlns="http://www.w3.org/2000/svg" width="128" height="128" viewBox="0 0 128 128">
  <defs>
    <linearGradient id="bg" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0" stop-color="{bg_top}"/>
      <stop offset="1" stop-color="{bg_bottom}"/>
    </linearGradient>
    <linearGradient id="gloss" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0" stop-color="#FFFFFF" stop-opacity="0.85"/>
      <stop offset="1" stop-color="#FFFFFF" stop-opacity="0"/>
    </linearGradient>
  </defs>
  <rect width="128" height="128" rx="30" fill="url(#bg)"/>
  <rect x="6" y="6" width="116" height="58" rx="24" fill="url(#gloss)" opacity="0.55"/>
{body.rstrip()}
</svg>
"""


def rasterize(svg_path: Path, png_path: Path, size: int) -> None:
    """SVG → PNG。优先 rsvg-convert，其次 magick（两者都不支持 filter 之外的差异，
    这里只用渐变与裁剪，保证两条路径像素一致）。"""
    if subprocess.run(["sh", "-c", "command -v rsvg-convert"], capture_output=True).returncode == 0:
        subprocess.run(
            ["rsvg-convert", "-w", str(size), "-h", str(size), "-o", str(png_path), str(svg_path)],
            check=True,
        )
        return
    if subprocess.run(["sh", "-c", "command -v magick"], capture_output=True).returncode == 0:
        subprocess.run(["magick", "-background", "none", "-density", "384",
                        str(svg_path), "-resize", f"{size}x{size}", str(png_path)], check=True)
        return
    raise SystemExit("需要 rsvg-convert 或 magick 来把 SVG 转成 PNG")


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--repo", default=".", help="CoFellow 仓库根目录")
    parser.add_argument("--out", default="dist/plugin-icons", help="独立素材输出目录")
    parser.add_argument("--size", type=int, default=256, help="PNG 边长")
    args = parser.parse_args()

    repo = Path(args.repo).resolve()
    out = (repo / args.out).resolve()
    out.mkdir(parents=True, exist_ok=True)

    for name, palette_name, template in ICONS:
        bg_top, bg_bottom, main, sub, accent = PALETTES[palette_name]
        body = (
            template.replace("{main}", main)
            .replace("{sub}", sub)
            .replace("{accent}", accent)
            # 勾/心跳这类「正确/健康」的语义色固定用绿色，不跟主题走，
            # 否则 mint 主题下会与主色糊成一片。
            .replace("{good}", "#10B981")
        )
        svg = svg_document(bg_top, bg_bottom, body)
        svg_path = out / f"{name}.svg"
        svg_path.write_text(svg, encoding="utf-8")

        # 市场仓库与内置包都吃 PNG：先出到独立目录，再由调用方复制。
        png_out = out / f"{name}.png"
        rasterize(svg_path, png_out, args.size)

        # 内置图标随二进制分发（internal/plugin/builtinicons，go:embed）。
        # 刻意不放进插件包：往包里加文件会改变 zip 的 SHA256 却不动版本号，
        # 已安装用户既拿不到「有更新」，又会与目录里登记的哈希不一致。
        embedded = repo / "internal/plugin/builtinicons"
        embedded.mkdir(parents=True, exist_ok=True)
        (embedded / f"{name}.png").write_bytes(png_out.read_bytes())
        print(f"  {name}: builtinicons/{name}.png")
        print(f"  {name}: {args.out}/{name}.png")
    return 0


if __name__ == "__main__":
    sys.exit(main())
