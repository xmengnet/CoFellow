package ui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"zcode-go/internal/plugin"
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
	tk := theme.TokensOf(c)

	ui.Column(c).Fill().Background(tk.BgLayout).Children(func() {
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
}

// renderPluginStoreHeader 标题与动作栏（在内容列内，与列表同轴）。
func (app *ChatApp) renderPluginStoreHeader(c *ui.Context) {
	tk := theme.TokensOf(c)
	inStore := app.PluginStoreState.ViewMode == PluginViewStore ||
		app.PluginStoreState.ViewMode == PluginViewImport

	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		// 返回按钮只在详情/管理/导入页出现，商店列表页直接显示标题
		if !inStore {
			back := ui.ButtonBase(c).Height(28).Padding(0, 8).Radius(8).
				Cursor(ui.CursorPointer).Label("Back to store")
			if back.Hovered() {
				back.Background(tk.FillSecondary)
			}
			back.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
					display.Icon(c, lucide.ChevronLeft(), display.IconProps{Size: 14}).TextColor(tk.TextSecondary)
					display.Text(c, "插件市场", display.TextProps{FontSize: FontBody, Type: display.TextSecondary})
				})
			})
			if back.Clicked() {
				app.PluginStoreState.ViewMode = PluginViewStore
			}
		} else {
			display.Text(c, "插件市场", display.TextProps{FontSize: FontPage, Strong: true})
		}

		ui.Spacer(c)

		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			// 刷新：重新从磁盘装载真实市场目录
			app.pluginHeaderIconButton(c, lucide.RefreshCw(), "刷新市场目录", func() {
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
				app.PluginStoreState.StatusNotice = fmt.Sprintf(
					"市场目录已刷新：%d 个市场，官方市场 %d 个插件",
					len(app.PluginStoreState.Catalogs), official)
				app.PluginStoreState.NoticeIsError = official == 0
			})

			// 导入外部插件
			app.pluginHeaderIconButton(c, lucide.Download(), "从外部 Agent 导入插件", func() {
				app.ScanExternalAgents()
			})

			// 添加：弹出可执行的两种来源接入方式
			app.renderAddMenu(c)

			// 插件管理：高对比强调按钮
			if app.pluginHeaderTextButton(c, "插件管理", nil, true).Clicked() {
				app.PluginStoreState.ViewMode = PluginViewManage
			}
		})
	})
}

// renderAddMenu 顶栏「添加」菜单：只放当前真正可执行的来源接入动作。
func (app *ChatApp) renderAddMenu(c *ui.Context) {
	tk := theme.TokensOf(c)

	trigger := ui.ButtonBase(c).Height(34).Padding(0, 14).Radius(8).
		Background(tk.FillTertiary).Cursor(ui.CursorPointer).Label("Add marketplace source")
	if trigger.Hovered() {
		trigger.Background(tk.FillSecondary)
	}
	trigger.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
			display.Text(c, "添加", display.TextProps{FontSize: FontBody})
			display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: 13}).TextColor(tk.Text)
		})
	})

	open := &app.PluginStoreState.AddMenuOpen
	overlay.Popover(c, trigger, open, overlay.PopoverProps{Placement: overlay.Bottom}, func() {
		ui.Column(c).Width(240).Padding(4).Gap(2).Children(func() {
			app.addMenuItem(c, "重新读取本地市场目录", lucide.RefreshCw(), func() {
				app.ReloadCatalogs()
				app.PluginStoreState.StatusNotice = fmt.Sprintf(
					"已重新读取 %d 个市场目录", len(app.PluginStoreState.Catalogs))
				app.PluginStoreState.NoticeIsError = false
			})
			app.addMenuItem(c, "从公开源拉取市场目录", lucide.CloudDownload(), func() {
				app.FetchCatalogs()
			})
			app.addMenuItem(c, "从外部 Agent 导入插件…", lucide.Download(), func() {
				app.ScanExternalAgents()
			})
			app.addMenuItem(c, "打开市场目录所在文件夹", lucide.FolderOpen(), func() {
				dir := app.PluginStore.BaseDir()
				app.PluginStoreState.StatusNotice = "市场目录：" + dir
				app.PluginStoreState.NoticeIsError = false
			})
		})
	})
}

