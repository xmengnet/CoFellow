package model

import (
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/loop"
)

// auxiliary.go：辅助调用（记忆提炼 / 记忆整理 / 标题生成）的模型口径。
//
// 对齐原版 ZCode 的 auxiliaryModelOptions
// （apps/zcode-cli/packages/core/src/model/auxiliary-model-options.ts）：
//  1. 思考档位取模型声明的最弱一档（有 none 就用 none），没有声明档位就不发思考字段；
//  2. 输出上限压到 5000（配置更小时保持更小值）。
//
// 为什么必须有这一层：这些内部任务与主对话共用同一份模型配置，用户把思考
// 档位调到 max 后，一次提炼要先思考几十秒，30s 预算必然超时，且失败被后台
// goroutine 吞掉——用户侧只看到「记忆永远不更新」。
const auxiliaryMaxOutputTokens = 5000

// auxiliaryConfig 把一份主对话配置收敛成辅助调用口径。
//
// 档位优先级：模型声明了 none（关闭思考）就用 none，否则用声明列表里最弱的
// 一档；完全没声明档位时清空 ReasoningLevel，按「不发思考字段」处理。
// 不能简单取 levels[0]：部分目录把 none 排在最后，那是「关闭」而不是「最弱」。
func auxiliaryConfig(cfg Config) Config {
	levels := config.MergeReasoningLevels(cfg.ReasoningLevels)
	cfg.ReasoningLevels = levels
	cfg.ReasoningLevel = auxiliaryReasoningLevel(levels)

	// 选中「关闭思考」时不下发任何思考字段：
	// `reasoning_effort: "none"` 不是所有上游都认（OpenAI o 系只接受
	// minimal〜high），严格端点会直接 400。不发字段各协议都安全。
	if cfg.ReasoningLevel == "" || cfg.ReasoningLevel == config.ReasoningNone {
		cfg.ReasoningMap = string(ReasoningMapNone)
	}

	// 输出上限只减不增：用户本来就配得更小时保持更小的值。
	if cfg.MaxTokens <= 0 || cfg.MaxTokens > auxiliaryMaxOutputTokens {
		cfg.MaxTokens = auxiliaryMaxOutputTokens
	}
	return cfg
}

// auxiliaryReasoningLevel 选出辅助调用要用的档位；空串表示不发思考字段。
func auxiliaryReasoningLevel(levels []string) string {
	for _, level := range levels {
		if normalizeReasoningLevel(level) == config.ReasoningNone {
			return config.ReasoningNone
		}
	}
	if len(levels) == 0 {
		return ""
	}
	// MergeReasoningLevels 已按强度排序，第一个就是最弱档。
	return normalizeReasoningLevel(levels[0])
}

// AuxiliaryClient 为 Chat Completions 客户端返回辅助口径的孪生客户端。
//
// 复用同一个 http.Client 与 handler：连接池与流回调都不需要重建，
// 只有请求体里的思考档位与输出上限不同。
func (c *Client) AuxiliaryClient() loop.ModelClient {
	if c == nil {
		return nil
	}
	clone := *c
	clone.cfg = auxiliaryConfig(c.cfg)
	return &clone
}

// AuxiliaryClient 为 Anthropic 客户端返回辅助口径的孪生客户端。
func (c *AnthropicClient) AuxiliaryClient() loop.ModelClient {
	if c == nil {
		return nil
	}
	clone := *c
	clone.cfg = auxiliaryConfig(c.cfg)
	return &clone
}

// AuxiliaryClient 为 Responses 客户端返回辅助口径的孪生客户端。
func (c *responsesClient) AuxiliaryClient() loop.ModelClient {
	if c == nil {
		return nil
	}
	clone := *c
	clone.cfg = auxiliaryConfig(c.cfg)
	return &clone
}

// AuxiliaryClient 对本地引导客户端是恒等变换：它根本不发网络请求。
func (h *HelperClient) AuxiliaryClient() loop.ModelClient {
	if h == nil {
		return nil
	}
	return h
}

// AuxiliaryClient 对纯图片客户端是恒等变换：它的 Chat 一律报错，
// 提炼走不到这里（Runtime 在构造提炼器时已按对话能力筛选）。
func (c *ImageClient) AuxiliaryClient() loop.ModelClient {
	if c == nil {
		return nil
	}
	return c
}

var (
	_ loop.AuxiliaryModelClient = (*Client)(nil)
	_ loop.AuxiliaryModelClient = (*AnthropicClient)(nil)
	_ loop.AuxiliaryModelClient = (*responsesClient)(nil)
	_ loop.AuxiliaryModelClient = (*HelperClient)(nil)
	_ loop.AuxiliaryModelClient = (*ImageClient)(nil)
)
