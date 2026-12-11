package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/permission"
	"liyp.cc/cofellow/internal/ui/themeutil"
)

// 本文件承载「工具执行前必须询问用户」的交互审批链（parity spec P0-1 §2.6）。
//
// 改造前：权限服务在内核里完整存在，但 TurnLoop 从未拿到 Checker——
// SetPermissionBroker 只有定义没有调用点，于是 guard 档位、Plan 只读闸门、
// 方案批准后的 allowed_prompts 授权三条语义全部空转：模型在计划模式下照样写文件。
//
// 现状（kernel-ui-decoupling-spec.md §10.2）：请求表 / RequestID / permission.asked
// 事件在内核 permission.RequestBroker；本文件只做展示投影（OnAsked/OnSettled）
// 与「把点击翻成 Respond」，不再持有回答通道。
// 没有接入 Broker 的执行路径（CLI/定时任务/子代理）继续走内核的
// 「Ask → Deny」降级，绝不静默放行。
//
// 线程模型：AskPermission 在 Agent 执行协程里阻塞等待；所有 UI 状态写入经 dispatchUI
// 切回 UI 线程，SubmitPermission 则始终在 UI 线程上调 Respond，不阻塞。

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

// PermissionPromptState 是一个正在等待用户决策的审批请求（纯展示态）。
// 回答通道在内核 permission.RequestBroker 里；这里只负责卡片渲染，
// 按 RequestID 键控，与内核请求表经 OnAsked / OnSettled 保持同步。
type PermissionPromptState struct {
	// RequestID 唯一标识这次审批。回答必须带回同一个 ID，
	// 否则多会话并行时 A 的点击会投递给 B 的等待者。
	RequestID string
	// SessionID 是发起审批的会话：卡片上显示归属，回答也按会话取消对应轮次。
	SessionID string
	prompt    PermissionPrompt
}

// AskPermission 委托内核请求表（permission.RequestBroker）。
//
// 生产路径里 Broker 就是 app.Requests（main 直接 SetPermissionBroker(app.Requests)），
// 本方法只服务测试与本地直调，保证既有测试契约（阻塞等答复）不变。
// kernel-ui-decoupling-spec.md §10.2：请求表、RequestID、事件发射都在内核，
// UI 不再持有回答通道。
func (app *ChatApp) AskPermission(ctx context.Context, req permission.Request) (permission.Decision, error) {
	return app.Requests.AskPermission(ctx, req)
}

// applyPermissionAsked 是 RequestBroker 的 OnAsked 回调：登记展示态。
// 在 AskPermission 的执行协程上同步调用，持锁登记后派发重绘，不阻塞。
func (app *ChatApp) applyPermissionAsked(snap permission.AskedSnapshot) {
	state := &PermissionPromptState{
		RequestID: snap.RequestID,
		SessionID: snap.SessionID,
		prompt: PermissionPrompt{
			ToolName: snap.ToolName,
			Risk:     snap.Risk,
			Reason:   snap.Reason,
			Input:    compactToolInput(snap.Input),
		},
	}

	// 先登记再重绘：UI 线程读取时一定能看到这条请求。
	// 登记到请求表而不是单槽：多会话并行时可能同时有多条审批在等待，
	// 单槽会让后到的覆盖先到的——先到的执行协程就永远等不到回答。
	app.mu.Lock()
	if app.PendingPermissions == nil {
		app.PendingPermissions = make(map[string]*PermissionPromptState)
	}
	app.PendingPermissions[state.RequestID] = state
	// 展示槽从请求表派生：只有「当前显示会话」的审批才会出卡。
	// 后台会话的审批照常登记（回答通道与侧栏「等待确认」胶囊都靠它），
	// 但不能出现在用户眼前这个会话的输入框上方。
	app.refreshPendingPermissionLocked()
	app.mu.Unlock()
	app.dispatchUI(func() {})
}

