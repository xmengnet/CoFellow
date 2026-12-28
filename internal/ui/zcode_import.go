package ui

import (
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/choice"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/importer/zcode"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// 本文件实现「导入 ZCode 数据」的界面与流程，分两处复用：
//   - 首启引导页（renderOnboarding）
//   - 设置 → 数据与统计 → 导入 ZCode 数据（renderSettingsImport）
//
// 规则与状态所有权见 docs/status/zcode-import-onboarding-spec.md。
//
// 关键约束：源数据目录只读；导入幂等由 importer 内部的导入记录保证；
// 检测结果缓存 1 秒，避免每帧扫描记忆目录与 500MB 的 SQLite 库。

// importDetectTTL 是检测结果的缓存时长。导入会改变计数（已导入项被排除），
// 所以导入完成后必须主动清缓存，否则界面还显示旧数字。
const importDetectTTL = time.Second

// RefreshZCodeDetection 重新探测本机 ZCode 数据（带 TTL 缓存）。
//
// 探测结果变化时按 spec §2.4 重置勾选：记忆默认全选、任务默认全不选。
// 只在「首次探测」或显式 force 时重置，避免用户勾到一半因 TTL 到期丢选择。
func (app *ChatApp) RefreshZCodeDetection(force bool) zcode.Detection {
	// 测试注入优先：固定结果，不扫描本机数据（见 importDetectFn 的注释）。
	if app.importDetectFn != nil {
		det := app.importDetectFn()
		app.ImportDetect = det
		app.ImportDetectAt = time.Now()
		app.ImportDetectErr = ""
		return det
	}
	if !force && !app.ImportDetectAt.IsZero() && time.Since(app.ImportDetectAt) < importDetectTTL {
		return app.ImportDetect
	}
	imp := zcode.NewZCodeImporter("")
	det, err := imp.Detect()
	firstDetect := app.ImportDetectAt.IsZero()
	app.ImportDetect = det
	app.ImportDetectAt = time.Now()
	if err != nil {
		app.ImportDetectErr = err.Error()
	} else {
		app.ImportDetectErr = ""
		if firstDetect || force {
			app.ImportSelection = defaultImportSelection(det)
		}
	}
	return det
}

// StartZCodeImport 在后台执行导入，完成后回写结果并刷新会话列表。
//
// 导入要读 300+ 会话与上百条记忆，放在后台协程里做，避免卡住 UI 帧；
// 回写状态经 Dispatcher 调度，保证与 View 线程串行。
func (app *ChatApp) StartZCodeImport(sel zcode.ImportSelection) {
	if app.ImportRunning {
		return
	}
	if !sel.Memories && !sel.Sessions {
		app.StatusMessage = importSelectionHint(app.ImportDetect)
		return
	}

	app.mu.Lock()
	app.ImportRunning = true
	app.StatusMessage = locales.ZcodeImportImportingStatus()
	sessStore := app.SessionStore
	resolveProject := app.importProjectResolver()
	app.mu.Unlock()

	go func() {
		imp := zcode.NewZCodeImporter("")
		res, err := imp.Import(zcode.ImportOptions{
			Selection:      sel,
			ResolveProject: resolveProject,
		}, sessStore)

		app.Dispatcher(func() {
			app.mu.Lock()
			app.ImportRunning = false
			app.ImportDetectAt = time.Time{} // 强制下次重算（已导入项被排除）
			if err != nil {
				app.StatusMessage = locales.ZcodeImportFailedPrefix() + err.Error()
				app.toast(feedback.ToastError, locales.ZcodeImportFailedTitle(), err.Error())
			} else {
				app.ImportResult = &res
				app.StatusMessage = importSummaryText(res)
				app.toast(feedback.ToastSuccess, locales.ZcodeImportDoneTitle(), importSummaryText(res))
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
		parts = append(parts, locales.ZcodeImportMemoryCount(res.MemoriesImported))
	}
	if res.SessionsImported > 0 {
		parts = append(parts, locales.ZcodeImportSessionCount(res.SessionsImported))
	}
	if len(parts) == 0 {
		if res.MemoriesSkipped > 0 || res.SessionsSkipped > 0 {
			return locales.ZcodeImportNothingNew()
		}
		return locales.ZcodeImportNoData()
	}
	msg := locales.ZcodeImportImportedPrefix() + strings.Join(parts, locales.ZcodeImportListSeparator())
	if len(res.Errors) > 0 {
		msg += locales.ZcodeImportFailedCount(len(res.Errors))
	}
	return msg
}

// importInternalWorkspacePrefix 是 ZCode 内部工作区目录前缀。
//
// 这类目录（~/.zcode/workspace/default、<uuid>、draft-*）不是用户的真实项目，
// 导入时不该为它们批量创建垃圾项目，统一归入兜底项目。
const importInternalWorkspacePrefix = "/.zcode/workspace/"

// importProjectResolver 构造「源工作区路径 → 目标项目 ID」的解析器。
//
// 规则（spec §11）：
//  1. 归一化路径后匹配已登记项目 → 直接归入；
//  2. ZCode 内部工作区 → 归入兜底项目「已导入的 ZCode 会话」；
//  3. 其余 → 以源目录建一个新项目（Path 指向源目录，续聊时工作区正确）。
//
// 返回的回调在导入协程里被逐个会话调用，因此内部只读快照 + 命中即缓存，
// 新建项目通过 Dispatcher 之外的 AddProject 完成（AddProject 自身加锁/写盘）。
//
// 兜底项目只在真正命中内部工作区时才登记：提前无条件登记会让「会话全部落到
// 真实项目」的导入在侧栏留下一个空壳项目（旧实现的做法，2026-12-03 报障）。
func (app *ChatApp) importProjectResolver() func(string) string {
	// 快照当前项目路径 → ID，避免导入期间用户在 UI 上改项目导致并发读写。
	byPath := make(map[string]string, len(app.Projects))
	for _, p := range app.Projects {
		if key := normalizeImportPath(p.Path); key != "" && key != "." {
			byPath[key] = p.ID
		}
	}
	resolved := map[string]string{}

	return func(sourcePath string) string {
		key := normalizeImportPath(sourcePath)
		if key == "" || key == "." {
			app.ensureImportFallbackProject()
			return importedSessionsProject
		}
		if id, ok := resolved[key]; ok {
			return id
		}

		id, ok := byPath[key]
		if !ok {
			if isZCodeInternalWorkspace(key) {
				app.ensureImportFallbackProject()
				id = importedSessionsProject
			} else {
				id = app.ensureImportProjectForPath(key)
			}
			byPath[key] = id
		}
		resolved[key] = id
		return id
	}
}

// normalizeImportPath 归一化路径用于项目匹配。
//
// 与 importer 侧 normalizeSourcePath 保持同一口径：Clean + 去尾分隔符，
// 不解析符号链接、不改大小写（与 ComputeProjectHash 一致）。
func normalizeImportPath(path string) string {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return ""
	}
	cleaned := filepath.Clean(trimmed)
	if cleaned == string(filepath.Separator) {
		return cleaned
	}
	return strings.TrimRight(cleaned, string(filepath.Separator))
}

// isZCodeInternalWorkspace 判断路径是否位于 ZCode 的内部工作区。
func isZCodeInternalWorkspace(path string) bool {
	return strings.Contains(path, importInternalWorkspacePrefix)
}

// ensureImportProjectForPath 为源目录登记一个导入项目（已存在则复用）。
//
// 之所以要真的登记：默认「按项目」侧栏只渲染 app.Projects 里的项目，
// 会话的 ProjectID 若指向一个未登记的项目，用户在侧栏里根本看不到它
// （阶段一的真实缺陷，见 spec §11）。
func (app *ChatApp) ensureImportProjectForPath(path string) string {
	// 双检：导入协程是单线程的，但 AddProject 会写盘与改 app.Projects。
	app.mu.Lock()
	for _, p := range app.Projects {
		if normalizeImportPath(p.Path) == path {
			id := p.ID
			app.mu.Unlock()
			return id
		}
	}
	name := filepath.Base(path)
	if name == "" || name == "." || name == string(filepath.Separator) {
		name = "ZCode 导入"
	}
	id := app.uniqueProjectID(name)
	app.mu.Unlock()

	app.AddProject(&ProjectItem{ID: id, Name: name, Path: path})
	return id
}

// ensureImportFallbackProject 登记「已导入的 ZCode 会话」兜底项目。
//
// 兜底项目在 UI 上必须存在，否则内部工作区的会话同样不可见。
func (app *ChatApp) ensureImportFallbackProject() {
	app.mu.Lock()
	exists := app.GetProject(importedSessionsProject) != nil
	app.mu.Unlock()
	if exists {
		return
	}
	app.AddProject(&ProjectItem{
		ID:   importedSessionsProject,
		Name: "已导入的 ZCode 会话",
		Path: ".",
	})
}

// pruneEmptyImportFallbackProject 移除历史遗留的「空兜底项目」。
//
// 旧实现只要导入会话就无条件登记兜底项目，即使会话全部归属真实项目，
// 也会在侧栏留下一个空的「已导入的 ZCode 会话」（2026-12-03 报障）。
// 现在改为 resolver 命中内部工作区时才登记，这里在启动首帧把旧版本留下的
// 空壳一次性移除；兜底项目名下确实有会话时绝不触碰（那是真实数据）。
//
// 只在 UI 线程（View 首帧）调用一次；SessionStore 未就绪时不置标记，
// 留到之后的帧再试。
func (app *ChatApp) pruneEmptyImportFallbackProject() {
	if app.importFallbackPruned || app.SessionStore == nil {
		return
	}
	app.mu.Lock()
	exists := app.GetProject(importedSessionsProject) != nil
	app.mu.Unlock()
	if !exists {
		app.importFallbackPruned = true
		return
	}
	list, err := app.SessionStore.ListSessions()
	if err != nil {
		// 读库失败时不做判断，下一帧再试，避免把有会话的项目误删。
		return
	}
	for _, m := range list {
		if m.ProjectID == importedSessionsProject {
			app.importFallbackPruned = true
			return
		}
	}
	app.importFallbackPruned = true
	app.RemoveProject(importedSessionsProject)
}

// ---------------------------------------------------------------- 项目/任务树

// importExpandedBuckets 记录设置页里展开的项目（按桶键）。
// 与勾选状态分开：展开只是浏览偏好，不影响导入内容。
const (
	importBucketRowLimit = 200
	// importBucketMaxHeight 给项目树一个固定视口。ZCode 数据多时（实测 100+
	// 个项目），不限高会把设置页拉成好几屏，「开始导入」按钮被推到很远，
	// 用户既看不到全貌也没法快速跳到操作区。树内部滚动，页首/页尾保持可见。
	importBucketMaxHeight float32 = 400
)

// importBucketTree 渲染「项目 → 任务 + 记忆」二级勾选树。
//
// 层级：
//
//	[✓] 项目名                      12 个任务 · 28 条记忆
//	      [✓] 记忆 28 条
//	      [✓] 任务标题                 2 天前
//	      [ ] 任务标题                 3 天前
//
// 勾项目行 = 勾它的全部任务；记忆是独立开关，不受任务全选影响。
func (app *ChatApp) importBucketTree(c *ui.Context, tk *theme.Tokens, det zcode.Detection) {
	if len(det.Projects) == 0 {
		return
	}
	app.ImportSelection.ready()

	ui.Column(c).FillWidth().Gap(2).Children(func() {
		ui.Row(c).FillWidth().Height(32).Padding(4, 10).AlignItems(ui.Center).Children(func() {
			display.Text(c, locales.ZcodeImportSelectByProject(), display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption, Strong: true,
			})
			ui.Spacer(c)
			sess, mem := app.ImportSelection.summary(det)
			display.Text(c, locales.ZcodeImportSelectedSummary(sess, mem), display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption,
			})
		})

		// 项目树单独滚动：表头「按项目选择 / 已选 N」常驻，列表高度封顶，
		// 避免项目多时整页被拉长。行间用分隔线，与项目/归档列表同一套列表观感。
		ui.Scroll(c).Vertical().MaxHeight(importBucketMaxHeight).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Children(func() {
				shown := 0
				for _, bucket := range det.Projects {
					if shown >= importBucketRowLimit {
						display.Text(c, locales.ZcodeImportBucketLimit(importBucketRowLimit), display.TextProps{
							Type: display.TextSecondary, FontSize: FontCaption,
						})
						break
					}
					if shown > 0 {
						settingsCardDivider(c, tk)
					}
					shown++
					app.importBucketRow(c, tk, bucket)
				}
			})
		})
	})
}

