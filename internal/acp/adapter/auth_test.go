package adapter

import (
	"context"
	"encoding/json"
	"testing"

	"liyp.cc/cofellow/internal/acp"
	"liyp.cc/cofellow/internal/config"
)

// isolateConfig 把配置目录指到临时目录，避免测试读写真实 ~/.cofellow。
func isolateConfig(t *testing.T) {
	t.Helper()
	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })
}

// saveConfig 写入一份可控配置。
func saveConfig(t *testing.T, cfg *config.AppConfig) {
	t.Helper()
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
}

// configWith 构造一份只含一个供应商的配置。
func configWith(baseURL, apiKey string) *config.AppConfig {
	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{{
		ID: "p1", Name: "测试供应商", Protocol: config.ProtocolOpenAI,
		BaseURL: baseURL, APIKey: apiKey,
		Models: []config.ModelSpec{{ID: "m1", SupportsTools: true}},
	}}
	cfg.Selection = config.Selection{ProviderID: "p1", ModelID: "m1"}
	return cfg
}

// configRemoteWithoutKey 构造「只剩一个远程供应商且没有 Key」的配置。
//
// 为什么不能直接清空 Providers：LoadConfig 会调 EnsureProviders 补齐内置目录
// 并自动选中第一个「就绪」的供应商（Ollama 是本地端点，天然就绪），
// 所以必须显式禁用内置条目才能构造出未认证状态。
func configRemoteWithoutKey() *config.AppConfig {
	cfg := config.DefaultConfig()
	for i := range cfg.Providers {
		cfg.Providers[i].Disabled = true
	}
	cfg.Providers = append(cfg.Providers, config.ProviderConfig{
		ID: "remote", Name: "远程供应商", Protocol: config.ProtocolOpenAI,
		BaseURL: "https://api.example.com/v1",
		Models:  []config.ModelSpec{{ID: "m1", SupportsTools: true}},
	})
	cfg.Selection = config.Selection{ProviderID: "remote", ModelID: "m1"}
	return cfg
}

func TestAuthState_NotRequiredForDefaultLocalSelection(t *testing.T) {
	// 全新配置会自动选中内置的 Ollama（本地端点、无 Key）：按规范这是
	// not_required，不是 unauthenticated。
	isolateConfig(t)
	saveConfig(t, config.DefaultConfig())

	a := newTestAgent(Config{})
	state, _ := a.authState()
	if state != acp.AuthNotRequired {
		t.Fatalf("state = %q，期望 not_required", state)
	}
}

func TestAuthState_UnauthenticatedWhenRemoteWithoutKey(t *testing.T) {
	isolateConfig(t)
	saveConfig(t, configRemoteWithoutKey())

	a := newTestAgent(Config{})
	state, _ := a.authState()
	if state != acp.AuthUnauthenticated {
		t.Fatalf("state = %q，期望 unauthenticated", state)
	}
}

func TestAuthState_AuthenticatedWithRemoteKey(t *testing.T) {
	isolateConfig(t)
	saveConfig(t, configWith("https://api.example.com/v1", "sk-1"))

	a := newTestAgent(Config{})
	state, accounts := a.authState()
	if state != acp.AuthAuthenticated {
		t.Fatalf("state = %q，期望 authenticated", state)
	}
	if len(accounts) != 1 || accounts[0].Label != "测试供应商 / m1" || !accounts[0].Active {
		t.Fatalf("账号信息错误：%+v", accounts)
	}
}

func TestAuthState_NotRequiredForLocalModel(t *testing.T) {
	isolateConfig(t)
	saveConfig(t, configWith("http://localhost:11434/v1", ""))

	a := newTestAgent(Config{})
	state, _ := a.authState()
	if state != acp.AuthNotRequired {
		t.Fatalf("本地模型 state = %q，期望 not_required", state)
	}
}

func TestAuthState_RemoteWithoutKeyIsUnauthenticated(t *testing.T) {
	// 远程端点没有密钥：请求必然失败，不能报「已认证」。
	isolateConfig(t)
	saveConfig(t, configWith("https://api.example.com/v1", ""))

	a := newTestAgent(Config{})
	state, _ := a.authState()
	if state != acp.AuthUnauthenticated {
		t.Fatalf("state = %q，期望 unauthenticated", state)
	}
}

func TestAuthMethods_RequireTerminalCapability(t *testing.T) {
	a := newTestAgent(Config{})
	if got := a.authMethods(); len(got) != 0 {
		t.Fatalf("客户端未声明 auth.terminal 时不应广告 terminal 方法：%+v", got)
	}

	a.mu.Lock()
	a.clientCaps = acp.ClientCapabilities{Auth: &acp.AuthCapabilities{Terminal: true}}
	a.mu.Unlock()

	methods := a.authMethods()
	if len(methods) != 1 {
		t.Fatalf("期望 1 个认证方式，实际 %d", len(methods))
	}
	m := methods[0]
	if m.Type != acp.AuthTypeTerminal || m.ID != authMethodLogin {
		t.Fatalf("认证方式错误：%+v", m)
	}
	if len(m.Args) != 1 || m.Args[0] != "--login" {
		t.Fatalf("terminal 方法必须带 --login 参数：%+v", m.Args)
	}
}