// addMenuItem 添加菜单里的一项。
func (app *ChatApp) addMenuItem(c *ui.Context, label string, icon *ui.SVG, onClick func()) {
	tk := theme.TokensOf(c)

	item := ui.ButtonBase(c).FillWidth().Height(30).Padding(0, 8).Radius(6).
		Cursor(ui.CursorPointer).Label(label)
	if item.Hovered() {
		item.Background(tk.FillSecondary)
	}
	item.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			display.Icon(c, icon, display.IconProps{Size: 14}).TextColor(tk.TextSecondary)
			display.Text(c, label, display.TextProps{FontSize: FontBody, Rows: 1})
		})
	})
	if item.Clicked() {
		app.PluginStoreState.AddMenuOpen = false
		onClick()
	}
}

// pluginHeaderIconButton 顶栏方形图标按钮。
func (app *ChatApp) pluginHeaderIconButton(c *ui.Context, icon *ui.SVG, title string, onClick func()) {
	tk := theme.TokensOf(c)
	btn := ui.ButtonBase(c).Size(34, 34).Radius(8).Background(tk.FillTertiary).
		Cursor(ui.CursorPointer).Label(title)
	if btn.Hovered() {
		btn.Background(tk.FillSecondary)
	}
	btn.Children(func() {
		display.Icon(c, icon, display.IconProps{Size: 15}).TextColor(tk.TextSecondary)
	})
	if btn.Clicked() {
		onClick()
	}
}

// pluginHeaderTextButton 顶栏文字按钮；emphasis 为真时使用主色强调填充。
func (app *ChatApp) pluginHeaderTextButton(c *ui.Context, label string, icon *ui.SVG, emphasis bool) ui.Element {
	tk := theme.TokensOf(c)
	btn := ui.ButtonBase(c).Height(34).Padding(0, 14).Radius(8).Cursor(ui.CursorPointer).Label(label)

	color := tk.Text
	if emphasis {
		btn.Background(tk.Primary)
		// 关键：强调按钮的文字必须取主色前景，否则深色主题下会变成「黑底黑字」。
		color = tk.PrimaryForeground
		if btn.Hovered() {
			btn.Background(tk.PrimaryHover)
		}
	} else {
		btn.Background(tk.FillTertiary)
		if btn.Hovered() {
			btn.Background(tk.FillSecondary)
		}
	}

	btn.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
			// 前景色必须显式设置：emphasis 用主色前景，否则深色主题下
			// Primary(近白) 底 + 默认近白字 = 只剩一个纯色块（曾出现黑块/白块）。
			display.Text(c, label, display.TextProps{FontSize: FontBody, Strong: emphasis}).TextColor(color)
			if icon != nil {
				display.Icon(c, icon, display.IconProps{Size: 13}).TextColor(color)
			}
		})
	})
	return btn
}

// renderPluginStoreNotice 操作结果提示条（内容列内的轻量单行，不横跨窗口）。
func (app *ChatApp) renderPluginStoreNotice(c *ui.Context) {
	tk := theme.TokensOf(c)

	icon := lucide.Info()
	iconColor := tk.TextTertiary
	if app.PluginStoreState.NoticeIsError {
		icon = lucide.AlertCircle()
		iconColor = tk.Error
	}

	ui.Row(c).FillWidth().Padding(6, 10).Radius(8).
		Background(tk.FillTertiary).AlignItems(ui.Center).Gap(8).Children(func() {
		display.Icon(c, icon, display.IconProps{Size: 13}).TextColor(iconColor)
		display.Text(c, app.PluginStoreState.StatusNotice, display.TextProps{
			FontSize: FontSmall, Type: display.TextSecondary, Rows: 2,
		})
		ui.Spacer(c)
		closeBtn := ui.ButtonBase(c).Size(18, 18).Radius(4).Cursor(ui.CursorPointer).Label("Dismiss notice")
		if closeBtn.Hovered() {
			closeBtn.Background(tk.FillSecondary)
		}
		closeBtn.Children(func() {
			display.Icon(c, lucide.X(), display.IconProps{Size: 12}).TextColor(tk.TextTertiary)
		})
		if closeBtn.Clicked() {
			app.PluginStoreState.StatusNotice = ""
		}
	})
}

