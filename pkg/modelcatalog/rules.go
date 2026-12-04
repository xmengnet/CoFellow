package modelcatalog

import (
	"regexp"
	"strings"
)

// 本文件实现查找链最后一环：家族正则规则。
//
// 规则的唯一目的是「目录里没有这个型号时，仍能给出可信结论」。
// 因此每条规则都必须有出处，写进注释里——没有出处的规则就是猜测，
// 猜测会直接变成请求体里的错误字段。
//
// 出处只有两类：
//   - 原版 ZCode `config/provider/zcode-builtin.json` 的 modelRules（正则 + values）；
//   - models.dev 已声明过的同族型号（族内档位一致）。
//
// 规则顺序有意义：先匹配更具体的型号（glm-5.3 在 glm-5 之前），
// 否则宽泛规则会吃掉精确规则。匹配用 MatchString，因此每条都要写 ^ 或足够的锚点。

// familyRule 是一条家族规则。
type familyRule struct {
	// name 是规则标识，会出现在 Reasoning.Hit 与排障输出里。
	name string
	// re 匹配模型 ID（已小写化）。
	re *regexp.Regexp
	// mode / levels 是结论；levels 为空表示该形态不需要档位列表。
	mode   string
	levels []string
	// why 记录出处，供 review 与排障查看。
	why string
}

// imageOutputRules 是「模型能直接出图」的家族规则。
//
// 出处：models.dev v2 快照的 modalities.output 声明（2026-12-04 拉取）
// 与 OpenRouter 图片生成文档（输出模态含 image 的模型才接受 modalities 参数）。
// 只登记能同时走 chat completions 的型号；纯图片端点（如 DALL·E）不在此列，
// 它们由独立图片 API 处理。
var imageOutputRules = []*regexp.Regexp{
	regexp.MustCompile(`(^|/)gpt-image-`),
	regexp.MustCompile(`(^|/)imagen-`),
	regexp.MustCompile(`(^|/)gemini-[^/]*-image`),
	regexp.MustCompile(`(^|/)flux([._-]|$)`),
	regexp.MustCompile(`(^|/)seedream`),
	regexp.MustCompile(`(^|/)(qwen|glm|mai|kling)[^/]*image`),
	regexp.MustCompile(`(^|/)cogview`),
	regexp.MustCompile(`(^|/)recraft`),
	regexp.MustCompile(`(^|/)lucid-(realism|origin)`),
}

// imageGenerationRules 是「纯图片生成模型」的家族规则：它们没有对话接口，
// 只能通过独立端点 `POST {baseURL}/images/generations` 使用。
//
// 出处：OpenAI Images API 文档（gpt-image-1 / DALL·E 3 / DALL·E 2 仅提供
// `/images/generations` 与 `/images/edits`，不提供 chat completions）。
// 只登记确有独立图片端点的 OpenAI 家族；flux / cogview 等在不同中转上可能是
// chat 出图，是否走独立端点由用户在模型编辑里手动勾选，不在此硬判。
var imageGenerationRules = []*regexp.Regexp{
	regexp.MustCompile(`(^|/)gpt-image-`),
	regexp.MustCompile(`(^|/)chatgpt-image-`),
	regexp.MustCompile(`(^|/)dall-e-`),
}

// ruleImageGeneration 判断模型 ID 是否命中纯图片生成家族规则。
func ruleImageGeneration(modelID string) bool {
	id := strings.ToLower(strings.TrimSpace(modelID))
	if id == "" {
		return false
	}
	for _, re := range imageGenerationRules {
		if re.MatchString(id) {
			return true
		}
	}
	return false
}

// ruleImageOutput 判断模型 ID 是否命中出图家族规则。
func ruleImageOutput(modelID string) bool {
	id := strings.ToLower(strings.TrimSpace(modelID))
	if id == "" {
		return false
	}
	for _, re := range imageOutputRules {
		if re.MatchString(id) {
			return true
		}
	}
	return false
}

