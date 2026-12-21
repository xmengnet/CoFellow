package ui

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/plugin"
	"liyp.cc/cofellow/internal/skills"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// 商店列表几何：内容列上限、卡片内边距与图标尺寸，对齐原版视觉比例。
const (
	pluginStoreContentWidth float32 = 1000
	pluginCardIconSize      float32 = 40
	pluginRowHeight         float32 = 64
)

// renderPluginStoreMainView 渲染插件市场主视图。
//
// 布局对齐原版：标题、动作栏、分段、搜索、列表全部落在同一条居中内容列内，
// 不再让顶栏/提示条横跨整个窗口宽度。
func (app *ChatApp) renderPluginStoreMainView(c *ui.Context) {
	app.InitPluginStore()
	tk := themeutil.Of(c)

	// 页面底色跟随会话列 / 侧栏（BgContainer），不要再铺 BgLayout。
	ui.Column(c).Fill().Background(tk.BgContainer).Children(func() {
		scroll := ui.Scroll(c).Vertical().Fill()
		scroll.Children(func() {
			ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(24, 24, 32, 24).Children(func() {
				ui.Column(c).FillWidth().MaxWidth(pluginStoreContentWidth).Gap(16).Children(func() {
					app.renderPluginStoreHeader(c)

					if app.PluginStoreState.StatusNotice != "" {
						app.renderPluginStoreNotice(c)
					}

					switch app.PluginStoreState.ViewMode {
					case PluginViewDetail:
						app.renderPluginDetailView(c)
					case PluginViewImport:
						app.renderPluginImportView(c)
					case PluginViewManage:
						app.renderPluginManageView(c)
					default:
						app.renderPluginListView(c)
					}
				})
			})
		})
	})

	// 弹窗挂在滚动容器之外：它们是 overlay 层，不该受内容区滚动影响。
	app.renderMarketplaceSourcesModal(c)
	app.renderAddMarketModal(c)
}

// renderPluginStoreHeader 标题与动作栏（在内容列内，与列表同轴）。
func (app *ChatApp) renderPluginStoreHeader(c *ui.Context) {
	tk := themeutil.Of(c)
	inStore := app.PluginStoreState.ViewMode == PluginViewStore ||
		app.PluginStoreState.ViewMode == PluginViewImport

	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		// 返回按钮只在详情/管理/导入页出现，商店列表页直接显示标题
		if !inStore {
			back := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
				Variant: action.Text, Size: theme.Small,
			}).Justify(ui.Start).Label("Back to store")
			back.Children(func() {
				display.Icon(c, lucide.ChevronLeft(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextSecondary)
				display.Text(c, locales.ShellPluginMarket(), display.TextProps{FontSize: FontBody, Type: display.TextSecondary})
			})
			if back.Clicked() {
				app.PluginStoreState.ViewMode = PluginViewStore
			}
		} else {
			display.Text(c, locales.ShellPluginMarket(), display.TextProps{FontSize: FontPage, Strong: true})
		}

		ui.Spacer(c)

		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			// 刷新：重新从磁盘装载真实市场目录
			app.pluginHeaderIconButton(c, lucide.RefreshCw(), locales.PluginStoreRefreshCatalog(), func() {
				if len(app.PluginStoreState.Catalogs) == 0 {
					// 本地没有任何目录快照：去公开源拉
					app.FetchCatalogs()
					return
				}
				app.ReloadCatalogs()
				official := 0
				if catalog := app.PluginStoreState.officialCatalog(); catalog != nil {
					official = len(catalog.Plugins)
				}
				if official == 0 {
					app.flashError(locales.PluginStoreOfficialCatalogMissingNoEntries())
					return
				}
				app.flashSuccess(locales.PluginStoreCatalogRefreshed(),
					locales.PluginStoreMarketSummary(len(app.PluginStoreState.Catalogs), official))
			})

			// 市场源：管理当前接入的市场（查看 / 单独刷新 / 删除）
			if app.pluginHeaderTextButton(c, locales.PluginStoreSources(), nil, false).Clicked() {
				app.PluginStoreState.SourcesOpen = !app.PluginStoreState.SourcesOpen
			}

			// 添加：创建插件（走 plugin-creator 技能）或接入新的市场源
			app.renderAddMenu(c)

			// 插件管理：高对比强调按钮
			if app.pluginHeaderTextButton(c, locales.PluginStoreManage(), nil, true).Clicked() {
				app.PluginStoreState.ViewMode = PluginViewManage
			}
		})
	})
}

// renderAddMenu 顶栏「添加」菜单：两项，都是用户真正会做的动作。
//
// 这里不放「刷新目录 / 打开目录」之类的维护动作——那些属于「市场源」弹窗；
// 也不再提供「直接添加某个插件」：插件只能从已接入的市场里安装。
func (app *ChatApp) renderAddMenu(c *ui.Context) {
	tk := themeutil.Of(c)

	chosen := overlay.DropdownMenu(c, &app.PluginStoreState.AddMenuOpen,
		overlay.DropdownMenuProps{Items: []overlay.MenuItem{
			{Key: "create", Label: locales.PluginStoreCreatePlugin(), Icon: lucide.WandSparkles()},
			{Key: "add-market", Label: locales.PluginStoreAddMarket(), Icon: lucide.Plus()},
		}},
		func(t ui.Element) {
			btn := action.StyleButton(c, t, "", action.ButtonProps{
				Variant: action.Filled, Size: theme.Middle,
			}).Label("Plugin sources menu")
			btn.Children(func() {
				display.Text(c, locales.CommonAdd(), display.TextProps{FontSize: FontBody})
				display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: 12}).TextColor(tk.TextTertiary)
			})
		})

	switch chosen {
	case "create":
		app.OpenPluginCreator()
	case "add-market":
		app.OpenAddMarketModal()
	}
}

// renderMarketplaceSourcesModal 市场源弹窗：列出当前接入的市场，逐行可刷新/删除。
//
// 对齐原版「市场源」浮层：只回答「我从哪些地方取插件」，
// 不混入插件安装态（那是「插件管理」的职责）。
func (app *ChatApp) renderMarketplaceSourcesModal(c *ui.Context) {
	if !app.PluginStoreState.SourcesOpen {
		return
	}
	tk := themeutil.Of(c)

	appModal(c, &app.PluginStoreState.SourcesOpen, 520, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			display.Text(c, locales.PluginStoreSources(), display.TextProps{FontSize: FontTitle, Strong: true})
			closeBtn := iconButton(c, lucide.X(), iconButtonProps{
				Label: locales.PluginStoreCloseSources(), Tip: locales.CommonClose(), Size: iconBtnSmall,
			})
			if closeBtn.Clicked() {
				app.PluginStoreState.SourcesOpen = false
			}
		})

		sources := app.MarketplaceSources()
		if len(sources) == 0 {
			display.Text(c, locales.PluginStoreNoSources(), display.TextProps{
				Type: display.TextSecondary, FontSize: FontSmall,
			})
			return
		}

		ui.Column(c).FillWidth().Gap(2).Children(func() {
			for _, src := range sources {
				app.renderMarketplaceSourceRow(c, tk, src)
			}
		})
	})
}

// renderMarketplaceSourceRow 市场源一行：名称 / 插件数 · 更新时间 / 刷新 / 删除。
func (app *ChatApp) renderMarketplaceSourceRow(c *ui.Context, tk *theme.Tokens, src MarketplaceSourceItem) {
	ui.Row(c).FillWidth().MinHeight(60).Padding(8, 0).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(12).Children(func() {
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(4).Children(func() {
			display.Text(c, src.Name, display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
			display.Text(c, marketplaceSourceSubtitle(src), display.TextProps{
				Type: display.TextSecondary, FontSize: FontSmall, Rows: 1,
			})
		})

		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(4).Children(func() {
			if app.PluginStoreState.RefreshingSource == src.ID {
				display.Text(c, locales.PluginStoreRefreshing(), display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})
			} else if btn := iconButton(c, lucide.RefreshCw(), iconButtonProps{
				Label: "Refresh source " + src.ID, Tip: locales.PluginStoreRefreshThisSource(), Size: iconBtnSmall,
			}); btn.Clicked() {
				app.RefreshMarketplaceSource(src.ID)
			}

			// 官方内置源不可删除：删掉就没有任何插件可装了。
			if src.Removable {
				if btn := iconButton(c, lucide.Trash2(), iconButtonProps{
					Label: "Remove source " + src.ID, Tip: locales.PluginStoreRemoveThisSource(),
					Size: iconBtnSmall, Danger: true,
				}); btn.Clicked() {
					app.RemoveMarketplaceSource(src.ID)
				}
			}
		})
	})
}

