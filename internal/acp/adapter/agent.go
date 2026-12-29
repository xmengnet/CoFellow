package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"liyp.cc/cofellow/internal/acp"
	"liyp.cc/cofellow/internal/agent/service"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// drainTimeout 是 prompt 收尾时等待事件排空的上限。
//
// 规范要求 session/prompt 的响应必须在所有 session/update 之后发出。
// 正常情况下 turn.finished 一到就排空完毕；这个上限只防「事件环卡住」
// 把整个请求挂死。
const drainTimeout = 2 * time.Second

// ModelChoice 是一个可选的模型（configOptions 的 model 项）。
type ModelChoice struct {
	// Value 是提交给 set_config_option 的值，形如 "providerID/modelID"。
	Value string
	Name  string
	Desc  string
}

// Config 是适配层的宿主依赖。除 Service 外都可为 nil（对应能力不暴露）。
type Config struct {
	// Service 是 Agent 服务层，唯一业务入口。
	Service *service.Service
	// Store 是会话存储（session/load、session/list 用）。
	Store session.Store
	// Version 是 agentInfo.version。
	Version string
	// Logf 是诊断日志出口，必须写 stderr。
	Logf func(format string, args ...any)

	// Models 返回可选模型列表；nil 表示不暴露模型选择。
	Models func() []ModelChoice
	// SessionModel 返回会话当前模型（providerID, modelID, reasoning）。
	SessionModel func(sessionID string) (providerID, modelID, reasoning string)
	// SetModel 切换会话模型。
	SetModel func(sessionID, providerID, modelID, reasoning string)
	// ReasoningLevels 返回会话当前模型支持的思考档位；nil 表示不暴露该项。
	ReasoningLevels func(sessionID string) []string
	// ContextWindow 返回会话当前模型的上下文窗口（usage_update 的 size）。
	ContextWindow func(sessionID string) int
	// GenerateTitle 为会话生成标题；返回空串表示不生成。
	// 首轮结束后调用一次，成功后发 session_info_update。
	GenerateTitle func(sessionID, seed string) string
	// SessionMode 返回会话当前权限档位（guarded/build/edit/yolo）。
	SessionMode func(sessionID string) string
	// SetMode 切换会话权限档位。
	SetMode func(sessionID, mode string)
	// SessionPlanEnabled 返回会话是否处于计划模式。
	SessionPlanEnabled func(sessionID string) bool
	// SetPlanEnabled 切换计划模式。
	SetPlanEnabled func(sessionID string, enabled bool)

	// Commands 返回可用斜杠命令。
	Commands func() []acp.AvailableCommand
	// RunCommand 本地执行一条斜杠命令。ok=false 表示不是命令，按普通文本处理。
	RunCommand func(ctx context.Context, sessionID, line string) (output string, ok bool, err error)

	// SetSessionMCPServers 注入会话级 MCP server（ACP session/new 的 mcpServers）。
	// nil 表示不支持会话级注入（此时只记日志）。
	SetSessionMCPServers func(sessionID string, servers map[string]config.MCPServerConfig)
	// ClearSessionMCPServers 清理会话级 MCP server（close/delete 时调用）。
	ClearSessionMCPServers func(sessionID string)

	// Diff 返回写文件类工具的 diff 内容（P1）。ok=false 时退化为文本输出。
	Diff func(sessionID, callID string) (path string, oldText *string, newText string, ok bool)
	// PreviewDiff 在工具**执行前**用「入参 + 当前文件」算出将要产生的 diff。
	//
	// 与 Diff 互补：Diff 读的是写前镜像（执行后才存在），只能用于结算；
	// 审批请求与工具卡要在执行前展示 proposed change，否则用户是「盲批」，
	// 编辑器也画不出原生 diff 卡。
	PreviewDiff func(cwd, toolName, input string) (path string, oldText *string, newText string, ok bool)
	// DefaultModel 返回全局默认模型（providerID, modelID, reasoning）。
	//
	// 会话还没有显式选模型时，configOptions 用它作为「当前值」：回落到
	// 模型列表第一项会谎报成另一个模型（运行时实际用的是全局 selection）。
	DefaultModel func() (providerID, modelID, reasoning string)
	// PlanEntries 返回会话当前待办，用于 plan 更新。
	PlanEntries func(sessionID string) []acp.PlanEntry
}

