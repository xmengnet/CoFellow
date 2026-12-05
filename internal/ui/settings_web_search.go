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
	settingsCardGroup(c, tk, "联网搜索",
		"已由内置插件「CoFellow 联网搜索」管理：搜索来源、总开关与回退顺序都在插件里配置。", func() {
			ui.Row(c).FillWidth().Padding(12, 16).AlignItems(ui.Center).Gap(12).Children(func() {
				ui.Row(c).Shrink(0).Size(32, 32).Radius(tk.BorderRadiusSM).
					Background(tk.FillTertiary).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					display.Icon(c, lucide.Search(), display.IconProps{Size: 15}).TextColor(tk.Primary)
				})
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					display.Text(c, "搜索来源与网页抓取", display.TextProps{FontSize: FontBody, Strong: true})
					display.Text(c, "配置 WebSearch 搜索来源、模型原生 / MCP 兜底，以及 web_fetch 抓取来源。",
						display.TextProps{FontSize: FontCaption, Type: display.TextSecondary, Rows: 1})
				})
				if action.Button(c, "打开配置", action.ButtonProps{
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

var webSearchProviderUIMap = map[string]webSearchProviderUI{
	config.WebSearchProviderDeepSeek: {
		Name:         "DeepSeek 搜索",
		Desc:         "DeepSeek 官方 Search API，中文与时效性检索质量好；Key 也会被 web_fetch 的 DeepSeek 抓取来源复用。",
		Badge:        "官方直连",
		KeyHint:      "DEEPSEEK_API_KEY，或直接粘贴 Key",
		EndpointHint: "默认 https://api.deepseek.com/v1/tools/search",
		Icon:         lucide.Sparkles,
		ShowKey:      true,
		ShowEndpoint: true,
		DocsURL:      deepSeekSearchDocsURL,
	},
	config.WebSearchProviderTavily: {
		Name:         "Tavily",
		Desc:         "面向 AI 的搜索 API；Key 与抓取深度也会被 web_fetch 的 Tavily Extract 来源复用。",
		Badge:        "AI 摘要",
		KeyHint:      "TAVILY_API_KEY，或直接粘贴 Key",
		EndpointHint: "默认 https://api.tavily.com/search",
		Icon:         lucide.Zap,
		ShowKey:      true,
		ShowEndpoint: true,
	},
	config.WebSearchProviderBrave: {
		Name:         "Brave Search",
		Desc:         "隐私友好的独立索引，提供稳定的网页搜索结果。",
		Badge:        "独立索引",
		KeyHint:      "BRAVE_API_KEY，或直接粘贴 Key",
		EndpointHint: "默认 https://api.search.brave.com/res/v1/web/search",
		Icon:         lucide.Search,
		ShowKey:      true,
		ShowEndpoint: true,
	},
	config.WebSearchProviderExa: {
		Name:         "Exa",
		Desc:         "神经语义检索，适合学术、代码与长文资料发现。",
		Badge:        "语义检索",
		KeyHint:      "EXA_API_KEY，或直接粘贴 Key",
		EndpointHint: "默认 https://api.exa.ai/search",
		Icon:         lucide.Sparkles,
		ShowKey:      true,
		ShowEndpoint: true,
	},
	config.WebSearchProviderBocha: {
		Name:         "Bocha 博查",
		Desc:         "国内可直连的搜索 API，返回网页摘要与正文提炼。",
		Badge:        "国内直连",
		KeyHint:      "BOCHA_API_KEY，或直接粘贴 Key",
		EndpointHint: "默认 https://api.bochaai.com/v1/web-search",
		Icon:         lucide.Globe,
		ShowKey:      true,
		ShowEndpoint: true,
	},
	config.WebSearchProviderGoogle: {
		Name:         "Google PSE",
		Desc:         "Programmable Search Engine，需要 API Key 与搜索引擎 ID。",
		Badge:        "需 Engine ID",
		KeyHint:      "GOOGLE_PSE_API_KEY",
		EndpointHint: "默认 https://www.googleapis.com/customsearch/v1",
		Icon:         lucide.Search,
		ShowKey:      true,
		ShowEndpoint: true,
		ShowEngine:   true,
	},
	config.WebSearchProviderSearXNG: {
		Name:             "SearXNG",
		Desc:             "自托管聚合搜索，无需商业 API Key，填实例地址即可。",
		Badge:            "自建免 Key",
		EndpointHint:     "如 https://searx.example.com（自动补 /search?format=json）",
		Icon:             lucide.Globe,
		ShowEndpoint:     true,
		EndpointRequired: true,
	},
	config.WebSearchProviderSearch1API: {
		Name:         "Search1API",
		Desc:         "聚合搜索 API，自动选择 Google、Bing、DuckDuckGo 等引擎。",
		Badge:        "聚合搜索",
		KeyHint:      "SEARCH1API_API_KEY，或直接粘贴 Key",
		EndpointHint: "默认 https://api.search1api.com/search",
		Icon:         lucide.Search,
		ShowKey:      true,
		ShowEndpoint: true,
	},
	config.WebSearchProviderJina: {
		Name:         "Jina Search",
		Desc:         "语义搜索与 Reader 服务，适合长文、文档与代码资料发现。",
		Badge:        "语义检索",
		KeyHint:      "JINA_READER_API_KEY，或直接粘贴 Key",
		EndpointHint: "默认 https://s.jina.ai/",
		Icon:         lucide.Sparkles,
		ShowKey:      true,
		ShowEndpoint: true,
	},
	config.WebSearchProviderFirecrawl: {
		Name:         "Firecrawl",
		Desc:         "面向 AI 的网页搜索与抓取 API，可同时返回正文 Markdown。",
		Badge:        "搜索 + 抓取",
		KeyHint:      "FIRECRAWL_API_KEY，或直接粘贴 Key",
		EndpointHint: "默认 https://api.firecrawl.dev/v2/search",
		Icon:         lucide.Zap,
		ShowKey:      true,
		ShowEndpoint: true,
	},
	config.WebSearchProviderKagi: {
		Name:         "Kagi",
		Desc:         "订阅制优质搜索 API，结果干净、广告与低质内容较少。",
		Badge:        "订阅制",
		KeyHint:      "KAGI_API_KEY，或直接粘贴 Key",
		EndpointHint: "默认 https://kagi.com/api/v0/search",
		Icon:         lucide.Search,
		ShowKey:      true,
		ShowEndpoint: true,
	},
	config.WebSearchProviderAnspire: {
		Name:         "Anspire 安思派",
		Desc:         "国内可直连的搜索 API，支持中文检索与时间范围过滤。",
		Badge:        "国内直连",
		KeyHint:      "ANSPIRE_API_KEY，或直接粘贴 Key",
		EndpointHint: "默认 https://plugin.anspire.cn/api/ntsearch/search",
		Icon:         lucide.Globe,
		ShowKey:      true,
		ShowEndpoint: true,
	},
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

var webFetchProviderUIMap = map[string]webFetchProviderUI{
	config.WebFetchProviderDeepSeek: {
		Name:    "DeepSeek 网页抓取",
		Desc:    "DeepSeek 官方 /v1/tools/fetch，返回 Markdown；复用 DeepSeek 搜索来源的 Key。",
		Badge:   "官方直连",
		Icon:    lucide.Sparkles,
		DocsURL: deepSeekFetchDocsURL,
	},
	config.WebFetchProviderTavily: {
		Name:  "Tavily Extract",
		Desc:  "Tavily 正文提取，适合直连被反爬拦截的页面；复用 Tavily 搜索来源的 Key 与抓取深度。",
		Badge: "正文提取",
		Icon:  lucide.Zap,
	},
}

var webFetchSourceOptions = []struct {
	ID    string
	Label string
}{
	{config.WebFetchSourceAuto, "自动（直连优先）"},
	{config.WebFetchSourceDirect, "仅直连"},
	{config.WebFetchSourceProvider, "仅第三方"},
}

var webFetchSourceDescriptions = map[string]string{
	config.WebFetchSourceAuto:     "先直接抓取网页；失败后按下方来源顺序回退。默认启用 Tavily，保持旧版兜底行为。",
	config.WebFetchSourceDirect:   "只使用内置直连抓取，不把 URL 发送给第三方。",
	config.WebFetchSourceProvider: "跳过直连，直接按下方顺序调用第三方抓取；适合被反爬拦截或直连超时的站点。",
}

var webSearchSourceOptions = []struct {
	ID    string
	Label string
}{
	{config.WebSearchSourceAuto, "自动（推荐）"},
	{config.WebSearchSourceBuiltin, "仅模型原生"},
	{config.WebSearchSourceProvider, "仅直连搜索"},
	{config.WebSearchSourceMCP, "仅 MCP"},
}

var webSearchSourceDescriptions = map[string]string{
	config.WebSearchSourceAuto:     "依次尝试模型原生搜索 API → 直连搜索服务 → MCP，任一失败或零结果自动回退。",
	config.WebSearchSourceBuiltin:  "只使用当前模型的供应商搜索 API（DeepSeek 官方 /v1/tools/search），不回退到其他来源。",
	config.WebSearchSourceProvider: "只使用下方直连搜索服务链，不调用模型原生接口或 MCP。",
	config.WebSearchSourceMCP:      "只使用已注册的 MCP 搜索工具，适合已经配置了搜索类 MCP 服务器的场景。",
}

// renderWebSearchSourceSelector 渲染来源模式切换。
func (app *ChatApp) renderWebSearchSourceSelector(c *ui.Context, tk *theme.Tokens, cfg *config.WebSearchConfig) {
	current := cfg.Source
	if current == "" {
		current = config.WebSearchSourceAuto
	}

	ui.Column(c).FillWidth().Gap(6).Children(func() {
		display.Text(c, "搜索来源模式", display.TextProps{FontSize: FontSmall, Strong: true})
		sourceLabels := make([]string, len(webSearchSourceOptions))
		sourceSelected := 0
		for i, option := range webSearchSourceOptions {
			sourceLabels[i] = option.Label
			if option.ID == current {
				sourceSelected = i
			}
		}
		action.Segmented(c, &sourceSelected, sourceLabels,
			action.SegmentedProps{Size: theme.Small}).AlignSelf(ui.Start)
		if sourceSelected >= 0 && sourceSelected < len(webSearchSourceOptions) {
			if next := webSearchSourceOptions[sourceSelected].ID; next != current {
				cfg.Source = next
				app.SaveSettings()
			}
		}
		desc := webSearchSourceDescriptions[current]
		if desc != "" {
			display.Text(c, desc, display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
		}
	})
}

// webSearchProviderStatus 返回来源状态文案与颜色。
func webSearchProviderStatus(provider config.WebSearchProviderConfig) (string, display.TagColor) {
	if !provider.Enabled {
		return "已停用", display.TagGray
	}
	if provider.IsConfigured() {
		return "已就绪", display.TagGreen
	}
	return "待配置", display.TagGray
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

	settingsCardGroup(c, tk, "联网搜索来源",
		"按列表顺序回退；拖动行调整优先级。填写凭证并启用后才会参与检索。", func() {
			ui.Row(c).FillWidth().Padding(12, 16).AlignItems(ui.Center).Gap(12).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
						display.Icon(c, lucide.Globe(), display.IconProps{Size: 15}).TextColor(tk.Primary)
						display.Text(c, "直连搜索服务", display.TextProps{FontSize: FontBody, Strong: true})
						display.Tag(c, fmt.Sprintf("%d / %d 已启用", enabledCount, len(cfg.Providers)),
							display.TagProps{Size: theme.Small, Color: display.TagBlue})
						if !cfg.Enabled {
							display.Tag(c, "WebSearch 总开关关闭", display.TagProps{Size: theme.Small, Color: display.TagGray})
						}
					})
					if chain := webSearchProviderSearchHint(*cfg); chain != "" {
						display.Text(c, "当前回退链: "+chain, display.TextProps{
							FontSize: FontCaption, Type: display.TextSecondary, Rows: 1,
						})
					} else {
						display.Text(c, "尚未启用可用来源；可先填写凭证，再用右侧总开关打开 WebSearch。", display.TextProps{
							FontSize: FontCaption, Type: display.TextSecondary, Rows: 1,
						})
					}
				})
				ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(10).Children(func() {
					app.renderWebSearchDocsButton(c, tk, "", "Open LobeHub Search Docs", "查看 Key 获取方式")
					// 总开关是 WebSearch 的唯一持久化启停入口（config.WebSearch.Enabled）。
					// 它从「技能与工具」页迁到这里：技能页只列技能，工具级开关归
					// 它所属的配置页（与原版把工具行为放在行为/技能配置页一致）。
					enabled := cfg.Enabled
					sw := choice.Switch(c, &enabled, choice.SwitchProps{Size: theme.Middle}).
						Label("切换 WebSearch")
					if sw.Changed() {
						cfg.Enabled = enabled
						app.SaveSettings()
					}
				})
			})

			dragID, dropID := "", ""
			dropAfter := false
			for i := range cfg.Providers {
				provider := &cfg.Providers[i]
				meta, ok := webSearchProviderUIMap[provider.ID]
				if !ok {
					continue
				}

				settingsCardDivider(c, tk)
				header := ui.Row(c).FillWidth().MinHeight(62).Padding(10, 16).
					AlignItems(ui.Center).Gap(10).
					Label("搜索来源 " + meta.Name)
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
								display.Tag(c, "默认", display.TagProps{Size: theme.Small, Color: display.TagGreen})
							}
						})
						display.Text(c, meta.Desc, display.TextProps{
							FontSize: FontCaption, Type: display.TextSecondary, Rows: 1,
						})
					})

					display.Tag(c, status, display.TagProps{Size: theme.Small, Color: statusColor})

					enabled := provider.Enabled
					sw := choice.Switch(c, &enabled, choice.SwitchProps{Size: theme.Small}).
						Label("启用搜索来源 " + meta.Name)
					if sw.Changed() {
						provider.Enabled = enabled
						app.SaveSettings()
					}

					configureLabel := "配置"
					chevron := lucide.ChevronDown
					if expanded {
						configureLabel = "收起"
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
				display.Text(c, "凭证只保存在本机配置；修改后立即保存。", display.TextProps{
					FontSize: FontCaption, Type: display.TextSecondary,
				})
			})
			app.renderWebSearchDocsButton(c, tk, meta.DocsURL, "Open Provider Docs "+meta.Name, "Key 获取方式")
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
					display.Text(c, "搜索引擎 ID (cx)", display.TextProps{FontSize: FontCaption, Strong: true})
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
				label := "接口地址（可选）"
				if meta.EndpointRequired {
					label = "实例地址（必填）"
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
		return "已关闭", display.TagGray
	}
	if webFetchProviderHasKey(provider.ID, searchCfg) {
		return "已启用", display.TagGreen
	}
	return "待配置", display.TagGray
}

