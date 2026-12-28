package ui

import (
	"strings"
	"time"

	"liyp.cc/cofellow/internal/chat/model"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/memory/store"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"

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

// visualizeCache 缓存正文里的 ::visualize 解析结果：正文每帧重绘，
// 解析是 O(n)；同一段文本 + 同一 done 状态只解析一次。
type visualizeCache struct {
	text  string
	done  bool
	parts []model.VisualizePart
}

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
	label := locales.ConversationPartsWorking(workingDurationLabel(m.turnElapsed()))

	ui.Row(c).AlignItems(ui.Center).Gap(6).Padding(4, 0, 4, 0).Children(func() {
		display.Icon(c, lucide.LoaderCircle(), display.IconProps{
			Size: display.IconSmall,
			Spin: true,
		})
		display.Text(c, label, display.TextProps{
			Type:     display.TextSecondary,
			FontSize: app.workFontSize(),
			Shiny:    true,
		})
	})
}

// assistantFoldState 决定折叠区的标题与展开态。
type assistantFoldState struct {
	Label string
	Open  bool
	// Static 表示这一轮只有过程、没有最终正文：原版
	// assistantHistoryDefaultOpen 对这类轮次默认展开且不可收起（否则用户
	// 看不到任何内容）。Static 的折叠头只作说明，不画箭头、不响应点击。
	Static bool
}

// resolveAssistantFold 按轮次状态决定折叠标题与是否展开。
//
// 只有运行中强制展开：用户需要看见 Agent 正在做什么，收起会让界面看起来卡住。
// 停止/失败不再强制展开——异常事实已经由「已停止 / 本轮失败」标题保留，
// 过程是否展开交给用户（m.FoldOpen）；否则一轮长任务停掉后会永远占满一屏。
//
// 完成态里「整轮只有过程、没有最终正文」是唯一默认展开的情况（原版
// assistantHistoryDefaultOpen 的第三条）：这类轮次没有常驻正文，收起后
// 用户看不到任何内容。它同时不可收起，见 workOnlyProcess。
//
// 运行态只看该消息自身的 Done，绝不看全局 IsStreaming：
// 后者在「本轮流式中」对**所有**历史消息都为真，会把早已完成的历史轮次
// 全部标成「工作中」，并强制展开它们的折叠区。
func resolveAssistantFold(m *ChatMessageItem) assistantFoldState {
	switch {
	case !m.Done:
		return assistantFoldState{Label: locales.ConversationPartsWorking(workingDurationLabel(m.turnElapsed())), Open: true}
	case m.Failed && m.Stopped:
		// 用户主动停止与执行失败必须分开：前者是用户自己按的停止键，
		// 折叠区写「本轮失败」会让用户以为是程序出错。
		return assistantFoldState{Label: locales.ConversationPartsStopped(), Open: m.FoldOpen}
	case m.Failed:
		return assistantFoldState{Label: locales.ConversationPartsTurnFailed(), Open: m.FoldOpen}
	default:
		dur := m.turnElapsed()
		durText := foldDurationLabel(dur)
		if dur == 0 && m.Metrics != nil && m.Metrics.DurationText != "" {
			durText = m.Metrics.DurationText
		}
		state := assistantFoldState{Label: locales.ConversationPartsWorked(durText), Open: m.FoldOpen}
		if workOnlyProcess(m) {
			state.Open = true
			state.Static = true
		}
		return state
	}
}

// workOnlyProcess 报告本轮是否「只有过程、没有最终正文」。
//
// 原版对这类轮次默认展开且不可收起：没有常驻正文时，收起等于整轮消失。
// 异常轮（停止/失败）排除在外——CoFellow 刻意保留「异常不强制展开」的
// 决定（见 resolveAssistantFold 注释），长任务停掉后不该占满一屏。
// 记忆召回行不是过程内容，不参与判定。
func workOnlyProcess(m *ChatMessageItem) bool {
	if m == nil || m.Failed || m.Stopped {
		return false
	}
	if lastTextPartIndex(m) >= 0 {
		return false
	}
	for _, p := range m.Parts {
		if p.Kind != PartMemoryRecall {
			return true
		}
	}
	return false
}

