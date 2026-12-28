package ui

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// composer 视觉常量：完整规则见 docs/ui-reference/12-go-composer-layout-spec.md。
// 输入区只由外卡定义一层表面；浮层复用同一套菜单皮肤，避免卡片、胶囊、弹层各自叠边框。
const (
	composerRadius        float32 = 16
	composerControlHeight float32 = 28
	// composerControlRadius 是**菜单行**的圆角（浮层里的列表项），不是工具栏控件的形状。
	// 工具栏控件（`+`、模式、模型、容量）与草稿态上下文 chip 统一用 composerPillRadius，
	// 让悬停填充在整张卡里保持同一种「椭圆胶囊」形状；过去底部用 6px 方角、
	// 顶部 chip 用全圆角，两处 hover 观感不一致（用户反馈「两个效果不一样」）。
	composerControlRadius float32 = 6
	// composerPillRadius 是工具栏控件与上下文 chip 的全圆角半径（28px 高 → 14px 半径）。
	composerPillRadius float32 = composerControlHeight / 2
	// modelMenuWidth 是模型面板的固定宽度（左右分栏布局：左侧供应商列表，右侧模型列表及参数）。
	modelMenuWidth         float32 = 480
	modelMenuHeight        float32 = 340
	modelMenuProviderWidth float32 = 140
	composerMenuRadius     float32 = 10
	composerMenuPadding    float32 = 6

	// branchMenuMaxHeight 是分支下拉列表的可视高度上限（约 9 行），超出后滚动。
	// 面板本身还会被窗口剩余空间裁得更矮；列表必须放在滚动容器里才能跟着收缩，
	// 否则分支一多就会溢出面板背景压到输入框上。
	branchMenuMaxHeight float32 = 300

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
	tk := themeutil.Of(c)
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
// 圆角与草稿态上下文 chip 相同（全圆角），保证上下两排的 hover 形状一致。
func composerTrigger(c *ui.Context, tk *theme.Tokens, open bool, label string) ui.Element {
	trigger := ui.ButtonBase(c).Height(composerControlHeight).Padding(0, 8).
		Radius(composerPillRadius).Cursor(ui.CursorPointer).Label(label)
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
		ui.Column(c).Width(cardWidth).Children(func() {
			// 队列面板是输入卡上方的独立表面：它参与布局把输入卡顶上去，
			// 但用负下边距让输入卡压住它的底边，形成原版「面板接在输入框上沿」的衔接。
			if !isDraft {
				app.renderQueuePanel(c)
				// 状态胶囊行（对齐原版 ComposerStatusRow）：待办/文件变更/活跃子代理。
				app.renderComposerStatusRow(c)
			}
			app.composerCard(c, cardWidth, isDraft)
		})
		ui.Spacer(c)
	})
}

// composerCard 渲染 Composer 卡片本体（草稿态居中与会话态贴底共用）。
// isDraft 为 true 时在卡片顶部加 context header：项目 chip + Git 分支 chip + 「+」。
func (app *ChatApp) composerCard(c *ui.Context, cardWidth float32, isDraft bool) {
	tk := themeutil.Of(c)

	// 工具栏压缩档位按输入卡宽度决定：窄卡只放图标，避免触发器被挤成零宽。
	// 阈值来自实测（<520 时模型触发器已不可点击，见 docs/ui-reference/13 §6.2）。
	app.composerCompact = cardWidth < composerCompactWidth

	// 主输入卡片是输入区唯一的表面层级：不在这里叠多套阴影，也不让子输入控件再画边框。
	card := composerSurface(ui.Column(c).Width(cardWidth), tk)

	// / 与 @ 面板是浮在输入卡上方的独立弹层，不参与卡片布局。
	// 旧实现把它们内联在卡片 Column 里，展开时整张卡被撑高、输入框被压到面板下方
	// （空态最明显）。浮层只覆盖卡片上方的区域，输入框的位置与高度都不变。
	// 开关由上一帧光标推导，必须在构建面板前刷新。
	app.refreshComposerMenus()
	app.renderComposerMenus(c, card, cardWidth, tk)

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

		// 0. 排队消息原位编辑状态条：说明正在编辑哪条消息，并提供取消。
		app.renderQueueEditBar(c, tk)

		// 0.1 已启用知识库常驻胶囊（本轮对话可检索的资料范围）
		app.renderKnowledgeEnabledRow(c, tk)

		// 0.2 待发送附件 chip 行
		app.renderAttachmentRow(c, tk)

		// 1. 多行文本编辑区域
		// Key 固定包裹层与输入框的元素身份：mygo 的 state 按位置（父 id + 子序号）
		// 复用，而附件行、排队 chip、草稿 context header 都会在输入框上方插入或移除节点。
		// 位置一变，输入框就会继承同位置上文本段落的 editor（只读、caret=0），
		// setText 只把光标 clamp 下来，下一帧 refreshComposerMenus 拿 0 解析以 @ 开头的输入就会错位。
		c.Key("composer-input-wrap")
		ui.Column(c).MinHeight(48).MaxHeight(160).FillWidth().Children(func() {
			// TextAreaBase 不画自己的背景、边框和圆角；输入区的外观完全由外卡承担。
			// 最小高度必须落在真正的 TextArea 上：只给父 Column 设 MinHeight 时，
			// 输入控件仍只有一行高，点击 48px 区域的下半部分无法聚焦。
			c.Key("composer-input")
			in := ui.TextAreaBase(c, &app.Input).Lines(1, 8).MinHeight(48).FocusRing(false).
				Bind(&app.composerFocusedHandle).
				Label(locales.ComposerInputLabel()).
				Placeholder(app.composerPlaceholder()).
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
			// @文件 与 /技能 在输入框内直接上色（文件蓝、技能紫），
			// 让「已附加了什么上下文」一眼可见——此前只有裸文本，
			// 与图一的视觉层级差距很大。文本仍可正常编辑。
			if ranges := composerHighlightRanges(app.Input, tk); len(ranges) > 0 {
				in.TextRanges(ranges...)
			}
			// 语音输入的临时尾部用次要色：已定稿前缀保持正文色，只有还在变的
			// 尾部变浅，用户一眼看出「这段还会被最终结果替换」。
			if r, ok := app.voiceInterimRange(tk); ok {
				in.TextRanges(r)
			}

			if isDraft {
				in.AutoFocus()
			}

			// 发送后把焦点交还输入框：发送按钮与停止按钮共用同一个树位置，
			// 焦点留在按钮上时，流式中的 Enter/Space 会直接停掉本轮
			// （见 focusComposerFrames 的注释）。
			if app.focusComposerFrames > 0 {
				in.Focus()
				app.focusComposerFrames--
			}

			// 菜单选择写入 app.Input 后，在本帧恢复光标。
			if app.pendingCaretSet {
				// 点菜单行会把焦点移到行上（ButtonBase 可聚焦）。候选写回后
				// 用户要继续打字，焦点必须交还输入框——不能指望面板关闭时
				// 输入框重建带来的 AutoFocus 副作用，那正是加 Key 后消失的东西。
				in.Focus()
				in.SetTextSelection(app.pendingCaret, app.pendingCaret)
				// 直接以 pendingCaret 为准，不再回读 TextSelection：这一帧编辑器
				// 可能还没接住新文本（nativeDirty / 节点状态重建），回读会被 clamp
				// 到旧长度，甚至在空缓冲区上读回 0——下一帧 refreshComposerMenus
				// 就会拿 0 去解析以 @ 开头的输入，把触发符前的字符误当成 query。
				app.composerCaret = app.pendingCaret
				app.pendingCaretSet = false
			} else if _, caret := in.TextAnchorCaret(); caret >= 0 {
				// 必须用 TextAnchorCaret 的 caret 而不是 TextSelection 的 start：
				// 后者是排序后的选择区起点。Ctrl+A 全选时 anchor=0、caret=len，
				// 取 start 会把 composerCaret 记成 0，下一帧解析以 @ 开头的输入
				// 就会得到错误的空 token（用户实测的全选后状态错乱）。
				app.composerCaret = caret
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

			// 右侧 3: 语音输入（仅配置了语音模型时出现）
			app.renderComposerVoiceButton(c)

			// 右侧 4: 原生圆形发送 / 停止按钮
			app.renderSendOrStopButton(c)
		})

	})
}

