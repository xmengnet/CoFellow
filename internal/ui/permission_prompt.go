package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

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
	prompt PermissionPrompt
	answer chan permission.Decision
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
		prompt: PermissionPrompt{
			ToolName: req.ToolName,
			Risk:     riskOfRequest(app, req),
			Reason:   req.Meta.Description,
			Input:    compactToolInput(req.Input),
		},
		answer: make(chan permission.Decision, 1),
	}

	// 先登记再重绘：UI 线程读取 PendingPermission 时一定能看到同一条请求。
	app.mu.Lock()
	app.PendingPermission = state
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
	app.PendingPermission = nil
	app.ModeMenuOpen = false
	cancel := app.CancelTurn
	app.mu.Unlock()

	if state == nil {
		// 卡片已被 ctx 取消等路径回收：本次点击是过期动作，直接忽略。
		return
	}

	state.answer <- permission.Decision{Kind: kind, Scope: scope, Reason: reason}

	if stopTurn && cancel != nil {
		// 「拒绝并停止本轮」：先投递拒绝结果（保证 ToolResult 闭合），再取消 ctx。
		cancel()
	}
}

// clearPendingPermission 清空等待态；只在仍是同一条请求时生效，避免误清后续请求。
func (app *ChatApp) clearPendingPermission(state *PermissionPromptState) {
	app.mu.Lock()
	if app.PendingPermission == state {
		app.PendingPermission = nil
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

// 编译期断言：ChatApp 必须满足内核的 Broker 接口。
var _ permission.Broker = (*ChatApp)(nil)