// marketplaceSourceSubtitle 拼「N 个插件 · 更新于 …」。
func marketplaceSourceSubtitle(src MarketplaceSourceItem) string {
	parts := []string{locales.PluginStorePluginCount(src.PluginCount)}
	if ts := strings.TrimSpace(src.LastUpdated); ts != "" {
		parts = append(parts, locales.PluginStoreUpdatedAt(formatMarketplaceTime(ts)))
	}
	return strings.Join(parts, " · ")
}

// formatMarketplaceTime 把 RFC3339 时间转成本地可读形式；解析失败时原样返回。
func formatMarketplaceTime(ts string) string {
	if t, err := time.Parse(time.RFC3339, ts); err == nil {
		return t.Local().Format("2006/01/02 15:04:05")
	}
	return ts
}

// renderAddMarketModal 「添加插件市场」弹窗：输入地址 + id（可留空）+ 首次拉取校验。
func (app *ChatApp) renderAddMarketModal(c *ui.Context) {
	if !app.PluginStoreState.AddMarketOpen {
		return
	}
	tk := themeutil.Of(c)
	state := &app.PluginStoreState

	appModal(c, &state.AddMarketOpen, 460, func() {
		display.Text(c, locales.PluginStoreAddMarket(), display.TextProps{FontSize: FontTitle, Strong: true})
		display.Text(c, locales.PluginStoreAddMarketHint(),
			display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})

		address := ui.TextInput(c, &state.AddMarketURL).FillWidth().Height(36).
			Padding(0, 10).Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).
			Border(1, tk.Border).Placeholder(locales.PluginStoreAddressPlaceholder()).AutoFocus()

		idInput := ui.TextInput(c, &state.AddMarketID).FillWidth().Height(36).
			Padding(0, 10).Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).
			Border(1, tk.Border).Placeholder(locales.PluginStoreMarketIDPlaceholder())

		if state.AddMarketError != "" {
			display.Text(c, state.AddMarketError, display.TextProps{
				Type: display.TextDanger, FontSize: FontSmall,
			})
		}

		submit := func() {
			if state.AddMarketBusy {
				return
			}
			app.SubmitAddMarket()
		}
		if address.Submitted() || idInput.Submitted() {
			submit()
		}

		ui.Row(c).FillWidth().Justify(ui.End).Gap(10).Children(func() {
			if action.Button(c, locales.CommonCancel(), action.ButtonProps{Variant: action.Default}).Clicked() {
				app.CloseAddMarketModal()
			}
			label := locales.CommonAdd()
			if state.AddMarketBusy {
				label = locales.PluginStoreReading()
			}
			if action.Button(c, label, action.ButtonProps{Variant: action.Primary}).Clicked() {
				submit()
			}
		})
	})
}

// OpenPluginCreator 通过 plugin-creator 技能进入「创建插件」草稿会话。
//
// 与技能页的「新建技能」同构：先确认技能真实存在（否则预填的 $plugin-creator
// 会被当普通文本发给模型），再开一个草稿会话把命令填进输入框。
func (app *ChatApp) OpenPluginCreator() {
	if app == nil {
		return
	}
	if !app.skillAvailable("plugin-creator") {
		app.toast(feedback.ToastWarning, locales.PluginStorePluginCreatorDisabled(),
			locales.PluginStoreEnablePluginCreatorHint())
		return
	}
	app.CloseSettings()
	app.NewTask()
	app.Input = "$plugin-creator "
	app.pendingCaret = len(app.Input)
	app.pendingCaretSet = true
	app.StatusMessage = locales.PluginStoreCreatingPluginStatus()
	app.toast(feedback.ToastInfo, locales.PluginStoreCreatorDraftOpened(), locales.PluginStoreCreatorDraftHint())
}

// pluginHeaderIconButton 顶栏方形图标按钮。
func (app *ChatApp) pluginHeaderIconButton(c *ui.Context, icon *ui.SVG, title string, onClick func()) {
	btn := action.ActionIcon(c, icon, action.ActionIconProps{
		Variant: action.ActionIconFilled, Size: theme.Middle, Title: title,
	})
	if btn.Clicked() {
		onClick()
	}
}

// pluginHeaderTextButton 顶栏文字按钮；emphasis 为真时使用主色强调填充。
func (app *ChatApp) pluginHeaderTextButton(c *ui.Context, label string, icon *ui.SVG, emphasis bool) ui.Element {
	tk := themeutil.Of(c)

	variant := action.Filled
	color := tk.Text
	if emphasis {
		variant = action.Primary
		color = tk.PrimaryForeground
	}
	btn := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
		Variant: variant, Size: theme.Middle,
	}).Label(label)

	btn.Children(func() {
		// 前景色必须显式设置：emphasis 用主色前景，否则深色主题下
		// Primary(近白) 底 + 默认近白字 = 只剩一个纯色块（曾出现黑块/白块）。
		display.Text(c, label, display.TextProps{FontSize: FontBody}).TextColor(color)
		if icon != nil {
			display.Icon(c, icon, display.IconProps{Size: display.IconSmall}).TextColor(color)
		}
	})
	return btn
}

// renderPluginStoreNotice 操作结果提示条（内容列内的轻量单行，不横跨窗口）。
func (app *ChatApp) renderPluginStoreNotice(c *ui.Context) {
	tk := themeutil.Of(c)

	icon := lucide.Info()
	iconColor := tk.TextTertiary
	if app.PluginStoreState.NoticeIsError {
		icon = lucide.AlertCircle()
		iconColor = tk.Error
	}

	ui.Row(c).FillWidth().Padding(6, 10).Radius(tk.BorderRadius).
		Background(tk.FillTertiary).AlignItems(ui.Center).Gap(8).Children(func() {
		display.Icon(c, icon, display.IconProps{Size: 13}).TextColor(iconColor)
		display.Text(c, app.PluginStoreState.StatusNotice, display.TextProps{
			FontSize: FontSmall, Type: display.TextSecondary, Rows: 2,
		})
		ui.Spacer(c)
		closeBtn := iconButton(c, lucide.X(), iconButtonProps{
			Label: "Dismiss notice", Tip: locales.PluginStoreDismissNotice(), Size: iconBtnSmall,
		})
		if closeBtn.Clicked() {
			app.PluginStoreState.StatusNotice = ""
		}
	})
}

// renderPluginListView 商店列表：搜索 + 分类分组双列卡片。
//
// 不再有「公开 / 社区 / 个人」分段：CoFellow 只接自有市场与用户显式添加的源，
// 分段只会把同一份目录切碎。现在是一个列表，官方内置与用户来源按类别混排。
func (app *ChatApp) renderPluginListView(c *ui.Context) {

	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
		ui.Spacer(c)
		ui.Column(c).Width(300).Children(func() {
			field.Input(c, &app.PluginStoreState.SearchQuery, field.InputProps{
				Variant:     field.InputFilled,
				Size:        formFieldSize,
				Placeholder: locales.PluginStoreSearchPlugins(),
				Prefix:      lucide.Search(),
			})
		})
	})

	app.renderCategoryFilter(c)
	app.renderIncompatibleNotice(c)

	sections := app.PluginStoreState.GroupedPlugins()
	if len(sections) == 0 {
		// 区分「没装市场目录」与「搜索没命中」：前者给出可执行的下一步。
		if diagnostic := app.PluginStoreState.CatalogDiagnostic(); diagnostic != "" {
			app.renderPluginCatalogMissing(c, diagnostic)
		} else {
			app.renderPluginStoreEmpty(c, locales.PluginStoreNoMatchingPlugins())
		}
		return
	}

	for i, section := range sections {
		if i > 0 {
			layout.Divider(c, layout.DividerProps{})
		}
		app.renderPluginSection(c, section)
	}
}

