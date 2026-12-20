package ui

// queued_turn_file_changes_test.go：排队自动续发时「本轮文件摘要」的归属回归。
//
// 用户报障：排队消息自动发送后，上一轮的文件修改摘要出现在自动回复下面。
// 文件摘要必须按「本轮 user 消息之后」切分，不能把上一轮的工具调用算进来。

import (
	"context"
	"sync"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// fileChangeTurnRunner 第一轮写 a.go，第二轮只读 b.go（不产生文件变更）。
type fileChangeTurnRunner struct {
	mockSteerRunner
	mu      sync.Mutex
	started []string
	gates   map[string]chan struct{}
}

func (r *fileChangeTurnRunner) ExecuteTurnWithContent(ctx context.Context, content types.ModelMessageContent, history []types.ModelMessage) ([]types.ModelMessage, error) {
	text := content.PlainText()
	r.mu.Lock()
	r.started = append(r.started, text)
	gate := r.gates[text]
	r.mu.Unlock()

	turnID := types.TurnIDFromContext(ctx)
	if turnID == "" {
		turnID = "test-turn"
	}
	types.EmitTurnEventFor(ctx, turnID, types.EventTurnStarted, types.TurnStartedPayload{})
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return history, ctx.Err()
		}
	}

	switch text {
	case "first":
		callID := "call_write_a"
		history = append(history,
			types.ModelMessage{
				Role:    types.RoleAssistant,
				Content: types.NewTextContent(""),
				ToolCalls: []types.ModelToolCall{{
					ID:    callID,
					Name:  "write",
					Input: []byte(`{"file_path":"a.go","content":"package a"}`),
				}},
			},
			types.ModelMessage{
				Role:       types.RoleTool,
				ToolCallID: callID,
				Content:    types.NewTextContent("File successfully written"),
			},
			types.ModelMessage{Role: types.RoleAssistant, Content: types.NewTextContent("done first")},
		)
	case "second":
		callID := "call_read_b"
		history = append(history,
			types.ModelMessage{
				Role:    types.RoleAssistant,
				Content: types.NewTextContent(""),
				ToolCalls: []types.ModelToolCall{{
					ID:    callID,
					Name:  "read",
					Input: []byte(`{"file_path":"b.go"}`),
				}},
			},
			types.ModelMessage{
				Role:       types.RoleTool,
				ToolCallID: callID,
				Content:    types.NewTextContent("package b"),
			},
			types.ModelMessage{Role: types.RoleAssistant, Content: types.NewTextContent("done second")},
		)
	}
	types.EmitTurnEventFor(ctx, turnID, types.EventTurnFinished, types.TurnFinishedPayload{Status: "completed"})
	return history, nil
}

func (r *fileChangeTurnRunner) startedTexts() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.started...)
}

func waitFileChangeRunnerText(t *testing.T, runner *fileChangeTurnRunner, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, got := range runner.startedTexts() {
			if got == want {
				return
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("runner did not start %q; started=%v", want, runner.startedTexts())
}

// 排队自动续发后，两轮各自的文件摘要必须按本轮切分：
// 第一轮只有 a.go，第二轮（只读）没有文件变更。
func TestQueuedTurnFileChangesStayWithTheirTurn(t *testing.T) {
	withTempHome(t)
	runner := &fileChangeTurnRunner{gates: map[string]chan struct{}{
		"first": make(chan struct{}),
	}}
	disp := &testUIDispatcher{}
	app := NewChatApp(runner, nil, nil, disp.Post)
	app.Draft = false
	sess := &session.Session{ID: "sess_queued_files"}
	app.CurrentSession = sess

	app.SubmitPrompt("first")
	app.SubmitPrompt("second")

	close(runner.gates["first"])
	waitFileChangeRunnerText(t, runner, "second")
	waitForTurnIdlePumping(t, app, disp.Drain)

	app.mu.Lock()
	msgs := append([]*ChatMessageItem(nil), app.Messages...)
	app.mu.Unlock()

	var firstAssist, secondAssist *ChatMessageItem
	for _, m := range msgs {
		if m.Role != types.RoleAssistant {
			continue
		}
		if firstAssist == nil {
			firstAssist = m
		} else {
			secondAssist = m
		}
	}
	if firstAssist == nil || secondAssist == nil {
		t.Fatalf("expected two assistant messages, got %d", len(msgs))
	}
	if len(firstAssist.FileChanges) != 1 || firstAssist.FileChanges[0].FileName != "a.go" {
		t.Fatalf("first turn file changes = %+v, want a.go", firstAssist.FileChanges)
	}
	if len(secondAssist.FileChanges) != 0 {
		t.Fatalf("second turn must not inherit previous file changes: %+v", secondAssist.FileChanges)
	}

	// 顺序：第一轮 assistant 必须在排队 user 气泡之前，文件摘要才落在上一轮末尾。
	firstAssistIdx, secondUserIdx := -1, -1
	for i, m := range msgs {
		if m == firstAssist {
			firstAssistIdx = i
		}
		if m.Role == types.RoleUser && m.Text == "second" {
			secondUserIdx = i
		}
	}
	if firstAssistIdx < 0 || secondUserIdx < 0 || firstAssistIdx > secondUserIdx {
		t.Fatalf("message order wrong: firstAssist=%d secondUser=%d", firstAssistIdx, secondUserIdx)
	}
}
