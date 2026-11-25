package ui

import (
	"fmt"
	"math"
	"sort"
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

// composer 视觉常量：完整规则见 docs/ui-reference/12-go-composer-layout-spec.md。
// 输入区只由外卡定义一层表面；浮层复用同一套菜单皮肤，避免卡片、胶囊、弹层各自叠边框。
const (
	composerRadius        float32 = 16
	composerControlHeight float32 = 28
	composerControlRadius float32 = 6
	// modelMenuWidth 是模型面板的固定宽度（左右分栏布局：左侧供应商列表，右侧模型列表及参数）。
	modelMenuWidth         float32 = 480
	modelMenuHeight        float32 = 340
	modelMenuProviderWidth float32 = 140
	composerMenuRadius     float32 = 10
	composerMenuPadding    float32 = 6

	// composerCompactWidth 是工具栏进入压缩态（只留图标）的卡片宽度阈值。
	// 实测：卡片 <520 时模型触发器会被挤成零宽甚至移到窗口外，
	// 压缩态至少保住可点击性（docs/ui-reference/13 §6.2）。
	composerCompactWidth float32 = 560
)

// composerPopover 是输入区弹层的统一外壳。
// Lobe 的默认 Popover 会额外加 12px 内边距和深阴影；这里保留相同的点击切换、
// 外部点击与 Escape 关闭语义，但把表面交给 composerMenuShell 控制。
func composerPopover(c *ui.Context, anchor ui.Element, open *bool, content func()) ui.Element {
	if anchor.Clicked() {
		*open = !*open
	}
	tk := theme.TokensOf(c)
	return ui.PopoverBase(c, anchor, open, func(panel ui.Element) {
		panel.AttachTo(anchor, ui.AnchorTopStart, ui.AnchorBottomStart).Margin(0, 0, 6, 0).AttachedOrigin()
		composerMenuShell(panel, tk)
		panel.Children(content)
	})
}

// composerMenuShell 定义所有 composer 弹层的共同表面：
// BgElevated + 10px 圆角 + 弱 1px 轮廓 + 中性阴影。菜单内部用间距和细分隔线分组，
// 不再给每行套独立卡片。
func composerMenuShell(panel ui.Element, tk *theme.Tokens) {
	panel.Padding(composerMenuPadding).Radius(composerMenuRadius).
		Background(tk.BgElevated).Border(1, tk.BorderSecondary).
		Shadow(0, 10, 28, 0, ui.RGBA(0, 0, 0, 0.18))
}

// composerTrigger 是工具栏文本选择的共同触发器：默认透明，悬停或展开时才出现浅填充。
// 这样输入区的视觉重心停留在正文，而不是三个常驻胶囊。
func composerTrigger(c *ui.Context, tk *theme.Tokens, open bool, label string) ui.Element {
	trigger := ui.ButtonBase(c).Height(composerControlHeight).Padding(0, 8).
		Radius(composerControlRadius).Cursor(ui.CursorPointer).Label(label)
	if trigger.Hovered() || open {
		trigger.Background(tk.FillTertiary)
	}
	return trigger
}

// composerMenuRowState 设置菜单行的背景：选中态只用极弱填充，悬停态再略微增强。
// 菜单通过勾选或前景色表达选中，不依赖一整块高对比底色。
func composerMenuRowState(row ui.Element, tk *theme.Tokens, selected bool) {
	switch {
	case row.Pressed():
		row.Background(tk.FillSecondary)
	case row.Hovered():
		row.Background(tk.FillTertiary)
	case selected:
		row.Background(tk.FillQuaternary)
	}
}

// renderComposer 渲染底部主输入卡片（原版 P0-5 Composer）。
// 对齐 docs/ui-reference/04-composer.md 及原版实景效果：
// 1. 外层独立大圆角卡片（Radius 16），带微弱边框与阴影；
// 2. 宽度与消息流严格同轴（草稿态与会话态同宽，避免首条消息造成跳变）；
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

	// 工具栏压缩档位按输入卡宽度决定：窄卡只放图标，避免触发器被挤成零宽。
	// 阈值来自实测（<520 时模型触发器已不可点击，见 docs/ui-reference/13 §6.2）。
	app.composerCompact = cardWidth < composerCompactWidth

	// 主输入卡片是输入区唯一的表面层级：不在这里叠多套阴影，也不让子输入控件再画边框。
	card := composerSurface(ui.Column(c).Width(cardWidth), tk)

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
		ui.Column(c).MinHeight(48).MaxHeight(160).FillWidth().Children(func() {
			// TextAreaBase 不画自己的背景、边框和圆角；输入区的外观完全由外卡承担。
			// 最小高度必须落在真正的 TextArea 上：只给父 Column 设 MinHeight 时，
			// 输入控件仍只有一行高，点击 48px 区域的下半部分无法聚焦。
			in := ui.TextAreaBase(c, &app.Input).Lines(1, 8).MinHeight(48).FocusRing(false).
				Label("消息输入").
				Placeholder("提出任何问题，/ 唤起技能与工作流...").
				PlaceholderColor(tk.TextPlaceholder).
				FontSize(FontInput).TextColor(tk.Text)
			// 菜单导航与发送键统一走 ChatApp：流式中 Enter 会入队而不是丢弃。
			in.OnTextKey(func(k ui.TextKey) bool {
				return app.handleComposerKey(k)
			})
			// 剪贴板图片：粘贴时若剪贴板里有图片，直接收成附件并吞掉这次粘贴，
			// 不让空文本插进正文（mygo 的 OnPaste 对纯图片剪贴板给出的 text 是空串）。
			// 纯文本照常粘贴（返回 false）。
			in.OnPaste(func(text string) bool {
				return app.pasteClipboardImage(text)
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
		ui.Row(c).FillWidth().Height(32).AlignItems(ui.Center).Gap(4).Children(func() {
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
					row := ui.ButtonBase(c).FillWidth().Padding(6, 8).Radius(tk.BorderRadiusSM).Cursor(ui.CursorPointer)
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
						row := ui.ButtonBase(c).FillWidth().Padding(6, 8).Radius(tk.BorderRadiusSM).Cursor(ui.CursorPointer)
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
// 优先用草稿归属；未归属项目时退回当前会话的项目/工作区；仍无则用默认内部工作区。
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
	defaultWs := config.DefaultWorkspaceDir()
	return workspaceDisplayName(defaultWs), defaultWs
}

// renderPlusButton 底部工具栏「+」动作按钮
func (app *ChatApp) renderPlusButton(c *ui.Context) {
	trigger := action.ActionIcon(c, lucide.Plus(), action.ActionIconProps{
		BlockSize: composerControlHeight,
		GlyphSize: 14,
		Title:     "添加文件或上下文",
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

// 执行档位的展示元数据。key 直接取 config 常量，避免字符串在菜单、权限服务、
// 配置文件三处各写一遍后漂移；顺序即菜单顺序（越靠前越保守）。
//
// 注意：**计划模式不在这里**。它是与档位并列的独立开关（面板首行勾选项），
// 不属于四选一。历史上曾把 plan 当成档位之一，见 docs/config/settings-spec.md §7。
var availableModes = []modeOption{
	{
		key:   config.PermissionModeBuild,
		title: "变更前确认",
		desc:  "改文件前先问我。",
		icon:  lucide.Hand,
	},
	{
		key:   config.PermissionModeGuarded,
		title: "自主模式",
		desc:  "在有风险时询问",
		icon:  lucide.Shield,
	},
	{
		key:   config.PermissionModeYolo,
		title: "完全访问",
		desc:  "减少确认次数。",
		icon:  lucide.ShieldAlert,
	},
}

// modeOptionOf 按 key 查档位展示元数据；未知 key 回落到配置默认档位。
func modeOptionOf(key string) modeOption {
	for _, opt := range availableModes {
		if opt.key == key {
			return opt
		}
	}
	return modeOptionOf(config.DefaultPermissionMode)
}

// renderModeSelector 执行模式触发器与弹出面板。
//
// 面板结构对齐原版：首行是「计划模式」独立勾选项，分隔线后才是权限档位单选。
// 计划与档位是两个独立事实（见 docs/config/settings-spec.md §7），不能混在同一组单选里。
func (app *ChatApp) renderModeSelector(c *ui.Context) {
	tk := theme.TokensOf(c)

	currentMode := app.PermissionMode
	if currentMode == "" {
		currentMode = config.DefaultPermissionMode
	}
	currOpt := modeOptionOf(currentMode)

	trigger := composerTrigger(c, tk, app.ModeMenuOpen, "执行模式")

	// 压缩态：只留图标，把宽度让给输入区；语义色仍保留，风险等级不能因变窄而丢失。
	if app.composerCompact {
		trigger.Width(composerControlHeight)
		trigger.Children(func() {
			icon := display.Icon(c, currOpt.icon(), display.IconProps{Size: display.IconSmall})
			if color, ok := modeTriggerColor(currOpt.key, tk); ok {
				icon.TextColor(color)
			}
		})
	} else {
		trigger.Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
				icon := display.Icon(c, currOpt.icon(), display.IconProps{Size: display.IconSmall})
				// 高权限档位必须持续显示风险色，不能只在 hover 时出现。
				if color, ok := modeTriggerColor(currOpt.key, tk); ok {
					icon.TextColor(color)
				}
				title := display.Text(c, currOpt.title, display.TextProps{FontSize: FontSmall, Strong: true})
				if color, ok := modeTriggerColor(currOpt.key, tk); ok {
					title.TextColor(color)
				}
				display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: display.IconSmall})
			})
		})
	}

	composerPopover(c, trigger, &app.ModeMenuOpen, func() {
		ui.Column(c).Width(256).Gap(2).Children(func() {
			app.renderPlanModeRow(c, tk)
			ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary).Margin(4, 2)
			for _, item := range availableModes {
				opt := item
				isSelected := opt.key == currentMode

				itemBtn := ui.ButtonBase(c).FillWidth().Padding(8, 8).Radius(composerControlRadius).
					Cursor(ui.CursorPointer)
				composerMenuRowState(itemBtn, tk, isSelected)

				if itemBtn.Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(10).Children(func() {
						icon := display.Icon(c, opt.icon(), display.IconProps{Size: 16})
						if color, ok := modeTriggerColor(opt.key, tk); ok {
							icon.TextColor(color)
						}

						ui.Column(c).Grow(1).Gap(2).Children(func() {
							title := display.Text(c, opt.title, display.TextProps{FontSize: FontBody, Strong: true})
							if color, ok := modeTriggerColor(opt.key, tk); ok {
								title.TextColor(color)
							}
							display.Text(c, opt.desc, display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
						})

						if isSelected {
							display.Icon(c, lucide.Check(), display.IconProps{Size: display.IconSmall})
						}
					})
				}).Clicked() {
					// 完全访问是高权限档位，必须先二次确认。
					app.requestSwitchMode(opt.key)
				}
			}
		})
	})

	// Plan marker：处于计划模式时，在触发器右侧给出可取消的入口。
	// 灯泡在 hover/focus 时变 X，表达「点这里退出」。
	ctrl := app.currentPlanCtrlLocked()
	isPlan := app.PlanEnabled || (ctrl != nil && ctrl.IsInPlanMode())
	if isPlan {
		ui.Box(c).Width(1).Height(12).Background(tk.Border).Margin(2, 0)
		marker := ui.ButtonBase(c).Height(composerControlHeight).Padding(0, 8).
			Radius(composerControlRadius).Cursor(ui.CursorPointer).Label("取消计划模式")
		if marker.Hovered() {
			marker.Background(tk.FillTertiary)
		}
		marker.Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
				if marker.Hovered() || marker.Focused() {
					display.Icon(c, lucide.X(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextSecondary)
				} else {
					display.Icon(c, lucide.Lightbulb(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextSecondary)
				}
				display.Text(c, "计划", display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
			})
		})
		if marker.Clicked() {
			app.setPlanEnabled(false)
		}
	}
}

