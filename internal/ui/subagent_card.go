package ui

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/core/subagent"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/locales"
)

// 本文件承载「子智能体在消息流里怎么展示」（parity spec §10.4）。
//
// 改造前：Agent 工具落到 conversation.go 的通用工具卡兜底分支——标题是工具名
// `Agent`，展开后是一段 `=== Subagent [id] Report ===` 等宽文本。用户看不到
// 派出去的任务是什么、子代理跑到第几步、在用什么工具；运行期间只有一张静止的卡。
//
// 改造后：Agent 工具走专属卡（renderCustomToolCard 的一个分支）：
//   - 摘要行：图标 + 任务描述 + 类型/状态徽标 + 步数 + 最近工具；
//   - 展开后：任务提示词摘要 + 最近活动 + 最终报告；
//   - 运行中由 Manager 的事件镜像驱动，状态与步数原地刷新。
//
// 状态归属：子代理进度是「UI 侧派生状态」，唯一写入口是 ApplySubagentEvent
// （由 cmd/app 把 Manager 的 observer 转成它），按 ParentCallID 挂到派生该实例的
// 那张工具卡上；找不到时按 AgentID 兜底挂到最新一张 Agent 卡，避免后台启动
// （父轮工具已结算成 Success）时进度丢失。

// SubagentProgress 是一张子代理卡上除工具结果以外的运行时信息。
// 由事件镜像填充，不进入会话历史（重启后从工具输出还原报告即可）。
//
// 类型定义在 internal/chat/model（原生客户端共用），这里只是别名，见 message_parts.go。

// subagentCardOwner 记录「某个 agent ID 属于哪条 UI 消息的哪张工具卡」，
// 让后续事件不必每次按 ParentCallID 搜索。
type subagentCardOwner struct {
	MsgID      int
	ToolCallID string
}

// ApplySubagentEvent 由宿主把 subagent.Manager 的事件转交进来。
//
// 线程模型：事件来自子代理执行协程，必须切回 UI 线程——这里统一走 dispatchUI。
// 只改 UI 派生状态（ToolDisplayItem.Subagent），不改会话历史。
func (app *ChatApp) ApplySubagentEvent(ev subagent.SubagentEvent) {
	app.dispatchUI(func() {
		app.mu.Lock()
		defer app.mu.Unlock()
		app.applySubagentEventLocked(ev)
	})
}

// ResetSubagentProgress 清空派生状态（切换会话/新建任务时调用）。
// 子代理实例属于 Runtime 而非某个会话，跨会话残留会让 UI 显示不存在的进度。
func (app *ChatApp) ResetSubagentProgress() {
	app.mu.Lock()
	defer app.mu.Unlock()
	app.SubagentOwners = nil
}

// findSubagentCard 按事件定位目标工具卡（调用方需持有 app.mu）。
//
// 查找顺序：
//  1. 缓存里的 owner（同一实例的后续事件走这条，O(1)）；
//  2. 事件带 ParentCallID → 直接找那张卡（首次 Started 事件走这条）；
//  3. 兜底：最新的、名字是 Agent 的卡。
//
// 第 3 步覆盖「后台启动」场景：父轮的 Agent 调用已结算成 Success，
// 子代理仍在跑，此时事件若带不上 ParentCallID 也不会丢。
func (app *ChatApp) findSubagentCard(ev subagent.SubagentEvent) (*ChatMessageItem, *ToolDisplayItem) {
	if owner, ok := app.SubagentOwners[ev.AgentID]; ok {
		for _, msg := range app.Messages {
			if msg.ID != owner.MsgID {
				continue
			}
			if item := findToolItem(msg, owner.ToolCallID); item != nil {
				return msg, item
			}
		}
	}
	if ev.ParentCallID != "" {
		for _, msg := range app.Messages {
			if item := findToolItem(msg, ev.ParentCallID); item != nil {
				return msg, item
			}
		}
	}
	for i := len(app.Messages) - 1; i >= 0; i-- {
		msg := app.Messages[i]
		for j := len(msg.Tools) - 1; j >= 0; j-- {
			item := msg.Tools[j]
			if item == nil {
				continue
			}
			if strings.EqualFold(item.ToolName, "Agent") {
				return msg, item
			}
		}
	}
	return nil, nil
}

