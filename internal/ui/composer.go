package ui

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"zcode-go/internal/config"
)

// renderComposer 渲染底部主输入卡片（原版 P0-5 Composer）。
// 对齐 docs/ui-reference/04-composer.md 及原版实景效果：
// 1. 外层独立大圆角卡片（Radius 16），带微弱边框与阴影；
// 2. 宽度与消息流严格同轴（草稿态限制 672px 居中，会话态对齐消息列）；
// 3. 多行自适应 TextArea，支持 Enter 发送与 Shift+Enter 换行；
// 4. 底部工具栏：
//   - 左侧：+ 动作按钮、四态权限模式下拉菜单（计划/变更前/自主/完全访问）；
//   - 右侧：上下文容量浮层指示器、模型与思考等级胶囊、原生圆形发送/停止按钮。
func (app *ChatApp) renderComposer(c *ui.Context, contentWidth float32, isDraft bool) {
	// 保持输入卡片与消息列同轴宽度（避免空态与会话态宽度跳变不一致）
	cardWidth := contentWidth

	ui.Row(c).FillWidth().Padding(0, 16, 16, 16).AlignItems(ui.Center).Children(func() {
		ui.Spacer(c)
		app.composerCard(c, cardWidth, isDraft)
		ui.Spacer(c)
	})
}

// composerCard 渲染 Composer 卡片本体（草稿态居中与会话态贴底共用）。
// isDraft 为 true 时在卡片顶部加 context header：项目 chip + Git 分支 chip + 「+」。
func (app *ChatApp) composerCard(c *ui.Context, cardWidth float32, isDraft bool) {
	tk := theme.TokensOf(c)

	// 主输入卡片容器（16px 大圆角，浮层高亮背景，浅细边框）
	card := ui.Column(c).Width(cardWidth).Radius(16).Background(tk.BgElevated).
		Border(1, tk.BorderSecondary).Padding(12, 14, 10, 14).Gap(8)
	tk.Elevate(card, theme.BoxShadowSecondary)

	// 草稿态输入卡是垂直居中的；终端抽屉上拉时要用它的底边封顶
	// （terminalDrawerCap）。取上一帧的布局盒，避免同一帧读到未定值。
	if isDraft {
		if b := card.LayoutBounds(); b.H > 0 {
			app.composerBottom = b.Y + b.H
		}
	}

	// 拖拽文件到输入卡即加入附件；DroppedFiles 同时把卡片注册为放置目标。
	dropped := card.DroppedFiles()
	if card.FileDragOver() {
		card.Border(1, tk.Primary)
	}
	if len(dropped) > 0 {
		app.addAttachmentPaths(dropped)
	}

	card.Children(func() {
		// 0. 草稿态 context header：项目名 + Git 分支（对齐 docs/ui-reference/04-composer.md §5.1）
		if isDraft {
			app.composerContextHeader(c, tk)
		}

		// 0.1 流式期间排队的消息（当前会话）
		app.renderQueueChips(c, tk)

		// 0.2 待发送附件 chip 行
		app.renderAttachmentRow(c, tk)

		// 0.3 / 与 @ 面板：位于输入框上方（对齐 ZCode），用上一帧光标推导开关。
		app.refreshComposerMenus()
		app.renderComposerMenus(c, tk)

		// 1. 多行文本编辑区域
		ui.Column(c).MinHeight(44).MaxHeight(160).FillWidth().Children(func() {
			in := ui.TextArea(c, &app.Input).Lines(1, 8).FocusRing(false).
				Placeholder("提出任何问题，/ 唤起技能与工作流...").
				PlaceholderColor(tk.TextPlaceholder).
				FontSize(FontInput).TextColor(tk.Text)
			// 菜单导航与发送键统一走 ChatApp：流式中 Enter 会入队而不是丢弃。
			in.OnTextKey(func(k ui.TextKey) bool {
				return app.handleComposerKey(k)
			})

			if isDraft {
				in.AutoFocus()
			}

			// 菜单选择写入 app.Input 后，在本帧恢复光标。
			if app.pendingCaretSet {
				in.SetTextSelection(app.pendingCaret, app.pendingCaret)
				app.pendingCaretSet = false
			}
			// 用光标位置推导菜单开关。
			if start, _ := in.TextSelection(); start >= 0 {
				app.composerCaret = start
			}
		})

		// 2. 底部功能工具栏
		ui.Row(c).FillWidth().Height(30).AlignItems(ui.Center).Gap(6).Children(func() {
			// 左侧 1: + 动作按钮
			app.renderPlusButton(c)

			// 左侧 2: 模式选择胶囊与弹出菜单 (计划模式 / 变更前确认 / 自主模式 / 完全访问)
			app.renderModeSelector(c)

			// 中间弹性空间
			ui.Spacer(c)

			// 右侧 1: 上下文容量小圆环与浮窗
			app.renderContextUsageIndicator(c)

			// 右侧 2: 当前模型与思考档位胶囊
			app.renderModelSelector(c)

			// 右侧 3: 原生圆形发送 / 停止按钮
			app.renderSendOrStopButton(c)
		})

	})
}

