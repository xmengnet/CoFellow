package agent

// overlay.go：按会话附加的运行时覆盖层（宿主注入，内核不感知“伙伴”概念）。
//
// 为什么需要它：TurnLoop 只有一个工具注册表字段，每轮只做
// Registry.For(workspacePath) 的工作区克隆；技能提示词也是构造时的一份快照。
// 伙伴需要「只挂给某个会话的提示词、技能与跨会话工具」，又不能让内核反向依赖
// internal/buddy。于是内核只认这个结构，由宿主提供解析函数。
//
// 生效边界：revision 变了就重建该会话的 runner，在下一轮开始前生效。
// 不替换 history 里的 system 消息——压缩后提示词已被冻进 ActiveContext，
// 替换 history 既不可靠也会破坏前缀缓存。

import (
	"strings"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/tools"
)

// SessionOverlay 是宿主给某个会话附加的执行覆盖层。
type SessionOverlay struct {
	// Revision 是身份/提示词/技能内容的指纹。变化表示“下一轮该换一套装配”。
	Revision string
	// SystemPromptOverride 非空时整体替换基础系统提示词。
	SystemPromptOverride string
	// SystemPromptExtra 非空时追加到基础系统提示词之后（委派任务用）。
	SystemPromptExtra string
	// SkillsPromptOverride 非空时替换技能索引。
	SkillsPromptOverride string
	// Tools 追加/覆盖到该会话的工具面（同名覆盖）。
	Tools []tools.Tool
}

// SessionOverlayProvider 按会话返回覆盖层；没有覆盖时返回 false。
//
// 实现方必须便宜：每轮取 runner 时调用一次，不能做阻塞 IO。
type SessionOverlayProvider func(sessionID string) (SessionOverlay, bool)

// SetSessionOverlayProvider 注入覆盖层解析器。传 nil 等于关闭。
func (r *Runtime) SetSessionOverlayProvider(fn SessionOverlayProvider) {
	if r == nil {
		return
	}
	r.overlayMu.Lock()
	r.overlayProvider = fn
	r.overlayMu.Unlock()
}

// sessionOverlay 读取当前会话的覆盖层。
func (r *Runtime) sessionOverlay(sessionID string) (SessionOverlay, bool) {
	if r == nil || sessionID == "" {
		return SessionOverlay{}, false
	}
	r.overlayMu.RLock()
	fn := r.overlayProvider
	r.overlayMu.RUnlock()
	if fn == nil {
		return SessionOverlay{}, false
	}
	overlay, ok := fn(sessionID)
	if !ok {
		return SessionOverlay{}, false
	}
	return overlay, true
}

// applySessionOverlay 把覆盖层叠加到一份循环配置与工具注册表上。
//
// 前台每会话 runner 与后台（定时/闲时）runner 共用这一段：伙伴的同一身份
// 不能因为轮次由调度器触发就换回普通任务提示词。
func applySessionOverlay(overlay SessionOverlay, opts *loop.TurnLoopOptions, registry *tools.Registry) *tools.Registry {
	if overlay.SystemPromptOverride != "" {
		opts.SystemPrompt = overlay.SystemPromptOverride
	}
	if extra := strings.TrimSpace(overlay.SystemPromptExtra); extra != "" {
		if base := strings.TrimSpace(opts.SystemPrompt); base != "" {
			opts.SystemPrompt = base + "\n\n" + extra
		} else {
			opts.SystemPrompt = extra
		}
	}
	if overlay.SkillsPromptOverride != "" {
		opts.SkillsPrompt = overlay.SkillsPromptOverride
	}
	if len(overlay.Tools) > 0 && registry != nil {
		return registry.With(overlay.Tools...)
	}
	return registry
}
