package ui

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/locales"
)

// LobeHub 的在线搜索文档列出了各家来源的环境变量与 Key 获取方式；
// 设置页只做跳转，不在本机复制会过期的第三方申请说明。
// DeepSeek 是官方自带来源、不在该文档里，单独指向 DeepSeek 官方 Search 指南。
const lobeHubSearchDocsURL = "https://lobehub.com/zh/docs/self-hosting/advanced/online-search"
const deepSeekSearchDocsURL = "https://api-docs.deepseek.com/guides/search/"
const deepSeekFetchDocsURL = "https://api-docs.deepseek.com/zh-cn/api/fetch/"

// renderWebSearchPluginPointer 在 MCP 页保留联网搜索入口。
//
// 配置本体已收进内置插件「CoFellow 联网搜索」：技能页能看到 web-search 技能，
// 插件页能打开来源/引擎选择；MCP 页只负责把用户送过去，避免同一份配置三处编辑。
func (app *ChatApp) renderWebSearchPluginPointer(c *ui.Context, tk *theme.Tokens) {
	settingsCardGroup(c, tk, locales.SettingsWebSearchPluginTitle(),
		locales.SettingsWebSearchPluginDescription(), func() {
			ui.Row(c).FillWidth().Padding(12, 16).AlignItems(ui.Center).Gap(12).Children(func() {
				ui.Row(c).Shrink(0).Size(32, 32).Radius(tk.BorderRadiusSM).
					Background(tk.FillTertiary).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					display.Icon(c, lucide.Search(), display.IconProps{Size: 15}).TextColor(tk.Primary)
				})
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					display.Text(c, locales.SettingsWebSearchPluginRowTitle(), display.TextProps{FontSize: FontBody, Strong: true})
					display.Text(c, locales.SettingsWebSearchPluginRowDescription(),
						display.TextProps{FontSize: FontCaption, Type: display.TextSecondary, Rows: 1})
				})
				if action.Button(c, locales.SettingsWebSearchOpenConfig(), action.ButtonProps{
					Variant: action.Primary, Size: theme.Middle,
				}).Clicked() {
					app.SettingsDraft.WebSearchUI.SearchModalOpen = true
				}
			})
		})
}

// webSearchProviderUI 是直连搜索来源在设置页的展示元数据。
// 真正的请求参数与回退逻辑在 internal/tools/builtin。
type webSearchProviderUI struct {
	Name             string
	Desc             string
	Badge            string
	KeyHint          string
	EndpointHint     string
	Icon             func() *ui.SVG
	ShowKey          bool
	ShowEndpoint     bool
	ShowEngine       bool
	EndpointRequired bool
	// DocsURL 是该来源专用的 Key/接口说明地址；空表示用 LobeHub 在线搜索文档。
	DocsURL string
}

