package config

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
)

// ModelFingerprint 返回一组模型配置的稳定指纹。
//
// 热切换判定不能只看 (ProviderID, ModelID)：同一模型改了 BaseURL、APIKey、
// 协议、上下文窗口、输出上限或思考档位后，客户端仍会按旧参数发请求。
// 指纹覆盖所有会影响一次请求的事实，只用于比较，不含任何网络语义。
func ModelFingerprint(cfg ModelConfig) string {
	var b strings.Builder
	writeFingerprintField(&b, cfg.ProviderID)
	writeFingerprintField(&b, cfg.Protocol)
	writeFingerprintField(&b, cfg.BaseURL)
	writeFingerprintField(&b, cfg.APIKey)
	writeFingerprintField(&b, cfg.ModelName)
	writeFingerprintField(&b, strconv.FormatFloat(float64(cfg.Temperature), 'f', -1, 32))
	writeFingerprintField(&b, strconv.Itoa(cfg.MaxTokens))
	writeFingerprintField(&b, strconv.Itoa(cfg.ContextWindow))
	writeFingerprintField(&b, strconv.Itoa(cfg.MaxOutputTokens))
	writeFingerprintField(&b, strconv.FormatBool(cfg.SupportsVision))
	// 出图能力决定请求体是否带 modalities，必须进指纹。
	writeFingerprintField(&b, strconv.FormatBool(cfg.SupportsImageOutput))
	writeFingerprintField(&b, strconv.FormatBool(cfg.ImageGeneration))
	writeFingerprintField(&b, strconv.FormatBool(cfg.SupportsTools))
	writeFingerprintField(&b, strings.Join(cfg.ReasoningLevels, ","))
	writeFingerprintField(&b, cfg.ReasoningLevel)
	// ReasoningMode 决定 toggle 形态下发哪个字段（thinking/enable_thinking 等），
	// 形态变了请求体就变了，必须进指纹。
	writeFingerprintField(&b, cfg.ReasoningMode)
	// ReasoningMap 改变请求体形态（同一档位可能变成 reasoning_effort 或 thinking.budget），
	// 属于「会影响一次请求的事实」，必须进指纹，否则改完映射不会重建客户端。
	writeFingerprintField(&b, cfg.ReasoningMap)
	// ReasoningReplay 改变历史投影范围，同样会影响下一次请求的历史内容。
	writeFingerprintField(&b, cfg.ReasoningReplay)
	// 请求级覆盖直接改变发出去的请求体/请求头，任何一项变了都必须重建客户端。
	//
	// 漏掉它们时的表现极隐蔽：用户在模型设置里勾上「服务端内置工具」或加了
	// 自定义头，配置已落盘、界面也已勾选，但下一轮仍复用旧客户端——
	// 请求里既没有内置工具也没有自定义头，看起来像「设置没生效」，只有重启
	// 进程（重新装配 Runtime）才对。BuiltinTools 还会连带影响本地工具面
	// （FilterLocalSearchTools 要据此摘掉本地 WebSearch），漏判的后果更明显。
	for _, header := range cfg.CustomHeaders {
		writeFingerprintField(&b, header.Name)
		writeFingerprintField(&b, header.Value)
	}
	for _, item := range cfg.CustomBody {
		writeFingerprintField(&b, item.Key)
		writeFingerprintField(&b, string(item.Value))
	}
	for _, toolType := range cfg.BuiltinTools {
		writeFingerprintField(&b, toolType)
	}
	// 方言改变 tools[].type 的实际取值，同样属于「会影响一次请求的事实」。
	writeFingerprintField(&b, cfg.BuiltinToolDialect)

	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

func writeFingerprintField(b *strings.Builder, value string) {
	b.WriteString(strconv.Itoa(len(value)))
	b.WriteByte(':')
	b.WriteString(value)
	b.WriteByte('\n')
}

// ClampReasoningLevel 把选择收敛到模型声明列表内的档位。
//
// 返回空串表示该模型不支持思考档位；原档位仍有效时原样返回，失效时回落到
// 「最接近默认档（medium）的声明档位」，而不是最高档。
//
// 为什么不再回落最高档：档位残留/远端改档都会走到这里，取最高档等于把用户的
// 一次普通模型切换静默拉满推理强度——既费 token 又延迟，对声明了 max 却只接受
// 低档的渠道还会直接 400。原版 ZCode 的 normalizeModelSelection 在档位失效时
// 只保留模型身份、不静默补档位；这里退一步选「最接近中档」的值，保证请求层与
// 会话记录拿到的是同一个确定性档位，同时不往更高强度漂移。
func ClampReasoningLevel(levels []string, level string) string {
	merged := MergeReasoningLevels(levels)
	if len(merged) == 0 {
		return ""
	}
	normalized := normalizeReasoningLevelValue(level)
	if normalized != "" {
		for _, candidate := range merged {
			if candidate == normalized {
				return candidate
			}
		}
	}
	return closestReasoningLevel(merged, ReasoningMedium)
}

// closestReasoningLevel 返回声明列表里与 target 档位最接近的档位。
//
// 按 ReasoningLevelRank 的强度权重算距离；距离相同时取更高档。
// 为什么同距取高：列表里缺中档时（如 low/high/max），最低档的体感接近「几乎
// 不思考」，与中档的意图差得更远；取更高的一侧更接近用户原来的选择。
func closestReasoningLevel(levels []string, target string) string {
	if len(levels) == 0 {
		return ""
	}
	targetRank := ReasoningLevelRank(target)
	best := levels[0]
	bestDistance := absInt(ReasoningLevelRank(best) - targetRank)
	for _, candidate := range levels[1:] {
		distance := absInt(ReasoningLevelRank(candidate) - targetRank)
		// 距离相同：取更高档（列表已按强度排序，后面的更强）。
		if distance <= bestDistance {
			best = candidate
			bestDistance = distance
		}
	}
	return best
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