// renderPluginListView 商店列表：分段筛选 + 搜索 + 分类分组双列卡片。
func (app *ChatApp) renderPluginListView(c *ui.Context) {
	tk := theme.TokensOf(c)

	// 分段胶囊与搜索框同一行
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
		app.renderSegmentPills(c, []string{"公开", "社区", "个人"}, &app.PluginStoreState.ActiveSegment)
		ui.Spacer(c)
		ui.Column(c).Width(300).Children(func() {
			field.Input(c, &app.PluginStoreState.SearchQuery, field.InputProps{
				Variant:     field.InputFilled,
				Size:        formFieldSize,
				Placeholder: "搜索插件",
				Prefix:      lucide.Search(),
			})
		})
	})

	sections := app.PluginStoreState.GroupedPlugins()
	if len(sections) == 0 {
		// 区分「没装市场目录」与「搜索没命中」：前者给出可执行的下一步。
		if diagnostic := app.PluginStoreState.CatalogDiagnostic(); diagnostic != "" {
			app.renderPluginCatalogMissing(c, diagnostic)
		} else {
			app.renderPluginStoreEmpty(c, "没有匹配的插件")
		}
		return
	}

	for i, section := range sections {
		if i > 0 {
			ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary)
		}
		app.renderPluginSection(c, section)
	}
}

// renderSegmentPills 自绘胶囊分段控件（选中项使用填充背景）。
func (app *ChatApp) renderSegmentPills(c *ui.Context, options []string, selected *int) {
	tk := theme.TokensOf(c)

	ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
		for i, label := range options {
			index := i
			active := *selected == index

			pill := ui.ButtonBase(c).Height(30).Padding(0, 12).Radius(15).
				Cursor(ui.CursorPointer).Label("Segment " + label)
			textColor := tk.TextSecondary
			switch {
			case active:
				pill.Background(tk.FillSecondary)
				textColor = tk.Text
			case pill.Hovered():
				pill.Background(tk.FillTertiary)
			}

			pill.Children(func() {
				display.Text(c, label, display.TextProps{FontSize: FontBody, Strong: active, Type: display.TextDefault})
			})
			pill.TextColor(textColor)
			if pill.Clicked() {
				*selected = index
			}
		}
	})
}

// renderPluginSection 渲染单个分类区块（标题 + 双列行式卡片 + 收起/展开）。
func (app *ChatApp) renderPluginSection(c *ui.Context, section PluginSection) {
	tk := theme.TokensOf(c)

	ui.Column(c).FillWidth().Gap(10).Children(func() {
		// 区块标题与分割线
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			display.Text(c, section.Name, display.TextProps{FontSize: FontTitle, Strong: true})
			ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary)
		})

		if !section.Collapsed {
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

		// 收起 / 展开：与标题左缘对齐（图二把该项放在区块左下）。
		name := section.Name
		collapseLabel := "收起"
		if section.Collapsed {
			collapseLabel = "展开"
		}
		ui.Row(c).FillWidth().Children(func() {
			toggle := ui.ButtonBase(c).Height(28).Padding(0, 10).Radius(6).
				Cursor(ui.CursorPointer).Label("Toggle section " + name)
			if toggle.Hovered() {
				toggle.Background(tk.FillTertiary)
			}
			toggle.Children(func() {
				display.Text(c, collapseLabel, display.TextProps{FontSize: FontBody, Type: display.TextSecondary})
			})
			if toggle.Clicked() {
				app.PluginStoreState.ToggleSection(name)
			}
			ui.Spacer(c)
		})
	})
}

