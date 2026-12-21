package ui

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/model"
	"liyp.cc/cofellow/locales"
)

// settingsModelReasoningEditor 档位编辑区：chip 列表 + 常用档位 + 下发形态。
//
// 版式（对齐原版 ProviderModelReasoningSettings，但把「CEL 表达式」换成预设下拉）：
//
//	推理等级（从低到高）              [常用档位 ▾]
//	[低 ✕] [中 ✕] [高 ✕] [+]
//	推理参数映射  [reasoning_effort ▾]
//	→ {"reasoning_effort": "high"}
//
// 为什么 chip 而不是逗号分隔的文本框：档位是「有序、可增删的集合」，
// chip 能直接表达顺序与单项删除；文本框里删一个中间项要手动改逗号，
// 而且顺序（原版明确要求从低到高）在纯文本里完全看不出来。
func (app *ChatApp) settingsModelReasoningEditor(c *ui.Context, tk *theme.Tokens, d *SettingsModelDraft) {
	ui.Column(c).FillWidth().Gap(10).Children(func() {
		// 标题行：左标题，右「常用档位」快捷填充。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			display.Text(c, locales.SettingsModelDialogReasoningLevelsTitle(), display.TextProps{
				Type: display.TextSecondary, FontSize: FontSmall, Strong: true,
			})
			ui.Spacer(c)
			app.settingsReasoningPresetMenu(c, tk, d)
		})

		// 来源说明：告诉用户这组档位是从哪来的，决定要不要信。
		// 没有来源时不渲染——空白比「手动」标签更诚实（后者会把「没数据」当成一种来源）。
		if label := reasoningSourceLabel(d.ReasoningSource); label != "" {
			display.Text(c, locales.SettingsModelDialogReasoningSource(label), display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
			})
		}

		app.settingsReasoningChips(c, tk, d)

		// 下发形态：决定档位落成请求体里的哪个字段。
		settingsFormField(c, locales.SettingsModelDialogReasoningMap(), "", func() {
			field.Select(c, &d.ReasoningMap, field.SelectProps{
				Variant: field.InputOutlined, Size: formFieldSize,
				Options: reasoningMapSelectOptions(),
			}).FillWidth()
		})
		// 预览行：把「保存后请求体会多出什么」直接摆出来。
		// 用户看不出 reasoning_effort 与 reasoning.effort 的区别时，
		// 这一行是他们唯一的判断依据。
		ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(6).Children(func() {
			display.Text(c, locales.SettingsModelDialogRequestBody(), display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
			}).Shrink(0)
			display.Text(c, model.ReasoningMapPreview(model.ParseReasoningMap(d.ReasoningMap)),
				display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption, Code: true, Rows: 2,
				}).Grow(1).Basis(0).MinWidth(0)
		})
	})
}

// settingsReasoningChips 档位 chip 列表：已存在的档位 + 新增按钮 / 内联输入框。
func (app *ChatApp) settingsReasoningChips(c *ui.Context, tk *theme.Tokens, d *SettingsModelDraft) {
	ui.Row(c).FillWidth().Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
		for i, level := range d.ReasoningLevels {
			app.settingsReasoningChip(c, tk, d, i, level)
		}
		if d.EditingLevelIndex == len(d.ReasoningLevels) {
			app.settingsReasoningLevelInput(c, tk, d)
			return
		}
		app.settingsAddReasoningLevelButton(c, tk, d)
	})
}

