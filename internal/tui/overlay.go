package tui

import (
	"fmt"
	"strings"
)

// 交互浮层：审批、提问、方案审批。
//
// 为什么必须做浮层而不是沿用行式提问：TUI 把终端切到了 raw mode 并自己
// 接管渲染，行式提问（bufio 读一行）会与输入事件流抢字节，画面直接错乱。
// 浮层把「等待用户作答」变成状态机里的一种状态：渲染层继续每帧画，
// 输入全部导向浮层，作答后回到原来的对话流。

// OverlayKind 是浮层的类型。
type OverlayKind int

const (
	// OverlayNone 表示没有浮层。
	OverlayNone OverlayKind = iota
	// OverlayPermission 工具权限审批。
	OverlayPermission
	// OverlayQuestion 澄清提问。
	OverlayQuestion
	// OverlayPlanApproval 方案审批。
	OverlayPlanApproval
)

// Decision 是浮层的结果。
type Decision struct {
	// Kind 对应 OverlayKind。
	Kind OverlayKind
	// RequestID 是作答针对的请求。
	RequestID string
	// Choice 是选项下标（权限：0 允许一次 / 1 本会话允许 / 2 拒绝；
	// 提问：选项下标；方案：0 批准 / 1 驳回）。
	Choice int
	// Approved 用于方案审批。
	Approved bool
	// Answers 用于提问：问题 → 答案。
	Answers map[string]string
	// Cancelled 表示用户按 Esc 放弃作答（对应内核的 declined）。
	Cancelled bool
}

// PermissionOption 是权限浮层的一行。
type PermissionOption struct {
	Label string
	Hint  string
	// Choice 是提交给内核的选项号。
	Choice int
}

// permissionOptions 是权限审批的固定选项。
//
// 顺序与桌面端一致：默认落在「允许一次」上（最常见的选择），
// 「始终允许」需要多按一次方向键——它是本会话内持续放行的授权，
// 不该是一回车就生效的默认值。
var permissionOptions = []PermissionOption{
	{Label: "允许一次", Hint: "仅本次调用", Choice: 0},
	{Label: "本会话始终允许", Hint: "本会话内该工具不再询问", Choice: 1},
	{Label: "拒绝", Hint: "模型会收到拒绝原因", Choice: 2},
}

// Overlay 是浮层的状态。
type Overlay struct {
	Kind OverlayKind

	// 权限审批
	Permission *PermissionAskedView

	// 澄清提问
	Question *QuestionAskedView

	// 方案审批
	Plan *PlanApprovalView

	// cursor 是当前选中的选项下标。
	cursor int
	// multiChoice 用于多选题：记录每道题已选中的选项。
	multiChoice map[int]map[int]bool
	// answers 记录已作答的题。
	answers map[string]string
	// questionIndex 是当前显示的题目下标。
	questionIndex int
}

// PermissionAskedView 是一次权限审批要展示的内容。
type PermissionAskedView struct {
	RequestID string
	ToolName  string
	Risk      string
	Reason    string
	Input     string
}

// QuestionAskedView 是一次澄清提问。
type QuestionAskedView struct {
	RequestID string
	Questions []QuestionItem
}

// QuestionItem 是一道题。
type QuestionItem struct {
	Header      string
	Question    string
	Options     []QuestionOptionItem
	MultiSelect bool
}

// QuestionOptionItem 是一个选项。
type QuestionOptionItem struct {
	Label       string
	Description string
}

// PlanApprovalView 是方案审批。
type PlanApprovalView struct {
	RequestID      string
	Plan           string
	AllowedPrompts []AllowedPromptItem
}

// AllowedPromptItem 是方案申请的权限项。
type AllowedPromptItem struct {
	Tool   string
	Prompt string
}

// riskLabel 把内核的风险等级转成中文标签。
//
// 不认识的取值也照原样显示：宁可让用户看到 "unknown"，
// 也不要静默当成「安全」而放松警惕。
func riskLabel(risk string) (text string, color string) {
	switch strings.ToLower(strings.TrimSpace(risk)) {
	case "destructive":
		return "破坏性", FgRed
	case "dangerous":
		return "危险", FgYellow
	case "normal", "":
		return "普通", FgGray
	default:
		return risk, FgGray
	}
}

// NewPermissionOverlay 创建权限审批浮层。
func NewPermissionOverlay(v *PermissionAskedView) *Overlay {
	return &Overlay{Kind: OverlayPermission, Permission: v}
}

// NewQuestionOverlay 创建提问浮层。
func NewQuestionOverlay(v *QuestionAskedView) *Overlay {
	return &Overlay{Kind: OverlayQuestion, Question: v, answers: make(map[string]string)}
}

// NewPlanOverlay 创建方案审批浮层。
func NewPlanOverlay(v *PlanApprovalView) *Overlay {
	return &Overlay{Kind: OverlayPlanApproval, Plan: v}
}