// settlePermissionDisplay 是 RequestBroker 的 OnSettled 回调（也由 Submit* 同步复用）：
// 请求结束（答复或取消）后回收展示态。幂等——重复调用只做无害的二次删除。
func (app *ChatApp) settlePermissionDisplay(requestID string) {
	if requestID == "" {
		return
	}
	app.mu.Lock()
	state := app.PendingPermissions[requestID]
	if state != nil {
		delete(app.PendingPermissions, requestID)
	}
	// 展示槽同步重算：收掉的可能正是眼前的卡，也可能是后台会话的
	// （后者不影响展示槽）。不能只在「卡是同一条」时重算，否则指针
	// 一旦不同步就再也回不来。
	app.refreshPendingPermissionLocked()
	app.mu.Unlock()
	// 卡片已经不在了，对应的系统通知也要撤销：留着会让用户点进一个
	// 已经没有待办的任务。答复可能来自任何 adapter，所以挂在结算点上，
	// 而不是某一个按钮的回调里。
	app.NotifyAskSettled(requestID)
	app.dispatchUI(func() {})
}

// SubmitPermission 由审批卡的选项列表调用（UI 线程）。
// scope 决定内核是否把这次放行升级为「本会话始终允许」。
//
// 只回答「当前显示会话的那张卡」：读展示槽前先按当前会话重算一次，
// 避免切会话后点到一个已经不该显示的旧卡——那会把批准投给别的会话。
func (app *ChatApp) SubmitPermission(kind permission.Kind, scope permission.Scope, reason string, stopTurn bool) {
	app.mu.Lock()
	app.refreshPendingPermissionLocked()
	state := app.PendingPermission
	var cancel context.CancelCauseFunc
	if state != nil {
		cancel = app.cancelForSessionLocked(state.SessionID)
	}
	app.ModeMenuOpen = false
	app.mu.Unlock()

	if state == nil {
		// 卡片已被 ctx 取消等路径回收：本次点击是过期动作，直接忽略。
		return
	}
	if !app.Requests.RespondPermission(state.RequestID, permission.Decision{Kind: kind, Scope: scope, Reason: reason}) {
		// 已被别处答复/取消：过期动作，不再产生副作用。
		return
	}
	app.settlePermissionDisplay(state.RequestID)

	if stopTurn && cancel != nil {
		// 「拒绝并停止本轮」：先投递拒绝结果（保证 ToolResult 闭合），再取消 ctx。
		// 取消的是**发起这次审批的会话**的轮次，而不是当前显示的会话——
		// 用户可能在别处点到了这张卡。
		cancel(errors.New(agentsession.InterruptReasonPermissionReject))
	}
}

// SubmitPermissionByID 按 requestID 回答（多会话并行与远端 adapter 的正确入口）。
//
// 与 SubmitPermission 的区别：后者隐含「当前显示的那张卡」，前者显式指定。
// 手机/Bot adapter 必须用这个版本——它们没有「当前显示」的概念。
// 过期/未知的 requestID 返回 false 且绝不投递给「当前」的等待者。
func (app *ChatApp) SubmitPermissionByID(requestID string, kind permission.Kind, scope permission.Scope, reason string, stopTurn bool) bool {
	app.mu.Lock()
	state := app.PendingPermissions[requestID]
	var cancel context.CancelCauseFunc
	if state != nil {
		cancel = app.cancelForSessionLocked(state.SessionID)
	}
	app.ModeMenuOpen = false
	app.mu.Unlock()

	if !app.Requests.RespondPermission(requestID, permission.Decision{Kind: kind, Scope: scope, Reason: reason}) {
		return false
	}
	app.settlePermissionDisplay(requestID)

	if stopTurn && cancel != nil {
		cancel(errors.New(agentsession.InterruptReasonPermissionReject))
	}
	return true
}