// applySubagentEventLocked 把一条事件写入对应工具卡的 Subagent 进度。
// 调用方必须持有 app.mu。
func (app *ChatApp) applySubagentEventLocked(ev subagent.SubagentEvent) {
	msg, item := app.findSubagentCard(ev)
	if item == nil {
		// 没有对应的 Agent 卡：事件可能来自 CLI 直接调用 Manager，
		// 或来自已被清空的旧会话。丢弃即可，不影响功能。
		return
	}
	if app.SubagentOwners == nil {
		app.SubagentOwners = make(map[string]subagentCardOwner)
	}
	app.SubagentOwners[ev.AgentID] = subagentCardOwner{MsgID: msg.ID, ToolCallID: item.ToolCallID}

	if item.Subagent == nil {
		item.Subagent = &SubagentProgress{AgentID: ev.AgentID}
	}
	progress := item.Subagent
	if ev.Description != "" {
		progress.Description = ev.Description
	}
	if ev.Subagent != "" {
		progress.Type = string(ev.Subagent)
	}
	if ev.MaxSteps > 0 {
		progress.MaxSteps = ev.MaxSteps
	}
	switch ev.Kind {
	case subagent.EventStarted:
		progress.Status = string(subagent.StatusRunning)
	case subagent.EventToolStart:
		progress.Status = string(subagent.StatusRunning)
		if ev.Step > 0 {
			progress.Step = ev.Step
		}
		progress.RecentTool = summarizeToolCall(ev.Tool, ev.Input)
	case subagent.EventToolEnd:
		if ev.Step > 0 {
			progress.Step = ev.Step
		}
		if ev.Tool != "" {
			progress.RecentTool = summarizeToolCall(ev.Tool, ev.Input)
		}
	case subagent.EventText:
		// 只保留最近几段：卡上不展示全文，隔离上下文的原则同样适用于 UI。
		appendSubagentActivity(progress, ev.Text)
	case subagent.EventSteered:
		// 运行中追问是「用户插话」，与模型输出视觉上要能区分。
		progress.Status = string(subagent.StatusRunning)
		if ev.Text != "" {
			appendSubagentActivity(progress, locales.SubagentCardUserSteerActivity(ev.Text))
		}
	case subagent.EventFinished:
		progress.Status = string(ev.Status)
		progress.RecentTool = ""
		// 结束摘要：让卡片第二行给出「完成/失败」的落地说明，而不只是状态徽标。
		// 失败原因优先；成功则取最终报告首行（完整报告在侧栏）。
		if ev.Status != subagent.StatusCompleted && ev.Err != "" {
			progress.Summary = subagentSummaryLine(ev.Err)
		} else if summary := subagentSummaryLine(subagentReport(ev.Output)); summary != "" {
			progress.Summary = summary
		}
	}

	// 同步更新侧栏中已打开的该子智能体 Tab，使侧栏能够实时看到流式正文、步数与工具输出
	for _, tab := range app.SidePaneTabs {
		if tab == nil || tab.Kind != SidePaneTabSubagent {
			continue
		}
		data, ok := tab.Data.(*SubagentTabData)
		if !ok || data == nil {
			continue
		}
		isMatch := data.AgentID == ev.AgentID ||
			tab.ID == sidePaneSubagentTabID(ev.AgentID) ||
			(item != nil && (data.AgentID == item.ToolCallID || tab.ID == sidePaneSubagentTabID(item.ToolCallID)))
		if !isMatch {
			continue
		}

		data.Status, _ = subagentPresentation(item, progress)
		data.Steps = progress.Step
		if progress.RecentTool != "" {
			data.RecentTools = []string{progress.RecentTool}
		}
		if len(progress.Activity) > 0 {
			data.RecentText = strings.Join(progress.Activity, "")
		}
		if ev.Description != "" {
			data.Description = ev.Description
			tab.Title = ev.Description
		}
		if ev.Kind == subagent.EventFinished {
			// 终态一到就把运行态收口：打开页签时卡片进度可能还没吃到 Finished
			// （事件闭包排在点击之后），而水合已把末尾轮标成运行中——若只等
			// 子会话的 turn.finished，这一次会被漏掉，页签会永久停在「工作中」。
			// 事件顺序保证 Finished 一定在终态落盘之后（见 Manager.runInstance），
			// 所以这里收口即为最终事实。
			data.Streaming = false
			if active := activeSubagentAssist(data); active != nil {
				active.Done = true
				// 运行中为了实时计时清掉了 TurnDurationMs，收口时冻结成已工作工时，
				// 否则标题会继续按 TurnStartedAt 往上涨。
				if !active.TurnStartedAt.IsZero() {
					active.TurnDurationMs = time.Since(active.TurnStartedAt)
				}
			}
			if ev.Output != "" {
				data.Report = subagentReport(ev.Output)
			} else if item != nil && item.Output != "" {
				data.Report = subagentReport(item.Output)
			}
			if data.Report == "" && len(progress.Activity) > 0 {
				data.Report = strings.Join(progress.Activity, "")
			}
		}
	}
}

