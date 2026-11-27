package skills

// Source 标识一个技能是从哪类目录加载的。
//
// 技能同名冲突的裁决只看来源优先级，不看扫描顺序：用户级 > 项目级 >
// 插件 > 内置。把来源写进 Skill 而不是另建一张表，
// 是因为 UI、诊断与提示词都需要回答「这个技能从哪来」。
type Source string

const (
	SourceProjectCofellow Source = "project-cofellow"
	SourceProjectAgents   Source = "project-agents"
	SourceUserCofellow    Source = "user-cofellow"
	SourceUserAgents      Source = "user-agents"
	SourcePlugin          Source = "plugin"
	SourceBuiltin         Source = "builtin"
	SourceUnknown         Source = "unknown"
)

// Scope 返回来源所属的作用域，供 UI 过滤与分组。
func (s Source) Scope() string {
	switch s {
	case SourceProjectCofellow, SourceProjectAgents:
		return "project"
	case SourceUserCofellow, SourceUserAgents:
		return "user"
	case SourcePlugin:
		return "plugin"
	case SourceBuiltin:
		return "builtin"
	default:
		return ""
	}
}

// Label 是给用户看的来源标签。
func (s Source) Label() string {
	switch s {
	case SourceProjectCofellow:
		return "项目 · .cofellow"
	case SourceProjectAgents:
		return "项目 · .agents"
	case SourceUserCofellow:
		return "用户 · .cofellow"
	case SourceUserAgents:
		return "用户 · .agents"
	case SourcePlugin:
		return "插件"
	case SourceBuiltin:
		return "内置"
	default:
		return ""
	}
}

// Priority 返回发现优先级：数字越小越优先。
//
// 与原版 ZCode 对齐：**用户级先于项目级**；同级 `.cofellow` 先于 `.agents`；
// 插件最低。显式 Register（PriorityExplicit）永远最高；同优先级先扫到的胜出。
func (s Source) Priority() int {
	switch s {
	case SourceUserCofellow:
		return 10
	case SourceUserAgents:
		return 20
	case SourceProjectCofellow:
		return 30
	case SourceProjectAgents:
		return 40
	case SourcePlugin:
		return 60
	case SourceBuiltin:
		return 90
	default:
		return 50
	}
}

// PriorityExplicit 是 Registry.Register 的优先级：调用方直接给出的技能
// （测试、插件导入预览等）总是覆盖磁盘扫描结果。
const PriorityExplicit = 0

// SourceDir 描述一个待扫描目录及其来源。
type SourceDir struct {
	Path   string
	Source Source
}

// ShadowedSkill 记录一次「同名技能被更高优先级覆盖」的事实。
//
// 没有这份记录，用户只能看到最终生效的那一个，无法解释
// 「我明明装了技能却没生效」——这是技能页最容易踩的坑。
type ShadowedSkill struct {
	Name       string
	Path       string
	Source     Source
	PluginName string
	// KeptPath / KeptSource 是最终生效的那份声明。
	KeptPath   string
	KeptSource Source
}
