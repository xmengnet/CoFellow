package adapter

import (
	"testing"

	"liyp.cc/cofellow/internal/acp"
	"liyp.cc/cofellow/internal/core/permission"
	sessionstore "liyp.cc/cofellow/internal/session"
)

func TestDecisionFromOutcome(t *testing.T) {
	cases := []struct {
		name   string
		out    acp.PermissionOutcome
		kind   permission.Kind
		scope  permission.Scope
		reason string
	}{
		{"允许一次", acp.PermissionOutcome{Outcome: acp.OutcomeSelected, OptionID: optionAllowOnce}, permission.Allow, permission.ScopeOnce, ""},
		{"始终允许", acp.PermissionOutcome{Outcome: acp.OutcomeSelected, OptionID: optionAllowAlways}, permission.Allow, permission.ScopeSession, ""},
		{"拒绝一次", acp.PermissionOutcome{Outcome: acp.OutcomeSelected, OptionID: optionRejectOnce}, permission.Deny, permission.ScopeOnce, "用户拒绝"},
		{"始终拒绝", acp.PermissionOutcome{Outcome: acp.OutcomeSelected, OptionID: optionRejectAlways}, permission.Deny, permission.ScopeSession, "用户拒绝（本会话）"},
		{"客户端取消", acp.PermissionOutcome{Outcome: acp.OutcomeCancelled}, permission.Deny, "", "用户取消了审批"},
		{"未知选项", acp.PermissionOutcome{Outcome: acp.OutcomeSelected, OptionID: "whatever"}, permission.Deny, "", "无法识别的审批选项：whatever"},
	}
	for _, c := range cases {
		got := decisionFromOutcome(c.out)
		if got.Kind != c.kind {
			t.Errorf("%s: Kind = %q，期望 %q", c.name, got.Kind, c.kind)
		}
		if got.Scope != c.scope {
			t.Errorf("%s: Scope = %q，期望 %q", c.name, got.Scope, c.scope)
		}
		if c.reason != "" && got.Reason != c.reason {
			t.Errorf("%s: Reason = %q，期望 %q", c.name, got.Reason, c.reason)
		}
	}
}

func TestDecisionFromOutcome_UnknownOptionIsNeverAllow(t *testing.T) {
	// 规范硬要求：无法识别的结果不得当作批准。
	for _, opt := range []string{"", "allow", "ALLOW-ONCE", "allow_once"} {
		got := decisionFromOutcome(acp.PermissionOutcome{Outcome: acp.OutcomeSelected, OptionID: opt})
		if got.Kind != permission.Deny {
			t.Fatalf("optionId=%q 被当成了 %q，必须拒绝", opt, got.Kind)
		}
	}
}

func TestPermissionOptions_Kinds(t *testing.T) {
	opts := permissionOptions()
	if len(opts) != 4 {
		t.Fatalf("选项数 = %d，期望 4", len(opts))
	}
	want := map[string]string{
		optionAllowOnce:    acp.PermAllowOnce,
		optionAllowAlways:  acp.PermAllowAlways,
		optionRejectOnce:   acp.PermRejectOnce,
		optionRejectAlways: acp.PermRejectAlways,
	}
	for _, o := range opts {
		if want[o.OptionID] != o.Kind {
			t.Errorf("选项 %s 的 kind = %q，期望 %q", o.OptionID, o.Kind, want[o.OptionID])
		}
		if o.Name == "" {
			t.Errorf("选项 %s 缺少展示名", o.OptionID)
		}
	}
}

func TestBroker_UnknownSessionDenies(t *testing.T) {
	// 没有会话归属时不能静默放行（安全红线）。
	b := &Broker{agent: New(nil, Config{})}
	d, err := b.AskPermission(t.Context(), permission.Request{ToolName: "bash", SessionID: "nope"})
	if err != nil {
		t.Fatalf("不应返回错误：%v", err)
	}
	if d.Kind != permission.Deny {
		t.Fatalf("未知会话应拒绝，实际 %q", d.Kind)
	}
}

func TestBroker_CancelledSessionDenies(t *testing.T) {
	a := New(nil, Config{})
	st := newSessionState("sess_1", "/tmp")
	st.markCancelled()
	a.putSession(st)

	b := a.Broker()
	d, err := b.AskPermission(t.Context(), permission.Request{ToolName: "bash", SessionID: "sess_1"})
	if err != nil {
		t.Fatalf("不应返回错误：%v", err)
	}
	if d.Kind != permission.Deny {
		t.Fatalf("已取消的会话应拒绝，实际 %q", d.Kind)
	}
}

func TestBroker_SubagentSessionResolvesToParent(t *testing.T) {
	// 子智能体跑在子会话里，审批带的是子会话 ID。必须沿 ParentSessionID
	// 找到所属的 ACP 会话，否则子代理的所有需审批操作都会被拒。
	store, err := sessionstore.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	parent, err := store.CreateSession(t.TempDir(), "父会话")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	child, err := store.CreateSession(t.TempDir(), "子代理")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	child.ParentSessionID = parent.ID
	child.TaskType = sessionstore.SubagentTaskType
	if err := store.SaveSession(child); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	a := New(nil, Config{Store: store})
	a.putSession(newSessionState(parent.ID, "/tmp"))

	got := a.resolveSession(child.ID)
	if got == nil || got.id != parent.ID {
		t.Fatalf("子会话未解析到父 ACP 会话：%+v", got)
	}
	// 未知会话仍然解析不到。
	if got := a.resolveSession("sess_missing"); got != nil {
		t.Fatalf("未知会话不应解析成功：%+v", got)
	}
}
