package config

import "testing"

// TestSuggestBuiltinTools_ByModelAndProtocol 验证候选按模型与协议筛选：
// DeepSeek 只出现在 openai/responses 下，OpenAI 的 web_search 只在 Responses 下，
// 出图要求模型支持图片输出，不匹配的模型返回空（UI 整段隐藏）。
func TestSuggestBuiltinTools_ByModelAndProtocol(t *testing.T) {
	cases := []struct {
		name     string
		provider string
		model    ModelSpec
		protocol string
		want     []string
	}{
		{
			name:     "DeepSeek 在 Chat Completions 下",
			provider: "magpie",
			model:    ModelSpec{ID: "auto/deepseek-v4.1-flash"},
			protocol: ProtocolOpenAI,
			want:     []string{"deepseek_web_search", "deepseek_read_url"},
		},
		{
			name:     "DeepSeek 在 Responses 下",
			provider: "deepseek",
			model:    ModelSpec{ID: "deepseek-flash"},
			protocol: ProtocolResponses,
			want:     []string{"deepseek_web_search", "deepseek_read_url"},
		},
		{
			name:     "DeepSeek 在 Anthropic 协议下不可用",
			provider: "deepseek",
			model:    ModelSpec{ID: "deepseek-flash"},
			protocol: ProtocolAnthropic,
			want:     nil,
		},
		{
			name:     "GPT 在 Responses 下有服务端搜索",
			provider: "openai",
			model:    ModelSpec{ID: "gpt-6-luna"},
			protocol: ProtocolResponses,
			want:     []string{"web_search"},
		},
		{
			name:     "GPT 在 Chat Completions 下没有服务端搜索",
			provider: "openai",
			model:    ModelSpec{ID: "gpt-6-luna"},
			protocol: ProtocolOpenAI,
			want:     nil,
		},
		{
			name:     "支持出图的模型多一项",
			provider: "openai",
			model:    ModelSpec{ID: "gpt-6-luna", SupportsImageOutput: true},
			protocol: ProtocolResponses,
			want:     []string{"web_search", "image_generation"},
		},
		{
			name:     "无关模型没有任何候选",
			provider: "ollama",
			model:    ModelSpec{ID: "qwen3:8b"},
			protocol: ProtocolResponses,
			want:     nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := SuggestBuiltinTools(tc.provider, tc.model, tc.protocol)
			types := make([]string, 0, len(got))
			for _, spec := range got {
				types = append(types, spec.Type)
			}
			if len(types) != len(tc.want) {
				t.Fatalf("候选 = %v, want %v", types, tc.want)
			}
			for i := range types {
				if types[i] != tc.want[i] {
					t.Fatalf("候选 = %v, want %v", types, tc.want)
				}
			}
		})
	}
}

// TestEffectiveBuiltinTools_FiltersStale 用户选择里已不再适用的条目被丢弃，
// 避免「界面看不到、请求还在发」。
func TestEffectiveBuiltinTools_FiltersStale(t *testing.T) {
	model := ModelSpec{
		ID:           "deepseek-flash",
		BuiltinTools: []string{"deepseek_web_search", "web_search", "unknown_tool", "deepseek_web_search"},
	}
	got := EffectiveBuiltinTools("deepseek", model, ProtocolResponses)
	if len(got) != 1 || got[0] != "deepseek_web_search" {
		t.Fatalf("生效工具 = %v, want [deepseek_web_search]", got)
	}
}

// TestEffectiveBuiltinTools_EmptyWhenUnsupported 模型不再匹配时整体失效。
func TestEffectiveBuiltinTools_EmptyWhenUnsupported(t *testing.T) {
	model := ModelSpec{ID: "qwen3:8b", BuiltinTools: []string{"deepseek_web_search"}}
	if got := EffectiveBuiltinTools("ollama", model, ProtocolResponses); len(got) != 0 {
		t.Fatalf("不应生效：%v", got)
	}
}

// TestValidCustomBody_DropsBadEntries 非法 JSON 与空 key 被丢弃。
func TestValidCustomBody_DropsBadEntries(t *testing.T) {
	got := ValidCustomBody([]CustomBody{
		{Key: "  ", Value: []byte(`1`)},
		{Key: "broken", Value: []byte(`{oops`)},
		{Key: "ok", Value: []byte(`{"a":1}`)},
	})
	if len(got) != 1 || got[0].Key != "ok" {
		t.Fatalf("清洗结果 = %+v", got)
	}
}

// TestValidCustomHeaders_RejectsHeaderInjection 头名带空格/冒号、值带换行的一律拒绝。
func TestValidCustomHeaders_RejectsHeaderInjection(t *testing.T) {
	got := ValidCustomHeaders([]CustomHeader{
		{Name: "X-Ok", Value: "v"},
		{Name: "Bad Name", Value: "v"},
		{Name: "X-Colon:Evil", Value: "v"},
		{Name: "X-CRLF", Value: "a\r\nInjected: 1"},
		{Name: "X-Empty", Value: ""},
	})
	if len(got) != 1 || got[0].Name != "X-Ok" {
		t.Fatalf("清洗结果 = %+v", got)
	}
}
