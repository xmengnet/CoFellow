package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	agentservice "liyp.cc/cofellow/internal/agent/service"
	"liyp.cc/cofellow/internal/core/subagent"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// 本文件回归「子智能体结束后不消失、且跨越会话切换仍能看到结果」两条口径：
//   - ListSubagents 目录回填到 Agent 卡（终态 + 摘要），对齐原版 findToolRow；
//   - 活跃胶囊保留本轮已结束的子代理，点开仍能看详情（不再是结束即消失）。

// TestApplySubagentDirectoryBackfillsTerminalStatus 验证冷加载后目录把
// 「launched in background」的卡补成完成终态并带上结果摘要。
func TestApplySubagentDirectoryBackfillsTerminalStatus(t *testing.T) {
	app := newSubagentTestApp(t)
	card := app.Messages[1].Tools[0]
	// 冷加载后的真实形态：后台启动，只有「launched in background」回执，没有进度。
	card.Output = "Subagent [agent_x] (explore) launched in background.\n查看输出: /tmp/x.json"
	card.Subagent = nil

	app.applySubagentDirectoryLocked([]agentservice.SubagentSummary{{
		AgentID:          "agent_x",
		ParentToolCallID: "call_agent_1",
		SubagentType:     "explore",
		Title:            "扫描数据库依赖",
		Status:           string(subagent.StatusCompleted),
		Summary:          "未发现 modernc.org/sqlite 依赖",
	}})

	if card.Subagent == nil {
		t.Fatal("directory backfill must create Subagent progress")
	}
	if card.Subagent.Status != string(subagent.StatusCompleted) {
		t.Fatalf("status = %q, want completed", card.Subagent.Status)
	}
	if card.Subagent.Summary != "未发现 modernc.org/sqlite 依赖" {
		t.Fatalf("summary = %q, want the persisted result summary", card.Subagent.Summary)
	}
	if card.Subagent.Type != "explore" {
		t.Fatalf("type = %q, want explore", card.Subagent.Type)
	}
}

// TestApplySubagentDirectoryBackfillsFailed 验证失败终态与失败原因也会回填。
func TestApplySubagentDirectoryBackfillsFailed(t *testing.T) {
	app := newSubagentTestApp(t)
	card := app.Messages[1].Tools[0]
	card.Subagent = nil

	app.applySubagentDirectoryLocked([]agentservice.SubagentSummary{{
		ParentToolCallID: "call_agent_1",
		Status:           string(subagent.StatusFailed),
		Summary:          "provider timeout",
	}})

	if card.Subagent == nil || card.Subagent.Status != string(subagent.StatusFailed) {
		t.Fatalf("failed subagent must be marked failed, got %+v", card.Subagent)
	}
	if card.Subagent.Summary != "provider timeout" {
		t.Fatalf("summary = %q, want failure reason", card.Subagent.Summary)
	}
}

