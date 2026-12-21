package ui

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/locales"
)

// settingsProviderModels 模型目录：标题行（计数 + 获取列表 + 添加）+ 卡片列表。
func (app *ChatApp) settingsProviderModels(c *ui.Context, tk *theme.Tokens, p *config.ProviderConfig) {
	d := &app.SettingsDraft

	ui.Column(c).FillWidth().Gap(8).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			display.Text(c, locales.SettingsModelCatalogCount(len(p.Models)), display.TextProps{
				FontSize: FontSmall, Strong: true, Type: display.TextSecondary,
			})
			ui.Spacer(c)

			fetchLabel := locales.SettingsModelCatalogFetch()
			if d.IsFetchingModels {
				fetchLabel = locales.SettingsModelCatalogFetching()
			}
			fetch := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
				Variant: action.Filled, Size: theme.Small,
			}).Shrink(0).Label(locales.SettingsModelCatalogFetchLabel())
			fetch.Children(func() {
				display.Icon(c, lucide.RefreshCw(), display.IconProps{Size: 12}).TextColor(tk.Text)
				display.Text(c, fetchLabel, display.TextProps{FontSize: FontCaption})
			})
			if fetch.Clicked() && !d.IsFetchingModels {
				app.FetchProviderModels(p.ID)
			}

			addModel := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
				Variant: action.Filled, Size: theme.Small,
			}).Shrink(0).Label(locales.SettingsModelCatalogAdd())
			addModel.Children(func() {
				display.Icon(c, lucide.Plus(), display.IconProps{Size: 12}).TextColor(tk.Text)
				display.Text(c, locales.SettingsModelCatalogAdd(), display.TextProps{FontSize: FontCaption})
			})
			if addModel.Clicked() {
				app.OpenModelDialog(p.ID, "")
			}
		})

		if len(p.Models) == 0 {
			ui.Row(c).FillWidth().Padding(12, 14).Radius(tk.BorderRadius).Gap(8).
				Border(1, tk.BorderSecondary).AlignItems(ui.Center).Children(func() {
				display.Icon(c, lucide.Info(), display.IconProps{Size: 14}).TextColor(tk.TextTertiary)
				display.Text(c, locales.SettingsModelCatalogEmpty(),
					display.TextProps{Type: display.TextSecondary, FontSize: FontSmall, Rows: 2})
			})
			return
		}

		ui.Column(c).FillWidth().Gap(6).Children(func() {
			// 按用途分成三类。嵌入与语音模型不是对话模型的「另一种」：
			// 混排会让用户在聊天菜单里找不到某个模型时无从判断是被折叠还是被删了。
			chatModels := make([]config.ModelSpec, 0, len(p.Models))
			embeddingModels := make([]config.ModelSpec, 0, len(p.Models))
			transcriptionModels := make([]config.ModelSpec, 0, len(p.Models))
			for _, model := range p.Models {
				switch {
				case model.IsEmbedding():
					embeddingModels = append(embeddingModels, model)
				case model.IsTranscription():
					transcriptionModels = append(transcriptionModels, model)
				default:
					chatModels = append(chatModels, model)
				}
			}

			// 类型筛选标签（对齐子智能体页的 action.Segmented 用法）。
			// 数量为 0 的类型不禁用：空态本身就是信息——「这家供应商没有语音模型」
			// 比「按钮点了没反应」有用，点进去还有手填入口的指引。
			kinds := []struct {
				id    string
				label string
			}{
				{"", locales.SettingsModelCatalogKindAll(len(p.Models))},
				{config.ModelKindChat, locales.SettingsModelCatalogKindChat(len(chatModels))},
				{config.ModelKindEmbedding, locales.SettingsModelCatalogKindEmbedding(len(embeddingModels))},
				{config.ModelKindTranscription, locales.SettingsModelCatalogKindTranscription(len(transcriptionModels))},
			}
			labels := make([]string, len(kinds))
			selected := 0
			for i, k := range kinds {
				labels[i] = k.label
				if d.ModelKindFilter == k.id {
					selected = i
				}
			}
			action.Segmented(c, &selected, labels, action.SegmentedProps{Size: theme.Small})
			if selected >= 0 && selected < len(kinds) {
				d.ModelKindFilter = kinds[selected].id
			}
			filter := d.ModelKindFilter

			renderGroup := func(models []config.ModelSpec) {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					for _, model := range models {
						app.settingsModelCard(c, tk, model)
					}
				})
			}
			renderEmptyKind := func(text string) {
				ui.Row(c).FillWidth().Padding(12, 14).Radius(tk.BorderRadius).Gap(8).
					Border(1, tk.BorderSecondary).AlignItems(ui.Center).Children(func() {
					display.Icon(c, lucide.Info(), display.IconProps{Size: 14}).TextColor(tk.TextTertiary)
					display.Text(c, text, display.TextProps{
						Type: display.TextSecondary, FontSize: FontSmall, Rows: 3,
					})
				})
			}

			// 单类型视图：只列该类，空时给出下一步怎么做。
			switch filter {
			case config.ModelKindChat:
				renderGroup(chatModels)
				if len(chatModels) == 0 {
					renderEmptyKind(locales.SettingsModelCatalogNoChatModels())
				}
				return
			case config.ModelKindEmbedding:
				renderGroup(embeddingModels)
				if len(embeddingModels) == 0 {
					renderEmptyKind(locales.SettingsModelCatalogNoEmbeddingModels())
				}
				return
			case config.ModelKindTranscription:
				renderGroup(transcriptionModels)
				if len(transcriptionModels) == 0 {
					// 这句话就是用户最容易卡住的地方：网关的 /models 常常
					// 不列语音模型，手填才是唯一路径。
					renderEmptyKind(locales.SettingsModelCatalogNoTranscriptionModels())
				}
				return
			}

			// 全部视图：保持原有的分组堆叠。
			renderGroup(chatModels)

			if len(embeddingModels) > 0 {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					display.Text(c, locales.SettingsModelCatalogEmbeddingGroup(len(embeddingModels)), display.TextProps{
						FontSize: FontCaption, Strong: true, Type: display.TextSecondary,
					})
					display.Text(c, locales.SettingsModelCatalogEmbeddingGroupHint(), display.TextProps{
						FontSize: FontCaption, Type: display.TextSecondary,
					})
				})
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					for _, model := range embeddingModels {
						app.settingsModelCard(c, tk, model)
					}
				})
			}

			if len(transcriptionModels) > 0 {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					display.Text(c, locales.SettingsModelCatalogTranscriptionGroup(len(transcriptionModels)), display.TextProps{
						FontSize: FontCaption, Strong: true, Type: display.TextSecondary,
					})
					display.Text(c, locales.SettingsModelCatalogTranscriptionGroupHint(), display.TextProps{
						FontSize: FontCaption, Type: display.TextSecondary,
					})
				})
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					for _, model := range transcriptionModels {
						app.settingsModelCard(c, tk, model)
					}
				})
			}
		})
	})
}

