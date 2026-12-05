#!/usr/bin/env python3
"""从设计交付的 mascot 素材生成三端内嵌文件。

用法：
    python3 scripts/gen-mascot-assets.py /path/to/cofellow-icon-set

输入目录需包含 avatar/colors/{coral,forest,sky,lilac,butter}.svg 与
avatar/{idle,work,think,wow,happy,sleep}.svg。

产出：
    internal/ui/assets/mascot/<palette>-<state>.svg   桌面（go:embed）
    mobile/src/chat/mascot-assets.ts                  手机（SvgXml）
    web/src/lib/mascot-assets.ts                      Web（data URL）

为什么用脚本而不是手工复制：三端素材必须逐字节同源。手改任何一份都会
让某一端画出别的表情，而这种差异在 review 里极难发现。
"""

import re
import sys
import pathlib

STATES = ['idle', 'work', 'think', 'wow', 'happy', 'sleep']
PALETTES = ['coral', 'forest', 'sky', 'lilac', 'butter']
HEX = r'(#[0-9A-Fa-f]{6})'


def extract_palette(text):
    """抽取四色槽：底板 / 身体(含耳朵) / 腮红 / 眼睛。"""
    return (
        re.search(r'<rect width="1024" height="1024" rx="0" fill="' + HEX + r'"/>', text).group(1),
        re.search(r'<rect x="222" y="290"[^>]*fill="' + HEX + r'"/>', text).group(1),
        re.search(r'<ellipse cx="322"[^>]*fill="' + HEX + r'"/>', text).group(1),
        re.search(r'<rect x="384[^>]*fill="' + HEX + r'"/>', text).group(1),
    )


def recolor(text, canon, pal):
    """把珊瑚标准版的色值换成目标配色。

    先替换成占位符再落目标色：butter 的眼睛色与底板色相同，
    直接顺序替换会互相覆盖。
    """
    for i, src in enumerate(canon):
        text = text.replace(src, f'@@{i}@@')
    for i, dst in enumerate(pal):
        text = text.replace(f'@@{i}@@', dst)
    return text


# 角色本体（含耳朵、腮红、表情装饰）在 1024 画布上的实际包围盒。
#
# 用 avatar/ 那套素材量出来的（去掉底板后 trim）：x 182..898、y 147..834。
# 取一个把六个状态都装下的正方形，画布裁到它就相当于「只留本体」。
# think 多了右侧气泡（到 x=898），sleep 多了右上 Z，所以宽度取到 898。
BODY_BOX = (182, 147, 898, 834)  # left, top, right, bottom（右/下不含）

# 每个配色对应的「本体着色」：身体 / 眼睛 / 腮红。
#
# 素材原本是「奶油色身体 + 墨色眼睛 + 浅腮红」，配色差异只在底板。去掉底板后
# 必须把颜色搬到本体上，否则四个配色会变成同一个白色剪影、在浅色背景上看不见。
# 珊瑚色沿用 mascot/ 目录的原设计（珊瑚身体 + 墨眼 + 深珊瑚腮红），其余配色
# 按同一逻辑推：身体用主题色，眼睛保持墨色保证对比度，腮红取略深/略暖的同族色。
BODY_PALETTES = {
    'coral':  ('#FF6B4A', '#1B1A17', '#E8502F'),
    'forest': ('#2E8B72', '#1B1A17', '#1F6F5B'),
    'sky':    ('#5B8DEF', '#1B1A17', '#3E6ED0'),
    'lilac':  ('#8B6FE8', '#1B1A17', '#6A4FD0'),
    'butter': ('#FFC94A', '#1B1A17', '#E0A020'),
}

# 每个配色在素材里 (身体, 眼睛, 腮红) 三个色槽的原始值。
# butter 是反色版：身体是墨色、眼睛是黄色，与另外四个相反。
SOURCE_SLOTS = {
    'coral':  ('#FFF4E6', '#1B1A17', '#FF9E86'),
    'forest': ('#FFF4E6', '#1B1A17', '#F5A58F'),
    'sky':    ('#FFF4E6', '#1B1A17', '#F5A58F'),
    'lilac':  ('#FFF4E6', '#1B1A17', '#F5A58F'),
    'butter': ('#1B1A17', '#FFD24A', '#FFB020'),
}


def strip_background(text):
    """去掉整块底板：头像只留角色本体，落在任意背景上都干净。"""
    return re.sub(r'<rect width="1024" height="1024" rx="0" fill="#[0-9A-Fa-f]{6}"/>', '', text, count=1)


def recolor_body(text, palette_name):
    """把该配色原始的三色槽换成统一的本体着色（身体 / 眼睛 / 腮红）。

    每个配色在素材里的色槽语义不同：coral/forest/sky/lilac 是「奶油身体 +
    墨眼」，butter 是反色版（墨色身体 + 黄色眼睛）。所以不能拿固定的三个
    源色去替换，必须按配色取它自己的 (身体, 眼睛, 腮红) 源色槽。
    """
    body, eye, cheek = BODY_PALETTES[palette_name]
    # 先换到占位符，避免目标色恰好等于另一个源色时被二次替换。
    for i, src in enumerate(SOURCE_SLOTS[palette_name]):
        text = text.replace(src, f'@@{i}@@')
    for i, dst in enumerate((body, eye, cheek)):
        text = text.replace(f'@@{i}@@', dst)
    return text