// 用函数而不是包级 var：文案必须跟随界面语言变化，包级 var 会在 init 时
// 把当时的语言固化下来。
func webSearchProviderUIMap() map[string]webSearchProviderUI {
	return map[string]webSearchProviderUI{
		config.WebSearchProviderDeepSeek: {
			Name:         locales.SettingsWebSearchProviderDeepSeekName(),
			Desc:         locales.SettingsWebSearchProviderDeepSeekDesc(),
			Badge:        locales.SettingsWebSearchBadgeOfficial(),
			KeyHint:      locales.SettingsWebSearchKeyHint("DEEPSEEK_API_KEY"),
			EndpointHint: locales.SettingsWebSearchEndpointHint("https://api.deepseek.com/v1/tools/search"),
			Icon:         lucide.Sparkles,
			ShowKey:      true,
			ShowEndpoint: true,
			DocsURL:      deepSeekSearchDocsURL,
		},
		config.WebSearchProviderTavily: {
			Name:         "Tavily",
			Desc:         locales.SettingsWebSearchProviderTavilyDesc(),
			Badge:        locales.SettingsWebSearchBadgeAISummary(),
			KeyHint:      locales.SettingsWebSearchKeyHint("TAVILY_API_KEY"),
			EndpointHint: locales.SettingsWebSearchEndpointHint("https://api.tavily.com/search"),
			Icon:         lucide.Zap,
			ShowKey:      true,
			ShowEndpoint: true,
		},
		config.WebSearchProviderBrave: {
			Name:         "Brave Search",
			Desc:         locales.SettingsWebSearchProviderBraveDesc(),
			Badge:        locales.SettingsWebSearchBadgeIndependentIndex(),
			KeyHint:      locales.SettingsWebSearchKeyHint("BRAVE_API_KEY"),
			EndpointHint: locales.SettingsWebSearchEndpointHint("https://api.search.brave.com/res/v1/web/search"),
			Icon:         lucide.Search,
			ShowKey:      true,
			ShowEndpoint: true,
		},
		config.WebSearchProviderExa: {
			Name:         "Exa",
			Desc:         locales.SettingsWebSearchProviderExaDesc(),
			Badge:        locales.SettingsWebSearchBadgeSemantic(),
			KeyHint:      locales.SettingsWebSearchKeyHint("EXA_API_KEY"),
			EndpointHint: locales.SettingsWebSearchEndpointHint("https://api.exa.ai/search"),
			Icon:         lucide.Sparkles,
			ShowKey:      true,
			ShowEndpoint: true,
		},
		config.WebSearchProviderBocha: {
			Name:         "Bocha 博查",
			Desc:         locales.SettingsWebSearchProviderBochaDesc(),
			Badge:        locales.SettingsWebSearchBadgeDomestic(),
			KeyHint:      locales.SettingsWebSearchKeyHint("BOCHA_API_KEY"),
			EndpointHint: locales.SettingsWebSearchEndpointHint("https://api.bochaai.com/v1/web-search"),
			Icon:         lucide.Globe,
			ShowKey:      true,
			ShowEndpoint: true,
		},
		config.WebSearchProviderGoogle: {
			Name:         "Google PSE",
			Desc:         locales.SettingsWebSearchProviderGoogleDesc(),
			Badge:        locales.SettingsWebSearchBadgeEngineID(),
			KeyHint:      "GOOGLE_PSE_API_KEY",
			EndpointHint: locales.SettingsWebSearchEndpointHint("https://www.googleapis.com/customsearch/v1"),
			Icon:         lucide.Search,
			ShowKey:      true,
			ShowEndpoint: true,
			ShowEngine:   true,
		},
		config.WebSearchProviderSearXNG: {
			Name:             "SearXNG",
			Desc:             locales.SettingsWebSearchProviderSearXNGDesc(),
			Badge:            locales.SettingsWebSearchBadgeSelfHosted(),
			EndpointHint:     locales.SettingsWebSearchEndpointHintSearXNG(),
			Icon:             lucide.Globe,
			ShowEndpoint:     true,
			EndpointRequired: true,
		},
		config.WebSearchProviderSearch1API: {
			Name:         "Search1API",
			Desc:         locales.SettingsWebSearchProviderSearch1APIDesc(),
			Badge:        locales.SettingsWebSearchBadgeAggregator(),
			KeyHint:      locales.SettingsWebSearchKeyHint("SEARCH1API_API_KEY"),
			EndpointHint: locales.SettingsWebSearchEndpointHint("https://api.search1api.com/search"),
			Icon:         lucide.Search,
			ShowKey:      true,
			ShowEndpoint: true,
		},
		config.WebSearchProviderJina: {
			Name:         "Jina Search",
			Desc:         locales.SettingsWebSearchProviderJinaDesc(),
			Badge:        locales.SettingsWebSearchBadgeSemantic(),
			KeyHint:      locales.SettingsWebSearchKeyHint("JINA_READER_API_KEY"),
			EndpointHint: locales.SettingsWebSearchEndpointHint("https://s.jina.ai/"),
			Icon:         lucide.Sparkles,
			ShowKey:      true,
			ShowEndpoint: true,
		},
		config.WebSearchProviderFirecrawl: {
			Name:         "Firecrawl",
			Desc:         locales.SettingsWebSearchProviderFirecrawlDesc(),
			Badge:        locales.SettingsWebSearchBadgeSearchFetch(),
			KeyHint:      locales.SettingsWebSearchKeyHint("FIRECRAWL_API_KEY"),
			EndpointHint: locales.SettingsWebSearchEndpointHint("https://api.firecrawl.dev/v2/search"),
			Icon:         lucide.Zap,
			ShowKey:      true,
			ShowEndpoint: true,
		},
		config.WebSearchProviderKagi: {
			Name:         "Kagi",
			Desc:         locales.SettingsWebSearchProviderKagiDesc(),
			Badge:        locales.SettingsWebSearchBadgeSubscription(),
			KeyHint:      locales.SettingsWebSearchKeyHint("KAGI_API_KEY"),
			EndpointHint: locales.SettingsWebSearchEndpointHint("https://kagi.com/api/v0/search"),
			Icon:         lucide.Search,
			ShowKey:      true,
			ShowEndpoint: true,
		},
		config.WebSearchProviderAnspire: {
			Name:         "Anspire 安思派",
			Desc:         locales.SettingsWebSearchProviderAnspireDesc(),
			Badge:        locales.SettingsWebSearchBadgeDomestic(),
			KeyHint:      locales.SettingsWebSearchKeyHint("ANSPIRE_API_KEY"),
			EndpointHint: locales.SettingsWebSearchEndpointHint("https://plugin.anspire.cn/api/ntsearch/search"),
			Icon:         lucide.Globe,
			ShowKey:      true,
			ShowEndpoint: true,
		},
	}
}

// webFetchProviderUI 是 web_fetch 第三方抓取来源的展示元数据。
// 凭证仍唯一存放在 WebSearch 的同 ID 来源行里，这里不复刻 Key 输入框。
type webFetchProviderUI struct {
	Name    string
	Desc    string
	Badge   string
	Icon    func() *ui.SVG
	DocsURL string
}

func webFetchProviderUIMap() map[string]webFetchProviderUI {
	return map[string]webFetchProviderUI{
		config.WebFetchProviderDeepSeek: {
			Name:    locales.SettingsWebSearchFetchDeepSeekName(),
			Desc:    locales.SettingsWebSearchFetchDeepSeekDesc(),
			Badge:   locales.SettingsWebSearchBadgeOfficial(),
			Icon:    lucide.Sparkles,
			DocsURL: deepSeekFetchDocsURL,
		},
		config.WebFetchProviderTavily: {
			Name:  "Tavily Extract",
			Desc:  locales.SettingsWebSearchFetchTavilyDesc(),
			Badge: locales.SettingsWebSearchBadgeExtract(),
			Icon:  lucide.Zap,
		},
	}
}

func webFetchSourceOptions() []struct {
	ID    string
	Label string
} {
	return []struct {
		ID    string
		Label string
	}{
		{config.WebFetchSourceAuto, locales.SettingsWebSearchFetchSourceAuto()},
		{config.WebFetchSourceDirect, locales.SettingsWebSearchFetchSourceDirect()},
		{config.WebFetchSourceProvider, locales.SettingsWebSearchFetchSourceProvider()},
	}
}

func webFetchSourceDescriptions() map[string]string {
	return map[string]string{
		config.WebFetchSourceAuto:     locales.SettingsWebSearchFetchSourceAutoDesc(),
		config.WebFetchSourceDirect:   locales.SettingsWebSearchFetchSourceDirectDesc(),
		config.WebFetchSourceProvider: locales.SettingsWebSearchFetchSourceProviderDesc(),
	}
}

func webSearchSourceOptions() []struct {
	ID    string
	Label string
} {
	return []struct {
		ID    string
		Label string
	}{
		{config.WebSearchSourceAuto, locales.SettingsWebSearchSourceAuto()},
		{config.WebSearchSourceBuiltin, locales.SettingsWebSearchSourceBuiltin()},
		{config.WebSearchSourceProvider, locales.SettingsWebSearchSourceProvider()},
		{config.WebSearchSourceMCP, locales.SettingsWebSearchSourceMCP()},
	}
}