// Agent 是 ACP Agent 侧的实现：把 JSON-RPC 方法翻译成 service 调用。
type Agent struct {
	conn *acp.Conn
	cfg  Config

	mu          sync.Mutex
	sessions    map[string]*sessionState
	clientCaps  acp.ClientCapabilities
	initialized bool

	broker *Broker

	// children 管理子会话投影订阅（子代理事件转发给客户端）。
	children childProjections

	// elicitMu 保护 elicit：requestID → 在等的 elicitation 取消函数。
	// 内核收口（超时/停止）时要取消它，否则客户端会挂着一张无效表单。
	elicitMu sync.Mutex
	elicit   map[string]context.CancelFunc
}

// New 创建适配层。调用方随后必须调 Register 注册方法。
func New(conn *acp.Conn, cfg Config) *Agent {
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {}
	}
	a := &Agent{
		conn:     conn,
		cfg:      cfg,
		sessions: make(map[string]*sessionState),
	}
	a.broker = &Broker{conn: conn, agent: a}
	a.elicit = make(map[string]context.CancelFunc)
	return a
}

// Register 把所有方法挂到连接上。
//
// 除 initialize 外全部经过 requireInit：规范要求 initialize 之前收到其它
// 请求必须回 -32600，而不是「看起来能用但能力没协商」。
func (a *Agent) Register() {
	// initialize 必须同步执行：紧随其后的 session/new 依赖协商结果。
	a.conn.HandleSync("initialize", a.handleInitialize)
	a.conn.Handle("session/new", a.requireInit(a.handleSessionNew))
	a.conn.Handle("session/load", a.requireInit(a.handleSessionLoad))
	a.conn.Handle("session/resume", a.requireInit(a.handleSessionResume))
	a.conn.Handle("session/prompt", a.requireInit(a.handlePrompt))
	a.conn.Handle("session/list", a.requireInit(a.handleSessionList))
	a.conn.Handle("session/delete", a.requireInit(a.handleSessionDelete))
	a.conn.Handle("session/close", a.requireInit(a.handleSessionClose))
	a.conn.Handle("session/set_title", a.requireInit(a.handleSetTitle))
	a.conn.Handle("session/set_mode", a.requireInit(a.handleSetMode))
	a.conn.Handle("session/set_config_option", a.requireInit(a.handleSetConfigOption))
	a.conn.Handle("session/options", a.requireInit(a.handleSessionOptions))
	a.conn.Handle("auth/status", a.requireInit(a.handleAuthStatus))
	a.conn.Handle("authenticate", a.requireInit(a.handleAuthenticate))
	a.conn.Handle("logout", a.requireInit(a.handleLogout))

	a.conn.HandleNotify("session/cancel", a.handleCancel)
	a.conn.HandleNotify("$/cancel_request", a.handleCancelRequest)
}

// requireInit 包一层「必须先 initialize」的检查。
func (a *Agent) requireInit(h acp.Handler) acp.Handler {
	return func(ctx context.Context, params json.RawMessage) (any, *acp.Error) {
		a.mu.Lock()
		ok := a.initialized
		a.mu.Unlock()
		if !ok {
			return nil, acp.ErrInvalidRequest("必须先调用 initialize")
		}
		return h(ctx, params)
	}
}

// trackElicitation 登记一条在等的 elicitation 请求。
func (a *Agent) trackElicitation(requestID string, cancel context.CancelFunc) {
	if requestID == "" {
		return
	}
	a.elicitMu.Lock()
	defer a.elicitMu.Unlock()
	if a.elicit == nil {
		a.elicit = make(map[string]context.CancelFunc)
	}
	a.elicit[requestID] = cancel
}

// untrackElicitation 注销一条 elicitation 请求。
func (a *Agent) untrackElicitation(requestID string) {
	a.elicitMu.Lock()
	defer a.elicitMu.Unlock()
	delete(a.elicit, requestID)
}

