package ui

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// 本文件实现「新建项目」流程（对齐原版 ProjectCreation + ProjectFolderTrustDialog）：
//   1. 填写项目名称与源文件夹（可弹系统文件夹选择器）；
//   2. 名称为空 → 用文件夹最后一级目录名；
//   3. 文件夹为空 → 在 ~/.cofellow/workspace/<时间戳> 自动建内部工作区；
//   4. 源文件夹已存在 → 先弹「信任此文件夹吗？」确认，确认后才创建项目。

// OpenCreateProject 打开新建项目弹窗。
func (app *ChatApp) OpenCreateProject() {
	app.mu.Lock()
	defer app.mu.Unlock()
	app.CreateProjectModalOpen = true
	app.NewProjectName = ""
	app.NewProjectPath = ""
	app.ProjectFormError = ""
}

// PickProjectFolder 调起系统文件夹选择器（由桌面入口注入 OnPickFolder）。
// 选择结果通过 Dispatcher 回到 UI 线程，避免跨线程写状态。
func (app *ChatApp) PickProjectFolder() {
	if app.OnPickFolder == nil {
		app.ProjectFormError = locales.ProjectsPickerUnsupported()
		return
	}
	go func() {
		path, err := app.OnPickFolder()
		app.Dispatcher(func() {
			app.mu.Lock()
			defer app.mu.Unlock()
			if err != nil {
				app.ProjectFormError = locales.ProjectsFolderPickFailed() + err.Error()
				return
			}
			if strings.TrimSpace(path) == "" {
				return // 用户取消
			}
			app.NewProjectPath = path
			app.ProjectFormError = ""
		})
	}()
}

// SubmitCreateProject 校验并推进创建流程：
// 已有文件夹 → 打开信任确认；不存在的文件夹 → 直接创建目录并登记项目。
func (app *ChatApp) SubmitCreateProject() {
	app.mu.Lock()
	name := strings.TrimSpace(app.NewProjectName)
	path := strings.TrimSpace(app.NewProjectPath)

	// 源文件夹为空：自动创建内部工作区（原版「仅本地 0 root 时自动建 ~/.zcode/workspace/<ts>」）。
	// 自己刚创建的目录不需要走「信任文件夹」确认。
	internalWorkspace := false
	if path == "" {
		internal := filepath.Join(config.AppHome(), "workspace", time.Now().Format("20060102-150405"))
		if err := os.MkdirAll(internal, 0o755); err != nil {
			app.ProjectFormError = locales.ProjectsCreateWorkspaceFailed() + err.Error()
			app.mu.Unlock()
			return
		}
		path = internal
		internalWorkspace = true
	}

	// 名称为空：用文件夹最后一级目录名。
	if name == "" {
		name = filepath.Base(path)
		if name == "." || name == "/" || name == "" {
			name = "新项目"
		}
	}
	if name == "" {
		app.ProjectFormError = locales.ProjectsNameRequired()
		app.mu.Unlock()
		return
	}

	// 同一路径不允许重复登记。
	for _, p := range app.Projects {
		if p.Path == path {
			app.ProjectFormError = locales.ProjectsFolderTaken(p.Name)
			app.mu.Unlock()
			return
		}
	}

	info, statErr := os.Stat(path)
	app.mu.Unlock()

	if !internalWorkspace && statErr == nil && info.IsDir() {
		// 已有文件夹 → 先确认信任（原版 ProjectFolderTrustDialog）。
		app.mu.Lock()
		app.TrustFolderPath = path
		app.TrustFolderName = name
		app.TrustFolderModalOpen = true
		app.CreateProjectModalOpen = false
		app.mu.Unlock()
		return
	}

	if !internalWorkspace && statErr != nil && !os.IsNotExist(statErr) {
		app.mu.Lock()
		app.ProjectFormError = locales.ProjectsPathInaccessible() + statErr.Error()
		app.mu.Unlock()
		return
	}

	// 路径不存在：创建目录后直接登记（新建目录无需信任确认）。
	if err := os.MkdirAll(path, 0o755); err != nil {
		app.mu.Lock()
		app.ProjectFormError = locales.ProjectsCreateFolderFailed() + err.Error()
		app.mu.Unlock()
		return
	}

	app.createProjectAndClose(name, path)
}