// composerContextHeader 草稿态的上下文条：项目 chip（文件夹 + 项目名 + 下拉箭头）、
// Git 分支 chip（分支图标 + 分支名 + 下拉箭头）与「+」入口。
//
// 独立任务（不属于任何项目）不渲染这一条：这类会话没有项目归属，项目 chip 只能
// 回落到进程 cwd，展示出来会让用户误以为任务绑定到了某个项目。
func (app *ChatApp) composerContextHeader(c *ui.Context, tk *theme.Tokens) {
	if !app.composerHasProject() {
		return
	}

	projectName, workspacePath := app.draftProjectContext()
	branch := workspaceRepoBranch(workspacePath)

	ui.Row(c).FillWidth().Height(28).AlignItems(ui.Center).Gap(6).Children(func() {
		// 项目 chip：草稿归属项目（未归属时显示当前工作区目录名）
		chipBg := tk.FillTertiary
		projectChip := ui.ButtonBase(c).Height(26).Padding(0, 8).Radius(13).
			Background(chipBg).Cursor(ui.CursorPointer)
		projectChip.Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
				display.Icon(c, lucide.Folder(), display.IconProps{Size: display.IconSmall})
				display.Text(c, projectName, display.TextProps{FontSize: FontSmall, Strong: true})
				display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: display.IconSmall})
			})
		})
		overlay.Popover(c, projectChip, &app.ComposerProjectMenuOpen, overlay.PopoverProps{Placement: overlay.Top}, func() {
			ui.Column(c).Width(240).Padding(4).Gap(2).Children(func() {
				for _, p := range app.Projects {
					proj := p
					row := ui.ButtonBase(c).FillWidth().Padding(6, 8).Radius(6).Cursor(ui.CursorPointer)
					if row.Hovered() {
						row.Background(tk.FillTertiary)
					}
					if row.Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
							display.Icon(c, lucide.Folder(), display.IconProps{Size: display.IconSmall})
							display.Text(c, proj.Name, display.TextProps{FontSize: FontSmall})
							ui.Spacer(c)
							if app.DraftProjectID == proj.ID {
								display.Icon(c, lucide.Check(), display.IconProps{Size: display.IconSmall})
							}
						})
					}).Clicked() {
						app.SetDraftProject(proj.ID)
						app.ComposerProjectMenuOpen = false
					}
				}
			})
		})

		// Git 分支 chip：只读展示当前分支；无 Git 仓库时显示「未初始化 Git」并禁用下拉。
		if branch != "" {
			branchChip := ui.ButtonBase(c).Height(26).Padding(0, 8).Radius(13).
				Background(tk.FillTertiary).Cursor(ui.CursorPointer).Label("Git 分支")
			branchChip.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
					display.Icon(c, lucide.GitBranch(), display.IconProps{Size: display.IconSmall})
					branchText := branch
					display.Text(c, branchText, display.TextProps{FontSize: FontSmall, Strong: true})
				})
			})
			overlay.Popover(c, branchChip, &app.BranchMenuOpen, overlay.PopoverProps{Placement: overlay.Top}, func() {
				// 打开菜单时刷新分支列表（1 秒 TTL，避免每帧 walk .git/refs）。
				if time.Since(app.BranchChoicesAt) > time.Second {
					app.RefreshBranches()
				}
				ui.Column(c).Width(260).Padding(4).Gap(2).Children(func() {
					display.Text(c, "切换分支", display.TextProps{FontSize: FontSmall, Strong: true})
					ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary).Margin(2, 0)
					if len(app.BranchChoices) == 0 {
						ui.Row(c).Padding(6, 8).Children(func() {
							display.Text(c, "未检测到本地分支", display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
						})
						return
					}
					for _, b := range app.BranchChoices {
						name := b
						isCurrent := name == branch
						row := ui.ButtonBase(c).FillWidth().Padding(6, 8).Radius(6).Cursor(ui.CursorPointer)
						if row.Hovered() {
							row.Background(tk.FillTertiary)
						}
						if row.Children(func() {
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
								display.Icon(c, lucide.GitBranch(), display.IconProps{Size: display.IconSmall})
								display.Text(c, name, display.TextProps{FontSize: FontSmall, Strong: isCurrent})
								ui.Spacer(c)
								if isCurrent {
									display.Icon(c, lucide.Check(), display.IconProps{Size: display.IconSmall})
								}
							})
						}).Clicked() {
							app.SwitchBranch(name)
						}
					}
				})
			})
		} else {
			ui.Row(c).Height(26).Padding(0, 8).Radius(13).Background(tk.FillTertiary).AlignItems(ui.Center).Gap(5).Children(func() {
				display.Icon(c, lucide.GitBranch(), display.IconProps{Size: display.IconSmall})
				display.Text(c, "未初始化 Git", display.TextProps{FontSize: FontSmall, Type: display.TextSecondary})
			})
		}

		ui.Spacer(c)

		// 右侧「+」：新建任务/添加上下文入口占位
		action.ActionIcon(c, lucide.Plus(), action.ActionIconProps{Size: theme.Small, Title: "添加项目或分支"})
	})
}