// cancelElicitation 取消某条 elicitation 请求（内核已收口时调用）。
func (a *Agent) cancelElicitation(requestID string) {
	a.elicitMu.Lock()
	cancel := a.elicit[requestID]
	delete(a.elicit, requestID)
	a.elicitMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Broker 返回权限桥（实现 permission.Broker），由宿主注入 Runtime。
func (a *Agent) Broker() *Broker { return a.broker }

func (a *Agent) logf(format string, args ...any) { a.cfg.Logf(format, args...) }

func (a *Agent) version() string {
	if a.cfg.Version == "" {
		return "0.0.0"
	}
	return a.cfg.Version
}

// session 取会话状态；不存在返回 nil。
func (a *Agent) session(id string) *sessionState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sessions[id]
}

// resolveSession 把任意内部会话 ID 解析到它所属的 ACP 会话。
//
// 为什么需要：子智能体（Agent 工具）跑在**子会话**里，它的工具审批
// 带着子会话 ID 进来。子会话不是 ACP 会话，直接按 ID 查会查不到，
// 审批就会被降级成拒绝——表现为「子代理什么都干不了」。
// 这里沿 ParentSessionID 往上走，找到最近的 ACP 会话。
func (a *Agent) resolveSession(id string) *sessionState {
	if st := a.session(id); st != nil {
		return st
	}
	if a.cfg.Store == nil || strings.TrimSpace(id) == "" {
		return nil
	}
	cur := id
	// 深度上限防环（历史数据里理论上不该有环，但坏数据不该让审批卡死）。
	for depth := 0; depth < 8; depth++ {
		sess, err := a.cfg.Store.LoadSession(cur)
		if err != nil || sess == nil {
			return nil
		}
		parent := strings.TrimSpace(sess.ParentSessionID)
		if parent == "" {
			return nil
		}
		if st := a.session(parent); st != nil {
			return st
		}
		cur = parent
	}
	return nil
}

func (a *Agent) putSession(st *sessionState) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sessions[st.id] = st
}

func (a *Agent) dropSession(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.sessions, id)
}

func (a *Agent) caps() acp.ClientCapabilities {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.clientCaps
}

// supports 判断客户端是否声明了某项能力。
func (a *Agent) supports(fn func(acp.ClientCapabilities) bool) bool {
	return fn(a.caps())
}

// ---------------------------------------------------------------------------
// initialize
// ---------------------------------------------------------------------------

func (a *Agent) handleInitialize(_ context.Context, params json.RawMessage) (any, *acp.Error) {
	var req acp.InitializeRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, acp.ErrInvalidParams(err.Error())
	}
	if req.ProtocolVersion <= 0 {
		return nil, acp.ErrInvalidParams("protocolVersion 必须是正整数")
	}

	a.mu.Lock()
	a.clientCaps = req.ClientCapabilities
	a.initialized = true
	a.mu.Unlock()

	if req.ClientInfo != nil {
		a.logf("acp: 客户端 %s %s（协议 v%d）", req.ClientInfo.Name, req.ClientInfo.Version, req.ProtocolVersion)
	}
	if req.ProtocolVersion != acp.ProtocolVersion {
		a.logf("acp: 客户端请求协议 v%d，本实现只支持 v%d", req.ProtocolVersion, acp.ProtocolVersion)
	}

	return acp.InitializeResponse{
		ProtocolVersion:   acp.ProtocolVersion,
		AgentCapabilities: a.agentCapabilities(),
		AgentInfo: &acp.Implementation{
			Name:    "cofellow",
			Title:   "CoFellow",
			Version: a.version(),
		},
		AuthMethods: a.authMethods(),
	}, nil
}

func (a *Agent) agentCapabilities() acp.AgentCapabilities {
	return acp.AgentCapabilities{
		LoadSession: true,
		PromptCapabilities: &acp.PromptCapabilities{
			Image:           true,
			EmbeddedContext: true,
		},
		MCPCapabilities: &acp.MCPCapabilities{HTTP: true},
		SessionCapabilities: &acp.AgentSessionCapabilities{
			List:    &struct{}{},
			Delete:  &struct{}{},
			Resume:  &struct{}{},
			Close:   &struct{}{},
			Title:   &struct{}{},
			Options: &struct{}{},
		},
		// 认证：status 让客户端在开会话前就能问「要不要登录」，
		// logout 让用户能主动结束已认证状态。
		Auth: &acp.AgentAuthCapabilities{
			Logout: &struct{}{},
			Status: &struct{}{},
		},
	}
}

