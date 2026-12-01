package ui

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// 本文件负责「任务 → 分组」这一条业务动作：
//   - MoveSessionToGroup 是唯一写入口（分组事实 = Session.GroupID）；
//   - GroupOptions 暴露当前可选分组（渲染投影，见 sidebar_group 的注释）；
//   - renderCreateGroupModal 让「新建分组」在没有独立分组表的前提下也能创建并落位。
//
// 规范：docs/ui/sidebar-task-groups-spec.md。

// GroupOptions 返回「移动到分组」子菜单里可选的已有分组。
// 清单由 sidebarRenderTaskViews 每帧从会话元数据重建（SidebarGroupOptions），
// 这里只读，不持有第二份分组事实。
func (app *ChatApp) GroupOptions() []string {
	return app.sidebarGroupNames
}

// MoveSessionToGroup 把任务移动到指定分组（空字符串表示移出分组）。
//
// 修复背景：旧实现只改 GroupID 与 StatusMessage，而 StatusMessage 当前没有
// 任何渲染出口，用户点完菜单看不到任何结果，误以为入口失效。
// 现在统一用 Toast 反馈，失败时保留任务原归属并返回 false。
// 项目归属保持不变：分组是项目内部的组织维度，不改变任务属于哪个工作区。
func (app *ChatApp) MoveSessionToGroup(id, group string) bool {
	group = strings.TrimSpace(group)
	if app.SessionStore == nil {
		app.toast(feedback.ToastError, "移动到分组失败", "会话存储不可用")
		return false
	}

	sess, err := app.SessionStore.LoadSession(id)
	if err != nil {
		app.toast(feedback.ToastError, "移动到分组失败", err.Error())
		return false
	}
	if strings.TrimSpace(sess.GroupID) == group {
		// 已经在该分组（子菜单里该行是禁用的，这里兜住直接调用）：不产生重复写入。
		return true
	}
	if err := app.SessionStore.UpdateSessionProjectAndGroup(id, sess.ProjectID, group); err != nil {
		app.toast(feedback.ToastError, "移动到分组失败", err.Error())
		return false
	}
	app.invalidateSessionMetaCache()
	if app.CurrentSession != nil && app.CurrentSession.ID == id {
		app.CurrentSession.GroupID = group
	}

	if group == "" {
		app.toast(feedback.ToastSuccess, "已移出分组", "")
	} else {
		app.toast(feedback.ToastSuccess, "已移动到分组", group)
	}
	return true
}

// MoveSessionToProject 把任务移动到指定项目（空字符串表示移出项目，成为独立任务）。
func (app *ChatApp) MoveSessionToProject(id, projectID string) bool {
	projectID = strings.TrimSpace(projectID)
	if app.SessionStore == nil {
		app.toast(feedback.ToastError, "移动到项目失败", "会话存储不可用")
		return false
	}

	sess, err := app.SessionStore.LoadSession(id)
	if err != nil {
		app.toast(feedback.ToastError, "移动到项目失败", err.Error())
		return false
	}
	if strings.TrimSpace(sess.ProjectID) == projectID {
		return true
	}

	targetName := "独立任务"
	if projectID != "" {
		p := app.GetProject(projectID)
		if p == nil {
			app.toast(feedback.ToastError, "移动到项目失败", "目标项目不存在")
			return false
		}
		targetName = p.Name
	}

	if err := app.SessionStore.UpdateSessionProjectAndGroup(id, projectID, sess.GroupID); err != nil {
		app.toast(feedback.ToastError, "移动到项目失败", err.Error())
		return false
	}
	app.invalidateSessionMetaCache()

	if app.CurrentSession != nil && app.CurrentSession.ID == id {
		app.CurrentSession.ProjectID = projectID
		// 若当前活跃会话移动到有配置偏好的项目，继承其执行偏好
		if projectID != "" {
			app.mu.Lock()
			callbacks := app.applySessionExecutionLocked(app.CurrentSession)
			app.mu.Unlock()
			for _, cb := range callbacks {
				if cb != nil {
					cb()
				}
			}
		}
	}

	if projectID == "" {
		app.toast(feedback.ToastSuccess, "已移出项目", "任务已转为独立任务")
	} else {
		app.toast(feedback.ToastSuccess, "已移动到项目", targetName)
	}
	return true
}

// renderCreateGroupModal 渲染「新建分组」弹窗。
// 分组没有独立实体，创建动作等价于「把当前任务移动到该组名」：
// 名称留空时落到默认组名「新分组」，与用户点「创建」的直觉一致。
func (app *ChatApp) renderCreateGroupModal(c *ui.Context) {
	if !app.CreateGroupModalOpen {
		return
	}
	tk := theme.TokensOf(c)
	appModal(c, &app.CreateGroupModalOpen, 380, func() {
		display.Text(c, "新建分组", display.TextProps{FontSize: FontTitle, Strong: true})
		display.Text(c, "分组是项目内部的组织标签；创建后当前任务会移入该分组。", display.TextProps{
			Type:     display.TextSecondary,
			FontSize: FontSmall,
		})

		in := ui.TextInput(c, &app.NewGroupName).FillWidth().Height(36).
			Padding(0, 10).Radius(tk.BorderRadiusSM).Background(tk.FillTertiary).
			Border(1, tk.Border).Placeholder("分组名称").AutoFocus()

		submit := func() {
			name := strings.TrimSpace(app.NewGroupName)
			if name == "" {
				name = "新分组"
			}
			if app.MoveSessionToGroup(app.GroupTargetSessionID, name) {
				app.CreateGroupModalOpen = false
				app.NewGroupName = ""
				app.GroupTargetSessionID = ""
			}
		}
		if in.Submitted() {
			submit()
		}

		ui.Row(c).FillWidth().Justify(ui.End).Gap(10).Children(func() {
			if action.Button(c, "取消", action.ButtonProps{Variant: action.Default}).Clicked() {
				app.CreateGroupModalOpen = false
				app.NewGroupName = ""
				app.GroupTargetSessionID = ""
			}
			if action.Button(c, "创建", action.ButtonProps{Variant: action.Primary}).Clicked() {
				submit()
			}
		})
	})
}