// settingsModelCard 单个模型一行卡片：开关 → ID → 元标签 → 操作。
// 卡片自带表面与描边，让「模型」与上方连接字段在视觉上分成两块。
//
// 元标签是可选的富余信息：面板窄到放不下时整段收起，把宽度让给模型 ID。
// 旧版把开关 + ID + 元数据 + 两个图标塞进一行，900px 窗口里 ID 直接被挤成「…」。
func (app *ChatApp) settingsModelCard(c *ui.Context, tk *theme.Tokens, model config.ModelSpec) {
	provider := app.SettingsDraft.Provider()
	if provider == nil {
		return
	}
	selected := app.SettingsDraft.Selection.ModelID == model.ID &&
		app.SettingsDraft.Selection.ProviderID == provider.ID

	card := ui.Row(c).FillWidth().MinHeight(44).Padding(6, 12).Radius(tk.BorderRadius).
		Background(tk.BgElevated).Border(1, tk.BorderSecondary).
		AlignItems(ui.Center).Gap(10).ClipX()
	if card.Hovered() {
		// 悬停反馈放在整张卡片上：模型 ID 是卡片里最大的可点区域，
		// 只给它单独加底色会在卡片内部留下一条突兀的浅色条。
		card.Background(tk.FillTertiary)
	}
	if selected {
		card.Border(1, theme.Mix(tk.Border, tk.Primary, 0.45))
	}

	card.Children(func() {
		settingsToggle(c, tk, !model.Disabled, locales.SettingsModelCatalogToggleModel(model.ID), func() {
			app.ToggleModelEnabled(provider.ID, model.ID)
		})

		// 模型 ID 是选择入口：整段可点，选中时前置勾选。
		// 不用 action.Text 按钮：它的 hover 底色只覆盖 ID 这一段，
		// 在整行卡片里看起来像一条内嵌的浅色条；悬停反馈交给整张卡片。
		cell := ui.ButtonBase(c).Grow(1).Basis(0).MinWidth(0).Height(24).
			Padding(0, 4).Radius(tk.BorderRadiusSM).
			AlignItems(ui.Center).Justify(ui.Start).Gap(6).
			Cursor(ui.CursorPointer).Label(locales.SettingsModelCatalogSelectModel(model.ID))
		cell.Children(func() {
			if selected {
				display.Icon(c, lucide.Check(), display.IconProps{Size: 13}).TextColor(tk.Primary)
			}
			display.Text(c, modelMetaName(model), display.TextProps{
				FontSize: FontBody, Code: true, Rows: 1,
			}).Grow(1).Basis(0).MinWidth(0)
		})
		if cell.Clicked() {
			app.SelectDraftModel(provider.ID, model.ID)
		}

		if app.settingsModelBadgesVisible(c) {
			modelCapabilityBadges(c, tk, model)
		}

		// 嵌入/语音模型没有对话接口，连接测试只会得到误导性的失败；
		// 它们的真实可用性分别由知识库与语音设置页的「测试并保存」校验。
		if model.IsChatModel() {
			app.settingsModelTestButton(c, tk, provider.ID, model.ID)
		}

		if action.ActionIcon(c, lucide.Pencil(), action.ActionIconProps{
			Size: theme.Small, Title: locales.SettingsModelCatalogEditModel(model.ID),
		}).Clicked() {
			app.OpenModelDialog(provider.ID, model.ID)
		}
		if action.ActionIcon(c, lucide.Trash2(), action.ActionIconProps{
			Size: theme.Small, Title: locales.SettingsModelCatalogDeleteModel(model.ID), Danger: true,
		}).Clicked() {
			app.DeleteDraftModel(provider.ID, model.ID)
		}
	})
}