// pendingPermissionForSessionLocked 返回某会话最早的一条待审批请求。
// 调用方需持有 app.mu。
//
// 只返回该会话自己的请求：审批卡是「眼前这个会话正在等用户」的提示，
// 别的会话的卡出现在这里，用户会以为自己在看会话 A，实际批准的是 B 的操作。
// 侧栏「等待确认」胶囊与系统通知仍然覆盖后台会话，不会让那一轮无声挂死。
//
// SessionID 为空的请求（内核直调、CLI 适配器、测试）没有会话归属，
// 对所有会话可见——它们没有别的地方可以展示。
func (app *ChatApp) pendingPermissionForSessionLocked(sessionID string) *PermissionPromptState {
	var best *PermissionPromptState
	for _, s := range app.PendingPermissions {
		if s == nil {
			continue
		}
		if s.SessionID != "" && s.SessionID != sessionID {
			continue
		}
		// 最早的一条先答（对齐原版先来先答的直觉）。
		if best == nil || s.RequestID < best.RequestID {
			best = s
		}
	}
	return best
}

// visiblePermissionLocked 返回当前显示会话应展示的审批卡；没有则为 nil。
// 调用方需持有 app.mu。
func (app *ChatApp) visiblePermissionLocked() *PermissionPromptState {
	sessionID := ""
	if app.CurrentSession != nil {
		sessionID = app.CurrentSession.ID
	}
	return app.pendingPermissionForSessionLocked(sessionID)
}

// refreshPendingPermissionLocked 从请求表重算展示槽。
// 调用方需持有 app.mu。
//
// PendingPermission 只是「当前会话的那张卡」的镜像：真正的登记表是
// PendingPermissions。新增、结算、切换会话、进入草稿都必须重算，
// 否则用户会看到上一个会话留下的卡，或者明明切回来了卡却不出现。
func (app *ChatApp) refreshPendingPermissionLocked() {
	app.PendingPermission = app.visiblePermissionLocked()
}

