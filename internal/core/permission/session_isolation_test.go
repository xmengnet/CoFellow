package permission

import (
	"context"
	"encoding/json"
	"testing"

	"liyp.cc/cofellow/internal/tools"
)

// 会话级授权必须按会话隔离（kernel-ui-decoupling-spec.md §4.1）。
//
// 改造前授权表是 Service 实例级、键只到「工具+参数」：
// A 会话点过「始终允许」，B 会话的同一条命令也会被静默放行。
// 多会话并行后这是安全问题，不只是体验问题。

func bashReq(sessionID, command string) Request {
	input, _ := json.Marshal(map[string]string{"command": command})
	return Request{
		ToolName:  "bash",
		Input:     input,
		Meta:      tools.ToolMetadata{Name: "bash"},
		SessionID: sessionID,
	}
}

func TestSessionAllowIsIsolatedPerSession(t *testing.T) {
	svc := NewService(Options{Mode: ModeBuild}, testRisk)

	reqA := bashReq("sess_a", "danger-build")
	d, err := svc.Check(context.Background(), reqA)
	if err != nil {
		t.Fatalf("check failed: %v", err)
	}
	if d.Kind != Ask {
		t.Fatalf("build mode should ask for a write-ish bash command, got %q", d.Kind)
	}

	// A 会话选择「本会话始终允许」
	svc.Remember(reqA, Decision{Kind: Allow, Scope: ScopeSession})

	// A 会话再次检查 → 直接放行
	if d, _ := svc.Check(context.Background(), bashReq("sess_a", "danger-build")); d.Kind != Allow {
		t.Fatalf("A should be allowed after always-allow, got %q", d.Kind)
	}

	// B 会话的同一条命令 → 必须仍然 Ask，不能继承 A 的授权
	if d, _ := svc.Check(context.Background(), bashReq("sess_b", "danger-build")); d.Kind != Ask {
		t.Fatalf("B must not inherit A's always-allow, got %q (%s)", d.Kind, d.Reason)
	}
}

// 方案批准后的工具授权同样按会话隔离。
func TestGrantToolsIsIsolatedPerSession(t *testing.T) {
	svc := NewService(Options{Mode: ModeBuild}, testRisk)
	svc.GrantToolsFor("sess_a", []string{"write"})

	writeReq := func(sessionID string) Request {
		return Request{
			ToolName:  "write",
			Meta:      tools.ToolMetadata{Name: "write"},
			SessionID: sessionID,
		}
	}

	if d, _ := svc.Check(context.Background(), writeReq("sess_a")); d.Kind != Allow {
		t.Fatalf("A should be allowed by its approved plan, got %q", d.Kind)
	}
	if d, _ := svc.Check(context.Background(), writeReq("sess_b")); d.Kind == Allow {
		t.Fatal("B must not inherit A's plan grants")
	}
}

// 会话回收后授权必须真实失效（同 id 重建不继承）。
func TestRevokeSessionClearsGrants(t *testing.T) {
	svc := NewService(Options{Mode: ModeBuild}, testRisk)
	req := bashReq("sess_a", "danger-build")
	svc.Remember(req, Decision{Kind: Allow, Scope: ScopeSession})
	svc.GrantToolsFor("sess_a", []string{"write"})

	svc.RevokeSession("sess_a")

	if d, _ := svc.Check(context.Background(), bashReq("sess_a", "danger-build")); d.Kind == Allow {
		t.Fatal("always-allow should be gone after revoke")
	}
	if d, _ := svc.Check(context.Background(), Request{ToolName: "write", Meta: tools.ToolMetadata{Name: "write"}, SessionID: "sess_a"}); d.Kind == Allow {
		t.Fatal("plan grants should be gone after revoke")
	}
}

// 无会话归属时退化为改造前的行为（CLI/无头测试）。
func TestEmptySessionKeepsLegacyBehavior(t *testing.T) {
	svc := NewService(Options{Mode: ModeBuild}, testRisk)
	req := bashReq("", "danger-build")
	svc.Remember(req, Decision{Kind: Allow, Scope: ScopeSession})

	if d, _ := svc.Check(context.Background(), bashReq("", "danger-build")); d.Kind != Allow {
		t.Fatalf("no-session always-allow should still work, got %q", d.Kind)
	}
	// 但它不能泄漏到有身份的真实会话。
	if d, _ := svc.Check(context.Background(), bashReq("sess_real", "danger-build")); d.Kind == Allow {
		t.Fatal("anonymous grant must not leak into a real session")
	}
}

// 验证不同会话可拥有不同权限模式且即时独立生效
func TestSessionModeIsIsolatedPerSession(t *testing.T) {
	svc := NewService(Options{Mode: ModeGuarded}, testRisk)

	// 默认都是 Guarded：写命令需确认 Ask
	reqA := bashReq("sess_a", "danger-build")
	reqB := bashReq("sess_b", "danger-build")

	d, _ := svc.Check(context.Background(), reqA)
	if d.Kind != Ask {
		t.Fatalf("sess_a should be Ask by default, got %s", d.Kind)
	}

	// 将 sess_a 设置为 ModeYolo
	svc.SetModeFor("sess_a", ModeYolo)

	// sess_a 立即变为 Allow
	d, _ = svc.Check(context.Background(), reqA)
	if d.Kind != Allow {
		t.Fatalf("sess_a should be Allow in yolo mode, got %s", d.Kind)
	}

	// sess_b 保持不变，仍为 Ask
	d, _ = svc.Check(context.Background(), reqB)
	if d.Kind != Ask {
		t.Fatalf("sess_b should remain Ask, got %s", d.Kind)
	}

	// 回收 sess_a 后重置回全局模式
	svc.RevokeSession("sess_a")
	d, _ = svc.Check(context.Background(), reqA)
	if d.Kind != Ask {
		t.Fatalf("sess_a should revert to global default after revoke, got %s", d.Kind)
	}
}
