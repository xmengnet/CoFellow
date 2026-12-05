package ui

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/core/types"
)

// heredocCommand 构造一条与用户截图同形的长命令：
// 首个逻辑行是一条 cd + cat > f <<'EOF'，后面跟整段脚本。
func heredocCommand(lines int) string {
	var b strings.Builder
	b.WriteString("cd /home/dev/.cofellow/worktrees && cat > internal/ui/zz_voice_shot_test.go <<'EOF'\n")
	b.WriteString("package ui\n\n")
	for i := 0; i < lines; i++ {
		fmt.Fprintf(&b, "// 第 %d 行脚本内容\n", i)
	}
	b.WriteString("EOF\n")
	return b.String()
}

// mustJSON 把命令序列化成 JSON 字符串字面量（含两侧引号），
// 用于拼出与真实工具入参同形的 Input。
func mustJSON(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return string(b)
}

func renderTerminalCommandView(t *testing.T, cmd string, open bool) terminalCommandViewState {
	t.Helper()
	app := NewChatApp(nil, nil, nil, nil)
	var state terminalCommandViewState
	tt := ui.NewTesterWith(func(c *ui.Context) {
		state = app.terminalCommandView(c, cmd, open)
	}, 1000, 700, ui.TesterOptions{Dark: true})
	tt.Frame()
	return state
}

// TestTerminalCommandView_ShortCommandNotCollapsed 短命令不该出现折叠入口。
//
// 回归背景：命令回显区原本没有限高，但一旦「所有命令都挂展开按钮」，
// 单行命令（git status）会多出一行无意义控件。
func TestTerminalCommandView_ShortCommandNotCollapsed(t *testing.T) {
	state := renderTerminalCommandView(t, "git status --short", false)
	if state.overflowing {
		t.Fatalf("单行命令不该被判定为超行: %+v", state)
	}
	if state.scrollable {
		t.Fatalf("折叠态不该滚动: %+v", state)
	}
	if state.maxLines != 0 {
		t.Fatalf("短命令不该截断文本: maxLines = %d", state.maxLines)
	}
}

// TestTerminalCommandView_LongCommandCollapsedToThreeLines 长命令折叠态：
// 只显示前三行 + 「展开命令」入口，不滚动。
func TestTerminalCommandView_LongCommandCollapsedToThreeLines(t *testing.T) {
	state := renderTerminalCommandView(t, heredocCommand(40), false)
	if !state.overflowing {
		t.Fatalf("heredoc 长命令应判定为超行: %+v", state)
	}
	if state.toggleLabel != "展开命令" {
		t.Fatalf("toggleLabel = %q, want 展开命令", state.toggleLabel)
	}
	if state.maxLines != terminalCommandCollapsedLines {
		t.Fatalf("折叠态 maxLines = %d, want %d", state.maxLines, terminalCommandCollapsedLines)
	}
	if state.scrollable {
		t.Fatalf("折叠态不该滚动（折叠靠 MaxLines 截断）: %+v", state)
	}
}

// TestTerminalCommandView_ExpandedLongCommandScrolls 展开态：全文 + 限高滚动。
//
// 必须限高：否则「展开命令」只是把同一块大内容原样铺开，等于没解决问题。
func TestTerminalCommandView_ExpandedLongCommandScrolls(t *testing.T) {
	state := renderTerminalCommandView(t, heredocCommand(40), true)
	if !state.overflowing {
		t.Fatal("展开态仍应保留收起入口")
	}
	if state.toggleLabel != "收起" {
		t.Fatalf("toggleLabel = %q, want 收起", state.toggleLabel)
	}
	if state.maxLines != 0 {
		t.Fatalf("展开态不该再按行截断: maxLines = %d", state.maxLines)
	}
	if !state.scrollable {
		t.Fatal("展开态必须限高滚动")
	}
	if state.maxHeight <= 0 {
		t.Fatalf("展开态 maxHeight = %v, want > 0", state.maxHeight)
	}
}

// TestTerminalCard_LongCommandCollapsesInRender 端到端：长命令在真实渲染里
// 被折叠——前几行可见、脚本中段不可见、「展开命令」入口存在。
func TestTerminalCard_LongCommandCollapsesInRender(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	tool := &ToolDisplayItem{
		ToolCallID: "bash-heredoc",
		ToolName:   "Bash",
		Input:      `{"command":` + mustJSON(t, heredocCommand(40)) + `,"description":"写测试文件"}`,
		Output:     "ok\n",
		State:      types.ToolStateCompleted,
		Expanded:   true,
	}
	tt := ui.NewTesterWith(func(c *ui.Context) {
		app.renderTerminalCard(c, theme.TokensOf(c), tool)
	}, 900, 700, ui.TesterOptions{Dark: true})
	tt.Frame()

	if !tt.HasText("展开命令") {
		t.Fatalf("长命令缺少展开入口; texts: %v", tt.Texts())
	}
	// Texts() 返回的是元素持有的完整文本，不是视觉上可见的行，
	// 所以折叠只能用实际绘制高度验证：折叠态 3 行、展开态 10 行，
	// 展开按钮会因此下移一大截。
	collapsedY, ok := tt.Find("展开命令")
	if !ok {
		t.Fatalf("找不到展开按钮; texts: %v", tt.Texts())
	}
	tool.CommandOpen = true
	expanded := ui.NewTesterWith(func(c *ui.Context) {
		app.renderTerminalCard(c, theme.TokensOf(c), tool)
	}, 900, 900, ui.TesterOptions{Dark: true})
	expanded.Frame()
	expandedY, ok := expanded.Find("收起")
	if !ok {
		t.Fatalf("展开态找不到收起按钮; texts: %v", expanded.Texts())
	}
	if expandedY.Y-collapsedY.Y < 60 {
		t.Fatalf("展开态命令区没有变高: collapsed=%v expanded=%v", collapsedY.Y, expandedY.Y)
	}
}