// turnElapsed 返回本轮工时快照；未记录时返回 0。
//
// 只有运行中（!m.Done）才读取实时时钟
// 才吃当前时钟（now - TurnStartedAt）；完成态没有 TurnDurationMs 时不能继续
// 拿 time.Now() 减起点，否则历史「已工作」会随时间增长或被后续事件重算。
func (m *ChatMessageItem) turnElapsed() time.Duration {
	if m.TurnDurationMs > 0 {
		return m.TurnDurationMs
	}
	if !m.Done && !m.TurnStartedAt.IsZero() {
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
	app.renderKnowledgeSources(c, m)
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
		done := m.Done || !live
		app.selectionAskContainer(c, m, func() {
			app.renderMarkdown(c, m.Text, done)
		})
	}
}

// renderFoldedSection 渲染「已工作 N 秒」折叠区。
//
// 收起时只画标题行，不构建内部元素：这是 spec §3.3 的硬要求，
// 否则每帧都会为看不见的历史付排版成本。展开/收起用 200ms 裁高动画，
// 与 mygo Collapsible 的原生手感一致。
func (app *ChatApp) renderFoldedSection(c *ui.Context, m *ChatMessageItem, fold assistantFoldState, parts []MessagePart) {
	tk := themeutil.Of(c)

	var progress float32
	if fold.Static {
		// 「只有过程、没有最终正文」的轮次：原版默认展开且不可收起。折叠头
		// 只作说明——不画箭头、不给指针光标、不响应点击（内容一旦收起就全没了）。
		row := workRowStatic(c, "Work history")
		row.Children(func() {
			display.Text(c, fold.Label, display.TextProps{
				FontSize: app.workFontSize(),
				Strong:   true,
			}).TextColor(tk.Text)
		})
		progress = 1
	} else {
		trigger := workRowAnimated(c, tk, "Toggle work history", false, fold.Open, func(p float32) {
			progress = p
			// 折叠标题是这一段的主语：与正文同号 + 中等字重 + 主文字色，
			// 压住组头与单条行；层级靠字重与颜色，不再靠比正文更小的字号。
			display.Text(c, fold.Label, display.TextProps{
				FontSize: app.workFontSize(),
				Strong:   true,
			}).TextColor(tk.Text)
			// 轮级标题是「一句摘要」而不是带状态的行：箭头紧跟文字，
			// 不要像分组头那样被推到整行最右端。
			workChevronAt(c, tk, 90*p)
		})
		// 只有运行中强制展开；停止/失败的折叠区允许用户自行收起。
		if !isForcedOpen(m) {
			if trigger.Clicked() {
				m.FoldOpen = !m.FoldOpen
			}
		}
	}

	// 折叠区左侧导线改用 FillSecondary：深色主题里 BorderSecondary（#1A1A1A）
	// 压在 #0D0D0D 背景上只有约 1.1:1，等于没画；FillSecondary 才是可见的弱线。
	panel := collapsiblePanel(c, fold.Open, progress, func() {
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
	if panel.Valid() {
		panel.Gap(2).Padding(4, 0, 4, 12).BorderStartWidth(1).BorderColor(tk.FillSecondary)
	}
}

// renderWorkGroup 渲染「已执行 N 命令」组头与组内单条。
//
// 组头收起时只画统计行，不构建组内元素：与折叠区同一性能约束，
// 长历史里几十条工具的输出文本不应该参与布局。
func (app *ChatApp) renderWorkGroup(c *ui.Context, m *ChatMessageItem, item WorkRenderItem) {
	tk := themeutil.Of(c)
	statistics := formatWorkGroupStatistics(item.Entries)
	category := workGroupIconCategory(item.Entries)
	open := m.WorkGroupOpen[item.Key]

	var progress float32
	trigger := workRowAnimated(c, tk, statistics, true, open, func(p float32) {
		progress = p
		display.Icon(c, workCategoryIcon(category), display.IconProps{Size: display.IconSmall}).
			TextColor(workCategoryTone(tk, category))
		display.Text(c, statistics, display.TextProps{FontSize: app.workFontSize(), Strong: true}).
			TextColor(tk.Text)
		ui.Spacer(c)
		workTrailing(c, func() {
			workChevronAt(c, tk, 90*p)
		})
	})
	if trigger.Clicked() {
		if m.WorkGroupOpen == nil {
			m.WorkGroupOpen = make(map[int]bool)
		}
		m.WorkGroupOpen[item.Key] = !open
	}

	// 组内用时间轴左槽而不是再缩进一层：竖线把同一组的工具串起来，
	// 末行止于节点中心。外层折叠区那条线表达「这一轮的历史」，组内这条
	// 表达「组内的先后」，两级分工不同；不要再叠第三层平行线。
	panel := collapsiblePanel(c, open, progress, func() {
		for i, entry := range item.Entries {
			app.renderPartOnRail(c, m, entry.Part, i == len(item.Entries)-1)
		}
	})
	if panel.Valid() {
		panel.Gap(0).Padding(2, 0, 2, 0)
	}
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
				FontSize: app.workMetaFontSize(), Strong: true,
			}).TextColor(tk.ErrorText)
		}
		if summary != "" {
			display.Text(c, summary, display.TextProps{
				Type: display.TextSecondary, FontSize: app.workMetaFontSize(),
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
	tk := themeutil.Of(c)
	label := locales.ConversationPartsMemoryRecallCount(len(recall.Items))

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
				FontSize(app.workFontSize()).TextColor(iconColor)
			display.Text(c, label, display.TextProps{
				FontSize: app.workFontSize(),
			}).TextColor(textColor)
			chevron := display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: display.IconInherit}).
				FontSize(app.workFontSize()).TextColor(iconColor)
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
						FontSize: app.workFontSize(),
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
						FontSize: app.workMetaFontSize(),
						Rows:     2,
					})
				} else if fn != "" && fn != title {
					display.Text(c, fn, display.TextProps{
						Type:     display.TextSecondary,
						FontSize: app.workMetaFontSize(),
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
	text := p.Text
	// 正文里的 `[cite:片段ID]` 换成可点角标：编号来自本条消息里 kb_search 工具结果。
	// 只在确实含标记时才解析，避免每段正文都遍历工具输出。
	if strings.Contains(text, "[cite:") {
		text = model.ApplyKnowledgeCitations(text, model.CollectKnowledgeCitations(m.Parts))
	}

	// ::visualize 指令从正文里拆出来，渲染成交互视图卡片。
	// 没有指令时走原来的单段路径，避免给每条正文都套一层 Column。
	// 解析结果按「文本 + done」缓存：正文每帧重绘，避免重复 O(n) 扫描。
	var parts []model.VisualizePart
	if m.visualizeCache.text == text && m.visualizeCache.done == done {
		parts = m.visualizeCache.parts
	} else {
		parts = model.ProjectVisualizeReferences(text, done)
		m.visualizeCache = visualizeCache{text: text, done: done, parts: parts}
	}
	if len(parts) == 1 && parts[0].Kind == model.VisualizeText {
		app.selectionAskContainer(c, m, func() {
			app.renderMarkdownWithCitations(c, text, p.Citations, done)
		})
		return
	}

	ui.Column(c).FillWidth().Gap(6).Children(func() {
		for _, part := range parts {
			switch part.Kind {
			case model.VisualizeText:
				if strings.TrimSpace(part.Text) == "" {
					continue
				}
				app.selectionAskContainer(c, m, func() {
					app.renderMarkdownWithCitations(c, part.Text, p.Citations, done)
				})
			case model.VisualizeUI:
				app.renderVisualizeCard(c, m, part.Ref)
			case model.VisualizePending:
				app.renderVisualizeStatus(c, locales.ConversationPartsVisualizePending(), false)
			case model.VisualizeInvalid:
				app.renderVisualizeStatus(c, locales.ConversationPartsVisualizeInvalid(), true)
			}
		}
	})
}
