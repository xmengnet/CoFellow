package modelcatalog

import (
	"strings"
	"testing"
)

// TestSnapshotLoads 验证内嵌快照能解压、解析，并给出合理规模。
//
// 快照是提交进仓库的二进制产物，最容易出的问题不是逻辑而是语法问题：
// 生成脚本改坏输出时，这里会立刻失败，而不是等到运行时静默失去全部档位。
func TestSnapshotLoads(t *testing.T) {
	providers, models := Counts()
	if providers < 200 {
		t.Fatalf("供应商数量异常: %d（快照可能没生成完整）", providers)
	}
	if models < 5000 {
		t.Fatalf("模型数量异常: %d（快照可能没生成完整）", models)
	}
	generatedAt, source := SnapshotInfo()
	if generatedAt == "" {
		t.Errorf("快照缺少生成日期")
	}
	if !strings.Contains(source, "models.dev") {
		t.Errorf("快照来源异常: %q", source)
	}
}

// TestLookupByProvider 验证「供应商 + 模型」精确查找。
func TestLookupByProvider(t *testing.T) {
	cases := []struct {
		provider, model string
		wantMode        string
		wantLevels      []string
	}{
		{"zai", "glm-5.3-flash", ModeLevels, []string{"low", "high", "max"}},
		{"zai", "GLM-5.3-Flash", ModeLevels, []string{"low", "high", "max"}}, // 大小写不敏感
		{"openai", "gpt-6-luna", ModeLevels, []string{"none", "low", "medium", "high", "xhigh", "max"}},
		{"anthropic", "claude-haiku-4-5", ModeBudget, []string{"none", "low", "medium", "high"}},
		{"moonshotai", "kimi-k2.7-code", ModeAlways, []string{LevelEnabled}},
	}
	for _, c := range cases {
		got := Lookup(c.provider, c.model)
		if got.Mode != c.wantMode {
			t.Errorf("%s/%s: mode = %q, want %q", c.provider, c.model, got.Mode, c.wantMode)
			continue
		}
		if got.Source != SourceCatalog {
			t.Errorf("%s/%s: source = %q, want catalog", c.provider, c.model, got.Source)
		}
		if !sameLevels(got.Levels, c.wantLevels) {
			t.Errorf("%s/%s: levels = %v, want %v", c.provider, c.model, got.Levels, c.wantLevels)
		}
	}
}

// TestProviderAliasResolves 验证 CoFellow 预设 ID 能映射到快照 ID。
//
// 用户配置里叫 zhipu / kimi / xiaomimimo，models.dev 里叫 zhipuai /
// moonshotai / xiaomi。别名断了这几个供应商就永远查不到档位。
func TestProviderAliasResolves(t *testing.T) {
	cases := []struct{ preset, model, wantMode string }{
		{"zhipu", "glm-4.6", ModeToggle},
		{"kimi", "kimi-k3", ModeLevels},
		{"xiaomimimo", "mimo-v2.6-flash", ModeToggle},
	}
	for _, c := range cases {
		got := Lookup(c.preset, c.model)
		if got.Mode != c.wantMode {
			t.Errorf("%s/%s: mode = %q，别名映射可能失效（want %q）", c.preset, c.model, got.Mode, c.wantMode)
		}
	}
}

// TestCustomProviderSkipsAlias 验证自定义供应商不会误用别名。
//
// custom-1 与快照里任何一家都不是同一个服务。若它被映射到某个真实供应商，
// 会让用户自定义中转上的同名模型套上完全无关的档位，最终就是 400。
func TestCustomProviderSkipsAlias(t *testing.T) {
	// 同一型号在快照里有结论，但 custom 供应商不该直接用它；这里只要求
	// 不走「供应商精确」这条路径，落到归一化/规则后结论仍应合理。
	got := Lookup("custom-1", "glm-5.3-flash")
	if !got.Known() {
		t.Fatalf("custom 供应商的已知型号应有兜底结论，got %+v", got)
	}
	if got.Source == SourceCatalog && strings.HasPrefix(got.Hit, "custom") {
		t.Errorf("custom 供应商不应产生带 custom 前缀的目录命中: %+v", got)
	}
}

