package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// 本文件承载「设置 → 子智能体」分区（parity spec §10.4）。
//
// 改造前是占位页：文案说「尚不支持在设置页维护清单」，只有三条规划项。
// 改造后至少把「运行时可用的子智能体规格」讲清楚——类型、工具权限、步数上限，
// 这三项是用户判断「Agent 能做什么」的唯一依据。清单与按类型指定模型仍属规划，
// 因为那需要 Manager 暴露可写规格（当前规格只在构造期注册）。

// renderSettingsSubagents 渲染子智能体分区。
func (app *ChatApp) renderSettingsSubagents(c *ui.Context, tk *theme.Tokens) {
	app.settingsScrollBody(c, func() {
		settingsPageIntro(c, "子智能体",
			"子智能体由 Agent 工具在运行时按任务动态派生，在隔离上下文中执行多步探索或研发，只把最终报告交回主对话。")

		settingsCardGroup(c, tk, "内置规格", "运行时注册的三种角色；子代理始终继承当前执行档位，只能收紧不能放宽。", func() {
			rows := []struct {
				name  string
				desc  string
				tools string
				steps string
			}{
				{
					name:  "通用（general-purpose）",
					desc:  "多步推理与代码编写，可写文件",
					tools: "继承父级全部安全工具（不含 Agent 自身，防止递归派生）",
					steps: "15 步",
				},
				{
					name:  "探索（explore）",
					desc:  "只读探索代码与文件，不产生副作用",
					tools: "read、diff",
					steps: "10 步",
				},
				{
					name:  "代码搜索（code-search）",
					desc:  "定位符号、定义与引用",
					tools: "read、diff",
					steps: "8 步",
				},
			}
			for i, row := range rows {
				if i > 0 {
					settingsCardDivider(c, tk)
				}
				ui.Column(c).FillWidth().Gap(4).Padding(settingsRowPaddingY, settingsRowPaddingX).Children(func() {
					display.Text(c, row.name, display.TextProps{FontSize: FontBody, Strong: true})
					display.Text(c, row.desc, display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
					ui.Row(c).Gap(6).Wrap().Children(func() {
						display.Tag(c, "工具: "+row.tools, display.TagProps{Size: theme.Small, Color: display.TagGray})
						display.Tag(c, "上限: "+row.steps, display.TagProps{Size: theme.Small, Color: display.TagGray})
					})
				})
			}
		})

		settingsCardGroup(c, tk, "运行时行为", "子代理执行期的可见性与上限。", func() {
			// 不用 settingsCardInfoRow：它把值限制为单行（Rows: 1），
			// 这几条说明都会超宽被截断，改用「标题 + 说明」的两行行布局。
			rows := []struct{ label, value string }{
				{"进度可见", "消息流里显示为一张子代理卡：状态、步数、最近工具；展开可看任务与最终报告。"},
				{"并行", "explore / code-search 可与其它只读调用并发；general-purpose 会写文件，串行执行。"},
				{"存活上限", "同时运行 16 个；已完成的保留最近 50 个，供 SendMessage 追问与 TaskOutput 读取。"},
				{"停止", "TaskStop 可停止指定后台子代理；「停止本轮」会级联取消全部后台子代理。"},
			}
			for i, row := range rows {
				if i > 0 {
					settingsCardDivider(c, tk)
				}
				ui.Column(c).FillWidth().Gap(3).Padding(settingsRowPaddingY, settingsRowPaddingX).Children(func() {
					display.Text(c, row.label, display.TextProps{FontSize: FontBody})
					display.Text(c, row.value, display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
				})
			}
		})

		settingsCardGroup(c, tk, "尚未支持", "以下需要 Manager 暴露可写规格，当前规格只在启动时注册。", func() {
			ui.Column(c).FillWidth().Gap(4).Padding(settingsRowPaddingY, settingsRowPaddingX).Children(func() {
				for _, item := range []string{
					"自定义子智能体（新增类型 / 编辑提示词）",
					"按子智能体指定模型",
					"子智能体启用开关与清单导入",
				} {
					display.Text(c, "· "+item, display.TextProps{Type: display.TextSecondary, FontSize: FontSmall})
				}
			})
		})
	})
}
