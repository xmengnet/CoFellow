package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// composerMenuIcon 是分组面板行首的图标类型。
type composerMenuIcon int

const (
	composerIconCommand composerMenuIcon = iota
	composerIconSkill
	composerIconFile
	composerIconFolder
	composerIconSession
)

// composerMenuItem 是分组面板的一行。ID 只用于测试定位与可访问标签，
// Label/Description 是展示文案；选中后的插入/执行由 apply*Candidate 负责。
type composerMenuItem struct {
	ID          string
	Label       string
	Description string
	Tag         string
	Icon        composerMenuIcon
	// LabelGrow 让路径/标题占据剩余宽度，描述固定在右侧；命令类则相反。
	LabelGrow bool
}

type composerMenuSection struct {
	Title string
	Items []composerMenuItem
}

// composerMenuSections 按触发符构造分组。视觉顺序固定：
// / 命令 → 技能；$ 技能；@ 文件与文件夹；# 对话。
func (app *ChatApp) composerMenuSections(kind string) []composerMenuSection {
	switch kind {
	case "slash":
		return app.slashMenuSections()
	case "skill":
		return app.skillMenuSections()
	case "mention":
		return app.mentionMenuSections()
	case "session":
		return app.sessionMenuSections()
	}
	return nil
}

func (app *ChatApp) slashMenuSections() []composerMenuSection {
	candidates := app.slashCandidates()
	commands := make([]composerMenuItem, 0, len(candidates))
	skills := make([]composerMenuItem, 0, 8)
	for _, candidate := range candidates {
		if candidate.IsSkill {
			skills = append(skills, composerMenuItem{
				ID:          "slash:" + candidate.Name,
				Label:       "/" + candidate.Name,
				Description: candidate.Description,
				Tag:         "技能",
				Icon:        composerIconSkill,
			})
			continue
		}
		tag := ""
		switch {
		case candidate.AppCommand:
			tag = "本地"
		case candidate.IsPluginCommand:
			tag = "插件"
		}
		commands = append(commands, composerMenuItem{
			ID:          "slash:" + candidate.Name,
			Label:       "/" + candidate.Name,
			Description: candidate.Description,
			Tag:         tag,
			Icon:        composerIconCommand,
		})
	}
	return []composerMenuSection{
		{Title: "命令", Items: commands},
		{Title: "技能", Items: skills},
	}
}

func (app *ChatApp) skillMenuSections() []composerMenuSection {
	candidates := app.skillCandidates()
	items := make([]composerMenuItem, 0, len(candidates))
	for _, candidate := range candidates {
		items = append(items, composerMenuItem{
			ID:          "skill:" + candidate.Name,
			Label:       "$" + candidate.Name,
			Description: candidate.Description,
			Icon:        composerIconSkill,
		})
	}
	return []composerMenuSection{{Title: "技能", Items: items}}
}

func (app *ChatApp) mentionMenuSections() []composerMenuSection {
	candidates := app.mentionCandidates()
	items := make([]composerMenuItem, 0, len(candidates))
	for _, candidate := range candidates {
		label := candidate.Path
		tag := ""
		icon := composerIconFile
		if candidate.IsDir {
			label += "/"
			tag = "文件夹"
			icon = composerIconFolder
		}
		items = append(items, composerMenuItem{
			ID:        "mention:" + candidate.Path,
			Label:     label,
			Tag:       tag,
			Icon:      icon,
			LabelGrow: true,
		})
	}
	return []composerMenuSection{{Title: "文件与文件夹", Items: items}}
}

func (app *ChatApp) sessionMenuSections() []composerMenuSection {
	candidates := app.sessionCandidates()
	items := make([]composerMenuItem, 0, len(candidates))
	for _, candidate := range candidates {
		items = append(items, composerMenuItem{
			ID:          "session:" + candidate.ID,
			Label:       "#" + candidate.Title,
			Description: candidate.Description,
			Icon:        composerIconSession,
			LabelGrow:   true,
		})
	}
	return []composerMenuSection{{Title: "对话", Items: items}}
}

func composerMenuTexts(kind string) (emptyText, footer string) {
	switch kind {
	case "slash":
		return "没有匹配的命令或技能", "输入内容以搜索命令、技能、插件命令"
	case "skill":
		return "没有匹配的技能", "输入内容以搜索技能"
	case "mention":
		return "没有匹配的文件", "输入内容以搜索文件与文件夹"
	case "session":
		return "没有匹配的对话", "输入内容以搜索对话"
	}
	return "没有匹配项", ""
}