// importBucketRow 渲染单个源项目及其子项。
func (app *ChatApp) importBucketRow(c *ui.Context, tk *theme.Tokens, b zcode.ProjectBucket) {
	expanded := app.ImportExpandedBuckets[b.Key]
	state := app.ImportSelection.bucketSessionState(b)

	ui.Column(c).FillWidth().Children(func() {
		// 项目行
		row := ui.Row(c).FillWidth().Height(40).Padding(4, 10).Gap(8).
			AlignItems(ui.Center).Cursor(ui.CursorPointer).Radius(tk.BorderRadiusSM)
		if row.Hovered() {
			row.Background(tk.FillTertiary)
		}

		row.Children(func() {
			// 三态勾选：控制该项目下的全部任务。
			checked := state == ui.CheckOn
			choice.Checkbox(c, &checked, "", choice.CheckboxProps{
				Indeterminate: state == ui.CheckMixed,
			}).Label(locales.SettingsProjectsSelectProject() + b.Name)
			if checked != (state == ui.CheckOn) {
				app.ImportSelection.toggleBucketSessions(b, checked)
			}

			// 展开箭头：单独点击区域，避免和勾选冲突。
			chevron := lucide.ChevronRight()
			if expanded {
				chevron = lucide.ChevronDown()
			}
			if action.ActionIcon(c, chevron, action.ActionIconProps{
				Size: theme.Small, Title: locales.ZcodeImportExpandProject(),
			}).Clicked() {
				if app.ImportExpandedBuckets == nil {
					app.ImportExpandedBuckets = map[string]bool{}
				}
				app.ImportExpandedBuckets[b.Key] = !expanded
			}

			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(1).Children(func() {
				display.Text(c, b.Name, display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
				display.Text(c, b.Path, display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption, Code: true, Rows: 1,
				})
			})

			display.Text(c, bucketSummaryText(b), display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
			})
		})

		if !expanded {
			return
		}

		ui.Column(c).FillWidth().Padding(0, 10, 0, 22).Gap(1).Children(func() {
			// 记忆开关：独立于任务勾选。
			if memorySelectable(b) {
				memOn := app.ImportSelection.memoryOn(b)
				mrow := ui.Row(c).FillWidth().Height(30).Padding(2, 8).Gap(8).
					AlignItems(ui.Center).Cursor(ui.CursorPointer).Radius(tk.BorderRadiusSM)
				if mrow.Hovered() {
					mrow.Background(tk.FillTertiary)
				}
				mrow.Children(func() {
					choice.Checkbox(c, &memOn, "", choice.CheckboxProps{}).Label(locales.ZcodeImportSelectProjectMemory())
					if memOn != app.ImportSelection.memoryOn(b) {
						app.ImportSelection.setMemory(b, memOn)
					}
					display.Icon(c, lucide.Brain(), display.IconProps{Size: display.IconSmall}).
						TextColor(tk.TextSecondary)
					display.Text(c, locales.ZcodeImportMemoryCount(b.MemoryCount),
						display.TextProps{FontSize: FontSmall})
					ui.Spacer(c)
				})
			}

			// 任务列表
			if len(b.Sessions) == 0 {
				display.Text(c, locales.ZcodeImportNoTasksInProject(), display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption,
				})
				return
			}
			for _, item := range b.Sessions {
				app.importSessionRow(c, tk, item)
			}
		})
	})
}