// renderPlanModeRow 渲染面板首行的「计划模式」勾选项。
// 它是与权限档位并列的独立开关，所以用方框勾选而不是单选圆点。
func (app *ChatApp) renderPlanModeRow(c *ui.Context, tk *theme.Tokens) {
	ctrl := app.currentPlanCtrlLocked()
	isPlan := app.PlanEnabled || (ctrl != nil && ctrl.IsInPlanMode())

	row := ui.ButtonBase(c).FillWidth().Padding(8, 8).Radius(composerControlRadius).
		Cursor(ui.CursorPointer).Label("切换计划模式")
	composerMenuRowState(row, tk, false)
	row.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(10).Children(func() {
			// 勾选框：方角框 + 选中时实心对勾。
			box := ui.Box(c).Size(16, 16).Radius(3).Margin(0, 2, 0, 0).
				Border(1, tk.BorderSecondary).AlignItems(ui.Center).Justify(ui.Center)
			if isPlan {
				box.Background(tk.Primary).Border(1, tk.Primary)
			}
			box.Children(func() {
				if isPlan {
					display.Icon(c, lucide.Check(), display.IconProps{Size: 11}).TextColor(tk.PrimaryForeground)
				}
			})
			ui.Column(c).Grow(1).Gap(2).Children(func() {
				display.Text(c, "计划模式", display.TextProps{FontSize: FontBody, Strong: true})
				display.Text(c, "先出方案再动手，批准后才编辑文件。",
					display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
			})
		})
	})
	if row.Clicked() {
		app.setPlanEnabled(!isPlan)
	}
}