// renderPluginRow 渲染一条插件行：图标 + 名称/描述 + 安装/打开 + 开关。
func (app *ChatApp) renderPluginRow(c *ui.Context, item sourcedEntry) {
	entry := item.Entry
	tk := theme.TokensOf(c)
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
			display.Text(c, displayNameOf(entry), display.TextProps{FontSize: FontBody, Rows: 1})
			// 描述统一单行截断：真实目录的描述是长段英文，多行会把行高撑乱。
			display.Text(c, entry.Description, display.TextProps{
				Type: display.TextSecondary, FontSize: FontSmall, Rows: 1,
			})
		})

		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
			switch {
			case app.PluginStoreState.InstallingID == entry.Name:
				label := "安装中…"
				if app.PluginStoreState.UpdatingID == entry.Name {
					label = "更新中…"
				}
				display.Text(c, label, display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})

			case isInstalled:
				if entryUpdateAvailable(entry, installed) {
					if app.pluginSmallButton(c, "更新", "Update "+displayNameOf(entry)).Clicked() {
						app.UpdatePlugin(entry)
					}
				}
				if openable(entry) && installed.Enabled {
					if app.pluginSmallButton(c, "打开", "Open "+displayNameOf(entry)).Clicked() {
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
				if app.pluginSmallButton(c, "安装", "Install "+displayNameOf(entry)).Clicked() {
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
	tk := theme.TokensOf(c)

	btn := ui.ButtonBase(c).Height(26).Padding(0, 12).Radius(8).
		Background(tk.FillSecondary).Cursor(ui.CursorPointer).Label(accessibilityLabel)
	if btn.Hovered() {
		btn.Background(tk.Fill)
	}
	btn.Children(func() {
		display.Text(c, label, display.TextProps{FontSize: FontSmall, Strong: true})
	})
	return btn
}

// renderPluginCatalogMissing 没有任何市场目录时的空态：解释原因 + 一键拉取。
func (app *ChatApp) renderPluginCatalogMissing(c *ui.Context, diagnostic string) {
	tk := theme.TokensOf(c)

	ui.Column(c).FillWidth().Padding(28, 24).Radius(12).
		Background(tk.FillTertiary).AlignItems(ui.Center).Gap(10).Children(func() {
		display.Icon(c, lucide.Blocks(), display.IconProps{Size: 30}).TextColor(tk.TextTertiary)
		display.Text(c, "还没有可用的插件市场目录", display.TextProps{FontSize: FontTitle, Strong: true})
		display.Text(c, diagnostic, display.TextProps{
			FontSize: FontSmall, Type: display.TextSecondary,
		})
		display.Text(c, "可拉取两个公开源：ZCode 官方市场（CDN）与 Claude Code 官方市场（GitHub）。",
			display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})

		if app.PluginStoreState.IsFetchingCatalogs {
			display.Text(c, "正在拉取…", display.TextProps{FontSize: FontBody, Type: display.TextSecondary})
			return
		}
		if app.pluginPrimaryButton(c, "拉取市场目录", "Fetch marketplaces").Clicked() {
			app.FetchCatalogs()
		}
	})
}

// renderPluginIconBadge 40px 圆角图标块。
func (app *ChatApp) renderPluginIconBadge(c *ui.Context, entry plugin.MarketplaceEntry) {
	app.renderPluginIcon(c, entry, pluginCardIconSize, 10, 20)
}

// renderPluginIcon 渲染图标块。
//
// 目录里给的是官方 CDN 的 png 地址，而 mygo 的 ui.Image 只吃本地 Bitmap/SVG，
// 不能在渲染期同步拉取；这里按真实 category / 组件类型选语义图标，
// 配色统一用中性面，避免出现编造的品牌色。
func (app *ChatApp) renderPluginIcon(c *ui.Context, entry plugin.MarketplaceEntry, size, radius, iconSize float32) {
	tk := theme.TokensOf(c)

	ui.Column(c).Size(size, size).Shrink(0).Radius(radius).
		Background(tk.FillTertiary).Border(1, tk.BorderSecondary).
		AlignItems(ui.Center).Justify(ui.Center).Children(func() {
		ui.Icon(c, pluginIcon(entry)).FontSize(iconSize).TextColor(tk.TextSecondary)
	})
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

// renderPluginStoreEmpty 通用空态。
func (app *ChatApp) renderPluginStoreEmpty(c *ui.Context, message string) {
	tk := theme.TokensOf(c)

	ui.Column(c).FillWidth().Height(180).AlignItems(ui.Center).Justify(ui.Center).Gap(8).Children(func() {
		display.Icon(c, lucide.Blocks(), display.IconProps{Size: 28}).TextColor(tk.TextTertiary)
		display.Text(c, message, display.TextProps{FontSize: FontBody, Type: display.TextSecondary})
	})
}

// renderPluginDetailView 插件详情：头部信息 + 能力清单 + 示例提示词。
func (app *ChatApp) renderPluginDetailView(c *ui.Context) {
	entry := app.PluginStoreState.SelectedEntry
	if entry == nil {
		app.PluginStoreState.ViewMode = PluginViewStore
		return
	}
	tk := theme.TokensOf(c)

	marketplace := app.marketplaceOf(*entry)
	installed, isInstalled := app.installedState(*entry, marketplace)
	manifest := app.PluginStoreState.SelectedManifest

	// 头部：大图标 + 名称 + 版本 + 描述 + 主操作
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(14).Children(func() {
		app.renderPluginIconBadgeLarge(c, *entry)

		ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				display.Text(c, displayNameOf(*entry), display.TextProps{FontSize: FontPage, Strong: true})
				if entry.Version != "" {
					display.Tag(c, entry.Version, display.TagProps{Size: theme.Small, Variant: display.TagBorderless})
				}
			})
			display.Text(c, entry.Description, display.TextProps{Type: display.TextSecondary, FontSize: FontBody})
		})

		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
			if isInstalled {
				if entryUpdateAvailable(*entry, installed) {
					if app.pluginPrimaryButton(c, "更新到 "+entry.Version, "Update "+displayNameOf(*entry)).Clicked() {
						app.UpdatePlugin(*entry)
					}
				}
				if manifest != nil && len(manifest.UserConfig) > 0 {
					if app.pluginSmallButton(c, "配置", "Configure "+displayNameOf(*entry)).Clicked() {
						app.OpenPluginUserConfig(*entry)
					}
				}
				if app.pluginSmallButton(c, "卸载", "Uninstall "+displayNameOf(*entry)).Clicked() {
					app.UninstallPlugin(installed.ID)
				}
				on := installed.Enabled
				if choice.Switch(c, &on, choice.SwitchProps{Size: theme.Middle}).Changed() {
					app.TogglePluginEnable(installed.ID)
				}
			} else if app.pluginPrimaryButton(c, "安装", "Install "+displayNameOf(*entry)).Clicked() {
				app.InstallPlugin(*entry)
			}
		})
	})

	ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary)

	// 能力清单
	ui.Column(c).FillWidth().Gap(8).Children(func() {
		display.Text(c, "能力清单", display.TextProps{FontSize: FontTitle, Strong: true})

		ui.Column(c).FillWidth().Gap(6).Children(func() {
			if manifest != nil {
				for _, rel := range manifest.Skills {
					app.renderCapabilityRow(c, lucide.Sparkles(), "技能", rel)
				}
				for name, srv := range manifest.MCPServers {
					label := name
					switch {
					case srv.Command != "":
						label = fmt.Sprintf("%s (%s)", name, srv.Command)
					case srv.URL != "":
						kind := strings.TrimSpace(srv.Type)
						if kind == "" {
							kind = "http"
						}
						label = fmt.Sprintf("%s (%s · %s)", name, kind, srv.URL)
					}
					app.renderCapabilityRow(c, lucide.Cpu(), "MCP 服务", label)
				}
				if len(manifest.UISurfaces) > 0 {
					app.renderCapabilityRow(c, lucide.Monitor(), "界面组件", "仅桌面 Web 端支持 · 当前为降级展示")
				}
			}
			switch {
			case manifest == nil && !isInstalled:
				display.Text(c, "尚未安装：安装后这里会列出插件实际提供的技能与 MCP 服务", display.TextProps{
					FontSize: FontBody, Type: display.TextSecondary,
				})
			case manifest == nil:
				display.Text(c, "安装目录中没有可识别的插件清单", display.TextProps{
					FontSize: FontBody, Type: display.TextDanger,
				})
			case len(manifest.Skills) == 0 && len(manifest.MCPServers) == 0 && len(manifest.UserConfig) == 0:
				display.Text(c, "该插件未声明可在本地运行的能力", display.TextProps{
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
			display.Text(c, "示例提示词", display.TextProps{FontSize: FontTitle, Strong: true})
			for _, prompt := range entry.Listing.ExamplePrompts {
				promptText := prompt
				btn := ui.ButtonBase(c).FillWidth().Padding(8, 12).Radius(8).
					Background(tk.FillTertiary).Cursor(ui.CursorPointer).Label("Prompt " + promptText)
				if btn.Hovered() {
					btn.Background(tk.FillSecondary)
				}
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

// renderCapabilityRow 能力清单的一行。
func (app *ChatApp) renderCapabilityRow(c *ui.Context, icon *ui.SVG, kind, label string) {
	tk := theme.TokensOf(c)

	ui.Row(c).FillWidth().Height(30).AlignItems(ui.Center).Gap(8).Children(func() {
		display.Icon(c, icon, display.IconProps{Size: 14}).TextColor(tk.TextTertiary)
		display.Text(c, kind, display.TextProps{FontSize: FontBody, Type: display.TextSecondary})
		display.Text(c, label, display.TextProps{FontSize: FontBody, Code: true, Rows: 1})
	})
}

// pluginPrimaryButton 详情页主操作按钮（强调色 + 主色前景）。
func (app *ChatApp) pluginPrimaryButton(c *ui.Context, label, accessibilityLabel string) ui.Element {
	tk := theme.TokensOf(c)

	btn := ui.ButtonBase(c).Height(32).Padding(0, 16).Radius(8).
		Background(tk.Primary).Cursor(ui.CursorPointer).Label(accessibilityLabel)
	if btn.Hovered() {
		btn.Background(tk.PrimaryHover)
	}
	btn.Children(func() {
		display.Text(c, label, display.TextProps{FontSize: FontBody, Strong: true}).
			TextColor(tk.PrimaryForeground)
	})
	return btn
}

// renderPluginImportView 本地外部 Agent 插件扫描与导入。
func (app *ChatApp) renderPluginImportView(c *ui.Context) {
	tk := theme.TokensOf(c)

	ui.Column(c).FillWidth().Gap(12).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			display.Text(c, "导入外部插件", display.TextProps{FontSize: FontTitle, Strong: true})
			ui.Spacer(c)
			if app.pluginSmallButton(c, "重新扫描", "Rescan local plugins").Clicked() {
				app.ScanExternalAgents()
			}
		})

		display.Text(c, "扫描 ~/.claude/plugins、~/.codex/plugins 等目录，可软链引用或复制导入。",
			display.TextProps{FontSize: FontBody, Type: display.TextSecondary})

		switch {
		case app.PluginStoreState.IsScanningLocal:
			ui.Row(c).FillWidth().Height(90).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				display.Text(c, "正在扫描本地插件…", display.TextProps{FontSize: FontBody, Type: display.TextSecondary})
			})

		case len(app.PluginStoreState.DiscoveredLocal) == 0:
			app.renderPluginStoreEmpty(c, "未发现可导入的 Claude Code 或 Codex 插件")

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

					if app.pluginSmallButton(c, "软链导入", "Symlink import "+found.Manifest.Name).Clicked() {
						app.ImportExternalPlugin(found, plugin.ImportModeSymlink)
					}
					if app.pluginSmallButton(c, "复制导入", "Copy import "+found.Manifest.Name).Clicked() {
						app.ImportExternalPlugin(found, plugin.ImportModeCopy)
					}
				})
			}
		}
	})
}

