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

// TestModelFingerprint_CoversRequestOverrides 请求级覆盖必须进模型指纹。
//
// 指纹是「要不要重建模型客户端」的判据。三个字段里任何一个不进指纹，
// 用户改完配置后下一轮仍会复用旧客户端——表现就是「勾了内置工具，却还在
// 用本地 WebSearch」，直到重启进程。
func TestModelFingerprint_CoversRequestOverrides(t *testing.T) {
	base := ModelConfig{
		ProviderID: "magpie", ModelName: "deepseek-flash", Protocol: ProtocolOpenAI,
		BaseURL: "https://api.deepseek.com/v1", APIKey: "k",
	}

	cases := []struct {
		name   string
		mutate func(*ModelConfig)
	}{
		{"BuiltinTools", func(c *ModelConfig) { c.BuiltinTools = []string{"deepseek_web_search"} }},
		{"BuiltinTools 增减", func(c *ModelConfig) { c.BuiltinTools = []string{"deepseek_web_search", "deepseek_read_url"} }},
		{"CustomHeaders 值", func(c *ModelConfig) {
			c.CustomHeaders = []CustomHeader{{Name: "X-Tenant", Value: "acme"}}
		}},
		{"CustomHeaders 名", func(c *ModelConfig) {
			c.CustomHeaders = []CustomHeader{{Name: "X-Other", Value: "acme"}}
		}},
		{"CustomBody", func(c *ModelConfig) {
			c.CustomBody = []CustomBody{{Key: "reasoning", Value: []byte(`{"effort":"max"}`)}}
		}},
		{"CustomBody 值变化", func(c *ModelConfig) {
			c.CustomBody = []CustomBody{{Key: "reasoning", Value: []byte(`{"effort":"low"}`)}}
		}},
	}
	basePrint := ModelFingerprint(base)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			changed := base
			tc.mutate(&changed)
			if ModelFingerprint(changed) == basePrint {
				t.Fatalf("%s 没有进入 ModelFingerprint：改完配置不会重建客户端", tc.name)
			}
		})
	}
}

// TestBuiltinWireCandidates_CanonicalFirst 规范名排在首位，别名在后。
//
// 顺序很重要：官方 api.deepseek.com 只认规范名，中转只认短别名；
// 调用方按顺序尝试，首位即默认行为。
func TestBuiltinWireCandidates_CanonicalFirst(t *testing.T) {
	cases := []struct {
		canonical string
		want      []string
	}{
		{"deepseek_web_search", []string{"deepseek_web_search", "web_search"}},
		{"deepseek_read_url", []string{"deepseek_read_url", "read_url"}},
		// OpenAI 的 web_search 是自身的规范名，没有别名。
		{"web_search", []string{"web_search"}},
		{"image_generation", []string{"image_generation"}},
		{"unknown_tool", []string{"unknown_tool"}},
	}
	for _, tc := range cases {
		got := BuiltinWireCandidates(tc.canonical)
		if len(got) != len(tc.want) {
			t.Fatalf("%s = %v, want %v", tc.canonical, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("%s = %v, want %v", tc.canonical, got, tc.want)
			}
		}
	}
}

// TestResolveBuiltinToolWire_Dialect 方言决定请求里发哪个名字。
//
// 实测依据：magpie/new-api 只认 web_search / read_url，
// 发 deepseek_web_search 会被静默丢弃（HTTP 200 但不执行检索）。
func TestResolveBuiltinToolWire_Dialect(t *testing.T) {
	deepseekTools := []string{"deepseek_web_search", "deepseek_read_url"}

	t.Run("官方端点用规范名", func(t *testing.T) {
		wire := ResolveBuiltinToolWire(BuiltinDialectAuto, "https://api.deepseek.com/v1", deepseekTools)
		if len(wire) != 0 {
			t.Fatalf("官方端点不应改写名字：%v", wire)
		}
	})

	t.Run("中转自动改成短别名", func(t *testing.T) {
		wire := ResolveBuiltinToolWire(BuiltinDialectAuto, "http://127.0.0.1:3425/v1", deepseekTools)
		if wire["deepseek_web_search"] != "web_search" {
			t.Fatalf("web_search 别名 = %q", wire["deepseek_web_search"])
		}
		if wire["deepseek_read_url"] != "read_url" {
			t.Fatalf("read_url 别名 = %q", wire["deepseek_read_url"])
		}
	})

	t.Run("显式 relay 覆盖官方端点判断", func(t *testing.T) {
		wire := ResolveBuiltinToolWire(BuiltinDialectRelay, "https://api.deepseek.com/v1", deepseekTools)
		if wire["deepseek_web_search"] != "web_search" {
			t.Fatalf("显式 relay 应改写，got %v", wire)
		}
	})

	t.Run("显式 official 不改写", func(t *testing.T) {
		wire := ResolveBuiltinToolWire(BuiltinDialectOfficial, "http://127.0.0.1:3425/v1", deepseekTools)
		if len(wire) != 0 {
			t.Fatalf("显式 official 不应改写：%v", wire)
		}
	})

	t.Run("OpenAI web_search 不受影响", func(t *testing.T) {
		wire := ResolveBuiltinToolWire(BuiltinDialectRelay, "https://api.openai.com/v1", []string{"web_search"})
		if len(wire) != 0 {
			t.Fatalf("web_search 是自身规范名，不应被改写：%v", wire)
		}
	})
}

// TestEffectiveBuiltinTools_AliasCollapsesToCanonical 用户手填短名时折回规范名。
//
// 短名 web_search 同属 OpenAI 规范名与 DeepSeek 别名；归属判定必须
// 让 deepseek 模型认得它，否则这一项会被误杀。
func TestEffectiveBuiltinTools_AliasCollapsesToCanonical(t *testing.T) {
	model := ModelSpec{
		ID:           "deepseek-flash",
		BuiltinTools: []string{"web_search", "read_url"},
	}
	got := EffectiveBuiltinTools("deepseek", model, ProtocolResponses)
	if len(got) != 2 {
		t.Fatalf("生效工具 = %v, want 2 项", got)
	}
	if got[0] != "deepseek_web_search" || got[1] != "deepseek_read_url" {
		t.Fatalf("别名应折回规范名，got %v", got)
	}
}

// TestHasBuiltinServerSearch_RecognizesAliases 别名也算联网类工具。
//
// 漏判的后果是本地 WebSearch 与服务端搜索同时下发，重复检索、双份计费。
func TestHasBuiltinServerSearch_RecognizesAliases(t *testing.T) {
	for _, tc := range [][]string{
		{"deepseek_web_search"},
		{"deepseek_read_url"},
		{"web_search"},
		{"read_url"},
		{"Web_Search"},
	} {
		if !HasBuiltinServerSearch(tc) {
			t.Fatalf("%v 应被判成联网类工具", tc)
		}
	}
	if HasBuiltinServerSearch([]string{"image_generation"}) {
		t.Fatal("image_generation 不是联网类工具")
	}
}
