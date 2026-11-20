package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"zcode-go/internal/core/permission"
)

// 本文件承载「工具执行前必须询问用户」的交互审批链（parity spec P0-1 §2.6）。
//
// 改造前：权限服务在内核里完整存在，但 TurnLoop 从未拿到 Checker——
// SetPermissionBroker 只有定义没有调用点，于是 guard 档位、Plan 只读闸门、
// 方案批准后的 allowed_prompts 授权三条语义全部空转：模型在计划模式下照样写文件。
//
// 改造后：ChatApp 实现 permission.Broker，把 Ask 变成真实的模态审批卡；
// 没有接入 Broker 的执行路径（CLI/定时任务/子代理）继续走内核的
// 「Ask → Deny」降级，绝不静默放行。
//
// 线程模型：AskPermission 在 Agent 执行协程里阻塞等待；所有 UI 状态写入经 dispatchUI
// 切回 UI 线程，SubmitPermission 则始终在 UI 线程上投递 channel。

// PermissionPrompt 一次待审批的工具调用快照。
// 只保存渲染需要的事实（工具名/风险/输入/原因），不持有 permission.Request，
// 避免弹窗渲染期误用可能已被内核回收的切片。
type PermissionPrompt struct {
	ToolName string
	Risk     permission.Risk
	Reason   string
	Input    string
}

// RiskLabel 返回风险等级的中文展示名。
func (p PermissionPrompt) RiskLabel() string {
	switch p.Risk {
	case permission.RiskDestructive:
		return "高危"
	case permission.RiskDangerous:
		return "需确认"
	default:
		return "常规"
	}
}

// PermissionPromptState 是一个正在等待用户决策的审批请求。
// answer 由 AskPermission 创建、SubmitPermission 投递，容量 1 且只被消费一次。
type PermissionPromptState struct {
	// RequestID 唯一标识这次审批。回答必须带回同一个 ID，
	// 否则多会话并行时 A 的点击会投递给 B 的等待者。
	RequestID string
	// SessionID 是发起审批的会话：卡片上显示归属，回答也按会话取消对应轮次。
	SessionID string
	prompt    PermissionPrompt
	answer    chan permission.Decision
}

// AskPermission 实现 permission.Broker。
//
// 语义：
//   - 已经有审批卡在等待时不再入队：同一轮内 Ask 是串行处理的（见 loop.checkPermissions），
//     这里只做防重入保护，避免连点或竞态把两张卡叠在一起；
//   - 发布到 UI 线程后阻塞等待；ctx 取消（用户点停止）直接返回 ctx.Err()，
//     调用方据此把剩余调用补齐为失败结果，不会留下悬空 ToolCall。
func (app *ChatApp) AskPermission(ctx context.Context, req permission.Request) (permission.Decision, error) {
	state := &PermissionPromptState{
		RequestID: newRequestID(),
		SessionID: req.SessionID,
		prompt: PermissionPrompt{
			ToolName: req.ToolName,
			Risk:     riskOfRequest(app, req),
			Reason:   req.Meta.Description,
			Input:    compactToolInput(req.Input),
		},
		answer: make(chan permission.Decision, 1),
	}

	// 先登记再重绘：UI 线程读取时一定能看到这条请求。
	// 登记到请求表而不是单槽：多会话并行时可能同时有多条审批在等待，
	// 单槽会让后到的覆盖先到的——先到的执行协程就永远等不到回答。
	app.mu.Lock()
	if app.PendingPermissions == nil {
		app.PendingPermissions = make(map[string]*PermissionPromptState)
	}
	app.PendingPermissions[state.RequestID] = state
	// 让审批卡显示最早的一条（保持「先来先答」的直觉）。
	if app.PendingPermission == nil {
		app.PendingPermission = state
	}
	app.mu.Unlock()
	app.dispatchUI(func() {})

	select {
	case d := <-state.answer:
		app.clearPendingPermission(state)
		return d, nil
	case <-ctx.Done():
		app.clearPendingPermission(state)
		return permission.Decision{}, ctx.Err()
	}
}

