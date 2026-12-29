package adapter

import (
	"context"
	"encoding/json"
	"io"
	"sync"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/acp"
	"liyp.cc/cofellow/internal/agent/service"
	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/permission"
	"liyp.cc/cofellow/internal/core/plan"
	"liyp.cc/cofellow/internal/core/types"
	sessionstore "liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/tools"
)

// scriptRunner 是按脚本发事件的 TurnRunner 桩：不碰网络、不碰模型，
// 能精确控制事件顺序（含并发工具、取消、权限）。
type scriptRunner struct {
	mu     sync.Mutex
	script func(ctx context.Context, turnID string)
	added  []types.ModelMessage
	broker *Broker
}

func (r *scriptRunner) ExecuteTurnWithContent(ctx context.Context, _ types.ModelMessageContent, history []types.ModelMessage) ([]types.ModelMessage, error) {
	turnID := types.TurnIDFromContext(ctx)
	if turnID == "" {
		turnID = "turn_test"
	}
	types.EmitTurnEventFor(ctx, turnID, types.EventTurnStarted, types.TurnStartedPayload{})

	r.mu.Lock()
	script := r.script
	r.mu.Unlock()
	if script != nil {
		script(ctx, turnID)
	}
	if err := ctx.Err(); err != nil {
		types.EmitTurnEventFor(ctx, turnID, types.EventTurnFinished, types.TurnFinishedPayload{Status: "cancelled"})
		return history, err
	}

	msg := types.ModelMessage{Role: types.RoleAssistant, Content: types.NewTextContent("done")}
	r.mu.Lock()
	r.added = append(r.added, msg)
	r.mu.Unlock()
	types.EmitTurnEventFor(ctx, turnID, types.EventTurnFinished, types.TurnFinishedPayload{Status: "completed"})
	return append(history, msg), nil
}

func (r *scriptRunner) TurnAddedMessages() []types.ModelMessage {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]types.ModelMessage(nil), r.added...)
}

func (r *scriptRunner) TurnCompactBoundary() *types.CompactBoundary { return nil }
func (r *scriptRunner) Steer(types.ModelMessageContent) error       { return nil }
func (r *scriptRunner) LastTurnDetail(status types.TurnUsageStatus) types.TurnUsageRecord {
	return types.TurnUsageRecord{Status: status}
}
func (r *scriptRunner) LastTurnUsage() types.TokenUsage { return types.TokenUsage{} }
func (r *scriptRunner) LastPromptTokens() int           { return 0 }
func (r *scriptRunner) LastContextBreakdown() types.ContextBreakdown {
	return types.ContextBreakdown{}
}
func (r *scriptRunner) SetModel(loop.ModelClient)                            {}
func (r *scriptRunner) SetModelInfo(string, string)                          {}
func (r *scriptRunner) UpdateOptions(func(*loop.TurnLoopOptions))            {}
func (r *scriptRunner) SetMemory(loop.MemoryRetriever, loop.MemoryExtractor) {}
func (r *scriptRunner) HasMemory() bool                                      { return false }
func (r *scriptRunner) ModelIdentity() (string, string)                      { return "", "" }
func (r *scriptRunner) ResetMachine()                                        {}

var _ agentsession.TurnRunner = (*scriptRunner)(nil)

// testClient 是 ACP 客户端侧的最小实现：记录收到的更新，按预设答复审批。
type testClient struct {
	conn *acp.Conn

	mu      sync.Mutex
	updates []map[string]any
	// records 保留 sessionId，供「子会话事件带自己的 ID」这类断言使用。
	records  []recordedUpdate
	permReqs []acp.RequestPermissionParams
	// permAnswer 是审批回包的 optionId；空串表示回 cancelled。
	permAnswer string
	// elicitReqs 记录收到的 elicitation 请求。
	elicitReqs []acp.ElicitationRequest
	// elicitAnswer 是 elicitation 回包内容；nil 表示回 decline。
	elicitAnswer map[string]any
}

// recordedUpdate 是一条带会话归属的 session/update。
type recordedUpdate struct {
	SessionID string
	Update    map[string]any
}