// renderPluginManageView 插件管理：真实安装记录 + 内置插件两段，开关即真实生效。
func (app *ChatApp) renderPluginManageView(c *ui.Context) {
	tk := theme.TokensOf(c)
	if app.PluginStore == nil {
		app.renderPluginStoreEmpty(c, "插件存储未初始化")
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
		display.Text(c, fmt.Sprintf("插件管理 · 已安装 %d · 内置 %d", len(installedRecords), len(builtins)),
			display.TextProps{FontSize: FontTitle, Strong: true})

		if len(installedRecords) == 0 && len(builtins) == 0 {
			app.renderPluginStoreEmpty(c, "还没有安装任何插件")
			return
		}

		if len(installedRecords) > 0 {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				display.Text(c, fmt.Sprintf("已安装 %d", len(installedRecords)),
					display.TextProps{FontSize: FontBody, Type: display.TextSecondary})
				ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary)
				for _, record := range installedRecords {
					app.renderManageRow(c, record.ID, record.Name, record.Version,
						record.Marketplace, record.InstallPath, record.Enabled, false)
				}
			})
		}

		if len(builtins) > 0 {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				display.Text(c, fmt.Sprintf("内置 %d", len(builtins)),
					display.TextProps{FontSize: FontBody, Type: display.TextSecondary})
				ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary)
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
					display.Tag(c, "内置", display.TagProps{Size: theme.Small, Variant: display.TagBorderless})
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
			if app.pluginSmallButton(c, "更新", "Update "+id).Clicked() {
				app.UpdatePlugin(entry)
			}
		}

		// 内置插件不提供卸载（随应用分发），只允许停用；用户安装的插件可卸载。
		if !builtin {
			if app.pluginSmallButton(c, "卸载", "Uninstall "+id).Clicked() {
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
	tk := theme.TokensOf(c)

	ui.Column(c).FillWidth().Gap(8).Children(func() {
		display.Text(c, fmt.Sprintf("运行诊断（%d）", len(diags)), display.TextProps{FontSize: FontTitle, Strong: true})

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

				ui.Column(c).FillWidth().Padding(8, 10).Radius(8).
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
			display.Text(c, "插件配置", display.TextProps{FontSize: FontTitle, Strong: true})
			ui.Spacer(c)
			display.Text(c, state.UserConfigPluginID, display.TextProps{
				FontSize: FontCaption, Type: display.TextSecondary, Rows: 1,
			})
		})
		display.Text(c, "配置仅保存在本地；保存后会重新加载该插件的 MCP 服务。", display.TextProps{
			FontSize: FontSmall, Type: display.TextSecondary,
		})

		if state.UserConfigError != "" {
			display.Text(c, state.UserConfigError, display.TextProps{
				FontSize: FontSmall, Type: display.TextDanger,
			})
		}

		ui.Scroll(c).Vertical().MaxHeight(360).FillWidth().Children(func() {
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
		})

		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Spacer(c)
			if app.pluginSmallButton(c, "取消", "Cancel plugin config").Clicked() {
				app.ClosePluginUserConfig()
				return
			}
			if app.pluginPrimaryButton(c, "保存", "Save plugin config").Clicked() {
				app.SavePluginUserConfig()
			}
		})
	})
}
