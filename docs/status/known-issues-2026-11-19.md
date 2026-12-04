# zcode-go 已知缺陷记录（2026-11-19 复查发现）

> 记录人：Agent 编排对齐会话。本文件只记录**发现与证据**，不代改他人正在编辑的文件。
> 若对应文件正由其它会话处理，请由其自行修复；修复后把条目移入「已修复」。

## 1. 数据竞态：`ChatApp.IsStreaming` 无锁读写

- **位置**：`internal/ui/chat.go`
  - 写：`submitContent` 的执行协程 defer 内 `app.IsStreaming = false`（约 1349 行）
  - 读：`View()` 中 `app.ListState.FollowEnd = app.IsStreaming`（约 469 行）
- **症状**：`go test ./internal/ui/ -race` 报 DATA RACE，影响
  `TestChatApp_HeadlessUIRenderAndSend`、`TestChatApp_NewTaskAndSessionPersistence`、
  `TestQueuedPromptAutoSendsAfterTurn`。
- **证据**：HEAD 原文同样存在这两处（`git show HEAD:...chat.go` 第 428 / 1303 行），
  不是本会话改动引入。
- **建议方向**：`View()` 在帧首取一次带锁快照（同一把 `app.mu`），
  或把 `IsStreaming` 收进一个原子字段；注意 `View` 已在 UI 线程、`Dispatcher` 回调也在 UI 线程，
  竞争来自「协程里的 defer 直接读写字段而未经过 Dispatcher 统一时序」。

## 2. 数据竞态：插件预览回填与渲染 —— 已修复（2026-12-04）

- **症状**：`CGO_ENABLED=1 go test -race ./internal/ui/` 报
  `TestPluginDetailRendersMetadata` DATA RACE，读方是详情页渲染
  （`PreviewLoading/PreviewError`），写方是后台预览回填。
- **根因**：预览结果以多个平铺字段分区更新，后台协程与渲染线程没有同步。
  生产环境 `Dispatcher = win.Update` 让两者天然串行，但
  `NewChatApp(..., nil)` 的兜底 dispatcher 是就地执行，后台协程直接写渲染态。
- **第一轮（commit `40d9ed4`）**：预览四件套收进 `previewMu`，渲染侧改为
  `pluginPreviewSnapshot()` 持读锁读取。
- **残留（本次补完）**：串台判断仍用普通字段 `SelectedPluginID`——后台协程读、
  主线程在 `OpenPluginDetail` 写，`-race` 仍可复现
  （`plugin_store.go:330` 读 / `:294` 写）。改为原子 `previewToken`：
  打开详情与发起预览都递增，后台结果只在 token 未变时回填；该字段随之删除。
- **回归**：`plugin_preview_race_test.go` 增加 token 失效断言；
  `go test -race ./internal/ui/ -run 'TestPlugin|TestStartPluginPreview' -count=2` 通过。

## 3. 数据竞态：自动化 runner 测试 —— 已修复（2026-11-21）

- **根因**：`internal/automation/store.go` 的 `Get/List` 把活 `*Automation` 交给读方，
  `scheduler.executeTask` 在任务协程里原地改字段（`LastRun/Status/RunCount/...`），
  与测试轮询（`automation_runner_test.go` 的 `waitAutomationDone`）并发读同一对象。
  Store 的互斥只保护 map 访问、不保护值对象。
- **症状**：`go test ./internal/agent/ -race -run TestRuntime_AutomationRunnerExecutes` 稳定失败。
- **修复**：快照语义（`automation.Clone`）——`Get/List` 返回独立副本，`Add/Update`
  存入副本，Store 内部对象只被整体替换、不被原地改写；写方在自己的副本上
  推进状态后经 `Update` 提交。
- **回归**：`internal/automation/snapshot_test.go`（快照隔离四断言）+
  `go test -race -count=5 ./internal/agent/ -run TestRuntime_AutomationRunnerExecutes` 全绿
  （2026-11-21 验证）。

## 4. 用户反馈的 UI 问题（2026-11-19 已全部修复）

> 三条均已修复并有回归测试，细节见下方各小节；原先「待确认」的描述已改写为根因与修复记录。

## 5. 第二轮反馈（2026-11-19 晚）

### 4.1 模型标签一律显示 ID —— 已修复

第一次修复用了「展示名 · 供应商名」，用户指出**同一供应商内部也可能有同名模型**，
任何「名字 + 来源」的组合都可能再撞名。最终规则：胶囊与模型列表主标签**一律用 model.ID**
（`internal/ui/model_label.go` 的 `modelLabel`），`DisplayName` 只在列表里作为辅助说明列在后面。
ID 是真正发给供应商的字段，用户看到它即可确认实际在用哪个模型。

验收：`internal/ui/model_label_test.go`（含「同一供应商两个模型显示名相同但 ID 不同」用例）。

### 4.2 推理强度改成宽滑杆 —— 已修复

按 `docs/ui-reference/13-composer-model-switch.md` §4.5 的原版语义实现，新增
`internal/ui/effort_slider.go`：

- 宽轨道（24px，铺满可用宽度）+ 轨道上档位圆点 + 白色滑块；
- 分级配色：低档偏灰、中档青、高档绿；**最高档为绿→蓝渐变**；
- 切换档位时滑块位置走 `ui.Animate` 过渡（160ms ease-out），不是瞬移。

实现要点（踩过的坑）：
- `ui.StepSlider` 是主题单色填充，做不出分级配色与渐变，因此改为自绘 `Draw`；
- **不能在 `HandleInput` 回调里调用 `element.LayoutBounds()`**：Element 只在构建帧内有效，
  回调触发时句柄已过期，mygo 会直接 panic；