func (c *testClient) onUpdate(params json.RawMessage) {
	var p struct {
		SessionID string         `json:"sessionId"`
		Update    map[string]any `json:"update"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return
	}
	c.mu.Lock()
	c.updates = append(c.updates, p.Update)
	c.records = append(c.records, recordedUpdate{SessionID: p.SessionID, Update: p.Update})
	c.mu.Unlock()
}

// recordsFor 返回某个会话收到的全部更新。
func (c *testClient) recordsFor(sessionID string) []map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []map[string]any
	for _, r := range c.records {
		if r.SessionID == sessionID {
			out = append(out, r.Update)
		}
	}
	return out
}

func (c *testClient) onPermission(_ context.Context, params json.RawMessage) (any, *acp.Error) {
	var p acp.RequestPermissionParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, acp.ErrInvalidParams(err.Error())
	}
	c.mu.Lock()
	c.permReqs = append(c.permReqs, p)
	answer := c.permAnswer
	c.mu.Unlock()
	if answer == "" {
		return acp.RequestPermissionResponse{Outcome: acp.PermissionOutcome{Outcome: acp.OutcomeCancelled}}, nil
	}
	return acp.RequestPermissionResponse{Outcome: acp.PermissionOutcome{Outcome: acp.OutcomeSelected, OptionID: answer}}, nil
}

func (c *testClient) onElicitation(_ context.Context, params json.RawMessage) (any, *acp.Error) {
	var p acp.ElicitationRequest
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, acp.ErrInvalidParams(err.Error())
	}
	c.mu.Lock()
	c.elicitReqs = append(c.elicitReqs, p)
	answer := c.elicitAnswer
	c.mu.Unlock()
	if answer == nil {
		return acp.ElicitationResponse{Action: acp.ElicitationDecline}, nil
	}
	return acp.ElicitationResponse{Action: acp.ElicitationAccept, Content: answer}, nil
}

func (c *testClient) setElicitAnswer(content map[string]any) {
	c.mu.Lock()
	c.elicitAnswer = content
	c.mu.Unlock()
}

func (c *testClient) elicitations() []acp.ElicitationRequest {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]acp.ElicitationRequest(nil), c.elicitReqs...)
}

func (c *testClient) snapshot() ([]map[string]any, []acp.RequestPermissionParams) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]map[string]any(nil), c.updates...), append([]acp.RequestPermissionParams(nil), c.permReqs...)
}

func (c *testClient) setPermAnswer(id string) {
	c.mu.Lock()
	c.permAnswer = id
	c.mu.Unlock()
}

// newE2E 建一对背靠背的连接：客户端 ↔ Agent。
func newE2E(t *testing.T, cfg Config) (*testClient, *Agent) {
	t.Helper()
	a2bR, a2bW := io.Pipe()
	b2aR, b2aW := io.Pipe()
	agentConn := acp.NewConn(a2bR, b2aW)
	clientConn := acp.NewConn(b2aR, a2bW)

	agent := New(agentConn, cfg)
	agent.Register()

	client := &testClient{conn: clientConn}
	clientConn.HandleNotify("session/update", client.onUpdate)
	clientConn.Handle("session/request_permission", client.onPermission)
	clientConn.Handle("elicitation/create", client.onElicitation)

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		_ = agentConn.Close()
		_ = clientConn.Close()
	})
	go func() { _ = agentConn.Serve(ctx) }()
	go func() { _ = clientConn.Serve(ctx) }()
	return client, agent
}

// newE2EWithService 装配「真 Service + 桩 runner + ACP 适配层」。
//
// mutators 用来在装配前调整 Config（例如注入本地命令执行器）。
func newE2EWithService(t *testing.T, runner *scriptRunner, mutators ...func(*Config)) (*testClient, *Agent, *service.Service, sessionstore.Store) {
	t.Helper()
	store, err := sessionstore.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	svc := service.New(service.Deps{
		Store:   store,
		Runners: func(string, string) agentsession.TurnRunner { return runner },
	})
	cfg := Config{Service: svc, Store: store, Version: "test"}
	for _, m := range mutators {
		m(&cfg)
	}
	client, agent := newE2E(t, cfg)
	runner.mu.Lock()
	runner.broker = agent.Broker()
	runner.mu.Unlock()
	return client, agent, svc, store
}

func (c *testClient) initialize(t *testing.T) acp.InitializeResponse {
	t.Helper()
	var resp acp.InitializeResponse
	if rerr := c.conn.CallInto(context.Background(), "initialize", acp.InitializeRequest{
		ProtocolVersion: acp.ProtocolVersion,
		ClientCapabilities: acp.ClientCapabilities{
			// 与真实编辑器一致：声明表单式 elicitation（AskUserQuestion 要用）、
			// 终端认证（登录流程要用）、会话级 notices 与 compaction 时间线。
			Elicitation: &acp.ElicitationCapabilities{Form: &struct{}{}},
			Auth:        &acp.AuthCapabilities{Terminal: true},
			Session: &acp.ClientSessionCapabilities{
				Notices:    &struct{}{},
				Compaction: &struct{}{},
			},
		},
		ClientInfo: &acp.Implementation{Name: "test-client", Version: "1.0"},
	}, &resp); rerr != nil {
		t.Fatalf("initialize: %v", rerr)
	}
	return resp
}

func (c *testClient) newSession(t *testing.T, cwd string) acp.SessionNewResponse {
	t.Helper()
	var resp acp.SessionNewResponse
	if rerr := c.conn.CallInto(context.Background(), "session/new", acp.SessionNewRequest{
		Cwd:        cwd,
		MCPServers: []acp.MCPServer{},
	}, &resp); rerr != nil {
		t.Fatalf("session/new: %v", rerr)
	}
	return resp
}

func (c *testClient) prompt(t *testing.T, sessionID, text string) acp.SessionPromptResponse {
	t.Helper()
	var resp acp.SessionPromptResponse
	if rerr := c.conn.CallInto(context.Background(), "session/prompt", acp.SessionPromptRequest{
		SessionID: sessionID,
		Prompt:    []acp.ContentBlock{acp.TextBlock(text)},
	}, &resp); rerr != nil {
		t.Fatalf("session/prompt: %v", rerr)
	}
	return resp
}

func TestE2E_PromptStreamsTextAndTools(t *testing.T) {
	runner := &scriptRunner{script: func(ctx context.Context, turnID string) {
		types.EmitTurnEventFor(ctx, turnID, types.EventText, types.DeltaPayload{Text: "hello"})
		types.EmitTurnEventFor(ctx, turnID, types.EventToolStart, types.ToolStartPayload{
			CallID: "call_1", Name: "read", Input: `{"file_path":"/p/a.go"}`,
		})
		types.EmitTurnEventFor(ctx, turnID, types.EventToolEnd, types.ToolEndPayload{
			CallID: "call_1", Name: "read", Output: "package a",
		})
	}}
	client, _, _, _ := newE2EWithService(t, runner)

	init := client.initialize(t)
	if init.ProtocolVersion != acp.ProtocolVersion {
		t.Fatalf("协议版本 = %d", init.ProtocolVersion)
	}
	sess := client.newSession(t, t.TempDir())
	if sess.SessionID == "" {
		t.Fatal("session/new 未返回 sessionId")
	}

	resp := client.prompt(t, sess.SessionID, "hi")
	if resp.StopReason != acp.StopEndTurn {
		t.Fatalf("stopReason = %q，期望 end_turn", resp.StopReason)
	}

	ups, _ := client.snapshot()
	var sawText, sawToolCall, sawToolUpdate bool
	for _, up := range ups {
		switch up["sessionUpdate"] {
		case acp.UpdateAgentMessageChunk:
			if c, ok := up["content"].(map[string]any); ok && c["text"] == "hello" {
				sawText = true
			}
		case acp.UpdateToolCall:
			if up["toolCallId"] == "call_1" && up["kind"] == "read" {
				sawToolCall = true
			}
		case acp.UpdateToolCallUpdate:
			if up["toolCallId"] == "call_1" && up["status"] == "completed" {
				sawToolUpdate = true
			}
		}
	}
	if !sawText {
		t.Fatalf("没有收到正文增量：%+v", ups)
	}
	if !sawToolCall {
		t.Fatalf("没有收到 tool_call：%+v", ups)
	}
	if !sawToolUpdate {
		t.Fatalf("没有收到 tool_call_update：%+v", ups)
	}
}

func TestE2E_PermissionRoundTrip(t *testing.T) {
	var decision permission.Decision
	runner := &scriptRunner{}
	runner.script = func(ctx context.Context, turnID string) {
		types.EmitTurnEventFor(ctx, turnID, types.EventToolStart, types.ToolStartPayload{
			CallID: "call_perm", Name: "bash", Input: `{"command":"rm -rf build"}`,
		})
		runner.mu.Lock()
		broker := runner.broker
		runner.mu.Unlock()
		d, err := broker.AskPermission(ctx, permission.Request{
			ToolName:   "bash",
			Input:      json.RawMessage(`{"command":"rm -rf build"}`),
			SessionID:  tools.SessionFromContext(ctx),
			ToolCallID: "call_perm",
		})
		if err != nil {
			t.Errorf("AskPermission: %v", err)
		}
		decision = d
		types.EmitTurnEventFor(ctx, turnID, types.EventToolEnd, types.ToolEndPayload{
			CallID: "call_perm", Name: "bash", Output: "ok",
		})
	}
	client, _, _, _ := newE2EWithService(t, runner)
	client.setPermAnswer(optionAllowAlways)

	client.initialize(t)
	sess := client.newSession(t, t.TempDir())
	client.prompt(t, sess.SessionID, "清理构建产物")

	_, perms := client.snapshot()
	if len(perms) != 1 {
		t.Fatalf("期望 1 次审批请求，实际 %d", len(perms))
	}
	if perms[0].ToolCall.ToolCallID != "call_perm" {
		t.Fatalf("审批请求未绑定 toolCallId：%+v", perms[0].ToolCall)
	}
	if perms[0].ToolCall.Kind == nil || *perms[0].ToolCall.Kind != acp.ToolKindExecute {
		t.Fatalf("审批请求的 kind 错误：%+v", perms[0].ToolCall.Kind)
	}
	// 审批请求必须能独立描述操作：编辑器从 content 渲染完整命令，
	// 只给 title 时只能弹一个看不到命令的泛化对话框。
	if len(perms[0].ToolCall.Content) == 0 {
		t.Fatalf("审批请求缺少 content（命令应可见）：%+v", perms[0].ToolCall)
	}
	if perms[0].ToolCall.RawInput == nil {
		t.Fatalf("审批请求缺少 rawInput：%+v", perms[0].ToolCall)
	}
	if len(perms[0].Options) != 4 {
		t.Fatalf("审批选项数 = %d", len(perms[0].Options))
	}
	if decision.Kind != permission.Allow || decision.Scope != permission.ScopeSession {
		t.Fatalf("决策 = %+v，期望 allow + session", decision)
	}
}

func TestE2E_PermissionRejected(t *testing.T) {
	var decision permission.Decision
	runner := &scriptRunner{}
	runner.script = func(ctx context.Context, turnID string) {
		runner.mu.Lock()
		broker := runner.broker
		runner.mu.Unlock()
		d, _ := broker.AskPermission(ctx, permission.Request{
			ToolName:   "bash",
			Input:      json.RawMessage(`{"command":"rm -rf /"}`),
			SessionID:  tools.SessionFromContext(ctx),
			ToolCallID: "call_deny",
		})
		decision = d
	}
	client, _, _, _ := newE2EWithService(t, runner)
	client.setPermAnswer(optionRejectOnce)

	client.initialize(t)
	sess := client.newSession(t, t.TempDir())
	client.prompt(t, sess.SessionID, "删库")

	if decision.Kind != permission.Deny {
		t.Fatalf("决策 = %+v，期望拒绝", decision)
	}
}

func TestE2E_CancelReturnsCancelled(t *testing.T) {
	started := make(chan struct{})
	runner := &scriptRunner{script: func(ctx context.Context, turnID string) {
		close(started)
		<-ctx.Done()
	}}
	client, _, _, _ := newE2EWithService(t, runner)

	client.initialize(t)
	sess := client.newSession(t, t.TempDir())

	done := make(chan acp.SessionPromptResponse, 1)
	go func() {
		var resp acp.SessionPromptResponse
		if rerr := client.conn.CallInto(context.Background(), "session/prompt", acp.SessionPromptRequest{
			SessionID: sess.SessionID,
			Prompt:    []acp.ContentBlock{acp.TextBlock("长任务")},
		}, &resp); rerr != nil {
			t.Errorf("prompt: %v", rerr)
		}
		done <- resp
	}()

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("轮次没有起跑")
	}
	if err := client.conn.Notify("session/cancel", acp.SessionIDParams{SessionID: sess.SessionID}); err != nil {
		t.Fatalf("发取消失败：%v", err)
	}

	select {
	case resp := <-done:
		if resp.StopReason != acp.StopCancelled {
			t.Fatalf("stopReason = %q，期望 cancelled", resp.StopReason)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("取消后 prompt 没有返回")
	}
}

func TestE2E_InitializeRequired(t *testing.T) {
	runner := &scriptRunner{}
	client, _, _, _ := newE2EWithService(t, runner)

	_, rerr := client.conn.Call(context.Background(), "session/new", acp.SessionNewRequest{Cwd: t.TempDir()})
	if rerr == nil || rerr.Code != acp.CodeInvalidRequest {
		t.Fatalf("initialize 之前应回 -32600，实际 %+v", rerr)
	}
}

func TestE2E_UnknownSession(t *testing.T) {
	runner := &scriptRunner{}
	client, _, _, _ := newE2EWithService(t, runner)
	client.initialize(t)

	_, rerr := client.conn.Call(context.Background(), "session/prompt", acp.SessionPromptRequest{
		SessionID: "sess_missing",
		Prompt:    []acp.ContentBlock{acp.TextBlock("hi")},
	})
	if rerr == nil || rerr.Code != acp.CodeResourceNotFound {
		t.Fatalf("未知会话应回 -32002，实际 %+v", rerr)
	}
}

func TestE2E_SessionLoadReplaysHistory(t *testing.T) {
	runner := &scriptRunner{}
	client, _, svc, store := newE2EWithService(t, runner)
	client.initialize(t)

	ctx := context.Background()
	sess, err := svc.CreateSession(ctx, service.CreateSessionRequest{WorkspacePath: t.TempDir(), Channel: "acp"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	// 直接往存储里写一段历史，模拟「上次会话」。
	loaded, err := svc.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	loaded.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("旧问题")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("旧回答")},
	}
	types.EnsureMessageIDs(loaded.Messages, loaded.ID)
	if err := store.SaveSession(loaded); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	var resp map[string]any
	if rerr := client.conn.CallInto(ctx, "session/load", acp.SessionLoadRequest{
		SessionID:  sess.ID,
		Cwd:        loaded.WorkspacePath,
		MCPServers: []acp.MCPServer{},
	}, &resp); rerr != nil {
		t.Fatalf("session/load: %v", rerr)
	}
	// 规范要求 setup 响应返回会话实际生效的 configOptions：
	// 客户端据此校正模型/档位显示，否则加载的会话显示默认值、实际跑另一套。
	if _, ok := resp["configOptions"]; !ok {
		t.Fatalf("session/load 响应缺少 configOptions：%+v", resp)
	}

	ups, _ := client.snapshot()
	var sawUser, sawAgent bool
	for _, up := range ups {
		switch up["sessionUpdate"] {
		case acp.UpdateUserMessageChunk:
			if c, ok := up["content"].(map[string]any); ok && c["text"] == "旧问题" {
				sawUser = true
			}
		case acp.UpdateAgentMessageChunk:
			if c, ok := up["content"].(map[string]any); ok && c["text"] == "旧回答" {
				sawAgent = true
			}
		}
	}
	if !sawUser || !sawAgent {
		t.Fatalf("历史回放不完整（user=%v agent=%v）：%+v", sawUser, sawAgent, ups)
	}
}

func TestE2E_LocalSlashCommandNotSentToModel(t *testing.T) {
	runner := &scriptRunner{}
	client, _, _, _ := newE2EWithService(t, runner, func(c *Config) {
		// 注入一个本地命令：命中后不应起跑模型轮次。
		c.RunCommand = func(_ context.Context, _, line string) (string, bool, error) {
			if line == "/ping" {
				return "pong", true, nil
			}
			return "", false, nil
		}
	})
	client.initialize(t)
	sess := client.newSession(t, t.TempDir())
	resp := client.prompt(t, sess.SessionID, "/ping")
	if resp.StopReason != acp.StopEndTurn {
		t.Fatalf("stopReason = %q", resp.StopReason)
	}
	ups, _ := client.snapshot()
	found := false
	for _, up := range ups {
		if up["sessionUpdate"] == acp.UpdateAgentMessageChunk {
			if c, ok := up["content"].(map[string]any); ok && c["text"] == "pong" {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("本地命令输出未回显：%+v", ups)
	}
	if runner.TurnAddedMessages() != nil {
		t.Fatal("本地命令不应起跑模型轮次")
	}
}

func TestE2E_QueuedPromptDoesNotDuplicateUpdates(t *testing.T) {
	// 同一会话被并发提交时（客户端不该这么做，但排队续发会出现），
	// 两个投影器不能各自把对方的轮次画一遍。
	release := make(chan struct{})
	var once sync.Once
	runner := &scriptRunner{}
	runner.script = func(ctx context.Context, turnID string) {
		types.EmitTurnEventFor(ctx, turnID, types.EventText, types.DeltaPayload{Text: "turn-" + turnID})
		once.Do(func() {
			// 第一轮等第二个 prompt 进来再结束。
			select {
			case <-release:
			case <-ctx.Done():
			}
		})
	}
	client, _, _, _ := newE2EWithService(t, runner)
	client.initialize(t)
	sess := client.newSession(t, t.TempDir())

	first := make(chan struct{})
	go func() {
		defer close(first)
		var resp acp.SessionPromptResponse
		_ = client.conn.CallInto(context.Background(), "session/prompt", acp.SessionPromptRequest{
			SessionID: sess.SessionID,
			Prompt:    []acp.ContentBlock{acp.TextBlock("第一轮")},
		}, &resp)
	}()
	time.Sleep(50 * time.Millisecond)

	second := make(chan struct{})
	go func() {
		defer close(second)
		var resp acp.SessionPromptResponse
		_ = client.conn.CallInto(context.Background(), "session/prompt", acp.SessionPromptRequest{
			SessionID: sess.SessionID,
			Prompt:    []acp.ContentBlock{acp.TextBlock("第二轮")},
		}, &resp)
	}()
	time.Sleep(50 * time.Millisecond)
	close(release)

	select {
	case <-first:
	case <-time.After(5 * time.Second):
		t.Fatal("第一轮没有结束")
	}
	select {
	case <-second:
	case <-time.After(5 * time.Second):
		t.Fatal("第二轮没有结束")
	}

	ups, _ := client.snapshot()
	// 每轮只应出现一次自己的正文；重复投影会让同一段文本出现两次。
	seen := map[string]int{}
	for _, up := range ups {
		if up["sessionUpdate"] != acp.UpdateAgentMessageChunk {
			continue
		}
		if c, ok := up["content"].(map[string]any); ok {
			if text, ok := c["text"].(string); ok {
				seen[text]++
			}
		}
	}
	for text, n := range seen {
		if n > 1 {
			t.Fatalf("正文 %q 被投影了 %d 次（重复）：%+v", text, n, seen)
		}
	}
	// 两轮都必须投影出自己的正文：投影器若把上一轮的 turnID 认成本轮，
	// 本轮的正文会被整段丢弃（prompt 返回空响应）。
	if len(seen) != 2 {
		t.Fatalf("期望两轮各投影一段正文，实际 %d 段：%+v", len(seen), seen)
	}
}

func TestE2E_CancelQueuedPrompt(t *testing.T) {
	// 排队中的 prompt 收到 session/cancel 必须真的取消：
	// 只调 InterruptWithReason 对排队项无效（没有在跑的轮次），
	// 取消会被静默丢弃、排队项照常跑完。
	release := make(chan struct{})
	var once sync.Once
	runner := &scriptRunner{}
	runner.script = func(ctx context.Context, turnID string) {
		once.Do(func() {
			select {
			case <-release:
			case <-ctx.Done():
			}
		})
	}
	client, _, _, _ := newE2EWithService(t, runner)
	client.initialize(t)
	sess := client.newSession(t, t.TempDir())

	first := make(chan struct{})
	go func() {
		defer close(first)
		var resp acp.SessionPromptResponse
		_ = client.conn.CallInto(context.Background(), "session/prompt", acp.SessionPromptRequest{
			SessionID: sess.SessionID,
			Prompt:    []acp.ContentBlock{acp.TextBlock("第一轮")},
		}, &resp)
	}()
	time.Sleep(50 * time.Millisecond)

	second := make(chan acp.SessionPromptResponse, 1)
	go func() {
		var resp acp.SessionPromptResponse
		_ = client.conn.CallInto(context.Background(), "session/prompt", acp.SessionPromptRequest{
			SessionID: sess.SessionID,
			Prompt:    []acp.ContentBlock{acp.TextBlock("第二轮")},
		}, &resp)
		second <- resp
	}()
	time.Sleep(50 * time.Millisecond)

	// 取消：排队中的第二轮应被移出队列。
	if err := client.conn.Notify("session/cancel", acp.SessionIDParams{SessionID: sess.SessionID}); err != nil {
		t.Fatalf("发取消失败：%v", err)
	}
	close(release)

	select {
	case <-first:
	case <-time.After(5 * time.Second):
		t.Fatal("第一轮没有结束")
	}
	select {
	case resp := <-second:
		if resp.StopReason != acp.StopCancelled {
			t.Fatalf("排队项被取消后 stopReason = %q，期望 cancelled", resp.StopReason)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("排队项没有返回")
	}
}

func TestE2E_SessionListExcludesInternalSessions(t *testing.T) {
	runner := &scriptRunner{}
	client, _, _, store := newE2EWithService(t, runner)
	client.initialize(t)

	// 普通会话、子智能体会话、辅助侧栏会话、归档会话各一条。
	normal, err := store.CreateSession(t.TempDir(), "普通任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sub, err := store.CreateSession(t.TempDir(), "子代理")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	sub.TaskType = sessionstore.SubagentTaskType
	if err := store.SaveSession(sub); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	side, err := store.CreateSession(t.TempDir(), "侧栏对话")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	side.TaskType = sessionstore.SideChatTaskType
	if err := store.SaveSession(side); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	archived, err := store.CreateSession(t.TempDir(), "归档任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	archived.Archived = true
	if err := store.SaveSession(archived); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	var resp acp.SessionListResponse
	if rerr := client.conn.CallInto(context.Background(), "session/list", acp.SessionListRequest{}, &resp); rerr != nil {
		t.Fatalf("session/list: %v", rerr)
	}
	ids := map[string]bool{}
	for _, s := range resp.Sessions {
		ids[s.SessionID] = true
	}
	if !ids[normal.ID] {
		t.Fatal("普通会话应出现在列表里")
	}
	for name, id := range map[string]string{"子智能体": sub.ID, "辅助侧栏": side.ID, "归档": archived.ID} {
		if ids[id] {
			t.Fatalf("%s会话不应出现在列表里：%s", name, id)
		}
	}
}

func TestE2E_SessionMCPInjectionAndCleanup(t *testing.T) {
	runner := &scriptRunner{}
	var (
		mu       sync.Mutex
		injected map[string]config.MCPServerConfig
		cleared  []string
	)
	client, _, _, _ := newE2EWithService(t, runner, func(c *Config) {
		c.SetSessionMCPServers = func(_ string, servers map[string]config.MCPServerConfig) {
			mu.Lock()
			injected = servers
			mu.Unlock()
		}
		c.ClearSessionMCPServers = func(sessionID string) {
			mu.Lock()
			cleared = append(cleared, sessionID)
			mu.Unlock()
		}
	})
	client.initialize(t)

	var resp acp.SessionNewResponse
	if rerr := client.conn.CallInto(context.Background(), "session/new", acp.SessionNewRequest{
		Cwd: t.TempDir(),
		MCPServers: []acp.MCPServer{
			{Name: "editor-fs", Command: "/bin/mcp-fs", Args: []string{"--root", "/p"}},
			{Name: "broken"}, // 缺 command：跳过，但不能让 session/new 失败
		},
	}, &resp); rerr != nil {
		t.Fatalf("session/new: %v", rerr)
	}

	mu.Lock()
	got := injected
	mu.Unlock()
	if len(got) != 1 {
		t.Fatalf("应只注入 1 个可用 server，实际 %d：%+v", len(got), got)
	}
	if cfg := got["editor-fs"]; cfg.Command != "/bin/mcp-fs" || cfg.Type != "stdio" {
		t.Fatalf("注入配置错误：%+v", cfg)
	}

	// 关闭会话必须清理注入项，否则连接池会一直挂着编辑器的 server。
	if rerr := client.conn.CallInto(context.Background(), "session/close", acp.SessionIDParams{SessionID: resp.SessionID}, nil); rerr != nil {
		t.Fatalf("session/close: %v", rerr)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(cleared) != 1 || cleared[0] != resp.SessionID {
		t.Fatalf("close 未清理注入项：%v", cleared)
	}
}

func TestE2E_QuestionBecomesElicitation(t *testing.T) {
	// AskUserQuestion 走 plan.Controller 的阻塞提问；ACP 侧必须把它变成
	// elicitation/create 表单，并把用户的选择回填成答案。
	reg := plan.NewRegistry(func(string) *plan.Controller { return plan.NewController() })
	var (
		mu      sync.Mutex
		answers map[string]string
	)
	runner := &scriptRunner{}
	runner.script = func(ctx context.Context, turnID string) {
		ctrl := reg.For(tools.SessionFromContext(ctx))
		got, err := ctrl.AskQuestions(ctx, []plan.Question{{
			Header:   "数据库",
			Question: "用哪个数据库？",
			Options:  []plan.QuestionOption{{Label: "SQLite"}, {Label: "Postgres"}},
		}})
		if err != nil {
			t.Errorf("AskQuestions: %v", err)
		}
		mu.Lock()
		answers = got
		mu.Unlock()
	}

	store, err := sessionstore.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	svc := service.New(service.Deps{
		Store:   store,
		Runners: func(string, string) agentsession.TurnRunner { return runner },
		Plans:   func(sessionID string) *plan.Controller { return reg.For(sessionID) },
	})
	client, agent := newE2E(t, Config{Service: svc, Store: store})
	runner.mu.Lock()
	runner.broker = agent.Broker()
	runner.mu.Unlock()

	client.setElicitAnswer(map[string]any{"用哪个数据库？": "SQLite"})
	client.initialize(t)
	sess := client.newSession(t, t.TempDir())
	client.prompt(t, sess.SessionID, "帮我选个数据库")

	reqs := client.elicitations()
	if len(reqs) != 1 {
		t.Fatalf("期望 1 次 elicitation，实际 %d", len(reqs))
	}
	if reqs[0].Mode != acp.ElicitationModeForm {
		t.Fatalf("mode = %q", reqs[0].Mode)
	}
	props, ok := reqs[0].RequestedSchema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("schema 缺 properties：%+v", reqs[0].RequestedSchema)
	}
	prop, ok := props["用哪个数据库？"].(map[string]any)
	if !ok {
		t.Fatalf("schema 属性名应为问题原文：%+v", props)
	}
	if prop["type"] != "string" {
		t.Fatalf("单选应为 string：%+v", prop)
	}
	if enum, ok := prop["enum"].([]any); !ok || len(enum) != 2 {
		t.Fatalf("enum = %+v", prop["enum"])
	}

	mu.Lock()
	defer mu.Unlock()
	if answers["用哪个数据库？"] != "SQLite" {
		t.Fatalf("答案未回填：%+v", answers)
	}
}

func TestE2E_QuestionDeclinedWhenClientDeclines(t *testing.T) {
	reg := plan.NewRegistry(func(string) *plan.Controller { return plan.NewController() })
	var (
		mu       sync.Mutex
		declined bool
	)
	runner := &scriptRunner{}
	runner.script = func(ctx context.Context, turnID string) {
		ctrl := reg.For(tools.SessionFromContext(ctx))
		outcome, err := ctrl.AskQuestionsOutcome(ctx, []plan.Question{{
			Question: "继续吗？",
			Options:  []plan.QuestionOption{{Label: "是"}, {Label: "否"}},
		}})
		if err != nil {
			t.Errorf("AskQuestionsOutcome: %v", err)
		}
		mu.Lock()
		declined = outcome.Declined
		mu.Unlock()
	}

	store, err := sessionstore.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	svc := service.New(service.Deps{
		Store:   store,
		Runners: func(string, string) agentsession.TurnRunner { return runner },
		Plans:   func(sessionID string) *plan.Controller { return reg.For(sessionID) },
	})
	client, agent := newE2E(t, Config{Service: svc, Store: store})
	runner.mu.Lock()
	runner.broker = agent.Broker()
	runner.mu.Unlock()

	// elicitAnswer 为 nil → 测试客户端回 decline。
	client.initialize(t)
	sess := client.newSession(t, t.TempDir())
	client.prompt(t, sess.SessionID, "问一下")

	mu.Lock()
	defer mu.Unlock()
	if !declined {
		t.Fatal("客户端 decline 应让内核记为「忽略」")
	}
}

func TestE2E_AuthFlow(t *testing.T) {
	// 未配置模型时：initialize 广告 terminal 认证方式，session/new 回 -32000；
	// 配置好之后同一个客户端能正常开会话。
	isolateConfig(t)
	saveConfig(t, configRemoteWithoutKey())

	runner := &scriptRunner{}
	client, _, _, _ := newE2EWithService(t, runner)

	init := client.initialize(t)
	if init.AgentCapabilities.Auth == nil || init.AgentCapabilities.Auth.Status == nil {
		t.Fatalf("未声明 auth.status：%+v", init.AgentCapabilities.Auth)
	}
	if len(init.AuthMethods) != 1 || init.AuthMethods[0].Type != acp.AuthTypeTerminal {
		t.Fatalf("authMethods 错误：%+v", init.AuthMethods)
	}

	// 未认证：session/new 必须回 -32000，客户端据此弹登录入口。
	_, rerr := client.conn.Call(context.Background(), "session/new", acp.SessionNewRequest{
		Cwd: t.TempDir(), MCPServers: []acp.MCPServer{},
	})
	if rerr == nil || rerr.Code != acp.CodeAuthRequired {
		t.Fatalf("未认证时 session/new 应回 -32000，实际 %+v", rerr)
	}

	// auth/status 必须可读且不报 -32000（规范硬要求）。
	var status acp.AuthStatusResponse
	if rerr := client.conn.CallInto(context.Background(), "auth/status", nil, &status); rerr != nil {
		t.Fatalf("auth/status: %+v", rerr)
	}
	if status.State != acp.AuthUnauthenticated {
		t.Fatalf("state = %q", status.State)
	}

	// 模拟用户在终端完成登录（写配置）。
	saveConfig(t, configWith("https://api.example.com/v1", "sk-1"))

	// 登录后同一个连接就能开会话（客户端会重连并重新 initialize，这里直接验状态）。
	if rerr := client.conn.CallInto(context.Background(), "auth/status", nil, &status); rerr != nil {
		t.Fatalf("auth/status: %+v", rerr)
	}
	if status.State != acp.AuthAuthenticated {
		t.Fatalf("登录后 state = %q", status.State)
	}
	sess := client.newSession(t, t.TempDir())
	if sess.SessionID == "" {
		t.Fatal("登录后 session/new 应成功")
	}
}

// mustJSON 把负载序列化成事件 Payload。
func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return raw
}

func TestE2E_ChildSessionStreamsToClient(t *testing.T) {
	// ACP 规定子代理的消息以普通 session/update 到达，只是 sessionId 换成子会话。
	// 适配层要单独订阅子会话并转发，否则编辑器里只能看到「子代理在跑」。
	runner := &scriptRunner{}
	client, agent, svc, store := newE2EWithService(t, runner)
	client.initialize(t)
	sess := client.newSession(t, t.TempDir())

	child, err := store.CreateSession(t.TempDir(), "子代理")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	parent := agent.session(sess.SessionID)
	if parent == nil {
		t.Fatal("父会话未登记")
	}
	agent.startChildProjection(parent, types.SubagentEventPayload{
		AgentID:        "agent_1",
		ChildSessionID: child.ID,
		Prompt:         "调研一下仓库结构",
	})

	// 子会话产生正文与工具事件。
	svc.EmitTurnEvent(types.TurnEvent{
		SessionID: child.ID, TurnID: "turn_child", Seq: 1,
		Kind: types.EventText, Payload: mustJSON(t, types.DeltaPayload{Text: "子代理输出"}),
	})
	svc.EmitTurnEvent(types.TurnEvent{
		SessionID: child.ID, TurnID: "turn_child", Seq: 2,
		Kind: types.EventToolStart, Payload: mustJSON(t, types.ToolStartPayload{
			CallID: "c1", Name: "read", Input: `{"file_path":"/p/a.go"}`,
		}),
	})

	// 等投影协程把事件转发出去。
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(client.recordsFor(child.ID)) >= 3 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	ups := client.recordsFor(child.ID)
	if len(ups) < 3 {
		t.Fatalf("子会话更新不足（%d）：%+v", len(ups), ups)
	}

	// 第一条应是父→子的 session_message。
	first := ups[0]
	if first["sessionUpdate"] != acp.UpdateSessionMessage {
		t.Fatalf("第一条应是 session_message：%+v", first)
	}
	if first["senderSessionId"] != sess.SessionID || first["recipientSessionId"] != child.ID {
		t.Fatalf("session_message 归属错误：%+v", first)
	}
	content := first["content"].([]any)
	if len(content) != 1 || content[0].(map[string]any)["text"] != "调研一下仓库结构" {
		t.Fatalf("session_message 内容错误：%+v", content)
	}

	// 之后是子会话自己的正文与工具卡。
	var sawText, sawTool bool
	for _, up := range ups[1:] {
		switch up["sessionUpdate"] {
		case acp.UpdateAgentMessageChunk:
			if c, ok := up["content"].(map[string]any); ok && c["text"] == "子代理输出" {
				sawText = true
			}
		case acp.UpdateToolCall:
			if up["toolCallId"] == "c1" {
				sawTool = true
			}
		}
	}
	if !sawText || !sawTool {
		t.Fatalf("子会话事件未完整转发（text=%v tool=%v）：%+v", sawText, sawTool, ups)
	}

	// 子代理结束后停止转发。
	agent.stopChildProjection("agent_1")
	before := len(client.recordsFor(child.ID))
	svc.EmitTurnEvent(types.TurnEvent{
		SessionID: child.ID, TurnID: "turn_child", Seq: 3,
		Kind: types.EventText, Payload: mustJSON(t, types.DeltaPayload{Text: "结束后的输出"}),
	})
	time.Sleep(100 * time.Millisecond)
	if after := len(client.recordsFor(child.ID)); after != before {
		t.Fatalf("停止后仍在转发：%d → %d", before, after)
	}
}

func TestE2E_ChildProjectionStopsOnSessionClose(t *testing.T) {
	runner := &scriptRunner{}
	client, agent, svc, store := newE2EWithService(t, runner)
	client.initialize(t)
	sess := client.newSession(t, t.TempDir())

	child, err := store.CreateSession(t.TempDir(), "子代理")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	agent.startChildProjection(agent.session(sess.SessionID), types.SubagentEventPayload{
		AgentID: "agent_2", ChildSessionID: child.ID,
	})

	if rerr := client.conn.CallInto(context.Background(), "session/close", acp.SessionIDParams{SessionID: sess.SessionID}, nil); rerr != nil {
		t.Fatalf("session/close: %v", rerr)
	}

	before := len(client.recordsFor(child.ID))
	svc.EmitTurnEvent(types.TurnEvent{
		SessionID: child.ID, TurnID: "t", Seq: 1,
		Kind: types.EventText, Payload: mustJSON(t, types.DeltaPayload{Text: "x"}),
	})
	time.Sleep(100 * time.Millisecond)
	if after := len(client.recordsFor(child.ID)); after != before {
		t.Fatalf("会话关闭后仍在转发：%d → %d", before, after)
	}
}

func TestE2E_FirstTurnGeneratesTitle(t *testing.T) {
	// 客户端（Zed）的线程列表读 session/list 的 title。不生成的话
	// 永远显示「New xxx Thread」。
	runner := &scriptRunner{}
	var (
		mu       sync.Mutex
		gotSeed  string
		titleSet bool
	)
	client, _, _, _ := newE2EWithService(t, runner, func(c *Config) {
		c.GenerateTitle = func(_, seed string) string {
			mu.Lock()
			gotSeed = seed
			mu.Unlock()
			return "生成的标题"
		}
	})
	client.initialize(t)
	sess := client.newSession(t, t.TempDir())
	client.prompt(t, sess.SessionID, "帮我看看这个仓库的结构")

	// 标题生成是异步的，等它推 session_info_update。
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, up := range client.recordsFor(sess.SessionID) {
			if up["sessionUpdate"] == acp.UpdateSessionInfo && up["title"] == "生成的标题" {
				titleSet = true
			}
		}
		if titleSet {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !titleSet {
		t.Fatalf("没有收到 session_info_update：%+v", client.recordsFor(sess.SessionID))
	}
	mu.Lock()
	defer mu.Unlock()
	if gotSeed != "帮我看看这个仓库的结构" {
		t.Fatalf("标题种子 = %q", gotSeed)
	}
}

func TestE2E_BackgroundWakeTurnIsProjected(t *testing.T) {
	// 后台子代理/后台 bash 完成后，内核会起一个「唤醒轮次」把结果交给模型。
	// 它没有对应的 session/prompt——按 prompt 订阅就永远看不到这一轮的输出。
	// 常驻投影器必须把它也投影出去。
	runner := &scriptRunner{}
	client, _, svc, _ := newE2EWithService(t, runner)
	client.initialize(t)
	sess := client.newSession(t, t.TempDir())

	// 直接往会话事件流里发一轮（模拟唤醒轮次）。
	svc.EmitTurnEvent(types.TurnEvent{
		SessionID: sess.SessionID, TurnID: "wake_1", Seq: 1,
		Kind: types.EventTurnStarted, Payload: mustJSON(t, types.TurnStartedPayload{}),
	})
	svc.EmitTurnEvent(types.TurnEvent{
		SessionID: sess.SessionID, TurnID: "wake_1", Seq: 2,
		Kind: types.EventText, Payload: mustJSON(t, types.DeltaPayload{Text: "后台任务完成"}),
	})
	svc.EmitTurnEvent(types.TurnEvent{
		SessionID: sess.SessionID, TurnID: "wake_1", Seq: 3,
		Kind: types.EventTurnFinished, Payload: mustJSON(t, types.TurnFinishedPayload{Status: "completed"}),
	})

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, up := range client.recordsFor(sess.SessionID) {
			if up["sessionUpdate"] == acp.UpdateAgentMessageChunk {
				if c, ok := up["content"].(map[string]any); ok && c["text"] == "后台任务完成" {
					return
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("唤醒轮次没有被投影：%+v", client.recordsFor(sess.SessionID))
}

func TestE2E_LoadReplaysCompactionBoundary(t *testing.T) {
	runner := &scriptRunner{}
	client, _, svc, store := newE2EWithService(t, runner)
	client.initialize(t)

	ctx := context.Background()
	sess, err := svc.CreateSession(ctx, service.CreateSessionRequest{WorkspacePath: t.TempDir(), Channel: "acp"})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	loaded, err := svc.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	loaded.Messages = []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("旧问题")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("旧回答")},
	}
	types.EnsureMessageIDs(loaded.Messages, loaded.ID)
	loaded.CompactBoundary = &types.CompactBoundary{
		ID: "cmp_1", Summary: "摘要",
		CoverFromID: loaded.Messages[0].ID, CoverToID: loaded.Messages[1].ID,
		PreTokens: 1000, PostTokens: 100, Trigger: "auto",
	}
	if err := store.SaveSession(loaded); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	if rerr := client.conn.CallInto(ctx, "session/load", acp.SessionLoadRequest{
		SessionID: sess.ID, Cwd: loaded.WorkspacePath, MCPServers: []acp.MCPServer{},
	}, nil); rerr != nil {
		t.Fatalf("session/load: %v", rerr)
	}

	var sawCompaction bool
	for _, up := range client.recordsFor(sess.ID) {
		if up["sessionUpdate"] == acp.UpdateCompaction && up["compactionId"] == "cmp_1" {
			sawCompaction = true
		}
	}
	if !sawCompaction {
		t.Fatalf("回放没有压缩边界：%+v", client.recordsFor(sess.ID))
	}
}
