# 内置界面主题的来源与许可

`pkg/themepalette/themes/*.json` 里的调色板取自下列上游开源项目。CoFellow 只取用其中的**颜色值**
（hex），并按本项目的 `palette` / `roles` 语义重新映射成 `theme.Tokens`；不复制上游的代码、
主题模板或版式文件。

| 内置主题 | 上游项目 | 作者 | 许可证 | 取色位置 |
| --- | --- | --- | --- | --- |
| `catppuccin-latte` / `-mocha` / `-macchiato` / `-frappe` | [catppuccin/palette](https://github.com/catppuccin/palette) | Catppuccin Org | MIT | 26 色/flavor 官方色板 |
| `dracula` | [dracula/dracula-theme](https://github.com/dracula/dracula-theme) | Zeno Rocha 与贡献者 | MIT | README「Color Palette (OSS) → Dracula」 |
| `dracula-alucard` | 同上 | 同上 | MIT | README「Color Palette (OSS) → Alucard」 |
| `nord` | [nordtheme/nord](https://github.com/nordtheme/nord) | Arctic Ice Studio / Sven Greb | MIT | `src/nord.scss` 的 `$nord0`–`$nord15` |
| `gruvbox-dark` / `gruvbox-light` | [morhetz/gruvbox](https://github.com/morhetz/gruvbox) | Pavel Pertsev | MIT（见下方说明） | `colors/gruvbox.vim` 的 `s:gb` 色表 |
| `one-dark` | [atom/one-dark-syntax](https://github.com/atom/one-dark-syntax) | GitHub / Atom 团队 | MIT | `styles/colors.less`（HSL 换算为 hex） |
| `one-light` | [atom/one-light-syntax](https://github.com/atom/one-light-syntax) | GitHub / Atom 团队 | MIT | `styles/colors.less`（HSL 换算为 hex） |

## 说明

- 主题名称与原始配色版权归上述作者所有；颜色值按各自许可证使用，保留本声明即可。
- **Gruvbox**：上游仓库未放 `LICENSE` 文件，但 `README.md` 的 License 章节与 `package.json`
  均声明 MIT。此处按其声明注明来源；若上游后续补上 LICENSE 文件，以该文件为准。
- **适配改动属于 CoFellow**：为保证界面对比度，部分主题在 JSON 的 `tokens` 里微调了
  `BorderSecondary`、`TextLightSolid` 等具体槽位（例如 One Light 的边框用 `rgba()` 半透明
  描边），这些不是上游原色。
- 未内置 [Tokyo Night](https://github.com/folke/tokyonight.nvim)：它是 Apache-2.0，
  若将来引入需同时带上它的 NOTICE 声明。
- 新增主题时，请在上表补充一行（主题 id、上游仓库、作者、许可证、取色位置）。
