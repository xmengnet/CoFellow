# UI 组件统一规范（components 包去旧调色板）

> 状态：**Phase 1 + Phase 2 均已落地**（Phase 1 于 2026-11-19，Phase 2 于同日第三轮；2026-12-09 复核）。
> `internal/ui/components` 的旧调色板已删除（`theme.go`、`sidebar.go`、`tool_card.go`、`reasoning.go`），
> 开关/勾选改走 `choice.Switch` / `choice.Checkbox`，滚动区改走 `layout.ScrollArea`；
> 图标按钮统一到 `internal/ui/icon_button.go`。明细见 §3。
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

## 3. Phase 2（已完成，2026-11-19 第三轮）

已完成：
1. `settingsToggle` / `settingsCheckbox`（`settings_view.go`）→ `choice.Switch` / `choice.Checkbox`。
   保留原有回调式调用契约（内部先记原值、`Changed` 后按取反语义回调），4 个调用点零改动。
2. 自造空态 → `display.Empty`：`renderPluginStoreEmpty`、`renderUsageEmptyState`。
   （`renderSidePaneEmptyState` 是「打开一个视面」的入口选择器，不是空态，保留自绘。）
3. `settingsDivider` 颜色 `BorderSecondary` → `FillSecondary`：深色下前者与底色几乎同色，
   分隔线等于没画；现在与 `settingsCardDivider` 一致，全应用只有一种线、一种可见度。
4. 图标按钮的加载态：`display.Icon(..., IconProps{Spin: true})`。静止的 `LoaderCircle`
   看起来像卡住，用户会误判界面无响应（见 §6）。
5. **图标按钮统一**（新文件 `icon_button.go`）：`iconButton` / `iconButtonLook` /
   `iconButtonWithIcon`，三档尺寸（20/24/28）+ 统一的静止/悬停/按下/激活/危险五态。
   覆盖消息操作行、工具卡行内动作、顶栏三个 Toggle、侧栏标签关闭、插件提示关闭。
6. **错误卡**（`errorCard`）对齐 Lobe Alert 的 Soft 语义：语义底色 + `ErrorBorder` +
   `ErrorText`。保留自绘（Alert 不支持「点详情就地展开」，而错误详情常是整段堆栈）。
7. **滚动区 → `layout.ScrollArea`**：设置导航、项目、归档、侧板六个视图、
   子代理卡与侧栏、插件详情共 10 处。终端与拖拽分割条保留 `ui.Scroll`。
8. **圆角 token 化**：`Radius(8)` → `tk.BorderRadius`（32 处）、`Radius(6)` →
   `tk.BorderRadiusSM`（46 处）。更小的 1/2/3/4/5 与刻意的胶囊值保留。

## 3.1 为什么不换成 `action.ActionIcon` / `ActionIconGroup`

这两个组件的 `Title` 同时充当无障碍名与 tooltip。本项目的测试契约要求 Label 保持英文
（`Copy response` / `Edit user message` / `Branch to new chat`，见 `message_actions_test.go`、
`conversation_enhancements_test.go`），tooltip 却是中文 —— 两者必须是两个独立字符串。
所以保留 `ButtonBase + overlay.Tooltip` 结构，只把**外观**收敛到 `icon_button.go` 一处：
效果上与 Lobe 的 Borderless ActionIcon 等价（默认透明、悬停出浅填充、图标随状态提亮），
同时不牺牲无障碍名与测试契约。

## 3.2 仍未替换（收益低或库不支持）

1. 手绘复制按钮 → `action.CopyButton`：其反馈时长是 2s，现有是 1.2s；且同样受
   `Title` 兼作 tooltip 的限制。当前视觉已与其它图标按钮一致。
2. `ui.ContextMenuBase` 手绘菜单行 → `overlay.DropdownMenu`：带 `HasPopup` 二级子菜单的
   「移到分组」**不能换**，`DropdownMenu` 不支持子菜单。
3. 手绘 `ui.Box().Height(1)` → `layout.Divider`：两者上色完全相同（都是 `BorderSecondary`），
   更换只是形式统一；带 `Margin` 的那几处 `Divider` 不支持，保持自绘。
4. 卡片表面统一套 `layout.Block`：涉及布局改动，收益低于已完成的 token 化。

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
| 草稿态（问候语）输入框宽度固定 672 | `renderDraftCenter` 写死 `min(contentWidth, 672)`，与会话态分叉 | 两态同宽，都用 `contentWidth`；顺带消除发送首条消息时 672→满宽的跳变 |
| 上下文容量面板「都是同一个颜色」 | 分段条与圆点行都把每段画成 `tk.Text`，只靠透明度递减区分，视觉上就是同一条灰 | 新增 `contextSourceColor`，复用 `usageChartColors` 色序（Blue/Cyan/Purple/Red/Geekblue/Green）；条形与圆点同序取色，一一对应 |
| 请求 UA 是 Go 默认值 | 只有插件图标下载设了 UA；模型请求与模型列表拉取都没设，`net/http` 发 `Go-http-client/1.1` | 新增 `config.UserAgent()` = `CoFellow/<版本>`，OpenAI / Anthropic / 远程模型列表三处请求统一设置 |
| 模型编辑弹窗「非常丑」 | 自己手写 `DialogBase`：只有背景/描边/圆角，**没有投影**，与其它弹窗不是同一套皮肤 | 改用 `appModal` 统一外壳（单层表面 + 双层柔和投影） |
| 模型弹窗的「上下文窗口/最大输出」改了不生效 | 输入写进局部变量 `width`/`output`，`CommitModelDialog` 读的是 `d.Context`/`d.Output` | 改用 `field.InputNumber` 绑定浮点镜像；`NumbersEdited` 置位后才写回 int，避免覆盖程序化写入 |

## 7. 测试稳定性修复（2026-11-19）

`TestTerminalWheelScrollsBack` 偶发 10s 超时，实测**基线代码同样 1/10 失败**（与本轮
UI 改动无关）。现象：屏幕上只有 shell 提示符、没有任何回显 —— 说明输入在 zsh 初始化
期间被吞掉了。

根因：用例在 `tt.Frame()` 后立刻 `tt.Type(...)`。只看提示符不够可靠——提示符出现时
`start` 阶段的配置脚本可能还在跑，此时写入 PTY 的字节照样会丢。

修法：先跑一条探针命令 `echo __READY__` 做握手，看到回显再执行正式命令。
判断用 `strings.Contains(s, "__READY__")` 而不是 `"__READY__\n"`：
`PlainText()` 末尾是否带换行取决于光标位置，依赖换行会让握手在输出刚落地的那一帧误判失败
（这个错误写法一度把失败率推到 12/12）。

验证：修复后连跑 12 次 `-run TestTerminal`，0 失败（基线 1/10）。
