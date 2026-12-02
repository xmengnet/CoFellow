package ui

import (
	"fmt"
	"strings"
	"time"

	"zcode-go/internal/core/types"
	"zcode-go/internal/memory/store"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// 本文件负责助手消息的「按 parts 渲染 + 过程折叠」。
//
// 原版语义（docs/ui-reference/03-conversation.md §5、§7「折叠状态」）：
// 一轮对话里的思考、工具、中途旁白都是**过程**，完成后折叠成一行
// 「已工作 N 秒」；只有最后一段 assistant 正文常驻展开。
//
// Go 版改造前一律平铺，所以多步轮次会变成「一屏工具卡 + 一堆文字挤在最下面」。
// 这里按 message_parts.go 记录的真实顺序渲染：
//
//	idx := 最后一个 text part
//	idx 之前  → 折叠区（收起时不构建任何元素）
//	idx 本身  → 常驻正文
//	idx 之后  → 跟随行（按不变式只可能是工具/思考）
//
// 不变式（spec §3.3）：folded 收起时**不得**调用 renderMarkdown——
// 含公式的段落未命中缓存时布局成本约 34 µs/条，一屏十几条会累积成几百 µs/帧。

// foldDurationLabel 生成折叠标题的工时文案。
func foldDurationLabel(d time.Duration) string {
	return types.FormatDuration(d)
}

// workingDurationLabel 生成流式进行中（工作中 X 秒）的工时文案。
func workingDurationLabel(d time.Duration) string {
	return types.FormatDuration(d)
}

// renderWorkingStatusRow 渲染流式运行中挂在末尾的实时状态行（工作中 X 秒）。
// 对齐 Web 端 WorkingStatusRow 与图三/图四规范。
func (app *ChatApp) renderWorkingStatusRow(c *ui.Context, m *ChatMessageItem) {
	label := fmt.Sprintf("工作中 %s", workingDurationLabel(m.turnElapsed()))

	ui.Row(c).AlignItems(ui.Center).Gap(6).Padding(4, 0, 4, 0).Children(func() {
		display.Icon(c, lucide.LoaderCircle(), display.IconProps{
			Size: display.IconSmall,
			Spin: true,
		})
		display.Text(c, label, display.TextProps{
			Type:     display.TextSecondary,
			FontSize: FontSmall,
		})
	})
}

// assistantFoldState 决定折叠区的标题与展开态。
type assistantFoldState struct {
	Label string
	Open  bool
}

// resolveAssistantFold 按轮次状态决定折叠标题与是否展开。
//
// 只有运行中强制展开：用户需要看见 Agent 正在做什么，收起会让界面看起来卡住。
// 停止/失败不再强制展开——异常事实已经由「已停止 / 本轮失败」标题保留，
// 过程是否展开交给用户（m.FoldOpen）；否则一轮长任务停掉后会永远占满一屏。
//
// 运行态只看该消息自身的 Done，绝不看全局 IsStreaming：
// 后者在「本轮流式中」对**所有**历史消息都为真，会把早已完成的历史轮次
// 全部标成「工作中」，并强制展开它们的折叠区。
func resolveAssistantFold(m *ChatMessageItem) assistantFoldState {
	switch {
	case !m.Done:
		return assistantFoldState{Label: "工作中 " + workingDurationLabel(m.turnElapsed()), Open: true}
	case m.Failed && m.Stopped:
		// 用户主动停止与执行失败必须分开：前者是用户自己按的停止键，
		// 折叠区写「本轮失败」会让用户以为是程序出错。
		return assistantFoldState{Label: "已停止", Open: m.FoldOpen}
	case m.Failed:
		return assistantFoldState{Label: "本轮失败", Open: m.FoldOpen}
	default:
		dur := m.turnElapsed()
		durText := foldDurationLabel(dur)
		if dur == 0 && m.Metrics != nil && m.Metrics.DurationText != "" {
			durText = m.Metrics.DurationText
		}
		return assistantFoldState{Label: "已工作 " + durText, Open: m.FoldOpen}
	}
}

// turnElapsed 返回本轮工时快照；未记录时返回 0。
func (m *ChatMessageItem) turnElapsed() time.Duration {
	if m.TurnDurationMs > 0 {
		return m.TurnDurationMs
	}
	if !m.TurnStartedAt.IsZero() {
		return time.Since(m.TurnStartedAt)
	}
	return 0
}

// renderAssistantParts 渲染一条 assistant 消息的正文区。
//
// 它取代了原先写死的三段（推理卡 → 全部工具卡 → 全部正文），
// 让顺序与折叠都按 Parts 走。没有 Parts 的消息（手工构造或极旧数据）
// 退回旧的三段平铺，保证兼容。
//
// 是否「正在进行」只看 m.Done，不看全局 IsStreaming：
// 后者对历史消息也为真，会把早已完成的轮次全部标成工作中并强制展开。
func (app *ChatApp) renderAssistantParts(c *ui.Context, m *ChatMessageItem) {
	live := !m.Done
	if len(m.Parts) == 0 {
		// 失败/停止轮可能一个 part 都没有（模型首个请求就失败，落盘只有退出原因）。
		// 这类消息至少保留折叠标题，否则后续轮次一开始它就彻底消失了。
		empty := strings.TrimSpace(m.Text) == "" && strings.TrimSpace(m.Reasoning) == "" && len(m.Tools) == 0
		if empty && (m.Failed || m.Stopped) {
			app.renderFoldedSection(c, m, resolveAssistantFold(m), nil)
			return
		}
		app.renderLegacySegments(c, m, live)
		// 回车后到首字之间 Parts 还是空的：这时也必须给出「工作中 X 秒」。
		// 否则整条消息不渲染任何东西，界面看起来像请求没发出去（用户报障）。
		if live {
			app.renderWorkingStatusRow(c, m)
		}
		return
	}

	if live {
		// 流式运行中：平铺展示思考与执行步骤，底部挂载「工作中 X 秒」实时计时行（对齐图三、图四）
		for i, p := range m.Parts {
			app.renderPart(c, m, p, i == len(m.Parts)-1)
		}
		app.renderWorkingStatusRow(c, m)
		return
	}

	// 回答完毕：思考与工具过程自动折叠为「已工作 XX 秒 >」，下方呈现正文回答（对齐图二）
	// 记忆召回行作为独立过程行置于顶部，不收进「已工作 N 秒」，避免无工具/思考的问答出现空的「已工作 0 秒」。
	for _, p := range m.Parts {
		if p.Kind == PartMemoryRecall {
			app.renderMemoryRecallPart(c, p)
		}
	}

	idx := lastTextPartIndex(m)
	fold := resolveAssistantFold(m)

	// 没有正文时整轮都是过程：仍给出折叠标题，点开即可查看。
	// 失败/停止轮即使一个 part 都没有（模型首个请求就失败）也要保留标题：
	// 否则一旦有后续轮次，历史里的失败轮会彻底消失，只剩一条用户气泡。
	if idx < 0 {
		nonRecall := filterOutMemoryRecall(m.Parts)
		if len(nonRecall) > 0 || m.Failed || m.Stopped {
			app.renderFoldedSection(c, m, fold, nonRecall)
		}
		return
	}

	folded := filterOutMemoryRecall(m.Parts[:idx])
	visible := m.Parts[idx]
	following := filterOutMemoryRecall(m.Parts[idx+1:])

	if len(folded) > 0 {
		app.renderFoldedSection(c, m, fold, folded)
	}
	app.renderTextPart(c, m, visible, true)
	for _, p := range following {
		app.renderPart(c, m, p, false)
	}
}

func filterOutMemoryRecall(parts []MessagePart) []MessagePart {
	var out []MessagePart
	for _, p := range parts {
		if p.Kind == PartMemoryRecall {
			continue
		}
		out = append(out, p)
	}
	return out
}

// renderLegacySegments 是 Parts 为空的兼容路径：沿用改造前的三段顺序。
func (app *ChatApp) renderLegacySegments(c *ui.Context, m *ChatMessageItem, live bool) {
	if strings.TrimSpace(m.Reasoning) != "" {
		app.reasoningCard(c, m)
	}
	for _, tool := range m.Tools {
		app.toolCard(c, tool)
	}
	if strings.TrimSpace(m.Text) != "" {
		app.renderMarkdown(c, m.Text, m.Done || !live)
	}
}

// renderFoldedSection 渲染「已工作 N 秒」折叠区。
//
// 收起时只画标题行，**不构建**内部元素：这是 spec §3.3 的硬要求，
// 否则每帧都会为看不见的历史付排版成本。
func (app *ChatApp) renderFoldedSection(c *ui.Context, m *ChatMessageItem, fold assistantFoldState, parts []MessagePart) {
	tk := theme.TokensOf(c)

	ui.Row(c).AlignItems(ui.Center).Children(func() {
		trigger := ui.ButtonBase(c).Row().Gap(4).Padding(2, 2, 2, 0).AlignItems(ui.Center).
			Cursor(ui.CursorPointer).Label("Toggle work history")
		textColor := tk.TextSecondary
		chevronColor := tk.TextTertiary
		if trigger.Hovered() {
			textColor = tk.Text
			chevronColor = tk.Text
		}
		trigger.Children(func() {
			display.Text(c, fold.Label, display.TextProps{
				FontSize: FontSmall,
			}).TextColor(textColor)
			chevron := display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: display.IconInherit}).
				FontSize(FontSmall).TextColor(chevronColor)
			if fold.Open {
				chevron.Rotate(90)
			}
		})
		// 只有运行中强制展开；停止/失败的折叠区允许用户自行收起。
		if !isForcedOpen(m) {
			if trigger.Clicked() {
				m.FoldOpen = !m.FoldOpen
			}
		}
	})

	if !fold.Open {
		return
	}
	ui.Column(c).Gap(10).Padding(4, 0, 4, 12).BorderStartWidth(1.5).BorderColor(tk.BorderSecondary).Children(func() {
		// 历史失败轮不再常驻红色错误卡（见 renderConversationRow），
		// 失败原因放进折叠区：用户展开过程时仍然看得到为什么停。
		if m.Failed && !m.Stopped && !app.isLatestAssistantTurn(m) {
			app.renderFoldedErrorSummary(c, tk, m)
		}
		// 三级结构：连续思考/工具合并成「已执行 N 命令」组，正文与子智能体是边界。
		// 分组是纯函数派生，渲染层只按结果画，不再自己判断哪些工具能合并。
		for _, item := range groupWorkParts(parts) {
			if item.Group {
				app.renderWorkGroup(c, m, item)
				continue
			}
			app.renderPart(c, m, item.Entries[0].Part, false)
		}
	})
}