func webSearchSourceDescriptions() map[string]string {
	return map[string]string{
		config.WebSearchSourceAuto:     locales.SettingsWebSearchSourceAutoDesc(),
		config.WebSearchSourceBuiltin:  locales.SettingsWebSearchSourceBuiltinDesc(),
		config.WebSearchSourceProvider: locales.SettingsWebSearchSourceProviderDesc(),
		config.WebSearchSourceMCP:      locales.SettingsWebSearchSourceMCPDesc(),
	}
}

// renderWebSearchSourceSelector 渲染来源模式切换。
func (app *ChatApp) renderWebSearchSourceSelector(c *ui.Context, tk *theme.Tokens, cfg *config.WebSearchConfig) {
	current := cfg.Source
	if current == "" {
		current = config.WebSearchSourceAuto
	}

	ui.Column(c).FillWidth().Gap(6).Children(func() {
		display.Text(c, locales.SettingsWebSearchSourceMode(), display.TextProps{FontSize: FontSmall, Strong: true})
		sourceOptions := webSearchSourceOptions()
		sourceLabels := make([]string, len(sourceOptions))
		sourceSelected := 0
		for i, option := range sourceOptions {
			sourceLabels[i] = option.Label
			if option.ID == current {
				sourceSelected = i
			}
		}
		action.Segmented(c, &sourceSelected, sourceLabels,
			action.SegmentedProps{Size: theme.Small}).AlignSelf(ui.Start)
		if sourceSelected >= 0 && sourceSelected < len(sourceOptions) {
			if next := sourceOptions[sourceSelected].ID; next != current {
				cfg.Source = next
				app.SaveSettings()
			}
		}
		desc := webSearchSourceDescriptions()[current]
		if desc != "" {
			display.Text(c, desc, display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
		}
	})
}

// webSearchProviderStatus 返回来源状态文案与颜色。
func webSearchProviderStatus(provider config.WebSearchProviderConfig) (string, display.TagColor) {
	if !provider.Enabled {
		return locales.SettingsWebSearchStatusDisabled(), display.TagGray
	}
	if provider.IsConfigured() {
		return locales.SettingsWebSearchStatusReady(), display.TagGreen
	}
	return locales.SettingsWebSearchStatusPending(), display.TagGray
}

// renderWebSearchProviderList 渲染 MCP 服务器页的联网搜索来源列表。
//
// 列表顺序就是回退顺序：整行可拖动，落在目标行的上半区插到它之前、
// 下半区插到它之后；凭证展开编辑，仍然只有 SettingsDraft.WebSearch.Providers
// 这一份状态。
func (app *ChatApp) renderWebSearchProviderList(c *ui.Context, tk *theme.Tokens, d *SettingsDraft) {
	cfg := &d.WebSearch
	state := &d.WebSearchUI
	defaultProviderID := ""
	enabledCount := 0
	for _, provider := range cfg.Providers {
		if provider.Enabled {
			enabledCount++
			if defaultProviderID == "" && provider.IsConfigured() {
				defaultProviderID = provider.ID
			}
		}
	}

	settingsCardGroup(c, tk, locales.SettingsWebSearchProvidersTitle(),
		locales.SettingsWebSearchProvidersDescription(), func() {
			ui.Row(c).FillWidth().Padding(12, 16).AlignItems(ui.Center).Gap(12).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
						display.Icon(c, lucide.Globe(), display.IconProps{Size: 15}).TextColor(tk.Primary)
						display.Text(c, locales.SettingsWebSearchDirectProviders(), display.TextProps{FontSize: FontBody, Strong: true})
						display.Tag(c, locales.SettingsWebSearchEnabledCount(enabledCount, len(cfg.Providers)),
							display.TagProps{Size: theme.Small, Color: display.TagBlue})
						if !cfg.Enabled {
							display.Tag(c, locales.SettingsWebSearchMasterOff(), display.TagProps{Size: theme.Small, Color: display.TagGray})
						}
					})
					if chain := webSearchProviderSearchHint(*cfg); chain != "" {
						display.Text(c, locales.SettingsWebSearchFallbackChain(chain), display.TextProps{
							FontSize: FontCaption, Type: display.TextSecondary, Rows: 1,
						})
					} else {
						display.Text(c, locales.SettingsWebSearchNoProviders(), display.TextProps{
							FontSize: FontCaption, Type: display.TextSecondary, Rows: 1,
						})
					}
				})
				ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(10).Children(func() {
					app.renderWebSearchDocsButton(c, tk, "", "Open LobeHub Search Docs",
						locales.SettingsWebSearchViewKeyDocs())
					// 总开关是 WebSearch 的唯一持久化启停入口（config.WebSearch.Enabled）。
					// 它从「技能与工具」页迁到这里：技能页只列技能，工具级开关归
					// 它所属的配置页（与原版把工具行为放在行为/技能配置页一致）。
					enabled := cfg.Enabled
					sw := choice.Switch(c, &enabled, choice.SwitchProps{Size: theme.Middle}).
						Label(locales.SettingsWebSearchToggle())
					if sw.Changed() {
						cfg.Enabled = enabled
						app.SaveSettings()
					}
				})
			})

			providerMeta := webSearchProviderUIMap()
			dragID, dropID := "", ""
			dropAfter := false
			for i := range cfg.Providers {
				provider := &cfg.Providers[i]
				meta, ok := providerMeta[provider.ID]
				if !ok {
					continue
				}

				settingsCardDivider(c, tk)
				header := ui.Row(c).FillWidth().MinHeight(62).Padding(10, 16).
					AlignItems(ui.Center).Gap(10).
					Label(locales.SettingsWebSearchProviderLabel(meta.Name))
				header.Drag(provider.ID)
				if dragged, over := ui.DragOver[string](header); over && dragged != provider.ID {
					header.Background(tk.FillQuaternary)
				}
				if dragged, ok := ui.Drop[string](header); ok && dragged != provider.ID {
					_, y, over := header.PointerPosition()
					height := header.Bounds().H
					if height <= 0 {
						height = 62
					}
					dragID, dropID, dropAfter = dragged, provider.ID, over && y > height/2
				}

				expanded := state.ExpandedProviderID == provider.ID
				status, statusColor := webSearchProviderStatus(*provider)
				header.Children(func() {
					ui.Row(c).Shrink(0).Width(18).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
						display.Icon(c, lucide.GripVertical(), display.IconProps{Size: 15}).
							TextColor(tk.TextTertiary)
					})

					display.Text(c, fmt.Sprintf("%02d", i+1), display.TextProps{
						FontSize: FontCaption, Strong: true,
					}).TextColor(tk.TextTertiary)

					ui.Row(c).Shrink(0).Size(30, 30).Radius(tk.BorderRadiusSM).
						Background(tk.FillTertiary).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
						display.Icon(c, meta.Icon(), display.IconProps{Size: 15}).TextColor(tk.Primary)
					})

					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
							display.Text(c, meta.Name, display.TextProps{FontSize: FontBody, Strong: true})
							display.Tag(c, meta.Badge, display.TagProps{Size: theme.Small, Color: display.TagBlue})
							if provider.ID == defaultProviderID {
								display.Tag(c, locales.SettingsWebSearchDefaultBadge(), display.TagProps{Size: theme.Small, Color: display.TagGreen})
							}
						})
						display.Text(c, meta.Desc, display.TextProps{
							FontSize: FontCaption, Type: display.TextSecondary, Rows: 1,
						})
					})

					display.Tag(c, status, display.TagProps{Size: theme.Small, Color: statusColor})

					enabled := provider.Enabled
					sw := choice.Switch(c, &enabled, choice.SwitchProps{Size: theme.Small}).
						Label(locales.SettingsWebSearchEnableProvider(meta.Name))
					if sw.Changed() {
						provider.Enabled = enabled
						app.SaveSettings()
					}

					configureLabel := locales.SettingsWebSearchConfigure()
					chevron := lucide.ChevronDown
					if expanded {
						configureLabel = locales.SettingsWebSearchCollapse()
						chevron = lucide.ChevronUp
					}
					configBtn := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
						Variant: action.Filled, Size: theme.Small,
					}).Label("Configure Search Provider " + meta.Name)
					configBtn.Children(func() {
						display.Icon(c, lucide.Settings2(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextSecondary)
						display.Text(c, configureLabel, display.TextProps{FontSize: FontCaption})
						display.Icon(c, chevron(), display.IconProps{Size: 12}).TextColor(tk.TextTertiary)
					})
					if configBtn.Clicked() {
						if expanded {
							state.ExpandedProviderID = ""
						} else {
							state.ExpandedProviderID = provider.ID
						}
					}
				})

				if expanded {
					settingsCardDivider(c, tk)
					app.renderWebSearchProviderEditor(c, tk, provider, meta)
				}
			}

			if dragID != "" {
				if moved := moveWebSearchProvider(cfg.Providers, dragID, dropID, dropAfter); moved != nil {
					cfg.Providers = moved
					app.SaveSettings()
				}
			}
		})
}

