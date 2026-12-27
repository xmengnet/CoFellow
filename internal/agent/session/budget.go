package session

import (
	"liyp.cc/cofellow/internal/config"
	corecontext "liyp.cc/cofellow/internal/core/context"
	"liyp.cc/cofellow/internal/core/loop"
)

// SetBudgetForModel 把 runner 的上下文预算按「本轮真正要用的模型」重算。
//
// 调用时机：任何把 runner 热切到会话自己模型的路径之后（桌面 UI 的
// prepareRunner、Web 的 prepareRunnerFor、会话内手动切模型）。只换客户端
// 不换预算是静默错配：界面显示 1M 窗口的模型，压缩阈值却还停在 64000。
func SetBudgetForModel(runner TurnRunner, cfg *config.AppConfig, m config.ModelConfig) {
	if runner == nil {
		return
	}
	opts := DeriveBudgetOptions(cfg, m)
	runner.UpdateOptions(func(o *loop.TurnLoopOptions) {
		o.BudgetOpts = opts
	})
}

// DeriveBudgetOptions 按「一份配置的预算偏好 + 一个具体模型」推导上下文预算。
//
// # 为什么要能指定模型，而不是只读 cfg.Model
//
// 这里的 MaxTokens 就是自动压缩阈值：历史估算超过它就压成摘要。它必须跟着
// **本轮真正要用的模型**走。会话在聊天页切成 1M 窗口的模型后，若预算仍按
// 全局模型的窗口推导（或全局模型没有窗口元数据、回落到配置里的 64000），
// 历史还没到真实窗口的十分之一就会被压缩——表现是「才聊几轮就被压成 1.2 万」。
//
// # 为什么放在 agent/session
//
// 预算类型 corecontext.BudgetOptions 在内核的 core/context，而 config 包
// 明确规定不反向依赖内核，所以推导函数进不了 config。这个包同时被桌面 UI、
// Web 适配器与 Runtime 引用，是三处「按会话自己的模型重建客户端」路径唯一
// 的共同下游，放这里才不会出现三份互相漂移的副本。
//
// 窗口未知时回落到 cfg.Budget.MaxContextTokens：宁可保守，也不要拿一个
// 猜出来的大预算把请求打到超窗。
func DeriveBudgetOptions(cfg *config.AppConfig, m config.ModelConfig) corecontext.BudgetOptions {
	keep := config.DefaultKeepRecentToolTurns
	fallback := config.DefaultMaxContextTokens
	if cfg != nil {
		if cfg.Budget.KeepRecentToolTurns > 0 {
			keep = cfg.Budget.KeepRecentToolTurns
		}
		if cfg.Budget.MaxContextTokens > 0 {
			fallback = cfg.Budget.MaxContextTokens
		}
	}

	maxInput := fallback
	opts := corecontext.BudgetOptions{
		KeepRecentToolTurns: keep,
	}
	if m.ContextWindow > 0 {
		window := m.ContextWindow
		maxOutput := m.MaxOutputTokens
		if maxOutput <= 0 {
			// 模型未声明输出上限时按 32000 预留。
			maxOutput = 32000
		}
		// 输出预留口径：窗口的 8% 与 21K 取大，再与模型输出上限取小。
		windowReserve := window * 8 / 100
		if windowReserve < 21000 {
			windowReserve = 21000
		}
		reserve := maxOutput
		if reserve > windowReserve {
			reserve = windowReserve
		}
		if reserve > window {
			reserve = window
		}
		effective := window - reserve
		// 有效窗口再留 13K 安全余量。
		threshold := effective - 13000
		if threshold < 1 {
			threshold = 1
		}
		maxInput = threshold
		opts.ContextWindow = window
		opts.MaxOutputTokens = maxOutput
		opts.OutputReserveTokens = reserve
		opts.BufferTokens = 13000
	}

	opts.MaxTokens = maxInput
	if cfg != nil {
		// 自动压缩默认开启（nil = 用默认）；微压缩默认关闭（nil = 关闭）。
		opts.AutoCompactEnabled = cfg.Budget.AutoCompact
		opts.MicrocompactEnabled = cfg.Budget.Microcompact
		if cfg.Budget.MicrocompactKeepRecentGroups > 0 {
			opts.KeepRecentToolTurns = cfg.Budget.MicrocompactKeepRecentGroups
		}
	}
	return opts
}
