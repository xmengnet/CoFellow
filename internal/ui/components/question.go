package components

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/core/plan"
	"liyp.cc/cofellow/internal/ui/themeutil"
)

// QuestionCustomAnswerPlaceholder 是末行自定义输入框的占位文案（对齐原版
// chat.elicitation.customAnswer.placeholder：「输入你的回答...」）。
const QuestionCustomAnswerPlaceholder = "输入你的回答..."

// QuestionCardProps 是澄清提问卡的渲染参数。
//
// 用结构体而不是位置参数：这张卡的交互已经包括选项、手输答案、翻页、提交与忽略，
// 继续追加位置参数会让每个调用点都要靠顺序猜含义。
type QuestionCardProps struct {
	// Questions 是整批问题；卡片只渲染 Index 指向的当前题（逐题翻页）。
	Questions []plan.Question
	// Index 是当前题号（调用方维护，本组件只上报翻页意图）。
	Index int
	// Selected 是「题面 → 已选选项」；多选以 ", " 分隔。
	Selected map[string]string
	// Custom 是「题面 → 手输答案」。
	Custom map[string]string
	// CustomDraft 是末行输入框绑定的缓冲。必须是跨帧稳定的指针：
	// mygo 的 TextInput 把指针存在 editor 上并跨帧写入，绑定临时变量会丢字。
	CustomDraft *string
	// OnSelect 在点击选项时调用（multiSelect 决定调用方按单选还是多选落值）。
	OnSelect func(question string, label string, multiSelect bool)
	// OnCustomChange 在手输内容变化时调用；multiSelect 决定调用方是否要清掉已选项
	// （单选题里「输入」与「选项」互斥，多选可以并存）。
	OnCustomChange func(question string, text string, multiSelect bool)
	// OnIndexChange 在翻页时调用。
	OnIndexChange func(index int)
	// OnSubmit 提交整批答案；OnDismiss 忽略整批提问。
	OnSubmit  func()
	OnDismiss func()
}

