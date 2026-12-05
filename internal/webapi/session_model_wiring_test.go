package webapi

import (
	"testing"

	"liyp.cc/cofellow/internal/agent"
	agentservice "liyp.cc/cofellow/internal/agent/service"
	"liyp.cc/cofellow/internal/session"
)

// TestSetSessionModel_WorksWithInjectedSetter 验证 webapi 的接线让
// Service.SetSessionModel 真正可用。
//
// 缺陷背景：service.Deps.SetModelFor 声明了但从未注入，
// SetSessionModel 永远返回 "service has no model setter"——Web/手机端
// 切会话模型这条路是死的。桌面端不受影响（写 CurrentSession.ModelID
// 后靠 prepareRunner 生效），所以只需 webapi 接线。
func TestSetSessionModel_WorksWithInjectedSetter(t *testing.T) {
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rt := &agent.Runtime{SessStore: store}
	sess := &session.Session{ID: "s1", WorkspacePath: t.TempDir()}
	if err := store.SaveSession(sess); err != nil {
		t.Fatal(err)
	}

	// 复刻 server.go 里的接线，验证这条路端到端可用。
	svc := agentservice.New(agentservice.Deps{
		Store: store,
		SetModelFor: func(sessionID, providerID, modelID, reasoning string) {
			rt.SetModelForSession(sessionID, providerID, modelID, reasoning)
		},
	})

	if err := svc.SetSessionModel("s1", "p1", "m1", "high"); err != nil {
		t.Fatalf("SetSessionModel 失败：%v", err)
	}
	got, err := store.LoadSession("s1")
	if err != nil {
		t.Fatal(err)
	}
	if got.ProviderID != "p1" || got.ModelID != "m1" || got.ReasoningLevel != "high" {
		t.Fatalf("会话记录未更新：%+v", got)
	}
}

// TestSetSessionModel_ErrorsWithoutSetter 未注入时必须明确报错，
// 而不是静默成功（那会让调用方以为切了模型）。
func TestSetSessionModel_ErrorsWithoutSetter(t *testing.T) {
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := agentservice.New(agentservice.Deps{Store: store})
	if err := svc.SetSessionModel("s1", "p1", "m1", ""); err == nil {
		t.Fatal("未注入时应当报错")
	}
}
