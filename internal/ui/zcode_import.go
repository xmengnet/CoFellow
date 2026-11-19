package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"zcode-go/internal/importer/zcode"
)

// 本文件实现「导入 ZCode 数据」的界面与流程，分两处复用：
//   - 首启引导页（renderOnboarding）
//   - 设置 → 数据与统计 → 导入 ZCode 数据（renderSettingsImport）
//
// 规则与状态所有权见 docs/zcode-import-onboarding-spec.md。
//
// 关键约束：源数据目录只读；导入幂等由 importer 内部的导入记录保证；
// 检测结果缓存 1 秒，避免每帧扫描记忆目录与 500MB 的 SQLite 库。

// importDetectTTL 是检测结果的缓存时长。导入会改变计数（已导入项被排除），
// 所以导入完成后必须主动清缓存，否则界面还显示旧数字。
const importDetectTTL = time.Second

// RefreshZCodeDetection 重新探测本机 ZCode 数据（带 TTL 缓存）。
func (app *ChatApp) RefreshZCodeDetection(force bool) zcode.Detection {
	if !force && !app.ImportDetectAt.IsZero() && time.Since(app.ImportDetectAt) < importDetectTTL {
		return app.ImportDetect
	}
	imp := zcode.NewZCodeImporter("")
	det, err := imp.Detect()
	app.ImportDetect = det
	app.ImportDetectAt = time.Now()
	if err != nil {
		app.ImportDetectErr = err.Error()
	} else {
		app.ImportDetectErr = ""
		// 首次检测且用户还没动过勾选时，按 spec §2.4 预设：记忆勾上、会话不勾。
		if !app.ImportMemories && !app.ImportSessions && det.MemoryCount > 0 {
			app.ImportMemories = true
		}
	}
	return det
}

// StartZCodeImport 在后台执行导入，完成后回写结果并刷新会话列表。
//
// 导入要读 500+ 会话与上百条记忆，放在后台协程里做，避免卡住 UI 帧；
// 回写状态经 Dispatcher 调度，保证与 View 线程串行。
func (app *ChatApp) StartZCodeImport(sessions, memories bool) {
	if app.ImportRunning {
		return
	}
	if !sessions && !memories {
		app.StatusMessage = "请至少选择一项要导入的内容"
		return
	}

	app.mu.Lock()
	app.ImportRunning = true
	app.StatusMessage = "正在导入 ZCode 数据…"
	targetDir := app.importTargetMemoryDir()
	sessStore := app.SessionStore
	workspacePath := app.importWorkspacePath()
	app.mu.Unlock()

	go func() {
		imp := zcode.NewZCodeImporter("")
		res, err := imp.Import(zcode.ImportOptions{
			Memories:      memories,
			Sessions:      sessions,
			TargetDir:     targetDir,
			WorkspacePath: workspacePath,
		}, sessStore)

		app.Dispatcher(func() {
			app.mu.Lock()
			app.ImportRunning = false
			app.ImportDetectAt = time.Time{} // 强制下次重算（已导入项被排除）
			if err != nil {
				app.StatusMessage = "导入失败: " + err.Error()
			} else {
				app.ImportResult = &res
				app.StatusMessage = importSummaryText(res)
			}
			app.mu.Unlock()

			if onDone := app.OnImportFinished; onDone != nil {
				onDone()
			}
		})
	}()
}

// importSummaryText 把导入结果拼成一句状态栏文案。
func importSummaryText(res zcode.ImportResult) string {
	var parts []string
	if res.MemoriesImported > 0 {
		parts = append(parts, fmt.Sprintf("记忆 %d 条", res.MemoriesImported))
	}
	if res.SessionsImported > 0 {
		parts = append(parts, fmt.Sprintf("会话 %d 个", res.SessionsImported))
	}
	if len(parts) == 0 {
		if res.MemoriesSkipped > 0 || res.SessionsSkipped > 0 {
			return "没有新数据可导入（之前已导入过）"
		}
		return "没有可导入的数据"
	}
	msg := "已导入 " + strings.Join(parts, "、")
	if len(res.Errors) > 0 {
		msg += fmt.Sprintf("，%d 项失败", len(res.Errors))
	}
	return msg
}