// renderCategoryFilter 分类筛选 chips。
//
// 只渲染目录里真实出现过的分类（见 AvailableCategories）；真实官方目录有 18 个，
// 默认只展示前 pluginCategoryChipLimit 个 + 「更多」，避免筛选器占掉半屏。
// 当前选中的分类即使在折叠区里也一定要显示，否则用户看不到自己筛了什么。
func (app *ChatApp) renderCategoryFilter(c *ui.Context) {
	state := &app.PluginStoreState
	available := state.AvailableCategories()
	if len(available) <= 1 {
		return
	}

	selected := strings.TrimSpace(state.CategoryFilter)
	limit := pluginCategoryChipLimit
	if state.CategoryExpanded || limit >= len(available) {
		limit = len(available)
	}

	shown := available[:limit]
	// 选中的分类被折叠时补到可见集合里（追加在末尾，保持原顺序不乱）。
	if selected != "" && !containsString(shown, selected) && containsString(available, selected) {
		shown = append(shown, selected)
	}

	app.renderCategoryChips(c, shown, selected)

	if limit < len(available) {
		label := locales.PluginStoreMoreCategories(len(available) - limit)
		if state.CategoryExpanded {
			label = locales.PluginStoreCollapseCategories()
		}
		if app.pluginSmallButton(c, label, "Toggle categories").Clicked() {
			state.CategoryExpanded = !state.CategoryExpanded
		}
	}
}

// renderCategoryChips 画一行分类胶囊。
func (app *ChatApp) renderCategoryChips(c *ui.Context, categories []string, selected string) {
	state := &app.PluginStoreState
	tk := themeutil.Of(c)

	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
		for _, category := range categories {
			key := category
			label := pluginCategoryLabel(key)
			active := selected == key

			btn := action.StyleButton(c, ui.ButtonBase(c), label, action.ButtonProps{
				Variant: action.Filled, Size: theme.Small,
			}).Label("Category " + label)
			if active {
				// 选中态必须明显：只靠 hover 区分不了「当前筛选」和「鼠标在这里」。
				btn.Background(tk.FillTertiary).Border(1, tk.Primary)
			}
			if btn.Clicked() {
				state.CategoryFilter = key
			}
		}
	})
}

// containsString 判断切片是否含某值（分类列表去重时用）。
func containsString(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

// renderIncompatibleNotice 说明被隐藏的强耦合条目，并允许用户临时查看。
//
// 默认隐藏是为了消除「能安装、装上无效」；保留开关是为了透明——用户知道
// 这些条目存在，也能看到具体原因，而不是以为商店漏了插件。
func (app *ChatApp) renderIncompatibleNotice(c *ui.Context) {
	state := &app.PluginStoreState
	hidden := state.HiddenIncompatibleCount()
	if hidden == 0 && !state.ShowIncompatible {
		return
	}

	label := locales.PluginStoreHiddenIncompatible(hidden)
	if state.ShowIncompatible {
		label = locales.PluginStoreIncompatibleShown()
	}

	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		display.Text(c, label, display.TextProps{
			Type: display.TextSecondary, FontSize: FontSmall, Rows: 1,
		})
		ui.Spacer(c)
		buttonLabel := locales.PluginStoreShowIncompatible()
		if state.ShowIncompatible {
			buttonLabel = locales.PluginStoreHideIncompatible()
		}
		if app.pluginSmallButton(c, buttonLabel, buttonLabel).Clicked() {
			state.ShowIncompatible = !state.ShowIncompatible
		}
	})
}

// renderPluginSection 渲染单个分类区块（标题 + 卡片 + 显示更多 + 收起）。
//
// 「推荐」分组用大卡片，其余分组用紧凑双列行：首屏要像商店，往下又要能
// 一屏扫过更多条目，两种密度共存比统一成一种更实用。
func (app *ChatApp) renderPluginSection(c *ui.Context, section PluginSection) {
	ui.Column(c).FillWidth().Gap(10).Children(func() {
		app.renderSectionHeader(c, section)

		if !section.Collapsed {
			if section.Name == PluginSectionFeatured {
				for _, item := range section.Items {
					app.renderFeaturedRow(c, item)
				}
			} else {
				for i := 0; i < len(section.Items); i += 2 {
					left := section.Items[i]
					var right *sourcedEntry
					if i+1 < len(section.Items) {
						right = &section.Items[i+1]
					}

					ui.Row(c).FillWidth().Gap(8).Children(func() {
						app.renderPluginRow(c, left)
						if right != nil {
							app.renderPluginRow(c, *right)
						} else {
							ui.Box(c).Grow(1).Basis(0)
						}
					})
				}
			}
		}

		app.renderSectionFooter(c, section)
	})
}

// renderSectionHeader 区块标题与分割线：标题带真实总数，而不是当前渲染窗口的条数。
func (app *ChatApp) renderSectionHeader(c *ui.Context, section PluginSection) {
	ui.Column(c).FillWidth().Gap(8).Children(func() {
		ui.Row(c).AlignItems(ui.Baseline).Gap(6).Children(func() {
			display.Text(c, pluginSectionLabel(section.Name), display.TextProps{FontSize: FontTitle, Strong: true})
			display.Text(c, fmt.Sprintf("%d", section.Total), display.TextProps{
				Type: display.TextSecondary, FontSize: FontBody,
			})
		})
		layout.Divider(c, layout.DividerProps{})
	})
}

// renderSectionFooter 底部操作行：「显示更多（还剩 N）」+ 收起/展开。
func (app *ChatApp) renderSectionFooter(c *ui.Context, section PluginSection) {
	name := section.Name
	label := pluginSectionLabel(name)
	collapseLabel := locales.CommonLess()
	if section.Collapsed {
		collapseLabel = locales.CommonExpand()
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		if !section.Collapsed && section.HasMore {
			remaining := section.Total - len(section.Items)
			more := action.StyleButton(c, ui.ButtonBase(c),
				locales.PluginStoreShowMoreRemaining(remaining), action.ButtonProps{
					Variant: action.Filled, Size: theme.Small,
				}).Label("Show more " + label)
			if more.Clicked() {
				app.PluginStoreState.ShowMoreSection(name)
			}
		}

		toggle := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
			Variant: action.Text, Size: theme.Small,
		}).Label("Toggle section " + label)
		toggle.Children(func() {
			display.Text(c, collapseLabel, display.TextProps{FontSize: FontBody, Type: display.TextSecondary})
		})
		if toggle.Clicked() {
			app.PluginStoreState.ToggleSection(name)
		}
		ui.Spacer(c)
	})
}

// renderFeaturedRow 推荐位大卡片：64px 图标 + 名称/版本 + 两行描述 + 标签 + 主操作按钮。
//
// 推荐位是用户第一眼看到的东西，只画一行紧凑行会让「推荐」失去意义；
// 这里给描述两行空间，并把标签露出来帮助判断是否相关。
func (app *ChatApp) renderFeaturedRow(c *ui.Context, item sourcedEntry) {
	entry := item.Entry
	tk := themeutil.Of(c)
	installed, isInstalled := app.installedState(entry, item.Marketplace)

	card := ui.ButtonBase(c).FillWidth().Padding(14).Radius(tk.BorderRadius).
		AlignItems(ui.Start).Gap(14).Cursor(ui.CursorPointer).
		Label("Featured " + displayNameOf(entry))
	if card.Hovered() {
		card.Background(tk.FillTertiary)
	} else {
		card.Background(tk.FillSecondary)
	}

	card.Children(func() {
		app.renderPluginIcon(c, entry, 64, 14, 30)

		ui.Column(c).Grow(1).MinWidth(0).Gap(6).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				display.Text(c, displayNameOf(entry), display.TextProps{
					FontSize: FontTitle, Strong: true, Rows: 1,
				})
				if entry.Version != "" {
					display.Tag(c, entry.Version, display.TagProps{
						Size: theme.Small, Variant: display.TagBorderless,
					})
				}
			})
			if desc := strings.TrimSpace(entry.Description); desc != "" {
				display.Text(c, desc, display.TextProps{
					FontSize: FontBody, Type: display.TextSecondary, Rows: 2,
				})
			}
			if tags := visibleTags(entry, 4); len(tags) > 0 {
				ui.Row(c).Gap(6).Wrap().Children(func() {
					for _, tag := range tags {
						display.Tag(c, tag, display.TagProps{
							Size: theme.Small, Variant: display.TagBorderless,
						})
					}
				})
			}
		})

		ui.Column(c).Shrink(0).Justify(ui.Center).Children(func() {
			switch {
			case item.Incompatible:
				display.Tag(c, locales.PluginStoreUnavailable(), display.TagProps{
					Size: theme.Small, Color: display.TagWarning, Variant: display.TagBorderless,
				})
			case isInstalled:
				if entryUpdateAvailable(entry, installed) {
					if app.pluginSmallButton(c, locales.SettingsPluginsUpdate(), "Update "+displayNameOf(entry)).Clicked() {
						app.UpdatePlugin(entry)
					}
				} else if app.pluginSmallButton(c, locales.CommonOpen(), "Open "+displayNameOf(entry)).Clicked() {
					app.openPluginSurface(entry)
				}
			default:
				if app.pluginSmallButton(c, locales.PluginStoreInstall(), "Install "+displayNameOf(entry)).Clicked() {
					app.InstallPlugin(entry)
				}
			}
		})
	})

	if card.Clicked() {
		app.OpenPluginDetail(entry)
	}
}