// ---------------------------------------------------------------------------
// 会话生命周期
// ---------------------------------------------------------------------------

func (a *Agent) handleSessionNew(ctx context.Context, params json.RawMessage) (any, *acp.Error) {
	var req acp.SessionNewRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, acp.ErrInvalidParams(err.Error())
	}
	cwd, rerr := normalizeCwd(req.Cwd)
	if rerr != nil {
		return nil, rerr
	}
	// 没有可用模型时不能开会话：规范允许 session/new 返回 auth_required，
	// 客户端据此弹出登录入口。不拦的话用户会看到一个「能发消息但永远失败」的会话。
	if state, _ := a.authState(); state == acp.AuthUnauthenticated {
		return nil, acp.ErrAuthRequired("尚未配置模型：请在 CoFellow 桌面端配置，或在终端运行 cofellow-acp --login")
	}
	if a.cfg.Service == nil {
		return nil, acp.ErrInternal("服务层未接线")
	}

	sess, err := a.cfg.Service.CreateSession(ctx, service.CreateSessionRequest{
		WorkspacePath: cwd,
		Channel:       "acp",
	})
	if err != nil {
		return nil, acp.ErrInternal(err.Error())
	}

	st := newSessionState(sess.ID, cwd)
	a.putSession(st)
	a.logf("acp: 新建会话 %s（cwd=%s）", sess.ID, cwd)
	a.applyMCPServers(sess.ID, req.MCPServers)
	a.startProjector(st)

	a.sendCommands(st)
	return acp.SessionNewResponse{
		SessionID:     sess.ID,
		Modes:         a.modeState(st),
		ConfigOptions: a.configOptions(st),
	}, nil
}

func (a *Agent) handleSessionLoad(ctx context.Context, params json.RawMessage) (any, *acp.Error) {
	return a.loadOrResume(ctx, params, true)
}

func (a *Agent) handleSessionResume(ctx context.Context, params json.RawMessage) (any, *acp.Error) {
	return a.loadOrResume(ctx, params, false)
}

func (a *Agent) loadOrResume(_ context.Context, params json.RawMessage, replay bool) (any, *acp.Error) {
	var req acp.SessionLoadRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, acp.ErrInvalidParams(err.Error())
	}
	if strings.TrimSpace(req.SessionID) == "" {
		return nil, acp.ErrInvalidParams("sessionId 不能为空")
	}
	if a.cfg.Store == nil {
		return nil, acp.ErrInternal("会话存储未接线")
	}
	sess, err := a.cfg.Store.LoadSession(req.SessionID)
	if err != nil || sess == nil {
		return nil, acp.ErrSessionNotFound(req.SessionID)
	}

	cwd := sess.WorkspacePath
	if cwd == "" {
		cwd = req.Cwd
	}
	if req.Cwd != "" && sess.WorkspacePath != "" && !samePath(req.Cwd, sess.WorkspacePath) {
		a.logf("acp: 会话 %s 的 cwd 与请求不一致（会话 %s，请求 %s），以会话记录为准",
			req.SessionID, sess.WorkspacePath, req.Cwd)
	}

	st := newSessionState(sess.ID, cwd)
	a.putSession(st)
	a.applyMCPServers(sess.ID, req.MCPServers)
	// 恢复会话自己的权限档位：sessionMode 先读运行时模式，不在这里落一次
	// 的话加载的会话会一直用全局档位（界面显示会话档位、实际按全局跑）。
	if mode := strings.TrimSpace(sess.PermissionMode); mode != "" && a.cfg.SetMode != nil {
		a.cfg.SetMode(sess.ID, mode)
	}

	if replay {
		// 回放前先停掉在跑的轮次：否则回放的历史与实时事件交错，
		// 客户端会看到重复/乱序的消息。
		if a.cfg.Service != nil {
			_ = a.cfg.Service.InterruptWithReason(sess.ID, "acp-load")
		}
		a.replayHistory(st, sess)
	}
	// 回放完再挂投影器：先订阅会把回放期间的事件也投影一遍，历史重复。
	a.startProjector(st)
	a.sendCommands(st)
	// 返回会话实际生效的配置：客户端据此校正模型/档位显示，
	// 否则加载的会话在编辑器里显示默认值、实际跑会话记录里的另一套。
	return acp.SessionLoadResponse{
		Modes:         a.modeState(st),
		ConfigOptions: a.configOptions(st),
	}, nil
}

