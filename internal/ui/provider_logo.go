package ui

import (
	"fmt"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	ailogo "github.com/yldm-tech/ai-logo/mygo"

	"zcode-go/internal/config"
)

// ailogo 图标懒解析缓存：只有真正用到的品牌才会解开归档。
var (
	logoMu    sync.Mutex
	logoCache = map[string]*ui.SVG{}
	logoMiss  = map[string]bool{}
)

// providerLogo 返回供应商品牌图标。
// 优先取 ailogo 的彩色版，其次单色版；两者都没有时回落到通用方块图标。
func providerLogo(id string) *ui.SVG {
	key := strings.TrimSpace(strings.ToLower(id))
	if key == "" {
		return lucide.Box()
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
		return "未填写接口地址"
	case p.Ready():
		return p.BaseURL
	default:
		return "缺少 API 密钥：" + p.BaseURL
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

// modelMetaText 模型行的元数据摘要：上下文 · 输出 · 思考档位。
func modelMetaText(m config.ModelSpec) string {
	parts := []string{"上下文 " + formatTokenCount(m.ContextWindow)}
	if m.MaxOutputTokens > 0 {
		parts = append(parts, "输出 "+formatTokenCount(m.MaxOutputTokens))
	}
	if len(m.ReasoningLevels) > 0 {
		parts = append(parts, "思考档位")
	}
	if !m.SupportsTools {
		parts = append(parts, "无工具")
	}
	return strings.Join(parts, " · ")
}

// presetModelText 预设卡片的副标题：列出前两个模型 ID。
func presetModelText(preset config.ProviderPreset) string {
	if len(preset.Models) == 0 {
		return "自定义接口地址与模型"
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