// modeTriggerColor 返回档位的语义色与是否需要着色：自主模式蓝、完全访问 warning。
// 高权限必须让人一眼看见风险，颜色不随 hover 回退。
func modeTriggerColor(mode string, tk *theme.Tokens) (ui.Color, bool) {
	switch mode {
	case config.PermissionModeGuarded:
		return tk.Blue, true
	case config.PermissionModeYolo:
		return tk.Warning, true
	default:
		return ui.Color{}, false
	}
}

// renderContextUsageIndicator 上下文容量圆环触发器与弹层卡片。
//
// 触发器本身携带用量信息：图标是百分比圆环（底环 + 进度弧），而不是静态图标。
// 无可用用量时整体不渲染——原版在「上下文 / Coding Plan / Start Plan 三者皆无」时
// 返回 null；Go 侧没有额度段，所以判断条件是 used<=0（不能判断对象为 nil，
// contextUsage() 总会给出一个看起来合法的 0%）。
func (app *ChatApp) renderContextUsageIndicator(c *ui.Context) {
	tk := theme.TokensOf(c)
	used, window, pct := app.contextUsage()

	// 没有真实用量时不渲染触发器：显示一个 0% 圆环会让用户以为用量就是 0。
	if used <= 0 || window <= 0 {
		return
	}

	breakdown := app.LastBreakdown
	denom := app.contextBreakdownDenom()
	if denom == 0 {
		// 没有分类数据时至少把已知占用归入「消息」。
		breakdown.Messages = used
		breakdown.Total = used
		denom = used
	}
	// 旧会话的分类可能超过真实 Total：展示与条形都必须按真实总量归一，
	// 否则会出现「消息 99.3%」但顶部占用只有 5% 的自相矛盾。
	app.LastBreakdown = breakdown.Normalize()
	denom = app.contextBreakdownDenom()

	trigger := ui.ButtonBase(c).Size(composerControlHeight, composerControlHeight).
		Radius(composerControlRadius).AlignItems(ui.Center).Justify(ui.Center).
		Cursor(ui.CursorPointer).Label("Context usage")
	if trigger.Hovered() || app.ContextMenuOpen {
		trigger.Background(tk.FillTertiary)
	}

	trigger.Children(func() {
		contextUsageRing(c, tk, pct)
	})

	composerPopover(c, trigger, &app.ContextMenuOpen, func() {
		ui.Column(c).Width(320).Gap(8).Children(func() {
			// 标题与真实使用量（最近一次请求的 prompt tokens / 当前模型窗口）。
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				display.Text(c, "上下文容量", display.TextProps{FontSize: FontBody, Strong: true})
				ui.Spacer(c)
				display.Text(c, fmt.Sprintf("%s/%s (%.1f%%)", formatTokens(used), formatTokens(window), pct),
					display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
			})

			// 分段色阶进度条：按各来源占比拆段，颜色逐级变浅。
			// 比单色条更能看出「谁在吃上下文」，也避免整条都是同一个高饱和色。
			totalCap := window
			if totalCap <= 0 {
				totalCap = denom
			}
			app.renderContextBreakdownBar(c, tk, totalCap)
			app.renderContextBreakdownRows(c, tk, denom)

			// 缓存命中率：只有明显收益（≥78%）时才展示，低命中率不干扰容量判断。
			if cache := formatCacheHitRate(app.cachedRatio()); cache != "" {
				ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary).Margin(2, 0)
				ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
					display.Text(c, "平均缓存命中率", display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
					ui.Spacer(c)
					display.Text(c, cache, display.TextProps{FontSize: FontSmall, Strong: true})
				})
			}
		})
	})
}