func (a *Agent) handleSessionList(_ context.Context, params json.RawMessage) (any, *acp.Error) {
	var req acp.SessionListRequest
	if len(params) > 0 {
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, acp.ErrInvalidParams(err.Error())
		}
	}
	if a.cfg.Store == nil {
		return nil, acp.ErrInternal("会话存储未接线")
	}
	metas, err := a.cfg.Store.ListSessions()
	if err != nil {
		return nil, acp.ErrInternal(err.Error())
	}
	out := make([]acp.SessionInfo, 0, len(metas))
	for _, m := range metas {
		// 只列「用户能继续对话」的会话：子智能体与辅助侧栏对话是内部产物，
		// 归档会话也不该出现在编辑器的会话选择器里。
		if m.TaskType == session.SubagentTaskType || m.TaskType == session.SideChatTaskType || m.Archived {
			continue
		}
		if req.Cwd != "" && m.WorkspacePath != "" && !samePath(req.Cwd, m.WorkspacePath) {
			continue
		}
		out = append(out, acp.SessionInfo{
			SessionID: m.ID,
			Cwd:       m.WorkspacePath,
			Title:     m.Title,
			UpdatedAt: m.UpdatedAt.UTC().Format(time.RFC3339),
		})
	}
	return acp.SessionListResponse{Sessions: out}, nil
}

func (a *Agent) handleSessionDelete(_ context.Context, params json.RawMessage) (any, *acp.Error) {
	var req acp.SessionIDParams
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, acp.ErrInvalidParams(err.Error())
	}
	if a.cfg.Store == nil {
		return nil, acp.ErrInternal("会话存储未接线")
	}
	// 先停掉在跑的轮次，并等它收尾：收尾路径会 SaveSession，
	// 删完立刻返回的话刚删掉的会话会被写回存储。
	if a.cfg.Service != nil {
		_ = a.cfg.Service.InterruptWithReason(req.SessionID, "acp-delete")
		a.cfg.Service.DropSession(req.SessionID)
		if st := a.session(req.SessionID); st != nil {
			deadline := time.Now().Add(2 * time.Second)
			for st.isRunning() && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
		}
	}
	// 幂等：不存在也返回成功（规范要求客户端把 -32002 当成功，我们干脆不报）。
	if err := a.cfg.Store.DeleteSession(req.SessionID); err != nil {
		a.logf("acp: 删除会话 %s 失败：%v", req.SessionID, err)
	}
	a.clearMCPServers(req.SessionID)
	a.dropSession(req.SessionID)
	return map[string]any{}, nil
}

func (a *Agent) handleSessionClose(_ context.Context, params json.RawMessage) (any, *acp.Error) {
	var req acp.SessionIDParams
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, acp.ErrInvalidParams(err.Error())
	}
	if a.cfg.Service != nil {
		_ = a.cfg.Service.InterruptWithReason(req.SessionID, "acp-close")
		a.cfg.Service.DropSession(req.SessionID)
	}
	a.clearMCPServers(req.SessionID)
	a.stopChildProjectionsFor(req.SessionID)
	if st := a.session(req.SessionID); st != nil {
		a.stopProjector(st)
	}
	a.dropSession(req.SessionID)
	return map[string]any{}, nil
}