// composerHeaderChip 草稿上下文条上的幽灵胶囊：默认无底色，悬停或菜单展开时才出现
// 弱填充。原版 WorkspaceShellLayout 的项目/分支 chip 用 rounded-full + hover:bg-hover，
// 常驻实心底会让头部比正文更抢眼（用户反馈「输入框上面太丑」）。
func composerHeaderChip(c *ui.Context, tk *theme.Tokens, open bool, label string) ui.Element {
	chip := ui.ButtonBase(c).Height(composerControlHeight).Padding(0, 8).
		Radius(composerPillRadius).Cursor(ui.CursorPointer).Label(label)
	if chip.Hovered() || open {
		chip.Background(tk.FillTertiary)
	}
	return chip
}

// composerContextHeader 草稿态的上下文条，单行排布（对齐原版 contextHeader）：
// 左起项目 chip、Git 分支 chip、「+」；右端是 worktree 开关。
//
// 独立任务（不属于任何项目）不渲染这一条：这类会话没有项目归属，项目 chip 只能
// 回落到进程 cwd，展示出来会让用户误以为任务绑定到了某个项目。
func (app *ChatApp) composerContextHeader(c *ui.Context, tk *theme.Tokens) {
	// 伙伴主会话不显示这条上下文栏。
	//
	// 伙伴的 workspace 是它自己的 Home 区（不是用户的项目），展示成「项目 chip +
	// 未初始化 Git」只会让人以为要在这里挑项目，而且伙伴会话的项目也不该被切换。
	// 与「独立任务不显示」是同一类判断：没有可切换的项目归属就别画。
	if app.automationIsAssistantSession() {
		return
	}
	if !app.composerHasProject() {
		return
	}

	projectName, workspacePath := app.draftProjectContext()
	branch := workspaceRepoBranch(workspacePath)

	ui.Row(c).FillWidth().Height(composerControlHeight).AlignItems(ui.Center).Gap(2).Children(func() {
		// 项目 chip：草稿归属项目（未归属时显示当前工作区目录名）
		projectChip := composerHeaderChip(c, tk, app.ComposerProjectMenuOpen, locales.ComposerSwitchProject())
		projectChip.Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				display.Icon(c, lucide.Folder(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextTertiary)
				display.Text(c, projectName, display.TextProps{FontSize: FontBody})
				display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextTertiary)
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
			branchChip := composerHeaderChip(c, tk, app.BranchMenuOpen, locales.ComposerGitBranch())
			branchChip.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					display.Icon(c, lucide.GitBranch(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextTertiary)
					branchText := branch
					display.Text(c, branchText, display.TextProps{FontSize: FontBody})
					display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextTertiary)
				})
			})
			overlay.Popover(c, branchChip, &app.BranchMenuOpen, overlay.PopoverProps{Placement: overlay.Top}, func() {
				// 打开菜单时刷新分支列表（1 秒 TTL，避免每帧 walk .git/refs）。
				if time.Since(app.BranchChoicesAt) > time.Second {
					app.RefreshBranches()
				}
				// 分支行不能直接摊在面板里：Popover 面板的高度会被窗口剩余空间
				// 裁短（mygo attachTo），普通容器不会跟着收缩，分支一多就整块
				// 溢出面板背景。标题/分隔线/「Git 图谱」保持固定，只让列表滚动。
				display.Text(c, locales.ComposerSwitchBranch(), display.TextProps{FontSize: FontSmall, Strong: true}).Margin(4, 4, 2, 4)
				ui.Box(c).Width(252).Height(1).Background(tk.BorderSecondary).Margin(4, 4)
				ui.Scroll(c).Vertical().Width(252).Margin(0, 4).
					MaxHeight(branchMenuMaxHeight).Shrink(1).Children(func() {
					ui.Column(c).FillWidth().Gap(2).Children(func() {
						if len(app.BranchChoices) == 0 {
							ui.Row(c).Padding(6, 8).Children(func() {
								display.Text(c, locales.ComposerNoLocalBranches(), display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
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

				// 底部「Git 图谱」：与原版 GitBranchSwitcher 一致，从这个菜单进图谱。
				// 放在分支列表之后、与列表隔一条分割线，避免和切分支操作混在一起。
				ui.Box(c).Width(252).Height(1).Background(tk.BorderSecondary).Margin(4, 4)
				graphRow := ui.ButtonBase(c).Width(252).Margin(0, 4).Padding(6, 8).
					Radius(tk.BorderRadiusSM).Cursor(ui.CursorPointer)
				if graphRow.Hovered() {
					graphRow.Background(tk.FillTertiary)
				}
				if graphRow.Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
						display.Icon(c, lucide.GitGraph(), display.IconProps{Size: display.IconSmall}).
							TextColor(tk.TextSecondary)
						display.Text(c, locales.ComposerGitGraph(), display.TextProps{FontSize: FontSmall})
					})
				}).Clicked() {
					app.BranchMenuOpen = false
					// 用本帧算出的 workspacePath，而不是 BranchTargetPath：
					// 后者要等 RefreshBranches 写过才有值，菜单刚打开时会拿到空/旧目录。
					app.OpenGitGraphForPath(workspacePath)
				}
			})
		} else {
			// 非 Git 目录：与「未初始化 Git」同形但不带悬停反馈，避免看起来可点击。
			ui.Row(c).Height(composerControlHeight).Padding(0, 8).AlignItems(ui.Center).Gap(6).Children(func() {
				display.Icon(c, lucide.GitBranch(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextTertiary)
				display.Text(c, locales.ComposerGitNotInitialized(), display.TextProps{FontSize: FontBody, Type: display.TextSecondary})
			})
		}

		// 分支旁「+」：原版的 composer-edit-project，点开「编辑项目」弹窗。
		// 只在草稿归属到真实项目时可点（独立任务没有可编辑的项目）。
		app.renderComposerEditProjectButton(c, tk)

		ui.Spacer(c)

		// 右端 worktree 开关：与左侧 chip 同排，不在下方另起一行
		// （旧实现把勾选项单独放一行并给它套实心底，头部因此高出一截且重心偏移）。
		app.renderDraftWorktreeToggle(c, tk)
	})
}

// renderComposerEditProjectButton 渲染草稿头部「+」：打开当前项目的编辑弹窗。
//
// 对应原版 ProjectComposerMenu 里的 composer-edit-project（`<Plus>` + 「编辑项目」）。
// 草稿没有归属项目（独立任务）时不渲染：没有可编辑的对象，点开只会是一张空表单。
func (app *ChatApp) renderComposerEditProjectButton(c *ui.Context, tk *theme.Tokens) {
	app.mu.Lock()
	projectID := app.DraftProjectID
	if projectID == "" && app.CurrentSession != nil {
		projectID = app.CurrentSession.ProjectID
	}
	app.mu.Unlock()
	if projectID == "" {
		return
	}

	btn := ui.ButtonBase(c).Size(composerControlHeight, composerControlHeight).
		Radius(composerPillRadius).AlignItems(ui.Center).Justify(ui.Center).
		Cursor(ui.CursorPointer).Label(locales.ComposerEditProject())
	if btn.Hovered() {
		btn.Background(tk.FillTertiary)
	}
	btn.Children(func() {
		display.Icon(c, lucide.Plus(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextTertiary)
	})
	overlay.Tooltip(c, btn, locales.ComposerEditProject(), overlay.TooltipProps{Placement: overlay.Top})
	if btn.Clicked() {
		app.OpenEditProject(projectID)
	}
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

// renderPlusButton 底部工具栏「+」动作按钮。
//
// 不用 action.ActionIcon：它的 BlockSize 固定配 6px 圆角，与上方上下文 chip 的全圆角
// 胶囊形状不一致（同一张卡里两种 hover 形状）。这里手写 ButtonBase 以复用
// composerPillRadius，悬停底色也与 chip / 其它触发器统一为 FillTertiary。
func (app *ChatApp) renderPlusButton(c *ui.Context) {
	tk := themeutil.Of(c)
	trigger := ui.ButtonBase(c).Size(composerControlHeight, composerControlHeight).
		Radius(composerPillRadius).AlignItems(ui.Center).Justify(ui.Center).
		Cursor(ui.CursorPointer).Label(locales.ComposerAddContext())
	if trigger.Hovered() || app.PlusMenuOpen {
		trigger.Background(tk.FillTertiary)
	}
	trigger.Children(func() {
		display.Icon(c, lucide.Plus(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextTertiary)
	})
	overlay.Tooltip(c, trigger, locales.ComposerAddContext(), overlay.TooltipProps{Placement: overlay.Top})
	app.renderPlusMenu(c, trigger, tk)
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
		title: locales.ComposerModeAskTitle(),
		desc:  locales.ComposerModeAskDesc(),
		icon:  lucide.Hand,
	},
	{
		key:   config.PermissionModeGuarded,
		title: locales.ComposerModeAutoTitle(),
		desc:  locales.ComposerModeAutoDesc(),
		icon:  lucide.Shield,
	},
	{
		key:   config.PermissionModeYolo,
		title: locales.ComposerModeFullTitle(),
		desc:  locales.ComposerModeFullDesc(),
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
	app.renderModeSelectorForTarget(c, modelMenuViewState{
		permMode:     app.PermissionMode,
		modeMenuOpen: &app.ModeMenuOpen,
		compact:      app.composerCompact,
	})
}

func (app *ChatApp) renderModeSelectorForTarget(c *ui.Context, vs modelMenuViewState) {
	tk := themeutil.Of(c)
	openMode := vs.modeMenuOpen

	currentMode := vs.permMode
	if currentMode == "" {
		currentMode = config.DefaultPermissionMode
	}
	currOpt := modeOptionOf(currentMode)

	trigger := composerTrigger(c, tk, *openMode, locales.ComposerExecutionMode())

	// 压缩态：只留图标，把宽度让给输入区；语义色仍保留，风险等级不能因变窄而丢失。
	if vs.compact {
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

	composerPopover(c, trigger, openMode, func() {
		ui.Column(c).Width(256).Gap(2).Children(func() {
			if vs.targetSessionID == "" {
				app.renderPlanModeRow(c, tk)
				ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary).Margin(4, 2)
			}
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
					app.requestSwitchModeForTarget(vs.targetSessionID, opt.key)
				}
			}
		})
	})

	// Plan marker：处于计划模式时，在触发器右侧给出可取消的入口。
	// 灯泡在 hover/focus 时变 X，表达「点这里退出」。
	ctrl := app.currentPlanCtrlLocked()
	isPlan := vs.targetSessionID == "" && (app.PlanEnabled || (ctrl != nil && ctrl.IsInPlanMode()))
	if isPlan {
		ui.Box(c).Width(1).Height(12).Background(tk.Border).Margin(2, 0)
		marker := ui.ButtonBase(c).Height(composerControlHeight).Padding(0, 8).
			Radius(composerPillRadius).Cursor(ui.CursorPointer).Label(locales.ComposerCancelPlanMode())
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
				display.Text(c, locales.ComposerPlan(), display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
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
		Cursor(ui.CursorPointer).Label(locales.ComposerTogglePlanMode())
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
				display.Text(c, locales.ComposerPlanMode(), display.TextProps{FontSize: FontBody, Strong: true})
				display.Text(c, locales.ComposerPlanModeDesc(),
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
	tk := themeutil.Of(c)
	used, window, pct := app.contextUsage()

	// 没有真实用量时不渲染触发器：显示一个 0% 圆环会让用户以为用量就是 0。
	if used <= 0 || window <= 0 {
		return
	}

	breakdown := app.LastBreakdown
	denom := contextBreakdownDenomOf(breakdown)
	if denom == 0 {
		// 没有分类数据时至少把已知占用归入「消息」。
		breakdown.Messages = used
		breakdown.Total = used
		denom = used
	}
	// 旧会话的分类可能超过真实 Total：展示与条形都必须按真实总量归一，
	// 否则会出现「消息 99.3%」但顶部占用只有 5% 的自相矛盾。
	//
	// 归一结果只在本帧局部持有，绝不写回 app.LastBreakdown：View 是纯投影，
	// 渲染线程写应用状态会与后台收尾协程（onSubmissionFinished）并发写同一字段，
	// 也会把「展示口径」污染成下一次请求的事实来源。
	breakdown = breakdown.Normalize()
	denom = contextBreakdownDenomOf(breakdown)

	trigger := ui.ButtonBase(c).Size(composerControlHeight, composerControlHeight).
		Radius(composerPillRadius).AlignItems(ui.Center).Justify(ui.Center).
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
				display.Text(c, locales.ComposerContextCapacity(), display.TextProps{FontSize: FontBody, Strong: true})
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
			renderContextBreakdownBar(c, tk, breakdown, totalCap)
			renderContextBreakdownRows(c, tk, breakdown, denom)

			// 缓存命中率：只有明显收益（≥78%）时才展示，低命中率不干扰容量判断。
			if cache := formatCacheHitRate(app.cachedRatio()); cache != "" {
				ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary).Margin(2, 0)
				ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
					display.Text(c, locales.ComposerAverageCacheHit(), display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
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
//
// breakdown 由调用方传入本帧归一后的值：渲染函数只读参数，不读也不写
// app.LastBreakdown（View 必须无副作用）。
func renderContextBreakdownBar(c *ui.Context, tk *theme.Tokens, breakdown loop.ContextBreakdown, totalCap int) {
	if totalCap <= 0 {
		return
	}
	rows := contextBreakdownRows(breakdown)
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
//
// 「上下文注入」对应原版 ZCode 的 meta_user_context（原版中文标签是「其他」）：
// 每轮注入的合成注记（项目指令、技能清单、日期、记忆召回、子代理清单、
// hook 上下文、后台任务通知、工具图片回灌）。用更直白的标签，是因为
// 「其他」在旧实现里是残差类，用户无法判断成分（2026-12-13 报障）。
func contextBreakdownRows(b loop.ContextBreakdown) []contextBreakdownRow {
	rows := []contextBreakdownRow{
		{locales.ComposerContextMessages(), b.Messages},
		{locales.ComposerContextSystemPrompt(), b.SystemPrompt},
		{locales.ComposerContextInjection(), b.MetaUserContext},
		{locales.ComposerContextSkills(), b.Skills},
		{locales.ComposerContextSystemTools(), b.SystemTools},
		{locales.ComposerContextMCPTools(), b.MCPTools},
		// 只可能来自未归一的旧数据；正常路径下 Normalize 已把它并入各来源。
		{locales.ComposerContextOther(), b.Other},
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].tokens > rows[j].tokens })
	return rows
}

// renderContextBreakdownRows 渲染来源分类行（圆点 + 名称 + 右侧占比，无背景）。
// 圆点颜色与进度条分段一一对应：同序取 contextSourceColor，读者才能横向对照。
func renderContextBreakdownRows(c *ui.Context, tk *theme.Tokens, breakdown loop.ContextBreakdown, denom int) {
	if denom <= 0 {
		ui.Row(c).FillWidth().Padding(2, 0).Children(func() {
			display.Text(c, locales.ComposerNoUsageData(), display.TextProps{
				Type: display.TextSecondary, FontSize: FontSmall,
			})
		})
		return
	}
	rows := contextBreakdownRows(breakdown)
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
	app.renderModelSelectorForTarget(c, modelMenuViewState{
		providerID:    app.CurrentProviderID,
		modelID:       app.CurrentModel,
		modelLabel:    app.CurrentModelLabel,
		providerLogo:  app.CurrentProviderLogo,
		thought:       app.ThoughtLevel,
		modelMenuOpen: &app.ModelMenuOpen,
		compact:       app.composerCompact,
	})
}

func (app *ChatApp) renderModelSelectorForTarget(c *ui.Context, vs modelMenuViewState) {
	tk := themeutil.Of(c)
	openModel := vs.modelMenuOpen

	// 菜单打开时刷新一次供应商目录，避免每帧读磁盘。
	if *openModel && !app.modelMenuLoaded {
		app.RefreshMenuProviders()
	}
	if !*openModel {
		app.modelMenuLoaded = false
	}

	modelName := vs.modelLabel
	if modelName == "" {
		modelName = vs.modelID
	}
	if modelName == "" {
		modelName = locales.ComposerSelectModel()
	}
	thought := ReasoningLevelLabel(vs.thought)
	if thought == "" {
		thought = "—"
	}

	trigger := composerTrigger(c, tk, *openModel, locales.ComposerSelectModel())
	// ButtonBase 默认 Shrink(0)，长模型名会把触发器撑到自然宽度、溢出工具栏压住右侧按钮。
	// 这里允许它收缩，配合内部模型名的 Grow(1).Basis(0).MinWidth(0) 做省略号截断。
	trigger.Shrink(1)
	// 展开态锁宽：用上一帧实测宽度，取 128 下限，避免长模型名把按钮撑得过宽。
	// 侧栏与主对话各自维护锁宽字段（data.ModelTriggerWidth），避免互相覆盖。
	trigW := &app.modelTriggerWidth
	if vs.modelTriggerWidth != nil {
		trigW = vs.modelTriggerWidth
	}
	if *openModel && *trigW <= 0 {
		if b := trigger.LayoutBounds(); b.W > 0 {
			*trigW = b.W
		}
	}
	if w := *trigW; w > 0 && *openModel {
		trigger.Width(w)
	}
	compact := vs.compact
	if compact && !*openModel {
		trigger.Width(composerControlHeight)
	}

	trigger.Children(func() {
		if *openModel {
			// 展开态：整块换成居中的「选择模型」，与关闭态的模型名交接。
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				display.Text(c, locales.ComposerSelectModel(), display.TextProps{
					Type: display.TextSecondary, FontSize: FontSmall,
				})
			})
			return
		}
		// 压缩态：模型名与档位文字都收起，只留供应商 logo；没有 logo 时用 Package 图标兜底，
		// 保证按钮仍有可点击的可见内容（零宽按钮用户点不到）。
		if compact {
			if vs.providerLogo != "" {
				ui.Icon(c, providerLogo(vs.providerLogo)).Size(14, 14)
			} else {
				display.Icon(c, lucide.Package(), display.IconProps{Size: display.IconSmall})
			}
			return
		}
		// 非压缩态：模型名可截断（ellipsis）。长模型 ID（如 mistral/deepseek-v4-1-flash-1017）
		// 在窄侧栏里会撑破触发器、压住右侧语音/发送按钮；这里让名字随可用宽度收缩并省略，
		// logo/档位/箭头保持原尺寸，整块触发器仍可点击。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			if vs.providerLogo != "" {
				ui.Icon(c, providerLogo(vs.providerLogo)).Size(14, 14).Shrink(0)
			}
			display.Text(c, modelName, display.TextProps{FontSize: FontSmall, Strong: true, Rows: 1}).
				Grow(1).Basis(0).MinWidth(0)
			display.Text(c, thought, display.TextProps{Type: display.TextSecondary, FontSize: FontCaption}).Shrink(0)
			display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: display.IconSmall}).Shrink(0)
		})
	})

	// 非展开态：悬停显示完整模型名。窄侧栏里名字会被截断，tooltip 让用户仍能看到全名。
	if !*openModel && !compact {
		overlay.Tooltip(c, trigger, modelName, overlay.TooltipProps{Placement: overlay.Top})
	}

	composerPopover(c, trigger, openModel, func() {
		// 左右布局：左侧供应商列表，右侧模型列表 + 推理强度 + 管理入口。
		ui.Row(c).Width(modelMenuWidth).Height(modelMenuHeight).Gap(0).Children(func() {
			app.renderModelProviderColumn(c, tk)
			ui.Box(c).Width(1).FillHeight().Background(tk.BorderSecondary).Margin(0, 4)
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).FillHeight().Gap(4).Children(func() {
				app.renderModelListBodyForTarget(c, tk, vs)
				app.renderEffortSelectorForTarget(c, tk, vs)
				ui.Box(c).FillWidth().Height(1).Background(tk.BorderSecondary).Margin(2, 2)
				app.renderManageModelsRow(c, tk)
			})
		})
	})
	// 关闭后清空测量值，下次展开重新测。
	if !*openModel {
		*trigW = 0
	}
}