// importSessionRow 渲染单条任务的可勾选行。
func (app *ChatApp) importSessionRow(c *ui.Context, tk *theme.Tokens, item zcode.SessionItem) {
	row := ui.Row(c).FillWidth().Height(28).Padding(2, 8).Gap(8).
		AlignItems(ui.Center).Radius(tk.BorderRadiusSM)
	if !item.Imported {
		row.Cursor(ui.CursorPointer)
		if row.Hovered() {
			row.Background(tk.FillTertiary)
		}
	}
	row.Children(func() {
		on := app.ImportSelection.Sessions[item.ID]
		state := ui.CheckOff
		if item.Imported {
			// 已导入项显示为「勾上但禁用」：用户能看出它已处理过，
			// 又不会误以为还需要再导一次。
			state = ui.CheckOn
		} else if on {
			state = ui.CheckOn
		}
		checked := state == ui.CheckOn
		cb := choice.Checkbox(c, &checked, "", choice.CheckboxProps{}).Label(locales.ZcodeImportSelectTaskPrefix() + item.Title)
		if item.Imported {
			cb.Disabled(true)
		}
		if checked != (state == ui.CheckOn) && !item.Imported {
			app.ImportSelection.ready()
			if checked {
				app.ImportSelection.Sessions[item.ID] = true
			} else {
				delete(app.ImportSelection.Sessions, item.ID)
			}
		}

		display.Text(c, item.Title, display.TextProps{
			FontSize: FontSmall, Rows: 1, Type: textTypeForImported(tk, item.Imported),
		})
		ui.Spacer(c)
		if item.Imported {
			display.Text(c, locales.ZcodeImportImported(), display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
			})
		} else if ts := formatRelativeTime(item.UpdatedAt); ts != "" {
			display.Text(c, ts, display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
			})
		}
	})
}