// settingsModelTestButton 模型行内的连接测试按钮：图标随状态变化。
//
// 状态优先级：测中 → 最近结果（成功/失败）→ 未测（灰）。
// 失败时卡片右侧不再追加一行错误文本：行高固定 44px，展开会把列表挤得
// 参差不齐；完整原因放进 tooltip，需要时悬停即可看到。
func (app *ChatApp) settingsModelTestButton(c *ui.Context, tk *theme.Tokens, providerID, modelID string) {
	d := &app.SettingsDraft
	key := modelTestKey(providerID, modelID)
	testing := d.TestingModels[key]
	result, hasResult := d.ModelTestResults[key]

	icon := lucide.Zap()
	title := locales.SettingsModelCatalogTestModel(modelID)
	color := tk.TextTertiary
	danger := false

	switch {
	case testing:
		icon = lucide.LoaderCircle()
		title = locales.SettingsModelCatalogTestingModel(modelID)
		color = tk.Primary
	case hasResult && result.Success:
		icon = lucide.CheckCircle()
		title = locales.SettingsModelCatalogTestSuccess(result.Message)
		color = tk.Success
	case hasResult:
		icon = lucide.XCircle()
		title = locales.SettingsModelCatalogTestFailed(result.Message)
		color = tk.Error
		danger = true
	}

	btn := action.ActionIcon(c, icon, action.ActionIconProps{
		Size: theme.Small, Title: title, Danger: danger,
	})
	// ActionIcon 的 Title 只作为无障碍名，不保证渲染 tooltip；颜色与鼠标手型
	// 直接作用在返回元素上，避免再去猜库内部节点结构。
	btn.Cursor(ui.CursorPointer)
	if testing || hasResult {
		btn.TextColor(color)
	}

	if btn.Clicked() && !testing {
		app.TestModelConnection(providerID, modelID)
	}
}