// QuestionCard 原生交互式澄清问答卡片（AskUserQuestion）。
//
// 版式对齐原版 ElicitationDialog（packages/ui/src/ElicitationDialog.tsx:963-1160）
// 与本轮确认的截图：
//   - 头部：可选 header 徽标 + 题干，右侧「‹ n / m ›」翻页；
//   - 选项：平铺行（序号 / 勾选 + 标题 + 描述），末行固定是「输入你的回答...」；
//   - 底部：「ⓘ 使用 Tab / 上下键选择，回车或空格选中」+ 忽略 / 提交（非末题是「继续」）。
//
// 键盘：选项列是竖向 FocusGroup，Tab 进入、↑↓ 移动、Enter/Space 选中；
// 手输框内 Enter 推进或提交、Esc 忽略。卡片级再兜一次 Esc，避免焦点飘到别处时失效。
func QuestionCard(c *ui.Context, p QuestionCardProps) {
	if len(p.Questions) == 0 {
		return
	}
	index := p.Index
	if index < 0 {
		index = 0
	}
	if index >= len(p.Questions) {
		index = len(p.Questions) - 1
	}

	tk := themeutil.Of(c)
	q := p.Questions[index]
	last := index == len(p.Questions)-1

	customText := ""
	if p.CustomDraft != nil {
		customText = *p.CustomDraft
	}

	card := ui.Column(c).FillWidth().Padding(14, 16).Radius(tk.BorderRadius).Background(tk.BgElevated).
		Border(1, tk.Border).Gap(12)
	// 0. 卡片级 Esc：把焦点交给卡片内的选项后也能忽略整批提问。
	// 用元素级 Shortcut（只在焦点位于卡片内时生效）而不是 c.Shortcut：
	// 后者是窗口级注册，会抢走设置页/预览弹窗的 Esc。
	if p.OnDismiss != nil && card.Shortcut(0, ui.KeyEscape) {
		p.OnDismiss()
	}
	card.Children(func() {

		// 1. 头部：header 徽标 + 题干 + 翻页「‹ n / m ›」
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			if q.Header != "" {
				display.Tag(c, q.Header, display.TagProps{Size: theme.Small, Variant: display.TagOutlined})
			}
			ui.Row(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
				display.Text(c, q.Question, display.TextProps{FontSize: FontBody, Strong: true})
			})
			if len(p.Questions) > 1 {
				ui.Row(c).AlignItems(ui.Center).Gap(2).Shrink(0).Children(func() {
					prev := action.ActionIcon(c, lucide.ChevronLeft(), action.ActionIconProps{
						Size:  theme.Small,
						Title: "上一题",
					})
					prev.Disabled(index == 0)
					if prev.Clicked() && p.OnIndexChange != nil && index > 0 {
						p.OnIndexChange(index - 1)
					}
					display.Text(c, fmt.Sprintf("%d / %d", index+1, len(p.Questions)), display.TextProps{
						FontSize: FontCaption,
						Type:     display.TextSecondary,
					})
					next := action.ActionIcon(c, lucide.ChevronRight(), action.ActionIconProps{
						Size:  theme.Small,
						Title: "下一题",
					})
					next.Disabled(last)
					if next.Clicked() && p.OnIndexChange != nil && !last {
						p.OnIndexChange(index + 1)
					}
				})
			}
		})

		// 2. 选项列表 + 末行自定义输入。
		// 整个列是一个竖向焦点组：Tab 进入后 ↑↓ 在选项间移动，Enter/Space 选中；
		// 末行的输入框自己也接收按键，因此焦点组不会吞掉打字。
		ui.Column(c).FillWidth().Gap(2).FocusGroup(ui.Vertical).Children(func() {
			curAnswer := ""
			if p.Selected != nil {
				curAnswer = p.Selected[q.Question]
			}

			for optIdx, opt := range q.Options {
				optRef := opt
				isSelected := false
				if q.MultiSelect {
					isSelected = containsAnswer(curAnswer, optRef.Label)
				} else {
					isSelected = curAnswer == optRef.Label
				}

				row := ui.Row(c).FillWidth().Padding(8, 10).Radius(tk.BorderRadiusSM).
					AlignItems(ui.Center).Gap(10).Cursor(ui.CursorPointer).
					Focusable().Role(ui.RoleOption).Selected(isSelected).
					PositionInSet(optIdx+1, len(q.Options)+1)
				if isSelected {
					row.Background(tk.PrimaryFillTertiary)
				} else if row.Hovered() {
					row.Background(tk.FillTertiary)
				}

				row.Children(func() {
					optionMarker(c, tk, optIdx, isSelected, q.MultiSelect)
					optionText(c, tk, optRef.Label, optRef.Description, isSelected)
				})

				if row.Clicked() && p.OnSelect != nil {
					p.OnSelect(q.Question, optRef.Label, q.MultiSelect)
				}
			}

			// 末行：与选项同构的「序号. 输入框」，序号接在选项之后。
			customSelected := strings.TrimSpace(customText) != ""
			inputRow := ui.Row(c).FillWidth().Padding(8, 10).Radius(tk.BorderRadiusSM).
				AlignItems(ui.Center).Gap(10).Cursor(ui.CursorText).
				Focusable().Role(ui.RoleOption).Selected(customSelected).
				PositionInSet(len(q.Options)+1, len(q.Options)+1)
			if customSelected {
				inputRow.Background(tk.PrimaryFillTertiary)
			} else if inputRow.Hovered() {
				inputRow.Background(tk.FillTertiary)
			}

			var input ui.Element
			inputRow.Children(func() {
				if q.MultiSelect {
					checkBoxMarker(c, tk, customSelected)
				} else {
					ui.Row(c).Width(20).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
						display.Text(c, fmt.Sprintf("%d.", len(q.Options)+1), display.TextProps{
							FontSize: FontCaption,
						}).TextColor(tk.TextTertiary)
					})
				}
				input = ui.TextInputBase(c, p.CustomDraft).FillWidth().MinHeight(22).
					FontSize(FontSmall).TextColor(tk.Text).
					Placeholder(QuestionCustomAnswerPlaceholder).
					PlaceholderColor(tk.TextPlaceholder)
				input.OnTextKey(func(k ui.TextKey) bool {
					switch k.Key {
					case ui.KeyEnter:
						if k.Mods&ui.Shift != 0 {
							return false
						}
						if last {
							if p.OnSubmit != nil {
								p.OnSubmit()
							}
						} else if p.OnIndexChange != nil {
							p.OnIndexChange(index + 1)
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

			// 点击整行（含序号与空白区）把焦点交给输入框；输入框自己已聚焦时无副作用。
			if p.CustomDraft != nil && inputRow.Clicked() && !input.Focused() {
				input.Focus()
			}

			// 手输值在 TextInput 构造返回时已写回绑定指针，这里读最新值并与
			// Custom 里已存的答案比较后回报（含清空）。放在构建之后，
			// 避免变化晚一帧生效——中文输入法最后一拍会先落在 editor 上。
			if p.OnCustomChange != nil && p.CustomDraft != nil {
				if typed := *p.CustomDraft; typed != customAnswerOf(p.Custom, q.Question) {
					p.OnCustomChange(q.Question, typed, q.MultiSelect)
				}
			}
		})

		// 3. 键盘提示 + 忽略 / 提交
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			display.Icon(c, lucide.Info(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.TextSecondary)
			display.Text(c, "使用 Tab / 上下键选择，回车或空格选中", display.TextProps{
				FontSize: FontCaption,
				Type:     display.TextSecondary,
			})
			ui.Spacer(c)
			if action.Button(c, "忽略", action.ButtonProps{
				Size: theme.Middle,
			}).Clicked() && p.OnDismiss != nil {
				p.OnDismiss()
			}
			confirmLabel := "提交"
			if !last {
				confirmLabel = "继续"
			}
			if action.Button(c, confirmLabel, action.ButtonProps{
				Variant: action.Primary, Size: theme.Middle,
			}).Clicked() {
				if last {
					if p.OnSubmit != nil {
						p.OnSubmit()
					}
				} else if p.OnIndexChange != nil {
					p.OnIndexChange(index + 1)
				}
			}
		})
	})
}