func (a *Agent) handleSetTitle(_ context.Context, params json.RawMessage) (any, *acp.Error) {
	var req acp.SetTitleRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, acp.ErrInvalidParams(err.Error())
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		return nil, acp.ErrInvalidParams("title 不能为空")
	}
	if a.cfg.Store == nil {
		return nil, acp.ErrInternal("会话存储未接线")
	}
	if err := a.cfg.Store.RenameSession(req.SessionID, title); err != nil {
		return nil, acp.ErrSessionNotFound(req.SessionID)
	}
	if st := a.session(req.SessionID); st != nil {
		a.sendUpdate(st, acp.NewSessionInfoUpdate(title))
	}
	return acp.SetTitleResponse{Title: title}, nil
}

func (a *Agent) handleSessionOptions(_ context.Context, params json.RawMessage) (any, *acp.Error) {
	var req acp.SessionListRequest
	if len(params) > 0 {
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, acp.ErrInvalidParams(err.Error())
		}
	}
	// session/options 在会话存在之前调用：用空会话 ID 取默认值。
	st := &sessionState{id: ""}
	return map[string]any{
		"configOptions": a.configOptions(st),
		"modes":         a.modeState(st),
	}, nil
}

// ---------------------------------------------------------------------------
// prompt / cancel
// ---------------------------------------------------------------------------

func (a *Agent) handlePrompt(ctx context.Context, params json.RawMessage) (any, *acp.Error) {
	var req acp.SessionPromptRequest
	if err := json.Unmarshal(params, &req); err != nil {
		return nil, acp.ErrInvalidParams(err.Error())
	}
	st := a.session(req.SessionID)
	if st == nil {
		return nil, acp.ErrSessionNotFound(req.SessionID)
	}

	// 先校验参数再检查接线：参数错误是客户端的问题，应该拿到 -32602，
	// 而不是被「服务层未接线」这种内部错误盖住。
	content, display, cerr := contentFromPrompt(req.Prompt)
	if cerr != nil {
		return nil, cerr
	}
	if strings.TrimSpace(display) == "" && len(content.Blocks) == 0 {
		return nil, acp.ErrInvalidParams("prompt 不能为空")
	}
	if a.cfg.Service == nil {
		return nil, acp.ErrInternal("服务层未接线")
	}

	// 本地斜杠命令：命中命令目录就本地执行，不发给模型。
	if out, ok := a.runLocalCommand(ctx, st, display); ok {
		a.sendUpdate(st, acp.NewMessageChunk(acp.UpdateAgentMessageChunk, "msg_cmd_"+st.id, acp.TextBlock(out)))
		return acp.SessionPromptResponse{StopReason: acp.StopEndTurn}, nil
	}

	if st.isRunning() {
		// 规范要求一个会话同时只有一个 prompt。我们排队（Execute 内部会排队），
		// 但记一条日志，便于排查客户端行为异常。
		a.logf("acp: 会话 %s 已有轮次在跑，新 prompt 将排队", st.id)
	}

	st.beginTurn("")
	defer st.setIdle()

	// 可取消执行：session/cancel 与 $/cancel_request 都要能把**排队中**的
	// 提交移出队列。Execute 只等结果，排队项会照常跑完。
	pctx, pcancel := context.WithCancel(ctx)
	st.setPromptCancel(pcancel)
	defer func() {
		st.takePromptCancel()
		pcancel()
	}()

	done, err := a.cfg.Service.ExecuteCancellable(pctx, service.Submission{
		SessionID:   st.id,
		Content:     content,
		DisplayText: display,
		Channel:     "acp",
	})

	// 投影由常驻投影器负责（见 startProjector）。这里只等它把本轮的
	// turn.finished 投影完——规范要求 prompt 响应在所有 update 之后。
	if err == nil {
		if !st.waitTurnProjected(done.Outcome.TurnID, drainTimeout) {
			a.logf("acp: 会话 %s 的轮次 %s 投影超时，仍有 update 未发出", st.id, done.Outcome.TurnID)
		}
	}

	// 首轮成功后异步生成会话标题：客户端（Zed）的线程列表读的是
	// session/list 的 title，不生成的话永远显示「New xxx Thread」。
	if err == nil && done.Err == nil && !done.Outcome.Interrupted() {
		a.maybeGenerateTitle(st, display)
	}

	return a.promptResult(st, done, err)
}

