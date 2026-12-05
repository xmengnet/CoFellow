package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/agent"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/permission"
	"liyp.cc/cofellow/internal/core/types"
)

// 本文件回归 parity spec P0-1/P0-2 的端到端闭环：
// 「运行时构造 → SetPermissionBroker 接线 → 权限层真的拦住写入」。
//
// 此前这条链断了三处：NewRuntime 不传 Permission、SetPermissionBroker 无调用点、
// UI 没有 Broker 实现。单测只能证明内核判定正确，证明不了它们真的接上了，
// 所以这里用真实 Runtime + 模拟 SSE 走一遍。

// recordingBroker 记录每次审批请求并按预设决策应答，替代 UI 审批卡。
type recordingBroker struct {
	decision permission.Decision
	requests []permission.Request
}

func (b *recordingBroker) AskPermission(_ context.Context, req permission.Request) (permission.Decision, error) {
	b.requests = append(b.requests, req)
	return b.decision, nil
}

// wireModelServer 启动一个「前几次请求 write、之后正常收口」的 SSE 服务端。
//
// 为什么要让它在若干次后停止请求工具：步数上限已从硬停降级为软提醒
// （见 docs/kernel/step-limit-and-turn-exit-spec.md），无限重复同一调用的
// mock 会把轮次跑到 ctx 超时，测试从 0.02s 变成 30s。真实模型收到拒绝结果后
// 会改用别的路径或汇报，这里用「重复 3 次后给出总结文本」模拟同一行为，
// 也让「拒绝后模型能继续」这条断言更贴近真实语义。
func wireModelServer(t *testing.T, target string) *httptest.Server {
	t.Helper()
	var calls int32
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)

		// 3 次之后不再请求工具：轮次正常收口，测试不必依赖超时结束。
		if atomic.AddInt32(&calls, 1) > 3 {
			sendSSE(w, flusher, map[string]any{
				"choices": []any{
					map[string]any{"delta": map[string]any{"content": "The tool call was blocked; stopping here."}},
				},
			})
			fmt.Fprintf(w, "data: [DONE]\n\n")
			flusher.Flush()
			return
		}

		args, _ := json.Marshal(map[string]string{"file_path": target, "content": "package main\n"})
		sendToolCallDelta(w, flusher, "call_write_gate", "write", string(args))
		fmt.Fprintf(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
}

// startRuntimeWithWrite 构造真实 Runtime（模型指向本地 SSE 服务端）并注册一个 write 工具。
func startRuntimeWithWrite(t *testing.T, workspace string, serverURL string) *agent.Runtime {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.Model.BaseURL = serverURL
	cfg.Model.APIKey = "test-key"
	cfg.Model.ModelName = "mock-model"
	cfg.Model.Protocol = "openai"
	cfg.Selection = config.Selection{ProviderID: "custom-test", ModelID: "mock-model"}
	cfg.Providers = []config.ProviderConfig{{
		ID: "custom-test", Name: "Test", Protocol: "openai", BaseURL: serverURL,
		APIKey: "test-key", Models: []config.ModelSpec{{ID: "mock-model"}},
	}}
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("save config: %v", err)
	}

	rt, err := agent.NewRuntime(context.Background(), agent.RuntimeConfig{WorkspacePath: workspace})
	if err != nil {
		t.Fatalf("new runtime: %v", err)
	}
	t.Cleanup(rt.Close)
	return rt
}