// CancelTrustFolder 关闭信任确认，回到「创建项目」页继续调整文件夹；
// 退出整条创建流程应走创建页自己的「取消」，不要把两步一起关掉。
func (app *ChatApp) CancelTrustFolder() {
	app.TrustFolderModalOpen = false
	app.CreateProjectModalOpen = true
}

// ConfirmTrustFolder 用户确认信任该文件夹后登记项目。
func (app *ChatApp) ConfirmTrustFolder() {
	app.mu.Lock()
	name := app.TrustFolderName
	path := app.TrustFolderPath
	app.TrustFolderModalOpen = false
	app.mu.Unlock()
	app.createProjectAndClose(name, path)
}

// createProjectAndClose 落盘项目并关闭弹窗。
func (app *ChatApp) createProjectAndClose(name, path string) {
	app.mu.Lock()
	id := app.uniqueProjectID(name)
	app.mu.Unlock()

	app.AddProject(&ProjectItem{ID: id, Name: name, Path: path})

	app.mu.Lock()
	app.CreateProjectModalOpen = false
	app.TrustFolderModalOpen = false
	app.NewProjectName = ""
	app.NewProjectPath = ""
	app.ProjectFormError = ""
	app.StatusMessage = locales.ProjectsCreated(name)
	app.mu.Unlock()
}

// SwitchBranch 切换当前项目/草稿所在工作区的 Git 分支。
//
// 失败按 parseGitBranchIssue 分类：
//   - 「本地改动会被覆盖」两类 → 打开受阻对话框，引导用户提交后自动重试切换
//     （对齐原版 GitBranchSwitcher 的 blocked → commit → 自动切换）；
//   - 其余失败 → toast 报错。旧实现把错误写进无人渲染的 StatusMessage，
//     用户看到的是「点了分支没反应」。
func (app *ChatApp) SwitchBranch(branch string) {
	_, path := app.draftProjectContext()
	app.mu.Lock()
	if app.BranchTargetPath != "" {
		path = app.BranchTargetPath
	}
	app.BranchMenuOpen = false
	app.mu.Unlock()

	if err := ensureGitAvailable(); err != nil {
		app.toast(feedback.ToastError, locales.ProjectsSwitchBranchFailed(), err.Error())
		return
	}
	// 在后台协程里跑 git：检出会写工作树与索引，大仓库上可能耗时，
	// 不能阻塞 UI 主循环（铁律 5：结果经 dispatchUI 回写）。
	go func() {
		out, err := runGitInWorkspace(path, "checkout", branch)
		app.dispatchUI(func() {
			if err == nil {
				invalidateGitCaches()
				app.mu.Lock()
				app.StatusMessage = locales.ProjectsSwitchedBranch(branch)
				app.mu.Unlock()
				app.toast(feedback.ToastSuccess, locales.ProjectsBranchSwitched(), branch)
				app.RefreshBranches()
				return
			}
			issue := parseGitBranchIssue(out)
			if isBranchCommitAssistIssue(issue.Code) {
				app.openBranchAssist(path, branch, issue)
				return
			}
			app.mu.Lock()
			app.StatusMessage = locales.ProjectsSwitchBranchFailedDetail() + issue.Detail
			app.mu.Unlock()
			app.toast(feedback.ToastError, locales.ProjectsSwitchBranchFailed(), branchIssueSummary(issue))
		})
	}()
}

// branchIssueSummary 把一次分支失败压成一行可展示文案（toast 描述位）。
// 详情首行通常就是 git 的原因说明，足以让用户知道下一步该做什么。
func branchIssueSummary(issue gitBranchIssue) string {
	if len(issue.Paths) > 0 {
		first := strings.SplitN(issue.Detail, "\n", 2)[0]
		return locales.ProjectsFilesAffected(first, len(issue.Paths))
	}
	switch issue.Code {
	case issueTargetNotFound:
		return locales.ProjectsBranchNotFound()
	case issueBranchInWorktree:
		return locales.ProjectsBranchInWorktree()
	case issueConflictsPresent:
		return locales.ProjectsConflictsPresent()
	case issueOperationInProgress:
		return locales.ProjectsOperationInProgress()
	}
	if line := strings.SplitN(issue.Detail, "\n", 2)[0]; line != "" {
		return line
	}
	return locales.ProjectsGitSwitchFailed()
}