// TestLookupNormalizedAcrossProviders 验证路由前缀不影响查找。
//
// 用户从中转拉到的 ID 常带渠道前缀（magpie 的 auto/、codearts/ 等）。
// 归一化要能把它们还原成型号本身，否则这类模型永远显示「不支持推理强度」。
func TestLookupNormalizedAcrossProviders(t *testing.T) {
	cases := []struct{ model, wantMode string }{
		{"auto/glm-5.3-flash", ModeLevels},
		{"codearts/deepseek-v4.1-flash", ModeLevels},
		{"deepseek-v4.1-flash", ModeLevels},
		{"kimi-k3.1-pro-highspeed", ModeLevels},
	}
	for _, c := range cases {
		got := Lookup("magpie", c.model)
		if got.Mode != c.wantMode {
			t.Errorf("%s: mode = %q, want %q (levels=%v hit=%s)", c.model, got.Mode, c.wantMode, got.Levels, got.Hit)
		}
	}
}

// TestRuleFallback 验证目录未收录的型号仍有家族规则兜底。
func TestRuleFallback(t *testing.T) {
	cases := []struct {
		model    string
		wantMode string
		wantLv   []string
	}{
		{"glm-5.3-flash-preview-0901", ModeLevels, []string{"low", "high", "max"}},
		{"deepseek-v4-pro-0813", ModeLevels, []string{"none", "low", "high", "max"}},
		{"qwen3.8-flash", ModeLevels, []string{"low", "medium", "xhigh"}},
		{"kimi-k2.7-code", ModeAlways, []string{LevelEnabled}},
		{"mimo-v2-flash", ModeToggle, []string{"none", LevelEnabled}},
	}
	for _, c := range cases {
		got := Lookup("unknown-provider", c.model)
		if got.Mode != c.wantMode {
			t.Errorf("%s: mode = %q, want %q", c.model, got.Mode, c.wantMode)
			continue
		}
		if got.Source != SourceRule {
			t.Errorf("%s: source = %q, want rule", c.model, got.Source)
		}
		if !sameLevels(got.Levels, c.wantLv) {
			t.Errorf("%s: levels = %v, want %v", c.model, got.Levels, c.wantLv)
		}
	}
}

// TestRuleOrderPutsSpecificFirst 验证精确规则不会被宽泛规则吃掉。
//
// glm-5 与 glm-5.3 两条规则都匹配 "glm-5.3-flash"；顺序错了档位就退化成两档开关。
func TestRuleOrderPutsSpecificFirst(t *testing.T) {
	if got := Lookup("", "glm-5.3-flash"); got.Mode != ModeLevels {
		t.Fatalf("glm-5.3 被宽泛规则覆盖: mode=%q levels=%v hit=%s", got.Mode, got.Levels, got.Hit)
	}
	if got := Lookup("", "glm-5-turbo"); got.Mode != ModeToggle {
		t.Fatalf("glm-5-turbo 应为 toggle: mode=%q hit=%s", got.Mode, got.Hit)
	}
}

// TestGlm52KeepsStrengthLevels 验证 GLM-5.2 不被降级成纯开关。
//
// ZCode 规则给 [disabled,high,max]，models.dev 给 toggle+effort[high,max]：
// 合起来是「可关 + 两档强度」。若退化成 toggle，用户就选不到 high/max 了。
func TestGlm52KeepsStrengthLevels(t *testing.T) {
	got := Lookup("", "GLM-5.2")
	if got.Mode != ModeLevels {
		t.Fatalf("GLM-5.2 应为可调档，got mode=%q levels=%v", got.Mode, got.Levels)
	}
	if !containsLevel(got.Levels, "high") || !containsLevel(got.Levels, "max") {
		t.Fatalf("GLM-5.2 应保留 high/max，got %v", got.Levels)
	}
	if !containsLevel(got.Levels, "none") {
		t.Fatalf("GLM-5.2 应能关闭，got %v", got.Levels)
	}
}

// TestUnknownModelStaysUnknown 验证查不到时不给结论。
//
// 这是最重要的一条：宁可不发思考字段，也不能伪造档位。
// 伪造会让请求层真的下发 reasoning_effort，严格校验的上游直接 400。
func TestUnknownModelStaysUnknown(t *testing.T) {
	cases := []string{"some-random-model", "internally-built-mystery", "zzz"}
	for _, model := range cases {
		got := Lookup("custom-1", model)
		if got.Known() {
			t.Errorf("%s: 不应有结论，got %+v", model, got)
		}
		if len(got.Levels) != 0 {
			t.Errorf("%s: 不应给档位，got %v", model, got.Levels)
		}
	}
}