// renderComposerMenus 在输入卡上方渲染当前触发面板。
//
// 面板挂在卡片上（PopoverBase → overlay 层），不占卡片布局：展开、关闭都不改变
// 输入框的位置与高度。按下外部或 Esc 由浮层负责关闭，这里补记「这次输入已忽略」，
// 否则下一帧 refreshComposerMenus 看到输入仍是同一个 token 会立刻重开。
func (app *ChatApp) renderComposerMenus(c *ui.Context, anchor ui.Element, width float32, tk *theme.Tokens) {
	kind := app.activeComposerMenuKind()
	if kind == "" {
		return
	}
	open, index, _ := app.composerMenuState(kind)
	if open == nil || index == nil {
		return
	}
	sections := app.composerMenuSections(kind)
	emptyText, footer := composerMenuTexts(kind)
	selected := *index
	reveal := app.composerMenuReveal
	app.composerMenuReveal = false

	ui.PopoverBase(c, anchor, open, func(panel ui.Element) {
		composerMenuPanel(panel, anchor, width, tk)
		panel.Children(func() {
			app.renderComposerMenuBody(c, tk, kind, sections, selected, reveal, emptyText, footer)
		})
	})
	if !*open {
		app.dismissComposerMenus()
	}
}

func (app *ChatApp) renderComposerMenuBody(c *ui.Context, tk *theme.Tokens, kind string, sections []composerMenuSection, selected int, reveal bool, emptyText, footer string) {
	total := 0
	for _, section := range sections {
		total += len(section.Items)
	}
	if total == 0 {
		ui.Row(c).FillWidth().Padding(6, 8).Children(func() {
			display.Text(c, emptyText, display.TextProps{
				Type: display.TextSecondary, FontSize: FontSmall,
			})
		})
		return
	}

	ui.Scroll(c).Vertical().MaxHeight(slashMenuMaxHeight).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Gap(1).Children(func() {
			itemIndex := 0
			for _, section := range sections {
				if len(section.Items) == 0 {
					continue
				}
				ui.Row(c).FillWidth().Height(26).Padding(0, 8).AlignItems(ui.Center).Children(func() {
					display.Text(c, section.Title, display.TextProps{
						Type: display.TextSecondary, FontSize: FontSmall, Strong: true,
					})
				})
				for _, item := range section.Items {
					idx := itemIndex
					app.renderComposerMenuRow(c, tk, kind, item, idx, idx == selected, reveal)
					itemIndex++
				}
			}
		})
	})

	ui.Row(c).FillWidth().Padding(6, 8).AlignItems(ui.Center).Gap(4).Children(func() {
		display.Icon(c, lucide.Info(), display.IconProps{Size: 12}).TextColor(tk.TextTertiary)
		display.Text(c, footer, display.TextProps{
			Type: display.TextSecondary, FontSize: FontCaption,
		})
	})
}

func (app *ChatApp) renderComposerMenuRow(c *ui.Context, tk *theme.Tokens, kind string, item composerMenuItem, idx int, selected, reveal bool) {
	row := ui.ButtonBase(c).FillWidth().Height(30).Padding(0, 8).Radius(tk.BorderRadius).
		AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(item.ID)
	if selected {
		row.Background(tk.FillTertiary)
	} else if row.Hovered() {
		row.Background(tk.FillQuaternary)
	}
	row.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			display.Icon(c, composerMenuIconSVG(item.Icon), display.IconProps{Size: display.IconSmall}).
				TextColor(composerMenuIconColor(item.Icon, tk)).Shrink(0)
			label := display.Text(c, item.Label, display.TextProps{
				FontSize: FontSmall, Strong: true, Rows: 1,
			})
			if item.LabelGrow {
				label.Grow(1).Basis(0).MinWidth(0)
			} else {
				label.Shrink(0)
			}
			if item.Description != "" {
				desc := display.Text(c, item.Description, display.TextProps{
					Type: display.TextSecondary, FontSize: FontSmall, Rows: 1,
				})
				if item.LabelGrow {
					desc.Shrink(0)
				} else {
					desc.Grow(1).Basis(0).MinWidth(0)
				}
			} else {
				ui.Spacer(c)
			}
			if item.Tag != "" {
				display.Tag(c, item.Tag, display.TagProps{
					Size: theme.Small, Color: composerMenuTagColor(item.Tag),
				}).Shrink(0)
			}
		})
	})
	// 键盘把选中项移出可视区时，下一次渲染把它带回视口一次；
	// 用户手动滚动不会被每帧强制拉回。
	if selected && reveal {
		row.ScrollIntoView()
	}
	if row.Clicked() {
		app.selectComposerMenuIndex(kind, idx)
	}
}

func composerMenuIconSVG(icon composerMenuIcon) *ui.SVG {
	switch icon {
	case composerIconSkill:
		return lucide.WandSparkles()
	case composerIconFile:
		return lucide.File()
	case composerIconFolder:
		return lucide.Folder()
	case composerIconSession:
		return lucide.MessageSquare()
	default:
		return lucide.SquareSlash()
	}
}

func composerMenuIconColor(icon composerMenuIcon, tk *theme.Tokens) ui.Color {
	switch icon {
	case composerIconSkill:
		return tk.Purple
	case composerIconFile, composerIconFolder:
		return tk.Blue
	case composerIconSession:
		return tk.Cyan
	default:
		return tk.TextSecondary
	}
}

func composerMenuTagColor(tag string) display.TagColor {
	switch tag {
	case "插件", "本地":
		return display.TagBlue
	default:
		return display.TagGray
	}
}