// importWorkspacePath 返回导入时要归属的工作区路径：
// 草稿态取草稿工作区，会话态取会话工作区，都没有则用进程 cwd。
func (app *ChatApp) importWorkspacePath() string {
	if app.Draft && app.DraftWorkspacePath != "" && app.DraftWorkspacePath != "." {
		return app.DraftWorkspacePath
	}
	if app.CurrentSession != nil && app.CurrentSession.WorkspacePath != "" {
		return app.CurrentSession.WorkspacePath
	}
	if app.MemoryStore != nil && app.MemoryStore.BaseDir() != "" {
		// 记忆库根目录形如 ~/.cofellow/memories/projects/<hash>，
		// 导入目标就写在当前库下面，工作区沿用会话/草稿的路径。
		return ""
	}
	return ""
}

// importTargetMemoryDir 返回记忆导入的目标目录。
// 优先用宿主注入的 MemoryStore（与运行时同一份，导完即可被召回）；没有则回落到默认布局。
func (app *ChatApp) importTargetMemoryDir() string {
	if app.MemoryStore != nil {
		return app.MemoryStore.BaseDir()
	}
	return ""
}

// ---------------------------------------------------------------- 引导页

// renderOnboarding 首次启动的引导页。
//
// 只有两件事必须让用户先看到：这是本地优先的客户端、本机已有 ZCode 数据可以搬过来。
// 不做多步向导：一屏之内就能决定「导入什么」或「跳过」，避免首启被流程卡住。
func (app *ChatApp) renderOnboarding(c *ui.Context) {
	tk := theme.TokensOf(c)
	det := app.RefreshZCodeDetection(false)

	// 内容列宽 520px，但在窄窗口下必须让位：外层已留 24px 水平内边距，
	// 这里再按窗口宽度收敛，避免 520px 固定宽在 620px 窗口里顶到边缘。
	contentWidth := float32(520)
	if w, _ := c.Size(); w-48 < contentWidth {
		contentWidth = w - 48
	}

	ui.Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).
		Background(tk.BgLayout).Children(func() {
		ui.Column(c).FillWidth().FillHeight().AlignItems(ui.Center).Justify(ui.Center).
			Padding(40, 24).Children(func() {
			ui.Column(c).Width(contentWidth).Gap(20).Children(func() {
				// 标题区
				ui.Column(c).Gap(8).Children(func() {
					display.Text(c, "欢迎使用 CoFellow", display.TextProps{FontSize: FontHero, Strong: true})
					display.Text(c, "本地优先的 Agent 客户端。数据全部保存在你自己的机器上，不上传任何内容。",
						display.TextProps{Type: display.TextSecondary, FontSize: FontBody})
				})

				// 检测结果卡片
				app.onboardingDetectCard(c, tk, det)

				// 底部动作
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
					skip := ui.ButtonBase(c).Height(32).Padding(0, 16).Radius(8).
						Cursor(ui.CursorPointer).Label("跳过引导")
					skip.Children(func() {
						display.Text(c, "跳过", display.TextProps{FontSize: FontBody, Type: display.TextSecondary})
					})
					if skip.Clicked() {
						app.completeOnboarding()
					}

					ui.Spacer(c)

					if det.Found && (det.MemoryCount > 0 || det.SessionCount > 0) {
						app.importActionButton(c, tk, "导入并开始使用", true)
					} else {
						app.importActionButton(c, tk, "开始使用", true)
					}
				})
			})
		})
	})
}

// onboardingDetectCard 渲染检测结果与勾选项。
func (app *ChatApp) onboardingDetectCard(c *ui.Context, tk *theme.Tokens, det zcode.Detection) {
	card := ui.Column(c).FillWidth().Padding(16).Gap(10).Radius(tk.BorderRadiusLG).
		Background(tk.BgElevated).Border(1, tk.BorderSecondary)
	card.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			display.Icon(c, lucide.HardDriveDownload(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.TextSecondary)
			display.Text(c, "检测本机数据", display.TextProps{FontSize: FontBody, Strong: true})
		})

		switch {
		case app.ImportDetectErr != "":
			display.Text(c, "检测失败："+app.ImportDetectErr, display.TextProps{
				Type: display.TextSecondary, FontSize: FontSmall,
			})
		case !det.Found:
			display.Text(c, "未检测到本机 ZCode（~/.zcode）。你可以之后在设置里随时导入。",
				display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
		case det.MemoryCount == 0 && det.SessionCount == 0:
			display.Text(c, "检测到 ZCode 目录，但没有可导入的新数据。", display.TextProps{
				Type: display.TextSecondary, FontSize: FontSmall,
			})
		default:
			display.Text(c, fmt.Sprintf("发现 ZCode 数据：%d 条记忆、%d 个会话", det.MemoryCount, det.SessionCount),
				display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
			if det.MemoryCount > 0 {
				app.importCheckbox(c, tk, "导入记忆", fmt.Sprintf("%d 条", det.MemoryCount), &app.ImportMemories)
			}
			if det.SessionCount > 0 {
				app.importCheckbox(c, tk, "导入历史会话", fmt.Sprintf("%d 个（可稍后在设置里导入）", det.SessionCount), &app.ImportSessions)
			}
			display.Text(c, "原始数据保持只读，重复导入会自动跳过已处理的内容。", display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption,
			})
		}
	})
}