// bucketSummaryText 生成项目行右侧的统计文案。
func bucketSummaryText(b zcode.ProjectBucket) string {
	parts := make([]string, 0, 2)
	if b.SessionCount > 0 {
		if b.Imported > 0 {
			parts = append(parts, locales.ZcodeImportTaskCountImported(b.SessionCount, b.Imported))
		} else {
			parts = append(parts, locales.ZcodeImportTaskCount(b.SessionCount))
		}
	}
	if b.MemoryCount > 0 {
		parts = append(parts, locales.ZcodeImportMemoryCountSuffix(b.MemoryCount))
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, " · ")
}

// textTypeForImported 已导入项用次要色，降低视觉权重。
func textTypeForImported(tk *theme.Tokens, imported bool) display.TextType {
	if imported {
		return display.TextSecondary
	}
	return display.TextDefault
}

// renderOnboarding 首次启动的引导页。
//
// 只有两件事必须让用户先看到：这是本地优先的客户端、本机已有 ZCode 数据可以搬过来。
// 不做多步向导：一屏之内就能决定「导入什么」或「跳过」，避免首启被流程卡住。
func (app *ChatApp) renderOnboarding(c *ui.Context) {
	tk := themeutil.Of(c)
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
					display.Text(c, locales.ZcodeImportWelcomeTitle(), display.TextProps{FontSize: FontHero, Strong: true})
					display.Text(c, locales.ZcodeImportWelcomeSubtitle(),
						display.TextProps{Type: display.TextSecondary, FontSize: FontBody})
				})

				// 检测结果卡片
				app.onboardingDetectCard(c, tk, det, false)

				// 细粒度选择入口：引导页只放总开关，具体项目/任务去设置页。
				if det.Found && (det.MemoryCount > 0 || det.SessionCount > 0) {
					link := action.Button(c, locales.ZcodeImportChooseItemsEllipsis(), action.ButtonProps{
						Variant: action.Text, Size: theme.Small,
					}).Label(locales.ZcodeImportChooseItems())
					if link.Clicked() {
						app.completeOnboarding()
						app.OpenSettings(SettingsSectionImport)
					}
				}

				// 底部动作
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
					skip := action.Button(c, locales.ZcodeImportSkip(), action.ButtonProps{
						Variant: action.Text, Size: theme.Middle,
					}).Label(locales.ZcodeImportSkipOnboarding())
					if skip.Clicked() {
						app.completeOnboarding()
					}

					ui.Spacer(c)

					hasData := det.Found && (det.MemoryCount > 0 || det.SessionCount > 0)
					if hasData {
						app.importActionButton(c, tk, locales.ZcodeImportImportAndStart())
					} else {
						// 没有可导入项时按钮就是「开始使用」：直接结束引导。
						app.importStartButton(c, tk)
					}
				})
			})
		})
	})
}

