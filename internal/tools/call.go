package tools

import (
	"context"
	"encoding/json"
	"errors"
)

// ErrLockTurnTools 是工具返回的哨兵错误标记：表示触发了不可由 Agent 自行恢复的
// 边界（如定时任务 20 条全局上限），要求外层 TurnLoop 在本轮后续步骤中锁定工具面，
// 只允许模型作一次纯文本回复。
var ErrLockTurnTools = errors.New("lock turn tools")

// 本文件承载两项「调度器必需、但不属于任何单个工具实现」的调用期元信息：
//
//  1. CallClassifier：工具按**本次入参**决定并发语义。元数据只能描述工具的
//     静态性质（read/write 是永久的），而 Agent 工具是否可并发取决于
//     subagent_type 与 run_in_background —— 同一个工具名可以是只读探索，
//     也可以是会写文件的通用代理。用静态 ReadOnly=false 一律串行会让
//     多个 explore 子代理排成队列（parity spec P1-5）。
//
//  2. 调用 ID 透传：UI 要把「某次 Agent 调用」和「它派生出的子代理实例」连起来，
//     否则只能等工具结束解析输出文本，运行中的卡片无从关联。

// CallClassifier 是工具可选实现的接口；调度器优先读取它而不是 Metadata。
// 未实现时退化为 Metadata 的 ReadOnly/ConcurrentSafe。
type CallClassifier interface {
	ClassifyCall(input json.RawMessage) (readOnly, concurrentSafe bool)
}

// callIDKey 是调用 ID 在 context 里的键。用私有类型避免与其它包的键冲突。
type callIDKey struct{}

// ContextWithCallID 把本次工具调用的 ID 放进 ctx，供工具在执行时读取。
// 调度器在分发每个任务前调用；工具不需要自行传递或清理。
func ContextWithCallID(ctx context.Context, callID string) context.Context {
	if callID == "" {
		return ctx
	}
	return context.WithValue(ctx, callIDKey{}, callID)
}

// CallIDFromContext 读取当前工具调用的 ID；不在调度器分发路径上时返回空串。
func CallIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if id, ok := ctx.Value(callIDKey{}).(string); ok {
		return id
	}
	return ""
}

// sessionIDKey 是会话 ID 在 context 里的键。
type sessionIDKey struct{}

// ContextWithSession 把当前会话 ID 放进 ctx，供工具在执行时读取。
//
// 为什么必须由 ctx 承载（而不是工具入参）：定时/闲时任务要把结果回投到
// 「创建它的那个会话」（kernel-ui-decoupling-spec.md §4.1.1）。
// 若让模型从入参决定归属，模型就可以把结果写进任意对话；
// 用 ctx 意味着归属由**执行者**决定，模型无法干预。
//
// 由 SessionSeat 在调度每个工具前注入；子代理的 ctx 派生自父 ctx，因此自然继承。
func ContextWithSession(ctx context.Context, sessionID string) context.Context {
	if sessionID == "" || ctx == nil {
		return ctx
	}
	return context.WithValue(ctx, sessionIDKey{}, sessionID)
}

// SessionFromContext 读取当前工具调用所属的会话 ID。
// 空串表示不在会话编排路径上（无头测试、直接调用工具），
// 调用方应据此回退到「无归属」而不是编造一个会话。
func SessionFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if id, ok := ctx.Value(sessionIDKey{}).(string); ok {
		return id
	}
	return ""
}

// visionKey 是「当前模型是否支持图片输入」在 context 里的键。
type visionKey struct{}

// ContextWithVision 把当前模型的视觉能力放进 ctx。
//
// 为什么工具需要知道这件事：read 命中图片时会把图交给产物侧通道回灌，
// 而回灌只对视觉模型生效。模型不支持图片输入时，工具必须如实说
// 「图在我这里，但你看不到」——否则模型会基于一句「已读取图片」
// 编造出图片内容，这比直接报错更危险。
//
// 由执行循环在每步调度工具前注入（模型身份可能在会话中途切换）。
func ContextWithVision(ctx context.Context, supported bool) context.Context {
	if ctx == nil {
		return ctx
	}
	return context.WithValue(ctx, visionKey{}, supported)
}

// VisionFromContext 读取当前模型是否支持图片输入。
//
// 返回 (false, false) 表示调用方没有注入该信息（直接调用工具、单测）：
// 此时不应据此断言模型看不见图，调用方按「未知」处理。
func VisionFromContext(ctx context.Context) (supported bool, known bool) {
	if ctx == nil {
		return false, false
	}
	value, ok := ctx.Value(visionKey{}).(bool)
	return value, ok
}

// taskOwnerKey 标记这轮工具执行的后台任务所有者（当前是子智能体 ID）。
//
// 后台命令脱离前台 deadline 与父轮次取消，但**不脱离 owner 生命周期**：
// 子代理被取消时，它派生的后台 bash 必须一起收掉，否则用户点了停止，
// 进程还在后台跑并继续写日志。归属同样由执行者通过 ctx 注入，模型无法伪造。
type taskOwnerKey struct{}