// appendSubagentActivity 追加一段活动文本，只保留最近几段：
// 卡上不展示全文，隔离上下文的原则同样适用于 UI。
func appendSubagentActivity(progress *SubagentProgress, text string) {
	progress.Activity = append(progress.Activity, text)
	const maxActivity = 40
	if len(progress.Activity) > maxActivity {
		progress.Activity = progress.Activity[len(progress.Activity)-maxActivity:]
	}
}

// summarizeToolCall 生成「最近工具」行：`read internal/ui/chat.go` 这种形态。
// 入参是原始 JSON，解析失败时退化为工具名本身，绝不把整段 JSON 显示出来。
func summarizeToolCall(name, rawInput string) string {
	if name == "" {
		return ""
	}
	switch strings.ToLower(name) {
	case "bash":
		if cmd := parseBashCommand(rawInput); cmd != "" {
			return "bash " + truncateInline(cmd, 60)
		}
	case "read", "write", "edit":
		if p := parseJSONField(rawInput, "file_path"); p != "" {
			return name + " " + truncateInline(p, 60)
		}
	case "grep", "glob":
		if p := parseJSONField(rawInput, "pattern"); p != "" {
			return name + " " + truncateInline(p, 40)
		}
	}
	return name
}

// parseJSONField 读取 JSON 对象里的一个字符串字段；解析失败返回空串。
func parseJSONField(raw, key string) string {
	if raw == "" {
		return ""
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		return ""
	}
	if v, ok := obj[key].(string); ok {
		return v
	}
	return ""
}

// truncateInline 把长文本压成单行短摘要：换行折叠、超长截断。
func truncateInline(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(s), " ")
	if maxRunes <= 0 {
		return s
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes]) + "…"
}