// renderWebSearchProviderEditor 展开编辑一个来源的凭证与端点。
func (app *ChatApp) renderWebSearchProviderEditor(c *ui.Context, tk *theme.Tokens, provider *config.WebSearchProviderConfig, meta webSearchProviderUI) {
	ui.Column(c).FillWidth().Padding(12, 16).Gap(10).Background(tk.FillQuaternary).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Start).Justify(ui.SpaceBetween).Gap(12).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				display.Text(c, meta.Desc, display.TextProps{
					FontSize: FontSmall, Type: display.TextSecondary, Rows: 2,
				})
				display.Text(c, locales.SettingsWebSearchCredentialsHint(), display.TextProps{
					FontSize: FontCaption, Type: display.TextSecondary,
				})
			})
			app.renderWebSearchDocsButton(c, tk, meta.DocsURL, "Open Provider Docs "+meta.Name,
				locales.SettingsWebSearchKeyDocs())
		})

		ui.Row(c).FillWidth().AlignItems(ui.End).Gap(12).Wrap().Children(func() {
			if meta.ShowKey {
				ui.Column(c).Grow(1).Basis(260).MinWidth(220).Gap(4).Children(func() {
					display.Text(c, "API Key", display.TextProps{FontSize: FontCaption, Strong: true})
					prev := provider.APIKey
					field.Input(c, &provider.APIKey, field.InputProps{
						Placeholder: meta.KeyHint,
						Size:        formFieldSize,
					}).Password()
					if prev != provider.APIKey {
						app.SaveSettings()
					}
				})
			}

			if meta.ShowEngine {
				ui.Column(c).Width(220).Gap(4).Children(func() {
					display.Text(c, locales.SettingsWebSearchEngineID(), display.TextProps{FontSize: FontCaption, Strong: true})
					prev := provider.EngineID
					field.Input(c, &provider.EngineID, field.InputProps{
						Placeholder: "GOOGLE_PSE_ENGINE_ID",
						Size:        formFieldSize,
					})
					if prev != provider.EngineID {
						app.SaveSettings()
					}
				})
			}

			if meta.ShowEndpoint {
				label := locales.SettingsWebSearchEndpointOptional()
				if meta.EndpointRequired {
					label = locales.SettingsWebSearchEndpointRequired()
				}
				ui.Column(c).Grow(1).Basis(280).MinWidth(220).Gap(4).Children(func() {
					display.Text(c, label, display.TextProps{FontSize: FontCaption, Strong: true})
					prev := provider.Endpoint
					field.Input(c, &provider.Endpoint, field.InputProps{
						Placeholder: meta.EndpointHint,
						Size:        formFieldSize,
					})
					if prev != provider.Endpoint {
						app.SaveSettings()
					}
				})
			}
		})

		// Tavily 的深度是来源级参数，放在该来源的展开编辑区，与其他来源的
		// Key/Endpoint 保持同一层级；不再塞到「搜索行为」底部。
		if provider.ID == config.WebSearchProviderTavily {
			ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary)
			app.renderTavilyDepthOptions(c, tk, &app.SettingsDraft.WebSearch)
		}
	})
}

