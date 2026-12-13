package subagent

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// workspaceProbeTool 记录执行时 ctx 里的工作区，用来验证续跑没有回落到
// Manager 的全局 workspacePath。
type workspaceProbeTool struct {
	mu   sync.Mutex
	seen []string
}

func (p *workspaceProbeTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{Name: "wsprobe", ReadOnly: true, ConcurrentSafe: true}
}

func (p *workspaceProbeTool) Execute(ctx context.Context, _ json.RawMessage) (string, error) {
	p.mu.Lock()
	p.seen = append(p.seen, tools.WorkspaceFromContext(ctx))
	p.mu.Unlock()
	return "ok", nil
}

func (p *workspaceProbeTool) lastWorkspace() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.seen) == 0 {
		return ""
	}
	return p.seen[len(p.seen)-1]
}

func probeSpec() SubagentSpec {
	return SubagentSpec{
		Type:         "ws-probe",
		Name:         "ws-probe",
		Description:  "记录工作区的子代理",
		Enabled:      true,
		AllowedTools: []string{"wsprobe"},
	}
}

// TestSendMessage_ResumeKeepsOriginalWorkspace 回归：forced 续跑必须继续使用
// 实例派生时的 WorkspacePath，而不是 Manager 当前活动的全局工作区。
func TestSendMessage_ResumeKeepsOriginalWorkspace(t *testing.T) {
	originalWs := t.TempDir()
	otherWs := t.TempDir()

	probe := &workspaceProbeTool{}
	base := tools.NewRegistry()
	if err := base.Register(probe); err != nil {
		t.Fatalf("register probe: %v", err)
	}

	var mu sync.Mutex
	calls := 0
	model := &mockModelClient{chatFunc: func(context.Context, []types.ModelMessage, []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		switch calls {
		case 1:
			return &loop.ModelStepResponse{Text: "initial done"}, nil
		case 2:
			return &loop.ModelStepResponse{ToolCalls: []types.ModelToolCall{{
				ID:    "probe_1",
				Name:  "wsprobe",
				Input: json.RawMessage(`{}`),
			}}}, nil
		default:
			return &loop.ModelStepResponse{Text: "resumed done"}, nil
		}
	}}

	mgr := NewManager(base, model)
	mgr.RegisterSpec(probeSpec())

	inst, err := mgr.Spawn(context.Background(), SpawnOptions{
		Description:   "probe",
		Prompt:        "first",
		SubagentType:  "ws-probe",
		WorkspacePath: originalWs,
		ProjectRoot:   originalWs,
	})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}

	// 模拟用户切到另一个项目：Manager 的全局绑定变了。
	mgr.SetWorkspacePath(otherWs)

	if _, err := mgr.SendMessage(context.Background(), inst.ID, "follow up"); err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if got := probe.lastWorkspace(); got != originalWs {
		t.Fatalf("resume ran in workspace %q, want original %q", got, originalWs)
	}
}

// TestSendMessage_ColdResumeKeepsOriginalWorkspace 冷恢复也要从子会话元数据
// 恢复 WorkspacePath/ProjectRoot，不能回落到全局绑定。
func TestSendMessage_ColdResumeKeepsOriginalWorkspace(t *testing.T) {
	originalWs := t.TempDir()
	otherWs := t.TempDir()

	probe := &workspaceProbeTool{}
	base := tools.NewRegistry()
	if err := base.Register(probe); err != nil {
		t.Fatalf("register probe: %v", err)
	}

	var mu sync.Mutex
	calls := 0
	model := &mockModelClient{chatFunc: func(context.Context, []types.ModelMessage, []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		if calls == 1 {
			return &loop.ModelStepResponse{ToolCalls: []types.ModelToolCall{{
				ID:    "probe_cold",
				Name:  "wsprobe",
				Input: json.RawMessage(`{}`),
			}}}, nil
		}
		return &loop.ModelStepResponse{Text: "cold resumed"}, nil
	}}

	mgr := NewManager(base, model)
	mgr.RegisterSpec(probeSpec())
	mgr.SetWorkspacePath(otherWs)
	mgr.SetSessionLoader(fakeColdLoader{ok: true, cold: ColdSubagent{
		SessionID:     "sess_cold_ws",
		AgentID:       "agent_cold_ws",
		SubagentType:  "ws-probe",
		Description:   "cold probe",
		WorkspacePath: originalWs,
		ProjectRoot:   originalWs,
		Status:        StatusCompleted,
		History: []types.ModelMessage{
			{Role: types.RoleUser, Content: types.NewTextContent("first")},
			{Role: types.RoleAssistant, Content: types.NewTextContent("initial done")},
		},
	}})

	if _, err := mgr.SendMessage(context.Background(), "agent_cold_ws", "follow up"); err != nil {
		t.Fatalf("cold SendMessage: %v", err)
	}
	if got := probe.lastWorkspace(); got != originalWs {
		t.Fatalf("cold resume ran in workspace %q, want original %q", got, originalWs)
	}
}

// TestSendMessage_ResumeRejectsMissingOrDisabledSpec 续跑必须和 Spawn 一样
// 校验规格；零值 spec 会丢工具白名单与 permissionMode 收紧。
func TestSendMessage_ResumeRejectsMissingOrDisabledSpec(t *testing.T) {
	model := &mockModelClient{chatFunc: func(context.Context, []types.ModelMessage, []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
		return &loop.ModelStepResponse{Text: "done"}, nil
	}}
	mgr := NewManager(tools.NewRegistry(), model)
	mgr.RegisterSpec(SubagentSpec{
		Type:        "resume-check",
		Name:        "resume-check",
		Description: "校验续跑规格",
		Enabled:     true,
	})

	inst, err := mgr.Spawn(context.Background(), SpawnOptions{
		Description:  "resume check",
		Prompt:       "first",
		SubagentType: "resume-check",
	})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}

	// 停用后拒绝续跑。
	mgr.RegisterSpec(SubagentSpec{Type: "resume-check", Name: "resume-check", Enabled: false})
	if _, err := mgr.SendMessage(context.Background(), inst.ID, "again"); err == nil ||
		!strings.Contains(err.Error(), "disabled") {
		t.Fatalf("disabled spec should reject resume, got: %v", err)
	}

	// 删除后同样拒绝。
	mgr.mu.Lock()
	delete(mgr.specs, "resume-check")
	mgr.projectSpecs = nil
	mgr.mu.Unlock()
	if _, err := mgr.SendMessage(context.Background(), inst.ID, "again"); err == nil ||
		!strings.Contains(err.Error(), "no longer available") {
		t.Fatalf("missing spec should reject resume, got: %v", err)
	}
}