// contextUsageRing 画触发器里的百分比圆环。
// 底环用弱前景色铺满，进度弧按 pct 填充，起点在 12 点方向顺时针展开。
func contextUsageRing(c *ui.Context, tk *theme.Tokens, pct float64) {
	const (
		ringSize = float32(16)
		stroke   = float32(2)
	)
	ui.Box(c).Size(ringSize, ringSize).Draw(func(p *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		radius := (min32(r.W, r.H) - stroke) / 2

		// 底环：整圈弱色，让低用量时也能看清环的形状。
		p.StrokePolyline(circlePoints(cx, cy, radius, 0, 1, 48), stroke, fadeColor(tk.TextTertiary, 0.45))

		// 进度弧：从 12 点方向（-0.25 圈）开始顺时针。
		frac := float32(math.Min(math.Max(pct, 0), 100) / 100)
		if frac <= 0 {
			return
		}
		segments := int(48 * frac)
		if segments < 2 {
			segments = 2
		}
		p.StrokePolyline(circlePoints(cx, cy, radius, -0.25, frac, segments), stroke, tk.TextSecondary)
	})
}

// circlePoints 生成圆弧折线点。start 是起始比例（0 = 3 点方向，-0.25 = 12 点方向），
// frac 是弧长占比，segments 是分段数。
func circlePoints(cx, cy, radius, start, frac float32, segments int) [][2]float32 {
	pts := make([][2]float32, 0, segments+1)
	for i := 0; i <= segments; i++ {
		t := start + frac*float32(i)/float32(segments)
		angle := 2 * math.Pi * float64(t)
		pts = append(pts, [2]float32{
			cx + radius*float32(math.Cos(angle)),
			cy + radius*float32(math.Sin(angle)),
		})
	}
	return pts
}

// min32 返回两个 float32 的较小值。
func min32(a, b float32) float32 {
	if a < b {
		return a
	}
	return b
}

// fadeColor 按比例把颜色向透明方向混合，用于弱化的装饰元素。
func fadeColor(c ui.Color, alpha float32) ui.Color {
	c.A = uint8(float32(c.A) * alpha)
	return c
}

// contextSourceColor 取上下文来源的第 i 档颜色。
//
// 修复背景（用户报障「上下文菜单那里没有不同颜色，现在都是同一个颜色」）：
// 旧实现把每段都画成 tk.Text，只靠透明度递减区分，视觉上就是同一个灰色条，
// 圆点行也一样。分类本来就是为了「一眼看出谁在吃上下文」，颜色必须真的不同。
//
// 复用 usageChartColors 的色序（Blue/Cyan/Purple/Red/Geekblue/Green），
// 让「上下文来源」与「使用统计的模型色」在同一个应用里用同一套色板；
// 两侧都按 rows 的稳定顺序取色，所以进度条段落与下面的圆点行始终一一对应。
func contextSourceColor(tk *theme.Tokens, i int) ui.Color {
	return usageChartColor(tk, i)
}

// renderContextBreakdownBar 画分段进度条：每段一个色相。
//
// 旧实现是单色 + 透明度阶梯，占比小的段几乎看不见；现在每段取不同色相，
// 与下方圆点行同色，读者可以横向对照「这段是谁」。
func (app *ChatApp) renderContextBreakdownBar(c *ui.Context, tk *theme.Tokens, totalCap int) {
	if totalCap <= 0 {
		return
	}
	rows := app.contextBreakdownRows()
	segments := make([]float32, 0, len(rows))
	for _, row := range rows {
		if row.tokens <= 0 {
			continue
		}
		segments = append(segments, float32(row.tokens)/float32(totalCap))
	}

	const barHeight = float32(8)
	ui.Box(c).FillWidth().Height(barHeight).Radius(barHeight / 2).Clip().
		Background(tk.FillTertiary).Draw(func(p *ui.Painter, r ui.Rect) {
		if len(segments) == 0 {
			return
		}

		// 计算总占比与绘制宽度；低用量时保留最小可见宽度（4px），避免微小占比完全不可见。
		totalFrac := float32(0)
		for _, frac := range segments {
			totalFrac += frac
		}
		totalW := r.W * totalFrac
		scale := float32(1)
		const minVisibleW = float32(4)
		if totalW > 0 && totalW < minVisibleW {
			scale = minVisibleW / totalW
		}

		x := r.X
		maxX := r.X + r.W
		for i, frac := range segments {
			w := r.W * frac * scale
			if w <= 0 {
				continue
			}
			if x+w > maxX {
				w = maxX - x
			}
			p.Fill(ui.Rect{X: x, Y: r.Y, W: w, H: r.H}, contextSourceColor(tk, i), barHeight/2)
			x += w
			if x >= maxX {
				break
			}
		}
	})
}

// contextBreakdownRow 是上下文来源的一行展示数据。
type contextBreakdownRow struct {
	label  string
	tokens int
}

// contextBreakdownRows 返回按占比降序排列的来源列表。
// 排序必须在「已知占用归入消息」的兜底之后做，否则单来源兜底会排在首位之外。
func (app *ChatApp) contextBreakdownRows() []contextBreakdownRow {
	b := app.LastBreakdown
	rows := []contextBreakdownRow{
		{"消息", b.Messages},
		{"系统提示词", b.SystemPrompt},
		{"其他", b.Other},
		{"技能", b.Skills},
		{"系统工具", b.SystemTools},
		{"MCP 工具", b.MCPTools},
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].tokens > rows[j].tokens })
	return rows
}