// settingsReasoningChip 单个档位 chip：点名字进编辑，右侧 ✕ 删除。
//
// 只显示档位值本身（等宽小字），不叠中文展示名：原版 chip 也只有一个短词，
// 而「关闭 none」这种双段写法会把六档模型撑成三行，chip 行失去可扫读性。
func (app *ChatApp) settingsReasoningChip(c *ui.Context, tk *theme.Tokens, d *SettingsModelDraft, index int, level string) {
	if d.EditingLevelIndex == index {
		app.settingsReasoningLevelInput(c, tk, d)
		return
	}

	ui.Row(c).Shrink(0).Height(26).Radius(tk.BorderRadiusSM).Border(1, tk.BorderSecondary).
		Background(tk.BgElevated).AlignItems(ui.Center).Children(func() {
		label := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
			Variant: action.Text, Size: theme.Small,
		}).Label(locales.SettingsModelDialogEditLevel(level))
		label.Children(func() {
			display.Text(c, level, display.TextProps{
				FontSize: FontCaption, Code: true, Rows: 1,
			})
		})
		overlay.Tooltip(c, label,
			locales.SettingsModelDialogClickToEdit(ReasoningLevelLabel(level)),
			overlay.TooltipProps{Placement: overlay.Bottom})
		if label.Clicked() {
			d.BeginLevelEdit(index, level)
		}

		remove := action.ActionIcon(c, lucide.X(), action.ActionIconProps{
			GlyphSize: 10, BlockSize: 18, Title: locales.SettingsModelDialogDeleteLevel(level),
		})
		if remove.Clicked() {
			d.RemoveLevel(index)
		}
	})
}

// settingsReasoningLevelInput 档位内联输入框（编辑已有项或新增）。
func (app *ChatApp) settingsReasoningLevelInput(c *ui.Context, tk *theme.Tokens, d *SettingsModelDraft) {
	input := field.Input(c, &d.LevelInput, field.InputProps{
		Variant: field.InputOutlined, Size: theme.Small,
		Placeholder: locales.SettingsModelDialogLevelPlaceholder(),
	}).Width(132)

	// 进入编辑的第一帧聚焦。用 AutoFocus 而不是 Focus：Focus 每帧都会把焦点
	// 抢回来，用户点别处切不走；AutoFocus 只在挂载那一帧给一次。
	if !d.levelEditingTracked {
		d.levelEditingTracked = true
		input.AutoFocus()
	}

	// 空值与非重复校验：重复时不提交，把红框留在原处（错误留在用户眼前）。
	duplicate := false
	value := strings.TrimSpace(d.LevelInput)
	if value != "" {
		for i, existing := range d.ReasoningLevels {
			if i != d.EditingLevelIndex && strings.EqualFold(strings.TrimSpace(existing), value) {
				duplicate = true
				break
			}
		}
	}
	if duplicate {
		input.BorderColor(tk.Error)
		overlay.Tooltip(c, input, locales.SettingsModelDialogDuplicateLevel(),
			overlay.TooltipProps{Placement: overlay.Bottom})
	}

	// Enter 提交。Esc/失焦不自动提交：Enter 是最明确的意图，
	// 而失焦提交会在用户点「保存」时与 CommitModelDialog 抢时序。
	if input.Submitted() {
		d.CommitLevelEdit()
		d.levelEditingTracked = false
	}
}

// settingsAddReasoningLevelButton chip 行尾的「+」。
//
// 尺寸与 chip 一致（26 高）：高度不同会让 Wrap 把按钮挤到下一行——
// 行内最高元素决定行高，28 的按钮与 26 的 chip 混排时剩下的 2px
// 不足以再放一个 chip，但足以把按钮自己换到新行。
func (app *ChatApp) settingsAddReasoningLevelButton(c *ui.Context, tk *theme.Tokens, d *SettingsModelDraft) {
	add := action.ActionIcon(c, lucide.Plus(), action.ActionIconProps{
		Variant: action.ActionIconOutlined, GlyphSize: 12, BlockSize: 24,
		Title: locales.SettingsModelDialogAddLevel(),
	})
	if add.Clicked() {
		d.BeginLevelEdit(len(d.ReasoningLevels), "")
	}
}

// reasoningPreset 是一组常用档位。
type reasoningPreset struct {
	Label  string
	Levels []string
}

