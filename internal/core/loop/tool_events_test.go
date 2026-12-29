package loop

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/builtin"
)

// TestTurnLoop_EmitsToolLifecycleEvents 验证工具生命周期回调：
//  1. 每个 ToolCall 在真正执行前先发 start，执行后发 end；
//  2. end 能拿到输出与错误标记，顺序与调用一一对应；
//  3. 没有工具调用的轮次不会凭空产生事件。
//
// 背景：UI 之前只能在整轮结束后从历史回填工具卡，执行期间完全不可见；
// loop 新增的 OnToolStart/OnToolEnd 是这条链路的唯一事件源头。
func TestTurnLoop_EmitsToolLifecycleEvents(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "zcode-loop-events-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	target := filepath.Join(tmpDir, "note.txt")

	reg := tools.NewRegistry()
	_ = reg.Register(&builtin.WriteTool{})

	mock := &mockModelClient{
		steps: []*ModelStepResponse{
			{
				ToolCalls: []types.ModelToolCall{
					{
						ID:   "call_write_note",
						Name: "write",
						Input: RawJSON(map[string]string{
							"file_path": target,
							"content":   "hello tool events",
						}),
					},
				},
			},
			{Text: "done"},
		},
	}

	var mu sync.Mutex
	var events []string
	record := func(s string) {
		mu.Lock()
		events = append(events, s)
		mu.Unlock()
	}

	l := NewTurnLoop(reg, mock, TurnLoopOptions{
		MaxSteps: 5,
		OnToolStart: func(ev ToolEvent) {
			record("start:" + ev.CallID + ":" + ev.Name)
		},
		OnToolEnd: func(ev ToolEvent) {
			failed := "false"
			if ev.Err != nil {
				failed = "true"
			}
			record("end:" + ev.CallID + ":failed=" + failed + ":hasOutput=" + boolWord(ev.Output != ""))
		},
	})

	if _, err := l.ExecuteTurn(context.Background(), "write a note", nil); err != nil {
		t.Fatalf("ExecuteTurn failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()

	if len(events) != 2 {
		t.Fatalf("want exactly 2 lifecycle events, got %d: %v", len(events), events)
	}
	if events[0] != "start:call_write_note:write" {
		t.Errorf("first event = %q, want start of call_write_note", events[0])
	}
	if !strings.HasPrefix(events[1], "end:call_write_note:failed=false") {
		t.Errorf("second event = %q, want successful end of call_write_note", events[1])
	}
	if !strings.HasSuffix(events[1], "hasOutput=true") {
		t.Errorf("second event = %q, want write tool output attached", events[1])
	}
}

// TestTurnLoop_NoToolEventsWithoutToolCalls 普通纯文本轮次不应产生工具事件。
func TestTurnLoop_NoToolEventsWithoutToolCalls(t *testing.T) {
	reg := tools.NewRegistry()
	mock := &mockModelClient{steps: []*ModelStepResponse{{Text: "plain answer"}}}

	called := 0
	l := NewTurnLoop(reg, mock, TurnLoopOptions{
		MaxSteps:    3,
		OnToolStart: func(ToolEvent) { called++ },
		OnToolEnd:   func(ToolEvent) { called++ },
	})

	if _, err := l.ExecuteTurn(context.Background(), "hi", nil); err != nil {
		t.Fatalf("ExecuteTurn failed: %v", err)
	}
	if called != 0 {
		t.Errorf("want no tool events, got %d", called)
	}
}

func boolWord(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

// artifactTool 在工具执行里登记产物，验证 loop 把它带到事件与 tool 消息上。
type artifactTool struct{}

func (artifactTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{Name: "screenshot", ReadOnly: true, ConcurrentSafe: true}
}

func (artifactTool) Execute(ctx context.Context, input json.RawMessage) (string, error) {
	tools.AddArtifact(ctx, types.ToolArtifact{Kind: "image", Path: "/tmp/shot.png", Label: "shot"})
	return "saved screenshot", nil
}

func TestTurnLoop_PropagatesToolArtifacts(t *testing.T) {
	reg := tools.NewRegistry()
	if err := reg.Register(artifactTool{}); err != nil {
		t.Fatalf("register tool: %v", err)
	}
	mock := &mockModelClient{steps: []*ModelStepResponse{
		{ToolCalls: []types.ModelToolCall{{ID: "c1", Name: "screenshot", Input: RawJSON(map[string]any{})}}},
		{Text: "done"},
	}}

	var got []types.ToolArtifact
	l := NewTurnLoop(reg, mock, TurnLoopOptions{
		MaxSteps: 3,
		OnToolEnd: func(ev ToolEvent) {
			got = append(got, ev.Artifacts...)
		},
	})
	history, err := l.ExecuteTurn(context.Background(), "take a screenshot", nil)
	if err != nil {
		t.Fatalf("ExecuteTurn: %v", err)
	}
	if len(got) != 1 || got[0].Label != "shot" {
		t.Fatalf("tool event artifacts = %+v", got)
	}

	var toolMsg *types.ModelMessage
	for i := range history {
		if history[i].Role == types.RoleTool && history[i].ToolCallID == "c1" {
			toolMsg = &history[i]
		}
	}
	if toolMsg == nil {
		t.Fatal("tool result message not found")
	}
	if len(toolMsg.Artifacts) != 1 || toolMsg.Artifacts[0].Path != "/tmp/shot.png" {
		t.Fatalf("tool message artifacts = %+v", toolMsg.Artifacts)
	}
}

// testPNGBytes 返回一张合法的 1×1 PNG。
// buildToolImageMessage 现在会先解码再压到模型预算内，假字节会被跳过。
func testPNGBytes(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatalf("png encode: %v", err)
	}
	return buf.Bytes()
}

// TestBuildToolImageMessage 验证图片回灌是合成 user 消息、带上限、不塞进 tool_result。
func TestBuildToolImageMessage(t *testing.T) {
	dir := t.TempDir()
	makePNG := func(name string, payload []byte) types.ToolArtifact {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, payload, 0o644); err != nil {
			t.Fatalf("write png: %v", err)
		}
		return types.ToolArtifact{ID: name, Kind: "image", Path: path, MIME: "image/png", Name: name}
	}

	pngBytes := testPNGBytes(t)
	msg, ok := buildToolImageMessage("screenshot", []types.ToolArtifact{
		makePNG("a.png", pngBytes),
		makePNG("b.png", pngBytes),
		makePNG("c.png", pngBytes),
	})
	if !ok {
		t.Fatal("expected an image message")
	}
	if !msg.Synthetic || msg.Role != types.RoleUser {
		t.Fatalf("image message must be synthetic user, got %+v", msg)
	}
	if len(msg.Content.Blocks) != 1+maxToolImagesPerCall {
		t.Fatalf("blocks = %d, want text + %d images", len(msg.Content.Blocks), maxToolImagesPerCall)
	}
	if msg.Content.Blocks[1].Type != types.BlockImage || !strings.HasPrefix(msg.Content.Blocks[1].DataURL, "data:image/png;base64,") {
		t.Fatalf("unexpected image block: %+v", msg.Content.Blocks[1])
	}

	if _, ok := buildToolImageMessage("screenshot", nil); ok {
		t.Fatal("no artifacts must not produce an image message")
	}
}

// TestTurnLoop_InjectsImagesAfterWholeToolBatch 验证图片消息在整批 tool 结果之后，
// 且只在模型支持视觉时注入（OpenAI 要求同批 tool 消息连续）。
func TestTurnLoop_InjectsImagesAfterWholeToolBatch(t *testing.T) {
	dir := t.TempDir()
	// 用真实落盘文件，buildToolImageMessage 会读取。
	// artifactTool 固定写 /tmp/shot.png，这里替换成临时文件路径的包装工具。
	reg := tools.NewRegistry()
	for _, name := range []string{"shot_one", "shot_two"} {
		if err := reg.Register(fileTool{t: t, name: name, path: filepath.Join(dir, name+".png")}); err != nil {
			t.Fatalf("register: %v", err)
		}
	}
	mock := &mockModelClient{steps: []*ModelStepResponse{
		{ToolCalls: []types.ModelToolCall{
			{ID: "c1", Name: "shot_one", Input: RawJSON(map[string]any{})},
			{ID: "c2", Name: "shot_two", Input: RawJSON(map[string]any{})},
		}},
		{Text: "done"},
	}}
	l := NewTurnLoop(reg, mock, TurnLoopOptions{MaxSteps: 3, ToolImages: true})
	history, err := l.ExecuteTurn(context.Background(), "two shots", nil)
	if err != nil {
		t.Fatalf("ExecuteTurn: %v", err)
	}

	var toolIdx []int
	imageIdx := -1
	for i, m := range history {
		if m.Role == types.RoleTool {
			toolIdx = append(toolIdx, i)
		}
		// 日期/指令等公告也是 synthetic，靠 Blocks 区分真正的图片回灌消息。
		if m.Role == types.RoleUser && m.Synthetic && len(m.Content.Blocks) > 0 {
			imageIdx = i
			if m.Content.Blocks[0].Type != types.BlockText {
				t.Fatalf("synthetic image message blocks = %+v", m.Content.Blocks)
			}
		}
	}
	if len(toolIdx) != 2 {
		t.Fatalf("tool messages = %d, want 2", len(toolIdx))
	}
	if imageIdx == -1 {
		t.Fatal("synthetic image message not injected")
	}
	if imageIdx <= toolIdx[1] {
		t.Fatalf("synthetic message at %d must come after both tool messages %v", imageIdx, toolIdx)
	}
}

type fileTool struct {
	t    *testing.T
	name string
	path string
}

func (f fileTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{Name: f.name, ReadOnly: true, ConcurrentSafe: true}
}

func (f fileTool) Execute(ctx context.Context, input json.RawMessage) (string, error) {
	if err := os.WriteFile(f.path, testPNGBytes(f.t), 0o644); err != nil {
		return "", err
	}
	tools.AddArtifact(ctx, types.ToolArtifact{Kind: "image", Path: f.path, MIME: "image/png", Label: f.name})
	return "ok", nil
}
