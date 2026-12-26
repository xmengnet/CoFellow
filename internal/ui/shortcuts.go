package ui

import (
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/locales"
)

var (
	shortcutsInitOnce sync.Once
)

// effectiveShortcuts 返回当前生效的快捷键映射（ID -> 按键串）。
func (app *ChatApp) effectiveShortcuts() map[string]string {
	app.mu.Lock()
	defer app.mu.Unlock()

	// 如果设置页正在编辑，优先使用草稿值
	if app.SettingsOpen && app.SettingsDraft.Shortcuts != nil {
		return app.SettingsDraft.Shortcuts
	}

	if app.Shortcuts == nil {
		cfg, err := config.LoadConfig()
		if err != nil {
			app.Shortcuts = config.DefaultShortcuts()
		} else {
			app.Shortcuts = config.NormalizeShortcuts(cfg.Shortcuts)
		}
	}
	return app.Shortcuts
}

// matchShortcut 检查当前按键是否命中了指定命令的快捷键
func (app *ChatApp) matchShortcut(c *ui.Context, commandID string) bool {
	shortcuts := app.effectiveShortcuts()
	keys, ok := shortcuts[commandID]
	if !ok || keys == "" {
		return false
	}

	mods, key, valid := display.HotkeyBinding(keys, display.HotkeyAuto)
	if !valid {
		return false
	}

	return c.Shortcut(mods, key)
}

// ToggleSidebar 展开或折叠左侧边栏
func (app *ChatApp) ToggleSidebar() {
	app.mu.Lock()
	defer app.mu.Unlock()
	app.SidebarOpen = !app.SidebarOpen
}

// SaveShortcuts 持久化快捷键配置到磁盘并即时生效
func (app *ChatApp) SaveShortcuts(shortcuts map[string]string) {
	app.mu.Lock()
	defer app.mu.Unlock()

	normalized := config.NormalizeShortcuts(shortcuts)

	cfg, err := config.LoadConfig()
	if err != nil {
		cfg = config.DefaultConfig()
	}
	cfg.Shortcuts = normalized

	if err := config.SaveConfig(cfg); err != nil {
		app.toast(feedback.ToastError, locales.ShortcutsSaveFailed(), err.Error())
		return
	}

	app.Shortcuts = normalized
	if app.SettingsDraft.Shortcuts != nil {
		app.SettingsDraft.Shortcuts = normalized
	}

	app.toast(feedback.ToastSuccess, locales.ShortcutsUpdated(), locales.ShortcutsSavedAndApplied())
}

// ResetAllShortcuts 恢复全部快捷键为默认值
func (app *ChatApp) ResetAllShortcuts() {
	app.SaveShortcuts(config.DefaultShortcuts())
}

// otherShortcutBindings 返回除指定命令外所有其他已占用的快捷键，用于冲突检测
func (app *ChatApp) otherShortcutBindings(commandID string) []string {
	shortcuts := app.effectiveShortcuts()
	out := make([]string, 0, len(shortcuts))
	for id, binding := range shortcuts {
		if id != commandID && binding != "" {
			out = append(out, binding)
		}
	}
	return out
}

// handleGlobalShortcuts 处理全窗口级别的全局快捷键分发
func (app *ChatApp) handleGlobalShortcuts(c *ui.Context) {
	// 1. 设置页打开时：优先处理关闭（Esc），不响应其他全局窗口快捷键
	if app.SettingsOpen {
		if app.matchShortcut(c, config.ShortcutCloseOverlay) {
			app.CloseSettings()
		}
		return
	}

	// 2. 其它独占模态框打开时：优先响应 Esc 关闭
	if app.hasBlockingModal() {
		if app.matchShortcut(c, config.ShortcutCloseOverlay) {
			// 预览弹窗的关闭要连带释放位图、复位缩放，走统一的清理路径；
			// 它需要先解锁再调用，所以先记录再在锁外处理。
			app.mu.Lock()
			previewOpen := app.PreviewImage != nil
			if !previewOpen {
				if app.CreateProjectModalOpen {
					app.CreateProjectModalOpen = false
				} else if app.EditProjectModalOpen {
					// 编辑弹窗有草稿字段，关闭要走同一条清理路径，避免残留上次的输入。
					app.resetEditProjectLocked()
				} else if app.TrustFolderModalOpen {
					app.TrustFolderModalOpen = false
				} else if app.RenameModalOpen {
					app.RenameModalOpen = false
				} else if app.ArchiveConfirmID != "" {
					app.ArchiveConfirmID = ""
				} else if app.DeleteConfirmID != "" {
					app.DeleteConfirmID = ""
				} else if app.YoloConfirmOpen {
					app.YoloConfirmOpen = false
				}
			}
			app.mu.Unlock()
			if previewOpen {
				app.closeImagePreview()
			}
		}
		return
	}

	// 2.5 会话组织操作撤销/重做（输入框聚焦时不拦截）
	if app.handleSessionOrgUndoShortcut(c) {
		return
	}

	// 3. 打开设置
	if app.matchShortcut(c, config.ShortcutToggleSettings) {
		app.OpenSettings(SettingsSectionGeneral)
		return
	}

	// 4. 新建任务
	if app.matchShortcut(c, config.ShortcutNewTask) {
		app.NewTask()
		return
	}

	// 5. 切换侧边栏
	if app.matchShortcut(c, config.ShortcutToggleSidebar) {
		app.ToggleSidebar()
		return
	}

	// 6. 切换底部终端
	if app.matchShortcut(c, config.ShortcutToggleTerminal) {
		app.ToggleTerminalDrawer()
		return
	}

	// 7. 切换右侧辅助面板
	if app.matchShortcut(c, config.ShortcutToggleSidePane) {
		app.ToggleSidePane()
		return
	}

	// 8. 搜索任务（替代原硬编码的 Ctrl/Cmd+K 判断）
	if app.matchShortcut(c, config.ShortcutSearchTask) {
		app.sidebarSearch()
		return
	}
}