// onboardingDetectCard 渲染检测结果与勾选项。
//
// 引导页只给「记忆 / 任务」两个总开关（首启时不该让用户面对 50 个项目树），
// 细粒度选择通过「选择具体项目与任务」入口跳到设置页完成。
func (app *ChatApp) onboardingDetectCard(c *ui.Context, tk *theme.Tokens, det zcode.Detection, showDetails bool) {
	card := ui.Column(c).FillWidth().Padding(16).Gap(10).Radius(tk.BorderRadiusLG).
		Background(tk.BgElevated).Border(1, tk.BorderSecondary)
	card.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			display.Icon(c, lucide.HardDriveDownload(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.TextSecondary)
			display.Text(c, locales.ZcodeImportDetectTitle(), display.TextProps{FontSize: FontBody, Strong: true})
		})

		switch {
		case app.ImportDetectErr != "":
			feedback.Alert(c, locales.ZcodeImportDetectFailedTitle(), feedback.AlertProps{
				Type:        feedback.Error,
				Variant:     feedback.Soft,
				Description: app.ImportDetectErr,
				Selectable:  true,
			})
		case !det.Found:
			display.Text(c, locales.ZcodeImportNotFound(),
				display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
		case det.MemoryCount == 0 && det.SessionCount == 0:
			display.Text(c, locales.ZcodeImportNothingNewDetected(), display.TextProps{
				Type: display.TextSecondary, FontSize: FontSmall,
			})
		default:
			display.Text(c, locales.ZcodeImportFoundSummary(
				det.MemoryCount, det.SessionCount, len(det.Projects)),
				display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
			if showDetails {
				app.importBucketTree(c, tk, det)
			} else {
				app.importCategoryToggles(c, tk, det)
			}
			display.Text(c, locales.ZcodeImportReadOnlyNote(), display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption,
			})
		}
	})
}