type modelMenuViewState struct {
	targetSessionID   string
	providerID        string
	modelID           string
	modelLabel        string
	providerLogo      string
	thought           string
	permMode          string
	modelMenuOpen     *bool
	modeMenuOpen      *bool
	modelTriggerWidth *float32
	// compact 表示工具栏处于压缩态（只留图标）。主对话按卡片宽度判定；
	// 辅助对话按侧栏卡片宽度独立判定，避免复用主对话的 composerCompact 造成串扰。
	compact bool
}

// renderModelProviderColumn 渲染面板左侧的供应商列表（左右分栏的一级入口）。
//
// 点击某个供应商只切换右侧模型列表的展示范围，不改变当前选择（选择仍由模型行决定）。
// 选中范围记在 app.ModelMenuProviderID，空串表示「全部」。
func (app *ChatApp) renderModelProviderColumn(c *ui.Context, tk *theme.Tokens) {
	ui.Column(c).Width(modelMenuProviderWidth).FillHeight().Children(func() {
		ui.Row(c).Height(24).Padding(2, 6).AlignItems(ui.Center).Children(func() {
			display.Text(c, locales.ComposerProvider(), display.TextProps{Type: display.TextSecondary, FontSize: FontCaption, Strong: true})
		})

		ui.Scroll(c).Vertical().FillWidth().Grow(1).Basis(0).TrackScroll(&app.ModelProviderScroll).Children(func() {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				opt := func(key, label string, logoSVG *ui.SVG, unready bool) {
					selected := app.ModelMenuProviderID == key
					btn := ui.ButtonBase(c).FillWidth().Height(30).Padding(0, 8).Radius(composerControlRadius).
						AlignItems(ui.Center).Justify(ui.Start).Gap(6).
						Cursor(ui.CursorPointer).Label(locales.ComposerFilterProvider(label))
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

				opt("", locales.ComposerAll(), nil, false)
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
	app.renderModelListBodyForTarget(c, tk, modelMenuViewState{
		providerID:    app.CurrentProviderID,
		modelID:       app.CurrentModel,
		thought:       app.ThoughtLevel,
		modelMenuOpen: &app.ModelMenuOpen,
	})
}

func (app *ChatApp) renderModelListBodyForTarget(c *ui.Context, tk *theme.Tokens, vs modelMenuViewState) {
	openModel := vs.modelMenuOpen
	ui.Column(c).FillWidth().Grow(1).Basis(0).MinWidth(0).Gap(1).Children(func() {
		ui.Row(c).Height(24).Padding(2, 6).AlignItems(ui.Center).Children(func() {
			display.Text(c, locales.ComposerModel(), display.TextProps{Type: display.TextSecondary, FontSize: FontCaption, Strong: true})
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
						selected := p.ID == vs.providerID && m.ID == vs.modelID
						label, displayName := modelLabelWithID(m)
						fullTip := m.ID
						if displayName != "" && displayName != m.ID {
							fullTip = m.ID + " (" + displayName + ")"
						}
						row := ui.ButtonBase(c).FillWidth().Height(32).Padding(0, 8).Radius(composerControlRadius).
							AlignItems(ui.Center).Justify(ui.Start).Gap(8).
							Cursor(ui.CursorPointer).Label(locales.ComposerSelectModelItem(m.ID)).Tooltip(fullTip)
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
								*openModel = false
								app.OpenSettings(SettingsSectionModelProvider)
								return
							}
							// 关键差异：选模型后保持面板打开，方便继续调思考档位。
							app.applyModelSelectionForTarget(vs.targetSessionID, p.ID, m.ID, reasoningForModelWithLevel(m, vs.thought))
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
			display.Text(c, locales.ComposerNoModels(), display.TextProps{FontSize: FontSmall})
			display.Text(c, locales.ComposerNoModelsHint(),
				display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
		} else {
			display.Text(c, locales.ComposerNoProviders(), display.TextProps{FontSize: FontSmall})
			display.Text(c, locales.ComposerNoProvidersHint(),
				display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
		}
		goSettings := ui.ButtonBase(c).FillWidth().Height(28).Padding(0, 8).
			Radius(composerControlRadius).Cursor(ui.CursorPointer).Label(locales.ComposerGoToSettings())
		if goSettings.Hovered() {
			goSettings.Background(tk.FillTertiary)
		}
		goSettings.Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				display.Icon(c, lucide.Settings2(), display.IconProps{Size: display.IconSmall}).
					TextColor(tk.TextSecondary)
				display.Text(c, locales.ComposerGoToSettings(), display.TextProps{FontSize: FontSmall})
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
		Cursor(ui.CursorPointer).Label(locales.ComposerManageModels())
	composerMenuRowState(manage, tk, false)
	manage.Children(func() {
		display.Icon(c, lucide.Settings2(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextSecondary)
		display.Text(c, locales.ComposerManageModels(), display.TextProps{FontSize: FontSmall})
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
		return ReasoningLevelLabel(app.ThoughtLevel)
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

// renderEffortSelector 推理强度选择器。
//
// 按能力形态渲染不同控件（docs/config/model-catalog-spec.md §5.1）：
//   - levels  → 现有宽滑杆
//   - toggle  → 两档开关（关闭 / 开启），不画滑杆
//   - budget  → 三档滑杆（低/中/高，请求层换算成 budget_tokens）
//   - always  → 只读「始终思考（不可调）」
//   - none    → 只读「当前模型不支持推理强度」
//
// 为什么不统一用滑杆：toggle 模型的档位值是 none/enabled，画成滑杆会让用户
// 以为是强度分档，切到「开启」还期待「更用力思考」——实际只能开或关。
func (app *ChatApp) renderEffortSelector(c *ui.Context, tk *theme.Tokens) {
	app.renderEffortSelectorForTarget(c, tk, modelMenuViewState{
		providerID: app.CurrentProviderID,
		modelID:    app.CurrentModel,
		thought:    app.ThoughtLevel,
	})
}

func (app *ChatApp) renderEffortSelectorForTarget(c *ui.Context, tk *theme.Tokens, vs modelMenuViewState) {
	provider := app.menuProviderByID(vs.providerID)
	var (
		model config.ModelSpec
		ok    bool
	)
	if provider != nil {
		model, ok = provider.ModelByID(vs.modelID)
	}
	levels := []string(nil)
	mode := config.ModelReasoningModeNone
	if ok {
		levels = config.ReasoningLevelsSorted(model.ReasoningLevels)
		mode = config.EffectiveReasoningMode(model)
	}

	ui.Column(c).FillWidth().Padding(2, 2).Gap(4).Children(func() {
		// 紧凑标题行：档位是当前模型的属性，不是弹层标题。
		// 模型名已经在触发器和列表里出现两次，这里不再重复大号展示。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			display.Text(c, locales.ComposerReasoningStrength(), display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
			ui.Spacer(c)
			if !ok || len(levels) == 0 {
				display.Text(c, "—", display.TextProps{FontSize: FontSmall, Strong: true}).
					TextColor(tk.TextSecondary)
				return
			}
			// toggle 形态没有「强度」，显示开/关而不是档位名。
			if mode == config.ModelReasoningModeToggle {
				renderEffortLevelText(c, tk, reasoningToggleLabel(vs.thought))
				return
			}
			renderEffortLevelText(c, tk, ReasoningLevelLabel(vs.thought))
		})

		if !ok || len(levels) == 0 {
			ui.Row(c).FillWidth().Padding(2, 0).Children(func() {
				display.Text(c, locales.ComposerReasoningUnsupported(), display.TextProps{
					Type: display.TextSecondary, FontSize: FontSmall,
				})
			})
			return
		}

		// 始终思考：只读，不给控件。给控件会让用户以为能关。
		if mode == config.ModelReasoningModeAlways {
			ui.Row(c).FillWidth().Padding(2, 0).Children(func() {
				display.Text(c, locales.ComposerReasoningAlwaysOn(), display.TextProps{
					Type: display.TextSecondary, FontSize: FontSmall,
				})
			})
			return
		}

		// toggle 形态：两档开关。复用滑杆配色，避免出现第二套视觉语言。
		if mode == config.ModelReasoningModeToggle {
			app.renderReasoningToggleForTarget(c, tk, provider.ID, model.ID, levels, vs.targetSessionID)
			return
		}

		// 单一档位没有可调范围：不画滑杆，避免假装可调（对齐原版 isFixedThoughtLevel）。
		if len(levels) == 1 {
			return
		}

		// 宽滑杆（对齐 docs/ui-reference/13 §4.5）：轨道 + 档位圆点 + 白色滑块。
		// 分级配色，最高档走绿→蓝渐变；切换档位时滑块位置带过渡动画。
		activeIndex := -1
		for i, level := range levels {
			if level == vs.thought {
				activeIndex = i
			}
		}
		renderEffortSlider(c, tk, len(levels), activeIndex, func(index int) {
			if index < 0 || index >= len(levels) {
				return
			}
			// 与选模型同理：改档位不关面板。
			app.applyModelSelectionForTarget(vs.targetSessionID, provider.ID, model.ID, levels[index])
		})
	})
}

// reasoningToggleLabel 把档位值翻译成开关文案。
//
// toggle 形态的档位是 none/enabled，中文标签「关闭/开启」比「低/高」准确：
// 用户要理解的是「有没有在思考」，不是「思考得多用力」。
func reasoningToggleLabel(level string) string {
	if strings.EqualFold(strings.TrimSpace(level), config.ReasoningNone) {
		return locales.ComposerOff()
	}
	return locales.ComposerOn()
}

// renderReasoningToggle 渲染思考开关（两段式，与滑杆同一配色体系）。
//
// levels 顺序来自模型声明（排序后 none 在前），因此 index 0 = 关闭、index 1 = 开启。
// 点击只切换状态，不关面板；落盘走 ApplyModelSelection，与滑杆同一路径。
func (app *ChatApp) renderReasoningToggle(c *ui.Context, tk *theme.Tokens, providerID, modelID string, levels []string) {
	app.renderReasoningToggleForTarget(c, tk, providerID, modelID, levels, "")
}

func (app *ChatApp) renderReasoningToggleForTarget(c *ui.Context, tk *theme.Tokens, providerID, modelID string, levels []string, targetSessionID string) {
	thought := app.ThoughtLevel
	if targetSessionID != "" {
		_, _, thought, _ = app.sideChatModelSelection(app.sideChatTabDataBySession(targetSessionID))
	}
	// 选中判定用稳定档位值比对：ThoughtLevel 存的是 config.Reasoning*，
	// 展示名只经 ReasoningLevelLabel 渲染，不参与身份判断。
	activeIndex := 0
	wantLabel := reasoningToggleLabel(thought)
	for i, level := range levels {
		if reasoningToggleLabel(level) == wantLabel {
			activeIndex = i
		}
	}

	ui.Row(c).FillWidth().Height(effortTrackHeight).Radius(effortTrackHeight/2).
		Border(1, tk.BorderSecondary).Background(tk.FillTertiary).Children(func() {
		for i, level := range levels {
			idx := i
			on := idx == activeIndex
			segment := ui.ButtonBase(c).Grow(1).Basis(0).FillHeight().
				Radius(effortTrackHeight / 2).Justify(ui.Center).AlignItems(ui.Center).
				Cursor(ui.CursorPointer).Label(locales.ComposerThinking() + reasoningToggleLabel(level))
			// 选中段用自绘渐变：mygo 的 Element 没有渐变背景能力，
			// 而 toggle 要沿用滑杆的配色体系（最高档绿→蓝），只能走 Draw。
			if on {
				from, to, isGradient := effortPalette(idx, len(levels))
				segment.Draw(func(p *ui.Painter, r ui.Rect) {
					if isGradient {
						p.FillGradient(r, ui.LinearGradient{From: from, To: to, Angle: 90}, r.H/2)
					} else {
						p.Fill(r, from, r.H/2)
					}
				})
			}
			segment.Children(func() {
				color := tk.Text
				if on {
					color = ui.RGB(255, 255, 255)
				}
				display.Text(c, reasoningToggleLabel(level), display.TextProps{
					FontSize: FontSmall, Strong: on,
				}).TextColor(color)
			})
			if segment.Clicked() && !on {
				app.applyModelSelectionForTarget(targetSessionID, providerID, modelID, level)
			}
		}
	})
}

func (app *ChatApp) menuProviderByID(providerID string) *config.ProviderConfig {
	for i := range app.MenuProviders {
		p := &app.MenuProviders[i]
		if p.ID == providerID {
			return p
		}
	}
	return nil
}

func reasoningForModelWithLevel(model config.ModelSpec, currentLevel string) string {
	if len(model.ReasoningLevels) == 0 {
		return ""
	}
	for _, level := range model.ReasoningLevels {
		if level == currentLevel {
			return level
		}
	}
	levels := config.ReasoningLevelsSorted(model.ReasoningLevels)
	return levels[len(levels)-1]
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
		if level == app.ThoughtLevel {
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
	tk := themeutil.Of(c)

	if app.isStreamingLocked() {
		hasInput := strings.TrimSpace(app.Input) != ""
		if !hasInput {
			// 正在流式生成且输入为空：错误色实心圆形停止按钮。
			// 必须与发送按钮用不同的 Key：两者在同一树位置，共用 id 时
			// 点过发送留下的焦点会落到停止按钮上，Enter/Space 直接停掉本轮。
			c.Key("composer-stop")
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
			c.Key("composer-stop-inline")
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
			// 按钮语义跟随「运行中发送方式」：排队不会立即执行，必须让用户
			// 悬停时就能看出这次提交的去向，而不是点了才发现多出一条排队 chip。
			sendTip := locales.ComposerQueueSendTip()
			if app.SendMode == config.SendModeSteer {
				sendTip = locales.ComposerSteerSendTip()
			}
			overlay.Tooltip(c, steerBtn, sendTip, overlay.TooltipProps{Placement: overlay.Top})
			if steerBtn.Clicked() {
				prompt := strings.TrimSpace(app.Input)
				app.Input = ""
				app.SubmitSteerOrPrompt(prompt)
				// 输入清空后按钮组会变回单个停止按钮，焦点不能留在按钮上。
				app.focusComposerFrames = 2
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

	// 与停止按钮分开 Key：见上面「composer-stop」的注释。
	c.Key("composer-send")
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
		// 发送后按钮在同一位置变成停止按钮：焦点必须交还输入框，
		// 否则用户再按 Enter/Space 会直接停掉刚起跑的本轮。
		app.focusComposerFrames = 2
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
	if app.YoloConfirmOpen ||
		app.CreateProjectModalOpen || app.EditProjectModalOpen || app.TrustFolderModalOpen || app.RenameModalOpen ||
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
		return
	}

	// 语音输入开关（默认 Mod+Shift+D，支持自定义快捷键）：空闲开始、录音中结束。
	if app.VoiceEnabled() && app.matchShortcut(c, config.ShortcutToggleVoiceInput) {
		app.ToggleVoiceInput()
	}
}

// ToggleVoiceInput 按当前状态切换语音输入：空闲开始录音，录音中结束并转写。
func (app *ChatApp) ToggleVoiceInput() {
	app.mu.Lock()
	phase := app.voice.Phase
	app.mu.Unlock()
	switch phase {
	case voiceIdle:
		app.StartVoiceRecording()
	case voiceRecording:
		app.StopVoiceRecording()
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
		if level == app.ThoughtLevel {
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