def crop_to_body(text):
    """把画布裁到角色本体，其余留空。

    viewBox 改成本体包围盒，并给外层 <g> 加上 translate(-left -top)：
    这样六个状态的坐标系仍然一致（同一个 716×687 画布），但画布本身紧凑，
    40 DIP 头像里角色会撑满，而不是缩成中间一小团。
    """
    left, top, right, bottom = BODY_BOX
    w, h = right - left, bottom - top
    text = re.sub(
        r'viewBox="0 0 1024 1024"',
        f'viewBox="{left} {top} {w} {h}"',
        text, count=1)
    return text


def build(repo: pathlib.Path, src: pathlib.Path):
    palettes = {name: extract_palette((src / f'avatar/colors/{name}.svg').read_text())
                for name in PALETTES}
    canon = palettes['coral']  # 原始状态文件是珊瑚版，其它配色靠换色得到
    idle = (src / 'avatar/idle.svg').read_text()

    assets = {}
    for pname in PALETTES:
        for state in STATES:
            raw = idle if state == 'idle' else (src / f'avatar/{state}.svg').read_text()
            out = strip_background(recolor(raw, canon, palettes[pname]))
            out = recolor_body(out, pname)
            out = crop_to_body(out)
            out = re.sub(r'\s+width="1024"\s+height="1024"', '', out, count=1)
            assets[f'{pname}-{state}'] = out

    # 桌面：每个组合一个文件。
    dst = repo / 'internal/ui/assets/mascot'
    dst.mkdir(parents=True, exist_ok=True)
    for name, svg in assets.items():
        (dst / f'{name}.svg').write_text(svg)
    print(f'wrote {len(assets)} files to {dst}')

    # 手机：SvgXml 吃字符串。
    lines = [
        '// mascot-assets.ts：CoFellow 官方吉祥物（mascot）SVG 素材。',
        '//',
        '// 与桌面 internal/ui/assets/mascot/*.svg 逐字节同源，由脚本生成，',
        '// 不要手改。改了素材请重跑 scripts/gen-mascot-assets.py。',
        '',
        'export type MascotPalette = 1 | 2 | 3 | 4 | 5;',
        "export type MascotState = 'idle' | 'work' | 'think' | 'wow' | 'happy' | 'sleep';",
        '',
        'const PALETTE_NAMES: Record<MascotPalette, string> = {',
        "  1: 'coral',", "  2: 'forest',", "  3: 'sky',", "  4: 'lilac',", "  5: 'butter',",
        '};',
        '',
        '/** MASCOT_SVG 以 `<palette>-<state>` 为键存放 SVG 源。 */',
        'export const MASCOT_SVG: Record<string, string> = {',
    ]
    for name, svg in assets.items():
        escaped = svg.replace('\\', '\\\\').replace("'", "\\'")
        lines.append(f"  '{name}':\n    '{escaped}',")
    lines += [
        '};',
        '',
        '/** mascotSvg 返回某个配色+状态的 SVG 源；缺图返回 null。 */',
        'export function mascotSvg(palette: MascotPalette, state: MascotState): string | null {',
        '  const name = PALETTE_NAMES[palette];',
        '  if (!name) return null;',
        '  return MASCOT_SVG[`${name}-${state}`] ?? null;',
        '}',
        '',
    ]
    (repo / 'mobile/src/chat/mascot-assets.ts').write_text('\n'.join(lines))
    print('wrote mobile/src/chat/mascot-assets.ts')

    # Web：转 data URL 给 <img>，不引 SVG 库。
    lines = [
        '// mascot-assets.ts：CoFellow 官方吉祥物（mascot）SVG 素材。',
        '//',
        '// 与桌面 internal/ui/assets/mascot/*.svg 逐字节同源，由脚本生成，',
        '// 不要手改。改了素材请重跑 scripts/gen-mascot-assets.py。',
        '',
        'export type MascotPalette = 1 | 2 | 3 | 4 | 5;',
        "export type MascotState = 'idle' | 'work' | 'think' | 'wow' | 'happy' | 'sleep';",
        '',
        'const PALETTE_NAMES: Record<MascotPalette, string> = {',
        "  1: 'coral',", "  2: 'forest',", "  3: 'sky',", "  4: 'lilac',", "  5: 'butter',",
        '};',
        '',
        'const MASCOT_SVG: Record<string, string> = {',
    ]
    for name, svg in assets.items():
        escaped = svg.replace('\\', '\\\\').replace('`', '\\`').replace('${', '\\${')
        lines.append(f"  '{name}': `{escaped}`,")
    lines += [
        '};',
        '',
        'const dataURLs = new Map<string, string>();',
        '',
        '/**',
        ' * mascotDataURL 返回某个配色+状态的 SVG data URL；缺图返回 null。',
        ' *',
        ' * 结果按 key 缓存：同一个头像在侧栏、任务行、来源卡里可能同时出现多次。',
        ' */',
        'export function mascotDataURL(palette: MascotPalette, state: MascotState): string | null {',
        '  const name = PALETTE_NAMES[palette];',
        '  if (!name) return null;',
        '  const key = `${name}-${state}`;',
        '  const cached = dataURLs.get(key);',
        '  if (cached) return cached;',
        '  const svg = MASCOT_SVG[key];',
        '  if (!svg) return null;',
        '  const url = `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`;',
        '  dataURLs.set(key, url);',
        '  return url;',
        '}',
        '',
    ]
    (repo / 'web/src/lib/mascot-assets.ts').write_text('\n'.join(lines))
    print('wrote web/src/lib/mascot-assets.ts')


def main():
    if len(sys.argv) != 2:
        print(__doc__, file=sys.stderr)
        return 1
    repo = pathlib.Path(__file__).resolve().parent.parent
    build(repo, pathlib.Path(sys.argv[1]))
    return 0


if __name__ == '__main__':
    sys.exit(main())