// renderWorkGroup 渲染「已执行 N 命令」组头与组内单条。
//
// 组头收起时只画统计行，**不构建**组内元素：与折叠区同一性能约束，
// 长历史里几十条工具的输出文本不应该参与布局。
func (app *ChatApp) renderWorkGroup(c *ui.Context, m *ChatMessageItem, item WorkRenderItem) {
	tk := theme.TokensOf(c)
	statistics := formatWorkGroupStatistics(item.Entries)
	category := workGroupIconCategory(item.Entries)
	open := m.WorkGroupOpen[item.Key]

	ui.Row(c).AlignItems(ui.Center).Children(func() {
		trigger := ui.ButtonBase(c).Row().Gap(5).Padding(2, 2, 2, 0).AlignItems(ui.Center).
			Cursor(ui.CursorPointer).Label(statistics)
		textColor := tk.TextSecondary
		iconColor := tk.TextTertiary
		if trigger.Hovered() {
			textColor = tk.Text
			iconColor = tk.Text
		}
		trigger.Children(func() {
			display.Icon(c, workCategoryIcon(category), display.IconProps{Size: display.IconInherit}).
				FontSize(FontSmall).TextColor(iconColor)
			display.Text(c, statistics, display.TextProps{FontSize: FontSmall}).TextColor(textColor)
			chevron := display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: display.IconInherit}).
				FontSize(FontSmall).TextColor(iconColor)
			if open {
				chevron.Rotate(90)
			}
		})
		if trigger.Clicked() {
			if m.WorkGroupOpen == nil {
				m.WorkGroupOpen = make(map[int]bool)
			}
			m.WorkGroupOpen[item.Key] = !open
		}
	})

	if !open {
		return
	}
	// 组内只缩进、不再画第二层导线：外层折叠区已经有一条过程边界，
	// 双层竖线会让窄窗口里的正文显得被反复挤压。
	ui.Column(c).Gap(8).Padding(2, 0, 2, 10).Children(func() {
		for _, entry := range item.Entries {
			app.renderPart(c, m, entry.Part, false)
		}
	})
}