// reasoningPresets 常用档位组合。
//
// 取值来源是原版 builtin 规则库里真实出现过的组合（按出现频次取前几组），
// 覆盖 OpenAI 三档、网关四档、Anthropic 开关两档与全档位：
// 手打档位名对普通用户太难过，这是必须的降级路径。
// 用函数而不是包级 var：预设标签是界面文案，包级 var 会在 init 时把
// 当时的界面语言固化下来。
func reasoningPresets() []reasoningPreset {
	return []reasoningPreset{
		{"low / medium / high", []string{config.ReasoningLow, config.ReasoningMedium, config.ReasoningHigh}},
		{"low / high / max", []string{config.ReasoningLow, config.ReasoningHigh, config.ReasoningMax}},
		{"none / low / medium / high / xhigh / max", []string{
			config.ReasoningNone, config.ReasoningLow, config.ReasoningMedium,
			config.ReasoningHigh, config.ReasoningXHigh, config.ReasoningMax,
		}},
		{locales.SettingsModelDialogPresetToggle(), []string{config.ReasoningNone, config.ReasoningEnabled}},
	}
}

// settingsReasoningPresetMenu 「常用档位」下拉：一键填入一组档位。
func (app *ChatApp) settingsReasoningPresetMenu(c *ui.Context, tk *theme.Tokens, d *SettingsModelDraft) {
	presets := reasoningPresets()
	open := false
	chosen := overlay.DropdownMenu(c, &open, overlay.DropdownMenuProps{
		Items: []overlay.MenuItem{
			{Key: "p0", Label: presets[0].Label},
			{Key: "p1", Label: presets[1].Label},
			{Key: "p2", Label: presets[2].Label},
			{Key: "p3", Label: presets[3].Label},
		},
	}, func(t ui.Element) {
		t.Height(24).Padding(0, 8).Radius(tk.BorderRadiusSM).Shrink(0).
			AlignItems(ui.Center).Justify(ui.Center).Gap(4).
			Cursor(ui.CursorPointer).Label(locales.SettingsModelDialogPresets())
		if t.Hovered() {
			t.Background(tk.FillTertiary)
		}
		t.Children(func() {
			display.Text(c, locales.SettingsModelDialogPresets(), display.TextProps{
				FontSize: FontCaption, Type: display.TextSecondary,
			})
			display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: 11}).TextColor(tk.TextTertiary)
		})
	})

	if chosen == "" {
		return
	}
	for i := range presets {
		if chosen == fmt.Sprintf("p%d", i) {
			d.SetLevels(presets[i].Levels)
			return
		}
	}
}

// reasoningMapSelectOptions 把映射预设转成下拉选项。
//
// 只用短名做 label：下拉宽度受半栏限制，把 JSON 示例塞进 label 会被截成
// 「thinking.adaptive · {"thinking":{"type":"adaptive"},"outp…」。
// 生成结构由字段下方的预览行展示，那里可以独占整行。
func reasoningMapSelectOptions() []field.SelectOption {
	options := make([]field.SelectOption, 0, len(model.ReasoningMapOptions))
	for _, opt := range model.ReasoningMapOptions {
		options = append(options, field.SelectOption{Value: string(opt.Value), Label: opt.Label})
	}
	return options
}

// settingsModelFooter 模型分区专属底栏：右「取消 / 保存并生效」。
// 其他分区不出现底栏（见 docs/config/settings-spec.md §11.2 第 7 条）。
//
// 不再有「测试连接」：测试入口已下放到每个模型行——一个供应商挂十几个模型时，
// 底部单按钮只能测「当前选中」那一个，既不知道测的是哪个，也没法逐个排查。
func (app *ChatApp) settingsModelFooter(c *ui.Context, tk *theme.Tokens) {
	ui.Row(c).FillWidth().Height(56).Shrink(0).Padding(0, 20).AlignItems(ui.Center).Gap(8).
		BorderWidth(1, 0, 0, 0).BorderColor(tk.BorderSecondary).Children(func() {
		ui.Spacer(c)

		if action.Button(c, locales.CommonCancel(), action.ButtonProps{Size: theme.Middle}).Clicked() {
			app.CloseSettings()
		}
		if action.Button(c, locales.SettingsModelDialogSaveAndApply(), action.ButtonProps{
			Variant: action.Primary, Size: theme.Middle,
		}).Clicked() {
			app.SaveSettings()
		}
	})
}