// renderWebFetchSourceSelector 渲染 web_fetch 的来源模式切换。
func (app *ChatApp) renderWebFetchSourceSelector(c *ui.Context, tk *theme.Tokens, cfg *config.WebFetchConfig) {
	current := cfg.Source
	if current == "" {
		current = config.WebFetchSourceAuto
	}

	ui.Column(c).FillWidth().Gap(6).Children(func() {
		display.Text(c, "抓取来源模式", display.TextProps{FontSize: FontSmall, Strong: true})
		labels := make([]string, len(webFetchSourceOptions))
		selected := 0
		for i, option := range webFetchSourceOptions {
			labels[i] = option.Label
			if option.ID == current {
				selected = i
			}
		}
		action.Segmented(c, &selected, labels, action.SegmentedProps{Size: theme.Small}).AlignSelf(ui.Start)
		if selected >= 0 && selected < len(webFetchSourceOptions) {
			if next := webFetchSourceOptions[selected].ID; next != current {
				cfg.Source = next
				app.SaveSettings()
			}
		}
		if desc := webFetchSourceDescriptions[current]; desc != "" {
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

	settingsCardGroup(c, tk, "网页抓取（web_fetch）",
		"独立于 WebSearch：默认直接抓取网页；可启用第三方来源，在直连失败时按顺序回退。",
		func() {
			ui.Column(c).FillWidth().Padding(12, 16).Gap(6).Children(func() {
				app.renderWebFetchSourceSelector(c, tk, cfg)
			})

			dragID, dropID := "", ""
			dropAfter := false
			for i := range cfg.Providers {
				provider := &cfg.Providers[i]
				meta, ok := webFetchProviderUIMap[provider.ID]
				if !ok {
					continue
				}
				settingsCardDivider(c, tk)
				ui.Column(c).FillWidth().Padding(12, 16).Gap(6).Children(func() {
					header := ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).
						Label("网页抓取来源 " + meta.Name)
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
							Label("启用网页抓取来源 " + meta.Name)
						if sw.Changed() {
							provider.Enabled = enabled
							app.SaveSettings()
						}

						if meta.DocsURL != "" {
							app.renderWebSearchDocsButton(c, tk, meta.DocsURL,
								"Open WebFetch Provider Docs "+meta.Name, "抓取文档")
						}
					})

					if provider.Enabled && !webFetchProviderHasKey(provider.ID, d.WebSearch) {
						searchName := webSearchProviderUIMap[provider.ID].Name
						if strings.TrimSpace(searchName) == "" {
							searchName = provider.ID
						}
						display.Text(c, "待配置：请在上方「联网搜索来源」中填写 "+searchName+" 的 API Key。", display.TextProps{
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
				display.Text(c, fmt.Sprintf("抓取来源：%d 已启用，其中 %d 已配置凭证。", enabledCount, keyedCount),
					display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
				display.Text(c, "web_fetch 不受 WebSearch 总开关影响；这里的第三方来源复用上方同 ID 搜索来源的 Key。",
					display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
			})
		})
}

// renderWebSearchBehaviorCard 渲染 MCP 页的搜索行为参数。
func (app *ChatApp) renderWebSearchBehaviorCard(c *ui.Context, tk *theme.Tokens, d *SettingsDraft) {
	cfg := &d.WebSearch
	state := &d.WebSearchUI

	settingsCardGroup(c, tk, "搜索行为",
		"这些参数作用于自动协商与直连来源；MCP 兜底工具也在这一页选择。", func() {
			ui.Column(c).FillWidth().Padding(14, 16).Gap(8).Children(func() {
				app.renderWebSearchSourceSelector(c, tk, cfg)
			})

			settingsCardDivider(c, tk)
			settingsCardRow(c, "单次最大结果数", "限制单次检索返回条数（1-10），留空回落到 5。", func() {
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
		display.Text(c, "MCP 搜索引擎兜底（可选）", display.TextProps{FontSize: FontSmall, Strong: true})
	})
	display.Text(c, "自动协商的最后一层：模型原生与直连来源都无结果时，才调用这里选择的 MCP 工具。",
		display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})

	keys := make([]string, 0, len(d.MCPServers))
	for key := range d.MCPServers {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	// 没有任何 MCP 服务时，自动嗅探没有可发现的对象，展示它只会让人误以为
	// 内置直连搜索也依赖 MCP。此时只显示说明与「添加 MCP 服务器」入口。
	if len(keys) == 0 {
		display.Text(c, "尚未配置 MCP 搜索服务，兜底层暂时为空；可以只使用上方直连来源。", display.TextProps{
			FontSize: FontCaption, Type: display.TextSecondary,
		})
		jumpBtn := action.Button(c, "添加 MCP 服务器", action.ButtonProps{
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
			display.Text(c, "自动智能嗅探", display.TextProps{FontSize: FontSmall, Strong: isAuto}).TextColor(color)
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
					display.Tag(c, "已停用", display.TagProps{Size: theme.Small, Color: display.TagGray})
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
		display.Text(c, "高级域名过滤选项 (可选)", display.TextProps{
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
				display.Text(c, "允许域名", display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})
				prev := state.AllowedDomainsStr
				field.Input(c, &state.AllowedDomainsStr, field.InputProps{
					Placeholder: "如: github.com, docs.python.org",
					Size:        formFieldSize,
				})
				if prev != state.AllowedDomainsStr {
					cfg.AllowedDomains = splitDomainList(state.AllowedDomainsStr)
					app.SaveSettings()
				}
			})

			ui.Column(c).Grow(1).Basis(0).Gap(6).Children(func() {
				display.Text(c, "排除域名", display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})
				prev := state.BlockedDomainsStr
				field.Input(c, &state.BlockedDomainsStr, field.InputProps{
					Placeholder: "如: adservice.google.com",
					Size:        formFieldSize,
				})
				if prev != state.BlockedDomainsStr {
					cfg.BlockedDomains = splitDomainList(state.BlockedDomainsStr)
					app.SaveSettings()
				}
			})
		})
		display.Text(c, "逗号分隔；留空表示不限制。", display.TextProps{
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
				display.Text(c, "Tavily 深度", display.TextProps{FontSize: FontSmall, Strong: true})
			})
			display.Text(c, "basic 更快，advanced 返回更多上下文", display.TextProps{
				FontSize: FontCaption, Type: display.TextSecondary,
			})
		})
		display.Text(c, "搜索深度只影响 WebSearch；网页抓取深度只影响 web_fetch 的 Tavily Extract 来源。",
			display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
		app.renderSearchDepthChips(c, tk, "搜索深度", "Tavily SearchDepth", cfg.TavilySearchDepth,
			func(value string) {
				cfg.TavilySearchDepth = value
				app.SaveSettings()
			})
		app.renderSearchDepthChips(c, tk, "网页抓取深度（web_fetch）", "Tavily ExtractDepth", cfg.TavilyExtractDepth,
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
		{config.WebSearchDepthBasic, "basic", "快速搜索，返回简要结果"},
		{config.WebSearchDepthAdvanced, "advanced", "深度搜索，返回更多上下文"},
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
	selected := config.WebSearchDepthBasic + " — 快速搜索，返回简要结果"
	for _, option := range options {
		if option.value == current {
			selected = option.title + " — " + option.desc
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
	for _, option := range webSearchSourceOptions {
		if option.ID == source {
			return option.Label
		}
	}
	return webSearchSourceOptions[0].Label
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

var webSearchTimeRangeOptions = []struct {
	ID    string
	Label string
}{
	{"anytime", "不限"},
	{"day", "一天"},
	{"week", "一周"},
	{"month", "一月"},
	{"year", "一年"},
}

// renderWebSearchTimeRange 渲染结果时间范围筛选。
func (app *ChatApp) renderWebSearchTimeRange(c *ui.Context, tk *theme.Tokens, cfg *config.WebSearchConfig) {
	current := cfg.TimeRange
	if current == "" {
		current = "anytime"
	}
	ui.Column(c).Gap(4).Children(func() {
		display.Text(c, "时间范围", display.TextProps{FontSize: FontSmall, Strong: true})
		rangeLabels := make([]string, len(webSearchTimeRangeOptions))
		rangeSelected := 0
		for i, option := range webSearchTimeRangeOptions {
			rangeLabels[i] = option.Label
			if option.ID == current {
				rangeSelected = i
			}
		}
		action.Segmented(c, &rangeSelected, rangeLabels,
			action.SegmentedProps{Size: theme.Small}).AlignSelf(ui.Start).Label("WebSearch TimeRange")
		if rangeSelected >= 0 && rangeSelected < len(webSearchTimeRangeOptions) {
			if next := webSearchTimeRangeOptions[rangeSelected].ID; next != current {
				cfg.TimeRange = next
				app.SaveSettings()
			}
		}
	})
}

// webSearchProviderSearchHint 为设置页生成当前来源链的可读提示。
func webSearchProviderSearchHint(cfg config.WebSearchConfig) string {
	var names []string
	for _, provider := range cfg.Providers {
		if !provider.Enabled || !provider.IsConfigured() {
			continue
		}
		if meta, ok := webSearchProviderUIMap[provider.ID]; ok {
			names = append(names, meta.Name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	return strings.Join(names, " → ")
}