// visibleTags 返回要展示的标签（去空、去重、截断）。
func visibleTags(entry plugin.MarketplaceEntry, limit int) []string {
	seen := make(map[string]bool, len(entry.Tags))
	out := make([]string, 0, min(len(entry.Tags), limit))
	for _, tag := range entry.Tags {
		tag = strings.TrimSpace(tag)
		if tag == "" || seen[tag] {
			continue
		}
		seen[tag] = true
		out = append(out, tag)
		if len(out) >= limit {
			break
		}
	}
	return out
}

// renderPluginRow 渲染一条插件行：图标 + 名称/描述 + 安装/打开 + 开关。
func (app *ChatApp) renderPluginRow(c *ui.Context, item sourcedEntry) {
	entry := item.Entry
	tk := themeutil.Of(c)
	// 内置插件（目录里有 cachePath）本来就在本地可用，视作已安装；
	// 只有真正没落盘、也没安装记录的条目才显示「安装」。
	installed, isInstalled := app.installedState(entry, item.Marketplace)

	row := ui.ButtonBase(c).Grow(1).Basis(0).Height(pluginRowHeight).
		Padding(0, 10).Radius(10).AlignItems(ui.Center).Gap(10).
		Cursor(ui.CursorPointer).Label("Plugin " + displayNameOf(entry))
	if row.Hovered() {
		row.Background(tk.FillTertiary)
	}

	row.Children(func() {
		app.renderPluginIconBadge(c, entry)

		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				display.Text(c, displayNameOf(entry), display.TextProps{FontSize: FontBody, Rows: 1})
				if item.Incompatible {
					// 「不可用」是事实而非建议：条目在这个运行时里没有执行底座，
					// 装上只会得到空投影，所以不给安装入口。
					display.Tag(c, locales.PluginStoreUnavailable(), display.TagProps{
						Size: theme.Small, Color: display.TagWarning, Variant: display.TagBorderless,
					})
				}
			})
			// 描述统一单行截断：真实目录的描述是长段英文，多行会把行高撑乱。
			display.Text(c, entry.Description, display.TextProps{
				Type: display.TextSecondary, FontSize: FontSmall, Rows: 1,
			})
		})

		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
			switch {
			case app.PluginStoreState.InstallingID == entry.Name:
				label := locales.PluginStoreInstallingShort()
				if app.PluginStoreState.UpdatingID == entry.Name {
					label = locales.PluginStoreUpdatingShort()
				}
				display.Text(c, label, display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})

			case item.Incompatible:
				// 已装上的历史条目留一个卸载出口；开关与更新都没有意义。
				if isInstalled {
					if app.pluginSmallButton(c, locales.SettingsPluginsUninstall(), "Uninstall "+displayNameOf(entry)).Clicked() {
						app.UninstallPlugin(installed.ID)
					}
				}

			case isInstalled:
				if entryUpdateAvailable(entry, installed) {
					if app.pluginSmallButton(c, locales.SettingsPluginsUpdate(), "Update "+displayNameOf(entry)).Clicked() {
						app.UpdatePlugin(entry)
					}
				}
				if openable(entry) && installed.Enabled {
					if app.pluginSmallButton(c, locales.CommonOpen(), "Open "+displayNameOf(entry)).Clicked() {
						app.openPluginSurface(entry)
					}
				}
				on := installed.Enabled
				sw := choice.Switch(c, &on, choice.SwitchProps{Size: theme.Middle})
				sw.Label("Toggle " + displayNameOf(entry))
				if sw.Changed() || on != installed.Enabled {
					app.TogglePluginEnable(installed.ID)
				}

			default:
				if app.pluginSmallButton(c, locales.PluginStoreInstall(), "Install "+displayNameOf(entry)).Clicked() {
					app.InstallPlugin(entry)
				}
			}
		})
	})

	if row.Clicked() {
		app.OpenPluginDetail(entry)
	}
}

// openPluginSurface 「打开」插件：进入详情页查看它真实提供的能力。
//
// 原版的界面面板由 Electron 宿主渲染（ui.surfaces 指向 web 组件），纯 Go 自绘端
// 无法承载；这里直接跳到详情页，让用户看到该插件实际注册的技能与 MCP 工具。
func (app *ChatApp) openPluginSurface(entry plugin.MarketplaceEntry) {
	app.OpenPluginDetail(entry)
}

// pluginSmallButton 行内小胶囊按钮（与强调按钮共用前景色修正）。
func (app *ChatApp) pluginSmallButton(c *ui.Context, label, accessibilityLabel string) ui.Element {
	return action.StyleButton(c, ui.ButtonBase(c), label, action.ButtonProps{
		Variant: action.Filled, Size: theme.Small,
	}).Label(accessibilityLabel)
}

// renderPluginCatalogMissing 没有任何市场目录时的空态：解释原因 + 一键拉取。
func (app *ChatApp) renderPluginCatalogMissing(c *ui.Context, diagnostic string) {
	tk := themeutil.Of(c)

	ui.Column(c).FillWidth().Padding(28, 24).Radius(12).
		Background(tk.FillTertiary).AlignItems(ui.Center).Gap(10).Children(func() {
		display.Icon(c, lucide.Blocks(), display.IconProps{Size: 30}).TextColor(tk.TextTertiary)
		display.Text(c, locales.PluginStoreNoCatalog(), display.TextProps{FontSize: FontTitle, Strong: true})
		display.Text(c, diagnostic, display.TextProps{
			FontSize: FontSmall, Type: display.TextSecondary,
		})
		display.Text(c, locales.PluginStoreFetchSourcesHint(),
			display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})

		if app.PluginStoreState.IsFetchingCatalogs {
			display.Text(c, locales.PluginStoreFetching(), display.TextProps{FontSize: FontBody, Type: display.TextSecondary})
			return
		}
		if app.pluginPrimaryButton(c, locales.PluginStoreFetchCatalogs(), "Fetch marketplaces").Clicked() {
			app.FetchCatalogs()
		}
	})
}

// renderPluginIconBadge 40px 圆角图标块。
// renderPluginIconBadge 列表行 28px 图标。
func (app *ChatApp) renderPluginIconBadge(c *ui.Context, entry plugin.MarketplaceEntry) {
	app.renderPluginIcon(c, entry, pluginCardIconSize, 10, 20)
}