// ContextWithTaskOwner 把当前执行者设为后台任务所有者。
func ContextWithTaskOwner(ctx context.Context, owner string) context.Context {
	if owner == "" || ctx == nil {
		return ctx
	}
	return context.WithValue(ctx, taskOwnerKey{}, owner)
}

// TaskOwnerFromContext 读取后台任务所有者；主会话/无头路径返回空串。
func TaskOwnerFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if owner, ok := ctx.Value(taskOwnerKey{}).(string); ok {
		return owner
	}
	return ""
}

type automationIDKey struct{}

// ContextWithAutomationID 标记当前执行轮是由哪个定时任务派发的。
// 用于执行轮工具可见性隔离（隐藏 CronCreate/Update/Delete、仅开放 CronPauseSelf）。
func ContextWithAutomationID(ctx context.Context, automationID string) context.Context {
	if automationID == "" || ctx == nil {
		return ctx
	}
	return context.WithValue(ctx, automationIDKey{}, automationID)
}

// AutomationIDFromContext 返回当前定时执行轮对应的 Automation ID；普通用户轮返回空串。
func AutomationIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if id, ok := ctx.Value(automationIDKey{}).(string); ok {
		return id
	}
	return ""
}

type offPeakIDKey struct{}

// ContextWithOffPeakID 标记当前执行轮是由哪个闲时任务派发的。
// 用于阻止闲时执行轮自我派生（隐藏 OffPeakCreate/CronCreate 等）。
func ContextWithOffPeakID(ctx context.Context, offPeakID string) context.Context {
	if offPeakID == "" || ctx == nil {
		return ctx
	}
	return context.WithValue(ctx, offPeakIDKey{}, offPeakID)
}

// OffPeakIDFromContext 返回当前闲时执行轮对应的 OffPeakTask ID；非闲时轮返回空串。
func OffPeakIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if id, ok := ctx.Value(offPeakIDKey{}).(string); ok {
		return id
	}
	return ""
}

type workspaceKey struct{}

// ContextWithWorkspace 把当前执行轮的工作区路径放进 ctx，供调度器与钩子读取。
func ContextWithWorkspace(ctx context.Context, workspace string) context.Context {
	if workspace == "" || ctx == nil {
		return ctx
	}
	return context.WithValue(ctx, workspaceKey{}, workspace)
}

// WorkspaceFromContext 读取当前执行轮的工作区路径；未设置时返回空串。
func WorkspaceFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if ws, ok := ctx.Value(workspaceKey{}).(string); ok {
		return ws
	}
	return ""
}

// ContextWithProjectRoot 把本轮所属的项目主目录放进 ctx。
// 与执行目录分开：workspace 作用域的 MCP/插件工具按项目过滤，worktree 会话
// 的执行目录是 worktree cwd，项目仍是源仓库。
func ContextWithProjectRoot(ctx context.Context, projectRoot string) context.Context {
	if projectRoot == "" {
		return ctx
	}
	return context.WithValue(ctx, projectRootContextKey{}, projectRoot)
}

// ProjectRootFromContext 取本轮的项目主目录；没有时返回空串。
func ProjectRootFromContext(ctx context.Context) string {
	v, _ := ctx.Value(projectRootContextKey{}).(string)
	return v
}

type projectRootContextKey struct{}

// ContextWithRegistry 把本轮的工具注册表快照放进 ctx。
// 子代理据此继承父轮可见的插件/MCP 工具；用快照而不是全局 Registry。
func ContextWithRegistry(ctx context.Context, reg *Registry) context.Context {
	if reg == nil {
		return ctx
	}
	return context.WithValue(ctx, registryContextKey{}, reg)
}

// RegistryFromContext 取本轮工具注册表快照；没有时返回 nil。
func RegistryFromContext(ctx context.Context) *Registry {
	reg, _ := ctx.Value(registryContextKey{}).(*Registry)
	return reg
}

type registryContextKey struct{}

// ParentModel 是发起本轮的工具调用方正在使用的模型身份。
//
// 只带身份字符串、不带客户端：loop 依赖 tools，反向传 loop.ModelClient 会成环；
// 需要客户端的调用方（子代理）按这份身份自己解析配置。
type ParentModel struct {
	ProviderID     string
	ModelID        string
	ReasoningLevel string
}

type parentModelContextKey struct{}

// ContextWithParentModel 把本轮实际使用的模型身份放进 ctx。
//
// 语义是「这一轮跑在哪个模型上」，不是进程级全局默认：会话可以有自己的模型，
// 子代理必须继承发起它的那一轮，否则会把任务悄悄挪到另一个模型上执行。
func ContextWithParentModel(ctx context.Context, model ParentModel) context.Context {
	if ctx == nil || model.ProviderID == "" || model.ModelID == "" {
		return ctx
	}
	return context.WithValue(ctx, parentModelContextKey{}, model)
}

// ParentModelFromContext 读取本轮模型身份；未设置时返回零值。
func ParentModelFromContext(ctx context.Context) ParentModel {
	if ctx == nil {
		return ParentModel{}
	}
	model, _ := ctx.Value(parentModelContextKey{}).(ParentModel)
	return model
}