// composerHasProject 判断当前 Composer 是否绑定到项目。
// 草稿以 DraftProjectID/Name 为准；非草稿看当前会话的 ProjectID。
// 两者都为空即为「独立任务」，不展示项目与 Git 信息。
func (app *ChatApp) composerHasProject() bool {
	if strings.TrimSpace(app.DraftProjectID) != "" || strings.TrimSpace(app.DraftProjectName) != "" {
		return true
	}
	return app.CurrentSession != nil && strings.TrimSpace(app.CurrentSession.ProjectID) != ""
}

// draftProjectContext 返回草稿态要展示的项目名与工作区路径。
// 优先用草稿归属；未归属项目时退回当前会话的项目/工作区；仍无则用进程 cwd。
func (app *ChatApp) draftProjectContext() (projectName, workspacePath string) {
	if app.DraftProjectName != "" {
		return app.DraftProjectName, app.DraftWorkspacePath
	}
	if app.CurrentSession != nil {
		ws := app.workspacePathForSession(sessionMetaOf(app.CurrentSession))
		if app.CurrentSession.ProjectID != "" {
			if p := app.GetProject(app.CurrentSession.ProjectID); p != nil {
				return p.Name, ws
			}
		}
		return workspaceDisplayName(ws), ws
	}
	if app.DraftWorkspacePath != "" && app.DraftWorkspacePath != "." {
		return workspaceDisplayName(app.DraftWorkspacePath), app.DraftWorkspacePath
	}
	if cwd, err := os.Getwd(); err == nil {
		return workspaceDisplayName(cwd), cwd
	}
	return "当前目录", "."
}

// renderPlusButton 底部工具栏「+」动作按钮
func (app *ChatApp) renderPlusButton(c *ui.Context) {
	trigger := action.ActionIcon(c, lucide.Plus(), action.ActionIconProps{
		Size:  theme.Small,
		Title: "添加文件或上下文",
	})
	app.renderPlusMenu(c, trigger, theme.TokensOf(c))
}

// modeOption 权限/执行模式定义
type modeOption struct {
	key   string
	title string
	desc  string
	icon  func() *ui.SVG
}

var availableModes = []modeOption{
	{
		key:   "plan",
		title: "计划模式",
		desc:  "编辑前先出计划。",
		icon:  lucide.Lightbulb,
	},
	{
		key:   "build",
		title: "变更前确认",
		desc:  "改文件前先问我。",
		icon:  lucide.Hand,
	},
	{
		key:   "guarded",
		title: "自主模式",
		desc:  "在有风险时询问",
		icon:  lucide.Shield,
	},
	{
		key:   "yolo",
		title: "完全访问",
		desc:  "减少确认次数。",
		icon:  lucide.ShieldAlert,
	},
}

