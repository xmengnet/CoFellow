package model

import (
	"strings"

	"liyp.cc/cofellow/internal/core/types"
)

// 本文件实现 Anthropic 提示缓存断点。
//
// 为什么必须显式打标记：Anthropic Messages API 与 OpenAI 相反——
// OpenAI 自动缓存且无需任何字段，Anthropic 只有在 content block（或 system 块）
// 上标 `cache_control: {"type":"ephemeral"}` 才会缓存「该断点之前的前缀」。
// 改造前 CoFellow 一个断点都不打，所以 Anthropic 协议的缓存命中
// 完全靠中转网关（new-api 之类）自己加，直连时命中率为零。
//
// 断点策略（最多 4 个，Anthropic 硬限制）：
//
//	1. tools 末尾        —— 工具定义最大且最稳定，优先缓存
//	2. system 末尾       —— 系统提示在会话内基本不变
//	3. 最新一条非 system 消息的最后一个块
//
// 为什么第 3 个断点打在「最新消息」而不是「最后一条用户输入」：
// Anthropic 的缓存是「断点之前的前缀」。把断点固定在最后一条用户输入上，
// 同一轮里后续的 assistant 步骤与工具结果全部落在断点之后——每一步都要
// 以未命中价重发，直到下一轮用户输入才被纳入缓存。把断点每次前移到最新
// 消息，则下一步请求能命中上一步写下的前缀，只付新增部分；这与原版
// ZCode 的 finalizeLatestNonSystemMessageCacheControl 是同一策略。
//
// 为什么优先 tools 而不是消息：Anthropic 按断点顺序缓存前缀，
// 断点越靠前、可复用的公共前缀越长。tools 与 system 在会话内恒定，
// 先缓存它们能让后续每一轮都命中这两段。

// anthropicCacheBreakpoints 是单请求允许的最大断点数（Anthropic 硬限制）。
const anthropicCacheBreakpoints = 4

// anthropicCacheControl 是 Anthropic 提示缓存断点标记。
//
// 只有 ephemeral 一种取值（5 分钟 TTL）。超过 4 个断点会被 API 拒绝。
type anthropicCacheControl struct {
	Type string `json:"type"` // "ephemeral"
}

// anthropicSystemBlock 是 system 的块形态。
//
// Anthropic 允许 system 传字符串或块数组；要打 cache_control 必须是数组。
// 合并成一个块而不是逐条保留：系统提示在 CoFellow 里是若干 role=system
// 消息拼接而成，断点只需要落在整段末尾，拆成多块只会浪费断点名额。
type anthropicSystemBlock struct {
	Type         string                 `json:"type"` // "text"
	Text         string                 `json:"text"`
	CacheControl *anthropicCacheControl `json:"cache_control,omitempty"`
}

// ephemeral 返回一个 ephemeral 断点标记。
//
// 每次新建实例而不是共享同一个指针：断点会被不同请求、不同 block 持有，
// 共享指针一旦被后续修改会跨请求串味。
func ephemeral() *anthropicCacheControl {
	return &anthropicCacheControl{Type: "ephemeral"}
}

// applyAnthropicCacheBreakpoints 在已构造的请求上打缓存断点。
//
// 原地修改 req；返回实际打上的断点数（供测试与诊断观察）。
//
// 顺序很重要：先 tools，再 system，最后消息。
// Anthropic 按断点顺序缓存前缀，断点越靠前，可复用的公共前缀越多；
// 如果先打消息断点，前面 tools/system 的变化会让整段缓存失效。
func applyAnthropicCacheBreakpoints(req *anthropicMessagesRequest) int {
	if req == nil {
		return 0
	}
	used := 0

	// 1. tools 末尾：工具定义通常几百到几千 token，且在会话内恒定。
	if len(req.Tools) > 0 && used < anthropicCacheBreakpoints {
		last := &req.Tools[len(req.Tools)-1]
		last.CacheControl = ephemeral()
		used++
	}

	// 2. system 末尾：系统提示（含用户全局指令、项目规则）在会话内恒定。
	if len(req.System) > 0 && used < anthropicCacheBreakpoints {
		last := &req.System[len(req.System)-1]
		if strings.TrimSpace(last.Text) != "" {
			last.CacheControl = ephemeral()
			used++
		}
	}

	// 3. 最新一条非 system 消息的最后一个可缓存块：增量缓存断点。
	//
	// 每次请求只打一个消息断点；下一次请求把它当作前缀读取，只写新增部分。
	// tool_result / tool_use 同样可以承载 cache_control（Anthropic 的
	// content block 都支持），这样同一轮里多步工具调用的结果也能增量缓存。
	if used < anthropicCacheBreakpoints {
		if idx := lastCacheableMessageIndex(req.Messages); idx >= 0 {
			msg := &req.Messages[idx]
			if block := lastCacheableBlockIndex(msg.Content); block >= 0 {
				msg.Content[block].CacheControl = ephemeral()
				used++
			}
		}
	}

	return used
}

// lastCacheableMessageIndex 从后往前找最后一条带可缓存块的消息。
func lastCacheableMessageIndex(messages []anthropicMessage) int {
	for i := len(messages) - 1; i >= 0; i-- {
		if lastCacheableBlockIndex(messages[i].Content) >= 0 {
			return i
		}
	}
	return -1
}

// lastCacheableBlockIndex 返回消息里最后一个能安全承载 cache_control 的块。
//
// 空文本块跳过：部分端点会以「block 必须非空」拒绝请求。工具调用与工具
// 结果块在 Anthropic 上同样支持 cache_control，不能因为类型而跳过——跳过
// 会让轮内工具结果失去增量缓存。
func lastCacheableBlockIndex(blocks []anthropicContentBlock) int {
	for i := len(blocks) - 1; i >= 0; i-- {
		switch blocks[i].Type {
		case "text":
			if strings.TrimSpace(blocks[i].Text) == "" {
				continue
			}
		case "tool_use", "tool_result", "image":
		default:
			continue
		}
		return i
	}
	return -1
}

// anthropicSystemText 把多条 role=system 消息拼成一段系统提示。
//
// 保留原顺序、用空行分隔：Anthropic 只有一个 system 字段，
// 多条 system 消息必须在客户端合并，位置语义由顺序表达。
func anthropicSystemText(messages []types.ModelMessage) string {
	var b strings.Builder
	for _, m := range messages {
		if m.Role != types.RoleSystem {
			continue
		}
		text := strings.TrimSpace(m.Content.Text)
		if text == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(text)
	}
	return b.String()
}