func TestHandleAuthenticate_RejectsTerminalMethod(t *testing.T) {
	// 规范：客户端不得对 terminal 方法调用 authenticate。
	a := newTestAgent(Config{})
	a.mu.Lock()
	a.clientCaps = acp.ClientCapabilities{Auth: &acp.AuthCapabilities{Terminal: true}}
	a.mu.Unlock()

	_, rerr := a.handleAuthenticate(context.Background(), json.RawMessage(`{"methodId":"cofellow-login"}`))
	if rerr == nil || rerr.Code != acp.CodeInvalidParams {
		t.Fatalf("terminal 方法应被拒绝：%+v", rerr)
	}
}

func TestHandleAuthenticate_UnknownMethod(t *testing.T) {
	a := newTestAgent(Config{})
	_, rerr := a.handleAuthenticate(context.Background(), json.RawMessage(`{"methodId":"nope"}`))
	if rerr == nil || rerr.Code != acp.CodeInvalidParams {
		t.Fatalf("未知方法应回 -32602：%+v", rerr)
	}
}

func TestHandleLogout_ClearsAPIKey(t *testing.T) {
	isolateConfig(t)
	saveConfig(t, configWith("https://api.example.com/v1", "sk-1"))

	a := newTestAgent(Config{})
	if state, _ := a.authState(); state != acp.AuthAuthenticated {
		t.Fatalf("前置状态错误：%q", state)
	}

	if _, rerr := a.handleLogout(context.Background(), nil); rerr != nil {
		t.Fatalf("logout: %+v", rerr)
	}

	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	p, ok := cfg.FindProvider("p1")
	if !ok {
		t.Fatal("供应商丢失")
	}
	if p.APIKey != "" {
		t.Fatalf("API Key 未清除：%q", p.APIKey)
	}
	if state, _ := a.authState(); state != acp.AuthUnauthenticated {
		t.Fatalf("登出后 state = %q，期望 unauthenticated", state)
	}
}

func TestHandleLogout_Idempotent(t *testing.T) {
	isolateConfig(t)
	saveConfig(t, configRemoteWithoutKey())

	a := newTestAgent(Config{})
	if _, rerr := a.handleLogout(context.Background(), nil); rerr != nil {
		t.Fatalf("没有选中供应商时 logout 应幂等成功：%+v", rerr)
	}
}

func TestHandleAuthStatus_ReturnsState(t *testing.T) {
	isolateConfig(t)
	saveConfig(t, configWith("https://api.example.com/v1", "sk-1"))

	a := newTestAgent(Config{})
	out, rerr := a.handleAuthStatus(context.Background(), nil)
	if rerr != nil {
		t.Fatalf("auth/status: %+v", rerr)
	}
	resp, ok := out.(acp.AuthStatusResponse)
	if !ok || resp.State != acp.AuthAuthenticated {
		t.Fatalf("响应错误：%+v", out)
	}
}

func TestInitialize_AdvertisesAuth(t *testing.T) {
	isolateConfig(t)
	saveConfig(t, configWith("https://api.example.com/v1", "sk-1"))

	a := newTestAgent(Config{})
	out, rerr := a.handleInitialize(context.Background(), json.RawMessage(
		`{"protocolVersion":1,"clientCapabilities":{"auth":{"terminal":true}}}`))
	if rerr != nil {
		t.Fatalf("initialize: %+v", rerr)
	}
	resp := out.(acp.InitializeResponse)
	if resp.AgentCapabilities.Auth == nil ||
		resp.AgentCapabilities.Auth.Status == nil ||
		resp.AgentCapabilities.Auth.Logout == nil {
		t.Fatalf("未声明 auth 能力：%+v", resp.AgentCapabilities.Auth)
	}
	if len(resp.AuthMethods) != 1 || resp.AuthMethods[0].Type != acp.AuthTypeTerminal {
		t.Fatalf("authMethods 错误：%+v", resp.AuthMethods)
	}
}

func TestSessionNew_RequiresAuth(t *testing.T) {
	isolateConfig(t)
	saveConfig(t, configRemoteWithoutKey())

	a := newTestAgent(Config{})
	_, rerr := a.handleSessionNew(context.Background(), json.RawMessage(`{"cwd":"/tmp","mcpServers":[]}`))
	if rerr == nil || rerr.Code != acp.CodeAuthRequired {
		t.Fatalf("未配置模型时 session/new 应回 -32000，实际 %+v", rerr)
	}
}
