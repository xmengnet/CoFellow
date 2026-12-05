# mygo 上游补丁

这里存放尚未进入上游、CoFellow 需要但**没有应用**的 mygo 补丁。
CoFellow 的 `go.mod` 依赖官方 `github.com/egoist/mygo`，所以这些补丁目前
只是存档；是否启用由使用方式决定（见每个补丁的说明）。

## 0001-ui-span-paint-bounds.patch

**问题**：`ui` 包绘制富文本时偶发崩溃
`panic: index out of range [k] with length n`，栈在 `spanPaint.backgrounds`
（也可能出现在 `color` / `stroke` / `shadow`）。

**根因**：`spanPaint` 把元素当前的 spans 与缓存的 styles 配对使用——`at()`
在 styles 里二分查找，调用方再用结果去索引 spans。段落的 spans 存在 state
的复用缓冲区里（`inlineSpans` 用 `append(sc.inline[:0], ...)`），同一帧里
另一个元素接管这份 state 时会把它写得更短；缓存里仍是旧的、更长的 styles，
下标就落到了 spans 之外。

**触发条件**：带颜色的富文本（代码高亮、链接、文件摘要等任何设置过
`Span.Color` / `Background` 的内容）+ 元素离开/状态接管（删除消息、切换
会话、过渡动画）。无法在 CoFellow 侧规避。

**补丁内容**：

- `paintSpans` 发现缓存 styles 与当前 spans 长度不一致时重算 styles，
  保证两者始终描述同一个列表；
- `at()` 增加 `len(spans)` 上界保护，跨缓冲区复用持有 `spanPaint` 也不会
  返回越界下标；
- 新增 `ui/inline_ghost_span_test.go` 三个回归测试。

**验证**（2026-12-05）：

- 在 v0.11.1 和上游 main `e577a4d7` 上 `git apply --check` 均干净通过；
- 无修复时两条测试失败（`spans=1 styles=2`、`at(2)=1` 越界），
  应用后通过；
- `go test ./ui/` 只剩 5 个在 clean HEAD 上同样失败的存量用例
  （TestScaledTextGrowsWithScale、TestSelectBaseScrollsToHighlight、
  TestTableRowHeight、TestTableRows、TestTransitionMovesElements）。

**本地分支**：`~/VSCode/mygo` 的 `fix/span-paint-bounds`
（基于上游 main `e577a4d7`，提交 `1b26ddc4`）。仅存在于本机，未推送。

**怎么用**（三选一）：

1. **上游 PR**：在 fork 上应用补丁、打 tag，向 `egoist/mygo` 提 PR；
   CoFellow 用 `replace github.com/egoist/mygo => <fork> <tag>` 指过去，
   合入后删掉 replace 回到官方版本。
2. **临时本地构建**：在 `~/VSCode/mygo` 应用补丁，`go.mod` 加回
   `replace github.com/egoist/mygo => /home/user/VSCode/mygo`。
   只适合临时验证——这正是 2026-12-05 去掉的做法，不适合长期使用。
3. **什么都不做**：保持官方 v0.11.1，接受偶发崩溃风险。