// TestTerminalCard_ShortCommandNoToggle 短命令不应出现折叠入口。
func TestTerminalCard_ShortCommandNoToggle(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	tool := &ToolDisplayItem{
		ToolCallID: "bash-short",
		ToolName:   "Bash",
		Input:      `{"command":"git status --short"}`,
		Output:     "?? internal/ui/new.go\n",
		State:      types.ToolStateCompleted,
		Expanded:   true,
	}
	tt := ui.NewTesterWith(func(c *ui.Context) {
		app.renderTerminalCard(c, theme.TokensOf(c), tool)
	}, 900, 400, ui.TesterOptions{Dark: true})
	tt.Frame()

	if tt.HasText("展开命令") || tt.HasText("收起") {
		t.Fatalf("短命令不该有折叠入口; texts: %v", tt.Texts())
	}
}

// TestTerminalCard_ToggleSwitchesCommandOpen 点「展开命令」后状态翻转，
// 再渲染一次应变成「收起」。
func TestTerminalCard_ToggleSwitchesCommandOpen(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	tool := &ToolDisplayItem{
		ToolCallID: "bash-toggle",
		ToolName:   "Bash",
		Input:      `{"command":` + mustJSON(t, heredocCommand(40)) + `}`,
		Output:     "ok\n",
		State:      types.ToolStateCompleted,
		Expanded:   true,
	}
	render := func() *ui.Tester {
		tt := ui.NewTesterWith(func(c *ui.Context) {
			app.renderTerminalCard(c, theme.TokensOf(c), tool)
		}, 900, 700, ui.TesterOptions{Dark: true})
		tt.Frame()
		return tt
	}

	if tt := render(); !tt.HasText("展开命令") {
		t.Fatalf("初始态缺少展开入口; texts: %v", tt.Texts())
	}

	clickTester := render()
	if err := clickTester.Click("展开命令"); err != nil {
		t.Fatalf("点击展开命令失败: %v", err)
	}
	clickTester.Frame()
	if !tool.CommandOpen {
		t.Fatal("点击后 CommandOpen 应为 true")
	}

	after := render()
	if !after.HasText("收起") {
		t.Fatalf("展开后应显示收起; texts: %v", after.Texts())
	}
	if after.HasText("展开命令") {
		t.Fatal("展开后不该同时存在展开命令入口")
	}
}

// TestTerminalCard_CollapsedHeightIndependentOfCommandLength 回归核心：
// 折叠态卡片高度不得随命令变长而增长。
//
// 这正是本次修复的 bug：命令回显区没有任何上限，heredoc 式的长命令
// 会把整张卡片撑成整屏。折叠后 40 行与 200 行命令必须画出同样高的
// 卡片，否则说明 MaxLines 没生效。
func TestTerminalCard_CollapsedHeightIndependentOfCommandLength(t *testing.T) {
	toggleY := func(lines int) float32 {
		app := NewChatApp(nil, nil, nil, nil)
		tool := &ToolDisplayItem{
			ToolCallID: "bash-height",
			ToolName:   "Bash",
			Input:      `{"command":` + mustJSON(t, heredocCommand(lines)) + `}`,
			Output:     "ok\n",
			State:      types.ToolStateCompleted,
			Expanded:   true,
		}
		tt := ui.NewTesterWith(func(c *ui.Context) {
			app.renderTerminalCard(c, theme.TokensOf(c), tool)
		}, 900, 2000, ui.TesterOptions{Dark: true})
		tt.Frame()
		rect, ok := tt.Find("展开命令")
		if !ok {
			t.Fatalf("%d 行命令缺少展开入口; texts: %v", lines, tt.Texts())
		}
		return rect.Y
	}

	short, long := toggleY(40), toggleY(400)
	if diff := long - short; diff > 1 {
		t.Fatalf("折叠卡片高度随命令长度增长: 40 行 y=%v, 400 行 y=%v（差 %v）", short, long, diff)
	}
}

// TestTerminalCard_ExpandedHeightCapped 展开态同样必须有上限：
// 「展开命令」只是让用户在区内滚动看完，不能把整屏铺开。
func TestTerminalCard_ExpandedHeightCapped(t *testing.T) {
	heightFor := func(lines int) float32 {
		app := NewChatApp(nil, nil, nil, nil)
		tool := &ToolDisplayItem{
			ToolCallID:  "bash-expanded-height",
			ToolName:    "Bash",
			Input:       `{"command":` + mustJSON(t, heredocCommand(lines)) + `}`,
			Output:      "ok\n",
			State:       types.ToolStateCompleted,
			Expanded:    true,
			CommandOpen: true,
		}
		var cardBottom float32
		tt := ui.NewTesterWith(func(c *ui.Context) {
			app.renderTerminalCard(c, theme.TokensOf(c), tool)
		}, 900, 2000, ui.TesterOptions{Dark: true})
		tt.Frame()
		rect, ok := tt.Find("收起")
		if !ok {
			t.Fatalf("%d 行命令缺少收起入口; texts: %v", lines, tt.Texts())
		}
		cardBottom = rect.Y
		return cardBottom
	}

	short, long := heightFor(40), heightFor(400)
	if diff := long - short; diff > 1 {
		t.Fatalf("展开态高度随命令长度增长: 40 行 y=%v, 400 行 y=%v（差 %v）", short, long, diff)
	}
}
