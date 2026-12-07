package tui

import (
	"fmt"
	"strings"
	"time"
)

// ToolCard 是一个工具调用的渲染块。
//
// 目标与桌面端一致：一行内说清「发生了什么、花了多久、成功与否」，
// 参数太长就截断。默认折叠成一行，Ctrl+O 展开完整参数与结果。
//
// 为什么必须显示工具调用：没有它，用户只看到正文凭空出现，
// 完全不知道 Agent 跑了 20 次 bash、读了哪些文件。
type ToolCard struct {
	Name    string
	Args    string
	Running bool
	// IsError 标记工具执行失败（红色 ✗）。
	IsError bool
	// Output 是工具结果的前若干行，展开时显示。
	Output string
	// Elapsed 是执行耗时，0 表示还没结算。
	Elapsed time.Duration
	// Expanded 控制是否展开详情。
	Expanded bool

	cache []string
	dirty bool
}

// NewToolCard 创建一张运行中的工具卡。
func NewToolCard(name, args string) *ToolCard {
	return &ToolCard{Name: name, Args: args, Running: true, dirty: true}
}

// Settle 结算一次工具调用。
func (t *ToolCard) Settle(output string, isError bool, elapsed time.Duration) {
	t.Output = output
	t.IsError = isError
	t.Elapsed = elapsed
	t.Running = false
	t.dirty = true
}

// Toggle 展开/折叠。
func (t *ToolCard) Toggle() {
	t.Expanded = !t.Expanded
	t.dirty = true
}

// Render 实现 Component。
func (t *ToolCard) Render(width int) []string {
	if !t.dirty && t.cache != nil {
		return t.cache
	}
	icon, style := toolStatusIcon(t)
	header := fmt.Sprintf("%s %s", icon, styleToolName(t.Name))
	// 参数放在名字后面，占满剩余宽度。
	detail := t.Args
	if !t.Expanded {
		detail = firstLine(detail)
	}
	if detail != "" {
		header += " " + Dim + detail + Reset
	}
	if t.Elapsed > 0 {
		header += " " + Dim + "(" + shortDuration(t.Elapsed) + ")" + Reset
	}
	if style != "" {
		header = MergeStyle(style, header)
	}

	lines := Wrap(header, width)
	if t.Expanded && t.Output != "" {
		body := strings.TrimRight(t.Output, "\n")
		// diff 类输出按增删着色：审查类工具的结果大部分是 diff，
		// 一整片同色文本几乎无法扫读。
		if looksLikeDiff(body) {
			for _, dl := range RenderDiff(body, max(2, width-2)) {
				lines = append(lines, "  "+dl)
			}
		} else {
			for _, outLine := range strings.Split(body, "\n") {
				// 每条输出缩进两格，与工具卡主体区分。
				lines = append(lines, Wrap("  "+outLine, width)...)
			}
		}
	}
	t.cache = lines
	t.dirty = false
	return lines
}

// Invalidate 实现 Component。
func (t *ToolCard) Invalidate() { t.dirty = true }

func toolStatusIcon(t *ToolCard) (string, string) {
	switch {
	case t.Running:
		return "⏳", FgYellow
	case t.IsError:
		return "✗", FgRed
	default:
		return "✓", FgGreen
	}
}

func styleToolName(name string) string {
	return Bold + name + Reset
}

// looksLikeDiff 判断输出是不是 unified diff。
//
// 要求同时出现块头与增删行：只看 `---` 会把普通分隔线误判成 diff。
func looksLikeDiff(s string) bool {
	hasHunk := false
	hasChange := false
	for _, line := range strings.Split(s, "\n") {
		switch {
		case strings.HasPrefix(line, "@@"):
			hasHunk = true
		case strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++"):
			hasChange = true
		case strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---"):
			hasChange = true
		}
	}
	return hasHunk && hasChange
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// shortDuration 把耗时格式化成 `123ms` / `1.2s` / `2m3s`。
func shortDuration(d time.Duration) string {
	switch {
	case d < time.Second:
		return fmt.Sprintf("%dms", d.Milliseconds())
	case d < time.Minute:
		return fmt.Sprintf("%.1fs", d.Seconds())
	default:
		m := int(d.Minutes())
		s := int(d.Seconds()) % 60
		return fmt.Sprintf("%dm%ds", m, s)
	}
}

// ThinkingBlock 是思考过程的折叠块。
type ThinkingBlock struct {
	Text  string
	Open  bool
	done  bool
	start time.Time
	cache []string
	dirty bool
}

// NewThinkingBlock 创建思考块。
func NewThinkingBlock() *ThinkingBlock {
	return &ThinkingBlock{start: now(), dirty: true}
}

// Append 追加思考增量。
func (t *ThinkingBlock) Append(chunk string) {
	if chunk == "" {
		return
	}
	t.Text += chunk
	t.dirty = true
}

// Done 标记思考结束并记录耗时。
func (t *ThinkingBlock) Done() {
	if !t.done {
		t.done = true
		t.dirty = true
	}
}

// Elapsed 返回思考耗时。
func (t *ThinkingBlock) Elapsed() time.Duration { return now().Sub(t.start) }

// Toggle 展开/折叠。
func (t *ThinkingBlock) Toggle() {
	t.Open = !t.Open
	t.dirty = true
}

// Render 实现 Component。
func (t *ThinkingBlock) Render(width int) []string {
	if !t.dirty && t.cache != nil {
		return t.cache
	}
	if strings.TrimSpace(t.Text) == "" && t.done {
		t.cache = nil
		t.dirty = false
		return nil
	}
	label := "思考中"
	icon := "⠋"
	if t.done {
		label = "思考完成"
		icon = "●"
	}
	header := Dim + fmt.Sprintf("%s %s (%s)", icon, label, shortDuration(t.Elapsed())) + Reset
	if !t.Open {
		header += Dim + "  Tab 展开" + Reset
	}
	lines := Wrap(header, width)
	if t.Open {
		for _, line := range strings.Split(t.Text, "\n") {
			lines = append(lines, Wrap(Dim+"  "+line+Reset, width)...)
		}
	}
	t.cache = lines
	t.dirty = false
	return lines
}

// Invalidate 实现 Component。
func (t *ThinkingBlock) Invalidate() { t.dirty = true }

// UserMessage 是用户输入的气泡（左侧竖线 + 内容）。
type UserMessage struct {
	Text  string
	cache []string
	dirty bool
}

// NewUserMessage 创建用户消息块。
func NewUserMessage(text string) *UserMessage {
	return &UserMessage{Text: text, dirty: true}
}

// Render 实现 Component。
func (u *UserMessage) Render(width int) []string {
	if !u.dirty && u.cache != nil {
		return u.cache
	}
	var lines []string
	for _, line := range strings.Split(u.Text, "\n") {
		wrapped := Wrap(line, max(1, width-2))
		for i, w := range wrapped {
			prefix := "  "
			if i == 0 {
				prefix = "❯ "
			}
			lines = append(lines, FgCyan+prefix+Reset+w)
		}
	}
	u.cache = lines
	u.dirty = false
	return lines
}

// Invalidate 实现 Component。
func (u *UserMessage) Invalidate() { u.dirty = true }
