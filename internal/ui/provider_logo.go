package ui

import (
	"fmt"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	ailogo "github.com/yldm-tech/ai-logo/mygo"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/locales"
)

// ailogo 图标懒解析缓存：只有真正用到的品牌才会解开归档。
var (
	logoMu    sync.Mutex
	logoCache = map[string]*ui.SVG{}
	logoMiss  = map[string]bool{}
)

// providerLogo 返回供应商品牌图标。
// 自定义供应商返回专属算力芯片图标；已知品牌优先取 ailogo 的彩色版，其次单色版；
// 两者都没有时回落到通用方块图标。
func providerLogo(id string) *ui.SVG {
	key := strings.TrimSpace(strings.ToLower(id))
	if key == "" || key == "custom" || strings.HasPrefix(key, "custom-") || key == "server" {
		return lucide.Cpu()
	}

	logoMu.Lock()
	defer logoMu.Unlock()

	if svg, ok := logoCache[key]; ok {
		return svg
	}
	if logoMiss[key] {
		return lucide.Box()
	}

	// 部分品牌只有单色版本，逐个回退
	for _, variant := range []ailogo.Variant{ailogo.Color, ailogo.Mono} {
		if svg, err := ailogo.Parse(key, variant); err == nil && svg != nil {
			logoCache[key] = svg
			return svg
		}
	}

	logoMiss[key] = true
	return lucide.Box()
}

// providerConfigLogo 安全返回供应商实例的图标。
// 针对自定义供应商（ID 以 custom- 开头，或非内置条目），强制拦截并展示专属芯片图标，
// 杜绝误用或历史残留智谱等官方 logo。
func providerConfigLogo(p *config.ProviderConfig) *ui.SVG {
	if p == nil || strings.HasPrefix(p.ID, "custom-") || !p.Builtin || p.Logo == "custom" {
		return lucide.Cpu()
	}
	return providerLogo(p.Logo)
}

// protocolLabel 接口协议的展示名。
func protocolLabel(protocol string) string {
	if strings.EqualFold(strings.TrimSpace(protocol), "anthropic") {
		return "Claude"
	}
	return "API"
}

// providerStateText 供应商一行说明文案。
func providerStateText(p *config.ProviderConfig) string {
	switch {
	case p == nil:
		return ""
	case strings.TrimSpace(p.BaseURL) == "":
		return locales.ProviderLogoNoBaseURL()
	case p.Ready():
		return p.BaseURL
	default:
		return locales.ProviderLogoMissingAPIKey() + p.BaseURL
	}
}

// formatTokenCount 把 token 数格式化为 8K / 128K / 1M 这种紧凑写法。
func formatTokenCount(n int) string {
	switch {
	case n <= 0:
		return "—"
	case n >= 1000000:
		return fmt.Sprintf("%.0fM", float64(n)/1000000)
	case n >= 1000:
		return fmt.Sprintf("%dK", n/1000)
	default:
		return fmt.Sprintf("%d", n)
	}
}

// modelMetaText 模型行的元数据摘要：上下文 · 输出 · 思考能力。
func modelMetaText(m config.ModelSpec) string {
	parts := []string{locales.ProviderLogoContext() + formatTokenCount(m.ContextWindow)}
	if m.MaxOutputTokens > 0 {
		parts = append(parts, locales.ProviderLogoOutput()+formatTokenCount(m.MaxOutputTokens))
	}
	// 按能力形态给出不同措辞：toggle 不是「有档位」，说成档位会让用户
	// 去找一个并不存在的强度滑杆。
	switch config.EffectiveReasoningMode(m) {
	case config.ModelReasoningModeToggle:
		parts = append(parts, locales.ProviderLogoReasoningToggle())
	case config.ModelReasoningModeAlways:
		parts = append(parts, locales.ProviderLogoReasoningAlways())
	case config.ModelReasoningModeBudget, config.ModelReasoningModeLevels:
		parts = append(parts, locales.ProviderLogoReasoningLevels())
	}
	if !m.SupportsTools {
		parts = append(parts, locales.ProviderLogoNoTools())
	}
	return strings.Join(parts, " · ")
}