// renderSettingsModelDialog 模型新增/编辑弹窗。
//
// 版式重排（2026-11-20）：旧版字段标题与控件上下紧贴、上下文/输出两列没有说明、
// 三个勾选项挤成一行，读起来像一张没分组的大表单。现在按「标识 → 容量 → 能力」
// 三段组织：段标题 12px 次要色粗体，字段标签与控件同列，两个数值框各带单位说明，
// 能力开关放在带描边的行卡片里，底部操作右对齐。
func (app *ChatApp) renderSettingsModelDialog(c *ui.Context, tk *theme.Tokens) {
	d := &app.SettingsDraft.ModelDialog
	if !d.Open {
		return
	}
	// 用户没动过输入框时，每帧把 int 事实投影到浮点镜像，
	// 保证界面显示的是真实值而不是上一次的残留。
	d.syncModelDialogNumbers()
	d.beginModelDialogNumbers()

	appModal(c, &d.Open, 480, func() {
		title := locales.SettingsModelDialogAddTitle()
		if d.Editing != "" {
			title = locales.SettingsModelDialogEditTitle()
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Column(c).Gap(2).Children(func() {
				display.Text(c, title, display.TextProps{FontSize: FontTitle, Strong: true})
				display.Text(c, locales.SettingsModelDialogSubtitle(), display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
				})
			})
			ui.Spacer(c)
			if action.ActionIcon(c, lucide.X(), action.ActionIconProps{
				Size: theme.Small, Title: locales.SettingsModelDialogClose(),
			}).Clicked() {
				app.CloseModelDialog()
			}
		})

		if d.Error != "" {
			feedback.Alert(c, locales.SettingsModelDialogSaveErrorTitle(), feedback.AlertProps{
				Type:        feedback.Error,
				Variant:     feedback.Soft,
				Description: d.Error,
				Selectable:  true,
			})
		}

		// 段 1：标识
		settingsFieldLabel(c, locales.SettingsModelDialogSectionIdentity(), "")
		settingsFormField(c, locales.SettingsModelDialogModelID(),
			locales.SettingsModelDialogModelIDHint(), func() {
				field.Input(c, &d.ID, field.InputProps{
					Variant: field.InputOutlined, Size: formFieldSize, Placeholder: "deepseek-chat",
				}).FillWidth()
			})
		settingsFormField(c, locales.SettingsModelDialogDisplayName(),
			locales.SettingsModelDialogDisplayNameHint(), func() {
				field.Input(c, &d.Name, field.InputProps{
					Variant: field.InputOutlined, Size: formFieldSize, Placeholder: "DeepSeek Chat",
				}).FillWidth()
			})

		settingsDivider(c, tk)

		// 段 2：容量
		settingsFieldLabel(c, locales.SettingsModelDialogSectionCapacity(),
			locales.SettingsModelDialogCapacityHint())
		ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Start).Children(func() {
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				settingsFormField(c, locales.SettingsModelDialogContextWindow(), "tokens", func() {
					// 直接绑定浮点镜像：Changed() 置位 NumbersEdited，
					// 保存时才会把镜像写回 int（见 settings.go 的注释）。
					if field.InputNumber(c, &d.ContextValue, field.InputNumberProps{
						Variant: field.InputOutlined, Size: formFieldSize, Min: 0, Step: 1000,
					}).FillWidth().Changed() {
						d.NumbersEdited = true
					}
				})
			})
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				settingsFormField(c, locales.SettingsModelDialogMaxOutput(), "tokens", func() {
					if field.InputNumber(c, &d.OutputValue, field.InputNumberProps{
						Variant: field.InputOutlined, Size: formFieldSize, Min: 0, Step: 1000,
					}).FillWidth().Changed() {
						d.NumbersEdited = true
					}
				})
			})
		})
		d.noteModelDialogNumbers()

		settingsDivider(c, tk)

		// 段 3：能力
		settingsFieldLabel(c, locales.SettingsModelDialogSectionCapabilities(),
			locales.SettingsModelDialogCapabilitiesHint())
		ui.Column(c).FillWidth().Radius(tk.BorderRadius).Border(1, tk.BorderSecondary).
			Padding(4, 12).Children(func() {
			rows := []struct {
				label string
				value *bool
			}{
				{locales.SettingsModelDialogCapVision(), &d.Vision},
				{locales.SettingsModelDialogCapImageOutput(), &d.ImageOutput},
				{locales.SettingsModelDialogCapImageGeneration(), &d.ImageGeneration},
				{locales.SettingsModelDialogCapTools(), &d.Tools},
				{locales.SettingsModelDialogCapEmbedding(), &d.Embedding},
				{locales.SettingsModelDialogCapTranscription(), &d.Transcription},
			}
			for i, row := range rows {
				if i > 0 {
					settingsDivider(c, tk)
				}
				// 用途互斥：Kind 只能是三者之一，同时勾上会在保存时静默丢掉一个。
				// 这里勾一个就清另一个，用户看到的勾选状态与将要落盘的 kind 一致。
				before := *row.value
				ui.Row(c).FillWidth().Padding(6, 0).AlignItems(ui.Center).Children(func() {
					app.settingsCheckbox(c, row.label, row.value)
				})
				if *row.value && !before {
					switch row.value {
					case &d.Embedding:
						d.Transcription = false
					case &d.Transcription:
						d.Embedding = false
					}
				}
			}
			settingsDivider(c, tk)
			ui.Row(c).FillWidth().Padding(6, 0).AlignItems(ui.Center).Children(func() {
				// 勾选框与 chip 列表双向绑定：
				//   - 勾上：展开编辑器，用户自己填档位（不凭空造 low/medium/high）；
				//   - 取消：立刻清空 chip 列表，用户看得见档位消失，保存才写 nil。
				//
				// 旧实现取消勾选是不可见的破坏——弹窗里没渲染过档位，
				// 用户勾掉一个框之后磁盘上的四档就没了，完全无从察觉。
				before := d.Reasoning
				app.settingsCheckbox(c, locales.SettingsModelDialogCapReasoning(), &d.Reasoning)
				if before && !d.Reasoning {
					d.SetLevels(nil)
				}
			})
		})

		// 「支持思考档位」勾上之后才展开档位编辑：没勾时整段收起，
		// 避免给不支持思考的模型展示一堆空控件。
		if d.Reasoning {
			app.settingsModelReasoningEditor(c, tk, d)
		}

		settingsDivider(c, tk)
		app.settingsModelRequestOverrides(c, tk, d)

		ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
			if action.Button(c, locales.CommonCancel(), action.ButtonProps{Size: theme.Middle}).Clicked() {
				app.CloseModelDialog()
			}
			if action.Button(c, locales.CommonSave(), action.ButtonProps{
				Variant: action.Primary, Size: theme.Middle,
			}).Clicked() {
				app.CommitModelDialog()
			}
		})
	})
}