// importCheckbox 渲染一行带说明文字的勾选项（自绘，避免原生 Checkbox 的字体不匹配）。
//
// 用 Row + AlignItems(Center) 让 16px 方框与文字块垂直居中；
// 直接把方框塞进 Column 会退化成「方框与首行文字顶端对齐」，看起来像错位。
func (app *ChatApp) importCheckbox(c *ui.Context, tk *theme.Tokens, label, hint string, value *bool) {
	row := ui.Row(c).FillWidth().Height(44).Padding(8, 10).Radius(tk.BorderRadiusSM).
		AlignItems(ui.Center).Gap(10).Cursor(ui.CursorPointer)
	if row.Hovered() {
		row.Background(tk.FillTertiary)
	}
	row.Children(func() {
		box := ui.Box(c).Size(16, 16).Shrink(0).Radius(4).Border(1, tk.BorderSecondary)
		if *value {
			box.Background(tk.Primary).Border(1, tk.Primary)
		}
		box.Children(func() {
			if *value {
				ui.Row(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					display.Icon(c, lucide.Check(), display.IconProps{Size: 11}).TextColor(tk.BgElevated)
				})
			}
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
			display.Text(c, label, display.TextProps{FontSize: FontBody, Rows: 1})
			if hint != "" {
				display.Text(c, hint, display.TextProps{Type: display.TextSecondary, FontSize: FontCaption, Rows: 1})
			}
		})
	})
	if row.Clicked() {
		*value = !*value
	}
}

// importActionButton 渲染导入/开始使用的主按钮。
func (app *ChatApp) importActionButton(c *ui.Context, tk *theme.Tokens, label string, primary bool) {
	btn := ui.ButtonBase(c).Height(32).Padding(0, 16).Radius(8).Cursor(ui.CursorPointer).Label(label)
	if app.ImportRunning {
		btn.Background(tk.FillSecondary).Disabled(true)
	} else if primary {
		btn.Background(tk.Primary)
	} else {
		btn.Background(tk.FillSecondary)
	}
	if btn.Hovered() && !app.ImportRunning {
		if primary {
			btn.Background(tk.PrimaryHover)
		} else {
			btn.Background(tk.FillTertiary)
		}
	}
	btn.Children(func() {
		fg := tk.Text
		if primary {
			fg = tk.BgElevated
		}
		if app.ImportRunning {
			display.Text(c, "正在导入…", display.TextProps{FontSize: FontBody, Type: display.TextSecondary})
			return
		}
		display.Text(c, label, display.TextProps{FontSize: FontBody, Strong: true}).TextColor(fg)
	})

	if !btn.Clicked() || app.ImportRunning {
		return
	}
	det := app.ImportDetect
	if !app.ImportMemories && !app.ImportSessions {
		// 没有可导入项时按钮就是「开始使用」：直接结束引导。
		app.completeOnboarding()
		return
	}
	app.completeOnboarding()
	app.StartZCodeImport(app.ImportSessions, app.ImportMemories)
	_ = det
}

// EnableOnboarding 由真实应用入口调用，开启首启引导。
//
// 不在 NewChatApp 里默认开启：引导是全屏覆盖层，所有直接构造 ChatApp 的
// headless 测试都会被它挡住（点击落不到顶栏按钮）。
func (app *ChatApp) EnableOnboarding() {
	app.onboardingEnabled = true
}

// OnboardingVisible 报告引导是否正在显示（供宿主跳过重复初始化）。
func (app *ChatApp) OnboardingVisible() bool {
	return app.onboardingEnabled && !app.onboardingDone
}