// pendingPermissionCountLocked 当前显示会话的待审批条数（卡片「1/N」用）。
// 调用方需持有 app.mu。
func (app *ChatApp) pendingPermissionCountLocked() int {
	sessionID := ""
	if app.CurrentSession != nil {
		sessionID = app.CurrentSession.ID
	}
	n := 0
	for _, s := range app.PendingPermissions {
		if s == nil {
			continue
		}
		if s.SessionID != "" && s.SessionID != sessionID {
			continue
		}
		n++
	}
	return n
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

// renderPermissionPromptDock 在输入框上方渲染工具执行审批条，返回是否实际挂载了审批卡片。
// 对齐原版 PermissionDialog 规格：头部展示风险标题，正文展示输入命令，
// 选项统一呈现在正文下方的纵向列表（1. 允许执行、2. 本会话始终允许、3. 拒绝），选择即应答。
func (app *ChatApp) renderPermissionPromptDock(c *ui.Context, contentWidth float32) bool {
	app.mu.Lock()
	// 直接按当前会话派生，不信任缓存的展示槽：这一帧可能刚切过会话，
	// 也可能刚有一条后台会话的审批登记进来。
	app.refreshPendingPermissionLocked()
	state := app.PendingPermission
	pendingCount := app.pendingPermissionCountLocked()
	app.mu.Unlock()
	if state == nil {
		return false
	}

	tk := themeutil.Of(c)
	prompt := state.prompt

	ui.Row(c).FillWidth().Children(func() {
		ui.Spacer(c)
		ui.Column(c).Width(contentWidth).Padding(4, 0).Children(func() {
			ui.Column(c).FillWidth().Padding(14, 16).Radius(tk.BorderRadius).Background(tk.BgElevated).
				Border(1, tk.BorderSecondary).Gap(12).Children(func() {
				// 1. 头部：图标 + 标题 + 风险徽标 + 多条排队提示
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					display.Icon(c, lucide.ShieldAlert(), display.IconProps{Size: display.IconSmall}).
						TextColor(tk.Warning)
					display.Text(c, "权限确认：Agent 请求执行 "+prompt.ToolName, display.TextProps{
						FontSize: FontBody, Strong: true,
					})
					display.Tag(c, prompt.RiskLabel(), display.TagProps{
						Size: theme.Small, Color: permissionRiskTagColor(prompt.Risk),
					})
					if pendingCount > 1 {
						display.Tag(c, fmt.Sprintf("待审批 1 / %d", pendingCount), display.TagProps{
							Size: theme.Small,
						})
					}
				})

				// 2. 正文：命令/调用参数代码块
				if prompt.Input != "" {
					ui.Row(c).FillWidth().Padding(8, 12).Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).
						Children(func() {
							display.Text(c, prompt.Input, display.TextProps{
								FontSize: FontCaption, Code: true, Rows: 3,
								Type: display.TextSecondary,
							}).Selectable()
						})
				}

				if prompt.Risk == permission.RiskDestructive {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
						display.Icon(c, lucide.CircleAlert(), display.IconProps{Size: 12}).TextColor(tk.Error)
						display.Text(c, "该操作被静态分析判定为高危操作，请仔细核对输入参数。",
							display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
					})
				}

				// 3. 选项列表（下方的纵向单列卡片列表）
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					options := []struct {
						title string
						desc  string
						kind  permission.Kind
						scope permission.Scope
						stop  bool
					}{
						{
							title: "允许执行",
							desc:  "仅允许本次工具调用执行",
							kind:  permission.Allow,
							scope: permission.ScopeOnce,
						},
						{
							title: "本会话始终允许",
							desc:  "在此会话中后续不再询问相同操作",
							kind:  permission.Allow,
							scope: permission.ScopeSession,
						},
						{
							title: "拒绝",
							desc:  "拒绝执行本次工具调用",
							kind:  permission.Deny,
						},
					}

					for idx, opt := range options {
						optRef := opt
						bg := tk.FillSecondary
						borderColor := tk.BorderSecondary
						row := ui.Row(c).FillWidth().Padding(10, 14).Radius(tk.BorderRadiusSM).
							Background(bg).Border(1, borderColor).AlignItems(ui.Center).Gap(12).
							Cursor(ui.CursorPointer)

						if row.Hovered() {
							row.Background(tk.FillTertiary).Border(1, tk.Border)
						}

						row.Children(func() {
							// 左侧序号
							ui.Row(c).AlignItems(ui.Center).Justify(ui.Center).Width(20).Children(func() {
								display.Text(c, fmt.Sprintf("%d.", idx+1), display.TextProps{
									FontSize: FontCaption,
								}).TextColor(tk.TextTertiary)
							})

							// 主标题与副标题描述
							ui.Column(c).FillWidth().Gap(2).Children(func() {
								display.Text(c, optRef.title, display.TextProps{
									FontSize: FontSmall,
									Strong:   true,
								}).TextColor(tk.Text)

								if optRef.desc != "" {
									display.Text(c, optRef.desc, display.TextProps{
										FontSize: FontCaption,
									}).TextColor(tk.TextSecondary)
								}
							})
						})

						if row.Clicked() {
							app.SubmitPermission(optRef.kind, optRef.scope, optRef.desc, optRef.stop)
						}
					}
				})
			})
		})
		ui.Spacer(c)
	})
	return true
}

// renderPermissionModal 历史模态弹窗保留入口（实际审批已收口到输入框上方 renderPermissionPromptDock）
func (app *ChatApp) renderPermissionModal(c *ui.Context) {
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

// cancelForSessionLocked 返回指定会话的轮次取消函数。
// 调用方需持有 app.mu。
//
// 与 cancelForCurrentLocked 的区别：审批卡可能属于**别的**会话
// （用户切换会话后旧卡还在），停止轮次必须停发起方，不是当前显示的那个。
func (app *ChatApp) cancelForSessionLocked(sessionID string) context.CancelCauseFunc {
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
