package loop

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/logging"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/builtin"
)

// readLogEvents 读取日志目录里唯一的按天 JSONL，返回已解析的行。
func readLogEvents(t *testing.T, dir string) []map[string]any {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, "cofellow-*.jsonl"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("log files = %v (err=%v), want exactly one", matches, err)
	}
	data, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("invalid log line: %v\n%s", err, line)
		}
		out = append(out, m)
	}
	return out
}

func findEvent(events []map[string]any, name string) map[string]any {
	for _, e := range events {
		if e["event"] == name {
			return e
		}
	}
	return nil
}

type alwaysFailClient struct{}

func (alwaysFailClient) Chat(context.Context, []types.ModelMessage, []tools.ToolMetadata) (*ModelStepResponse, error) {
	return nil, errors.New("provider exploded")
}

// 轮次失败必须在日志里留下错误原文：UI 只展示分类文案，
// turn_usages 又只能按会话查，跨会话排障靠的就是这一行。
func TestTurnLoop_LogsTurnFailureWithError(t *testing.T) {
	dir := t.TempDir()
	closeLog := logging.Init(logging.Options{Dir: dir, Level: logging.LevelInfo})
	defer closeLog()

	tl := NewTurnLoop(tools.NewRegistry(), alwaysFailClient{}, TurnLoopOptions{SystemPrompt: "sys"})
	tl.SetModelInfo("prov", "model-x")
	ctx := tools.ContextWithSession(context.Background(), "sess_log_test")

	if _, err := tl.ExecuteTurn(ctx, "hi", nil); err == nil {
		t.Fatal("expected the turn to fail")
	}

	events := readLogEvents(t, dir)
	started := findEvent(events, "turn.started")
	if started == nil {
		t.Fatal("missing turn.started")
	}
	if started["sessionId"] != "sess_log_test" || started["turnId"] == "" {
		t.Fatalf("turn.started correlation = %+v", started)
	}

	finished := findEvent(events, "turn.finished")
	if finished == nil {
		t.Fatal("missing turn.finished")
	}
	if finished["status"] != "error" || finished["level"] != "error" {
		t.Fatalf("turn.finished = %+v", finished)
	}
	errObj, _ := finished["error"].(map[string]any)
	if errObj == nil || !strings.Contains(errObj["message"].(string), "provider exploded") {
		t.Fatalf("turn.finished error = %+v", errObj)
	}
	if _, ok := finished["durationMs"]; ok {
		if _, isNumber := finished["durationMs"].(float64); !isNumber {
			t.Fatalf("durationMs is not a number: %+v", finished)
		}
	}

	failed := findEvent(events, "model.request.failed")
	if failed == nil {
		t.Fatal("missing model.request.failed")
	}
	if failed["status"] != "failed" {
		t.Fatalf("model.request.failed = %+v", failed)
	}
}

// 模型步骤与工具结算都要有：耗时、模型身份、工具名和 toolCallId 是
// 「这轮为什么慢/为什么错」的最小证据集。
func TestTurnLoop_LogsModelStepAndToolCall(t *testing.T) {
	dir := t.TempDir()
	closeLog := logging.Init(logging.Options{Dir: dir, Level: logging.LevelInfo})
	defer closeLog()

	workDir := t.TempDir()
	target := filepath.Join(workDir, "note.txt")

	reg := tools.NewRegistry()
	if err := reg.Register(&builtin.WriteTool{}); err != nil {
		t.Fatalf("register write: %v", err)
	}
	client := &mockModelClient{steps: []*ModelStepResponse{
		{
			ToolCalls: []types.ModelToolCall{{
				ID:    "call_write",
				Name:  "write",
				Input: RawJSON(map[string]string{"file_path": target, "content": "hi"}),
			}},
			Usage: &types.TokenUsage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15},
		},
		{
			Text:  "done",
			Usage: &types.TokenUsage{PromptTokens: 12, CompletionTokens: 3, TotalTokens: 15},
		},
	}}
	tl := NewTurnLoop(reg, client, TurnLoopOptions{MaxSteps: 5, SystemPrompt: "sys"})
	tl.SetModelInfo("prov", "model-x")
	ctx := tools.ContextWithSession(context.Background(), "sess_tool_log")

	if _, err := tl.ExecuteTurn(ctx, "run", nil); err != nil {
		t.Fatalf("execute turn: %v", err)
	}

	events := readLogEvents(t, dir)
	var modelSteps int
	for _, e := range events {
		if e["event"] == "model.request.completed" {
			modelSteps++
			if e["module"] != "core.loop" || e["status"] != "completed" {
				t.Fatalf("model step = %+v", e)
			}
			ctxMap := e["context"].(map[string]any)
			if ctxMap["providerId"] != "prov" || ctxMap["modelId"] != "model-x" {
				t.Fatalf("model identity = %+v", ctxMap)
			}
			if ctxMap["inputTokens"].(float64) != 10 && ctxMap["inputTokens"].(float64) != 12 {
				t.Fatalf("inputTokens = %v", ctxMap["inputTokens"])
			}
		}
	}
	if modelSteps != 2 {
		t.Fatalf("model.request.completed = %d, want 2", modelSteps)
	}

	tool := findEvent(events, "tool.call.completed")
	if tool == nil {
		t.Fatal("missing tool.call.completed")
	}
	if tool["toolCallId"] != "call_write" || tool["status"] != "completed" {
		t.Fatalf("tool.call.completed = %+v", tool)
	}
	if tool["context"].(map[string]any)["toolName"] != "write" {
		t.Fatalf("toolName = %+v", tool["context"])
	}

	finished := findEvent(events, "turn.finished")
	if finished == nil || finished["status"] != "completed" {
		t.Fatalf("turn.finished = %+v", finished)
	}
	if finished["context"].(map[string]any)["toolCalls"].(float64) != 1 {
		t.Fatalf("turn toolCalls = %+v", finished["context"])
	}
}

