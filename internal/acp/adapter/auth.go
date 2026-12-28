package adapter

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"

	"liyp.cc/cofellow/internal/acp"
	"liyp.cc/cofellow/internal/config"
)

// 认证方式 ID。
const authMethodLogin = "cofellow-login"

// authState 判断当前能否直接开始会话。
//
// 判定依据是「配置里有没有一个可用的对话模型」：
//   - 解析不出模型 → unauthenticated（需要登录/配置）；
//   - 解析出模型但没有 API Key，且 Base URL 是本机 → not_required（本地模型）；
//   - 解析出模型且有 Key → authenticated。
//
// 注意：authenticated 只表示「凭据已配置」，不保证有效（规范原文如此）。
func (a *Agent) authState() (string, []acp.AuthAccount) {
	cfg, err := config.LoadConfig()
	if err != nil || cfg == nil {
		return acp.AuthUnknown, nil
	}
	resolved, ok := cfg.ResolveSelection()
	if !ok {
		return acp.AuthUnauthenticated, nil
	}

	label := resolved.ModelName
	if p, found := cfg.FindProvider(resolved.ProviderID); found && p.Name != "" {
		label = p.Name + " / " + resolved.ModelName
	}
	accounts := []acp.AuthAccount{{Label: label, Active: true}}

	if strings.TrimSpace(resolved.APIKey) == "" {
		if isLocalBaseURL(resolved.BaseURL) {
			// 本地模型（ollama 等）不需要密钥。
			return acp.AuthNotRequired, accounts
		}
		// 远程端点没有密钥：请求必然失败，按未认证处理。
		return acp.AuthUnauthenticated, accounts
	}
	return acp.AuthAuthenticated, accounts
}

// isLocalBaseURL 判断端点是否在本机。
func isLocalBaseURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "localhost", "127.0.0.1", "::1", "0.0.0.0":
		return true
	}
	return false
}

// authMethods 返回可用的认证方式。
//
// 只提供 terminal 类型：CoFellow 是本地 Agent，没有账号体系，「登录」的实质
// 是在终端里配置供应商与 API Key。规范要求 terminal 方法只在客户端声明
// auth.terminal 能力时才可广告。
func (a *Agent) authMethods() []acp.AuthMethod {
	if !a.supportsTerminalAuth() {
		return []acp.AuthMethod{}
	}
	return []acp.AuthMethod{{
		ID:          authMethodLogin,
		Name:        "登录 CoFellow",
		Description: "在终端里选择模型供应商并填写 API Key",
		Type:        acp.AuthTypeTerminal,
		Args:        []string{"--login"},
	}}
}

func (a *Agent) supportsTerminalAuth() bool {
	return a.supports(func(c acp.ClientCapabilities) bool {
		return c.Auth != nil && c.Auth.Terminal
	})
}

// handleAuthStatus 实现 auth/status。
//
// 规范要求：只读、不得返回 -32000、应当快速响应。
func (a *Agent) handleAuthStatus(_ context.Context, _ json.RawMessage) (any, *acp.Error) {
	state, accounts := a.authState()
	return acp.AuthStatusResponse{State: state, Accounts: accounts}, nil
}

// handleAuthenticate 实现 authenticate。
//
// 我们只广告 terminal 类型的方法，而规范明确禁止客户端对 terminal 方法
// 调用 authenticate（客户端必须自己跑登录进程）。所以这里一律报错，
// 并给出可操作的提示。
func (a *Agent) handleAuthenticate(_ context.Context, params json.RawMessage) (any, *acp.Error) {
	var req acp.AuthenticateRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, acp.ErrInvalidParams(err.Error())
	}
	for _, m := range a.authMethods() {
		if m.ID == req.MethodID {
			return nil, acp.ErrInvalidParams(
				"认证方式 " + req.MethodID + " 需要在终端里完成：请让客户端启动 `cofellow-acp --login`，或直接在 CoFellow 桌面端配置模型")
		}
	}
	return nil, acp.ErrInvalidParams("未知认证方式：" + req.MethodID)
}

// handleLogout 实现 logout：清掉当前供应商的 API Key。
//
// 语义就是「登出」——用户主动要求结束已认证状态。本地模型（无 Key）不受影响。
func (a *Agent) handleLogout(_ context.Context, _ json.RawMessage) (any, *acp.Error) {
	cfg, err := config.LoadConfig()
	if err != nil || cfg == nil {
		return nil, acp.ErrInternal("读取配置失败")
	}
	p, ok := cfg.FindProvider(cfg.Selection.ProviderID)
	if !ok {
		// 没有选中供应商：已经是未认证状态，幂等返回成功。
		return map[string]any{}, nil
	}
	if p.APIKey == "" {
		return map[string]any{}, nil
	}
	p.APIKey = ""
	cfg.UpsertProvider(p)
	if err := config.SaveConfig(cfg); err != nil {
		return nil, acp.ErrInternal("保存配置失败：" + err.Error())
	}
	a.logf("acp: 已登出（清除供应商 %s 的 API Key）", p.ID)
	a.broadcastAuthStatus()
	return map[string]any{}, nil
}

// broadcastAuthStatus 推一条 auth/status_update。
//
// 规范：状态变化时 Agent 应主动通知，客户端据此更新登录入口。
// 这是连接级通知（不带 sessionId），发一次即可。
func (a *Agent) broadcastAuthStatus() {
	state, accounts := a.authState()
	payload := acp.AuthStatusUpdate{State: state, Accounts: accounts}
	if err := a.conn.Notify("auth/status_update", payload); err != nil {
		a.logf("acp: 发送 auth/status_update 失败：%v", err)
	}
}