// settingsModelRequestOverrides 渲染「请求覆盖」三段：内置工具、自定义 Headers、自定义 Body。
//
// 放在模型弹窗里而不是独立页：这三项都是「某个模型怎么发请求」的一部分，
// 与上下文/能力同屏才能对照着改；而独立页会让用户在两个界面之间来回跳。
func (app *ChatApp) settingsModelRequestOverrides(c *ui.Context, tk *theme.Tokens, d *SettingsModelDraft) {
	provider := app.SettingsDraft.ProviderByID(d.Provider)
	protocol := ""
	if provider != nil {
		protocol = provider.Protocol
	}

	// 段 4：内置工具。候选按「供应商 + 模型 + 协议」现算，
	// 没有候选时整段不渲染——不给用户看点了必然 400 的选项。
	model := config.ModelSpec{
		ID:                  strings.TrimSpace(d.ID),
		Name:                strings.TrimSpace(d.Name),
		SupportsImageOutput: d.ImageOutput,
	}
	if suggested := config.SuggestBuiltinTools(d.Provider, model, protocol); len(suggested) > 0 {
		settingsFieldLabel(c, locales.SettingsModelDialogBuiltinTools(),
			locales.SettingsModelDialogBuiltinToolsHint())
		ui.Column(c).FillWidth().Radius(tk.BorderRadius).Border(1, tk.BorderSecondary).
			Padding(4, 12).Children(func() {
			for i, spec := range suggested {
				if i > 0 {
					settingsDivider(c, tk)
				}
				ui.Row(c).FillWidth().Padding(6, 0).AlignItems(ui.Center).Children(func() {
					checked := containsStringFold(d.BuiltinTools, spec.Type)
					app.settingsCheckbox(c, spec.Label, &checked)
					if checked != containsStringFold(d.BuiltinTools, spec.Type) {
						d.BuiltinTools = toggleString(d.BuiltinTools, spec.Type, checked)
					}
				})
				display.Text(c, spec.Hint, display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption, Rows: 2,
				})
			}
			// 已存但不在候选里的条目：只提示，不静默丢弃。
			// 规则升级或模型改名后它们本来就不再生效（见 EffectiveBuiltinTools），
			// 但用户有权知道自己勾过什么。
			if stale := staleBuiltinTools(d.BuiltinTools, suggested); len(stale) > 0 {
				display.Text(c, locales.SettingsModelDialogStaleTools(
					strings.Join(stale, locales.SettingsModelDialogListSeparator())), display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption, Rows: 2,
				})
			}
		})
		settingsDivider(c, tk)
	}

	// 段 5：自定义 Headers。
	settingsFieldLabel(c, locales.SettingsModelDialogCustomHeaders(),
		locales.SettingsModelDialogCustomHeadersHint())
	// 删除延迟到循环之后：在 range 体内删元素时，range 的长度在循环开始时
	// 就已固定，下一轮会读到已不存在的下标（线上崩溃：index out of range）。
	removeHeaderAt := -1
	for i := range d.CustomHeaders {
		row := &d.CustomHeaders[i]
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.End).Children(func() {
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				settingsFormField(c, locales.SettingsModelDialogHeaderName(),
					locales.SettingsModelDialogHeaderNameHint(), func() {
						field.Input(c, &row.Name, field.InputProps{
							Variant: field.InputOutlined, Size: formFieldSize, Placeholder: "X-Tenant",
						}).FillWidth()
					})
			})
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				settingsFormField(c, locales.SettingsModelDialogHeaderValue(), "", func() {
					field.Input(c, &row.Value, field.InputProps{
						Variant: field.InputOutlined, Size: formFieldSize, Placeholder: "acme",
					}).FillWidth()
				})
			})
			if action.ActionIcon(c, lucide.Trash2(), action.ActionIconProps{
				Size: theme.Small, Title: locales.SettingsModelDialogDeleteHeader(),
			}).Clicked() {
				removeHeaderAt = i
			}
		})
	}
	if removeHeaderAt >= 0 {
		d.CustomHeaders = append(d.CustomHeaders[:removeHeaderAt], d.CustomHeaders[removeHeaderAt+1:]...)
	}
	if action.Button(c, locales.SettingsModelDialogAddHeader(), action.ButtonProps{Size: theme.Small}).Clicked() {
		d.CustomHeaders = append(d.CustomHeaders, config.CustomHeader{})
	}

	settingsDivider(c, tk)

	// 段 6：自定义 Body。
	settingsFieldLabel(c, locales.SettingsModelDialogCustomBody(),
		locales.SettingsModelDialogCustomBodyHint())
	// 同上：删除延迟到循环之后。BodyDraft 与 CustomBody 必须同步删，
	// 否则下标会错位到别的行。
	// 先把两份切片对齐成等长：BodyDraft 是 RawMessage 的文本镜像，
	// 两者错位会让输入框显示到别的行上去。多出来的 draft 直接截断
	// （它没有对应的 CustomBody，保存时本来就会被丢弃）。
	if len(d.BodyDraft) > len(d.CustomBody) {
		d.BodyDraft = d.BodyDraft[:len(d.CustomBody)]
	}
	for len(d.BodyDraft) < len(d.CustomBody) {
		d.BodyDraft = append(d.BodyDraft, "")
	}

	removeBodyAt := -1
	for i := range d.CustomBody {
		item := &d.CustomBody[i]
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.End).Children(func() {
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				settingsFormField(c, "Body Key", "", func() {
					field.Input(c, &item.Key, field.InputProps{
						Variant: field.InputOutlined, Size: formFieldSize, Placeholder: "reasoning",
					}).FillWidth()
				})
				settingsFormField(c, locales.SettingsModelDialogBodyValue(), "", func() {
					// 文本先落到 BodyDraft，校验通过才写回 RawMessage：
					// 边输边解析会让用户删到一半的 JSON 立刻变成「非法」。
					if field.Input(c, &d.BodyDraft[i], field.InputProps{
						Variant: field.InputOutlined, Size: formFieldSize,
						Placeholder: `{"effort":"max"}`,
					}).FillWidth().Changed() {
						if json.Valid([]byte(strings.TrimSpace(d.BodyDraft[i]))) {
							item.Value = json.RawMessage(strings.TrimSpace(d.BodyDraft[i]))
						}
					}
				})
			})
			if action.ActionIcon(c, lucide.Trash2(), action.ActionIconProps{
				Size: theme.Small, Title: locales.SettingsModelDialogDeleteBodyField(),
			}).Clicked() {
				removeBodyAt = i
			}
		})
		if i < len(d.BodyDraft) && strings.TrimSpace(d.BodyDraft[i]) != "" &&
			!json.Valid([]byte(strings.TrimSpace(d.BodyDraft[i]))) {
			display.Text(c, locales.SettingsModelDialogInvalidJSON(), display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
			})
		}
	}
	if removeBodyAt >= 0 {
		d.CustomBody = append(d.CustomBody[:removeBodyAt], d.CustomBody[removeBodyAt+1:]...)
		// BodyDraft 可能与 CustomBody 等长或更短（渲染时才补齐），
		// 只在长度够时同步删，避免另一处越界。
		if removeBodyAt < len(d.BodyDraft) {
			d.BodyDraft = append(d.BodyDraft[:removeBodyAt], d.BodyDraft[removeBodyAt+1:]...)
		}
	}
	if action.Button(c, locales.SettingsModelDialogAddBodyField(), action.ButtonProps{Size: theme.Small}).Clicked() {
		d.CustomBody = append(d.CustomBody, config.CustomBody{})
		d.BodyDraft = append(d.BodyDraft, "")
	}

	// 保护键提示：说清楚哪些字段改了也不会生效，省得用户以为功能坏了。
	if keys := config.ProtectedCustomBodyKeys(protocol); len(keys) > 0 {
		display.Text(c, locales.SettingsModelDialogProtectedKeys(strings.Join(keys, " / ")), display.TextProps{
			Type: display.TextSecondary, FontSize: FontCaption, Rows: 2,
		})
	}
}

// containsString 判断字符串切片是否含目标值（大小写不敏感）。
func containsStringFold(list []string, want string) bool {
	for _, item := range list {
		if strings.EqualFold(item, want) {
			return true
		}
	}
	return false
}

// toggleString 按勾选状态增删条目。
func toggleString(list []string, item string, checked bool) []string {
	if checked {
		if containsStringFold(list, item) {
			return list
		}
		return append(list, item)
	}
	out := make([]string, 0, len(list))
	for _, existing := range list {
		if strings.EqualFold(existing, item) {
			continue
		}
		out = append(out, existing)
	}
	return out
}

// staleBuiltinTools 返回已勾选但不在当前候选里的条目。
func staleBuiltinTools(selected []string, suggested []config.BuiltinToolSpec) []string {
	var out []string
	for _, toolType := range selected {
		kept := false
		for _, spec := range suggested {
			if spec.Type == toolType {
				kept = true
				break
			}
		}
		if !kept {
			out = append(out, config.BuiltinToolLabel(toolType))
		}
	}
	return out
}
