# UI 组件统一规范（components 包去旧调色板）

> 状态：Phase 1 已落地（2026-11-19）；Phase 2 待做。
> 背景：`apps/zcode-go` 的 GUI 同时存在两套设计系统——Lobe token + `display/action/layout` 控件，
> 与 `internal/ui/components` 里手写的 GitHub 深色常量 + 手绘胶囊/开关/emoji。切到浅色主题后
> 前者跟随主题、后者仍是深色孤岛，用户反馈「UI 有点割裂」。

## 1. 唯一事实来源

| 维度 | 唯一来源 | 禁止 |
| --- | --- | --- |
| 颜色 | `theme.TokensOf(c)` | 裸 `ui.RGB(...)` / `ui.RGBA(...)` 字面量 |
| 字号 | `internal/ui/typography` 的语义角色（Caption/Small/Body/Input/Title/Page/Hero） | 裸数字 FontSize |
| 图标 | `lucide` + `display.Icon` | emoji 当图标、`ui.Text` 画勾叉 |
| 圆角 | `tk.BorderRadius` / `BorderRadiusSM` / `BorderRadiusLG` | 手写 6/8/10/12/13/14 混用 |
| 状态徽标 | `display.Tag`（`TagSuccess/TagWarning/TagError/TagInfo/TagProcessing/TagGray`） | 自绘半透明胶囊背景 |
| 分隔线 | `layout.Divider(c, layout.DividerProps{})` | `ui.Box(c).Height(1).Background(...)` |
| 按钮 | `action.Button` / `action.ActionIcon` / `action.CopyButton` | `ui.Button` / `ui.PrimaryButton` / 手绘 `ButtonBase` |
| 开关、勾选 | `choice.Switch` / `choice.Checkbox` | 自绘轨道 + 圆钮 |
| 空态 | `display.Empty` | 各页自己拼 icon + 文案 |

例外（经确认可保留）：拟真终端黑底（`terminal_view.go` 的固定 RGB 终端调色板）、
浮层阴影用的 `ui.RGBA(0,0,0,α)`、通过 `color.Mix` 从 token 派生的图表色（`usage_palette.go`）。
终端黑底是产品选择，但终端**行内正文颜色**也应改成一组集中的终端调色板常量，而不是散落字面量。

## 2. Phase 1（已完成）

`internal/ui/components` 清理完毕，包内已无硬编码颜色、无 emoji、无旧调色板符号：

- `badge.go` → `display.Tag`（Size Small，语义色映射 Success/Warning/Error/Info/Blue/Gray）
- `diff.go` → `tk.FillTertiary/BorderSecondary` 表面，`SuccessFillTertiary/SuccessText` 与
  `ErrorFillTertiary/ErrorText` 作增删配色，`InfoText` 作 hunk 行
- `plan.go` → token 表面 + `lucide.ClipboardList` + `action.Button`
- `question.go` → token 表面 + `lucide.MessageCircleQuestion` + `action.Button`；
  文案改中文（"确认问题"/"需要你确认"/"提交答案"），与界面其余部分一致
- `artifact.go` → token 表面 + `lucide.FileText/FileDiff` + `action.CopyButton`；
  Markdown 主题改由调用方传入（`nil` 时用 MyGo 默认主题）
- `automation.go` → 状态色改 `display.TagColor`，状态胶囊复用 `display.Tag`，
  三条分隔线换 `layout.Divider`
- 删除死代码：`theme.go`（旧调色板 + `MarkdownDarkTheme`）、`sidebar.go`、`tool_card.go`、
  `reasoning.go` —— 这四个文件包外零引用
- `chat.go` 两处最小 seam：`NewChatApp` 不再预置 `MdOptions.Theme`（留空即跟随 `c.Theme()`）；
  产物查看器传 `app.markdownOptions(c).Theme`，与会话正文同源

## 3. Phase 2（已部分完成，2026-11-19 第二轮）

已完成：
1. `settingsToggle` / `settingsCheckbox`（`settings_view.go`）→ `choice.Switch` / `choice.Checkbox`。
   保留原有回调式调用契约（内部先记原值、`Changed` 后按取反语义回调），4 个调用点零改动。
2. 自造空态 → `display.Empty`：`renderPluginStoreEmpty`、`renderUsageEmptyState`。
   （`renderSidePaneEmptyState` 是「打开一个视面」的入口选择器，不是空态，保留自绘。）