// renderPluginIcon 渲染图标块。
//
// 优先画真实品牌图标（目录 icon URL，异步下载 + 磁盘缓存，见 plugin_icon.go）；
// 没有图标或还没下载完时，按 category 选语义图标，并用首字母做区分——
// 全是同一个 Puzzle 会让人分不清条目。
func (app *ChatApp) renderPluginIcon(c *ui.Context, entry plugin.MarketplaceEntry, size, radius, iconSize float32) {
	tk := themeutil.Of(c)

	if bmp := pluginIconBitmap(iconURLOf(entry), app.redrawAfterIcon); bmp != nil {
		ui.Column(c).Size(size, size).Shrink(0).Radius(radius).
			Background(tk.FillTertiary).Border(1, tk.BorderSecondary).
			AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			ui.Image(c, bmp).Size(size-6, size-6).Radius(radius - 2)
		})
		return
	}

	ui.Column(c).Size(size, size).Shrink(0).Radius(radius).
		Background(tk.FillTertiary).Border(1, tk.BorderSecondary).
		AlignItems(ui.Center).Justify(ui.Center).Children(func() {
		// 无品牌图标时用首字母：比统一语义图标更容易在列表里定位。
		if initial := initialOf(entry); initial != "" {
			display.Text(c, initial, display.TextProps{
				FontSize: iconSize * 0.75, Strong: true, Type: display.TextSecondary,
			})
			return
		}
		ui.Icon(c, pluginIcon(entry)).FontSize(iconSize).TextColor(tk.TextSecondary)
	})
}

// redrawAfterIcon 图标下载完成后触发一次重绘（可能来自后台协程，必须经 Dispatcher）。
//
// Dispatcher 的语义是「在 UI 线程执行 fn，然后请求新帧」，所以这里传空 fn 是有意的：
// 图标数据已经写进 pluginIconCache，重绘一旦发生就会命中，不需要额外改状态。
func (app *ChatApp) redrawAfterIcon() {
	if app.Dispatcher == nil {
		return
	}
	app.Dispatcher(func() {})
}

// iconURLOf 返回条目的品牌图标地址（条目字段优先，其次 listing）。
func iconURLOf(entry plugin.MarketplaceEntry) string {
	if strings.TrimSpace(entry.Icon) != "" {
		return entry.Icon
	}
	if entry.Listing != nil {
		return entry.Listing.Icon
	}
	return ""
}

// initialOf 取展示名的首字符作为图标兜底（中文取字，英文取大写字母）。
func initialOf(entry plugin.MarketplaceEntry) string {
	name := strings.TrimSpace(displayNameOf(entry))
	if name == "" {
		return ""
	}
	for _, r := range name {
		if r == ' ' || r == '-' || r == '_' {
			continue
		}
		return strings.ToUpper(string(r))
	}
	return ""
}

// pluginIcon 按插件真实分类/组件选择图标。
func pluginIcon(entry plugin.MarketplaceEntry) *ui.SVG {
	category := entry.Category
	if category == "" && entry.Listing != nil {
		category = entry.Listing.Category
	}

	switch category {
	case "developer-tools", "development":
		return lucide.SquareCode()
	case "design":
		return lucide.Palette()
	case "utilities":
		return lucide.Wrench()
	case "finance":
		return lucide.Landmark()
	case "游戏/3D":
		return lucide.Gamepad2()
	case "productivity":
		return lucide.FileText()
	}

	// 分类为空时退回组件类型
	if hasComponent(entry, "ui") {
		return lucide.PanelTop()
	}
	if hasComponent(entry, "mcp") {
		return lucide.Cpu()
	}
	return lucide.Puzzle()
}

// renderPluginMetaRow 详情页元信息区：作者 / 分类 / 许可证 + 官网、仓库外链 + 标签。
//
// 只在真有数据时渲染对应的项：官方目录里不少条目没有 license 或 homepage，
// 摆一排「—」比不显示更吵。
func (app *ChatApp) renderPluginMetaRow(c *ui.Context, entry plugin.MarketplaceEntry) {
	tk := themeutil.Of(c)
	listing := entry.Listing

	var policies []pluginMetaItem
	if author := strings.TrimSpace(entry.Author); author != "" {
		policies = append(policies, pluginMetaItem{Label: locales.PluginStoreMetaAuthor(), Value: author})
	}
	if category := categoryOf(entry); category != "" {
		policies = append(policies, pluginMetaItem{Label: locales.PluginStoreMetaCategory(), Value: pluginCategoryLabel(category)})
	}
	if listing != nil {
		if license := strings.TrimSpace(listing.License); license != "" {
			policies = append(policies, pluginMetaItem{Label: locales.PluginStoreMetaLicense(), Value: license})
		}
	}

	var links []pluginMetaItem
	if listing != nil {
		if href := safeExternalURL(listing.Homepage); href != "" {
			links = append(links, pluginMetaItem{Label: locales.PluginStoreMetaHomepage(), Value: href, Href: href})
		}
		if href := safeExternalURL(listing.Repository); href != "" {
			links = append(links, pluginMetaItem{Label: locales.PluginStoreMetaRepository(), Value: shortRepoLabel(href), Href: href})
		}
	}

	tags := visibleTags(entry, 8)
	if len(policies) == 0 && len(links) == 0 && len(tags) == 0 {
		return
	}

	ui.Column(c).FillWidth().Gap(8).Children(func() {
		if len(policies) > 0 {
			ui.Row(c).Gap(18).Wrap().Children(func() {
				for _, item := range policies {
					app.renderMetaLabelValue(c, item)
				}
			})
		}

		if len(links) > 0 {
			ui.Row(c).AlignItems(ui.Center).Gap(14).Wrap().Children(func() {
				for _, item := range links {
					href := item.Href
					btn := ui.ButtonBase(c).Padding(0).Cursor(ui.CursorPointer).
						Label(item.Label + " " + item.Value)
					btn.Children(func() {
						display.Text(c, item.Label+" ", display.TextProps{
							FontSize: FontBody, Type: display.TextSecondary,
						})
						display.Text(c, item.Value, display.TextProps{FontSize: FontBody}).
							TextColor(tk.Primary)
					})
					if btn.Clicked() {
						c.OpenURL(href)
					}
				}
			})
		}

		if len(tags) > 0 {
			ui.Row(c).Gap(6).Wrap().Children(func() {
				for _, tag := range tags {
					display.Tag(c, tag, display.TagProps{
						Size: theme.Small, Variant: display.TagBorderless,
					})
				}
			})
		}
	})
}

// pluginMetaItem 是元信息区的一项（标签 + 值，可选外链）。
type pluginMetaItem struct {
	Label string
	Value string
	Href  string
}

// renderMetaLabelValue 渲染「标签 值」这类只读元信息。
func (app *ChatApp) renderMetaLabelValue(c *ui.Context, item pluginMetaItem) {
	ui.Row(c).AlignItems(ui.Baseline).Gap(6).Children(func() {
		display.Text(c, item.Label, display.TextProps{
			FontSize: FontBody, Type: display.TextSecondary,
		})
		display.Text(c, item.Value, display.TextProps{FontSize: FontBody})
	})
}

// safeExternalURL 只放行 http(s)：目录是外部数据，别把 file:// 或 javascript:
// 变成可点击入口（c.OpenURL 会交给系统打开）。
func safeExternalURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return raw
}

// shortRepoLabel 把仓库地址缩成「owner/repo」，比整条 URL 更适合放在按钮里。
func shortRepoLabel(href string) string {
	u, err := url.Parse(href)
	if err != nil {
		return href
	}
	trimmed := strings.TrimSuffix(strings.TrimPrefix(u.Path, "/"), ".git")
	if trimmed == "" {
		return u.Host
	}
	return trimmed
}

// renderPluginStoreEmpty 通用空态：统一用 Lobe 的 display.Empty，
// 图标 / 标题 / 说明的间距与其它页空态一致（旧实现每处各画一套）。
func (app *ChatApp) renderPluginStoreEmpty(c *ui.Context, message string) {
	ui.Column(c).FillWidth().Height(180).Justify(ui.Center).Children(func() {
		display.Empty(c, display.EmptyProps{
			Icon:  lucide.Blocks(),
			Title: message,
		})
	})
}