// workCategoryIcon 选组头代表图标：修改 > 执行 > 探索 > 思考。
func workCategoryIcon(category WorkCategory) *ui.SVG {
	switch category {
	case WorkCategoryExplore:
		return lucide.Search()
	case WorkCategoryRun:
		return lucide.Terminal()
	case WorkCategoryChange:
		return lucide.Pencil()
	case WorkCategorySession:
		return lucide.ListTodo()
	default:
		return lucide.Brain()
	}
}

// renderFoldedErrorSummary 在历史失败轮的折叠区里保留失败标题与供应商摘要。
// 不用 errorCard 的红底大卡：那是「当前这一轮刚失败」的现场提示，
// 后续轮次开始后继续顶着红色横幅会一直抢注意力。
func (app *ChatApp) renderFoldedErrorSummary(c *ui.Context, tk *theme.Tokens, m *ChatMessageItem) {
	title := strings.TrimSpace(m.ErrorTitle)
	summary := strings.TrimSpace(m.ErrorSummary)
	if title == "" && summary == "" {
		return
	}
	ui.Column(c).Gap(2).Children(func() {
		if title != "" {
			display.Text(c, title, display.TextProps{
				FontSize: FontCaption, Strong: true,
			}).TextColor(tk.ErrorText)
		}
		if summary != "" {
			display.Text(c, summary, display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption,
			}).Selectable()
		}
	})
}

// isForcedOpen 报告该轮是否处于「必须展开」的状态。
// 只有运行中不可收起：停止/失败是终态，用户可以自行决定过程是否展开。
func isForcedOpen(m *ChatMessageItem) bool {
	return !m.Done
}