// optionMarker 画选项行左侧的标记：选中是勾选图标，多选未选是空方框，
// 单选未选是序号。三者占同一宽度，保证标题左缘对齐。
func optionMarker(c *ui.Context, tk *theme.Tokens, index int, selected, multi bool) {
	ui.Row(c).Width(20).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
		switch {
		case selected:
			display.Icon(c, lucide.Check(), display.IconProps{Size: 14}).TextColor(tk.Primary)
		case multi:
			checkBoxMarker(c, tk, false)
		default:
			display.Text(c, fmt.Sprintf("%d.", index+1), display.TextProps{
				FontSize: FontCaption,
			}).TextColor(tk.TextTertiary)
		}
	})
}

// checkBoxMarker 画多选用的方框（选中时填充主色并显示勾）。
func checkBoxMarker(c *ui.Context, tk *theme.Tokens, checked bool) {
	ui.Row(c).Width(20).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
		box := ui.Row(c).Width(14).Height(14).Radius(3).Border(1, tk.BorderSecondary).
			AlignItems(ui.Center).Justify(ui.Center)
		if checked {
			box.Background(tk.Primary).Border(1, tk.Primary)
			display.Icon(c, lucide.Check(), display.IconProps{Size: 10}).TextColor(tk.PrimaryForeground)
		}
	})
}

// optionText 画「标题 + 描述」：同行折行，标题强调、描述次要。
func optionText(c *ui.Context, tk *theme.Tokens, label, description string, selected bool) {
	titleColor := tk.Text
	if selected {
		titleColor = tk.Primary
	}
	ui.Row(c).Grow(1).Basis(0).MinWidth(0).Wrap().AlignItems(ui.Center).Gap(8).Children(func() {
		display.Text(c, label, display.TextProps{FontSize: FontSmall, Strong: true}).
			TextColor(titleColor)
		if description != "" {
			display.Text(c, description, display.TextProps{
				FontSize: FontCaption,
				Type:     display.TextSecondary,
			})
		}
	})
}

// containsAnswer 判断逗号分隔的多选答案里是否含有某一项。
func containsAnswer(answer, label string) bool {
	for _, part := range strings.Split(answer, ",") {
		if strings.TrimSpace(part) == label {
			return true
		}
	}
	return false
}

// customAnswerOf 读取某题的手输答案（nil map 安全）。
func customAnswerOf(custom map[string]string, question string) string {
	if custom == nil {
		return ""
	}
	return custom[question]
}