// openBranchAssist 打开「提交更改以切换分支」对话框并按 git 报错填充受影响文件。
//
// 受影响文件的行数取自 workspaceDiffFiles（git diff HEAD 口径，含已暂存），
// 报错里列出但 diff 里找不到明细的路径也会保留，行数记 0——
// 未跟踪文件正是这种情况，用户仍需要看到它会被覆盖。
func (app *ChatApp) openBranchAssist(workspacePath, target string, issue gitBranchIssue) {
	preview := make([]workspaceFileChange, 0, len(issue.Paths))
	byPath := map[string]workspaceFileChange{}
	for _, ch := range workspaceDiffFiles(workspacePath) {
		byPath[filepathToSlash(ch.Path)] = ch
	}
	for _, p := range issue.Paths {
		if ch, ok := byPath[p]; ok {
			preview = append(preview, ch)
			continue
		}
		preview = append(preview, workspaceFileChange{Path: p})
	}

	name, email := gitCommitIdentity(workspacePath)

	app.mu.Lock()
	app.BranchAssistPath = workspacePath
	app.BranchAssistTarget = target
	app.BranchAssistIssue = issue
	app.BranchAssistFiles = preview
	app.BranchCommitMessage = ""
	app.BranchCommitError = ""
	app.BranchBusy = false
	app.BranchCommitIdentityMissing = name == "" || email == ""
	app.BranchAssistOpen = true
	app.BranchCommitOpen = false
	app.mu.Unlock()
}

// openBranchCommit 从受阻对话框进入提交对话框（原版 blockedDialog.submitAction）。
func (app *ChatApp) openBranchCommit() {
	app.mu.Lock()
	app.BranchAssistOpen = false
	app.BranchCommitOpen = true
	app.BranchCommitError = ""
	app.mu.Unlock()
}

// closeBranchAssist 收起两步引导并复位草稿态（取消、关闭、成功后调用）。
func (app *ChatApp) closeBranchAssist() {
	app.mu.Lock()
	app.BranchAssistOpen = false
	app.BranchCommitOpen = false
	app.BranchAssistFiles = nil
	app.BranchCommitError = ""
	app.BranchCommitMessage = ""
	app.BranchBusy = false
	app.mu.Unlock()
}

// commitAndSwitchBranch 执行「暂存 → 提交 → 重试切换」，对齐原版 commitAndSwitchBranch。
//
// 暂存范围用 git add -A（工作区全部未提交改动）：原版提交对话框的帮助文案
// 明确说明「默认提交当前工作区内的全部未提交改动」。提交信息留空时用
// buildBranchAutoCommitMessage 生成。
func (app *ChatApp) commitAndSwitchBranch() {
	app.mu.Lock()
	if app.BranchBusy {
		app.mu.Unlock()
		return
	}
	path := app.BranchAssistPath
	target := app.BranchAssistTarget
	message := strings.TrimSpace(app.BranchCommitMessage)
	app.BranchBusy = true
	app.BranchCommitError = ""
	app.mu.Unlock()

	if message == "" {
		message = buildBranchAutoCommitMessage(target)
	}

	go func() {
		fail := func(msg string) {
			app.dispatchUI(func() {
				app.mu.Lock()
				app.BranchCommitError = msg
				app.BranchBusy = false
				app.mu.Unlock()
			})
		}

		if err := ensureGitAvailable(); err != nil {
			fail(err.Error())
			return
		}
		if err := stageAllChanges(path); err != nil {
			fail(err.Error())
			return
		}
		if err := commitWorkspaceChanges(path, message); err != nil {
			fail(locales.ProjectsCommitFailed() + err.Error())
			return
		}

		out, err := runGitInWorkspace(path, "checkout", target)
		if err != nil {
			// 提交已经完成，切换仍失败：把新原因展示在对话框里，保留用户输入，
			// 让用户可以取消或再试（原版同样在对话框内回显错误）。
			issue := parseGitBranchIssue(out)
			fail(branchIssueSummary(issue))
			return
		}

		app.dispatchUI(func() {
			invalidateGitCaches()
			app.closeBranchAssist()
			app.mu.Lock()
			app.StatusMessage = locales.ProjectsCommittedAndSwitched(target)
			app.mu.Unlock()
			app.toast(feedback.ToastSuccess, locales.ProjectsBranchSwitched(), target)
			app.RefreshBranches()
		})
	}()
}