// ReloadWorkspaceSessions 在外部写入会话后刷新侧栏会话列表。
//
// 导入会话是绕过正常 UI 流程直接写盘的，界面不认识这些新会话；
// 这里只重读当前会话列表，不切换当前选中的会话（导入不应打断用户正在做的事）。
func (app *ChatApp) ReloadWorkspaceSessions() {
	app.mu.Lock()
	defer app.mu.Unlock()
	if app.SessionStore == nil {
		return
	}
	// ListSessions 每帧本来就会重新读取（见 View），这里显式触发一次让宿主
	// 在导入完成的同一帧就能看到新条目；连续检测缓存也一并失效。
	app.ImportDetectAt = time.Time{}
}

// completeOnboarding 结束引导并持久化，保证下次启动不再出现。
func (app *ChatApp) completeOnboarding() {
	app.mu.Lock()
	app.onboardingDone = true
	app.mu.Unlock()
	app.saveSidebarState()
}

// ---------------------------------------------------------------- 设置页分区

// renderSettingsImport 设置 → 数据与统计 → 导入 ZCode 数据。
//
// 与引导页同一套检测与勾选，但这里是常驻入口：可以随时重跑、查看上次结果。
// 走 settingsScrollBody 以对齐其它设置分区的页宽与滚动行为。
func (app *ChatApp) renderSettingsImport(c *ui.Context, tk *theme.Tokens) {
	det := app.RefreshZCodeDetection(false)

	app.settingsScrollBody(c, func() {
		ui.Column(c).FillWidth().Gap(4).Children(func() {
			display.Text(c, "导入 ZCode 数据", display.TextProps{FontSize: FontTitle, Strong: true})
			display.Text(c, "把本机原生 ZCode 的记忆与历史会话搬过来。原始数据只读，重复导入自动跳过。",
				display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
		})

		app.onboardingDetectCard(c, tk, det)

		if app.ImportResult != nil {
			app.importResultCard(c, tk, *app.ImportResult)
		}

		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
			refresh := ui.ButtonBase(c).Height(32).Padding(0, 14).Radius(8).
				Background(tk.FillSecondary).Cursor(ui.CursorPointer).Label("重新检测")
			refresh.Children(func() {
				display.Text(c, "重新检测", display.TextProps{FontSize: FontBody, Type: display.TextSecondary})
			})
			if refresh.Clicked() {
				app.RefreshZCodeDetection(true)
			}

			ui.Spacer(c)

			app.importActionButton(c, tk, "开始导入", true)
		})
	})
}

// importResultCard 展示上次导入的结果摘要与失败明细。
func (app *ChatApp) importResultCard(c *ui.Context, tk *theme.Tokens, res zcode.ImportResult) {
	card := ui.Column(c).FillWidth().Padding(14).Gap(8).Radius(tk.BorderRadiusLG).
		Background(tk.FillQuaternary).Border(1, tk.BorderSecondary)
	card.Children(func() {
		display.Text(c, "上次导入结果", display.TextProps{FontSize: FontBody, Strong: true})
		display.Text(c, fmt.Sprintf("新增记忆 %d 条、会话 %d 个；跳过记忆 %d 条、会话 %d 个。",
			res.MemoriesImported, res.SessionsImported, res.MemoriesSkipped, res.SessionsSkipped),
			display.TextProps{FontSize: FontSmall})
		if len(res.Errors) > 0 {
			display.Text(c, fmt.Sprintf("%d 项失败：", len(res.Errors)), display.TextProps{
				FontSize: FontCaption, Type: display.TextSecondary,
			})
			maxErrors := 5
			for i, e := range res.Errors {
				if i >= maxErrors {
					display.Text(c, fmt.Sprintf("…共 %d 项", len(res.Errors)), display.TextProps{
						FontSize: FontCaption, Type: display.TextSecondary,
					})
					break
				}
				display.Text(c, "· "+e, display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
			}
		}
	})
}

// importedSessionsProject 是导入会话统一归属的项目（与 importer 包保持一致）。
const importedSessionsProject = "zcode-imported"

// ensureImportedSessionsProject 在首次导入会话前登记「已导入的 ZCode 会话」项目，
// 让侧栏能把这些任务归到一个明确的区块，而不是散落成独立任务。
func (app *ChatApp) ensureImportedSessionsProject() {
	if app.GetProject(importedSessionsProject) != nil {
		return
	}
	app.AddProject(&ProjectItem{ID: importedSessionsProject, Name: "已导入的 ZCode 会话", Path: "."})
}