// renderSubagentCard 渲染 Agent 工具卡（子代理）。
// 返回 false 表示这张卡不是子代理调用，交回通用渲染。
//
// 对齐原版：父对话里只有「一行摘要 + 可选的第二行（最近工具/完成摘要）」，
// 不可展开；点击整张卡在侧栏打开完整的只读子会话。
func (app *ChatApp) renderSubagentCard(c *ui.Context, tk *theme.Tokens, tool *ToolDisplayItem) bool {
	toolType, description := parseAgentInput(tool.Input)
	progress := tool.Subagent

	// 子代理名优先取事件里的 description（与工具入参同源，但历史回填时
	// 入参可能缺失）。
	if progress != nil && progress.Description != "" {
		description = progress.Description
	}
	if progress != nil && progress.Type != "" {
		toolType = progress.Type
	}

	title := description
	if title == "" {
		title = locales.SubagentCardFallbackTitle()
	}

	status, tone := subagentPresentation(tool, progress)

	icon := lucide.Bot()
	// 运行中的子代理用转动的 loader 表达进度：静止圆圈与「已完成」的机器人
	// 图标在截图里都像「停住了」，用户无法判断它是否真的在跑。
	spinning := false
	if status == "Running" {
		icon = lucide.LoaderCircle()
		spinning = true
	}
	// 摘要区两行：第一行是身份（图标/任务名/徽标/步数），第二行是运行中的最近工具。
	//
	// 为什么不用单行：窄列（右侧面板展开时会话列只剩 ~450px）里，任务名与最近工具
	// 是同一行里两个都要宽度的项，谁让位谁就被压成「…」——实测无论把收缩权重给谁，
	// 总有信息被挤没。分成两行后二者不再竞争列宽，窄列下也都能读到。
	// 列必须 Stretch：MyGo 的 Column 默认交叉轴居中，第二行会被拉到卡片正中，
	// 与标题的左阅读轴脱节（实测偏离 276px）。Stretch 后子元素从左侧起排。
	summary := ui.ButtonBase(c).Column().FillWidth().Gap(2).Padding(4, 6).
		AlignItems(ui.Stretch).Cursor(ui.CursorPointer).Label(locales.SubagentCardOpenInSidePane(title))

	summary.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			display.Icon(c, icon, display.IconProps{Size: display.IconSmall, Spin: spinning}).TextColor(tk.TextTertiary)
			// 任务名是唯一可压缩项：窄列时先截断标题，保住徽标与步数的完整可读性。
			display.Text(c, title, display.TextProps{FontSize: FontBody, Strong: true, Rows: 1}).
				Grow(1).Basis(0).MinWidth(0)

			// 徽标 + 步数整组不参与压缩：字号小、内容短，被压只会变得不可读。
			ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(6).Children(func() {
				if label := subagentTypeLabel(toolType); label != "" {
					display.Tag(c, label, display.TagProps{Size: theme.Small, Color: display.TagGray})
				}
				display.Tag(c, status, display.TagProps{Size: theme.Small, Color: tone})

				// 步数只在运行中出现：完成后步数没有解释价值，
				// 留着会让「成功」的卡看起来像还没结束。
				if status == "Running" && progress != nil && progress.Step > 0 {
					display.Text(c, subagentStepText(progress), display.TextProps{
						Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
					})
				}
			})

			// 对齐原版规范：整行作为入口，在侧栏全屏查看完整子智能体时间线与报告
			display.Icon(c, lucide.PanelRightOpen(), display.IconProps{Size: 12}).Shrink(0).TextColor(tk.Primary)
		})

		// 第二行：运行中显示最近工具；结束后显示完成摘要（成功首行 / 失败原因）。
		// 两者都单行、等宽，与标题同列但不同行，不再与其争宽度。
		if progress != nil {
			switch {
			case status == "Running" && progress.RecentTool != "":
				display.Text(c, progress.RecentTool, display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption, Rows: 1, Code: true,
				})
			case status != "Running" && progress.Summary != "":
				display.Text(c, progress.Summary, display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
				})
			}
		}
	})

	if summary.Clicked() {
		app.OpenSubagentTab(tool)
	}

	return true
}

// subagentPresentation 状态文案与配色。
// 与通用工具卡的口径保持一致，避免同一个动作在两张卡上出现不同措辞。
func subagentPresentation(tool *ToolDisplayItem, progress *SubagentProgress) (string, display.TagColor) {
	status := ""
	if progress != nil {
		status = progress.Status
	}
	switch status {
	case string(subagent.StatusRunning):
		return "Running", display.TagProcessing
	case string(subagent.StatusCompleted):
		return "Success", display.TagSuccess
	case string(subagent.StatusFailed):
		return "Failed", display.TagError
	case string(subagent.StatusKilled):
		return "Stopped", display.TagWarning
	case string(subagent.StatusPending):
		return "Pending", display.TagWarning
	}

	// 没有运行时状态（历史回填、或事件未送达）：回落到工具自身状态。
	switch tool.State {
	case types.ToolStateRunning:
		return "Running", display.TagProcessing
	case types.ToolStateCompleted:
		return "Success", display.TagSuccess
	case types.ToolStateError:
		return "Failed", display.TagError
	default:
		return "Pending", display.TagWarning
	}
}