// RefreshBranches 重新读取当前工作区的分支列表（打开分支菜单时调用）。
func (app *ChatApp) RefreshBranches() {
	_, path := app.draftProjectContext()
	app.mu.Lock()
	app.BranchTargetPath = path
	app.BranchChoices = workspaceBranches(path)
	app.BranchChoicesAt = time.Now()
	app.mu.Unlock()
}

// renderCreateProjectModal 新建项目弹窗（对齐图一）。
func (app *ChatApp) renderCreateProjectModal(c *ui.Context) {
	if !app.CreateProjectModalOpen {
		return
	}
	app.RefreshBranches()
	tk := themeutil.Of(c)

	appModal(c, &app.CreateProjectModalOpen, 480, func() {
		// 标题行
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			display.Text(c, locales.ProjectsCreateTitle(), display.TextProps{FontSize: FontTitle, Strong: true})
			ui.Spacer(c)
			if action.ActionIcon(c, lucide.X(), action.ActionIconProps{Size: theme.Small, Title: locales.CommonClose()}).Clicked() {
				app.CreateProjectModalOpen = false
			}
		})

		// 项目名称
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			display.Text(c, locales.ProjectsNameLabel(), display.TextProps{FontSize: FontBody, Strong: true})
			ui.TextInput(c, &app.NewProjectName).FillWidth().Height(36).
				Padding(0, 10).Radius(tk.BorderRadius).Background(tk.FillTertiary).
				Border(1, tk.Border).Placeholder(locales.ProjectsNamePlaceholder())
			display.Text(c, locales.ProjectsNameHint(), display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption,
			})
		})

		// 设备（本机单选，占位对齐原版）
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			display.Text(c, locales.ProjectsDeviceLabel(), display.TextProps{FontSize: FontBody, Strong: true})
			ui.Row(c).FillWidth().Height(36).Padding(0, 10).Radius(tk.BorderRadius).
				Background(tk.FillTertiary).Border(1, tk.Border).AlignItems(ui.Center).Gap(8).Children(func() {
				display.Icon(c, lucide.Monitor(), display.IconProps{Size: display.IconSmall})
				display.Text(c, locales.ProjectsThisComputer(), display.TextProps{FontSize: FontBody})
				ui.Spacer(c)
				display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: display.IconSmall})
			})
		})

		// 源文件夹
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			display.Text(c, locales.ProjectsSourceFolderLabel(), display.TextProps{FontSize: FontBody, Strong: true})

			if strings.TrimSpace(app.NewProjectPath) == "" {
				// 未选择：虚线风格的空态选择框（点击调起文件夹选择器）
				box := ui.ButtonBase(c).FillWidth().Padding(20).Radius(10).
					Background(tk.FillQuaternary).Border(1, tk.BorderSecondary).
					Cursor(ui.CursorPointer).Label(locales.ProjectsChooseFolder())
				box.Children(func() {
					ui.Column(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Box(c).Size(36, 36).Radius(10).Background(tk.FillTertiary).
							AlignItems(ui.Center).Justify(ui.Center).Children(func() {
							display.Icon(c, lucide.FolderPlus(), display.IconProps{Size: display.IconMiddle})
						})
						display.Text(c, locales.ProjectsChooseFolder(), display.TextProps{FontSize: FontBody, Strong: true})
						display.Text(c, locales.ProjectsFolderAccessHint(), display.TextProps{
							Type: display.TextSecondary, FontSize: FontSmall,
						})
					})
				})
				if box.Clicked() {
					app.PickProjectFolder()
				}
				ui.Row(c).FillWidth().Children(func() {
					if action.Button(c, locales.ProjectsEnterPathManually(), action.ButtonProps{Variant: action.Text, Size: theme.Small}).Clicked() {
						app.NewProjectPath = "."
					}
				})
			} else {
				// 已选择：主文件夹行 + 更换入口
				ui.Column(c).FillWidth().Radius(10).Border(1, tk.BorderSecondary).Children(func() {
					ui.Row(c).FillWidth().Height(40).Padding(0, 10).AlignItems(ui.Center).Gap(8).Children(func() {
						display.Icon(c, lucide.Folder(), display.IconProps{Size: display.IconSmall})
						ui.Column(c).Grow(1).MinWidth(0).Children(func() {
							display.Text(c, filepath.Base(app.NewProjectPath), display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
							display.Text(c, app.NewProjectPath, display.TextProps{
								Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
							})
						})
						ui.Row(c).Height(20).Padding(0, 8).Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).AlignItems(ui.Center).Children(func() {
							display.Text(c, locales.ProjectsPrimaryBadge(), display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
						})
						if action.ActionIcon(c, lucide.X(), action.ActionIconProps{Size: theme.Small, Title: locales.CommonRemove()}).Clicked() {
							app.NewProjectPath = ""
						}
					})
					ui.Row(c).FillWidth().Height(36).Padding(0, 10).AlignItems(ui.Center).Gap(8).
						BorderWidth(1, 0, 0, 0).BorderColor(tk.BorderSecondary).Cursor(ui.CursorPointer).Children(func() {
						display.Icon(c, lucide.FolderPlus(), display.IconProps{Size: display.IconSmall})
						display.Text(c, locales.ProjectsChangeFolder(), display.TextProps{FontSize: FontBody, Type: display.TextSecondary})
					})
				})
			}

			display.Text(c, locales.ProjectsNoFolderHint(), display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption,
			})
		})

		if app.ProjectFormError != "" {
			ui.Row(c).FillWidth().Padding(8, 10).Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).Children(func() {
				display.Text(c, app.ProjectFormError, display.TextProps{FontSize: FontSmall})
			})
		}

		// 底部按钮：取消 / 创建项目
		ui.Row(c).FillWidth().Justify(ui.End).Gap(10).Children(func() {
			if action.Button(c, locales.CommonCancel(), action.ButtonProps{Variant: action.Default}).Clicked() {
				app.CreateProjectModalOpen = false
			}
			if action.Button(c, locales.ProjectsCreateTitle(), action.ButtonProps{Variant: action.Primary}).Clicked() {
				app.SubmitCreateProject()
			}
		})
	})
}

