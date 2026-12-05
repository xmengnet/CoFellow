package permission

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/tools"
)

func testMeta(name string, readOnly bool) tools.ToolMetadata {
	return tools.ToolMetadata{Name: name, ReadOnly: readOnly}
}

func testRequest(name string, readOnly bool, input map[string]string) Request {
	raw, _ := json.Marshal(input)
	return Request{ToolName: name, Input: raw, Meta: testMeta(name, readOnly)}
}

func testRisk(tool string, input json.RawMessage) Risk {
	if tool != "bash" {
		return RiskNormal
	}
	var in struct {
		Command string `json:"command"`
	}
	_ = json.Unmarshal(input, &in)
	switch {
	case strings.HasPrefix(in.Command, "boom"):
		return RiskDestructive
	case strings.HasPrefix(in.Command, "danger"):
		return RiskDangerous
	default:
		return RiskNormal
	}
}

func mustKind(t *testing.T, s *Service, req Request, want Kind) {
	t.Helper()
	got, err := s.Check(context.Background(), req)
	if err != nil {
		t.Fatalf("Check(%s) failed: %v", req.ToolName, err)
	}
	if got.Kind != want {
		t.Fatalf("Check(%s) = %s (%s), want %s", req.ToolName, got.Kind, got.Reason, want)
	}
}

func TestService_ModeMatrix(t *testing.T) {
	readReq := testRequest("read", true, map[string]string{"file_path": "a.go"})
	writeReq := testRequest("write", false, map[string]string{"file_path": "a.go"})
	bashNormal := testRequest("bash", false, map[string]string{"command": "ls"})
	bashDanger := testRequest("bash", false, map[string]string{"command": "danger"})
	bashBoom := testRequest("bash", false, map[string]string{"command": "boom"})
	agentReq := testRequest("Agent", false, map[string]string{"prompt": "x"})

	cases := []struct {
		mode Mode
		req  Request
		want Kind
	}{
		{ModeYolo, readReq, Allow},
		{ModeYolo, writeReq, Allow},
		{ModeYolo, bashDanger, Allow},
		{ModeYolo, bashBoom, Deny},

		{ModeGuarded, readReq, Allow},
		{ModeGuarded, writeReq, Ask},
		{ModeGuarded, bashNormal, Allow},
		{ModeGuarded, bashDanger, Ask},
		{ModeGuarded, bashBoom, Ask},
		{ModeGuarded, agentReq, Ask},

		{ModeBuild, readReq, Allow},
		{ModeBuild, bashNormal, Allow},
		{ModeBuild, writeReq, Ask},
		{ModeBuild, bashDanger, Ask},
		{ModeBuild, bashBoom, Deny},

		{ModeEdit, readReq, Allow},
		{ModeEdit, writeReq, Allow},
		{ModeEdit, bashNormal, Allow},
		{ModeEdit, bashDanger, Ask},
		{ModeEdit, bashBoom, Deny},
		{ModeEdit, agentReq, Ask},
	}

	for _, tc := range cases {
		s := NewService(Options{Mode: tc.mode}, testRisk)
		mustKind(t, s, tc.req, tc.want)
	}
}

// TestService_PlanGateIgnoresPermissionMode 闸门只由计划状态驱动，与档位无关。
// 这是「批准方案后能继续写文件」的前提：批准后 plan.Controller 退出 plan 状态，
// 闸门自动失效，工具回到基础档位判定。若闸门仍读 mode，批准后写操作会被永久拒绝。
func TestService_PlanGateIgnoresPermissionMode(t *testing.T) {
	readReq := testRequest("read", true, map[string]string{"file_path": "a.go"})
	writeReq := testRequest("write", false, map[string]string{"file_path": "a.go"})
	bashDanger := testRequest("bash", false, map[string]string{"command": "danger"})

	for _, mode := range []Mode{ModeBuild, ModeGuarded, ModeYolo} {
		// 计划态：写操作一律被闸门拒绝，档位不得放行。
		s := NewService(Options{Mode: mode}, testRisk)
		s.SetPlanModeProvider(func() bool { return true })
		mustKind(t, s, readReq, Allow)
		mustKind(t, s, writeReq, Deny)
		mustKind(t, s, bashDanger, Deny)

		// 退出计划态（模拟批准后）：同一 Service、同一档位，立即回到档位策略。
		s.SetPlanModeProvider(func() bool { return false })
		switch mode {
		case ModeYolo:
			mustKind(t, s, writeReq, Allow)
			mustKind(t, s, bashDanger, Allow)
		case ModeGuarded:
			// 自主模式：write 不再静默放行，改为询问用户。
			mustKind(t, s, writeReq, Ask)
			mustKind(t, s, bashDanger, Ask)
		case ModeBuild:
			mustKind(t, s, writeReq, Ask)
			mustKind(t, s, bashDanger, Ask)
		}
	}
}