// renderModeSelector 执行模式下拉胶囊与弹出菜单
func (app *ChatApp) renderModeSelector(c *ui.Context) {
	tk := theme.TokensOf(c)

	currentMode := app.PermissionMode
	if currentMode == "" {
		currentMode = "yolo"
	}

	var currOpt modeOption
	for _, opt := range availableModes {
		if opt.key == currentMode {
			currOpt = opt
			break
		}
	}
	if currOpt.key == "" {
		currOpt = availableModes[3] // 默认为完全访问
	}

	// 胶囊触发按钮
	trigger := ui.ButtonBase(c).Height(26).Padding(0, 8).Radius(13).
		Background(tk.FillTertiary).Cursor(ui.CursorPointer)

	trigger.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
			display.Icon(c, currOpt.icon(), display.IconProps{Size: display.IconSmall})
			display.Text(c, currOpt.title, display.TextProps{FontSize: FontSmall, Strong: true})
			display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: display.IconSmall})
		})
	})

	// 弹出菜单卡片
	overlay.Popover(c, trigger, &app.ModeMenuOpen, overlay.PopoverProps{Placement: overlay.Top}, func() {
		ui.Column(c).Width(240).Padding(4).Gap(3).Children(func() {
			for _, item := range availableModes {
				opt := item
				isSelected := opt.key == currentMode

				itemBtn := ui.ButtonBase(c).FillWidth().Padding(6, 10).Radius(8).
					Cursor(ui.CursorPointer)

				if itemBtn.Hovered() {
					itemBtn.Background(tk.FillSecondary)
				} else if isSelected {
					itemBtn.Background(tk.FillTertiary)
				} else {
					itemBtn.Background(ui.Transparent)
				}

				if itemBtn.Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
						display.Icon(c, opt.icon(), display.IconProps{
							Size: display.IconSmall,
						})

						ui.Column(c).Grow(1).Gap(2).Children(func() {
							display.Text(c, opt.title, display.TextProps{FontSize: FontBody, Strong: true})
							display.Text(c, opt.desc, display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
						})

						if isSelected {
							display.Icon(c, lucide.Check(), display.IconProps{
								Size: display.IconSmall,
							})
						}
					})
				}).Clicked() {
					// 档位与计划模式的联动集中在 selectPermissionMode，避免各处各写一遍。
					app.selectPermissionMode(opt.key)
				}
			}
		})
	})
}

// renderContextUsageIndicator 上下文容量小圆环指示器与弹层卡片
func (app *ChatApp) renderContextUsageIndicator(c *ui.Context) {
	tk := theme.TokensOf(c)
	used, window, pct := app.contextUsage()
	breakdown := app.LastBreakdown
	denom := breakdown.Sum()
	if denom == 0 && used > 0 {
		// 没有分类数据时至少把已知占用归入「消息」。
		breakdown.Messages = used
		breakdown.Total = used
		denom = used
	}

	trigger := ui.ButtonBase(c).Size(26, 26).Radius(13).
		Background(tk.FillTertiary).AlignItems(ui.Center).Justify(ui.Center).
		Cursor(ui.CursorPointer).Label("Context usage")

	trigger.Children(func() {
		display.Icon(c, lucide.CircleDashed(), display.IconProps{Size: display.IconSmall})
	})

	overlay.Popover(c, trigger, &app.ContextMenuOpen, overlay.PopoverProps{Placement: overlay.Top}, func() {
		ui.Column(c).Width(280).Padding(10, 12).Gap(8).Children(func() {
			// 标题与真实使用量（最近一次请求的 prompt tokens / 当前模型窗口）。
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				display.Text(c, "上下文容量", display.TextProps{FontSize: FontBody, Strong: true})
				ui.Spacer(c)
				display.Text(c, fmt.Sprintf("%s/%s (%.1f%%)", formatTokens(used), formatTokens(window), pct),
					display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
			})

			// 胶囊进度条：按真实百分比绘制。
			progressWidth := float32(256 * pct / 100)
			if used > 0 && progressWidth < 4 {
				progressWidth = 4
			}
			ui.Row(c).FillWidth().Height(6).Radius(3).Background(tk.FillSecondary).Children(func() {
				if progressWidth > 0 {
					ui.Box(c).Width(progressWidth).FillHeight().Radius(3).Background(tk.Primary)
				}
			})

			if denom > 0 {
				rows := []struct {
					label  string
					tokens int
				}{
					{"消息", breakdown.Messages},
					{"系统工具", breakdown.SystemTools},
					{"MCP 工具", breakdown.MCPTools},
					{"其他", breakdown.Other},
					{"技能", breakdown.Skills},
					{"系统提示词", breakdown.SystemPrompt},
				}
				for _, row := range rows {
					rowPct := float64(row.tokens) / float64(denom) * 100
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Box(c).Size(6, 6).Radius(3).Background(tk.Primary)
						display.Text(c, row.label, display.TextProps{FontSize: FontSmall})
						ui.Spacer(c)
						display.Text(c, fmt.Sprintf("%.1f%%", rowPct), display.TextProps{
							Type: display.TextSecondary, FontSize: FontSmall,
						})
					})
				}

				ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary).Margin(2, 0)
				cache := "—"
				if ratio := app.cachedRatio(); ratio >= 0 {
					cache = fmt.Sprintf("%.1f%%", ratio)
				}
				ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
					display.Text(c, "平均缓存命中率", display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
					ui.Spacer(c)
					display.Text(c, cache, display.TextProps{FontSize: FontSmall, Strong: true})
				})
			} else {
				ui.Row(c).FillWidth().Padding(2, 0).Children(func() {
					display.Text(c, "还没有可用的用量数据", display.TextProps{
						Type: display.TextSecondary, FontSize: FontSmall,
					})
				})
			}
		})
	})
}