// renderTrustFolderModal 信任文件夹确认（对齐图二）。
func (app *ChatApp) renderTrustFolderModal(c *ui.Context) {
	if !app.TrustFolderModalOpen {
		return
	}

	appModal(c, &app.TrustFolderModalOpen, 560, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			display.Text(c, locales.ProjectsTrustTitle(), display.TextProps{FontSize: FontTitle, Strong: true})
			ui.Spacer(c)
			if action.ActionIcon(c, lucide.X(), action.ActionIconProps{Size: theme.Small, Title: locales.CommonClose()}).Clicked() {
				app.CancelTrustFolder()
			}
		})

		display.Text(c, locales.ProjectsThisComputer(), display.TextProps{Type: display.TextSecondary, FontSize: FontBody})
		display.Text(c, app.TrustFolderPath, display.TextProps{FontSize: FontBody, Code: true})
		display.Text(c, locales.ProjectsTrustDescription(), display.TextProps{
			Type: display.TextSecondary, FontSize: FontBody,
		})
		if strings.TrimSpace(app.TrustFolderName) != "" {
			display.Text(c, locales.ProjectsWillCreate()+app.TrustFolderName, display.TextProps{FontSize: FontSmall})
		}

		ui.Row(c).FillWidth().Justify(ui.End).Gap(10).Children(func() {
			if action.Button(c, locales.CommonCancel(), action.ButtonProps{Variant: action.Default}).Clicked() {
				app.CancelTrustFolder()
			}
			if action.Button(c, locales.ProjectsTrustAndCreate(), action.ButtonProps{Variant: action.Primary}).Clicked() {
				app.ConfirmTrustFolder()
			}
		})
	})
}