// renderContextBreakdownRows 渲染来源分类行（圆点 + 名称 + 右侧占比，无背景）。
// 圆点颜色与进度条分段一一对应：同序取 contextSourceColor，读者才能横向对照。
func (app *ChatApp) renderContextBreakdownRows(c *ui.Context, tk *theme.Tokens, denom int) {
	if denom <= 0 {
		ui.Row(c).FillWidth().Padding(2, 0).Children(func() {
			display.Text(c, "还没有可用的用量数据", display.TextProps{
				Type: display.TextSecondary, FontSize: FontSmall,
			})
		})
		return
	}
	rows := app.contextBreakdownRows()
	// 色标索引只在「实际画出的行」上递增，与进度条里 segments 的索引口径一致：
	// 跳过的 0 值行不占颜色位，否则条形与圆点会错位。
	colorIdx := 0
	ui.Column(c).FillWidth().Gap(4).Children(func() {
		for _, row := range rows {
			if row.tokens <= 0 {
				continue
			}
			r := row
			dot := contextSourceColor(tk, colorIdx)
			colorIdx++
			rowPct := float64(row.tokens) / float64(denom) * 100
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Box(c).Size(6, 6).Radius(1.5).Background(dot)
				display.Text(c, r.label, display.TextProps{FontSize: FontSmall})
				ui.Spacer(c)
				display.Text(c, fmt.Sprintf("%.1f%%", rowPct), display.TextProps{
					Type: display.TextSecondary, FontSize: FontSmall,
				})
			})
		}
	})
}

// formatCacheHitRate 把缓存命中率格式化成展示文本；低于展示阈值时返回空串。
//
// 阈值 78%：低于这个值的命中率对「要不要压缩上下文」没有指导意义，
// 只会让面板更吵（原版 contextUsage.tsx 的 CACHE_HIT_RATE_DISPLAY_THRESHOLD）。
func formatCacheHitRate(ratio float64) string {
	const displayThreshold = 78.0
	if ratio < displayThreshold {
		return ""
	}
	return fmt.Sprintf("%.1f%%", ratio)
}

// renderModelSelector 模型与思考档位选择触发器。
//
// 触发器的两态：关闭时显示「模型名 + 档位」，展开时换成居中的「选择模型」，
// 并锁住展开前测得的宽度，避免按钮在开合时抖动（对齐原版 ComposerTriggerTransition）。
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

	trigger := composerTrigger(c, tk, app.ModelMenuOpen, "选择模型")
	// 展开态锁宽：用上一帧实测宽度，取 128 下限，避免长模型名把按钮撑得过宽。
	if app.ModelMenuOpen && app.modelTriggerWidth <= 0 {
		if b := trigger.LayoutBounds(); b.W > 0 {
			app.modelTriggerWidth = b.W
		}
	}
	if w := app.modelTriggerWidth; w > 0 && app.ModelMenuOpen {
		trigger.Width(w)
	}
	if app.composerCompact && !app.ModelMenuOpen {
		trigger.Width(composerControlHeight)
	}

	trigger.Children(func() {
		if app.ModelMenuOpen {
			// 展开态：整块换成居中的「选择模型」，与关闭态的模型名交接。
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				display.Text(c, "选择模型", display.TextProps{
					Type: display.TextSecondary, FontSize: FontSmall,
				})
			})
			return
		}
		// 压缩态：模型名与档位文字都收起，只留供应商 logo；没有 logo 时用 Package 图标兜底，
		// 保证按钮仍有可点击的可见内容（零宽按钮用户点不到）。
		if app.composerCompact {
			if app.CurrentProviderLogo != "" {
				ui.Icon(c, providerLogo(app.CurrentProviderLogo)).Size(14, 14)
			} else {
				display.Icon(c, lucide.Package(), display.IconProps{Size: display.IconSmall})
			}
			return
		}
		ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
			if app.CurrentProviderLogo != "" {
				ui.Icon(c, providerLogo(app.CurrentProviderLogo)).Size(14, 14)
			}
			display.Text(c, modelName, display.TextProps{FontSize: FontSmall, Strong: true, Rows: 1})
			display.Text(c, thought, display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
			display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: display.IconSmall})
		})
	})

	composerPopover(c, trigger, &app.ModelMenuOpen, func() {
		// 左右布局：左侧供应商列表，右侧模型列表 + 推理强度 + 管理入口。
		ui.Row(c).Width(modelMenuWidth).Height(modelMenuHeight).Gap(0).Children(func() {
			app.renderModelProviderColumn(c, tk)
			ui.Box(c).Width(1).FillHeight().Background(tk.BorderSecondary).Margin(0, 4)
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).FillHeight().Gap(4).Children(func() {
				app.renderModelListBody(c, tk)
				app.renderEffortSelector(c, tk)
				ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary).Margin(2, 2)
				app.renderManageModelsRow(c, tk)
			})
		})
	})
	// 关闭后清空测量值，下次展开重新测。
	if !app.ModelMenuOpen {
		app.modelTriggerWidth = 0
	}
}