// SubmitPermission 由审批卡的四个按钮调用（UI 线程）。
// scope 决定内核是否把这次放行升级为「本会话始终允许」。
func (app *ChatApp) SubmitPermission(kind permission.Kind, scope permission.Scope, reason string, stopTurn bool) {
	app.mu.Lock()
	state := app.PendingPermission
	if state != nil {
		delete(app.PendingPermissions, state.RequestID)
	}
	// 队列里还有其它会话的审批时，把下一条顶上来，不要留空卡片。
	app.PendingPermission = app.earliestPendingLocked()
	app.ModeMenuOpen = false
	cancel := app.cancelForSessionLocked(sessionIDOf(state))
	app.mu.Unlock()

	if state == nil {
		// 卡片已被 ctx 取消等路径回收：本次点击是过期动作，直接忽略。
		return
	}

	// 非阻塞投递：等待方可能已因 ctx 取消而退出（容量 1 且只被消费一次，
	// 但先投递再取消的语义要求不能在这里阻塞 UI 线程）。
	select {
	case state.answer <- permission.Decision{Kind: kind, Scope: scope, Reason: reason}:
	default:
	}

	if stopTurn && cancel != nil {
		// 「拒绝并停止本轮」：先投递拒绝结果（保证 ToolResult 闭合），再取消 ctx。
		// 取消的是**发起这次审批的会话**的轮次，而不是当前显示的会话——
		// 用户可能在别处点到了这张卡。
		cancel()
	}
}

// SubmitPermissionByID 按 requestID 回答（多会话并行的正确入口）。
//
// 与 SubmitPermission 的区别：后者隐含「当前显示的那张卡」，前者显式指定。
// 手机/Bot adapter 必须用这个版本——它们没有「当前显示」的概念。
func (app *ChatApp) SubmitPermissionByID(requestID string, kind permission.Kind, scope permission.Scope, reason string, stopTurn bool) bool {
	app.mu.Lock()
	state := app.PendingPermissions[requestID]
	if state == nil {
		// 过期或未知的 requestID：绝不投递给「当前」的等待者。
		app.mu.Unlock()
		return false
	}
	delete(app.PendingPermissions, requestID)
	if app.PendingPermission == state {
		app.PendingPermission = app.earliestPendingLocked()
	}
	app.ModeMenuOpen = false
	cancel := app.cancelForSessionLocked(state.SessionID)
	app.mu.Unlock()

	select {
	case state.answer <- permission.Decision{Kind: kind, Scope: scope, Reason: reason}:
	default:
	}
	if stopTurn && cancel != nil {
		cancel()
	}
	app.dispatchUI(func() {})
	return true
}

// earliestPendingLocked 返回仍待回答的一条审批（优先当前会话，其次任意）。
// 调用方需持有 app.mu。
func (app *ChatApp) earliestPendingLocked() *PermissionPromptState {
	var fallback *PermissionPromptState
	for _, s := range app.PendingPermissions {
		if app.CurrentSession != nil && s.SessionID == app.CurrentSession.ID {
			return s
		}
		if fallback == nil || s.RequestID < fallback.RequestID {
			fallback = s
		}
	}
	return fallback
}

// sessionIDOf 安全读取 state 的会话 ID。
func sessionIDOf(state *PermissionPromptState) string {
	if state == nil {
		return ""
	}
	return state.SessionID
}

// clearPendingPermission 清空等待态；只在仍是同一条请求时生效，避免误清后续请求。
func (app *ChatApp) clearPendingPermission(state *PermissionPromptState) {
	app.mu.Lock()
	if state != nil {
		delete(app.PendingPermissions, state.RequestID)
	}
	if app.PendingPermission == state {
		app.PendingPermission = app.earliestPendingLocked()
	}
	app.mu.Unlock()
	app.dispatchUI(func() {})
}

// riskOfRequest 读取内核给出的风险等级。
//
// permission.Request 不携带 Risk（该值由 Service 内的 RiskClassifier 计算），
// 因此这里用同一套分类器重新算一次，仅用于卡片展示，不参与决策。
func riskOfRequest(app *ChatApp, req permission.Request) permission.Risk {
	if app.PermissionRisk != nil {
		return app.PermissionRisk(req.ToolName, req.Input)
	}
	return permission.RiskDangerous
}

// compactToolInput 生成审批卡里的输入摘要：单行、限长，避免把整段文件内容塞进弹窗。
func compactToolInput(input json.RawMessage) string {
	raw := strings.TrimSpace(string(input))
	if raw == "" {
		return ""
	}
	const maxLen = 400
	// bash 只展示命令本身，其余工具展示「键 = 值」的紧凑摘要。
	var obj map[string]any
	if err := json.Unmarshal(input, &obj); err == nil {
		if cmd, ok := obj["command"].(string); ok && strings.TrimSpace(cmd) != "" {
			raw = strings.TrimSpace(cmd)
		} else {
			parts := make([]string, 0, len(obj))
			for k, v := range obj {
				s := fmt.Sprintf("%v", v)
				if len(s) > 120 {
					s = s[:120] + "…"
				}
				parts = append(parts, k+"="+s)
			}
			raw = strings.Join(parts, "  ")
		}
	}
	raw = strings.Join(strings.Fields(raw), " ")
	if len([]rune(raw)) > maxLen {
		raw = string([]rune(raw)[:maxLen]) + "…"
	}
	return raw
}