// TestActivityCapsuleKeepsEndedSubagent 验证本轮已结束的子代理让胶囊继续保留
// （显示「子智能体 N」而非「活跃中」），详情里能点开、且没有停止入口。
func TestActivityCapsuleKeepsEndedSubagent(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.CurrentSession = &session.Session{ID: "sess_ended"}
	app.Messages = []*ChatMessageItem{{
		ID:   1,
		Role: types.RoleAssistant,
		Done: true,
		Tools: []*ToolDisplayItem{{
			ToolCallID: "call_agent_done",
			ToolName:   "Agent",
			State:      types.ToolStateCompleted,
			// 后台启动回执：胶囊保留的正是这类「异步结算」的子代理。
			Output: "Subagent [agent_done] (explore) launched in background.",
			Subagent: &SubagentProgress{
				AgentID:     "agent_done",
				Type:        "explore",
				Description: "扫描依赖",
				Status:      string(subagent.StatusCompleted),
				Summary:     "未发现 modernc.org/sqlite",
			},
		}},
	}}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()

	// 没有运行中的任务，但本轮有已结束的子代理：胶囊必须是「子智能体」而不是消失。
	if _, ok := tt.Find("活跃中"); ok {
		t.Fatalf("no task is running; capsule must not claim 「活跃中」")
	}
	if _, ok := tt.Find("子智能体"); !ok {
		t.Fatalf("capsule must stay for the ended subagent of this turn")
	}

	if err := tt.Click("子智能体"); err != nil {
		t.Fatalf("click ended-subagent capsule: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("查看子代理详情"); !ok {
		t.Fatalf("ended subagent must remain inspectable in the capsule details")
	}
	// 已结束的子代理不应再出现停止入口。
	row, ok := tt.Find("查看子代理详情")
	if !ok {
		t.Fatal("expected the ended subagent row")
	}
	tt.Move(row.X+row.W/2, row.Y+row.H/2)
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("停止子代理"); ok {
		t.Errorf("an ended subagent must not offer a stop control")
	}
}

// TestActivityCapsuleDropsEndedAfterNextTurn 验证「保留到下次发送边界」：
// 本轮已结束的后台子代理先保留在胶囊里，出现新的真实用户提问后退出。
func TestActivityCapsuleDropsEndedAfterNextTurn(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.CurrentSession = &session.Session{ID: "sess_boundary"}
	app.Messages = []*ChatMessageItem{{
		ID:   1,
		Role: types.RoleAssistant,
		Done: true,
		Tools: []*ToolDisplayItem{{
			ToolCallID: "call_old",
			ToolName:   "Agent",
			State:      types.ToolStateCompleted,
			Output:     "Subagent [agent_old] (explore) launched in background.",
			Subagent: &SubagentProgress{
				AgentID: "agent_old",
				Status:  string(subagent.StatusCompleted),
			},
		}},
	}}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	// 边界前：胶囊保留本轮已结束的子代理。
	if _, ok := tt.Find("子智能体"); !ok {
		t.Fatalf("ended background subagent must stay in the capsule before the next send")
	}

	// 新的真实提问：上一轮的子代理应退出胶囊（结果仍留在 Agent 卡上可点开）。
	app.Messages = append(app.Messages, &ChatMessageItem{
		ID: 2, Role: types.RoleUser, Text: "继续", Done: true,
	})
	tt.Frame()
	if _, ok := tt.Find("子智能体"); ok {
		t.Fatalf("ended subagent from a previous turn must drop out of the capsule")
	}
}

// TestApplySubagentEventFinishedSetsSummary 验证实时 EventFinished 把结果首行
// 写进卡片的结束摘要（成功取报告首行，失败取错误原因）。
func TestApplySubagentEventFinishedSetsSummary(t *testing.T) {
	app := newSubagentTestApp(t)
	app.ApplySubagentEvent(subagent.SubagentEvent{
		Kind:         subagent.EventStarted,
		AgentID:      "agent_x",
		ParentCallID: "call_agent_1",
		Subagent:     subagent.TypeExplore,
		Description:  "扫描数据库依赖",
	})
	app.ApplySubagentEvent(subagent.SubagentEvent{
		Kind:    subagent.EventFinished,
		AgentID: "agent_x",
		Status:  subagent.StatusCompleted,
		Output:  "=== Subagent [agent_x] Report ===\n未发现 modernc.org/sqlite 依赖\n\n细节略。",
	})
	card := app.Messages[1].Tools[0]
	if card.Subagent == nil {
		t.Fatal("finished event must populate Subagent progress")
	}
	if got := card.Subagent.Summary; got != "未发现 modernc.org/sqlite 依赖" {
		t.Fatalf("summary = %q, want first report line", got)
	}
}

// TestSubagentSummaryLine 验证摘要压行：取首个非空行、去列表符号、超长截断。
func TestSubagentSummaryLine(t *testing.T) {
	if got := subagentSummaryLine("\n\n  - 第一行结论  \n第二行"); got != "第一行结论" {
		t.Fatalf("summary = %q, want trimmed first non-empty line", got)
	}
	if got := subagentSummaryLine(""); got != "" {
		t.Fatalf("empty input must yield empty summary, got %q", got)
	}
}