// Cursor 返回当前选中下标。
func (o *Overlay) Cursor() int { return o.cursor }

// Options 返回当前浮层可选的条目（用于上下移动的边界判断）。
func (o *Overlay) Options() int {
	switch o.Kind {
	case OverlayPermission:
		return len(permissionOptions)
	case OverlayPlanApproval:
		return 2 // 批准 / 驳回
	case OverlayQuestion:
		if o.Question == nil || o.questionIndex >= len(o.Question.Questions) {
			return 0
		}
		return len(o.Question.Questions[o.questionIndex].Options)
	}
	return 0
}

// MoveCursor 上下移动选中项（循环）。
func (o *Overlay) MoveCursor(delta int) {
	n := o.Options()
	if n <= 0 {
		return
	}
	o.cursor = (o.cursor + delta + n) % n
}

// Render 渲染浮层。
//
// 浮层画在对话流之后、输入框之前：它是「打断对话的问答」，
// 位置要显眼但不能盖住用户正在输入的内容。
func (o *Overlay) Render(width int) []string {
	switch o.Kind {
	case OverlayPermission:
		return o.renderPermission(width)
	case OverlayQuestion:
		return o.renderQuestion(width)
	case OverlayPlanApproval:
		return o.renderPlan(width)
	}
	return nil
}

func (o *Overlay) renderPermission(width int) []string {
	v := o.Permission
	if v == nil {
		return nil
	}
	risk, riskColor := riskLabel(v.Risk)
	lines := []string{
		FgYellow + "🔐 权限确认" + Reset + "  " + Bold + v.ToolName + Reset +
			"  " + riskColor + "[" + risk + "]" + Reset,
	}
	if v.Reason != "" {
		lines = append(lines, Wrap("  原因: "+v.Reason, width)...)
	}
	if v.Input != "" {
		lines = append(lines, Dim+"  输入: "+Truncate(oneLine(v.Input), max(10, width-10))+Reset)
	}
	lines = append(lines, "")
	for i, opt := range permissionOptions {
		lines = append(lines, o.renderRow(i, opt.Label, opt.Hint, width)...)
	}
	lines = append(lines, Dim+"  ↑/↓ 选择 · Enter 确认 · Esc 拒绝"+Reset)
	return lines
}

func (o *Overlay) renderQuestion(width int) []string {
	v := o.Question
	if v == nil || len(v.Questions) == 0 {
		return nil
	}
	if o.questionIndex >= len(v.Questions) {
		o.questionIndex = len(v.Questions) - 1
	}
	q := v.Questions[o.questionIndex]

	header := "❓ 提问"
	if q.Header != "" {
		header = "❓ " + q.Header
	}
	if len(v.Questions) > 1 {
		header += fmt.Sprintf("  (%d/%d)", o.questionIndex+1, len(v.Questions))
	}
	lines := []string{FgCyan + header + Reset}
	lines = append(lines, Wrap("  "+q.Question, width)...)
	lines = append(lines, "")

	for i, opt := range q.Options {
		label := opt.Label
		if q.MultiSelect {
			// 多选题用勾选标记，提示可以多选。
			mark := "○"
			if o.multiChoice[o.questionIndex] != nil && o.multiChoice[o.questionIndex][i] {
				mark = "◉"
			}
			label = mark + " " + label
		}
		hint := opt.Description
		lines = append(lines, o.renderRow(i, label, hint, width)...)
	}

	// 没有选项的开放题：提示直接用输入框作答。
	if len(q.Options) == 0 {
		lines = append(lines, Dim+"  这道题没有预设选项：输入你的回答后回车提交"+Reset)
	}

	if q.MultiSelect {
		lines = append(lines, Dim+"  ↑/↓ 移动 · 空格 勾选 · Enter 下一题/提交 · Esc 跳过"+Reset)
	} else {
		lines = append(lines, Dim+"  ↑/↓ 选择 · Enter 确认 · Esc 跳过"+Reset)
	}
	return lines
}

func (o *Overlay) renderPlan(width int) []string {
	v := o.Plan
	if v == nil {
		return nil
	}
	lines := []string{FgCyan + Bold + "📋 方案待审批" + Reset}
	for _, line := range strings.Split(v.Plan, "\n") {
		lines = append(lines, Wrap("  "+line, width)...)
	}
	if len(v.AllowedPrompts) > 0 {
		lines = append(lines, Dim+"  申请权限:"+Reset)
		for _, ap := range v.AllowedPrompts {
			lines = append(lines, Wrap(Dim+"    • ["+ap.Tool+"] "+ap.Prompt+Reset, width)...)
		}
	}
	lines = append(lines, "")
	lines = append(lines, o.renderRow(0, "批准执行", "", width)...)
	lines = append(lines, o.renderRow(1, "驳回", "模型会收到驳回原因", width)...)
	lines = append(lines, Dim+"  ↑/↓ 选择 · Enter 确认 · Esc 驳回"+Reset)
	return lines
}