// 工具失败按 warn 落盘（模型自纠偏是常态，不该刷成 error），
// 但错误原文必须保留。
func TestTurnLoop_LogsToolFailure(t *testing.T) {
	dir := t.TempDir()
	closeLog := logging.Init(logging.Options{Dir: dir, Level: logging.LevelInfo})
	defer closeLog()

	reg := tools.NewRegistry()
	if err := reg.Register(&builtin.WriteTool{}); err != nil {
		t.Fatalf("register write: %v", err)
	}
	client := &mockModelClient{steps: []*ModelStepResponse{
		{
			// 缺 file_path：工具必然报错。
			ToolCalls: []types.ModelToolCall{{
				ID:    "call_bad",
				Name:  "write",
				Input: RawJSON(map[string]string{"content": "hi"}),
			}},
		},
		{Text: "recovered"},
	}}
	tl := NewTurnLoop(reg, client, TurnLoopOptions{MaxSteps: 5, SystemPrompt: "sys"})
	tl.SetModelInfo("prov", "model-x")

	if _, err := tl.ExecuteTurn(context.Background(), "run", nil); err != nil {
		t.Fatalf("execute turn: %v", err)
	}

	failed := findEvent(readLogEvents(t, dir), "tool.call.failed")
	if failed == nil {
		t.Fatal("missing tool.call.failed")
	}
	if failed["level"] != "warn" || failed["status"] != "failed" {
		t.Fatalf("tool.call.failed = %+v", failed)
	}
	if failed["error"] == nil {
		t.Fatalf("tool.call.failed must carry the error: %+v", failed)
	}
}

// 步数软提醒只插一次，但触发的事实必须落日志（判断长任务/死循环）。
func TestTurnLoop_LogsStepLimitReminder(t *testing.T) {
	dir := t.TempDir()
	closeLog := logging.Init(logging.Options{Dir: dir, Level: logging.LevelInfo})
	defer closeLog()

	workDir := t.TempDir()
	write := func(id, name string) *ModelStepResponse {
		return &ModelStepResponse{ToolCalls: []types.ModelToolCall{{
			ID:    id,
			Name:  "write",
			Input: RawJSON(map[string]string{"file_path": filepath.Join(workDir, name), "content": "x"}),
		}}}
	}
	reg := tools.NewRegistry()
	if err := reg.Register(&builtin.WriteTool{}); err != nil {
		t.Fatalf("register write: %v", err)
	}
	client := &mockModelClient{steps: []*ModelStepResponse{
		write("c1", "a.txt"),
		write("c2", "b.txt"),
		{Text: "done"},
	}}
	tl := NewTurnLoop(reg, client, TurnLoopOptions{MaxSteps: 1, SystemPrompt: "sys"})

	if _, err := tl.ExecuteTurn(context.Background(), "run", nil); err != nil {
		t.Fatalf("execute turn: %v", err)
	}

	events := readLogEvents(t, dir)
	limit := findEvent(events, "step.limit")
	if limit == nil {
		t.Fatal("missing step.limit")
	}
	if limit["context"].(map[string]any)["threshold"].(float64) != 1 {
		t.Fatalf("step.limit = %+v", limit)
	}
	var count int
	for _, e := range events {
		if e["event"] == "step.limit" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("step.limit logged %d times, want once", count)
	}
}