// renderPluginDetailView 插件详情：头部信息 + 能力清单 + 示例提示词。
func (app *ChatApp) renderPluginDetailView(c *ui.Context) {
	entry := app.PluginStoreState.SelectedEntry
	if entry == nil {
		app.PluginStoreState.ViewMode = PluginViewStore
		return
	}

	marketplace := app.marketplaceOf(*entry)
	installed, isInstalled := app.installedState(*entry, marketplace)
	incompatible, reason := entryIncompatibility(marketplace, *entry)
	// 预览态与清单统一从快照读：后台回填在另一条协程上写这组字段
	// （见 PluginStoreState.previewMu），直接读字段会被 -race 抓到。
	preview := app.pluginPreviewSnapshot()
	manifest := preview.Manifest

	// 头部：大图标 + 名称 + 版本 + 描述 + 主操作
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(14).Children(func() {
		app.renderPluginIconBadgeLarge(c, *entry)

		ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				display.Text(c, displayNameOf(*entry), display.TextProps{FontSize: FontPage, Strong: true})
				if entry.Version != "" {
					display.Tag(c, entry.Version, display.TagProps{Size: theme.Small, Variant: display.TagBorderless})
				}
				if incompatible {
					display.Tag(c, locales.PluginStoreUnavailable(), display.TagProps{
						Size: theme.Small, Color: display.TagWarning, Variant: display.TagBorderless,
					})
				}
			})
			display.Text(c, entry.Description, display.TextProps{Type: display.TextSecondary, FontSize: FontBody})
		})

		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
			switch {
			case incompatible:
				// 不给安装/更新/开关：这些操作只会产生一个空投影。
				// 历史安装记录保留卸载出口（内置插件除外——它随应用分发，删了也会回来）。
				if isInstalled && !isBuiltinInstall(installed) {
					if app.pluginSmallButton(c, locales.SettingsPluginsUninstall(), "Uninstall "+displayNameOf(*entry)).Clicked() {
						app.UninstallPlugin(installed.ID)
					}
				}
			case isInstalled:
				if entryUpdateAvailable(*entry, installed) {
					if app.pluginPrimaryButton(c, locales.PluginStoreUpdateTo(entry.Version), "Update "+displayNameOf(*entry)).Clicked() {
						app.UpdatePlugin(*entry)
					}
				}
				if manifest != nil && len(manifest.UserConfig) > 0 {
					if app.pluginSmallButton(c, locales.SettingsPluginsConfigure(), "Configure "+displayNameOf(*entry)).Clicked() {
						app.OpenPluginUserConfig(*entry)
					}
				}
				// 内置插件随应用分发，只保留启停；删除会让它在下次启动回来，
				// 给一个必然失效的按钮只会误导用户。
				if !isBuiltinInstall(installed) {
					if app.pluginSmallButton(c, locales.SettingsPluginsUninstall(), "Uninstall "+displayNameOf(*entry)).Clicked() {
						app.UninstallPlugin(installed.ID)
					}
				}
				on := installed.Enabled
				if choice.Switch(c, &on, choice.SwitchProps{Size: theme.Middle}).Changed() {
					app.TogglePluginEnable(installed.ID)
				}
			default:
				if app.pluginPrimaryButton(c, locales.PluginStoreInstall(), "Install "+displayNameOf(*entry)).Clicked() {
					app.InstallPlugin(*entry)
				}
			}
		})
	})

	layout.Divider(c, layout.DividerProps{})

	// 不可用原因写在详情页正文，而不是只挂一个标签：
	// 用户需要知道是「缺执行底座」而不是「插件坏了」。
	if incompatible && reason != "" {
		display.Text(c, locales.PluginStoreCurrentlyUnavailable(reason), display.TextProps{
			FontSize: FontBody, Type: display.TextWarning,
		})
	}

	// 元信息：作者、分类、许可证、官网/仓库外链、标签。
	app.renderPluginMetaRow(c, *entry)

	// 能力清单
	ui.Column(c).FillWidth().Gap(8).Children(func() {
		display.Text(c, locales.PluginStoreCapabilities(), display.TextProps{FontSize: FontTitle, Strong: true})

		ui.Column(c).FillWidth().Gap(6).Children(func() {
			if manifest != nil {
				// 技能：显示真实描述（读 SKILL.md 的 frontmatter），没有描述才退回目录名。
				// 未安装插件的技能摘要在预览阶段就解析好了（临时目录已被删除）。
				if previewed := preview.Skills; len(previewed) > 0 {
					for _, sk := range previewed {
						label := sk.Name
						if label == "" {
							label = sk.Path
						}
						if sk.Description != "" {
							label = label + " · " + sk.Description
						}
						app.renderCapabilityRow(c, lucide.Sparkles(), locales.PluginStoreCapabilitySkills(), label)
					}
				} else {
					for _, rel := range manifest.Skills {
						app.renderSkillCapabilityRow(c, manifest, rel)
					}
				}
				for name, srv := range manifest.MCPServers {
					app.renderCapabilityRow(c, lucide.Cpu(), locales.PluginStoreCapabilityMCPServers(), mcpServerLabel(name, srv))
				}
				if previewed := preview.Commands; len(previewed) > 0 {
					for _, cmd := range previewed {
						app.renderCapabilityRow(c, lucide.Terminal(), locales.PluginStoreCapabilityCommands(), "/"+cmd)
					}
				} else {
					for _, cmd := range manifest.Commands {
						app.renderCapabilityRow(c, lucide.Terminal(), locales.PluginStoreCapabilityCommands(), cmd)
					}
				}
				if len(manifest.UISurfaces) > 0 {
					app.renderCapabilityRow(c, lucide.Monitor(), locales.PluginStoreCapabilityUI(), locales.PluginStoreCapabilityUIDegraded())
				}
			}
			switch {
			case manifest == nil && preview.Loading:
				// 未安装插件正在下载、解析清单：给出可感知的进度，而不是一片空白。
				app.renderCapabilityPlaceholder(c, locales.PluginStoreLoadingCapabilities(), false)
			case manifest == nil && preview.Error != "":
				app.renderCapabilityPlaceholder(c, locales.PluginStoreCapabilitiesError(preview.Error), true)
			case manifest == nil && !isInstalled:
				app.renderCapabilityPlaceholder(c, locales.PluginStoreNoCapabilityPreview(), false)
			case manifest == nil:
				display.Text(c, locales.PluginStoreNoManifestInInstallDir(), display.TextProps{
					FontSize: FontBody, Type: display.TextDanger,
				})
			case len(manifest.Skills) == 0 && len(manifest.MCPServers) == 0 &&
				len(manifest.Commands) == 0 && len(manifest.UISurfaces) == 0:
				display.Text(c, locales.PluginStoreNoDeclaredCapabilities(), display.TextProps{
					FontSize: FontBody, Type: display.TextSecondary,
				})
			}
		})
	})

	// 运行时诊断：投影失败、缺依赖、缺必填配置等真实原因都在这里。
	if isInstalled {
		if diags := app.pluginDiagnosticsFor(installed.ID); len(diags) > 0 {
			app.renderPluginDiagnostics(c, diags, false)
		}
	}

	// 示例提示词
	if entry.Listing != nil && len(entry.Listing.ExamplePrompts) > 0 {
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			display.Text(c, locales.PluginStoreExamplePrompts(), display.TextProps{FontSize: FontTitle, Strong: true})
			for _, prompt := range entry.Listing.ExamplePrompts {
				promptText := prompt
				btn := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{
					Variant: action.Filled, Size: theme.Middle,
				}).FillWidth().Label("Prompt " + promptText)
				btn.Children(func() {
					display.Text(c, promptText, display.TextProps{FontSize: FontBody})
				})
				if btn.Clicked() {
					app.Input = promptText
					app.ActiveTab = 0
				}
			}
		})
	}
}

// renderPluginIconBadgeLarge 详情页 56px 品牌色图标。
func (app *ChatApp) renderPluginIconBadgeLarge(c *ui.Context, entry plugin.MarketplaceEntry) {
	app.renderPluginIcon(c, entry, 56, 14, 28)
}

// renderCapabilityPlaceholder 能力清单的占位/提示行。
// 未安装插件在预览完成前由它承担反馈，避免详情页看起来「什么都没有」。
func (app *ChatApp) renderCapabilityPlaceholder(c *ui.Context, message string, isError bool) {
	kind := display.TextSecondary
	if isError {
		kind = display.TextDanger
	}
	ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(8).Children(func() {
		display.Icon(c, lucide.Loader(), display.IconProps{Size: 14}).TextColor(themeutil.Of(c).TextTertiary)
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			display.Text(c, message, display.TextProps{FontSize: FontBody, Type: kind})
		})
	})
}