- `InputEvent.X/Y` 已经是**相对元素盒**的坐标，换算档位时只需宽度；
  宽度从 `Draw` 回调拿到的 `r.W` 缓存下来供点击使用。

验收：`internal/ui/effort_slider_test.go` 六项（宽度/分级填充/分级配色/渐变/点击换算/动画）。

### 4.3 气泡内联编辑框过大 —— 已修复

截图实测（805×266 窗口片段）：单行文本「你是谁，你可以做什么」，编辑框却是 **716×146**。

根因：`TextArea.Lines(1, 8)` 只声明「行数范围」，外层不给高度时它会跟着父列撑满可用空间。
修复：`conversation.go` 的编辑框加 `MaxHeight(editTextareaMaxHeight = 160)`，
在 1..8 行之间自适应，超过则在框内滚动。

### 4.4 编辑框按钮改为发送箭头 + 叉号 —— 已修复

`取消` 与 `保存并重新生成` 两个文字按钮改为图标按钮：
- 取消：叉号（`lucide.X`），语义与底部输入框的停止/清除区分明确；
- 保存：与底部输入框一致的圆形发送箭头（`lucide.ArrowUp`），语义即「发送这条消息并重新生成」。

### 4.5 编辑框内不能带附件 —— 已修复（仅显示已有附件）

编辑态下原来不渲染原消息的附件，进入编辑后图片「消失」。
现在编辑态也调用 `renderUserMessageAttachments`，原消息的图片/文件继续可见。

**仍需产品决策**：编辑态**新增**附件（点击 + 添加图片）尚未实现——
需要定义「编辑时追加附件」是替换原附件还是合并，以及草稿态附件如何并入编辑会话。

### 4.6 「保存并重新生成」点击不生效 —— 部分修复，根因未完全确认

已确认并修复的一处语义缺陷：`commitMessageEdit` 在**文本未变化**时直接退出编辑态并
`return`，什么也不做，用户会以为按钮坏了。现在改为无条件重新提交
（原版语义同样是「按气泡里的内容重跑这一轮」）。

**未复现的部分**：无头环境走真实键入 + 真实点击的链路（`inline_edit_click_test.go`）
一切正常，未能复现真实窗口下的「完全不响应」。仍需在真实桌面环境验证；
若仍复现，下一步应采集点击时刻的命中目标（是否有元素遮挡按钮）与 `StatusMessage`。

### 3.1 模型列表显示 ID、对话区显示名字，名字重复无法区分 —— 已修复

- **实测前提**：内置预设里确有重名——`zai/glm-4.6` 与 `zhipu/glm-4.6` 的 `DisplayName()`
  都是 `"glm-4.6"`，胶囊上文字完全相同。
- **修复**：新增 `internal/ui/model_label.go`
  - 展示名在目录内唯一 → 原样使用（不引入噪声）；
  - 撞名 → `展示名 · 供应商名`；
  - 供应商名也撞名（自建中转常见）→ 再追加模型 ID；
  - 只统计启用中的模型，避免被禁用模型逼着加后缀。
  - 胶囊（`applySelectionToState`）与模型列表行（`renderModelListBody`）共用同一函数，
    两处口径不再分叉。
- **验收**：`internal/ui/model_label_test.go`（唯一性/撞名/供应商撞名/禁用模型），
  另有一条护栏测试确认「内置预设仍存在重名」，防止该逻辑在目录变更后变成空转。

### 3.2 草稿态标题未居中 —— 已修复

- 截图实测（窗口 919px）：输入卡左右 32/899（中心 466），问候语文字块 48..401（中心 230），
  明显偏左。
- **根因**：外层 Column 只把固定宽度 `cardWidth` 的块居中，块内 `Text` 默认铺满后左对齐，
  缺的是文本行自身的居中。
- **修复**：`empty_state.go` 的 `renderDraftCenter` 给文本列加 `AlignItems(ui.Center)`，
  并给两个 `display.Text` 显式 `TextAlign(ui.Center)`（保证超长文案换行后每行仍居中）。
- **验收**：`internal/ui/draft_center_test.go` 用真实渲染帧测量问候语包围盒中心，
  断言与输入卡中心对齐；已验证「回退修复后立即失败」（偏左 168px）。

### 3.3 终端全屏切换后输出底色不一致 —— 已修复

- 症状：非全屏执行命令 → 切全屏 → 再执行命令；两批输出存在明显底色差（两块不同色）。
- **根因（已证实）**：`internal/terminal/session.go` 的 `fitLine` 在 Resize 后给历史行补宽时写
  `out[i] = Cell{Ch: ' '}`，Style 是零值 → `DefaultFg=false, DefaultBg=false, Bg=0`。
  渲染层 `terminalColors` 据此判定「有显式背景」，于是画成 ANSI 0 号黑底 `#1B1D23`
  （`terminal_view.go:706` 的 `ansiPalette[0]`），而正常格子是默认底色 `#14161B`
  （`defaultTerminalBg`）。两块色差即由补宽格子造成。
- 触发条件：切全屏 → 列数变大 → 历史行被 `fitLine` 补宽 → 补出的格子带黑底。
- **修复**：`fitLine` 补宽改用 `defaultCell()`（`DefaultFg: true, DefaultBg: true`），
  与 `styleOf` 对 `vt10x.DefaultBG` 的处理保持一致，使「补出来的格子」与
  「vt 自己产出的空格子」渲染完全相同。
- **验收**：`internal/terminal/resize_style_test.go`（补宽样式、变窄裁剪、
  以及 resize 后合成窗口不含非默认背景的补宽格子）。
