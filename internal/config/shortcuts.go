package config

// ShortcutCategory 快捷键所属分组
type ShortcutCategory string

const (
	ShortcutCategoryNavigation ShortcutCategory = "导航与外壳"
	ShortcutCategoryComposer   ShortcutCategory = "输入与交互"
	ShortcutCategoryPanel      ShortcutCategory = "面板与终端"
)

// ShortcutCommand 快捷键命令元数据
type ShortcutCommand struct {
	ID          string           `json:"id"`
	Title       string           `json:"title"`
	Description string           `json:"description"`
	Category    ShortcutCategory `json:"category"`
	Default     string           `json:"default"`
}

// 快捷键命令 ID 常量
const (
	ShortcutNewTask           = "newTask"
	ShortcutToggleSidebar     = "toggleSidebar"
	ShortcutSearchTask        = "searchTask"
	ShortcutToggleSettings    = "toggleSettings"
	ShortcutCloseOverlay      = "closeOverlay"
	ShortcutToggleTerminal    = "toggleTerminal"
	ShortcutToggleSidePane    = "toggleSidePane"
	ShortcutOpenModelMenu     = "openModelMenu"
	ShortcutCycleThoughtLevel = "cycleThoughtLevel"
	ShortcutCyclePermission   = "cyclePermissionMode"
	ShortcutSendPrompt        = "sendPrompt"
	ShortcutToggleVoiceInput  = "toggleVoiceInput"
)

// DefaultShortcutCommands 返回全部内置快捷键命令定义
func DefaultShortcutCommands() []ShortcutCommand {
	return []ShortcutCommand{
		// 导航与外壳
		{
			ID:          ShortcutNewTask,
			Title:       "新建任务",
			Description: "发起新的任务会话",
			Category:    ShortcutCategoryNavigation,
			Default:     "mod+n",
		},
		{
			ID:          ShortcutToggleSidebar,
			Title:       "切换侧边栏",
			Description: "展开或折叠左侧会话与任务列表",
			Category:    ShortcutCategoryNavigation,
			Default:     "mod+b",
		},
		{
			ID:          ShortcutSearchTask,
			Title:       "搜索任务",
			Description: "打开侧栏任务搜索与过滤弹窗",
			Category:    ShortcutCategoryNavigation,
			Default:     "mod+k",
		},
		{
			ID:          ShortcutToggleSettings,
			Title:       "打开设置",
			Description: "打开或关闭应用全局设置面板",
			Category:    ShortcutCategoryNavigation,
			Default:     "mod+,",
		},
		{
			ID:          ShortcutCloseOverlay,
			Title:       "关闭弹窗/设置",
			Description: "关闭当前打开的模态框、下拉菜单或设置页",
			Category:    ShortcutCategoryNavigation,
			Default:     "esc",
		},
		// 面板与终端
		{
			ID:          ShortcutToggleTerminal,
			Title:       "切换终端",
			Description: "展开或隐藏底部集成终端抽屉",
			Category:    ShortcutCategoryPanel,
			Default:     "mod+j",
		},
		{
			ID:          ShortcutToggleSidePane,
			Title:       "切换右侧面板",
			Description: "展开或收起右侧辅助与工具面板",
			Category:    ShortcutCategoryPanel,
			Default:     "mod+alt+b",
		},
		// 输入与交互
		{
			ID:          ShortcutOpenModelMenu,
			Title:       "选择模型",
			Description: "打开或关闭模型切换菜单",
			Category:    ShortcutCategoryComposer,
			Default:     "ctrl+m",
		},
		{
			ID:          ShortcutCycleThoughtLevel,
			Title:       "切换思考档位",
			Description: "在支持的模型中循环切换思考强度",
			Category:    ShortcutCategoryComposer,
			Default:     "ctrl+t",
		},
		{
			ID:          ShortcutCyclePermission,
			Title:       "切换权限模式",
			Description: "循环切换自主执行（Yolo）与前置确认档位",
			Category:    ShortcutCategoryComposer,
			Default:     "ctrl+shift+m",
		},
		{
			ID:          ShortcutSendPrompt,
			Title:       "发送消息",
			Description: "提交当前输入框中的消息内容",
			Category:    ShortcutCategoryComposer,
			Default:     "enter",
		},
		{
			ID:          ShortcutToggleVoiceInput,
			Title:       "语音输入",
			Description: "开始或结束语音输入（需先配置语音模型）",
			Category:    ShortcutCategoryComposer,
			Default:     "mod+shift+d",
		},
	}
}

// DefaultShortcuts 返回默认的 ID -> 按键映射
func DefaultShortcuts() map[string]string {
	cmds := DefaultShortcutCommands()
	out := make(map[string]string, len(cmds))
	for _, cmd := range cmds {
		out[cmd.ID] = cmd.Default
	}
	return out
}

// NormalizeShortcuts 规范化快捷键字典，用默认值补齐缺失项并丢弃空映射
func NormalizeShortcuts(custom map[string]string) map[string]string {
	defaults := DefaultShortcuts()
	if custom == nil {
		return defaults
	}
	out := make(map[string]string, len(defaults))
	for k, v := range defaults {
		if cur, ok := custom[k]; ok {
			out[k] = cur
		} else {
			out[k] = v
		}
	}
	return out
}
