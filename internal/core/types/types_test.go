package types

import (
	"encoding/json"
	"testing"
)

func TestModelMessageContent_String(t *testing.T) {
	rawJSON := `"Hello, ZCode Agent!"`
	var content ModelMessageContent
	if err := json.Unmarshal([]byte(rawJSON), &content); err != nil {
		t.Fatalf("failed to unmarshal string: %v", err)
	}

	if !content.IsText || content.Text != "Hello, ZCode Agent!" {
		t.Fatalf("expected text content, got isText=%v, text=%q", content.IsText, content.Text)
	}

	data, err := json.Marshal(content)
	if err != nil {
		t.Fatalf("failed to marshal content: %v", err)
	}
	if string(data) != rawJSON {
		t.Fatalf("expected %s, got %s", rawJSON, string(data))
	}
}

func TestModelMessageContent_Blocks(t *testing.T) {
	rawJSON := `[{"type":"reasoning","text":"Analyzing codebase..."},{"type":"text","text":"Here is the solution."}]`
	var content ModelMessageContent
	if err := json.Unmarshal([]byte(rawJSON), &content); err != nil {
		t.Fatalf("failed to unmarshal blocks: %v", err)
	}

	if content.IsText {
		t.Fatalf("expected block content, got isText=true")
	}
	if len(content.Blocks) != 2 {
		t.Fatalf("expected 2 blocks, got %d", len(content.Blocks))
	}
	if content.Blocks[0].Type != BlockReasoning || content.Blocks[0].Text != "Analyzing codebase..." {
		t.Fatalf("unexpected block 0: %+v", content.Blocks[0])
	}
	if content.Blocks[1].Type != BlockText || content.Blocks[1].Text != "Here is the solution." {
		t.Fatalf("unexpected block 1: %+v", content.Blocks[1])
	}

	data, err := json.Marshal(content)
	if err != nil {
		t.Fatalf("failed to marshal content: %v", err)
	}

	// 重新 unmarshal 验证等价性
	var reUnmarshal ModelMessageContent
	if err := json.Unmarshal(data, &reUnmarshal); err != nil {
		t.Fatalf("failed to re-unmarshal: %v", err)
	}
	if len(reUnmarshal.Blocks) != 2 || reUnmarshal.Blocks[0].Type != BlockReasoning {
		t.Fatalf("re-unmarshaled mismatch: %+v", reUnmarshal)
	}
}

func TestModelToolCall_Serialization(t *testing.T) {
	callJSON := `{"id":"call_123","name":"read_file","input":{"path":"main.go"}}`
	var call ModelToolCall
	if err := json.Unmarshal([]byte(callJSON), &call); err != nil {
		t.Fatalf("failed to unmarshal ModelToolCall: %v", err)
	}

	if call.ID != "call_123" || call.Name != "read_file" {
		t.Fatalf("unexpected call fields: %+v", call)
	}

	var inputMap map[string]string
	if err := json.Unmarshal(call.Input, &inputMap); err != nil {
		t.Fatalf("failed to parse call input: %v", err)
	}
	if inputMap["path"] != "main.go" {
		t.Fatalf("expected path 'main.go', got %q", inputMap["path"])
	}
}

func TestToolPart_Lifecycle(t *testing.T) {
	part := ToolPart{
		ID:         "part_001",
		Type:       "tool",
		ToolCallID: "call_123",
		ToolName:   "bash",
		State:      ToolStateRunning,
	}

	if part.State != ToolStateRunning {
		t.Fatalf("expected state running, got %s", part.State)
	}

	part.State = ToolStateCompleted
	part.Output = "build success"
	part.DurationMs = 45

	data, err := json.Marshal(part)
	if err != nil {
		t.Fatalf("failed to marshal ToolPart: %v", err)
	}

	var parsed ToolPart
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("failed to unmarshal ToolPart: %v", err)
	}
	if parsed.State != ToolStateCompleted || parsed.Output != "build success" || parsed.DurationMs != 45 {
		t.Fatalf("unexpected parsed ToolPart: %+v", parsed)
	}
}
