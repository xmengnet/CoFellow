package ui

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

const maxCollapsedTurnFiles = 3

// renderTurnFileSummary 渲染每轮末尾的文件变更摘要（对齐原版 MessageChangeSummaryPanel）。
//
// 位置：最终正文之后、轮尾操作栏之前。摘要只代表本轮；不读取 app.Artifacts，
// 否则会把其它轮次（尤其是历史文件）混进当前轮。
func (app *ChatApp) renderTurnFileSummary(c *ui.Context, m *ChatMessageItem) {
	if m == nil || len(m.FileChanges) == 0 || !m.Done {
		return
	}
	tk := theme.TokensOf(c)

	added, removed := turnFileTotals(m.FileChanges)
	label := fmt.Sprintf("已编辑 %d 个文件", len(m.FileChanges))
	hasOverflow := len(m.FileChanges) > maxCollapsedTurnFiles
	visibleCount := len(m.FileChanges)
	if hasOverflow && !m.FileChangesOpen {
		visibleCount = maxCollapsedTurnFiles
	}

	card := ui.Column(c).FillWidth().Clip().Radius(tk.BorderRadiusLG).
		Background(tk.BgElevated).Border(1, tk.FillBorder())
	card.Children(func() {
		ui.Row(c).FillWidth().Padding(10, 14).AlignItems(ui.Center).Gap(12).Children(func() {
			ui.Row(c).Size(36, 36).Shrink(0).Radius(tk.BorderRadius).
				Background(tk.FillTertiary).Border(1, tk.FillBorder()).
				AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				display.Icon(c, lucide.Diff(), display.IconProps{Size: 16}).
					TextColor(tk.TextSecondary)
			})

			ui.Column(c).Gap(2).Children(func() {
				display.Text(c, label, display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
				renderTurnDiffStats(c, tk, added, removed)
			})

			ui.Spacer(c)

			viewBtn := action.Button(c, "查看变更", action.ButtonProps{
				Variant: action.Default,
				Size:    theme.Small,
			}).Height(28).PaddingX(12).Radius(tk.BorderRadius)
			if viewBtn.Clicked() {
				app.OpenTurnChangesTab(m.FileChanges)
			}
		})

		ui.Box(c).FillWidth().Height(1).Background(tk.FillSecondary)

		ui.Column(c).FillWidth().Children(func() {
			for _, change := range m.FileChanges[:visibleCount] {
				app.renderTurnFileChangeRow(c, tk, change)
			}
		})

		if hasOverflow {
			ui.Box(c).FillWidth().Height(1).Background(tk.FillSecondary)
			toggleLabel := fmt.Sprintf("再显示 %d 个文件", len(m.FileChanges)-maxCollapsedTurnFiles)
			icon := lucide.ChevronDown()
			if m.FileChangesOpen {
				toggleLabel = "收起文件"
				icon = lucide.ChevronUp()
			}
			toggle := ui.ButtonBase(c).FillWidth().Height(36).Padding(0, 14).
				Cursor(ui.CursorPointer).Label(toggleLabel)
			textColor := tk.TextSecondary
			if toggle.Hovered() {
				toggle.Background(tk.FillQuaternary)
				textColor = tk.Text
			}
			toggle.Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					display.Text(c, toggleLabel, display.TextProps{FontSize: FontSmall, Rows: 1}).
						TextColor(textColor)
					display.Icon(c, icon, display.IconProps{Size: display.IconInherit}).
						FontSize(FontSmall).TextColor(textColor)
				})
			})
			if toggle.Clicked() {
				m.FileChangesOpen = !m.FileChangesOpen
			}
		}
	})
}

func renderTurnDiffStats(c *ui.Context, tk *theme.Tokens, added, removed int) {
	if added <= 0 && removed <= 0 {
		return
	}
	ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(6).Children(func() {
		if added > 0 {
			display.Text(c, fmt.Sprintf("+%d", added), display.TextProps{FontSize: FontSmall, Strong: true}).
				TextColor(tk.Success).FontFeatures("tnum")
		}
		if removed > 0 {
			display.Text(c, fmt.Sprintf("-%d", removed), display.TextProps{FontSize: FontSmall, Strong: true}).
				TextColor(tk.Error).FontFeatures("tnum")
		}
	})
}

func turnFileTotals(changes []*TurnFileChange) (int, int) {
	added, removed := 0, 0
	for _, change := range changes {
		if change == nil {
			continue
		}
		added += change.Added
		removed += change.Removed
	}
	return added, removed
}

func (app *ChatApp) renderTurnFileChangeRow(c *ui.Context, tk *theme.Tokens, change *TurnFileChange) {
	if change == nil {
		return
	}
	fileName := change.FileName
	if fileName == "" {
		fileName = filepath.Base(change.Path)
	}
	dir := filepath.Dir(change.Path)
	if dir == "." {
		dir = ""
	} else if !strings.HasSuffix(dir, "/") {
		dir += "/"
	}

	row := ui.ButtonBase(c).FillWidth().Height(36).Padding(0, 14).
		Cursor(ui.CursorPointer).Label("打开文件变更 " + change.Path)
	if row.Hovered() {
		row.Background(tk.FillQuaternary)
	}
	row.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
			spans := make([]ui.Span, 0, 2)
			if dir != "" {
				spans = append(spans, ui.Span{Text: dir, Color: tk.TextTertiary})
			}
			spans = append(spans, ui.Span{Text: fileName, Color: tk.Text})
			ui.RichText(c, spans...).FontSize(FontBody).SingleLine().TruncateStart().
				Grow(1).Basis(0).MinWidth(0)

			renderTurnDiffStats(c, tk, change.Added, change.Removed)
		})
	})
	if row.Clicked() {
		path := resolveTurnChangePath(app.resolveCurrentWorkspaceRoot(), change.Path)
		if isUnifiedDiff(change.Diff) {
			app.OpenDiffTab(path, change.Diff)
		} else {
			app.OpenFileTab(path, "")
		}
	}
}
