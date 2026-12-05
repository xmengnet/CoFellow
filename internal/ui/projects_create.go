package ui

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/config"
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
		app.ProjectFormError = "当前环境不支持系统文件夹选择，请手动填写源文件夹路径"
		return
	}
	go func() {
		path, err := app.OnPickFolder()
		app.Dispatcher(func() {
			app.mu.Lock()
			defer app.mu.Unlock()
			if err != nil {
				app.ProjectFormError = "选择文件夹失败: " + err.Error()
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
			app.ProjectFormError = "创建内部工作区失败: " + err.Error()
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
		app.ProjectFormError = "项目名称不能为空"
		app.mu.Unlock()
		return
	}

	// 同一路径不允许重复登记。
	for _, p := range app.Projects {
		if p.Path == path {
			app.ProjectFormError = "该文件夹已属于项目「" + p.Name + "」"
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
		app.ProjectFormError = "无法访问该路径: " + statErr.Error()
		app.mu.Unlock()
		return
	}

	// 路径不存在：创建目录后直接登记（新建目录无需信任确认）。
	if err := os.MkdirAll(path, 0o755); err != nil {
		app.mu.Lock()
		app.ProjectFormError = "创建文件夹失败: " + err.Error()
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
	app.StatusMessage = "已创建项目 " + name
	app.mu.Unlock()
}

// SwitchBranch 切换当前项目/草稿所在工作区的 Git 分支。
func (app *ChatApp) SwitchBranch(branch string) {
	_, path := app.draftProjectContext()
	app.mu.Lock()
	if app.BranchTargetPath != "" {
		path = app.BranchTargetPath
	}
	app.mu.Unlock()

	if err := switchWorkspaceBranch(path, branch); err != nil {
		app.mu.Lock()
		app.BranchMenuOpen = false
		app.StatusMessage = "切换分支失败: " + err.Error()
		app.mu.Unlock()
		return
	}
	app.mu.Lock()
	app.BranchMenuOpen = false
	app.StatusMessage = "已切换到分支 " + branch
	app.mu.Unlock()
	app.RefreshBranches()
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
	tk := theme.TokensOf(c)

	appModal(c, &app.CreateProjectModalOpen, 480, func() {
		// 标题行
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			display.Text(c, "创建项目", display.TextProps{FontSize: FontTitle, Strong: true})
			ui.Spacer(c)
			if action.ActionIcon(c, lucide.X(), action.ActionIconProps{Size: theme.Small, Title: "关闭"}).Clicked() {
				app.CreateProjectModalOpen = false
			}
		})

		// 项目名称
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			display.Text(c, "项目名称", display.TextProps{FontSize: FontBody, Strong: true})
			ui.TextInput(c, &app.NewProjectName).FillWidth().Height(36).
				Padding(0, 10).Radius(tk.BorderRadius).Background(tk.FillTertiary).
				Border(1, tk.Border).Placeholder("新项目")
			display.Text(c, "留空则使用源文件夹的最后一级目录名", display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption,
			})
		})

		// 设备（本机单选，占位对齐原版）
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			display.Text(c, "设备", display.TextProps{FontSize: FontBody, Strong: true})
			ui.Row(c).FillWidth().Height(36).Padding(0, 10).Radius(tk.BorderRadius).
				Background(tk.FillTertiary).Border(1, tk.Border).AlignItems(ui.Center).Gap(8).Children(func() {
				display.Icon(c, lucide.Monitor(), display.IconProps{Size: display.IconSmall})
				display.Text(c, "此电脑", display.TextProps{FontSize: FontBody})
				ui.Spacer(c)
				display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: display.IconSmall})
			})
		})

		// 源文件夹
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			display.Text(c, "源文件夹", display.TextProps{FontSize: FontBody, Strong: true})

			if strings.TrimSpace(app.NewProjectPath) == "" {
				// 未选择：虚线风格的空态选择框（点击调起文件夹选择器）
				box := ui.ButtonBase(c).FillWidth().Padding(20).Radius(10).
					Background(tk.FillQuaternary).Border(1, tk.BorderSecondary).
					Cursor(ui.CursorPointer).Label("选择文件夹")
				box.Children(func() {
					ui.Column(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Box(c).Size(36, 36).Radius(10).Background(tk.FillTertiary).
							AlignItems(ui.Center).Justify(ui.Center).Children(func() {
							display.Icon(c, lucide.FolderPlus(), display.IconProps{Size: display.IconMiddle})
						})
						display.Text(c, "选择文件夹", display.TextProps{FontSize: FontBody, Strong: true})
						display.Text(c, "CoFellow 可读取和编辑这些文件夹", display.TextProps{
							Type: display.TextSecondary, FontSize: FontSmall,
						})
					})
				})
				if box.Clicked() {
					app.PickProjectFolder()
				}
				ui.Row(c).FillWidth().Children(func() {
					if action.Button(c, "手动填写路径", action.ButtonProps{Variant: action.Text, Size: theme.Small}).Clicked() {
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
							display.Text(c, "主要", display.TextProps{Type: display.TextSecondary, FontSize: FontCaption})
						})
						if action.ActionIcon(c, lucide.X(), action.ActionIconProps{Size: theme.Small, Title: "移除"}).Clicked() {
							app.NewProjectPath = ""
						}
					})
					ui.Row(c).FillWidth().Height(36).Padding(0, 10).AlignItems(ui.Center).Gap(8).
						BorderWidth(1, 0, 0, 0).BorderColor(tk.BorderSecondary).Cursor(ui.CursorPointer).Children(func() {
						display.Icon(c, lucide.FolderPlus(), display.IconProps{Size: display.IconSmall})
						display.Text(c, "更换文件夹", display.TextProps{FontSize: FontBody, Type: display.TextSecondary})
					})
				})
			}

			display.Text(c, "不选择文件夹时，会自动在 ~/.cofellow/workspace 下创建内部工作区", display.TextProps{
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
			if action.Button(c, "取消", action.ButtonProps{Variant: action.Default}).Clicked() {
				app.CreateProjectModalOpen = false
			}
			if action.Button(c, "创建项目", action.ButtonProps{Variant: action.Primary}).Clicked() {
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
			display.Text(c, "信任此文件夹吗？", display.TextProps{FontSize: FontTitle, Strong: true})
			ui.Spacer(c)
			if action.ActionIcon(c, lucide.X(), action.ActionIconProps{Size: theme.Small, Title: "关闭"}).Clicked() {
				app.CancelTrustFolder()
			}
		})

		display.Text(c, "此电脑", display.TextProps{Type: display.TextSecondary, FontSize: FontBody})
		display.Text(c, app.TrustFolderPath, display.TextProps{FontSize: FontBody, Code: true})
		display.Text(c, "CoFellow 可在当前权限设置允许的范围内读取、编辑这些文件夹中的文件，并运行命令。请仅在你信任列出的所有文件夹时继续。", display.TextProps{
			Type: display.TextSecondary, FontSize: FontBody,
		})
		if strings.TrimSpace(app.TrustFolderName) != "" {
			display.Text(c, "将创建项目："+app.TrustFolderName, display.TextProps{FontSize: FontSmall})
		}

		ui.Row(c).FillWidth().Justify(ui.End).Gap(10).Children(func() {
			if action.Button(c, "取消", action.ButtonProps{Variant: action.Default}).Clicked() {
				app.CancelTrustFolder()
			}
			if action.Button(c, "信任文件夹并创建", action.ButtonProps{Variant: action.Primary}).Clicked() {
				app.ConfirmTrustFolder()
			}
		})
	})
}
