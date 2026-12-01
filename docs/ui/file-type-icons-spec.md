# 文件类型图标（Material Icon Theme 子集）

会话流里的工具卡（查阅 / 编辑 / 新建）、侧栏变更列表、以及文件/差异 Tab 顶栏，
都用**原色**的彩色文件类型图标。素材来自 Material Icon Theme（MIT），选图语义
照搬原版 ZCode。本文记录来源、版本、许可与判定规则，改表前先读。

## 素材与许可

| 项 | 值 |
| --- | --- |
| 上游 | [material-extensions/vscode-material-icon-theme](https://github.com/material-extensions/vscode-material-icon-theme) |
| 许可 | MIT，`Copyright (c) 2025 Material Extensions`；全文见 `LICENSES/MaterialIconTheme-MIT.txt` |
| 取图路径 | 原版 ZCode `packages/desktop/src/renderer/public/material-icons`（原样 vendored，共 1146 个；本仓库只保留 102 个） |
| 落盘位置 | `internal/ui/assets/material-icons/*.svg`，经 `go:embed` 内嵌 |
| 体积 | 102 个 SVG 共 65 KB（未压缩）；实测桌面端二进制 +76 KB |

原版 ZCode 已在 `THIRD-PARTY-NOTICES.md` 登记同一套素材；CoFellow 从该目录
**按需取子集**，不是新增第三方依赖。

## 为什么不再是 lucide + 主题色

上一版把扩展名粗分成 12 类，套 lucide 线条图标再按主题染色。问题在于：

1. 同类的 Go / TS / Rust 长得一模一样，还都染成同一个颜色；
2. 原版是「每个文件类型一个品牌色图标」，一眼可辨类型（Go 青色、React 蓝、
   Docker 蓝、YAML 红……）；
3. 线条图标在 14~16px 下细节丢失，比原版的实心色块更糊。

现在图标使用自身颜色渲染（mygo `ui.Image` + `*ui.SVG`，**不**走按文字色染色的
`ui.Icon`），与原版 `<img>` 的观感一致。

## 选图规则（`internal/ui/file_icon.go`）

完全照搬原版 `packages/ui/src/lib/fileDisplayHelpers.ts` 的 `resolveIconName`，
按顺序：

1. **完整文件名命中别名**：`.gitignore`、`makefile`、`dockerfile`、`jest.config`…
2. **去扩展名的 stem 命中别名**：`Dockerfile.dev`、`vitest.config.ts`。
3. **多段 stem 逐段回退**：`tsconfig.base.json` → `tsconfig.base` → `tsconfig`；
   `.env.local` → `.env`。原版就是为这类多段配置文件补的这条规则。
4. **扩展名别名**：`tsx`→`react_ts`、`sh`→`console`、`xlsx`→`table`、`docx`→`word`、
   `jpg`→`image` 等；素材名与扩展名不一致的都收敛在这里。
5. **扩展名直通**：原版对没配别名的扩展名直接把扩展名当图标名（`c.svg`、`zip.svg`
   等恰好存在）。CoFellow 同样直通，但会在取图标时校验素材是否存在。
6. **兜底 `document`**：无扩展名，或素材没内嵌。

与「浏览器 onError 两级兜底」的差别：素材全部内嵌且在启动时一次性解析，
所以缺失在 `fileIconNameFor` 里就地收敛到 `document`，界面上不会出现破图/空白。

## 渲染与尺寸

```go
renderFileTypeIcon(c, path, fileIconSizeCard) // 工具卡：16px（原版 size={16}）
renderFileTypeIcon(c, path, fileIconSizeTab)  // 变更列表 / 侧栏 Tab / 标签页顶栏：14px
```

- `fileIconSizeNotice`（24px）只用于侧栏居中提示页（图片过大/读不出来），
  那里没有原版对照物，取的是通用图标尺寸。
- **不要**自己发明尺寸：16 / 14 是原版 `FileDisplayIcon` 的取值。
- 图标是 `ui.Image(...).Size(n, n)`，固定大小、不随文字缩放，`Shrink(0)` 保证
  在窄行里不被压缩。周围 gap 6px，与原版 `gap-1.5` 相同。

### 已定结论（2026-12-01，不要再改）

- **侧栏变更列表维持 14px**：与侧栏 Tab、原版 `TreemappingPane` 的 `size={14}` 一致。
  16px 只属于对话流里的工具卡（原版 `ToolCallBlocks/renderers.tsx`）。
- **文件预览顶栏保留「语言药丸 + N 行」**：这是本项目此前多次迭代留下的信息位，
  用户没有要求对齐原版面包屑；动它属于产品决策，保持现状。图标本身仍是 14px。
- **验收用离屏渲染即可**：`ui.Render` / `ui.NewTester` 跑真实 `app.View`（2x、深浅两版
  + 102 个图标全表）已获用户认可；不要求真机窗口截图——用户机器上 `/opt/cofellow`
  有常驻实例正在跑任务，不能为截图重启。

## 缓存策略

`material_icons.go` 用 `sync.Once` 在首次使用时把嵌入的 102 个 SVG **全部**
`ui.ParseSVG` 一遍存进 `map[string]*ui.SVG`，之后只读。

- mygo 的注释明确要求「SVG 只解析一次，不要在 view 里 Parse」；每帧解析既慢
  又制造垃圾。
- 素材总量只有几十 KB，启动时全解最省心，也避免并发首用时的锁竞争。
- 缺图/解析失败时 `materialIcon` 返回 `document`，调用方拿到 `nil` 才跳过绘制
  （此时 `document` 本身也缺，属于打包错误）。

## 加新图标

1. 把 `xxx.svg` 从原版 material-icons 目录拷进 `internal/ui/assets/material-icons/`；
2. 需要别名时改 `fileIconNameAliases` / `extensionIconAliases`（**先看原版是否有**）；
3. `go test ./internal/ui/ -run TestFileIcon` —— 单测会校验两张别名表的每个
   value 都能在嵌入素材里解析，防止半成品映射。