// webFetchProviderHasKey 复用 WebSearch 同 ID 来源的凭证判断。
// web_fetch 的第三方来源不单独存 Key，避免同一份密钥维护两遍。
func webFetchProviderHasKey(id string, searchCfg config.WebSearchConfig) bool {
	for _, provider := range searchCfg.Providers {
		if provider.ID == id {
			return provider.IsConfigured()
		}
	}
	return config.WebSearchProviderConfig{ID: id}.IsConfigured()
}

func webFetchProviderStatus(provider config.WebFetchProviderConfig, searchCfg config.WebSearchConfig) (string, display.TagColor) {
	if !provider.Enabled {
		return locales.SettingsWebSearchFetchStatusOff(), display.TagGray
	}
	if webFetchProviderHasKey(provider.ID, searchCfg) {
		return locales.SettingsWebSearchFetchStatusOn(), display.TagGreen
	}
	return locales.SettingsWebSearchStatusPending(), display.TagGray
}

// renderWebFetchSourceSelector 渲染 web_fetch 的来源模式切换。
func (app *ChatApp) renderWebFetchSourceSelector(c *ui.Context, tk *theme.Tokens, cfg *config.WebFetchConfig) {
	current := cfg.Source
	if current == "" {
		current = config.WebFetchSourceAuto
	}

	ui.Column(c).FillWidth().Gap(6).Children(func() {
		display.Text(c, locales.SettingsWebSearchFetchSourceMode(), display.TextProps{FontSize: FontSmall, Strong: true})
		fetchOptions := webFetchSourceOptions()
		labels := make([]string, len(fetchOptions))
		selected := 0
		for i, option := range fetchOptions {
			labels[i] = option.Label
			if option.ID == current {
				selected = i
			}
		}
		action.Segmented(c, &selected, labels, action.SegmentedProps{Size: theme.Small}).AlignSelf(ui.Start)
		if selected >= 0 && selected < len(fetchOptions) {
			if next := fetchOptions[selected].ID; next != current {
				cfg.Source = next
				app.SaveSettings()
			}
		}
		if desc := webFetchSourceDescriptions()[current]; desc != "" {
			display.Text(c, desc, display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
		}
	})
}

// renderWebFetchSettingsCard 渲染「网页抓取（web_fetch）」配置卡。
//
// 放在联网搜索来源之后、搜索行为之前：用户先看到“搜索来源”，再看到
// “网页抓取来源”，避免把 Tavily 的 Key 误认为只服务 WebSearch。
func (app *ChatApp) renderWebFetchSettingsCard(c *ui.Context, tk *theme.Tokens, d *SettingsDraft) {
	cfg := &d.WebFetch
	cfg.Normalize()

	enabledCount := 0
	keyedCount := 0
	for _, provider := range cfg.Providers {
		if !provider.Enabled {
			continue
		}
		enabledCount++
		if webFetchProviderHasKey(provider.ID, d.WebSearch) {
			keyedCount++
		}
	}

	settingsCardGroup(c, tk, locales.SettingsWebSearchFetchTitle(),
		locales.SettingsWebSearchFetchDescription(),
		func() {
			ui.Column(c).FillWidth().Padding(12, 16).Gap(6).Children(func() {
				app.renderWebFetchSourceSelector(c, tk, cfg)
			})

			fetchMeta := webFetchProviderUIMap()
			dragID, dropID := "", ""
			dropAfter := false
			for i := range cfg.Providers {
				provider := &cfg.Providers[i]
				meta, ok := fetchMeta[provider.ID]
				if !ok {
					continue
				}
				settingsCardDivider(c, tk)
				ui.Column(c).FillWidth().Padding(12, 16).Gap(6).Children(func() {
					header := ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).
						Label(locales.SettingsWebSearchFetchProviderLabel(meta.Name))
					header.Drag(provider.ID)
					if dragged, over := ui.DragOver[string](header); over && dragged != provider.ID {
						header.Background(tk.FillQuaternary)
					}
					if dragged, ok := ui.Drop[string](header); ok && dragged != provider.ID {
						_, y, over := header.PointerPosition()
						height := header.Bounds().H
						if height <= 0 {
							height = 58
						}
						dragID, dropID, dropAfter = dragged, provider.ID, over && y > height/2
					}
					header.Children(func() {
						ui.Row(c).Shrink(0).Width(18).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
							display.Icon(c, lucide.GripVertical(), display.IconProps{Size: 15}).
								TextColor(tk.TextTertiary)
						})
						display.Text(c, fmt.Sprintf("%02d", i+1), display.TextProps{
							FontSize: FontCaption, Strong: true,
						}).TextColor(tk.TextTertiary)
						ui.Row(c).Shrink(0).Size(30, 30).Radius(tk.BorderRadiusSM).
							Background(tk.FillTertiary).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
							display.Icon(c, meta.Icon(), display.IconProps{Size: 15}).TextColor(tk.Primary)
						})
						ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
							ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
								display.Text(c, meta.Name, display.TextProps{FontSize: FontBody, Strong: true})
								display.Tag(c, meta.Badge, display.TagProps{Size: theme.Small, Color: display.TagBlue})
							})
							display.Text(c, meta.Desc, display.TextProps{
								FontSize: FontCaption, Type: display.TextSecondary, Rows: 2,
							})
						})

						status, statusColor := webFetchProviderStatus(*provider, d.WebSearch)
						display.Tag(c, status, display.TagProps{Size: theme.Small, Color: statusColor})

						enabled := provider.Enabled
						sw := choice.Switch(c, &enabled, choice.SwitchProps{Size: theme.Small}).
							Label(locales.SettingsWebSearchEnableFetchProvider(meta.Name))
						if sw.Changed() {
							provider.Enabled = enabled
							app.SaveSettings()
						}

						if meta.DocsURL != "" {
							app.renderWebSearchDocsButton(c, tk, meta.DocsURL,
								"Open WebFetch Provider Docs "+meta.Name,
								locales.SettingsWebSearchFetchDocs())
						}
					})

					if provider.Enabled && !webFetchProviderHasKey(provider.ID, d.WebSearch) {
						searchName := webSearchProviderUIMap()[provider.ID].Name
						if strings.TrimSpace(searchName) == "" {
							searchName = provider.ID
						}
						display.Text(c, locales.SettingsWebSearchFetchPendingKey(searchName), display.TextProps{
							FontSize: FontCaption, Type: display.TextSecondary,
						})
					}
				})
			}
			if dragID != "" {
				if moved := moveWebFetchProvider(cfg.Providers, dragID, dropID, dropAfter); moved != nil {
					cfg.Providers = moved
					app.SaveSettings()
				}
			}

			settingsCardDivider(c, tk)
			ui.Column(c).FillWidth().Padding(12, 16).Gap(3).Children(func() {
				display.Text(c, locales.SettingsWebSearchFetchSummary(enabledCount, keyedCount),
					display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
				display.Text(c, locales.SettingsWebSearchFetchNote(),
					display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
			})
		})
}