// promptResult 把一轮结果翻译成 prompt 响应或错误。
func (a *Agent) promptResult(st *sessionState, done service.TurnDone, err error) (any, *acp.Error) {
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			st.finishTurn(acp.StopCancelled)
			return acp.SessionPromptResponse{StopReason: acp.StopCancelled}, nil
		}
		return nil, acp.ErrInternal(err.Error())
	}
	if done.Outcome.Interrupted() {
		st.finishTurn(acp.StopCancelled)
		return acp.SessionPromptResponse{StopReason: acp.StopCancelled}, nil
	}
	if done.Err != nil {
		return nil, acp.ErrInternal(done.Err.Error())
	}
	if done.Outcome.Err != nil {
		return nil, acp.ErrInternal(done.Outcome.Err.Error())
	}
	return acp.SessionPromptResponse{StopReason: st.stopReason()}, nil
}

func (a *Agent) handleCancel(params json.RawMessage) {
	var req acp.SessionIDParams
	if err := json.Unmarshal(params, &req); err != nil {
		return
	}
	st := a.session(req.SessionID)
	if st == nil {
		return
	}
	st.markCancelled()
	// 先取消在等的审批请求：否则工具会卡在等审批，Interrupt 也收不回来。
	a.broker.cancelSession(req.SessionID)
	// 取消 prompt 的 ctx：排队中的提交会被移出队列，在跑的轮次会被打断。
	// 只调 InterruptWithReason 对排队项无效（没有在跑的轮次），取消会被丢弃。
	if cancel := st.takePromptCancel(); cancel != nil {
		cancel()
	}
	if a.cfg.Service != nil {
		_ = a.cfg.Service.InterruptWithReason(req.SessionID, "acp-cancel")
	}
	a.logf("acp: 会话 %s 收到取消", req.SessionID)
}

func (a *Agent) handleCancelRequest(params json.RawMessage) {
	var req struct {
		RequestID json.RawMessage `json:"requestId"`
	}
	if err := json.Unmarshal(params, &req); err != nil {
		return
	}
	if len(req.RequestID) == 0 {
		return
	}
	if a.conn.CancelInbound(req.RequestID) {
		a.logf("acp: 取消在飞请求 %s", string(req.RequestID))
	}
}

// ---------------------------------------------------------------------------
// 辅助
// ---------------------------------------------------------------------------

// normalizeCwd 校验并归一化工作目录。规范要求绝对路径。
func normalizeCwd(cwd string) (string, *acp.Error) {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return "", acp.ErrInvalidParams("cwd 不能为空")
	}
	if !filepath.IsAbs(cwd) {
		return "", acp.ErrInvalidParams(fmt.Sprintf("cwd 必须是绝对路径：%s", cwd))
	}
	return filepath.Clean(cwd), nil
}

// samePath 比较两个路径是否指向同一目录（容忍末尾分隔符与相对写法）。
func samePath(a, b string) bool {
	ca, errA := filepath.Abs(a)
	cb, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return a == b
	}
	return filepath.Clean(ca) == filepath.Clean(cb)
}

// applyMCPServers 把客户端要求的 MCP server 注入到该会话。
//
// 宿主没接线时只记日志：不能静默假装连上了，也不能因此拒绝 session/new。
func (a *Agent) applyMCPServers(sessionID string, servers []acp.MCPServer) {
	if len(servers) == 0 {
		return
	}
	names := make([]string, 0, len(servers))
	for _, s := range servers {
		names = append(names, s.Name)
	}
	if a.cfg.SetSessionMCPServers == nil {
		a.logf("acp: 会话 %s 请求 %d 个 MCP server（%s），宿主未接线会话级注入，已忽略",
			sessionID, len(servers), strings.Join(names, ", "))
		return
	}
	converted := mcpServersFromACP(servers, a.logf)
	if len(converted) == 0 {
		return
	}
	a.cfg.SetSessionMCPServers(sessionID, converted)
	a.logf("acp: 会话 %s 注入 %d 个 MCP server（%s）", sessionID, len(converted), strings.Join(names, ", "))
}