3. `settingsDivider` 颜色 `BorderSecondary` → `FillSecondary`：深色下前者与底色几乎同色，
   分隔线等于没画；现在与 `settingsCardDivider` 一致，全应用只有一种线、一种可见度。
4. 图标按钮的加载态：`display.Icon(..., IconProps{Spin: true})`。静止的 `LoaderCircle`
   看起来像卡住，用户会误判界面无响应（见 §6）。

待做：
1. 手绘图标按钮 → `action.ActionIcon`：`conversation.go` 消息操作行、`shell_view.go` 顶栏、
   `plugin_store_view.go` 行内动作。`Title` 兼作 tooltip 与无障碍名。
2. 手绘复制按钮 → `action.CopyButton`（注意其反馈时长是 2s，现有是 1.2s）。
3. 错误/警告块 → `feedback.Alert`。
4. 消息操作三按钮 → `action.ActionIconGroup`（返回 Key 分发）。
5. `ui.ContextMenuBase` 手绘菜单行 → `overlay.DropdownMenu`。**注意**：带 `HasPopup`
   二级子菜单的「移到分组」不能换，`DropdownMenu` 不支持子菜单。
6. `ui.Scroll` → `layout.ScrollArea`（终端、拖拽区除外）。
7. 卡片表面 token 化（`Radius(tk.BorderRadius*)`），最后才考虑统一套 `layout.Block`。

注：手绘 `ui.Box().Height(1)` 与 `layout.Divider` 上色完全相同（都是 `BorderSecondary`），
更换只是形式统一，收益低于上述各项，可最后再做；带 `Margin` 的那几处 `Divider` 不支持，保持自绘。

## 4. 不做替换（库能力不足，自研是对的）

聊天时间线 / MessageRow / Composer / 工具卡摘要；Side Pane tab 条（`nav.Tabs` 无关闭/新增）；
Markdown 渲染器（必须用 MyGo 的 `ui/markdown` 才能注入代码主题与换行）；弹窗外壳
（`feedback.Modal` 会带回双层描边）；终端渲染。

## 5. 验收方式

- `go build ./...`、`go vet ./internal/ui/...`、`go test ./internal/ui/...` 全绿；
- 组件级视觉自检：用 `ui.NewTesterWith(view, w, h, ui.TesterOptions{Dark: bool})` 亮暗各渲染
  一张 PNG，确认浅色下不再出现深色孤岛（Phase 1 已用此法核对 `components` 全部组件）；
- 动画类修复不能只靠肉眼：同一区域取两帧（中间 `tt.Advance(250ms)`）统计像素差，
  静止图标 diff 必为 0，旋转图标必然有差异（§6 的 Spin 修复即以此验证）；
- 涉及快照的改动要重出基准：`settings_snapshot_test.go`、`message_actions_snapshot_test.go`、
  `conversation_tools_snapshot_test.go` 等。

## 6. 2026-11-19 用户报障修复记录

| 症状 | 根因 | 修法 |
| --- | --- | --- |
| 「正在思考并执行任务…」前的圆圈不转 | `display.Icon` 未传 `Spin`，Lobe 画的是静止图形 | `turnHeader` / `toolCard` / `reasoningCard` / `subagentCard` 在未完成态传 `Spin: true` |
| 发送按钮「有内容时黑底黑箭头看不清」 | 底色用 `tk.Primary`（浅色主题下近黑），箭头继承 `tk.Text`（同样近黑） | 强调底必须配 `tk.PrimaryForeground`；禁用态 `FillSecondary` + `TextQuaternary`；悬停 `PrimaryHover` |
| 上下文容量「都显示消息」 | `ContextBreakdown` 只存在 `ChatApp` 内存，切会话被重算成「全部归入消息」 | 类型移到 `core/types`，随 `Session.LastBreakdown` 落盘；`breakdownForSession` 统一取值优先级 |
| 全屏时输入框不变宽 | 宽度函数在 1284~1728 之间锁死 864/896，上限 1152 让更大屏也不动；且 `column` 已扣右栏却又减 384 | 改为「可用列宽 × 0.88，上限 1280」；纯函数 `conversationContentWidthOf` 单点修改 |
| 设置左栏菜单字体偏小 | 导航项 `FontBody`(13)，分组标题 `FontCaption`(11) | 导航项 `FontTitle`(15)、行高 28→32；分组标题 `FontSmall`(12) |
| 供应商头部标签被截成「已..」 | 右侧「已就绪」标签/开关/删除按钮参与压缩 | 右侧控件组整体 `Shrink(0)` |