// familyRules 家族规则表，顺序即优先级。
var familyRules = []familyRule{
	// ---- GLM / 智谱 ----
	{
		name: "glm-5.3", re: regexp.MustCompile(`^glm-5[.-]3`),
		mode: ModeLevels, levels: []string{"low", "high", "max"},
		why: "ZCode modelRules .*glm-5\\.3.* → [low,high,max]；models.dev zai/glm-5.3 同结论",
	},
	{
		name: "glm-5.2", re: regexp.MustCompile(`^glm-5[.-]2`),
		mode: ModeLevels, levels: []string{"none", "high", "max"},
		why: "ZCode modelRules .*GLM-5\\.2.* → [disabled,high,max]；models.dev zai/glm-5.2 为 toggle+effort[high,max]，" +
			"合起来是「可关 + 两档强度」，因此用 levels 而不是 toggle（toggle 会丢掉 high/max）",
	},
	{
		name: "glm-5", re: regexp.MustCompile(`^glm-5`),
		mode: ModeToggle, levels: []string{"none", LevelEnabled},
		why: "ZCode modelRules .*glm-5.* → [disabled,enabled]；models.dev zai/glm-5 为纯 toggle。" +
			"注意本条必须排在 glm-5.2 / glm-5.3 之后：RE2 不支持负向前瞻，精确度靠顺序保证",
	},
	{
		name: "glm-legacy", re: regexp.MustCompile(`^glm-4[.-][5-9]`),
		mode: ModeToggle, levels: []string{"none", LevelEnabled},
		why: "ZCode modelRules .*glm-4\\.(5|6|7).* → [disabled,enabled]",
	},

	// ---- DeepSeek ----
	{
		name: "deepseek-v4", re: regexp.MustCompile(`^deepseek-(v4|flash)`),
		mode: ModeLevels, levels: []string{"none", "low", "high", "max"},
		why: "ZCode modelRules .*deepseek-(v4|flash).* → [disabled,low,high,max]；models.dev 一致",
	},
	{
		name: "deepseek-reasoner", re: regexp.MustCompile(`^deepseek-(reasoner|r1)`),
		mode: ModeAlways, levels: []string{LevelEnabled},
		why: "推理专用型号，始终思考且不可关闭（历史 deepseek-reasoner 语义）",
	},

	// ---- Kimi / Moonshot ----
	{
		name: "kimi-k2.7-code", re: regexp.MustCompile(`kimi-k2[.-]7-code`),
		mode: ModeAlways, levels: []string{LevelEnabled},
		why: "ZCode modelRules .*kimi-k2\\.7-code.* → [enabled]；models.dev 为 uncontrolled",
	},
	{
		name: "kimi-k3", re: regexp.MustCompile(`^kimi-k3`),
		mode: ModeLevels, levels: []string{"low", "high", "max"},
		why: "ZCode modelRules .*kimi-k3.* → [low,high,max]；models.dev moonshotai/kimi-k3 一致",
	},
	{
		name: "kimi-k2", re: regexp.MustCompile(`^kimi-k2`),
		mode: ModeToggle, levels: []string{"none", LevelEnabled},
		why: "ZCode modelRules .*kimi-k2\\.[5-6].* → [disabled,enabled]",
	},

	// ---- Qwen / 阿里 ----
	{
		name: "qwen3.8-max-flash", re: regexp.MustCompile(`^qwen3[.-]8-(max|flash)`),
		mode: ModeLevels, levels: []string{"low", "medium", "xhigh"},
		why: "ZCode modelRules .*qwen3\\.8-(max|flash).* → [low,medium,xhigh]",
	},
	{
		name: "qwen", re: regexp.MustCompile(`^qwen`),
		mode: ModeToggle, levels: []string{"none", LevelEnabled},
		why: "ZCode modelRules .*qwen.* → [disabled,enabled]；models.dev alibaba 族为 toggle",
	},

	// ---- Claude / Anthropic ----
	{
		name: "claude-5", re: regexp.MustCompile(`^claude-(opus|sonnet|haiku|fable|mythos)-5`),
		mode: ModeLevels, levels: []string{"low", "medium", "high", "xhigh", "max"},
		why: "ZCode modelRules .*claude-(fable|opus|sonnet)-5.* → [low,medium,high,xhigh,max]；自适应型号",
	},
	{
		name: "claude-legacy", re: regexp.MustCompile(`^claude`),
		mode: ModeBudget, levels: []string{"low", "medium", "high"},
		why: "models.dev anthropic 旧型号均为 toggle+budget；请求层按 budget_tokens 换算",
	},

	// ---- OpenAI ----
	{
		name: "gpt-5.6+", re: regexp.MustCompile(`^(gpt-5[.-]6|gpt-6)`),
		mode: ModeLevels, levels: []string{"none", "low", "medium", "high", "xhigh", "max"},
		why: "ZCode modelRules .*gpt-5\\.6.* → [none,low,medium,high,xhigh,max]；models.dev 一致",
	},
	{
		name: "gpt-5.4", re: regexp.MustCompile(`^gpt-5[.-]4`),
		mode: ModeLevels, levels: []string{"none", "low", "medium", "high", "xhigh"},
		why: "ZCode modelRules .*gpt-5\\.4.* → [none,low,medium,high,xhigh]",
	},
	{
		name: "gpt-5.3-codex", re: regexp.MustCompile(`^gpt-5[.-]3-codex`),
		mode: ModeLevels, levels: []string{"low", "medium", "high", "xhigh"},
		why: "ZCode modelRules .*gpt-5\\.3-codex.* → [low,medium,high,xhigh]",
	},
	{
		name: "gpt-5", re: regexp.MustCompile(`^gpt-5`),
		mode: ModeLevels, levels: []string{"minimal", "low", "medium", "high"},
		why: "models.dev openai/gpt-5 系列（nano/mini）为 minimal..high",
	},

	{
		name: "gpt-oss", re: regexp.MustCompile(`^gpt-oss`),
		mode: ModeLevels, levels: []string{"low", "medium", "high"},
		why: "models.dev 上 30 余家供应商给 gpt-oss-120b 的一致结论是 effort[low,medium,high]。" +
			"全局归一化索引因少数供应商标 null/uncontrolled 而放弃，这里用规则补上",
	},

	// ---- Grok ----
	{
		name: "grok-4.6", re: regexp.MustCompile(`^grok-4[.-]6`),
		mode: ModeLevels, levels: []string{"low", "medium", "high", "xhigh"},
		why: "ZCode modelRules .*grok-4\\.6.* → [low,medium,high,xhigh]",
	},

	// ---- MiMo / 小米 ----
	{
		name: "mimo-v2", re: regexp.MustCompile(`^mimo`),
		mode: ModeToggle, levels: []string{"none", LevelEnabled},
		why: "ZCode modelRules .*mimo-v2.* → [disabled,enabled]；models.dev xiaomi 为纯 toggle",
	},

	// ---- MiniMax ----
	{
		name: "minimax", re: regexp.MustCompile(`^(minimax|abab)`),
		mode: ModeLevels, levels: []string{"low", "medium", "high"},
		why: "CoFellow 既有内置预设（MiniMax-M2 声明 low/medium/high）",
	},
}