// renderModelProviderColumn 渲染面板左侧的供应商列表（左右分栏的一级入口）。
//
// 点击某个供应商只切换右侧模型列表的展示范围，不改变当前选择（选择仍由模型行决定）。
// 选中范围记在 app.ModelMenuProviderID，空串表示「全部」。
func (app *ChatApp) renderModelProviderColumn(c *ui.Context, tk *theme.Tokens) {
	ui.Column(c).Width(modelMenuProviderWidth).FillHeight().Children(func() {
		ui.Row(c).Height(24).Padding(2, 6).AlignItems(ui.Center).Children(func() {
			display.Text(c, "供应商", display.TextProps{Type: display.TextSecondary, FontSize: FontCaption, Strong: true})
		})

		ui.Scroll(c).Vertical().FillWidth().Grow(1).Basis(0).TrackScroll(&app.ModelProviderScroll).Children(func() {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				opt := func(key, label string, logoSVG *ui.SVG, unready bool) {
					selected := app.ModelMenuProviderID == key
					btn := ui.ButtonBase(c).FillWidth().Height(30).Padding(0, 8).Radius(composerControlRadius).
						AlignItems(ui.Center).Justify(ui.Start).Gap(6).
						Cursor(ui.CursorPointer).Label("筛选供应商 " + label)
					composerMenuRowState(btn, tk, selected)
					btn.Children(func() {
						if logoSVG != nil {
							ui.Icon(c, logoSVG).Size(14, 14)
						} else {
							ui.Icon(c, lucide.Layers()).Size(14, 14)
						}
						display.Text(c, label, display.TextProps{
							FontSize: FontSmall, Strong: selected, Rows: 1,
						}).Grow(1).Basis(0).MinWidth(0)
						if unready {
							display.Icon(c, lucide.CircleAlert(), display.IconProps{Size: 12}).TextColor(tk.Warning)
						}
					})
					if btn.Clicked() {
						app.ModelMenuProviderID = key
					}
				}

				opt("", "全部", nil, false)
				for i := range app.MenuProviders {
					p := &app.MenuProviders[i]
					if p.Disabled || len(p.EnabledModels()) == 0 {
						continue
					}
					opt(p.ID, p.Name, providerConfigLogo(p), !p.Ready())
				}
			})
		})
	})
}

// renderModelListBody 渲染当前筛选范围内的模型（单行：logo + 模型名 + 档位 + 状态）。
//
// 点模型行**不关面板**：用户可以在同一个面板里继续调思考档位（对齐原版）。
// 唯一关闭路径是点面板外部、Esc，或点「管理模型」。
func (app *ChatApp) renderModelListBody(c *ui.Context, tk *theme.Tokens) {
	ui.Column(c).FillWidth().Grow(1).Basis(0).MinWidth(0).Gap(1).Children(func() {
		ui.Row(c).Height(24).Padding(2, 6).AlignItems(ui.Center).Children(func() {
			display.Text(c, "模型", display.TextProps{Type: display.TextSecondary, FontSize: FontCaption, Strong: true})
		})

		ui.Scroll(c).Vertical().FillWidth().Grow(1).Basis(0).Children(func() {
			ui.Column(c).FillWidth().Gap(1).Children(func() {
				shown := 0
				for i := range app.MenuProviders {
					p := &app.MenuProviders[i]
					if p.Disabled {
						continue
					}
					// 供应商筛选：只展示当前选中的那一家。
					if app.ModelMenuProviderID != "" && app.ModelMenuProviderID != p.ID {
						continue
					}
					for _, model := range p.EnabledModels() {
						m := model
						shown++
						selected := p.ID == app.CurrentProviderID && m.ID == app.CurrentModel
						label, displayName := modelLabelWithID(m)
						fullTip := m.ID
						if displayName != "" && displayName != m.ID {
							fullTip = m.ID + " (" + displayName + ")"
						}
						row := ui.ButtonBase(c).FillWidth().Height(32).Padding(0, 8).Radius(composerControlRadius).
							AlignItems(ui.Center).Justify(ui.Start).Gap(8).
							Cursor(ui.CursorPointer).Label("选择模型 " + m.ID).Tooltip(fullTip)
						composerMenuRowState(row, tk, selected)
						row.Children(func() {
							ui.Icon(c, providerConfigLogo(p)).Size(14, 14).Shrink(0)
							// 主标签一律用模型 ID，展示名作为辅助说明放在后面；超长时单行平滑截断，并支持 hover tooltip
							ui.Row(c).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Center).Gap(6).Children(func() {
								display.Text(c, label, display.TextProps{FontSize: FontSmall, Rows: 1})
								if displayName != "" {
									display.Text(c, displayName, display.TextProps{
										Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
									})
								}
							})
							if !p.Ready() {
								display.Icon(c, lucide.CircleAlert(), display.IconProps{Size: 12}).
									TextColor(tk.Warning).Shrink(0)
							} else if selected {
								display.Icon(c, lucide.Check(), display.IconProps{Size: 12}).
									TextColor(tk.Text).Shrink(0)
							}
						})
						if row.Clicked() {
							// 未就绪的供应商：直接带去设置页配 Key，不留一个连不上的选择。
							if !p.Ready() {
								app.ModelMenuOpen = false
								app.OpenSettings(SettingsSectionModelProvider)
								return
							}
							// 关键差异：选模型后保持面板打开，方便继续调思考档位。
							app.ApplyModelSelection(p.ID, m.ID, app.reasoningForModel(m))
						}
					}
				}
				if shown == 0 {
					app.renderModelListEmpty(c, tk)
				}
			})
		})
	})
}

// renderModelListEmpty 渲染模型列表的空态。
//
// 按 settings-spec.md §1.4，没有可用模型是**正常状态**（未配置 Key 的供应商模型
// 全部 disabled），不是错误。这里给出下一步动作，而不是一句「没有已启用的模型」。
func (app *ChatApp) renderModelListEmpty(c *ui.Context, tk *theme.Tokens) {
	hasProvider := false
	for i := range app.MenuProviders {
		if !app.MenuProviders[i].Disabled {
			hasProvider = true
			break
		}
	}
	ui.Column(c).FillWidth().Padding(8, 8).Gap(4).Children(func() {
		if hasProvider {
			display.Text(c, "还没有可用的模型", display.TextProps{FontSize: FontSmall})
			display.Text(c, "先到设置页为供应商填入 API Key，模型会自动开启。",
				display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
		} else {
			display.Text(c, "还没有供应商", display.TextProps{FontSize: FontSmall})
			display.Text(c, "到设置页添加一个供应商并填入 API Key。",
				display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
		}
		goSettings := ui.ButtonBase(c).FillWidth().Height(28).Padding(0, 8).
			Radius(composerControlRadius).Cursor(ui.CursorPointer).Label("去设置页配置")
		if goSettings.Hovered() {
			goSettings.Background(tk.FillTertiary)
		}
		goSettings.Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				display.Icon(c, lucide.Settings2(), display.IconProps{Size: display.IconSmall}).
					TextColor(tk.TextSecondary)
				display.Text(c, "去设置页配置", display.TextProps{FontSize: FontSmall})
			})
		})
		if goSettings.Clicked() {
			app.ModelMenuOpen = false
			app.OpenSettings(SettingsSectionModelProvider)
		}
	})
}

