package tools

// DefaultBuiltinToolCatalog 返回所有核心内置工具的标准元数据列表，供无 Runtime 的单元测试或兜底场景使用。
// 真正的运行时应通过 Runtime.Tools() 从 tools.Registry 动态读取。
func DefaultBuiltinToolCatalog() []ToolMetadata {
	return []ToolMetadata{
		// 1. 代码操作
		{
			Name:         "read",
			Category:     "代码操作",
			DisplayTitle: "read",
			Icon:         "file-text",
			Description:  "读取指定路径的文件，附带行号，支持按行分页。图片（PNG/JPG/GIF/WebP）会以视觉内容呈现给你；二进制与设备文件会被拒绝。",
			ReadOnly:     true,
		},
		{
			Name:         "write",
			Category:     "代码操作",
			DisplayTitle: "write",
			Icon:         "file-plus",
			Description:  "全量写入文件内容。若目录不存在将自动创建；采用临时文件重命名实现原子写入。",
			ReadOnly:     false,
			Destructive:  true,
		},
		{
			Name:         "edit",
			Category:     "代码操作",
			DisplayTitle: "edit",
			Icon:         "file-pen",
			Description:  "精确替换文件中的特定文本段落。old_string 必须在文件中全局唯一匹配，否则报错拒绝。",
			ReadOnly:     false,
		},
		{
			Name:         "diff",
			Category:     "代码操作",
			DisplayTitle: "diff",
			Icon:         "diff",
			Description:  "计算并展示两个文件之间、或单个文件与新文本之间的统一差异 (Unified Diff / Hunk)。支持比较磁盘上的两个文件，或将磁盘文件与内存新文本进行对比。",
			ReadOnly:     true,
		},

		// 2. 终端执行
		{
			Name:         "bash",
			Category:     "终端执行",
			DisplayTitle: "bash",
			Icon:         "terminal",
			Description:  "在当前工作区环境中执行 Bash/Shell 命令，返回标准输出与错误信息。",
			ReadOnly:     false,
		},

		// 3. 检索定位
		{
			Name:         "glob",
			Category:     "检索定位",
			DisplayTitle: "glob",
			Icon:         "file-search",
			Description:  "快速按 Glob 通配符模式 (支持 *, **, ?) 递归查找工程内的匹配文件路径，自动忽略 .git, node_modules 等干扰目录。",
			ReadOnly:     true,
		},
		{
			Name:         "grep",
			Category:     "检索定位",
			DisplayTitle: "grep",
			Icon:         "search",
			Description:  "在目录树的文本文件中通过正则表达式或关键字快速搜索，输出包含匹配项的文件名、行号与该行内容。自动忽略二进制文件与 .git 等依赖目录。",
			ReadOnly:     true,
		},

		// 4. 工程规划
		{
			Name:         "EnterPlanMode",
			Category:     "工程规划",
			DisplayTitle: "EnterPlanMode",
			Icon:         "compass",
			Description:  "主动进入计划模式。在面对复杂实现、架构变动或可能带来深远影响的修改前调用此工具，先进行探索和方案设计，待用户审批后再开始编写代码。",
			ReadOnly:     true,
		},
		{
			Name:         "ExitPlanMode",
			Category:     "工程规划",
			DisplayTitle: "ExitPlanMode",
			Icon:         "check-circle",
			Description:  "完成方案制定并退出规划模式，将完整实现计划与权限申请提交给用户进行审查与审批。",
			ReadOnly:     false,
		},
		{
			Name:         "AskUserQuestion",
			Category:     "工程规划",
			DisplayTitle: "AskUserQuestion",
			Icon:         "help-circle",
			Description:  "向用户发起结构化澄清选择题。仅在真正阻塞且无法根据现有代码与合理默认值做出的关键决策时调用。",
			ReadOnly:     true,
		},

		// 5. 任务待办
		{
			Name:         "TodoWrite",
			Category:     "任务待办",
			DisplayTitle: "TodoWrite",
			Icon:         "list-todo",
			Description:  "提交并覆盖当前的待办任务列表。每次都必须传完整列表，不是增量修改。只用于跟踪多步任务的进度。",
			ReadOnly:     true,
		},
		{
			Name:         "TodoRead",
			Category:     "任务待办",
			DisplayTitle: "TodoRead",
			Icon:         "list-ordered",
			Description:  "读取当前待办任务列表，用于确认多步任务的进度。",
			ReadOnly:     true,
		},

		// 5.1 会话引用
		{
			Name:         "ReadSession",
			Category:     "会话引用",
			DisplayTitle: "读会话",
			Icon:         "file-text",
			Description:  "读取某个会话（任务）的摘要或历史消息，用于用户用 #会话引用 另一段对话时按需取背景。只读：不执行目标会话、不切换、不标记已读。",
			ReadOnly:     true,
		},

		// 6. 多智能体
		{
			Name:         "Agent",
			Category:     "多智能体",
			DisplayTitle: "Agent",
			Icon:         "bot",
			Description:  "启动专门的子智能体在隔离上下文中执行复杂的多步探索或研发任务，返回精简提炼的成果总结，杜绝主上下文膨胀。",
			ReadOnly:     false,
		},
		{
			Name:         "SendMessage",
			Category:     "多智能体",
			DisplayTitle: "SendMessage",
			Icon:         "message-square",
			Description:  "向指定 ID 的子智能体发送消息，继续对话或追问结果。",
			ReadOnly:     false,
		},
		{
			Name:         "TaskOutput",
			Category:     "多智能体",
			DisplayTitle: "TaskOutput",
			Icon:         "file-text",
			Description:  "查看子智能体或后台 bash 任务的当前状态与最近输出（不阻塞等待）。用 agent_id 或 task_id 指定目标；都省略时列出全部实例。",
			ReadOnly:     true,
		},
		{
			Name:         "TaskStop",
			Category:     "多智能体",
			DisplayTitle: "TaskStop",
			Icon:         "circle-stop",
			Description:  "停止指定的子智能体（agent_id）或后台 bash 任务（task_id）。仅对运行中的实例有效。",
			ReadOnly:     false,
		},

		// 7. 计划自动化
		{
			Name:         "CronCreate",
			Category:     "计划自动化",
			DisplayTitle: "CronCreate",
			Icon:         "clock",
			Description:  "创建持久化调度任务或延迟自动化任务。支持相对延迟 (delay_minutes) 或周期重复 (interval_minutes)。应用重启或跨会话依然保持生效。",
			ReadOnly:     false,
		},
		{
			Name:         "CronList",
			Category:     "计划自动化",
			DisplayTitle: "CronList",
			Icon:         "calendar-days",
			Description:  "列出当前工作空间中所有已持久化的自动化调度任务及运行状态。",
			ReadOnly:     true,
		},
		{
			Name:         "CronUpdate",
			Category:     "计划自动化",
			DisplayTitle: "CronUpdate",
			Icon:         "calendar-cog",
			Description:  "修改当前工作空间中已有定时任务的标题、指令或调度规则，保留原有运行历史。",
			ReadOnly:     false,
		},
		{
			Name:         "CronPauseSelf",
			Category:     "计划自动化",
			DisplayTitle: "CronPauseSelf",
			Icon:         "pause-circle",
			Description:  "在定时任务执行轮中，当停止条件满足时暂停触发本轮的自动化任务。",
			ReadOnly:     false,
		},
		{
			Name:         "CronDelete",
			Category:     "计划自动化",
			DisplayTitle: "CronDelete",
			Icon:         "calendar-x-2",
			Description:  "根据 Automation ID 删除指定的计划任务。",
			ReadOnly:     false,
			Destructive:  true,
		},
		{
			Name:         "OffPeakCreate",
			Category:     "计划自动化",
			DisplayTitle: "OffPeakCreate",
			Icon:         "moon",
			Description:  "创建一键闲时/低峰计算任务。在后台系统算力空闲时自动排队异步执行，适合消耗较大但无需立即交付的重构、测试或分析工作。",
			ReadOnly:     false,
		},
		{
			Name:         "OffPeakList",
			Category:     "计划自动化",
			DisplayTitle: "OffPeakList",
			Icon:         "list-ordered",
			Description:  "查看当前工作空间所有已排队、正在执行或已完成的闲时计算任务。",
			ReadOnly:     true,
		},

		// 8. 网络检索
		{
			Name:         "web_fetch",
			Category:     "网络检索",
			DisplayTitle: "web_fetch",
			Icon:         "globe",
			Description:  "WebFetch：获取指定 URL 网页内容，提取正文并转换为结构化 Markdown 文本；长文可用 offset_chars 分页续读，内置防 SSRF 与 15 分钟缓存。",
			ReadOnly:     true,
		},
		{
			Name:         "WebSearch",
			Category:     "网络检索",
			DisplayTitle: "WebSearch",
			Icon:         "search",
			Description:  "WebSearch：联网搜索自然语言查询，返回精炼网页摘要与参考链接。原生支持 DeepSeek / Anthropic 搜索协议，并支持 MCP 搜索引擎无缝兜底。",
			ReadOnly:     true,
		},

		// 9. 流程调度
		{
			Name:         "Skill",
			Category:     "流程调度",
			DisplayTitle: "Skill",
			Icon:         "sparkles",
			Description:  "调起并加载工作区或用户级目录中的流程技能（SKILL.md），按阶段引导执行。",
			ReadOnly:     true,
		},
	}
}
