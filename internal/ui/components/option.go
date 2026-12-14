package components

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"

	"liyp.cc/cofellow/internal/ui/themeutil"
)

// OptionRowProps 是一行“序号 + 标题 + 描述”的审批选项。
//
// PlanCard 与权限审批条原本各写了一份完全相同的行布局（序号列、标题/描述、
// hover 背景、点击回调）；抽到这里后，两边只保留自己的业务选项与提交语义。
type OptionRowProps struct {
	Index       int // 0-based
	Title       string
	Description string
	OnClick     func()
}

// OptionRow 渲染一行可点击的审批选项。
func OptionRow(c *ui.Context, p OptionRowProps) {
	tk := themeutil.Of(c)
	row := ui.Row(c).FillWidth().Padding(10, 14).Radius(tk.BorderRadiusSM).
		Background(tk.FillSecondary).Border(1, tk.BorderSecondary).
		AlignItems(ui.Center).Gap(12).Cursor(ui.CursorPointer)
	if row.Hovered() {
		row.Background(tk.FillTertiary).Border(1, tk.Border)
	}

	row.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Justify(ui.Center).Width(20).Children(func() {
			display.Text(c, fmt.Sprintf("%d.", p.Index+1), display.TextProps{
				FontSize: FontCaption,
			}).TextColor(tk.TextTertiary)
		})
		ui.Column(c).FillWidth().Gap(2).Children(func() {
			display.Text(c, p.Title, display.TextProps{
				FontSize: FontSmall,
				Strong:   true,
			}).TextColor(tk.Text)
			if p.Description != "" {
				display.Text(c, p.Description, display.TextProps{
					FontSize: FontCaption,
				}).TextColor(tk.TextSecondary)
			}
		})
	})

	if row.Clicked() && p.OnClick != nil {
		p.OnClick()
	}
}

// FeedbackRowProps 是一行“序号 + 文本输入”的自由反馈。
//
// 对齐原版 ElicitationDialog 的自定义输入行：它接在选项编号之后，
// Enter 提交、Esc 忽略；输入非空时整行高亮，提示用户这段文本会被带走。
type FeedbackRowProps struct {
	Number      int // 1-based；0 表示不显示序号
	Draft       *string
	Placeholder string
	OnEnter     func()
	OnDismiss   func()
}

// FeedbackRow 渲染反馈输入行。Draft 必须是跨帧稳定的指针：
// mygo 的 TextInput 把指针存在 editor 上并跨帧写入，绑定临时变量会丢字。
func FeedbackRow(c *ui.Context, p FeedbackRowProps) {
	// 没有绑定缓冲就不渲染输入行：mygo 的 TextInput 必须持有稳定指针，
	// 临时变量会在下一帧丢字；调用方应先准备好跨帧状态。
	if p.Draft == nil {
		return
	}
	tk := themeutil.Of(c)
	current := *p.Draft
	selected := strings.TrimSpace(current) != ""

	row := ui.Row(c).FillWidth().Padding(8, 10).Radius(tk.BorderRadiusSM).
		AlignItems(ui.Center).Gap(10).Cursor(ui.CursorText)
	if selected {
		row.Background(tk.PrimaryFillTertiary)
	} else if row.Hovered() {
		row.Background(tk.FillTertiary)
	}

	var input ui.Element
	row.Children(func() {
		if p.Number > 0 {
			ui.Row(c).Width(20).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				display.Text(c, fmt.Sprintf("%d.", p.Number), display.TextProps{
					FontSize: FontCaption,
				}).TextColor(tk.TextTertiary)
			})
		}
		input = ui.TextInputBase(c, p.Draft).FillWidth().MinHeight(22).
			FontSize(FontSmall).TextColor(tk.Text).
			Placeholder(p.Placeholder).
			PlaceholderColor(tk.TextPlaceholder)
		input.OnTextKey(func(k ui.TextKey) bool {
			switch k.Key {
			case ui.KeyEnter:
				if k.Mods&ui.Shift != 0 {
					return false
				}
				if p.OnEnter != nil {
					p.OnEnter()
				}
				return true
			case ui.KeyEscape:
				if p.OnDismiss != nil {
					p.OnDismiss()
					return true
				}
			}
			return false
		})
	})

	if p.Draft != nil && row.Clicked() && !input.Focused() {
		input.Focus()
	}
}