// renderManageModelsRow 渲染面板底部的「管理模型」入口。
func (app *ChatApp) renderManageModelsRow(c *ui.Context, tk *theme.Tokens) {
	manage := ui.ButtonBase(c).FillWidth().Height(30).Padding(0, 8).Radius(composerControlRadius).
		AlignItems(ui.Center).Justify(ui.Start).Gap(8).
		Cursor(ui.CursorPointer).Label("管理模型")
	composerMenuRowState(manage, tk, false)
	manage.Children(func() {
		display.Icon(c, lucide.Settings2(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextSecondary)
		display.Text(c, "管理模型", display.TextProps{FontSize: FontSmall})
	})
	if manage.Clicked() {
		app.ModelMenuOpen = false
		app.OpenSettings(SettingsSectionModelProvider)
	}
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

	ui.Column(c).FillWidth().Padding(2, 2).Gap(4).Children(func() {
		// 紧凑标题行：档位是当前模型的属性，不是弹层标题。
		// 模型名已经在触发器和列表里出现两次，这里不再重复大号展示。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			display.Text(c, "推理强度", display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
			ui.Spacer(c)
			if len(levels) == 0 {
				display.Text(c, "—", display.TextProps{FontSize: FontSmall, Strong: true}).
					TextColor(tk.TextSecondary)
				return
			}
			display.Text(c, app.ThoughtLevel, display.TextProps{FontSize: FontSmall, Strong: true}).
				TextColor(tk.Text)
		})

		if !ok || len(levels) == 0 {
			ui.Row(c).FillWidth().Padding(2, 0).Children(func() {
				display.Text(c, "当前模型不支持推理强度", display.TextProps{
					Type: display.TextSecondary, FontSize: FontSmall,
				})
			})
			return
		}

		// 单一档位没有可调范围：不画滑杆，避免假装可调（对齐原版 isFixedThoughtLevel）。
		if len(levels) == 1 {
			return
		}

		// 宽滑杆（对齐 docs/ui-reference/13 §4.5）：轨道 + 档位圆点 + 白色滑块。
		// 分级配色，最高档走绿→蓝渐变；切换档位时滑块位置带过渡动画。
		// 旧实现是每段 3px 的细条，看不出层级也没有动效。
		activeIndex := -1
		for i, level := range levels {
			if ReasoningLevelLabel(level) == app.ThoughtLevel {
				activeIndex = i
			}
		}
		renderEffortSlider(c, tk, len(levels), activeIndex, func(index int) {
			if index < 0 || index >= len(levels) {
				return
			}
			// 与选模型同理：改档位不关面板。
			app.ApplyModelSelection(provider.ID, model.ID, levels[index])
		})

	})
}

// currentMenuProvider 返回当前选中供应商（来自菜单缓存）
func (app *ChatApp) currentMenuProvider() *config.ProviderConfig {
	for i := range app.MenuProviders {
		p := &app.MenuProviders[i]
		if p.ID == app.CurrentProviderID {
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
	levels := config.ReasoningLevelsSorted(model.ReasoningLevels)
	return levels[len(levels)-1]
}

// renderSendOrStopButton 原生圆形发送 / 停止按钮（28×28，Radius 14）
//
// 修复背景（用户 2026-11-19 截图报障）：有内容时底色用 tk.Primary，而浅色主题的
// Primary 是近黑色（RGB 34,34,34），箭头图标又没设前景色、继承到近黑的 tk.Text，
// 于是渲染成「黑底黑箭头」几乎看不见。原版按钮的前景是 PrimaryForeground，
// 必须成对设置底色与前景；无内容时底色退回 FillSecondary 且前景降到
// TextQuaternary，表达「不可发送」而不是「看不见的按钮」。
func (app *ChatApp) renderSendOrStopButton(c *ui.Context) {
	tk := theme.TokensOf(c)

	if app.isStreamingLocked() {
		hasInput := strings.TrimSpace(app.Input) != ""
		if !hasInput {
			// 正在流式生成且输入为空：错误色实心圆形停止按钮
			stopBtn := ui.ButtonBase(c).Size(28, 28).Radius(14).
				Background(tk.Error).AlignItems(ui.Center).Justify(ui.Center).
				Cursor(ui.CursorPointer).Label("Stop")
			if stopBtn.Hovered() {
				stopBtn.Background(tk.ErrorHover)
			}
			stopBtn.Children(func() {
				display.Icon(c, lucide.Square(), display.IconProps{Size: display.IconSmall}).
					TextColor(tk.PrimaryForeground)
			})
			if stopBtn.Clicked() {
				app.StopCurrentTurn()
			}
			return
		}

		// 正在流式且输入框有文字：展示紧凑停止与实时引导/发送按钮组
		ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
			stopBtn := ui.ButtonBase(c).Size(28, 28).Radius(14).
				Background(tk.ErrorFill).Border(1, tk.ErrorBorder).AlignItems(ui.Center).Justify(ui.Center).
				Cursor(ui.CursorPointer).Label("Stop Turn")
			if stopBtn.Hovered() {
				stopBtn.Background(tk.Error)
			}
			stopBtn.Children(func() {
				display.Icon(c, lucide.Square(), display.IconProps{Size: 12}).
					TextColor(tk.ErrorText)
			})
			if stopBtn.Clicked() {
				app.StopCurrentTurn()
			}

			steerBtn := ui.ButtonBase(c).Size(28, 28).Radius(14).
				Background(tk.Primary).AlignItems(ui.Center).Justify(ui.Center).
				Cursor(ui.CursorPointer).Label("Steer or Queue")
			if steerBtn.Hovered() {
				steerBtn.Background(tk.PrimaryHover)
			}
			steerBtn.Children(func() {
				display.Icon(c, lucide.ArrowUp(), display.IconProps{Size: display.IconSmall}).
					TextColor(tk.PrimaryForeground)
			})
			if steerBtn.Clicked() {
				prompt := strings.TrimSpace(app.Input)
				app.Input = ""
				app.SubmitSteerOrPrompt(prompt)
			}
		})
		return
	}

	canSend := strings.TrimSpace(app.Input) != ""
	bg := tk.FillSecondary
	fg := tk.TextQuaternary
	cursor := ui.CursorDefault

	if canSend {
		bg = tk.Primary
		// 强调底必须配强调前景，否则深色文字落在近黑底上等于隐形。
		fg = tk.PrimaryForeground
		cursor = ui.CursorPointer
	}

	sendBtn := ui.ButtonBase(c).Size(28, 28).Radius(14).
		Background(bg).AlignItems(ui.Center).Justify(ui.Center).
		Cursor(cursor).Label("Send")
	if canSend && sendBtn.Hovered() {
		sendBtn.Background(tk.PrimaryHover)
	}

	sendBtn.Children(func() {
		display.Icon(c, lucide.ArrowUp(), display.IconProps{Size: display.IconSmall}).TextColor(fg)
	})

	if canSend && sendBtn.Clicked() {
		prompt := strings.TrimSpace(app.Input)
		app.Input = ""
		app.SubmitPrompt(prompt)
	}
}