// TestService_PlanGateByRequestFlag 显式 req.PlanMode 仍然可以强制闸门（子代理/测试用）。
func TestService_PlanGateByRequestFlag(t *testing.T) {
	s := NewService(Options{Mode: ModeYolo}, testRisk)
	req := testRequest("write", false, map[string]string{"file_path": "a.go"})
	req.PlanMode = true
	mustKind(t, s, req, Deny)
}

func TestService_PlanGateAllowsPlanTools(t *testing.T) {
	s := NewService(Options{Mode: ModeYolo}, testRisk)
	s.SetPlanModeProvider(func() bool { return true })

	mustKind(t, s, testRequest("ExitPlanMode", false, map[string]string{"plan": "x"}), Allow)
	mustKind(t, s, testRequest("AskUserQuestion", true, map[string]string{"questions": "x"}), Allow)
}

func TestService_HardDenyAndDisallowedTools(t *testing.T) {
	s := NewService(Options{Mode: ModeYolo, DisallowedTools: []string{"read"}}, testRisk)
	mustKind(t, s, testRequest("read", true, map[string]string{"file_path": "a"}), Deny)
	mustKind(t, s, testRequest("bash", false, map[string]string{"command": "boom"}), Deny)
}

func TestService_RequiresUserInteractionAlwaysAsks(t *testing.T) {
	s := NewService(Options{Mode: ModeYolo}, testRisk)
	req := testRequest("ExitPlanMode", false, map[string]string{"plan": "x"})
	req.Meta.RequiresUserInteraction = true
	mustKind(t, s, req, Ask)
}

func TestService_RulePrecedence(t *testing.T) {
	// deny > ask > allow
	s := NewService(Options{
		Mode:  ModeYolo,
		Deny:  []Rule{{Tool: "write", Action: Deny}},
		Ask:   []Rule{{Tool: "write", Action: Ask}},
		Allow: []Rule{{Tool: "write", Action: Allow}},
	}, testRisk)
	mustKind(t, s, testRequest("write", false, map[string]string{"file_path": "a"}), Deny)

	// ask 覆盖 allow
	s = NewService(Options{
		Mode:  ModeYolo,
		Ask:   []Rule{{Tool: "bash", Pattern: "git push", Action: Ask}},
		Allow: []Rule{{Tool: "bash", Action: Allow}},
	}, testRisk)
	mustKind(t, s, testRequest("bash", false, map[string]string{"command": "git push origin main"}), Ask)
	mustKind(t, s, testRequest("bash", false, map[string]string{"command": "ls"}), Allow)
}

func TestService_SessionAlwaysAllow(t *testing.T) {
	s := NewService(Options{Mode: ModeGuarded}, testRisk)
	req := testRequest("bash", false, map[string]string{"command": "danger"})

	d, err := s.Check(context.Background(), req)
	if err != nil || d.Kind != Ask {
		t.Fatalf("expected initial Ask, got %+v err=%v", d, err)
	}

	// 只允许一次：不写入会话授权。
	s.Remember(req, Decision{Kind: Allow, Scope: ScopeOnce})
	mustKind(t, s, req, Ask)

	// 本会话始终允许：同一命令不再询问。
	s.Remember(req, Decision{Kind: Allow, Scope: ScopeSession})
	mustKind(t, s, req, Allow)

	// 不同命令不受影响。
	mustKind(t, s, testRequest("bash", false, map[string]string{"command": "danger2"}), Ask)
}

func TestService_GrantedTools(t *testing.T) {
	s := NewService(Options{Mode: ModeGuarded}, testRisk)
	req := testRequest("bash", false, map[string]string{"command": "danger"})
	mustKind(t, s, req, Ask)

	// 方案批准后的授权按工具名放行（大小写不敏感）。
	s.GrantTools([]string{"Bash"})
	mustKind(t, s, req, Allow)

	// 用户 deny 规则仍然优先于授权。
	denied := NewService(Options{
		Mode: ModeGuarded,
		Deny: []Rule{{Tool: "bash", Action: Deny}},
	}, testRisk)
	denied.GrantTools([]string{"bash"})
	mustKind(t, denied, req, Deny)
}

func TestService_NoPlanProviderUsesRequestFlag(t *testing.T) {
	s := NewService(Options{Mode: ModeYolo}, testRisk)
	req := testRequest("write", false, map[string]string{"file_path": "a"})
	req.PlanMode = true
	mustKind(t, s, req, Deny)
}

func TestParseMode(t *testing.T) {
	if got := ParseMode(""); got != ModeGuarded {
		t.Fatalf("empty mode = %s, want guarded", got)
	}
	if got := ParseMode("unknown"); got != ModeGuarded {
		t.Fatalf("unknown mode = %s, want guarded", got)
	}
	if got := ParseMode("build"); got != ModeBuild {
		t.Fatalf("build mode = %s, want build", got)
	}
}