// reasoningSourceLabel 返回结论来源的短标签，用于设置页徽标与 tooltip。
//
// 空白表示「没有信息来源」（手填或历史配置），此时不展示徽标——
// 显示一个「手动」标签等于把「我没数据」当成一种来源。
func reasoningSourceLabel(source string) string {
	switch source {
	case config.ReasoningSourceProvider:
		return locales.ProviderLogoSourceProvider()
	case config.ReasoningSourceCatalog:
		return "models.dev"
	case config.ReasoningSourceRule:
		return locales.ProviderLogoSourceRule()
	}
	return ""
}

// presetModelText 预设卡片的副标题：列出前两个模型 ID。
func presetModelText(preset config.ProviderPreset) string {
	if len(preset.Models) == 0 {
		return locales.ProviderLogoCustomEndpoint()
	}
	names := make([]string, 0, 2)
	for i, m := range preset.Models {
		if i >= 2 {
			break
		}
		names = append(names, m.DisplayName())
	}
	if len(preset.Models) > 2 {
		names = append(names, fmt.Sprintf("+%d", len(preset.Models)-2))
	}
	return strings.Join(names, " · ")
}

// fillMissingModelMeta 把远端的元数据补进已存在的本地模型，返回是否发生了补全。
//
// 只在本地字段为空/未开启时写入：用户手工填过的上下文、输出上限、视觉与工具开关
// 都视为权威，重新「获取模型列表」不应该把它们冲掉。
//
// 思考能力走两条路：
//   - 远端声明了档位 → 合并（远端是权威，历史版本曾把 max 折叠成 high）；
//   - 远端没声明 → 尝试目录/规则补全（中转普遍不返回档位，这是主要来源）。
func fillMissingModelMeta(providerID string, local *config.ModelSpec, remote config.ModelSpec) bool {
	changed := false
	// 用途以远端声明为准：本地空值时补上，避免「远端明确是 embedding、本地仍出现在聊天菜单」。
	if local.Kind == "" && remote.Kind != "" {
		local.Kind = remote.Kind
		changed = true
	}
	if local.Name == "" && remote.Name != "" {
		local.Name = remote.Name
		changed = true
	}
	if local.ContextWindow <= 0 && remote.ContextWindow > 0 {
		local.ContextWindow = remote.ContextWindow
		changed = true
	}
	if local.MaxOutputTokens <= 0 && remote.MaxOutputTokens > 0 {
		local.MaxOutputTokens = remote.MaxOutputTokens
		changed = true
	}
	if !local.SupportsVision && remote.SupportsVision {
		local.SupportsVision = true
		changed = true
	}
	if !local.SupportsTools && remote.SupportsTools {
		local.SupportsTools = true
		changed = true
	}
	// 档位以远端目录为准：历史版本把 max/xhigh 折叠成 high、丢掉 none，
	// 本地已有值不代表它是最新的。只在远端确实声明了档位时才覆盖，
	// 远端没给档位时保留本地手工配置。
	if len(remote.ReasoningLevels) > 0 {
		merged := config.MergeReasoningLevels(local.ReasoningLevels, remote.ReasoningLevels)
		if !sameReasoningLevels(local.ReasoningLevels, merged) {
			local.ReasoningLevels = merged
			changed = true
		}
		// 远端声明了档位，形态随之确定：两档开关值 → toggle，否则 → levels。
		mode := config.EffectiveReasoningMode(config.ModelSpec{ReasoningLevels: merged})
		if local.ReasoningMode != mode {
			local.ReasoningMode = mode
			changed = true
		}
		if local.ReasoningSource != config.ReasoningSourceProvider {
			local.ReasoningSource = config.ReasoningSourceProvider
			changed = true
		}
	} else {
		// 远端没声明档位（中转的常态）：尝试目录/规则补全。
		// EnrichModelReasoning 内部会自己判断「本地是否已有档位」，
		// 因此手填值不会被覆盖。
		if config.EnrichModelReasoning(providerID, local) {
			changed = true
		}
	}
	return changed
}

func sameReasoningLevels(a, b []string) bool {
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

// missingModelMetaCount 统计仍缺上下文或输出上限的模型数（供应商没提供这些字段）。
// 用于在获取结果里说明「还需要手工补什么」，而不是让用户以为导入后就完事了。
func missingModelMetaCount(models []config.ModelSpec) int {
	n := 0
	for _, m := range models {
		if m.ContextWindow <= 0 || m.MaxOutputTokens <= 0 {
			n++
		}
	}
	return n
}
