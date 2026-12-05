package session

import (
	"context"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
)

// TurnRunner 是「跑一轮 Agent」的最小契约（p1-session-seat-steps.md S1）。
//
// 为什么需要它：UI 现在直接依赖具体的 *loop.TurnLoop（8 个方法），
// 不先抽接口，「每个会话一个 TurnLoop」就没法在 adapter 侧透明替换——
// 那样 S5 会变成一次跨 UI 的大改，而不是只换构造点。
//
// 接口刻意只包含**adapter 真正用到**的方法，不做「TurnLoop 全量镜像」：
// 每多一个方法，seat 的实现负担与测试面就多一块，而 adapter 并不需要。
//
// 实现方：*loop.TurnLoop（编译期断言见 turn_runner_test.go）。
// 使用方：internal/ui（ChatApp.Runner）、internal/agent/session.Seat。
type TurnRunner interface {
	// ExecuteTurnWithContent 执行一轮。history 是会话历史，返回更新后的历史。
	// ctx 里的 TurnSink 决定正文归属；没有 sink 时正文静默（fail-closed）。
	ExecuteTurnWithContent(ctx context.Context, content types.ModelMessageContent, history []types.ModelMessage) ([]types.ModelMessage, error)

	// TurnAddedMessages 返回本轮**新产生**的消息，不含调用方传入的历史。
	//
	// history 的返回值会被预算裁剪（EnforceBudget 可能丢掉中间消息），
	// 不能直接覆盖会话 transcript；seat 只把它当「模型本轮看到了什么」，
	// 真正落盘的 transcript 由这里的增量追加得到（方案 B）。
	TurnAddedMessages() []types.ModelMessage

	// TurnCompactBoundary 返回本轮产生的压缩边界；没有压缩时为 nil。
	// seat 用它更新会话投影，而不是把裁剪后的历史覆盖到 transcript。
	TurnCompactBoundary() *types.CompactBoundary

	// Steer 向正在执行的轮次注入实时引导（用户消息）。
	Steer(content types.ModelMessageContent) error

	// LastTurnDetail 返回最近一轮的完整用量明细，供落盘。
	// status 由调用方按执行结果给出（completed / error / cancelled）。
	LastTurnDetail(status types.TurnUsageStatus) types.TurnUsageRecord
	// LastTurnUsage 返回最近一轮累计 token 用量。
	LastTurnUsage() types.TokenUsage
	// LastPromptTokens 返回最近一轮最后一步的输入 token 数（上下文占用估算）。
	LastPromptTokens() int
	// LastContextBreakdown 返回最近一轮输入的分类占用。
	LastContextBreakdown() types.ContextBreakdown

	// SetModel 热替换模型客户端（流式中切换从下一步生效）。
	SetModel(m loop.ModelClient)
	// SetModelInfo 设置模型身份，只用于用量统计的模型归属。
	SetModelInfo(providerID, modelID string)
	// UpdateOptions 增量更新循环配置（预算、步数等）。
	UpdateOptions(fn func(*loop.TurnLoopOptions))
	// SetMemory 热替换记忆召回与提炼器。
	//
	// 为什么必须进接口：每会话 runner 各自持有 TurnLoopOptions，
	// 切换工作区时记忆库要跟着换（否则项目 B 的会话仍在召回项目 A 的记忆）。
	// 只更新主 TurnLoop 时多会话路径永远用旧记忆库，表现为「答非所问」。
	SetMemory(retriever loop.MemoryRetriever, extractor loop.MemoryExtractor)
	// HasMemory 报告当前是否接入了记忆召回。
	//
	// 存在的原因：热更新（切换工作区 / 记忆开关 / 记忆库重建）必须能验证
	// 「每会话 runner 真的跟上了」，否则这类遗漏只能靠用户实测发现——
	// 本项目已经发生过一次（热更新只作用于主 TurnLoop，多会话永远用旧配置）。
	HasMemory() bool
	// ModelIdentity 返回当前模型身份（供应商 + 模型 ID），供热切换验证。
	ModelIdentity() (providerID, modelID string)

	// ResetMachine 把状态机复位到 Idle。
	//
	// adapter 在切换会话后调用：上一轮可能停在 Error/Completing，
	// 而 PhaseError 只允许回到 Idle，不 Reset 会让下一轮的第一步 Transition 失败
	// （表现为「一次错误后整个会话再也发不出去」）。
	// TurnLoop 内部在轮次入口已做了自愈，这里给 adapter 一个显式入口，
	// 是因为切换会话时需要「立即」复位，而不是等下一次提交。
	ResetMachine()
}

// ModelFactory 按配置构造模型客户端。
//
// 抽成类型是为了让 seat 与 UI 用同一个签名：两者都要做「热切模型」，
// 而客户端的构造需要挂着子代理的 scoped 通道（只有 Runtime 知道）。
// 复用同一个签名可以避免再出现「某处新建客户端时漏挂回调」的问题
// （P0 阶段已修过一次同类缺陷）。
type ModelFactory func(cfg config.ModelConfig) loop.ModelClient