// modelMetaName 卡片主标签：一律用模型 ID（见 model_label.go）。
// 展示名与 ID 不同时追加在 ID 之后，不再另起一行挤压元标签。
func modelMetaName(m config.ModelSpec) string {
	return modelLabel(m.ID)
}

// modelBadgeSpec 是模型卡上的一个能力图标：图标 + 悬停提示 + 分类。
//
// 用图标而不是文字标签：一行模型卡要同时表达上下文、输出、视觉、思考、
// 工具、来源等多项能力，文字标签会把模型 ID 挤成省略号（900px 窗口实测）。
// 完整说明放进 tooltip，鼠标悬停即可看到。
type modelBadgeSpec struct {
	Icon  *ui.SVG
	Label string
	Kind  modelBadgeKind
}

// modelBadgeKind 是能力分类，只用于选色。
type modelBadgeKind int

// modelBadgeColor 取能力分类色。
//
// 用主题色板（Green/Blue/Purple/Orange）而不是写死 RGB：这些 token 会随
// 亮/暗主题与用户配色一起变，写死色在浅色主题下会偏暗、在暗色下会刺眼。
// 分类语义与 Cherry Studio / LobeHub 的模型列表一致：
// 绿=视觉、蓝=出图、紫=思考、橙=工具。
func modelBadgeColor(tk *theme.Tokens, kind modelBadgeKind) ui.Color {
	switch kind {
	case modelBadgeVision:
		return tk.Green
	case modelBadgeImage:
		return tk.Blue
	case modelBadgeReasoning:
		return tk.Purple
	case modelBadgeTools:
		return tk.Orange
	}
	return tk.TextTertiary
}

// modelBadges 把模型能力映射成图标徽标。
//
// 思考相关标签按能力形态区分：toggle 是「思考开关」，always 是「始终思考」，
// 只有真正可调档的才是「思考档位」。三者混用一个「思考」标签会让用户
// 点开编辑后扑空（找不到并不存在的强度选项）。
// 来源（models.dev / 型号规则 / 供应商声明）并入思考提示，用于判断这组能力值
// 该不该信——它也是排障时的第一手信息，但不值得单独占一个图标。
func modelBadges(m config.ModelSpec) []modelBadgeSpec {
	if m.IsEmbedding() {
		// 嵌入模型不是「缺能力」的对话模型：先给出用途标签，再跳过对话能力标签，
		// 否则会显示成「无工具 + 上下文 0」，看起来像坏掉的条目。
		return []modelBadgeSpec{{
			Icon:  lucide.Database(),
			Label: locales.SettingsModelCatalogBadgeEmbedding(),
		}}
	}
	if m.IsTranscription() {
		// 语音模型同理：它不是「无工具无上下文」的坏条目，
		// 而是只服务于输入框录音转文字的专用模型。
		return []modelBadgeSpec{{
			Icon:  lucide.Mic(),
			Label: locales.SettingsModelCatalogBadgeTranscription(),
		}}
	}

	var out []modelBadgeSpec
	// 上下文与输出合并成一个「容量」图标：两者都是数字，分开会占两个图标位，
	// 而用户扫列表时通常只关心「够不够大」。
	if m.ContextWindow > 0 || m.MaxOutputTokens > 0 {
		parts := make([]string, 0, 2)
		if m.ContextWindow > 0 {
			parts = append(parts, locales.SettingsModelCatalogBadgeContext(formatTokenCount(m.ContextWindow)))
		}
		if m.MaxOutputTokens > 0 {
			parts = append(parts, locales.SettingsModelCatalogBadgeOutput(formatTokenCount(m.MaxOutputTokens)))
		}
		out = append(out, modelBadgeSpec{Icon: lucide.Gauge(), Label: strings.Join(parts, " · ")})
	}
	if m.SupportsVision {
		out = append(out, modelBadgeSpec{
			Icon: lucide.Eye(), Label: locales.SettingsModelCatalogBadgeVision(), Kind: modelBadgeVision,
		})
	}
	if m.SupportsImageOutput {
		out = append(out, modelBadgeSpec{
			Icon: lucide.Image(), Label: locales.SettingsModelCatalogBadgeImageOutput(), Kind: modelBadgeImage,
		})
	}
	if m.ImageGeneration {
		out = append(out, modelBadgeSpec{
			Icon: lucide.ImagePlus(), Label: locales.SettingsModelCatalogBadgeImageGeneration(), Kind: modelBadgeImage,
		})
	}
	if spec, ok := reasoningBadge(m); ok {
		out = append(out, spec)
	}
	if m.SupportsTools {
		out = append(out, modelBadgeSpec{
			Icon: lucide.Wrench(), Label: locales.SettingsModelCatalogBadgeTools(), Kind: modelBadgeTools,
		})
	} else {
		out = append(out, modelBadgeSpec{
			Icon: lucide.WrenchOff(), Label: locales.SettingsModelCatalogBadgeNoTools(),
		})
	}
	return out
}