// renderSkillCapabilityRow 技能行：技能名 + SKILL.md 里声明的一句话说明。
//
// 只显示目录名（skills/docx）对用户没有信息量；原版也是把每个技能的
// name + description 列出来，这里对齐。
func (app *ChatApp) renderSkillCapabilityRow(c *ui.Context, manifest *plugin.Manifest, rel string) {
	sk := app.skillSummaryFor(manifest, rel)
	if sk == nil {
		app.renderCapabilityRow(c, lucide.Sparkles(), locales.PluginStoreCapabilitySkills(), rel)
		return
	}
	label := sk.Name
	if sk.Description != "" {
		label = fmt.Sprintf("%s · %s", sk.Name, sk.Description)
	}
	app.renderCapabilityRow(c, lucide.Sparkles(), locales.PluginStoreCapabilitySkills(), label)
}

// skillSummaryFor 读取插件某个技能目录的 SKILL.md 头信息。
// 每次详情页渲染都会读一次文件，但技能文件很小且只在详情页发生，可以接受；
// 不缓存是为了让用户改完 SKILL.md 刷新界面就能看到。
func (app *ChatApp) skillSummaryFor(manifest *plugin.Manifest, rel string) *skills.Skill {
	// 详情页只知道清单，不知道安装根目录；从已选中条目反查。
	entry := app.PluginStoreState.SelectedEntry
	if entry == nil {
		return nil
	}
	root := ""
	if inst, ok := app.installedState(*entry, app.marketplaceOf(*entry)); ok {
		root = inst.InstallPath
	} else if entry.CachePath != "" {
		root = entry.CachePath
	}
	if root == "" {
		return nil
	}

	dir := filepath.Join(root, filepath.FromSlash(rel))
	// 技能可以是单个目录（含 SKILL.md），也可以是目录集合；后者取第一个子技能。
	if sk, err := skills.ParseSkillFile(filepath.Join(dir, "SKILL.md")); err == nil {
		return sk
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if sk, parseErr := skills.ParseSkillFile(filepath.Join(dir, e.Name(), "SKILL.md")); parseErr == nil {
			return sk
		}
	}
	return nil
}

// renderCapabilityRow 能力清单的一行。
// mcpServerLabel 生成「MCP 服务」行文案。
//
// 关键：manifest 里的 `command` 常常是原版 ZCode 的 Electron 二进制（官方插件都是
// `/opt/ZCode/zcode` + `__zcode-plugin-host`），但运行时我们并不用它——P0 会把包装层剥掉，
// 改用系统 node 直跑 server 入口。详情页如果照抄 manifest，会让人误以为本版仍依赖 ZCode。
// 因此对识别出的包装形态，展示真实运行时与 server 入口。
func mcpServerLabel(name string, srv plugin.MCPServerConfig) string {
	if srv.URL != "" {
		kind := strings.TrimSpace(srv.Type)
		if kind == "" {
			kind = "http"
		}
		if strings.Contains(srv.URL, "zcode.z.ai") {
			return locales.PluginStoreMCPServerNeedsZCode(name, kind)
		}
		return fmt.Sprintf("%s (%s · %s)", name, kind, srv.URL)
	}

	if serverEntry, _, ok := plugin.SplitPluginHostArgs(srv.Args); ok {
		return locales.PluginStoreMCPServerSystemNode(name, filepath.Base(serverEntry))
	}
	return fmt.Sprintf("%s (%s)", name, srv.Command)
}

// renderCapabilityRow 能力清单的一行。
//
// 「技能」这类两字标签必须有确定宽度，否则在紧凑行里会被压成竖排（技/能 分两行）。
func (app *ChatApp) renderCapabilityRow(c *ui.Context, icon *ui.SVG, kind, label string) {
	tk := themeutil.Of(c)

	// 技能说明是整段英文（官方插件常有 200+ 字符），2 行不够读；给 3 行并带省略号截断，
	// 避免单个插件把整页撑爆。
	rows := 1
	switch {
	case len([]rune(label)) > 200:
		rows = 3
	case len([]rune(label)) > 60:
		rows = 2
	}

	ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(8).Children(func() {
		display.Icon(c, icon, display.IconProps{Size: 14}).TextColor(tk.TextTertiary)
		// 标签固定宽度并禁止换行：之前没有宽度约束，「技能」被压成两行。
		ui.Column(c).Shrink(0).Width(capabilityKindWidth).Children(func() {
			display.Text(c, kind, display.TextProps{
				FontSize: FontBody, Type: display.TextSecondary, Rows: 1,
			})
		})
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			display.Text(c, label, display.TextProps{FontSize: FontBody, Rows: rows})
		})
	})
}

// capabilityKindWidth 是能力行左侧标签列宽度（「技能」「MCP 服务」都能单行容纳）。
const capabilityKindWidth float32 = 76

// pluginPrimaryButton 详情页主操作按钮（强调色 + 主色前景）。
func (app *ChatApp) pluginPrimaryButton(c *ui.Context, label, accessibilityLabel string) ui.Element {
	return action.StyleButton(c, ui.ButtonBase(c), label, action.ButtonProps{
		Variant: action.Primary, Size: theme.Middle,
	}).Label(accessibilityLabel)
}

// renderPluginImportView 本地外部 Agent 插件扫描与导入。
func (app *ChatApp) renderPluginImportView(c *ui.Context) {
	tk := themeutil.Of(c)

	ui.Column(c).FillWidth().Gap(12).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			display.Text(c, locales.PluginStoreImportExternal(), display.TextProps{FontSize: FontTitle, Strong: true})
			ui.Spacer(c)
			if app.pluginSmallButton(c, locales.PluginStoreRescan(), "Rescan local plugins").Clicked() {
				app.ScanExternalAgents()
			}
		})

		display.Text(c, locales.PluginStoreImportHint(),
			display.TextProps{FontSize: FontBody, Type: display.TextSecondary})

		switch {
		case app.PluginStoreState.IsScanningLocal:
			ui.Row(c).FillWidth().Height(90).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				display.Text(c, locales.PluginStoreScanningLocal(), display.TextProps{FontSize: FontBody, Type: display.TextSecondary})
			})

		case len(app.PluginStoreState.DiscoveredLocal) == 0:
			app.renderPluginStoreEmpty(c, locales.PluginStoreNoImportablePlugins())

		default:
			for _, candidate := range app.PluginStoreState.DiscoveredLocal {
				found := candidate
				ui.Row(c).FillWidth().Height(pluginRowHeight).Padding(0, 10).Radius(10).
					Background(tk.FillTertiary).AlignItems(ui.Center).Gap(10).Children(func() {
					display.Icon(c, lucide.Package(), display.IconProps{Size: 18}).TextColor(tk.TextSecondary)

					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
							display.Text(c, found.Manifest.Name, display.TextProps{FontSize: FontBody, Rows: 1})
							display.Tag(c, found.SourceAgent, display.TagProps{Size: theme.Small, Variant: display.TagBorderless})
						})
						display.Text(c, found.SourcePath, display.TextProps{
							Type: display.TextSecondary, FontSize: FontSmall, Rows: 1,
						})
					})

					if app.pluginSmallButton(c, locales.PluginStoreSymlinkImport(), "Symlink import "+found.Manifest.Name).Clicked() {
						app.ImportExternalPlugin(found, plugin.ImportModeSymlink)
					}
					if app.pluginSmallButton(c, locales.PluginStoreCopyImport(), "Copy import "+found.Manifest.Name).Clicked() {
						app.ImportExternalPlugin(found, plugin.ImportModeCopy)
					}
				})
			}
		}
	})
}