// renderWebSearchBehaviorCard 渲染 MCP 页的搜索行为参数。
func (app *ChatApp) renderWebSearchBehaviorCard(c *ui.Context, tk *theme.Tokens, d *SettingsDraft) {
	cfg := &d.WebSearch
	state := &d.WebSearchUI

	settingsCardGroup(c, tk, locales.SettingsWebSearchBehaviorTitle(),
		locales.SettingsWebSearchBehaviorDescription(), func() {
			ui.Column(c).FillWidth().Padding(14, 16).Gap(8).Children(func() {
				app.renderWebSearchSourceSelector(c, tk, cfg)
			})

			settingsCardDivider(c, tk)
			settingsCardRow(c, locales.SettingsWebSearchMaxResults(),
				locales.SettingsWebSearchMaxResultsHint(), func() {
					prev := state.MaxResultsStr
					field.Input(c, &state.MaxResultsStr, field.InputProps{
						Placeholder: "5",
						Size:        formFieldSize,
					}).Width(120)
					if prev != state.MaxResultsStr {
						if n, err := strconv.Atoi(strings.TrimSpace(state.MaxResultsStr)); err == nil && n > 0 {
							cfg.MaxResults = n
							app.SaveSettings()
						}
					}
				})

			settingsCardDivider(c, tk)
			ui.Column(c).FillWidth().Padding(14, 16).Gap(8).Children(func() {
				app.renderWebSearchTimeRange(c, tk, cfg)
			})

			settingsCardDivider(c, tk)
			ui.Column(c).FillWidth().Padding(14, 16).Gap(8).Children(func() {
				app.renderWebSearchMCPFallback(c, tk, d)
			})

			settingsCardDivider(c, tk)
			ui.Column(c).FillWidth().Padding(14, 16).Gap(8).Children(func() {
				app.renderWebSearchDomainFilters(c, tk, d)
			})
		})
}

// renderWebSearchMCPFallback 渲染 MCP 搜索工具兜底选择。
func (app *ChatApp) renderWebSearchMCPFallback(c *ui.Context, tk *theme.Tokens, d *SettingsDraft) {
	cfg := &d.WebSearch

	ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
		display.Icon(c, lucide.Search(), display.IconProps{Size: 14}).TextColor(tk.Primary)
		display.Text(c, locales.SettingsWebSearchMCPFallbackTitle(), display.TextProps{FontSize: FontSmall, Strong: true})
	})
	display.Text(c, locales.SettingsWebSearchMCPFallbackDescription(),
		display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})

	keys := make([]string, 0, len(d.MCPServers))
	for key := range d.MCPServers {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	// 没有任何 MCP 服务时，自动嗅探没有可发现的对象，展示它只会让人误以为
	// 内置直连搜索也依赖 MCP。此时只显示说明与「添加 MCP 服务器」入口。
	if len(keys) == 0 {
		display.Text(c, locales.SettingsWebSearchMCPFallbackEmpty(), display.TextProps{
			FontSize: FontCaption, Type: display.TextSecondary,
		})
		jumpBtn := action.Button(c, locales.SettingsWebSearchAddMCPServer(), action.ButtonProps{
			Variant: action.Default, Size: theme.Small,
		}).AlignSelf(ui.Start).Label("Jump to MCP Servers")
		if jumpBtn.Clicked() {
			d.MCPManager.EditModalOpen = true
			d.MCPManager.IsNew = true
			d.MCPManager.EditingKey = ""
			d.MCPManager.Mode = 0
			d.MCPManager.DraftName = ""
			d.MCPManager.DraftType = "stdio"
			d.MCPManager.DraftURL = ""
			d.MCPManager.DraftCommand = ""
			d.MCPManager.DraftArgs = ""
			d.MCPManager.DraftEnv = ""
			d.MCPManager.DraftHeaders = ""
			d.MCPManager.DraftTimeoutMS = 30000
			d.MCPManager.DraftTimeoutStr = "30000"
			d.MCPManager.DraftProtocolVersion = "auto"
			d.MCPManager.DraftScope = "user"
			d.MCPManager.DraftDisabled = false
			d.MCPManager.DraftJSON = ""
			d.MCPManager.FormError = ""
		}
		return
	}

	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
		isAuto := cfg.MCPToolName == "" || cfg.MCPToolName == "auto"
		autoVariant := action.Filled
		if isAuto {
			autoVariant = action.Primary
		}
		autoChip := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
			Variant: autoVariant, Size: theme.Small,
		}).Label("MCP Option: Auto")
		autoChip.Children(func() {
			color := tk.Text
			if isAuto {
				color = tk.PrimaryForeground
			}
			display.Icon(c, lucide.Sparkles(), display.IconProps{Size: 12}).TextColor(color)
			display.Text(c, locales.SettingsWebSearchAutoSniff(), display.TextProps{FontSize: FontSmall, Strong: isAuto}).TextColor(color)
		})
		if autoChip.Clicked() {
			cfg.MCPToolName = ""
			app.SaveSettings()
		}

		for _, key := range keys {
			srv := d.MCPServers[key]
			toolCandidate := "mcp__" + key
			isChosen := cfg.MCPToolName == toolCandidate || cfg.MCPToolName == key
			chipVariant := action.Filled
			if isChosen {
				chipVariant = action.Primary
			}
			chip := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
				Variant: chipVariant, Size: theme.Small,
			}).Label("Select MCP: " + key)
			chip.Children(func() {
				color := tk.Text
				if isChosen {
					color = tk.PrimaryForeground
				}
				display.Icon(c, lucide.Globe(), display.IconProps{Size: 12}).TextColor(color)
				display.Text(c, key, display.TextProps{FontSize: FontSmall, Strong: isChosen}).TextColor(color)
				if srv.Disabled {
					display.Tag(c, locales.SettingsWebSearchStatusDisabled(), display.TagProps{Size: theme.Small, Color: display.TagGray})
				}
			})
			if chip.Clicked() {
				if isChosen {
					cfg.MCPToolName = ""
				} else {
					cfg.MCPToolName = toolCandidate
				}
				app.SaveSettings()
			}
		}
	})
}