// importCategoryToggles 渲染引导页的两个总开关：全部记忆 / 全部任务。
func (app *ChatApp) importCategoryToggles(c *ui.Context, tk *theme.Tokens, det zcode.Detection) {
	memOn := len(app.ImportSelection.MemoryBuckets) > 0
	sessOn := len(app.ImportSelection.Sessions) > 0

	if det.MemoryCount > 0 {
		app.importCheckbox(c, tk, locales.ZcodeImportAllMemories(),
			locales.ZcodeImportAllMemoriesHint(det.MemoryCount, countMemoryBuckets(det)),
			&memOn, func(on bool) {
				app.ImportSelection.ready()
				for _, b := range det.Projects {
					app.ImportSelection.setMemory(b, on && memorySelectable(b))
				}
			})
	}
	if det.SessionCount > 0 {
		app.importCheckbox(c, tk, locales.ZcodeImportAllTasks(),
			locales.ZcodeImportAllTasksHint(det.SessionCount),
			&sessOn, func(on bool) {
				app.ImportSelection.ready()
				for _, b := range det.Projects {
					app.ImportSelection.toggleBucketSessions(b, on)
				}
			})
	}
}

// countMemoryBuckets 统计有记忆的项目数。
func countMemoryBuckets(det zcode.Detection) int {
	n := 0
	for _, b := range det.Projects {
		if memorySelectable(b) {
			n++
		}
	}
	return n
}

// importCheckbox 渲染一行带说明文字的勾选项。
//
// onToggle 非 nil 时由调用方处理状态变更（用于一次性勾选多个子项）；
// 为 nil 时只翻转传入的布尔值。
func (app *ChatApp) importCheckbox(c *ui.Context, tk *theme.Tokens, label, hint string, value *bool, onToggle func(bool)) {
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
		if onToggle != nil {
			onToggle(*value)
		}
	}
}

// importStartButton 渲染「开始使用」按钮：无数据可导时只结束引导。
func (app *ChatApp) importStartButton(c *ui.Context, tk *theme.Tokens) {
	btn := action.Button(c, locales.ZcodeImportGetStarted(), action.ButtonProps{
		Variant: action.Primary, Size: theme.Middle,
	}).Label(locales.ZcodeImportGetStarted())
	if btn.Clicked() {
		app.completeOnboarding()
	}
}