// clearMCPServers 清理会话级 MCP server。
func (a *Agent) clearMCPServers(sessionID string) {
	if a.cfg.ClearSessionMCPServers == nil {
		return
	}
	a.cfg.ClearSessionMCPServers(sessionID)
}

// contentFromPrompt 把 ACP 内容块转成内核消息内容，并生成展示文本。
func contentFromPrompt(blocks []acp.ContentBlock) (types.ModelMessageContent, string, *acp.Error) {
	var parts []types.ContentBlock
	var display []string
	for _, b := range blocks {
		switch b.Type {
		case acp.ContentText:
			parts = append(parts, types.ContentBlock{Type: types.BlockText, Text: b.Text})
			display = append(display, b.Text)
		case acp.ContentImage:
			if b.Data == "" {
				continue
			}
			mime := b.MIMEType
			if mime == "" {
				mime = "image/png"
			}
			parts = append(parts, types.ContentBlock{
				Type:      types.BlockImage,
				DataURL:   "data:" + mime + ";base64," + b.Data,
				MediaType: mime,
			})
			display = append(display, "[图片]")
		case acp.ContentResourceLink:
			// 转成文本而不是 BlockResourceLink：模型层（openai/anthropic/responses）
			// 只认 text/image/file，resource_link 会被静默丢弃——用户 @ 的文件
			// 就凭空消失了。写成 @路径 让模型自己用 read 工具去读，与桌面端
			// @ 提及的语义一致。
			ref := b.Name
			if ref == "" {
				ref = b.URI
			}
			mention := "@" + ref
			parts = append(parts, types.ContentBlock{Type: types.BlockText, Text: mention})
			display = append(display, mention)
		case acp.ContentResource:
			if b.Resource == nil {
				continue
			}
			if b.Resource.Text != "" {
				parts = append(parts, types.ContentBlock{Type: types.BlockText, Text: b.Resource.Text})
				display = append(display, b.Resource.URI)
			}
		default:
			// 未声明支持的类型（audio 等）直接忽略，不报错：
			// 客户端可能按自己的理解多塞一块，拒绝整条 prompt 体验更差。
			a := b.Type
			_ = a
		}
	}

	text := strings.Join(display, "\n")
	if len(parts) == 1 && parts[0].Type == types.BlockText {
		return types.ModelMessageContent{IsText: true, Text: parts[0].Text}, text, nil
	}
	if len(parts) == 0 {
		return types.ModelMessageContent{}, text, nil
	}
	return types.ModelMessageContent{Blocks: parts}, text, nil
}

// runLocalCommand 尝试把输入当斜杠命令本地执行。
func (a *Agent) runLocalCommand(ctx context.Context, st *sessionState, line string) (string, bool) {
	if a.cfg.RunCommand == nil {
		return "", false
	}
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "/") {
		return "", false
	}
	out, ok, err := a.cfg.RunCommand(ctx, st.id, trimmed)
	if err != nil {
		return "命令执行失败：" + err.Error(), true
	}
	if !ok {
		return "", false
	}
	return out, true
}

// maybeGenerateTitle 在首轮结束后生成会话标题并推 session_info_update。
//
// 只做一次（sessionState.titleTried），且只在标题仍是自动派生值时写回：
// 用户手动改过标题（session/set_title）就不再覆盖。
func (a *Agent) maybeGenerateTitle(st *sessionState, seed string) {
	if a.cfg.GenerateTitle == nil || a.cfg.Store == nil || strings.TrimSpace(seed) == "" {
		return
	}
	if !st.markTitleTried() {
		return
	}
	go func() {
		title := a.cfg.GenerateTitle(st.id, seed)
		if title == "" {
			return
		}
		sess, err := a.cfg.Store.LoadSession(st.id)
		if err != nil || sess == nil {
			return
		}
		// CAS：标题已被用户改过就放弃，不覆盖。
		ok, err := a.cfg.Store.UpdateGeneratedTitle(st.id, sess.Title, title)
		if err != nil || !ok {
			return
		}
		a.sendUpdate(st, acp.NewSessionInfoUpdate(title))
	}()
}