// TestE2E_PlanGateBlocksWriteEndToEnd 验证 Plan 模式下 write 被权限层拒绝、文件未被创建，
// 且历史里仍有一条闭合的 ToolResult（模型能看到拒绝原因）。
func TestE2E_PlanGateBlocksWriteEndToEnd(t *testing.T) {
	workspace := t.TempDir()
	isolateAppHome(t)

	target := filepath.Join(workspace, "gated.go")
	server := wireModelServer(t, target)
	defer server.Close()

	rt := startRuntimeWithWrite(t, workspace, server.URL)

	// 不接 Broker 时权限层完全不生效——这正是修复前的状态。
	// 接线后 Ask 才能拿到真实决策；这里用 plan 闸门（Deny）验证拦截。
	rt.SetPermissionBroker(&recordingBroker{decision: permission.Decision{Kind: permission.Deny, Reason: "plan"}})

	// 进入计划模式：permission.Check 的 Plan 闸门会拒绝非只读工具。
	if err := rt.PlanCtrl.EnterPlanMode(); err != nil {
		t.Fatalf("enter plan mode: %v", err)
	}

	sess, err := rt.EnsureDefaultSession(workspace)
	if err != nil {
		t.Fatalf("ensure session: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	history, err := rt.TurnLoop.ExecuteTurn(ctx, "write gated.go", sess.Messages)
	// 权限拒绝不是整轮失败：模型应继续并收到拒绝原因，因此这里不断言 err。
	if err != nil && !strings.Contains(err.Error(), "maximum turn steps") {
		t.Logf("turn returned: %v", err)
	}

	if _, statErr := os.Stat(target); statErr == nil {
		t.Fatal("plan mode did not block write: the file was created")
	}

	// ToolCall/ToolResult 必须闭合：被拒绝的调用也要有一条结果写进历史。
	var sawToolCall, sawToolResult bool
	var resultText string
	for _, m := range history {
		if m.Role == types.RoleAssistant {
			for _, tc := range m.ToolCalls {
				if tc.Name == "write" {
					sawToolCall = true
				}
			}
		}
		if m.Role == types.RoleTool && m.ToolCallID == "call_write_gate" {
			sawToolResult = true
			resultText = m.Content.Text
		}
	}
	if !sawToolCall {
		t.Fatal("model tool call was not recorded in history")
	}
	if !sawToolResult {
		t.Fatal("permission-denied call left a dangling ToolCall (ToolResult missing)")
	}
	if !strings.Contains(strings.ToLower(resultText), "plan") {
		t.Errorf("tool result should explain the denial, got %q", resultText)
	}
}

// TestE2E_GuardedModeAsksBeforeWrite 验证 guarded 档位下副作用工具会走 Ask：
// Ask 被 Broker 批准后写入才发生（证明审批卡是决定性环节而不是装饰）。
func TestE2E_GuardedModeAsksBeforeWrite(t *testing.T) {
	workspace := t.TempDir()
	isolateAppHome(t)

	target := filepath.Join(workspace, "approved.go")
	server := wireModelServer(t, target)
	defer server.Close()

	rt := startRuntimeWithWrite(t, workspace, server.URL)

	broker := &recordingBroker{decision: permission.Decision{Kind: permission.Allow, Scope: permission.ScopeOnce}}
	rt.SetPermissionBroker(broker)

	if err := rt.SetPermissionMode(permission.ModeBuild); err != nil {
		t.Fatalf("set permission mode: %v", err)
	}

	sess, err := rt.EnsureDefaultSession(workspace)
	if err != nil {
		t.Fatalf("ensure session: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	history, _ := rt.TurnLoop.ExecuteTurn(ctx, "write approved.go", sess.Messages)
	_ = history

	// build 档下 write 必须经过 Ask；Broker 批准后文件应被写入。
	if len(broker.requests) == 0 {
		t.Fatal("build mode write never reached the approval broker")
	}
	if broker.requests[0].ToolName != "write" {
		t.Errorf("first approval request = %q, want write", broker.requests[0].ToolName)
	}
	if _, statErr := os.Stat(target); statErr != nil {
		t.Fatalf("approved write did not happen: %v", statErr)
	}
}

// TestE2E_NoBrokerDeniesInsteadOfAllowing 验证「没有 Broker 时 Ask 降级为 Deny」，
// 这是无头路径（CLI/定时任务）的安全默认值。
func TestE2E_NoBrokerDeniesInsteadOfAllowing(t *testing.T) {
	workspace := t.TempDir()
	isolateAppHome(t)

	target := filepath.Join(workspace, "denied.go")
	server := wireModelServer(t, target)
	defer server.Close()

	rt := startRuntimeWithWrite(t, workspace, server.URL)
	// 只接权限层、不接 Broker。
	rt.SetPermissionBroker(nil)

	if err := rt.SetPermissionMode(permission.ModeBuild); err != nil {
		t.Fatalf("set permission mode: %v", err)
	}

	sess, err := rt.EnsureDefaultSession(workspace)
	if err != nil {
		t.Fatalf("ensure session: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	history, _ := rt.TurnLoop.ExecuteTurn(ctx, "write denied.go", sess.Messages)

	if _, statErr := os.Stat(target); statErr == nil {
		t.Fatal("without a broker, Ask must degrade to Deny; the file was created")
	}

	var gotResult bool
	for _, m := range history {
		if m.Role == types.RoleTool && m.ToolCallID == "call_write_gate" {
			gotResult = true
			if !strings.Contains(strings.ToLower(m.Content.Text), "approver") &&
				!strings.Contains(strings.ToLower(m.Content.Text), "denied") {
				t.Errorf("denial reason should be readable, got %q", m.Content.Text)
			}
		}
	}
	if !gotResult {
		t.Fatal("denied call must still produce a ToolResult")
	}
}