// reasoningBadge 把思考能力与来源合成一个图标：来源是「这组档位可不可信」的
// 注解，单独放一个徽标只会增加噪音。
func reasoningBadge(m config.ModelSpec) (modelBadgeSpec, bool) {
	suffix := ""
	if label := reasoningSourceLabel(m.ReasoningSource); label != "" {
		suffix = locales.SettingsModelCatalogBadgeSource(label)
	}
	switch config.EffectiveReasoningMode(m) {
	case config.ModelReasoningModeToggle:
		return modelBadgeSpec{Icon: lucide.Brain(), Label: locales.SettingsModelCatalogBadgeReasoningToggle() + suffix, Kind: modelBadgeReasoning}, true
	case config.ModelReasoningModeAlways:
		return modelBadgeSpec{Icon: lucide.Brain(), Label: locales.SettingsModelCatalogBadgeReasoningAlways() + suffix, Kind: modelBadgeReasoning}, true
	case config.ModelReasoningModeBudget, config.ModelReasoningModeLevels:
		label := locales.SettingsModelCatalogBadgeReasoningLevels()
		if len(m.ReasoningLevels) > 0 {
			label = locales.SettingsModelCatalogBadgeReasoningLevelsWith(strings.Join(m.ReasoningLevels, " / "))
		}
		return modelBadgeSpec{Icon: lucide.Brain(), Label: label + suffix, Kind: modelBadgeReasoning}, true
	}
	return modelBadgeSpec{}, false
}

// modelCapabilityBadges 渲染一组模型能力图标。
// 模型设置卡片与选择模型弹层共用，保证同一模型在两处看到的能力图标一致。
func modelCapabilityBadges(c *ui.Context, tk *theme.Tokens, model config.ModelSpec) {
	ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(2).Children(func() {
		for _, badge := range modelBadges(model) {
			modelBadge(c, tk, badge)
		}
	})
}

// modelBadge 卡片上的能力图标：14px 图标 + 悬停提示。
// 图标本身不占文字宽度，模型 ID 因此能拿到更多空间；完整说明放在 tooltip 里。
// Label 给图标一个无障碍名（图标本身没有文字，读屏与测试都靠它识别能力）。
func modelBadge(c *ui.Context, tk *theme.Tokens, spec modelBadgeSpec) {
	el := ui.Row(c).Shrink(0).Size(20, 20).Radius(tk.BorderRadiusXS).
		AlignItems(ui.Center).Justify(ui.Center).Cursor(ui.CursorHelp).
		Label(spec.Label)
	if el.Hovered() {
		el.Background(tk.FillTertiary)
	}
	el.Children(func() {
		display.Icon(c, spec.Icon, display.IconProps{Size: 14}).
			TextColor(modelBadgeColor(tk, spec.Kind))
	})
	overlay.Tooltip(c, el, spec.Label, overlay.TooltipProps{Placement: overlay.Top})
}

// settingsModelBadgesVisible 模型卡片是否显示能力图标。
// 详情区低于 340 时只保留开关、ID 与操作按钮：图标虽然窄，但模型 ID
// 仍需要足够宽度才不会被截成省略号。
func (app *ChatApp) settingsModelBadgesVisible(c *ui.Context) bool {
	return app.modelDetailWidth(c) >= 340
}