// renderModelSelector 模型与思考等级选择胶囊。
// 胶囊本身是单一触发区：显示模型名与思考档位，点击打开「推理强度 + 模型列表」面板。
func (app *ChatApp) renderModelSelector(c *ui.Context) {
	tk := theme.TokensOf(c)

	// 菜单打开时刷新一次供应商目录，避免每帧读磁盘。
	if app.ModelMenuOpen && !app.modelMenuLoaded {
		app.RefreshMenuProviders()
	}
	if !app.ModelMenuOpen {
		app.modelMenuLoaded = false
	}

	modelName := app.CurrentModelLabel
	if modelName == "" {
		modelName = app.CurrentModel
	}
	if modelName == "" {
		modelName = "选择模型"
	}
	thought := app.ThoughtLevel
	if thought == "" {
		thought = "—"
	}

	trigger := ui.ButtonBase(c).Height(26).Padding(0, 8).Radius(13).
		Background(tk.FillTertiary).Cursor(ui.CursorPointer).Label("选择模型")
	trigger.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
			if app.CurrentProviderLogo != "" {
				ui.Icon(c, providerLogo(app.CurrentProviderLogo)).Size(14, 14)
			}
			display.Text(c, modelName, display.TextProps{FontSize: FontSmall, Strong: true, Rows: 1})
			display.Text(c, thought, display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
			display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: display.IconSmall})
		})
	})

	overlay.Popover(c, trigger, &app.ModelMenuOpen, overlay.PopoverProps{Placement: overlay.Top}, func() {
		ui.Column(c).Width(360).Padding(6).Gap(6).Children(func() {
			app.renderEffortSelector(c, tk)
			ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary)
			app.renderModelListBody(c, tk)
		})
	})
}

