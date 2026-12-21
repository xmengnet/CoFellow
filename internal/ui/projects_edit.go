package ui

import (
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// 本文件实现「编辑项目」弹窗（对齐原版 ProjectEditor 的编辑态）：
//   项目名称 + 源文件夹（单根，与项目模型一致）+ 删除项目 / 取消 / 保存。
//
// CoFellow 的项目模型只有一个 Path（原版是多 roots + primary），所以这里不画
// 「添加文件夹 / 设为主要」这些多根控件——画了也存不进去。夹在中间的是一份
// 草稿值：只有点「保存」才写回 ProjectItem，取消/关闭不影响清单。

// OpenEditProject 打开某个项目的编辑弹窗，并把当前值拷进草稿字段。
// 找不到项目时静默返回（项目可能刚被另一个入口删掉）。
func (app *ChatApp) OpenEditProject(id string) {
	app.mu.Lock()
	defer app.mu.Unlock()

	p := app.findProjectLocked(id)
	if p == nil {
		return
	}
	app.EditProjectID = p.ID
	app.EditProjectName = p.Name
	app.EditProjectPath = p.Path
	app.EditProjectError = ""
	app.EditProjectConfirmDelete = false
	app.EditProjectModalOpen = true
}

// CloseEditProject 关掉编辑弹窗并清空草稿，避免下次打开残留上一次的输入。
func (app *ChatApp) CloseEditProject() {
	app.mu.Lock()
	defer app.mu.Unlock()
	app.resetEditProjectLocked()
}

func (app *ChatApp) resetEditProjectLocked() {
	app.EditProjectModalOpen = false
	app.EditProjectID = ""
	app.EditProjectName = ""
	app.EditProjectPath = ""
	app.EditProjectError = ""
	app.EditProjectConfirmDelete = false
}

// SubmitEditProject 保存名称与源文件夹。校验失败时错误留在弹窗里，不关闭。
func (app *ChatApp) SubmitEditProject() {
	app.mu.Lock()
	id := app.EditProjectID
	name := app.EditProjectName
	path := app.EditProjectPath
	app.mu.Unlock()

	if err := app.UpdateProject(id, name, path); err != nil {
		app.mu.Lock()
		app.EditProjectError = err.Error()
		app.mu.Unlock()
		return
	}
	app.CloseEditProject()
}

// ConfirmDeleteEditedProject 删除当前编辑的项目（二次确认之后调用）。
// 复用 RemoveProjects 的语义：只从清单里移除，不删会话与磁盘文件。
func (app *ChatApp) ConfirmDeleteEditedProject() {
	app.mu.Lock()
	id := app.EditProjectID
	app.mu.Unlock()
	if id == "" {
		return
	}
	app.RemoveProject(id)
	app.CloseEditProject()
}

// renderEditProjectModal 渲染编辑项目弹窗。
func (app *ChatApp) renderEditProjectModal(c *ui.Context) {
	if !app.EditProjectModalOpen {
		return
	}
	tk := themeutil.Of(c)

	appModal(c, &app.EditProjectModalOpen, 480, func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			display.Text(c, locales.ProjectMenuEdit(), display.TextProps{FontSize: FontTitle, Strong: true})
			ui.Spacer(c)
			if action.ActionIcon(c, lucide.X(), action.ActionIconProps{Size: theme.Small, Title: locales.CommonClose()}).Clicked() {
				app.CloseEditProject()
			}
		})

		// 项目名称
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			display.Text(c, locales.ProjectsNameLabel(), display.TextProps{FontSize: FontBody, Strong: true})
			in := ui.TextInput(c, &app.EditProjectName).FillWidth().Height(36).
				Padding(0, 10).Radius(tk.BorderRadius).Background(tk.FillTertiary).
				Border(1, tk.Border).Placeholder(locales.ProjectsNameLabel()).AutoFocus()
			// 回车等同点保存：原版输入框在同一张表单里，回车不会另有含义。
			if in.Submitted() {
				app.SubmitEditProject()
			}
		})

		// 源文件夹：单根展示 + 更换入口
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			display.Text(c, locales.ProjectsSourceFolderLabel(), display.TextProps{FontSize: FontBody, Strong: true})
			ui.Column(c).FillWidth().Radius(10).Border(1, tk.BorderSecondary).Children(func() {
				ui.Row(c).FillWidth().Height(40).Padding(0, 10).AlignItems(ui.Center).Gap(8).Children(func() {
					display.Icon(c, lucide.Folder(), display.IconProps{Size: display.IconSmall})
					ui.Column(c).Grow(1).MinWidth(0).Children(func() {
						display.Text(c, filepath.Base(app.EditProjectPath), display.TextProps{
							FontSize: FontBody, Strong: true, Rows: 1,
						})
						display.Text(c, app.EditProjectPath, display.TextProps{
							Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
						})
					})
					ui.Row(c).Height(20).Padding(0, 8).Radius(tk.BorderRadiusSM).
						Background(tk.FillTertiary).AlignItems(ui.Center).Children(func() {
						display.Text(c, locales.ProjectsPrimaryBadge(), display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
					})
				})
				change := ui.Row(c).FillWidth().Height(36).Padding(0, 10).
					AlignItems(ui.Center).Gap(8).Cursor(ui.CursorPointer).Label(locales.ProjectsChangeSourceFolderLabel()).
					BorderWidth(1, 0, 0, 0).BorderColor(tk.BorderSecondary)
				if change.Hovered() {
					change.Background(tk.FillTertiary)
				}
				change.Children(func() {
					display.Icon(c, lucide.FolderOpen(), display.IconProps{Size: display.IconSmall})
					display.Text(c, locales.ProjectsChangeFolder(), display.TextProps{FontSize: FontBody, Type: display.TextSecondary})
				})
				if change.Clicked() {
					app.pickEditProjectFolder()
				}
			})
		})

		// 切换到别的目录会连同该目录下的会话一起迁移，先说清楚。
		display.Text(c, locales.ProjectsChangeFolderNote(),
			display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})

		if app.EditProjectError != "" {
			ui.Row(c).FillWidth().Padding(8, 10).Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).Children(func() {
				display.Text(c, app.EditProjectError, display.TextProps{FontSize: FontSmall, Type: display.TextDanger})
			})
		}

		// 底部：删除（靠左、危险色）/ 取消 / 保存
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
			deleteBtn := ui.ButtonBase(c).Height(32).PaddingX(12).Radius(tk.BorderRadius).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(locales.ProjectsDeleteProject()).
				Background(tk.ErrorFill).Border(1, tk.ErrorBorder)
			if deleteBtn.Hovered() {
				deleteBtn.Background(tk.ErrorFillSecondary)
			}
			deleteBtn.Children(func() {
				display.Text(c, locales.ProjectsDeleteProject(), display.TextProps{FontSize: FontBody, Strong: true}).
					TextColor(tk.ErrorText)
			})
			if deleteBtn.Clicked() {
				app.EditProjectConfirmDelete = true
			}

			ui.Spacer(c)

			if action.Button(c, locales.CommonCancel(), action.ButtonProps{Variant: action.Default}).Clicked() {
				app.CloseEditProject()
			}
			if action.Button(c, locales.CommonSave(), action.ButtonProps{Variant: action.Primary}).Clicked() {
				app.SubmitEditProject()
			}
		})
	})

	// 删除二次确认：删除是破坏性动作，但只影响清单，不需要用户打字确认。
	appConfirm(c, &app.EditProjectConfirmDelete, 440, appConfirmProps{
		Title:        locales.ProjectsDeleteTitle(),
		Description:  locales.ProjectsDeleteDescription(),
		Items:        []string{app.EditProjectName},
		ConfirmLabel: locales.CommonDelete(),
		Danger:       true,
		OnConfirm:    func() { app.ConfirmDeleteEditedProject() },
	})
}

// pickEditProjectFolder 用系统文件夹选择器替换编辑弹窗里的源文件夹。
// 与新建流程共用同一个宿主回调（OnPickFolder），结果经 Dispatcher 回到 UI 线程。
func (app *ChatApp) pickEditProjectFolder() {
	if app.OnPickFolder == nil {
		app.mu.Lock()
		app.EditProjectError = locales.ProjectsPickerUnsupportedEdit()
		app.mu.Unlock()
		return
	}
	go func() {
		path, err := app.OnPickFolder()
		app.Dispatcher(func() {
			app.mu.Lock()
			defer app.mu.Unlock()
			if err != nil {
				app.EditProjectError = locales.ProjectsFolderPickFailed() + err.Error()
				return
			}
			if strings.TrimSpace(path) == "" {
				return // 用户取消
			}
			app.EditProjectPath = path
			app.EditProjectError = ""
		})
	}()
}
