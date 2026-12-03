package model

import (
	"strings"
	"testing"
)

// 循环保护/内容策略/参数错误这类流内业务错误默认不可重试：
// 重试同一段上下文只会再得到同样的结论。
func TestProviderStreamError_BusinessStopIsNotRecoverable(t *testing.T) {
	err := newProviderStreamError(
		"model",
		"502",
		"api_error",
		"这条回复已停止：模型的推理陷入了循环，最近 180 行和句子在重复同一段 45 行的内容",
	)
	if err.Retryable {
		t.Fatal("business stop must not be retryable")
	}
	if err.StreamRecoverable() {
		t.Fatal("business stop must not be stream-recoverable")
	}
	if got := err.StreamRecoveryKind(); got != "provider_business" {
		t.Fatalf("StreamRecoveryKind = %q, want provider_business", got)
	}
	if !strings.Contains(err.Error(), "(type: api_error)") ||
		!strings.Contains(err.Error(), "(code: 502)") {
		t.Fatalf("structured detail lost: %q", err.Error())
	}
}

// 只有明确的限流/过载/超时才允许内核重开流。
func TestProviderStreamError_TransientCodesAreRecoverable(t *testing.T) {
	cases := []struct {
		code, typ, message string
	}{
		{"429", "rate_limit_error", "too many requests"},
		{"", "overloaded_error", "server overloaded"},
		{"", "", "request timed out"},
		{"408", "", "timeout"},
	}
	for _, c := range cases {
		err := newProviderStreamError("model", c.code, c.typ, c.message)
		if !err.StreamRecoverable() {
			t.Fatalf("expected recoverable for %+v", c)
		}
	}
}

// 配额类错误即使带 429 也不该被当成普通限流反复重试。
func TestProviderStreamError_QuotaIsNotRecoverable(t *testing.T) {
	err := newProviderStreamError("model", "429", "insufficient_quota", "quota exhausted")
	if err.StreamRecoverable() {
		t.Fatal("quota exhaustion must not be retried")
	}
}