// renderModelListBody 渲染所有启用供应商的启用模型（平铺列表，带厂商前缀与思考档位）。
func (app *ChatApp) renderModelListBody(c *ui.Context, tk *theme.Tokens) {
	ui.Column(c).FillWidth().Gap(1).Children(func() {
		ui.Row(c).Height(26).Padding(6, 8).AlignItems(ui.Center).Children(func() {
			display.Text(c, "模型", display.TextProps{Type: display.TextSecondary, FontSize: FontCaption, Strong: true})
		})

		ui.Scroll(c).Vertical().MaxHeight(200).Children(func() {
			ui.Column(c).FillWidth().Gap(1).Children(func() {
				shown := 0
				for i := range app.MenuProviders {
					p := &app.MenuProviders[i]
					if p.Disabled {
						continue
					}
					for _, model := range p.EnabledModels() {
						m := model
						shown++
						selected := p.Name == app.CurrentProviderName && m.ID == app.CurrentModel
						row := ui.ButtonBase(c).FillWidth().Height(34).Padding(0, 8).Radius(6).
							AlignItems(ui.Center).Justify(ui.Start).Gap(8).
							Cursor(ui.CursorPointer).Label("选择模型 " + m.ID)
						if selected {
							row.Background(tk.FillSecondary)
						} else if row.Hovered() {
							row.Background(tk.FillTertiary)
						}
						row.Children(func() {
							// 厂商前缀：有 logo 用图标，没有则用厂商名文字。
							if p.Logo != "" {
								ui.Icon(c, providerLogo(p.Logo)).Size(16, 16)
							} else {
								display.Tag(c, p.Name, display.TagProps{Size: theme.Small, Color: display.TagGray})
							}
							display.Text(c, m.DisplayName(), display.TextProps{FontSize: FontSmall, Rows: 1})
							ui.Spacer(c)
							if level := app.modelRowLevel(p, m, selected); level != "" {
								display.Text(c, level, display.TextProps{
									Type: display.TextSecondary, FontSize: FontCaption,
								})
							}
							if !p.Ready() {
								display.Icon(c, lucide.CircleAlert(), display.IconProps{Size: 12}).
									TextColor(tk.Warning)
							} else if selected {
								display.Icon(c, lucide.Check(), display.IconProps{Size: 12}).TextColor(tk.Text)
							}
						})
						if row.Clicked() {
							app.ModelMenuOpen = false
							if !p.Ready() {
								app.OpenSettings(SettingsSectionModelProvider)
								return
							}
							app.ApplyModelSelection(p.ID, m.ID, app.reasoningForModel(m))
						}
					}
				}
				if shown == 0 {
					ui.Row(c).Padding(6, 8).Children(func() {
						display.Text(c, "没有已启用的模型", display.TextProps{
							Type: display.TextSecondary, FontSize: FontSmall,
						})
					})
				}
			})
		})

		ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary).Margin(2, 4)

		manage := ui.ButtonBase(c).FillWidth().Height(28).Padding(0, 8).Radius(6).
			AlignItems(ui.Center).Justify(ui.Start).Gap(8).
			Cursor(ui.CursorPointer).Label("管理模型")
		if manage.Hovered() {
			manage.Background(tk.FillTertiary)
		}
		manage.Children(func() {
			display.Icon(c, lucide.Settings2(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.TextSecondary)
			display.Text(c, "管理模型", display.TextProps{FontSize: FontSmall})
		})
		if manage.Clicked() {
			app.ModelMenuOpen = false
			app.OpenSettings(SettingsSectionModelProvider)
		}
	})
}

// modelRowLevel 返回模型列表行末尾展示的思考档位。
// 当前模型显示用户已选档位；其它模型显示其默认最高档，作为可选能力提示。
func (app *ChatApp) modelRowLevel(p *config.ProviderConfig, m config.ModelSpec, selected bool) string {
	if selected {
		return app.ThoughtLevel
	}
	if len(m.ReasoningLevels) == 0 {
		return ""
	}
	levels := config.ReasoningLevelsSorted(m.ReasoningLevels)
	if len(levels) == 0 {
		return ""
	}
	return ReasoningLevelLabel(levels[len(levels)-1])
}

