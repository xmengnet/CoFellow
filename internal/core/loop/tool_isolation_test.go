package loop

import (
	"context"
	"encoding/json"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// 本文件验证「执行轮工具隔离」在引擎层真的生效（automation-parity-spec §4.6）：
//   - 定时执行轮：CronCreate/Update/Delete 不可见、CronList 与 CronPauseSelf 可见；
//   - 普通用户轮：CronPauseSelf 不可见、Cron 写工具可见；
//   - 闲时执行轮：额外隐藏 OffPeakCreate 与派生类工具。
//
// 可见性是第一层（注册给模型的 schema），执行器兜底拒绝在 automation 包的单测里覆盖。

type toolStub struct{ name string }

func (t toolStub) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{Name: t.name, ReadOnly: true}
}

func (t toolStub) Execute(ctx context.Context, input json.RawMessage) (string, error) {
	return "ok", nil
}

// captureModel 记录每次请求收到的工具清单，用于断言可见性。
type captureModel struct{ seen [][]string }

func (m *captureModel) Chat(ctx context.Context, messages []types.ModelMessage, defs []tools.ToolMetadata) (*ModelStepResponse, error) {
	names := make([]string, 0, len(defs))
	for _, d := range defs {
		names = append(names, d.Name)
	}
	m.seen = append(m.seen, names)
	return &ModelStepResponse{Text: "done"}, nil
}

func newIsolationRegistry(t *testing.T) *tools.Registry {
	t.Helper()
	reg := tools.NewRegistry()
	for _, name := range []string{
		"CronCreate", "CronList", "CronUpdate", "CronDelete", "CronPauseSelf",
		"OffPeakCreate", "OffPeakList", "SendMessage", "Agent",
	} {
		if err := reg.Register(toolStub{name: name}); err != nil {
			t.Fatalf("register %s: %v", name, err)
		}
	}
	return reg
}

func visibleToolsForTurn(t *testing.T, disallowed []string, ctx context.Context) []string {
	t.Helper()
	reg := newIsolationRegistry(t)
	model := &captureModel{}
	opts := TurnLoopOptions{
		WorkspacePath:   t.TempDir(),
		DisallowedTools: disallowed,
	}
	tl := NewTurnLoop(reg, model, opts)
	if _, err := tl.ExecuteTurn(ctx, "hi", nil); err != nil {
		t.Fatalf("turn failed: %v", err)
	}
	if len(model.seen) == 0 {
		t.Fatal("model was never called")
	}
	return model.seen[len(model.seen)-1]
}

func containsName(names []string, want string) bool {
	for _, n := range names {
		if n == want {
			return true
		}
	}
	return false
}

// 定时执行轮：只保留只读 CronList 与自暂停工具，隐藏三个写工具。
func TestAutomationTurnHidesMutationTools(t *testing.T) {
	ctx := tools.ContextWithAutomationID(context.Background(), "auto_1")
	visible := visibleToolsForTurn(t, []string{"CronCreate", "CronUpdate", "CronDelete"}, ctx)

	for _, hidden := range []string{"CronCreate", "CronUpdate", "CronDelete"} {
		if containsName(visible, hidden) {
			t.Fatalf("%s must be hidden in an automation execution turn, got %v", hidden, visible)
		}
	}
	for _, kept := range []string{"CronList", "CronPauseSelf", "OffPeakCreate"} {
		if !containsName(visible, kept) {
			t.Fatalf("%s should stay visible in an automation turn, got %v", kept, visible)
		}
	}
}

// 普通用户轮：CronPauseSelf 必须隐藏（没有可暂停的本轮任务）。
func TestUserTurnHidesCronPauseSelf(t *testing.T) {
	visible := visibleToolsForTurn(t, nil, context.Background())

	if containsName(visible, "CronPauseSelf") {
		t.Fatalf("CronPauseSelf must be hidden in a normal user turn, got %v", visible)
	}
	for _, kept := range []string{"CronCreate", "CronUpdate", "CronDelete", "CronList"} {
		if !containsName(visible, kept) {
			t.Fatalf("%s should be visible in a normal user turn, got %v", kept, visible)
		}
	}
}

// 闲时执行轮：额外隐藏 OffPeakCreate 与派生类工具，防止后台任务自我放大。
func TestOffPeakTurnHidesDerivationTools(t *testing.T) {
	ctx := tools.ContextWithOffPeakID(context.Background(), "offpeak_1")
	visible := visibleToolsForTurn(t, []string{
		"CronCreate", "CronUpdate", "CronDelete",
		"OffPeakCreate", "SendMessage", "Agent",
	}, ctx)

	for _, hidden := range []string{"CronCreate", "CronUpdate", "CronDelete", "OffPeakCreate", "SendMessage", "Agent"} {
		if containsName(visible, hidden) {
			t.Fatalf("%s must be hidden in an off-peak turn, got %v", hidden, visible)
		}
	}
	for _, kept := range []string{"CronList", "OffPeakList"} {
		if !containsName(visible, kept) {
			t.Fatalf("%s should stay visible in an off-peak turn, got %v", kept, visible)
		}
	}
}

// 工具隐藏后执行器也无法解析它：Registry 快照里根本不存在该工具。
func TestHiddenToolsAreNotResolvable(t *testing.T) {
	reg := newIsolationRegistry(t)
	snapshot := reg.For(t.TempDir()).Without("CronCreate", "CronPauseSelf")

	if _, ok := snapshot.Get("CronCreate"); ok {
		t.Fatal("hidden tool must not be resolvable from the turn registry")
	}
	if _, ok := snapshot.Get("CronList"); !ok {
		t.Fatal("kept tool disappeared from the turn registry")
	}
	// 原注册表不受影响（快照隔离）。
	if _, ok := reg.Get("CronCreate"); !ok {
		t.Fatal("Without must not mutate the base registry")
	}
	for _, meta := range snapshot.List() {
		if meta.Name == "CronCreate" {
			t.Fatal("hidden tool leaked into the tool defs list")
		}
	}
}
