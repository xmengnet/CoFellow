#!/usr/bin/env python3
"""生成 CoFellow 官方插件的几何风格图标。

为什么单独写这个脚本而不是手放 PNG：
- 图标要同时出现在两个仓库（CoFellow 内置插件包 + 市场仓库 packages/），
  用脚本生成才能保证两边逐字节一致，也便于统一调色；
- 插件会被重新生成多次，手绘 PNG 无法追溯。

产物：
  internal/plugin/builtinicons/<name>.png     随二进制分发（go:embed，离线可见）
  dist/plugin-icons/<name>.svg / .png         市场站点上传用的独立素材

每个图标都是 128×128 视觉网格上的扁平几何图形，共用一套调色板，
保证在 40px（列表）与 56px（详情）下仍然可辨识。
"""

from __future__ import annotations

import argparse
import subprocess
import sys
from pathlib import Path

# 品牌底色取自 assets/icon/cofellow-icon.png 的主色系（深靛蓝），
# 前景使用高对比亮色，保证深色主题下仍有足够对比度。
PALETTE = {
    "bg": "#222950",
    "fg": "#E8ECFF",
    "accent": "#7C9CFF",
    "warn": "#FFC66B",
    "good": "#5FD3A6",
    "pink": "#FF9AC1",
}

# 图标定义：每个条目是 (<插件名>, <背景色>, <图形 SVG 片段>)
# 图形统一画在 128×128 视图内，四周留 26px 内边距。
ICONS: list[tuple[str, str, str]] = [
    (
        # cofellow-git：分支拓扑（一条主线 + 一个分叉点）
        "cofellow-git",
        PALETTE["bg"],
        f"""
        <g fill="none" stroke="{PALETTE['fg']}" stroke-width="9" stroke-linecap="round">
          <path d="M44 26 V102"/>
          <path d="M44 70 C44 54 84 62 84 40"/>
        </g>
        <circle cx="44" cy="26" r="11" fill="{PALETTE['accent']}"/>
        <circle cx="44" cy="102" r="11" fill="{PALETTE['fg']}"/>
        <circle cx="84" cy="40" r="11" fill="{PALETTE['good']}"/>
        """,
    ),
    (
        # cofellow-review：放大镜 + 检查勾
        "cofellow-review",
        PALETTE["bg"],
        f"""
        <circle cx="56" cy="56" r="30" fill="none" stroke="{PALETTE['fg']}" stroke-width="9"/>
        <path d="M78 78 L104 104" stroke="{PALETTE['accent']}" stroke-width="11" stroke-linecap="round"/>
        <path d="M44 56 L53 65 L70 46" fill="none" stroke="{PALETTE['good']}"
              stroke-width="8" stroke-linecap="round" stroke-linejoin="round"/>
        """,
    ),
    (
        # cofellow-project-doctor：听诊器式体检（心形 + 折线心跳）
        "cofellow-project-doctor",
        PALETTE["bg"],
        f"""
        <path d="M64 104 L36 76 C22 62 30 38 48 38 C56 38 62 43 64 48
                 C66 43 72 38 80 38 C98 38 106 62 92 76 Z"
              fill="none" stroke="{PALETTE['fg']}" stroke-width="9" stroke-linejoin="round"/>
        <path d="M40 66 H54 L60 54 L70 80 L76 66 H90" fill="none"
              stroke="{PALETTE['good']}" stroke-width="7"
              stroke-linecap="round" stroke-linejoin="round"/>
        """,
    ),
    (
        # cofellow-search：雷达搜索（同心弧 + 指针）
        "cofellow-search",
        PALETTE["bg"],
        f"""
        <g fill="none" stroke="{PALETTE['fg']}" stroke-width="8" stroke-linecap="round">
          <path d="M64 26 A38 38 0 0 1 102 64"/>
          <path d="M64 44 A20 20 0 0 1 84 64"/>
        </g>
        <path d="M64 64 L96 32" stroke="{PALETTE['accent']}" stroke-width="9" stroke-linecap="round"/>
        <circle cx="64" cy="64" r="8" fill="{PALETTE['fg']}"/>
        <circle cx="96" cy="32" r="7" fill="{PALETTE['warn']}"/>
        """,
    ),
    (
        # cofellow-guide：书页 + 指引星
        "cofellow-guide",
        PALETTE["bg"],
        f"""
        <path d="M62 34 C50 26 34 26 26 32 V96 C34 90 50 90 62 98 Z"
              fill="none" stroke="{PALETTE['fg']}" stroke-width="8" stroke-linejoin="round"/>
        <path d="M66 34 C78 26 94 26 102 32 V96 C94 90 78 90 66 98 Z"
              fill="none" stroke="{PALETTE['fg']}" stroke-width="8" stroke-linejoin="round"/>
        <path d="M64 52 L70 66 L84 72 L70 78 L64 92 L58 78 L44 72 L58 66 Z"
              fill="{PALETTE['warn']}"/>
        """,
    ),
    (
        # cofellow-plugin-creator：拼图块 + 加号
        "cofellow-plugin-creator",
        PALETTE["bg"],
        f"""
        <path d="M34 46 H58 A10 10 0 1 1 78 46 H98 V70 A10 10 0 1 0 98 90 V98 H34 Z"
              fill="none" stroke="{PALETTE['fg']}" stroke-width="8" stroke-linejoin="round"/>
        <path d="M52 74 V92 M43 83 H61" stroke="{PALETTE['accent']}"
              stroke-width="7" stroke-linecap="round"/>
        """,
    ),
    (
        # cofellow-skill-creator：星芒 + 笔尖（把工作流固化）
        "cofellow-skill-creator",
        PALETTE["bg"],
        f"""
        <path d="M64 24 L74 54 L104 64 L74 74 L64 104 L54 74 L24 64 L54 54 Z"
              fill="none" stroke="{PALETTE['fg']}" stroke-width="8" stroke-linejoin="round"/>
        <circle cx="64" cy="64" r="10" fill="{PALETTE['pink']}"/>
        """,
    ),
]


def svg_document(bg: str, body: str) -> str:
    """把图形片段包成完整 SVG：圆角底 + 内容。"""
    return f"""<svg xmlns="http://www.w3.org/2000/svg" width="128" height="128" viewBox="0 0 128 128">
  <rect width="128" height="128" rx="28" fill="{bg}"/>
{body.rstrip()}
</svg>
"""


def rasterize(svg_path: Path, png_path: Path, size: int) -> None:
    """SVG → PNG。优先 rsvg-convert，其次 magick，最后 Pillow 的 cairosvg 兜底。"""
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

    for name, bg, body in ICONS:
        svg = svg_document(bg, body)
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