// renderWebSearchDomainFilters 渲染域名白/黑名单。
func (app *ChatApp) renderWebSearchDomainFilters(c *ui.Context, tk *theme.Tokens, d *SettingsDraft) {
	cfg := &d.WebSearch
	state := &d.WebSearchUI

	filterToggle := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
		Variant: action.Text, Size: theme.Small,
	}).AlignSelf(ui.Start).Label("Toggle Domain Filter")
	filterToggle.Children(func() {
		iconFn := lucide.ChevronRight
		if state.FilterExpanded {
			iconFn = lucide.ChevronDown
		}
		display.Icon(c, iconFn(), display.IconProps{Size: 12}).TextColor(tk.TextSecondary)
		display.Text(c, locales.SettingsWebSearchDomainFiltersTitle(), display.TextProps{
			FontSize: FontSmall, Type: display.TextSecondary,
		})
	})
	if filterToggle.Clicked() {
		state.FilterExpanded = !state.FilterExpanded
	}

	if !state.FilterExpanded {
		return
	}

	ui.Column(c).FillWidth().Gap(6).Margin(2, 0, 0, 0).Children(func() {
		ui.Row(c).FillWidth().Gap(16).Children(func() {
			ui.Column(c).Grow(1).Basis(0).Gap(6).Children(func() {
				display.Text(c, locales.SettingsWebSearchAllowedDomains(), display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})
				prev := state.AllowedDomainsStr
				field.Input(c, &state.AllowedDomainsStr, field.InputProps{
					Placeholder: locales.SettingsWebSearchAllowedDomainsPlaceholder(),
					Size:        formFieldSize,
				})
				if prev != state.AllowedDomainsStr {
					cfg.AllowedDomains = splitDomainList(state.AllowedDomainsStr)
					app.SaveSettings()
				}
			})

			ui.Column(c).Grow(1).Basis(0).Gap(6).Children(func() {
				display.Text(c, locales.SettingsWebSearchBlockedDomains(), display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})
				prev := state.BlockedDomainsStr
				field.Input(c, &state.BlockedDomainsStr, field.InputProps{
					Placeholder: locales.SettingsWebSearchBlockedDomainsPlaceholder(),
					Size:        formFieldSize,
				})
				if prev != state.BlockedDomainsStr {
					cfg.BlockedDomains = splitDomainList(state.BlockedDomainsStr)
					app.SaveSettings()
				}
			})
		})
		display.Text(c, locales.SettingsWebSearchDomainsHint(), display.TextProps{
			FontSize: FontCaption, Type: display.TextSecondary,
		})
	})
}

// renderTavilyDepthOptions 渲染 Tavily 来源展开区的搜索/提取深度。
// 只提供 basic / advanced；旧的空值配置按 basic 展示并回写。
func (app *ChatApp) renderTavilyDepthOptions(c *ui.Context, tk *theme.Tokens, cfg *config.WebSearchConfig) {
	if cfg.TavilySearchDepth == "" {
		cfg.TavilySearchDepth = config.WebSearchDepthBasic
	}
	if cfg.TavilyExtractDepth == "" {
		cfg.TavilyExtractDepth = config.WebSearchDepthBasic
	}
	ui.Column(c).FillWidth().Gap(8).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(12).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				display.Icon(c, lucide.Zap(), display.IconProps{Size: 14}).TextColor(tk.Primary)
				display.Text(c, locales.SettingsWebSearchTavilyDepth(), display.TextProps{FontSize: FontSmall, Strong: true})
			})
			display.Text(c, locales.SettingsWebSearchTavilyDepthHint(), display.TextProps{
				FontSize: FontCaption, Type: display.TextSecondary,
			})
		})
		display.Text(c, locales.SettingsWebSearchTavilyDepthNote(),
			display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
		app.renderSearchDepthChips(c, tk, locales.SettingsWebSearchSearchDepth(), "Tavily SearchDepth", cfg.TavilySearchDepth,
			func(value string) {
				cfg.TavilySearchDepth = value
				app.SaveSettings()
			})
		app.renderSearchDepthChips(c, tk, locales.SettingsWebSearchFetchDepth(), "Tavily ExtractDepth", cfg.TavilyExtractDepth,
			func(value string) {
				cfg.TavilyExtractDepth = value
				app.SaveSettings()
			})
	})
}