// handleComposerShortcuts 处理输入区工具栏的三条热键（对齐原版 toolbarShortcuts）。
//
//	Ctrl+M       → 打开模型面板
//	Ctrl+T       → 循环思考档位（不打开菜单）
//	Ctrl+Shift+M → 循环权限档位（yolo 仍走二次确认）
//
// 模态弹窗打开时不接管：确认流程里的按键应归弹窗，避免快捷键越过用户正在确认的操作。
func (app *ChatApp) handleComposerShortcuts(c *ui.Context) {
	if app.YoloConfirmOpen || app.CreateCronModalOpen || app.CreateOffPeakModalOpen ||
		app.CreateProjectModalOpen || app.TrustFolderModalOpen || app.RenameModalOpen ||
		app.SettingsOpen {
		return
	}
	// 设置页覆盖时它自己处理键盘，输入区热键不生效。
	if app.ActiveTab != 0 {
		return
	}

	// 打开模型面板（默认 Ctrl+M，支持自定义快捷键）
	if app.matchShortcut(c, config.ShortcutOpenModelMenu) || c.Shortcut(ui.Ctrl, ui.KeyM) {
		app.mu.Lock()
		app.ModelMenuOpen = !app.ModelMenuOpen
		// 打开模型面板时关掉其它面板，三个工具条菜单同一时刻只开一个。
		if app.ModelMenuOpen {
			app.ModeMenuOpen = false
			app.ContextMenuOpen = false
			app.PlusMenuOpen = false
		}
		app.mu.Unlock()
		return
	}

	// 循环思考档位（默认 Ctrl+T，支持自定义快捷键）
	if app.matchShortcut(c, config.ShortcutCycleThoughtLevel) || c.Shortcut(ui.Ctrl, ui.KeyT) {
		app.cycleThoughtLevel()
		return
	}

	// 循环权限档位（默认 Ctrl+Shift+M，支持自定义快捷键）
	if app.matchShortcut(c, config.ShortcutCyclePermission) || c.Shortcut(ui.Ctrl|ui.Shift, ui.KeyM) {
		app.cyclePermissionMode()
	}
}

// cycleThoughtLevel 按配置顺序切换到下一个思考档位。
//
// 只在当前模型确实声明了 ≥2 个档位时生效；单档模型没有可切换的值，
// 与面板里「不画滑杆」的规则一致。
func (app *ChatApp) cycleThoughtLevel() {
	app.mu.Lock()
	levels := config.ReasoningLevelsSorted(app.CurrentReasoningLevels)
	providerID, modelID := app.CurrentProviderID, app.CurrentModel
	app.mu.Unlock()

	if len(levels) < 2 || providerID == "" || modelID == "" {
		return
	}

	current := -1
	for i, level := range levels {
		if ReasoningLevelLabel(level) == app.ThoughtLevel {
			current = i
		}
	}
	next := levels[(current+1)%len(levels)]
	app.ApplyModelSelection(providerID, modelID, next)
}

// cyclePermissionMode 按 availableModes 的顺序切到下一个档位。
// 经过完全访问时仍走 requestSwitchMode 的二次确认，快捷键不能绕过安全护栏。
func (app *ChatApp) cyclePermissionMode() {
	app.mu.Lock()
	current := app.PermissionMode
	app.mu.Unlock()

	index := -1
	for i, opt := range availableModes {
		if opt.key == current {
			index = i
		}
	}
	if index < 0 {
		index = 0
	} else {
		index = (index + 1) % len(availableModes)
	}
	app.requestSwitchMode(availableModes[index].key)
}
