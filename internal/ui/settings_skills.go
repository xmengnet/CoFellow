package ui

import (
	"path/filepath"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// builtinSkillInfo 内置工具与技能说明元数据
type builtinSkillInfo struct {
	Name       string
	Category   string
	Desc       string
	Badge      string
	BadgeColor display.TagColor
}

// allBuiltinSkills 运行时已注册的核心内置工具与技能分类清单
var allBuiltinSkills = []builtinSkillInfo{
	// 1. 代码与文件操作
	{
		Name:       "read",
		Category:   "文件操作",
		Desc:       "读取工作区文件内容，支持按行分片与多媒体资源识别，保证安全无副作用。",
		Badge:      "只读",
		BadgeColor: display.TagSuccess,
	},
	{
		Name:       "write",
		Category:   "文件操作",
		Desc:       "创建全新文件或全量覆写指定文件，严格遵循目录规范与工程约定。",
		Badge:      "写入",
		BadgeColor: display.TagWarning,
	},
	{
		Name:       "edit",
		Category:   "文件操作",
		Desc:       "精准替换文件中的特定代码段，最小化修改范围并保留上下文缩进。",
		Badge:      "修改",
		BadgeColor: display.TagWarning,
	},
	{
		Name:       "diff",
		Category:   "文件操作",
		Desc:       "计算两段文本之间的统一差异（Unified Diff），生成高保真变更补丁。",
		Badge:      "只读",
		BadgeColor: display.TagSuccess,
	},

	// 2. 终端执行
	{
		Name:       "bash",
		Category:   "终端执行",
		Desc:       "在当前工作区环境执行 Shell 脚本与系统命令，受安全策略与权限层严格管控。",
		Badge:      "系统执行",
		BadgeColor: display.TagError,
	},

	// 3. 代码检索
	{
		Name:       "glob",
		Category:   "检索定位",
		Desc:       "通过通配符模式快速匹配文件名与目录路径，梳理项目文件树结构。",
		Badge:      "只读",
		BadgeColor: display.TagSuccess,
	},
	{
		Name:       "grep",
		Category:   "检索定位",
		Desc:       "高性能正则表达式文件正文搜索，毫秒级定位函数符号、变量与引用点。",
		Badge:      "只读",
		BadgeColor: display.TagSuccess,
	},

	// 4. 规划与人机协作
	{
		Name:       "EnterPlanMode",
		Category:   "工程规划",
		Desc:       "切换至计划模式，在此模式下只读探索代码并编写实施方案，拦截写操作。",
		Badge:      "只读规划",
		BadgeColor: display.TagProcessing,
	},
	{
		Name:       "ExitPlanMode",
		Category:   "工程规划",
		Desc:       "退出计划模式，将阶段性实施方案与所需权限提交给用户审核确认。",
		Badge:      "人机决策",
		BadgeColor: display.TagWarning,
	},
	{
		Name:       "AskUserQuestion",
		Category:   "人机协作",
		Desc:       "当遇到关键架构决策或必要分歧时，向用户弹出交互式澄清提问。",
		Badge:      "交互提问",
		BadgeColor: display.TagProcessing,
	},

	// 5. 待办管理
	{
		Name:       "TodoWrite",
		Category:   "任务待办",
		Desc:       "创建并动态更新当前会话的待办任务清单，记录待处理、进行中与已完成状态。",
		Badge:      "状态跟踪",
		BadgeColor: display.TagProcessing,
	},
	{
		Name:       "TodoRead",
		Category:   "任务待办",
		Desc:       "读取当前会话的待办任务清单及各个事项的完成度，辅助复杂任务编排。",
		Badge:      "只读",
		BadgeColor: display.TagSuccess,
	},

	// 6. 子智能体
	{
		Name:       "Agent",
		Category:   "多智能体",
		Desc:       "派生独立的轻量子智能体（探索 explore / 通用 general）处理隔离长任务。",
		Badge:      "智能体派生",
		BadgeColor: display.TagBlue,
	},
	{
		Name:       "SendMessage",
		Category:   "多智能体",
		Desc:       "向正在后台独立运行的子智能体发送补充提示词或协同交互消息。",
		Badge:      "协同通信",
		BadgeColor: display.TagProcessing,
	},
	{
		Name:       "TaskOutput",
		Category:   "多智能体",
		Desc:       "轮询或等待子智能体与后台执行命令的最新终端输出日志与运行状态。",
		Badge:      "只读",
		BadgeColor: display.TagSuccess,
	},
	{
		Name:       "TaskStop",
		Category:   "多智能体",
		Desc:       "主动停止指定正在执行的子智能体或后台命令，释放计算与并发资源。",
		Badge:      "任务管控",
		BadgeColor: display.TagWarning,
	},

	// 7. 定时与自动化
	{
		Name:       "CronCreate",
		Category:   "计划自动化",
		Desc:       "创建持久化定时自动化任务，支持标准 Cron 表达式与相对延迟调度。",
		Badge:      "定时调度",
		BadgeColor: display.TagProcessing,
	},
	{
		Name:       "CronList",
		Category:   "计划自动化",
		Desc:       "查看当前工作区下注册的所有定时任务清单、执行周期与下次触发时间。",
		Badge:      "只读",
		BadgeColor: display.TagSuccess,
	},
	{
		Name:       "CronDelete",
		Category:   "计划自动化",
		Desc:       "根据任务 ID 移除指定的定时自动化任务，停止后续计划执行。",
		Badge:      "任务删除",
		BadgeColor: display.TagWarning,
	},
	{
		Name:       "OffPeakCreate",
		Category:   "计划自动化",
		Desc:       "创建系统低峰/闲时自动执行的后台任务，免配额消耗且自动排队运行。",
		Badge:      "闲时调度",
		BadgeColor: display.TagProcessing,
	},
	{
		Name:       "OffPeakList",
		Category:   "计划自动化",
		Desc:       "查看闲时任务队列中的任务状态、排队位置及历史完成记录。",
		Badge:      "只读",
		BadgeColor: display.TagSuccess,
	},

	// 8. 流程引导
	{
		Name:       "Skill",
		Category:   "流程调度",
		Desc:       "调起并加载工作区或用户级目录中的流程技能（SKILL.md），按阶段引导执行。",
		Badge:      "流程技能",
		BadgeColor: display.TagSuccess,
	},
}

// renderSettingsSkills 技能：内置技能工具列表、已加载扩展技能与技能扫描目录
func (app *ChatApp) renderSettingsSkills(c *ui.Context, tk *theme.Tokens) {
	app.settingsScrollBody(c, func() {
		settingsPageIntro(c, "技能",
			"技能与工具是 Agent 解决工程问题、执行工作流的核心能力；内置工具随每轮对话提供，外部技能按需从目录加载。")

		// 1. 技能扫描目录（保留工作区、工作区私有、用户级路径与复制）
		settingsCardGroup(c, tk, "技能扫描目录", "启动时自动加载的 SKILL.md 目录，按优先级从高到低依次扫描。", func() {
			settingsCardInfoRow(c, tk, "工作区", "<workspace>/.agents/skills", func() {
				c.WriteClipboard("<workspace>/.agents/skills")
			})
			settingsCardDivider(c, tk)
			settingsCardInfoRow(c, tk, "工作区私有", "<workspace>/.cofellow/skills", func() {
				c.WriteClipboard("<workspace>/.cofellow/skills")
			})
			settingsCardDivider(c, tk)
			userSkills := filepath.Join(app.SettingsDraft.DataDir, "skills")
			settingsCardInfoRow(c, tk, "用户级", userSkills, func() {
				c.WriteClipboard(userSkills)
			})
		})

		// 2. 已扫描加载的扩展技能
		app.renderCustomSkillsGroup(c, tk)

		// 3. 内置技能与核心工具列表（结构化分类呈现）
		settingsCardGroup(c, tk, "内置技能与核心工具",
			"运行时内核已注册的核心工具，按类别组织并具备完善的权限与沙箱保护机制。", func() {
				for i, item := range allBuiltinSkills {
					if i > 0 {
						settingsCardDivider(c, tk)
					}
					settingsToolRow(c, tk, item.Name, item.Category, item.Desc, item.Badge, item.BadgeColor)
				}
			})

		// 4. 规划中的网络与信息检索工具（对齐 ZCode P2-1 批次）
		settingsCardGroup(c, tk, "网络与信息检索（规划中）",
			"即将引入的互联网信息获取能力（对齐 ZCode 原版 P2-1 批次能力规范）。", func() {
				settingsToolRow(c, tk, "WebFetch", "网络抓取",
					"获取指定 URL 网页内容，提取主体正文并转换为结构化 Markdown 文本，支持防 SSRF 与 15 分钟缓存。",
					"规划中 (B2)", display.TagGray)
				settingsCardDivider(c, tk)
				settingsToolRow(c, tk, "WebSearch", "网页搜索",
					"接入搜索引擎 API 或内置免 Key 搜索源，检索实时技术文档、依赖库发布信息与网页结果。",
					"规划中 (B3)", display.TagGray)
			})
	})
}

// renderCustomSkillsGroup 渲染已加载的外部流程技能
func (app *ChatApp) renderCustomSkillsGroup(c *ui.Context, tk *theme.Tokens) {
	var items []SkillItem
	if app.SkillCatalog != nil {
		items = app.SkillCatalog()
	}

	settingsCardGroup(c, tk, "已加载技能", "从工作区与用户级目录成功识别的流程技能（可在对话输入框中键入 / 调起）。", func() {
		if len(items) == 0 {
			ui.Column(c).FillWidth().Padding(settingsRowPaddingY, settingsRowPaddingX).Gap(4).Children(func() {
				display.Text(c, "未检测到外部自定义技能", display.TextProps{FontSize: FontBody})
				display.Text(c, "可在下方扫描目录中放置包含 SKILL.md 的技能文件夹，系统将自动扫描并加载。", display.TextProps{
					Type: display.TextSecondary, FontSize: FontSmall,
				})
			})
			return
		}

		for i, item := range items {
			if i > 0 {
				settingsCardDivider(c, tk)
			}
			path := item.Path
			ui.Row(c).FillWidth().MinHeight(settingsRowMinHeight).
				Padding(settingsRowPaddingY, settingsRowPaddingX).
				AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(16).Children(func() {
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(3).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
						display.Icon(c, lucide.Sparkles(), display.IconProps{Size: display.IconSmall}).
							TextColor(tk.Primary)
						display.Text(c, "/"+item.Name, display.TextProps{
							FontSize: FontBody, Strong: true,
						})
					})
					desc := item.Description
					if desc == "" {
						desc = "暂无说明"
					}
					display.Text(c, desc, display.TextProps{
						Type: display.TextSecondary, FontSize: FontSmall, Rows: 2,
					})
				})

					if path != "" {
						ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(6).Children(func() {
							dirName := filepath.Base(filepath.Dir(path))
							if dirName != "." && dirName != "/" {
								display.Tag(c, dirName, display.TagProps{Size: theme.Small, Color: display.TagGray})
							}
							if action.ActionIcon(c, lucide.Copy(), action.ActionIconProps{
								Size: theme.Small, Title: "复制技能文件路径: " + path,
							}).Clicked() {
								c.WriteClipboard(path)
							}
						})
					}
			})
		}
	})
}

// settingsToolRow 渲染一条结构化工具行：名称 + 分类 + 描述 + 标签
func settingsToolRow(c *ui.Context, tk *theme.Tokens, name, category, desc, badge string, badgeColor display.TagColor) {
	ui.Row(c).FillWidth().MinHeight(settingsRowMinHeight).
		Padding(settingsRowPaddingY, settingsRowPaddingX).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(16).Children(func() {
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(3).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				display.Text(c, name, display.TextProps{
					FontSize: FontBody, Strong: true, Code: true,
				})
				if category != "" {
					display.Tag(c, category, display.TagProps{
						Size: theme.Small, Color: display.TagGray,
					})
				}
			})
			if desc != "" {
				display.Text(c, desc, display.TextProps{
					Type: display.TextSecondary, FontSize: FontSmall, Rows: 2,
				})
			}
		})
		if badge != "" {
			ui.Row(c).Shrink(0).AlignItems(ui.Center).Children(func() {
				display.Tag(c, badge, display.TagProps{
					Size: theme.Small, Color: badgeColor,
				})
			})
		}
	})
}