// renderEffortSelector 推理强度选择器：大号档位 + 当前模型 + 可点击档位轨道。
func (app *ChatApp) renderEffortSelector(c *ui.Context, tk *theme.Tokens) {
	provider := app.currentMenuProvider()
	var (
		model config.ModelSpec
		ok    bool
	)
	if provider != nil {
		model, ok = provider.ModelByID(app.CurrentModel)
	}
	levels := []string(nil)
	if ok {
		levels = config.ReasoningLevelsSorted(model.ReasoningLevels)
	}

	ui.Column(c).FillWidth().Padding(2, 4).Gap(4).Children(func() {
		// 顶部：大号档位 + 重置按钮。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Spacer(c)
			display.Text(c, app.ThoughtLevel, display.TextProps{FontSize: FontTitle, Strong: true}).TextColor(tk.Warning)
			ui.Spacer(c)
			if len(levels) > 0 {
				reset := ui.ButtonBase(c).Size(22, 22).Radius(11).AlignItems(ui.Center).
					Justify(ui.Center).Cursor(ui.CursorPointer).Label("重置推理强度")
				reset.Children(func() {
					display.Icon(c, lucide.RotateCcw(), display.IconProps{Size: 12}).TextColor(tk.TextTertiary)
				})
				if reset.Clicked() {
					app.ApplyModelSelection(provider.ID, model.ID, levels[len(levels)-1])
				}
			}
		})

		ui.Row(c).FillWidth().Justify(ui.Center).Children(func() {
			name := app.CurrentModelLabel
			if name == "" {
				name = app.CurrentModel
			}
			display.Text(c, name, display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
		})

		if !ok || len(levels) == 0 {
			ui.Row(c).FillWidth().Padding(2, 0).Children(func() {
				display.Text(c, "当前模型不支持推理强度", display.TextProps{
					Type: display.TextSecondary, FontSize: FontSmall,
				})
			})
			return
		}

		// 档位轨道：每段可点击，已选档位及其左侧用强调色。
		activeIndex := -1
		for i, level := range levels {
			if ReasoningLevelLabel(level) == app.ThoughtLevel {
				activeIndex = i
			}
		}
		ui.Row(c).FillWidth().Height(20).Radius(10).Background(tk.FillTertiary).
			AlignItems(ui.Center).Padding(0, 8).Children(func() {
			for i, level := range levels {
				idx := i
				lvl := level
				spot := ui.ButtonBase(c).Grow(1).Basis(0).Height(24).
					AlignItems(ui.Center).Justify(ui.Center).
					Cursor(ui.CursorPointer).Label("思考强度 " + ReasoningLevelLabel(level))
				spot.Children(func() {
					color := tk.FillSecondary
					if idx <= activeIndex {
						color = tk.Warning
					}
					ui.Box(c).FillWidth().Height(4).Radius(2).Background(color)
				})
				if spot.Clicked() {
					app.ApplyModelSelection(provider.ID, model.ID, lvl)
				}
			}
		})

	})
}

// currentMenuProvider 返回当前选中供应商（来自菜单缓存）
func (app *ChatApp) currentMenuProvider() *config.ProviderConfig {
	for i := range app.MenuProviders {
		p := &app.MenuProviders[i]
		if p.Name == app.CurrentProviderName {
			return p
		}
	}
	return nil
}

// reasoningForModel 为某个模型挑选默认思考档位（当前档位在其支持列表内则沿用）
func (app *ChatApp) reasoningForModel(model config.ModelSpec) string {
	if len(model.ReasoningLevels) == 0 {
		return ""
	}
	for _, level := range model.ReasoningLevels {
		if ReasoningLevelLabel(level) == app.ThoughtLevel {
			return level
		}
	}
	return config.ReasoningLevelsSorted(model.ReasoningLevels)[len(model.ReasoningLevels)-1]
}

// renderSendOrStopButton 原生圆形发送 / 停止按钮（28×28，Radius 14）
func (app *ChatApp) renderSendOrStopButton(c *ui.Context) {
	tk := theme.TokensOf(c)

	if app.IsStreaming {
		// 正在流式生成输出：红/深色停止方块按钮
		stopBtn := ui.ButtonBase(c).Size(28, 28).Radius(14).
			Background(ui.RGBA(239, 68, 68, 0.9)).AlignItems(ui.Center).Justify(ui.Center).
			Cursor(ui.CursorPointer).Label("Stop")

		stopBtn.Children(func() {
			display.Icon(c, lucide.Square(), display.IconProps{Size: display.IconSmall})
		})

		if stopBtn.Clicked() {
			app.StopCurrentTurn()
		}
		return
	}

	canSend := strings.TrimSpace(app.Input) != ""
	bg := tk.FillSecondary
	cursor := ui.CursorDefault

	if canSend {
		bg = tk.Primary
		cursor = ui.CursorPointer
	}

	sendBtn := ui.ButtonBase(c).Size(28, 28).Radius(14).
		Background(bg).AlignItems(ui.Center).Justify(ui.Center).
		Cursor(cursor).Label("Send")

	sendBtn.Children(func() {
		display.Icon(c, lucide.ArrowUp(), display.IconProps{Size: display.IconSmall})
	})

	if canSend && sendBtn.Clicked() {
		prompt := strings.TrimSpace(app.Input)
		app.Input = ""
		app.SubmitPrompt(prompt)
	}
}