// subagentTypeLabel 把内部类型名映射成卡片上的短标签。
func subagentTypeLabel(t string) string {
	switch subagent.SubagentType(t) {
	case subagent.TypeExplore:
		return locales.SubagentCardTypeExplore()
	case subagent.TypeCodeSearch:
		return locales.SubagentCardTypeCodeSearch()
	case subagent.TypeGeneralPurpose:
		return locales.SubagentCardTypeGeneral()
	default:
		return ""
	}
}

// subagentStepText 步数文案。上限未知时只显示已跑步数。
//
// 超过阈值后不再显示分母：MaxSteps 现在是「提醒阈值」而不是硬上限，
// 继续显示「47/40 步」会让用户以为卡在了一个并不存在的限制上。
func subagentStepText(progress *SubagentProgress) string {
	if progress == nil || progress.Step <= 0 {
		return ""
	}
	if progress.MaxSteps > 0 && progress.Step <= progress.MaxSteps {
		return locales.SubagentCardStepOfTotal(progress.Step, progress.MaxSteps)
	}
	return locales.SubagentCardStepCount(progress.Step)
}

// parseAgentInput 从 Agent 工具入参解析类型与描述；解析失败返回空值。
func parseAgentInput(rawInput string) (toolType, description string) {
	if rawInput == "" {
		return "", ""
	}
	var obj struct {
		Description  string `json:"description"`
		SubagentType string `json:"subagent_type"`
	}
	if err := json.Unmarshal([]byte(rawInput), &obj); err != nil {
		return "", ""
	}
	return obj.SubagentType, strings.TrimSpace(obj.Description)
}

// subagentReport 从工具输出里取出报告正文。
//
// AgentTool 的输出格式有三种（前两种是当前格式，第三种仅存在于历史数据）：
//   - 同步：`[Subagent hand-back] agent …\n<说明行>\n  缩进正文`
//   - 后台：`Subagent [agent_x] (type) launched in background.\n...`
//   - 旧同步：`=== Subagent [agent_x] Report ===\n<正文>`
//
// 后台那几行不是报告，展开时不该当成正文显示（正文此时还没产生）。
func subagentReport(output string) string {
	out := strings.TrimSpace(output)
	if out == "" {
		return ""
	}
	if strings.HasPrefix(out, "[Subagent hand-back]") {
		lines := strings.Split(out, "\n")
		// 头部固定两行：来源声明 + 「下面是报告」说明；其余是缩进正文。
		if len(lines) <= 2 {
			return ""
		}
		var body []string
		for _, line := range lines[2:] {
			body = append(body, strings.TrimPrefix(line, "  "))
		}
		return strings.TrimSpace(strings.Join(body, "\n"))
	}
	if strings.HasPrefix(out, "=== Subagent") {
		if idx := strings.Index(out, "===\n"); idx >= 0 {
			return strings.TrimSpace(out[idx+len("===\n"):])
		}
	}
	if strings.Contains(out, "launched in background") {
		return ""
	}
	// 其它格式（错误回执等）按原样展示：宁可多显示，也不要吞掉模型给的内容。
	return out
}

// subagentSummaryLine 把报告/错误正文压成卡片第二行的一行摘要：
// 取首个非空行，去掉列表符号，超长按 rune 截断加省略号。
func subagentSummaryLine(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	line := text
	for _, candidate := range strings.Split(text, "\n") {
		if trimmed := strings.TrimSpace(candidate); trimmed != "" {
			line = strings.TrimLeft(trimmed, "#-*• ")
			break
		}
	}
	const maxRunes = 120
	if runes := []rune(line); len(runes) > maxRunes {
		line = string(runes[:maxRunes]) + "…"
	}
	return strings.TrimSpace(line)
}