// importActionButton 渲染导入/开始使用的主按钮。
func (app *ChatApp) importActionButton(c *ui.Context, tk *theme.Tokens, label string) {
	shown := label
	if app.ImportRunning {
		shown = locales.ZcodeImportImporting()
	}
	btn := action.Button(c, shown, action.ButtonProps{
		Variant: action.Primary, Size: theme.Middle,
	}).Label(label)
	if app.ImportRunning {
		btn.Disabled(true)
	}

	if !btn.Clicked() || app.ImportRunning {
		return
	}
	det := app.ImportDetect
	sel := app.ImportSelection.toImportSelection(det)
	if !sel.Memories && !sel.Sessions {
		hint := importSelectionHint(det)
		app.StatusMessage = hint
		app.toast(feedback.ToastWarning, locales.ZcodeImportNothingSelected(), hint)
		return
	}
	// 兜底项目「已导入的 ZCode 会话」不在这里预登记：只有会话真的落在 ZCode
	// 内部工作区时，importProjectResolver 才按需登记，避免留下空壳项目。
	// 引导页上点「导入并开始使用」意味着引导结束；设置页里 re-enter 不会重复写盘。
	app.completeOnboarding()
	app.StartZCodeImport(sel)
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
	// ListSessions 结果由 sessionMetasCached 缓存；导入绕过正常 UI 写路径，
	// 这里显式失效，宿主在导入完成的同一帧就能看到新条目。
	app.ImportDetectAt = time.Time{}
	app.invalidateSessionMetaCache()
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
// 与引导页同一套检测，但这里是常驻入口：可以按项目/任务逐项挑选、随时重跑、查看上次结果。
// 走 settingsScrollBody 以对齐其它设置分区的页宽与滚动行为。
func (app *ChatApp) renderSettingsImport(c *ui.Context, tk *theme.Tokens) {
	det := app.RefreshZCodeDetection(false)

	app.settingsScrollBody(c, func() {
		ui.Column(c).FillWidth().Gap(4).Children(func() {
			display.Text(c, locales.SettingsImport(), display.TextProps{FontSize: FontTitle, Strong: true})
			display.Text(c, locales.ZcodeImportSettingsDescription(),
				display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
		})

		app.onboardingDetectCard(c, tk, det, true)

		if app.ImportResult != nil {
			app.importResultCard(c, tk, *app.ImportResult)
		}

		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
			refresh := action.Button(c, locales.ZcodeImportRedetect(), action.ButtonProps{
				Variant: action.Filled, Size: theme.Middle,
			}).Label(locales.ZcodeImportRedetect())
			if refresh.Clicked() {
				app.RefreshZCodeDetection(true)
			}

			// 快捷选择：清空 / 全选记忆 / 全选任务。
			if det.MemoryCount > 0 || det.SessionCount > 0 {
				clear := action.Button(c, locales.ZcodeImportClearSelection(), action.ButtonProps{
					Variant: action.Text, Size: theme.Middle,
				}).Label(locales.ZcodeImportClearSelection())
				if clear.Clicked() {
					app.ImportSelection.reset()
				}
			}

			ui.Spacer(c)

			app.importActionButton(c, tk, locales.ZcodeImportStartImport())
		})
	})
}

// importResultCard 展示上次导入的结果摘要与失败明细。
func (app *ChatApp) importResultCard(c *ui.Context, tk *theme.Tokens, res zcode.ImportResult) {
	card := ui.Column(c).FillWidth().Padding(14).Gap(8).Radius(tk.BorderRadiusLG).
		Background(tk.FillQuaternary).Border(1, tk.BorderSecondary)
	card.Children(func() {
		display.Text(c, locales.ZcodeImportLastResult(), display.TextProps{FontSize: FontBody, Strong: true})
		display.Text(c, locales.ZcodeImportResultSummary(
			res.MemoriesImported, res.SessionsImported, res.MemoriesSkipped, res.SessionsSkipped),
			display.TextProps{FontSize: FontSmall})
		if len(res.ProjectsTouched) > 0 {
			display.Text(c, locales.ZcodeImportProjectsTouched(len(res.ProjectsTouched)),
				display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
		}
		if len(res.Errors) > 0 {
			maxErrors := 5
			details := make([]string, 0, maxErrors)
			for i, e := range res.Errors {
				if i >= maxErrors {
					break
				}
				details = append(details, "· "+e)
			}
			if len(res.Errors) > len(details) {
				details = append(details, locales.ZcodeImportMoreErrors(len(res.Errors)))
			}
			feedback.Alert(c, locales.ZcodeImportErrorsTitle(len(res.Errors)), feedback.AlertProps{
				Type:        feedback.Warning,
				Variant:     feedback.Soft,
				Description: strings.Join(details, "\n"),
				Selectable:  true,
			})
		}
	})
}

// importedSessionsProject 是兜底项目 ID（与 importer 包保持一致）。
const importedSessionsProject = "zcode-imported"