// renderSearchDepthChips 渲染一组 basic / advanced 选项。
func (app *ChatApp) renderSearchDepthChips(
	c *ui.Context,
	tk *theme.Tokens,
	label string,
	labelPrefix string,
	current string,
	onChange func(string),
) {
	options := []struct {
		value string
		title string
		desc  string
	}{
		{config.WebSearchDepthBasic, "basic", locales.SettingsWebSearchDepthBasicDesc()},
		{config.WebSearchDepthAdvanced, "advanced", locales.SettingsWebSearchDepthAdvancedDesc()},
	}
	display.Text(c, label, display.TextProps{FontSize: FontCaption, Strong: true})
	depthLabels := make([]string, len(options))
	depthSelected := 0
	for i, option := range options {
		depthLabels[i] = option.title
		if option.value == current {
			depthSelected = i
		}
	}
	action.Segmented(c, &depthSelected, depthLabels,
		action.SegmentedProps{Size: theme.Small}).AlignSelf(ui.Start).Label(labelPrefix)
	if depthSelected >= 0 && depthSelected < len(options) {
		if next := options[depthSelected].value; next != current {
			onChange(next)
		}
	}
	selected := locales.SettingsWebSearchDepthBasicSummary()
	for _, option := range options {
		if option.value == current {
			selected = locales.SettingsWebSearchDepthSummary(option.title, option.desc)
			break
		}
	}
	display.Text(c, selected, display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
}

// renderWebSearchDocsButton 打开各服务的 Key/接口说明文档。
// docsURL 为空时用 LobeHub 在线搜索文档，带 URL 的来源（DeepSeek）用官方指南。
// actionLabel 是给辅助技术/无头测试定位按钮用的动作名，同一页可能出现两个，
// 必须由调用方给不同取值。
func (app *ChatApp) renderWebSearchDocsButton(c *ui.Context, tk *theme.Tokens, docsURL, actionLabel, label string) {
	if docsURL == "" {
		docsURL = lobeHubSearchDocsURL
	}
	btn := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
		Variant: action.Filled, Size: theme.Small,
	}).Label(actionLabel)
	btn.Children(func() {
		display.Icon(c, lucide.ExternalLink(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextSecondary)
		display.Text(c, label, display.TextProps{FontSize: FontCaption, Strong: true})
	})
	if btn.Clicked() {
		c.OpenURL(docsURL)
	}
}

// webSearchSourceLabel 返回来源模式的用户可读名称。
func webSearchSourceLabel(source string) string {
	options := webSearchSourceOptions()
	for _, option := range options {
		if option.ID == source {
			return option.Label
		}
	}
	return options[0].Label
}

// splitDomainList 把逗号分隔的域名输入收敛成去空白的切片。
func splitDomainList(raw string) []string {
	var domains []string
	for _, part := range strings.Split(raw, ",") {
		if part = strings.TrimSpace(part); part != "" {
			domains = append(domains, part)
		}
	}
	return domains
}

// moveWebSearchProvider 把 draggedID 移到 targetID 之前或之后。
// 返回 nil 表示无需改动，调用方不应触发保存。
func moveWebSearchProvider(providers []config.WebSearchProviderConfig, draggedID, targetID string, after bool) []config.WebSearchProviderConfig {
	if draggedID == "" || targetID == "" || draggedID == targetID {
		return nil
	}
	from := -1
	for i := range providers {
		if providers[i].ID == draggedID {
			from = i
			break
		}
	}
	if from < 0 {
		return nil
	}

	moved := providers[from]
	rest := make([]config.WebSearchProviderConfig, 0, len(providers))
	rest = append(rest, providers[:from]...)
	rest = append(rest, providers[from+1:]...)

	insert := -1
	for i := range rest {
		if rest[i].ID == targetID {
			insert = i
			break
		}
	}
	if insert < 0 {
		return nil
	}
	if after {
		insert++
	}
	rest = append(rest, config.WebSearchProviderConfig{})
	copy(rest[insert+1:], rest[insert:])
	rest[insert] = moved
	return rest
}

// moveWebFetchProvider 复用搜索来源列表的拖动语义：落在目标行上半区插到
// 它之前，下半区插到它之后；未知 ID 或原地拖动返回 nil。
func moveWebFetchProvider(providers []config.WebFetchProviderConfig, draggedID, targetID string, after bool) []config.WebFetchProviderConfig {
	if draggedID == "" || targetID == "" || draggedID == targetID {
		return nil
	}
	from := -1
	for i := range providers {
		if providers[i].ID == draggedID {
			from = i
			break
		}
	}
	if from < 0 {
		return nil
	}

	moved := providers[from]
	rest := make([]config.WebFetchProviderConfig, 0, len(providers))
	rest = append(rest, providers[:from]...)
	rest = append(rest, providers[from+1:]...)

	insert := -1
	for i := range rest {
		if rest[i].ID == targetID {
			insert = i
			break
		}
	}
	if insert < 0 {
		return nil
	}
	if after {
		insert++
	}
	rest = append(rest, config.WebFetchProviderConfig{})
	copy(rest[insert+1:], rest[insert:])
	rest[insert] = moved
	return rest
}

func webSearchTimeRangeOptions() []struct {
	ID    string
	Label string
} {
	return []struct {
		ID    string
		Label string
	}{
		{"anytime", locales.SettingsWebSearchTimeAnytime()},
		{"day", locales.SettingsWebSearchTimeDay()},
		{"week", locales.SettingsWebSearchTimeWeek()},
		{"month", locales.SettingsWebSearchTimeMonth()},
		{"year", locales.SettingsWebSearchTimeYear()},
	}
}

// renderWebSearchTimeRange 渲染结果时间范围筛选。
func (app *ChatApp) renderWebSearchTimeRange(c *ui.Context, tk *theme.Tokens, cfg *config.WebSearchConfig) {
	current := cfg.TimeRange
	if current == "" {
		current = "anytime"
	}
	ui.Column(c).Gap(4).Children(func() {
		display.Text(c, locales.SettingsWebSearchTimeRange(), display.TextProps{FontSize: FontSmall, Strong: true})
		rangeOptions := webSearchTimeRangeOptions()
		rangeLabels := make([]string, len(rangeOptions))
		rangeSelected := 0
		for i, option := range rangeOptions {
			rangeLabels[i] = option.Label
			if option.ID == current {
				rangeSelected = i
			}
		}
		action.Segmented(c, &rangeSelected, rangeLabels,
			action.SegmentedProps{Size: theme.Small}).AlignSelf(ui.Start).Label("WebSearch TimeRange")
		if rangeSelected >= 0 && rangeSelected < len(rangeOptions) {
			if next := rangeOptions[rangeSelected].ID; next != current {
				cfg.TimeRange = next
				app.SaveSettings()
			}
		}
	})
}

// webSearchProviderSearchHint 为设置页生成当前来源链的可读提示。
func webSearchProviderSearchHint(cfg config.WebSearchConfig) string {
	providerMeta := webSearchProviderUIMap()
	var names []string
	for _, provider := range cfg.Providers {
		if !provider.Enabled || !provider.IsConfigured() {
			continue
		}
		if meta, ok := providerMeta[provider.ID]; ok {
			names = append(names, meta.Name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	return strings.Join(names, " → ")
}