// renderRow 画一行选项，选中项高亮并带指针。
func (o *Overlay) renderRow(index int, label, hint string, width int) []string {
	pointer := "  "
	if index == o.cursor {
		pointer = "❯ "
	}
	text := pointer + label
	if hint != "" {
		text += "  " + Dim + hint + Reset
	}
	if index == o.cursor {
		return Wrap(FgGreen+Bold+text+Reset, width)
	}
	return Wrap(text, width)
}

// oneLine 把多行文本压成一行（JSON 参数常带换行）。
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// ToggleCurrentChoice 在多选题里勾选/取消当前项。
func (o *Overlay) ToggleCurrentChoice() {
	if o.Kind != OverlayQuestion || o.Question == nil {
		return
	}
	if o.multiChoice == nil {
		o.multiChoice = make(map[int]map[int]bool)
	}
	if o.multiChoice[o.questionIndex] == nil {
		o.multiChoice[o.questionIndex] = make(map[int]bool)
	}
	o.multiChoice[o.questionIndex][o.cursor] = !o.multiChoice[o.questionIndex][o.cursor]
}

// recordCurrentAnswer 把当前题的作答写进 answers。
//
// 必须在切题**之前**调用：切完之后 cursor 指向新题，
// 再回头读就把上一题的答案读错了（多选题尤其明显）。
func (o *Overlay) recordCurrentAnswer() {
	if o.Question == nil || o.questionIndex >= len(o.Question.Questions) {
		return
	}
	q := o.Question.Questions[o.questionIndex]
	if q.MultiSelect {
		var labels []string
		for idx, opt := range q.Options {
			if o.multiChoice[o.questionIndex][idx] {
				labels = append(labels, opt.Label)
			}
		}
		if len(labels) > 0 {
			o.answers[q.Question] = strings.Join(labels, ", ")
		}
		return
	}
	if len(q.Options) > 0 && o.cursor >= 0 && o.cursor < len(q.Options) {
		o.answers[q.Question] = q.Options[o.cursor].Label
	}
}

// NextQuestion 切到下一题；已是最后一题时返回 false（调用方应提交）。
func (o *Overlay) NextQuestion() bool {
	if o.Kind != OverlayQuestion || o.Question == nil {
		return false
	}
	if o.questionIndex+1 >= len(o.Question.Questions) {
		return false
	}
	o.recordCurrentAnswer()
	o.questionIndex++
	o.cursor = 0
	return true
}

// PrevQuestion 切回上一题。
func (o *Overlay) PrevQuestion() bool {
	if o.Kind != OverlayQuestion || o.questionIndex == 0 {
		return false
	}
	o.questionIndex--
	o.cursor = 0
	return true
}

// Confirm 生成当前浮层的作答结果。
//
// 返回 ok=false 表示还没作答完（多选题需要继续下一题）。
func (o *Overlay) Confirm() (Decision, bool) {
	switch o.Kind {
	case OverlayPermission:
		v := o.Permission
		if v == nil {
			return Decision{}, false
		}
		choice := 2
		if o.cursor >= 0 && o.cursor < len(permissionOptions) {
			choice = permissionOptions[o.cursor].Choice
		}
		return Decision{Kind: OverlayPermission, RequestID: v.RequestID, Choice: choice}, true

	case OverlayPlanApproval:
		v := o.Plan
		if v == nil {
			return Decision{}, false
		}
		return Decision{
			Kind:      OverlayPlanApproval,
			RequestID: v.RequestID,
			Choice:    o.cursor,
			Approved:  o.cursor == 0,
		}, true

	case OverlayQuestion:
		v := o.Question
		if v == nil || len(v.Questions) == 0 {
			return Decision{}, false
		}
		// 多选题要先逐题走完再提交。
		if o.questionIndex+1 < len(v.Questions) {
			return Decision{}, false
		}
		// 最后一题在提交时才记录，前面各题已在 NextQuestion 里记过。
		o.recordCurrentAnswer()
		if o.answers == nil {
			o.answers = make(map[string]string)
		}
		return Decision{
			Kind:      OverlayQuestion,
			RequestID: v.RequestID,
			Answers:   o.answers,
		}, true
	}
	return Decision{}, false
}

// Cancel 生成「放弃作答」的结果。
func (o *Overlay) Cancel() Decision {
	var reqID string
	switch o.Kind {
	case OverlayPermission:
		if o.Permission != nil {
			reqID = o.Permission.RequestID
		}
	case OverlayQuestion:
		if o.Question != nil {
			reqID = o.Question.RequestID
		}
	case OverlayPlanApproval:
		if o.Plan != nil {
			reqID = o.Plan.RequestID
		}
	}
	return Decision{Kind: o.Kind, RequestID: reqID, Cancelled: true}
}