// renderPluginManageView 插件管理：真实安装记录 + 内置插件两段，开关即真实生效。
func (app *ChatApp) renderPluginManageView(c *ui.Context) {
	if app.PluginStore == nil {
		app.renderPluginStoreEmpty(c, locales.PluginStoreStoreUninitialized())
		return
	}

	effective := app.PluginStore.EffectivePlugins()
	installedRecords := app.PluginStore.ListInstalled()

	var builtins []plugin.EffectivePlugin
	for _, p := range effective {
		if p.Builtin {
			builtins = append(builtins, p)
		}
	}

	ui.Column(c).FillWidth().Gap(14).Children(func() {
		display.Text(c, locales.PluginStoreManageSummary(len(installedRecords), len(builtins)),
			display.TextProps{FontSize: FontTitle, Strong: true})

		if len(installedRecords) == 0 && len(builtins) == 0 {
			app.renderPluginStoreEmpty(c, locales.PluginStoreNoPluginsInstalled())
			return
		}

		if len(installedRecords) > 0 {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				display.Text(c, locales.PluginStoreInstalledCount(len(installedRecords)),
					display.TextProps{FontSize: FontBody, Type: display.TextSecondary})
				layout.Divider(c, layout.DividerProps{})
				for _, record := range installedRecords {
					app.renderManageRow(c, record.ID, record.Name, record.Version,
						record.Marketplace, record.InstallPath, record.Enabled, false)
				}
			})
		}

		if len(builtins) > 0 {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				display.Text(c, locales.PluginStoreBuiltinCount(len(builtins)),
					display.TextProps{FontSize: FontBody, Type: display.TextSecondary})
				layout.Divider(c, layout.DividerProps{})
				for _, p := range builtins {
					app.renderManageRow(c, p.ID, p.Name, p.Version, p.Marketplace, p.InstallPath, p.Enabled, true)
				}
			})
		}

		// 全量运行诊断：投影失败、缺依赖、缺必填配置都按插件 ID 列在这里。
		if diags := app.allPluginDiagnostics(); len(diags) > 0 {
			app.renderPluginDiagnostics(c, diags, true)
		}
	})
}

// renderManageRow 插件管理里的一行：名称 / 版本 / 来源 / 安装路径 + 开关（+ 卸载）。
func (app *ChatApp) renderManageRow(
	c *ui.Context,
	id, name, version, marketplace, installPath string,
	enabled, builtin bool,
) {
	ui.Row(c).FillWidth().Height(pluginRowHeight).Padding(0, 10).Radius(10).
		AlignItems(ui.Center).Gap(10).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				display.Text(c, name, display.TextProps{FontSize: FontBody, Rows: 1})
				if version != "" {
					display.Tag(c, version, display.TagProps{Size: theme.Small, Variant: display.TagBorderless})
				}
				if builtin {
					display.Tag(c, locales.SettingsPluginsBuiltin(), display.TagProps{Size: theme.Small, Variant: display.TagBorderless})
				} else if marketplace != "" {
					display.Tag(c, marketplace, display.TagProps{Size: theme.Small, Variant: display.TagBorderless})
				}
			})
			display.Text(c, installPath, display.TextProps{
				Type: display.TextSecondary, FontSize: FontSmall, Rows: 1,
			})
		})

		// 目录版本更高时提供更新；内置插件随应用分发，不显示更新。
		record := plugin.InstalledPluginRecord{
			ID: id, Name: name, Version: version, Marketplace: marketplace,
		}
		if entry, ok := app.recordUpdateAvailable(record); ok {
			if app.pluginSmallButton(c, locales.SettingsPluginsUpdate(), "Update "+id).Clicked() {
				app.UpdatePlugin(entry)
			}
		}

		// 内置插件不提供卸载（随应用分发），只允许停用；用户安装的插件可卸载。
		if !builtin {
			if app.pluginSmallButton(c, locales.SettingsPluginsUninstall(), "Uninstall "+id).Clicked() {
				app.UninstallPlugin(id)
			}
		}

		on := enabled
		sw := choice.Switch(c, &on, choice.SwitchProps{Size: theme.Middle})
		sw.Label("Toggle " + name)
		if sw.Changed() || on != enabled {
			app.TogglePluginEnable(id)
		}
	})
}

// renderPluginDiagnostics 渲染一组运行诊断（详情页只看当前插件，管理页看全量）。
func (app *ChatApp) renderPluginDiagnostics(c *ui.Context, diags []plugin.DiagnosticItem, showPluginID bool) {
	tk := themeutil.Of(c)

	ui.Column(c).FillWidth().Gap(8).Children(func() {
		display.Text(c, locales.PluginStoreDiagnostics(len(diags)), display.TextProps{FontSize: FontTitle, Strong: true})

		ui.Column(c).FillWidth().Gap(6).Children(func() {
			for _, diag := range diags {
				item := diag
				textType := display.TextSecondary
				switch item.Severity {
				case "error":
					textType = display.TextDanger
				case "warning":
					textType = display.TextWarning
				}

				ui.Column(c).FillWidth().Padding(8, 10).Radius(tk.BorderRadius).
					Background(tk.FillTertiary).Gap(3).Children(func() {
					if showPluginID && item.PluginID != "" {
						display.Text(c, item.PluginID, display.TextProps{
							FontSize: FontCaption, Type: display.TextSecondary, Rows: 1,
						})
					}
					display.Text(c, item.Message, display.TextProps{
						FontSize: FontSmall, Type: textType, Rows: 4,
					})
				})
			}
		})
	})
}

// renderPluginUserConfigModal 插件用户配置弹窗：按 manifest 的 userConfig 动态生成表单。
//
// 与安装/启停共用同一条写路径：保存只调用 Store.SetPluginUserConfig，
// 随后 refreshInstalledIndex 触发重投影，UI 不直接改运行时。
func (app *ChatApp) renderPluginUserConfigModal(c *ui.Context) {
	state := &app.PluginStoreState
	if !state.UserConfigOpen {
		return
	}

	appModal(c, &state.UserConfigOpen, 480, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			display.Text(c, locales.PluginStorePluginConfig(), display.TextProps{FontSize: FontTitle, Strong: true})
			ui.Spacer(c)
			display.Text(c, state.UserConfigPluginID, display.TextProps{
				FontSize: FontCaption, Type: display.TextSecondary, Rows: 1,
			})
		})
		display.Text(c, locales.PluginStoreConfigLocalHint(), display.TextProps{
			FontSize: FontSmall, Type: display.TextSecondary,
		})

		if state.UserConfigError != "" {
			feedback.Alert(c, locales.PluginStoreCannotSaveConfig(), feedback.AlertProps{
				Type:        feedback.Error,
				Variant:     feedback.Soft,
				Description: state.UserConfigError,
				Selectable:  true,
			})
		}

		layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical}, func() {
			ui.Column(c).FillWidth().Gap(12).Children(func() {
				for _, item := range state.UserConfigItems {
					cfg := item
					ui.Column(c).FillWidth().Gap(5).Children(func() {
						label := userConfigLabel(cfg)
						if cfg.Item.Required {
							label += " *"
						}
						display.Text(c, label, display.TextProps{FontSize: FontSmall, Strong: true})
						if desc := strings.TrimSpace(cfg.Item.Description); desc != "" {
							display.Text(c, desc, display.TextProps{
								FontSize: FontCaption, Type: display.TextSecondary,
							})
						}

						valuePtr := state.UserConfigValues[cfg.Key]
						if valuePtr == nil {
							empty := ""
							valuePtr = &empty
						}

						switch strings.ToLower(strings.TrimSpace(cfg.Item.Type)) {
						case "boolean":
							on := strings.EqualFold(*valuePtr, "true")
							sw := choice.Switch(c, &on, choice.SwitchProps{Size: theme.Middle})
							sw.Label(label)
							if sw.Changed() {
								*valuePtr = strconv.FormatBool(on)
							}
						default:
							props := field.InputProps{
								Variant: field.InputOutlined,
								Size:    formFieldSize,
								Invalid: state.UserConfigError != "",
							}
							if cfg.Item.Sensitive {
								field.InputPassword(c, valuePtr, props).FillWidth()
							} else {
								field.Input(c, valuePtr, props).FillWidth()
							}
						}
					})
				}
			})
		}).MaxHeight(360).FillWidth()

		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Spacer(c)
			// 弹窗底栏与模型编辑弹窗共用 action.Button，避免同一设置流程里
			// 出现 26px 胶囊按钮和 32px 标准按钮两套视觉。
			if action.Button(c, locales.CommonCancel(), action.ButtonProps{
				Variant: action.Default, Size: theme.Middle,
			}).Clicked() {
				app.ClosePluginUserConfig()
				return
			}
			if action.Button(c, locales.CommonSave(), action.ButtonProps{
				Variant: action.Primary, Size: theme.Middle,
			}).Clicked() {
				app.SavePluginUserConfig()
			}
		})
	})
}
