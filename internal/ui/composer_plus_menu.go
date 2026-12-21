package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/locales"
)

// renderPlusMenu 渲染「+」附件菜单（选择文件 / 粘贴图片 / 清空附件）。
func (app *ChatApp) renderPlusMenu(c *ui.Context, trigger ui.Element, tk *theme.Tokens) {
	composerPopover(c, trigger, &app.PlusMenuOpen, func() {
		panel := ui.Column(c).Width(240).Gap(2)
		panel.Children(func() {
			app.renderPlusMenuKnowledgeRow(c, tk)
			row := ui.ButtonBase(c)
			if menuRow(c, row, tk, locales.ComposerPlusChooseFiles(), lucide.Paperclip(), "", false) {
				app.PlusMenuOpen = false
				if app.OnPickFiles != nil {
					paths, err := app.OnPickFiles()
					if err == nil && len(paths) > 0 {
						app.addAttachmentPaths(paths)
					}
				} else {
					app.mu.Lock()
					app.StatusMessage = locales.ComposerPlusFilePickerUnsupported()
					app.mu.Unlock()
				}
			}

			row = ui.ButtonBase(c)
			if menuRow(c, row, tk, locales.ComposerPlusPasteImage(), lucide.Image(), "", false) {
				app.PlusMenuOpen = false
				if app.OnPasteImage != nil {
					if data, err := app.OnPasteImage(); err == nil && len(data) > 0 {
						app.addPastedImage(data)
					}
				}
			}

			app.mu.Lock()
			hasAttachments := len(app.PendingAttachments) > 0
			app.mu.Unlock()
			if hasAttachments {
				menuDivider(c, tk)
				row = ui.ButtonBase(c)
				if menuRow(c, row, tk, locales.ComposerPlusClearAttachments(), lucide.Trash2(), "", true) {
					app.PlusMenuOpen = false
					app.clearPendingAttachments()
				}
			}
		})
	})
}

// renderPlusMenuKnowledgeRow 在「+」菜单里插入可展开的「知识库」分组。
//
// 不用 mygo 的 SubmenuItem：子菜单需要宿主 MenuParts，而「+」本身是一个
// Popover；在里面再套一个 ContextMenuBase 并共用同一个 open 指针，会让
// 悬停/点击互相把对方关掉（实测点不开）。这里改成菜单内联展开，
// 交互更稳，也更容易在无头测试里点击验证。
func (app *ChatApp) renderPlusMenuKnowledgeRow(c *ui.Context, tk *theme.Tokens) {
	if app.Knowledge == nil {
		return
	}
	expanded := app.KnowledgePage.KnowledgeMenuOpen
	// 展开指示用 menuRow 的 trailing 槽位（弱化色小箭头），
	// 不再把「▸」拼进文案：拼进去会和正文同色同字号，看起来像标题的一部分。
	trailing := "›"
	if expanded {
		trailing = "⌄"
	}
	row := ui.ButtonBase(c).Label(locales.ComposerPlusToggleKnowledge())
	if menuRow(c, row, tk, locales.ComposerPlusKnowledge(), lucide.BookOpen(), trailing, false) {
		app.KnowledgePage.KnowledgeMenuOpen = !expanded
		// 展开时刷新一次快照：菜单内容读的是页面快照，不刷新会看到
		// 打开应用前的旧列表（新建的库不出现）。
		if !expanded {
			app.ReloadKnowledgeBases()
		}
	}
	if !expanded {
		return
	}
	// 展开后把库列表缩进画在菜单里，勾选即启用/停用。
	ui.Column(c).FillWidth().Padding(0, 6, 4, 12).Gap(1).Children(func() {
		app.renderKnowledgeEnableMenu(c, tk)
	})
	menuDivider(c, tk)
}

// renderKnowledgeEnableMenu 渲染「知识库」子菜单内容：勾选即启用/停用。
//
// 这个勾选不是全局设置：它只影响当前会话（草稿态随首条提交写入），
// 作用域会传给 kb_search / kb_read / kb_list。
func (app *ChatApp) renderKnowledgeEnableMenu(c *ui.Context, tk *theme.Tokens) {
	// 用页面快照而不是每帧查库：菜单展开期间每帧一次 ListBases 会持续
	// 占用 SQLite 连接，而库列表只在创建/删除/导入后变化。
	bases := app.KnowledgePage.Bases
	if len(bases) == 0 {
		display.Text(c, locales.ComposerPlusNoKnowledge(), display.TextProps{
			Type: display.TextSecondary, FontSize: FontSmall,
		})
		return
	}

	enabled := make(map[string]struct{}, len(app.KnowledgePage.EnabledBaseIDs))
	for _, id := range app.KnowledgePage.EnabledBaseIDs {
		enabled[id] = struct{}{}
	}

	ui.Column(c).FillWidth().Gap(1).Children(func() {
		for _, base := range bases {
			base := base
			_, on := enabled[base.ID]
			// 每行都用同一个前置图标（保证文字起点对齐），勾选态放在右侧：
			// 往文案里拼「✓ 」会让已选项与未选项错位，看起来像两列。
			trailing := ""
			if on {
				trailing = "✓"
			}
			if menuRow(c, ui.ButtonBase(c).Label(locales.ComposerPlusEnableKnowledge(base.Name)), tk, base.Name, lucide.BookOpen(), trailing, false) {
				app.ToggleKnowledgeBaseEnabled(base.ID)
			}
		}
	})
}

// renderKnowledgeEnabledRow 输入框上方的常驻「已启用知识库」胶囊行。
//
// 与 Cherry Studio 一致：一旦在「+ → 知识库」里勾选，就常驻显示，提示模型
// 本轮可以检索哪些资料；点胶囊上的 × 直接停用，不用再进菜单。
func (app *ChatApp) renderKnowledgeEnabledRow(c *ui.Context, tk *theme.Tokens) {
	app.mu.Lock()
	ids := append([]string(nil), app.KnowledgePage.EnabledBaseIDs...)
	names := append([]string(nil), app.KnowledgePage.EnabledNames...)
	app.mu.Unlock()
	if len(ids) == 0 {
		return
	}

	ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
		for i, id := range ids {
			baseID := id
			name := baseID
			if i < len(names) && names[i] != "" {
				name = names[i]
			}
			// 整块可点：点了打开该知识库的详情页（用户想「看看里面有什么」是
			// 最自然的动作）。× 单独处理停用，两者命中区不重叠。
			chip := ui.ButtonBase(c).Height(knowledgeChipHeight).Padding(0, knowledgeChipPaddingX).Radius(knowledgeChipHeight/2).
				Background(tk.FillSecondary).Border(1, tk.BorderSecondary).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(locales.ComposerPlusOpenKnowledge(name))
			chip.Children(func() {
				display.Icon(c, lucide.BookOpen(), display.IconProps{Size: 12}).TextColor(tk.Primary)
				display.Text(c, name, display.TextProps{FontSize: FontCaption, Rows: 1})
				remove := ui.ButtonBase(c).Size(16, 16).Radius(8).AlignItems(ui.Center).
					Justify(ui.Center).Cursor(ui.CursorPointer).Label(locales.ComposerPlusDisableKnowledge(name))
				remove.Children(func() {
					display.Icon(c, lucide.X(), display.IconProps{Size: 10}).TextColor(tk.TextTertiary)
				})
				if remove.Clicked() {
					app.ToggleKnowledgeBaseEnabled(baseID)
				}
			})
			if chip.Clicked() {
				app.OpenKnowledgeBase(baseID)
			}
		}
	})
}