// renderPermissionModal 渲染工具执行前的审批弹窗。
// 放在模态层而不是输入框上方：Ask 会阻塞整轮执行，用户必须先处理它才能继续。
func (app *ChatApp) renderPermissionModal(c *ui.Context) {
	app.mu.Lock()
	state := app.PendingPermission
	app.mu.Unlock()
	if state == nil {
		return
	}

	tk := theme.TokensOf(c)
	prompt := state.prompt

	open := true
	appModal(c, &open, 520, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			display.Icon(c, lucide.ShieldAlert(), display.IconProps{Size: 16}).TextColor(tk.Warning)
			display.Text(c, "需要你确认才能继续", display.TextProps{FontSize: FontTitle, Strong: true})
			ui.Spacer(c)
			display.Tag(c, prompt.RiskLabel(), display.TagProps{Size: theme.Middle, Color: permissionRiskTagColor(prompt.Risk)})
		})

		display.Text(c, fmt.Sprintf("Agent 请求执行工具 %s，其副作用超出当前档位允许的范围。", prompt.ToolName),
			display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})

		ui.Column(c).FillWidth().Gap(6).Children(func() {
			display.Text(c, "工具", display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
			display.Text(c, prompt.ToolName, display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
			if prompt.Input != "" {
				display.Text(c, "输入", display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
				display.Text(c, prompt.Input, display.TextProps{
					FontSize: FontSmall, Code: true, Rows: 6,
					Type: display.TextSecondary,
				})
			}
		})

		if prompt.Risk == permission.RiskDestructive {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
				display.Icon(c, lucide.CircleAlert(), display.IconProps{Size: 12}).TextColor(tk.Error)
				display.Text(c, "该操作被静态分析判定为高危，默认不应放行。",
					display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
			})
		}

		ui.Row(c).FillWidth().Justify(ui.End).Wrap().Gap(8).Children(func() {
			if action.Button(c, "拒绝并停止", action.ButtonProps{Variant: action.Default}).Clicked() {
				app.SubmitPermission(permission.Deny, "", "user rejected and stopped the turn", true)
			}
			if action.Button(c, "拒绝", action.ButtonProps{Variant: action.Default}).Clicked() {
				app.SubmitPermission(permission.Deny, "", "user rejected the tool call", false)
			}
			if action.Button(c, "本会话始终允许", action.ButtonProps{Variant: action.Default}).Clicked() {
				app.SubmitPermission(permission.Allow, permission.ScopeSession, "user allowed it for this session", false)
			}
			if action.Button(c, "允许一次", action.ButtonProps{Variant: action.Primary}).Clicked() {
				app.SubmitPermission(permission.Allow, permission.ScopeOnce, "user allowed it once", false)
			}
		})
	})
}

// permissionRiskTagColor 风险等级的标签色。
func permissionRiskTagColor(risk permission.Risk) display.TagColor {
	switch risk {
	case permission.RiskDestructive:
		return display.TagRed
	case permission.RiskDangerous:
		return display.TagOrange
	default:
		return display.TagGray
	}
}

// newRequestID 生成审批请求 ID。
//
// 用单调计数 + 进程启动纳秒前缀，保证同一进程内唯一且在日志里可排序；
// 不引入 uuid 依赖——这个 ID 只在本进程内路由，不需要全局唯一性。
var requestIDMu sync.Mutex
var requestIDSeq uint64
var requestIDPrefix = time.Now().UnixNano()

func newRequestID() string {
	requestIDMu.Lock()
	requestIDSeq++
	seq := requestIDSeq
	requestIDMu.Unlock()
	return fmt.Sprintf("req_%d_%d", requestIDPrefix, seq)
}

// cancelForSessionLocked 返回指定会话的轮次取消函数。
// 调用方需持有 app.mu。
//
// 与 cancelForCurrentLocked 的区别：审批卡可能属于**别的**会话
// （用户切换会话后旧卡还在），停止轮次必须停发起方，不是当前显示的那个。
func (app *ChatApp) cancelForSessionLocked(sessionID string) context.CancelFunc {
	if app.Seats == nil {
		return nil
	}
	key := sessionID
	if key == "" {
		key = anonymousTurnKey
	}
	seat := app.Seats.Get(key)
	if seat == nil {
		return nil
	}
	return seat.CancelFunc()
}

// 编译期断言：ChatApp 必须满足内核的 Broker 接口。
var _ permission.Broker = (*ChatApp)(nil)