// renderPart 渲染单个 part。
//
// 折叠区与跟随行共用；两者都不做 Reveal（已定型的内容不该再淡入，
// 见 math-rendering-spec.md §7.2-4）。isLatest 只在正文段之间有意义。
func (app *ChatApp) renderPart(c *ui.Context, m *ChatMessageItem, p MessagePart, isLatest bool) {
	switch p.Kind {
	case PartMemoryRecall:
		app.renderMemoryRecallPart(c, p)
	case PartReasoning:
		app.renderReasoningPart(c, m, p)
	case PartTool:
		if p.Tool != nil {
			app.toolCard(c, p.Tool)
		}
	case PartText:
		app.renderTextPart(c, m, p, isLatest)
	}
}

// renderMemoryRecallPart 渲染默认收起的「已参考 N 条记忆 >」极简过程行。
func (app *ChatApp) renderMemoryRecallPart(c *ui.Context, p MessagePart) {
	recall := p.MemoryRecall
	if recall == nil || len(recall.Items) == 0 {
		return
	}
	tk := theme.TokensOf(c)
	label := fmt.Sprintf("已参考 %d 条记忆", len(recall.Items))

	ui.Row(c).AlignItems(ui.Center).Children(func() {
		trigger := ui.ButtonBase(c).Row().Gap(5).Padding(2, 2, 2, 0).AlignItems(ui.Center).
			Cursor(ui.CursorPointer).Label(label)
		textColor := tk.TextSecondary
		iconColor := tk.TextTertiary
		if trigger.Hovered() {
			textColor = tk.Text
			iconColor = tk.Text
		}
		trigger.Children(func() {
			display.Icon(c, lucide.BookOpen(), display.IconProps{Size: display.IconInherit}).
				FontSize(FontSmall).TextColor(iconColor)
			display.Text(c, label, display.TextProps{
				FontSize: FontSmall,
			}).TextColor(textColor)
			chevron := display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: display.IconInherit}).
				FontSize(FontSmall).TextColor(iconColor)
			if recall.Open {
				chevron.Rotate(90)
			}
		})
		if trigger.Clicked() {
			recall.Open = !recall.Open
		}
	})

	if !recall.Open {
		return
	}
	ui.Column(c).Gap(6).Padding(4, 0, 4, 12).BorderStartWidth(1.5).BorderColor(tk.BorderSecondary).Children(func() {
		for _, item := range recall.Items {
			title := strings.TrimSpace(item.Title)
			if title == "" {
				title = strings.TrimSuffix(strings.TrimSpace(item.Filename), ".md")
			}
			if title == "" {
				title = item.Filename
			}
			desc := strings.TrimSpace(item.Description)
			memType := strings.TrimSpace(item.Type)
			fn := strings.TrimSpace(item.Filename)

			ui.Column(c).Gap(2).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					display.Text(c, title, display.TextProps{
						FontSize: FontSmall,
						Strong:   true,
						Rows:     1,
					}).TextColor(tk.Text)
					if memType != "" {
						display.Tag(c, memoryTypeLabel(store.MemoryType(memType)), display.TagProps{
							Size:  theme.Small,
							Color: display.TagGray,
						})
					}
				})
				if desc != "" {
					display.Text(c, desc, display.TextProps{
						Type:     display.TextSecondary,
						FontSize: FontCaption,
						Rows:     2,
					})
				} else if fn != "" && fn != title {
					display.Text(c, fn, display.TextProps{
						Type:     display.TextSecondary,
						FontSize: FontCaption,
						Rows:     1,
					})
				}
			})
		}
	})
}

// renderReasoningPart 渲染一段思考。
//
// 修复 bug：每一段思考有独立的展开态（p.Reasoning.Open），且流式状态（p.Reasoning.Streaming）
// 独立于整轮消息的 m.Done，避免点击展开任意一个导致全部展开，或思考结束后依然一直跑扫光动画。
func (app *ChatApp) renderReasoningPart(c *ui.Context, m *ChatMessageItem, p MessagePart) {
	if strings.TrimSpace(p.Text) == "" {
		return
	}
	app.reasoningCardText(c, m, p.Text, p.Reasoning)
}

// renderTextPart 渲染一段正文。
//
// done 判定（spec §3.3）：只有「轮次已结束」或「这不是最后一个正文段」时才走静态渲染。
// 否则历史段会跟着最后一帧一起走 Reveal，出现「旧内容重新淡入」。
func (app *ChatApp) renderTextPart(c *ui.Context, m *ChatMessageItem, p MessagePart, isLatest bool) {
	if strings.TrimSpace(p.Text) == "" {
		return
	}
	done := m.Done || !isLatest
	app.renderMarkdown(c, p.Text, done)
}