// TestUncontrolledIsAlwaysNotLevels 验证「会思考但不可控」不被当成可调档。
//
// models.dev 的 reasoning_options: [] 表示模型会思考但没有可调参数。
// 把它当成 levels 会让 UI 画出一个假滑杆。
func TestUncontrolledIsAlwaysNotLevels(t *testing.T) {
	idx, err := load()
	if err != nil {
		t.Fatalf("加载快照: %v", err)
	}
	var found bool
	for _, entries := range idx.normalized {
		for _, e := range entries {
			cap := e.model.Reasoning
			if cap == nil || !cap.Uncontrolled || len(cap.Effort) > 0 || cap.Toggle || cap.Budget != nil {
				continue
			}
			r, ok := reasoningOf(e.model, "test")
			if !ok {
				t.Fatalf("%s/%s: uncontrolled 应给出结论", e.provider, e.modelID)
			}
			if r.Mode != ModeAlways {
				t.Fatalf("%s/%s: uncontrolled 应为 always，got %q", e.provider, e.modelID, r.Mode)
			}
			found = true
			break
		}
		if found {
			break
		}
	}
	if !found {
		t.Skip("快照里没有 uncontrolled 条目，跳过")
	}
}

// TestToggleCarriesOffLevel 验证 toggle 形态带「关闭」档。
//
// 少了 none，用户就无法关掉思考——这正是改造前 toggle 模型无法表达的缺口。
func TestToggleCarriesOffLevel(t *testing.T) {
	got := Lookup("zai", "glm-4.6")
	if got.Mode != ModeToggle {
		t.Fatalf("equipped model: mode = %q", got.Mode)
	}
	if !containsLevel(got.Levels, "none") {
		t.Fatalf("toggle 形态必须能关闭: levels=%v", got.Levels)
	}
	if !containsLevel(got.Levels, LevelEnabled) {
		t.Fatalf("toggle 形态必须有开启档: levels=%v", got.Levels)
	}
}

// TestNormalizeModelID 验证归一化只剥无信息部分。
func TestNormalizeModelID(t *testing.T) {
	cases := []struct{ in, want string }{
		{"auto/glm-5.3-flash", "glm-5-3-flash"},
		{"codearts/deepseek-v4.1-flash", "deepseek-v4-1-flash"},
		{"claude-opus-4-8-20260723", "claude-opus-4-8"},
		{"openai/gpt-6-luna:batch", "gpt-6-luna"},
		{"kimi-k3.1-pro-highspeed", "kimi-k3-1-pro"},
		{"", ""},
	}
	for _, c := range cases {
		if got := normalizeModelID(c.in); got != c.want {
			t.Errorf("normalizeModelID(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestProviderModelsListsCatalogIDs 验证设置页的目录对照数据可用。
func TestProviderModelsListsCatalogIDs(t *testing.T) {
	if ids := ProviderModels("zai"); len(ids) < 10 {
		t.Fatalf("zai 模型列表异常: %v", ids)
	}
	if ids := ProviderModels("custom-1"); len(ids) != 0 {
		t.Fatalf("custom 供应商不应返回目录模型: %v", ids)
	}
}

func sameLevels(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestImageOutputSupported 验证「看图」与「出图」两条能力互不推导。
func TestImageOutputSupported(t *testing.T) {
	cases := []struct {
		name            string
		provider, model string
		wantInput       bool
		wantOutput      bool
	}{
		// 视觉输入强、输出纯文本：不能因为 image=true 就发 modalities。
		{name: "vision only", provider: "openai", model: "gpt-4o", wantInput: true, wantOutput: false},
		// 快照里没有的图片模型：家族规则兜底。
		{name: "gemini image rule", provider: "openrouter", model: "google/gemini-2.5-flash-image-preview", wantOutput: true},
		{name: "gpt-image rule", provider: "custom-1", model: "gpt-image-1", wantOutput: true},
		{name: "unknown plain", provider: "custom-1", model: "my-chat-model"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ImageSupported(c.provider, c.model); got != c.wantInput {
				t.Errorf("ImageSupported = %v, want %v", got, c.wantInput)
			}
			if got := ImageOutputSupported(c.provider, c.model); got != c.wantOutput {
				t.Errorf("ImageOutputSupported = %v, want %v", got, c.wantOutput)
			}
		})
	}
}