// RuleLookup 按家族规则推断思考能力。查不到返回零值（Mode 为空）。
//
// 输入先小写化并去掉常见的路由前缀，让 "auto/glm-5.3-flash" 也能命中原生规则：
// 用户从 magpie 拉到的模型 ID 带路由前缀，但型号本身是同一个。
func RuleLookup(modelID string) Reasoning {
	key := strings.ToLower(strings.TrimSpace(modelID))
	if key == "" {
		return Reasoning{}
	}
	// 剥前缀后仍保留主体：auto/glm-5.3-flash → glm-5.3-flash。
	key = stripRoutePrefix(key)
	for _, rule := range familyRules {
		if !rule.re.MatchString(key) {
			continue
		}
		return Reasoning{
			Mode:   rule.mode,
			Levels: append([]string(nil), rule.levels...),
			Source: SourceRule,
			Hit:    rule.name + "@" + rule.why,
		}
	}
	return Reasoning{}
}

// stripRoutePrefix 去掉路由/渠道前缀，与 normalizeModelID 的第一步保持一致。
//
// 取「最后一段路径」而不是维护前缀白名单：中转的路由前缀千变万化
// （auto/、new-api/、codearts/、accounts/xxx/models/…），白名单永远漏。
// 模型 ID 的真实型号总在最后一段，这条规则对所有已知形态都成立。
//
// 不直接复用 normalizeModelID：后者还会剥日期后缀与归一化分隔符，
// 那会让 glm-5.3 变成 glm-5-3，反而匹配不上带点号的家族规则。
func stripRoutePrefix(key string) string {
	key = strings.TrimPrefix(key, "~")
	if i := strings.LastIndex(key, "/"); i >= 0 {
		key = key[i+1:]
	}
	return strings.TrimSpace(key)
}

// RuleNames 返回全部规则名，供文档与测试核对规则表完整性。
func RuleNames() []string {
	out := make([]string, 0, len(familyRules))
	for _, rule := range familyRules {
		out = append(out, rule.name)
	}
	return out
}
