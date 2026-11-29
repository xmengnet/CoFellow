package logging

import (
	"encoding/json"
	"regexp"
	"strings"
)

// sensitiveKey 匹配凭据类字段名，语义与 ZCode 的 DefaultLogRedactor 一致。
// 注意 token 子串会命中 inputTokens / cacheReadTokens 这类计数键，所以
// 先用 countKeys 白名单放行，再走这条规则。
var sensitiveKey = regexp.MustCompile(`(?i)(api[-_]?key|authorization|cookie|credential|password|secret|token)`)

// countKeys 是「名字里带 token、但值是计数」的白名单（小写、去掉 - 和 _）。
//
// 原版用 token 子串直接打码，结果 model.response.diagnostics 里的
// usageCacheReadTokens 全变成 [Redacted]，排障时看不到用量。计数不是凭据，
// 这里逐项列出，不按后缀通配——access_tokens / session_tokens 这类真凭据
// 不能被顺带放行。
var countKeys = map[string]bool{
	"inputtokens":         true,
	"outputtokens":        true,
	"cachedtokens":        true,
	"cachereadtokens":     true,
	"cachewritetokens":    true,
	"cachecreationtokens": true,
	"reasoningtokens":     true,
	"prompttokens":        true,
	"completiontokens":    true,
	"totaltokens":         true,
	"contexttokens":       true,
	"maxtokens":           true,
	"maxinputtokens":      true,
	"maxoutputtokens":     true,
	"tokencount":          true,
	"toolcallcount":       true,
}

const (
	redactedMarker   = "[Redacted]"
	depthLimitMarker = "[Redacted:DepthLimit]"
	maxRedactDepth   = 8
)

// redactMap 返回脱敏后的副本；输入为 nil 或脱敏后为空时返回 nil，
// 避免日志里出现空的 context 对象。
func redactMap(m map[string]any) map[string]any {
	if len(m) == 0 {
		return nil
	}
	out, _ := redactValue(m, 0).(map[string]any)
	if len(out) == 0 {
		return nil
	}
	return out
}

func redactValue(value any, depth int) any {
	if depth > maxRedactDepth {
		return depthLimitMarker
	}
	switch v := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, item := range v {
			if isSensitiveKey(k) {
				out[k] = redactedMarker
				continue
			}
			out[k] = redactValue(item, depth+1)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = redactValue(item, depth+1)
		}
		return out
	case []string:
		// 高频类型，避免先装箱再反射；元素是字符串，无需脱敏。
		return v
	case string, bool, nil,
		int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64,
		float32, float64, json.Number:
		return v
	default:
		// 未知结构（结构体指针等）不冒险序列化，打占位符。
		return "[Redacted:Unsupported]"
	}
}

func isSensitiveKey(key string) bool {
	normalized := strings.ToLower(strings.NewReplacer("-", "", "_", "").Replace(key))
	if countKeys[normalized] {
		return false
	}
	return sensitiveKey.MatchString(key)
}

// 错误消息里出现的 URL 也要脱敏：网络错误、文件读取错误经常把原始 URL
// 原样拼进 message，而市场地址/回调地址的 query 很可能带 token。
var (
	urlQueryValue = regexp.MustCompile(`([?&][A-Za-z0-9_.~%\[\]-]+=)[^&\s"'<>]+`)
	urlUserInfo   = regexp.MustCompile(`(://[^/\s:@]+:)[^@/\s]+@`)
)

// sanitizeErrorText 去掉 URL 里的 userinfo 密码与 query 值。
// 只处理错误消息，不改普通日志正文（正文由调用方控制，不承载用户数据）。
func sanitizeErrorText(s string) string {
	if s == "" {
		return s
	}
	s = urlUserInfo.ReplaceAllString(s, "${1}[Redacted]@")
	return urlQueryValue.ReplaceAllString(s, "${1}[Redacted]")
}
