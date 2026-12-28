// Package command 是斜杠命令的单一权威目录。
//
// 原版 ZCode 把这份数据放在 packages/shared/src/zcode-slash-command-help.ts：
// 一份声明同时被 `--help`、`/` 补全、`/help <cmd>` 与 RPC get_commands 使用。
// CoFellow 此前把命令分散在三个地方各写一份（桌面 composer_menu.go、
// CLI main.go 的 switch、Web 端 TS 常量），必然漂移——同一个 /clear 在三端
// 可以是三种语义。本包把这份数据收拢成唯一来源，表现层只负责「怎么执行」。
//
// 本包是纯数据 + 纯字符串解析：不依赖 UI、HTTP、文件系统或配置。
// 自定义命令（commands/*.md）的磁盘发现放在 internal/command/custom.go，
// 它只依赖标准库与 gopkg.in/yaml.v3，仍然不知道窗口和 HTTP。
package command

import "sort"

// Kind 描述一条命令「执行时需要什么」。
//
// 表现层据此决定：是本地执行（Local）、打开一个面板（Panel）、
// 把展开后的提示词发给模型（Prompt），还是切换会话（Session）。
// Workflow 类命令当前只有占位，尚未实现。
type Kind string

const (
	// KindLocal 是纯本地动作：清屏、退出、列清单，不产生模型轮次。
	KindLocal Kind = "local"
	// KindPanel 打开一个交互面板：模型选择、设置、插件管理。
	KindPanel Kind = "panel"
	// KindPrompt 把模板展开成提示词发给模型（自定义命令、/init、/workflow）。
	KindPrompt Kind = "prompt"
	// KindSession 切换会话：新建、恢复、派生、回滚。
	KindSession Kind = "session"
	// KindWorkflow 是工作流编排类命令（/expert、/dwf），当前占位。
	KindWorkflow Kind = "workflow"
)

// Entry 是一条斜杠命令的完整声明。
//
// 字段与原版 ZCode 的 BuiltinZCodeSlashCommandHelpEntry 一一对应，
// 新增了 Kind（执行方式）与 Enabled（按配置门控，如 --workflow-mode）。
type Entry struct {
	// Name 是命令名，不含前导斜杠。匹配时大小写不敏感。
	Name string
	// Aliases 是其他可接受的写法（不含斜杠），如 new 的 clear。
	// 别名只用于识别与补全，帮助里统一展示在主名下。
	Aliases []string
	// Usage 是带参数形态的用法串，如 "/model [list|provider/model]"。
	Usage string
	// Summary 是一句话说明，补全列表与 /help 总表都用它。
	Summary string
	// Details 是分行的补充说明，仅 /help <cmd> 展示。
	Details []string
	// Kind 是执行方式，表现层据此分发。
	Kind Kind
	// Hidden 为真时不出现在补全与 /help 总表，但仍可执行（如 /debug）。
	Hidden bool
	// Surfaces 声明这条命令在哪些端有实现（desktop / cli / web）。
	// 空表示三端都实现；只有部分端实现时必须显式标注，表现层据此
	// 在缺实现的端给出「本端暂不支持」，而不是静默退化成普通消息。
	Surfaces []Surface
	// Enabled 为 nil 表示无条件可用；否则由调用方按当前配置求值。
	// 参数是调用方的上下文，为空表示没有门控条件（如 --workflow-mode 关闭）。
	Enabled func(gate Gate) bool
}

// Surface 标识一个客户端表现层。
type Surface string

const (
	// SurfaceDesktop 是原生桌面 GUI（cmd/app）。
	SurfaceDesktop Surface = "desktop"
	// SurfaceCLI 是终端客户端（cmd/cli）。
	SurfaceCLI Surface = "cli"
	// SurfaceWeb 是 Web / 手机端（共用 webapi）。
	SurfaceWeb Surface = "web"
	// SurfaceACP 是 ACP 适配入口（cmd/acp，编辑器驱动）。
	//
	// 单独成端而不是复用 CLI：ACP 客户端只认「命令名 + 描述 + 参数提示」，
	// 没有终端渲染能力，能跑的命令集合也不同（例如 /settings 打不开设置页）。
	SurfaceACP Surface = "acp"
)

// HasSurface 判断命令是否在指定端有实现。未声明 Surfaces 表示三端都有。
func (e Entry) HasSurface(s Surface) bool {
	if len(e.Surfaces) == 0 {
		return true
	}
	for _, v := range e.Surfaces {
		if v == s {
			return true
		}
	}
	return false
}

// Gate 是命令可用性的门控开关集合。
//
// 单独抽出而不是直接传 *config.AppConfig，是为了让本包保持零依赖：
// 表现层把配置折算成这几个布尔量再传进来。
type Gate struct {
	// Workflow 表示动态工作流是否启用（原版 --workflow-mode）。
	Workflow bool
	// BuddyCanonical 表示当前是伙伴主会话：该场景屏蔽 /new，
	// 绕开 send_to_session 的任务归属与 ReportToBuddy 回报链。
	BuddyCanonical bool
	// Surface 是调用方所在的端；空表示不按端过滤（列出全量目录）。
	Surface Surface
}

// Available 判断命令在当前门控下是否可用。
func (e Entry) Available(g Gate) bool {
	if e.Enabled != nil && !e.Enabled(g) {
		return false
	}
	// 伙伴主会话里 /new 会绕开任务归属与回报链，与技能菜单的既有规则一致。
	if g.BuddyCanonical && e.Name == "new" {
		return false
	}
	if g.Surface != "" && !e.HasSurface(g.Surface) {
		return false
	}
	return true
}

// Matches 判断给定的命令名（不含斜杠）是否命中本条命令或其别名。
func (e Entry) Matches(name string) bool {
	if equalFoldASCII(e.Name, name) {
		return true
	}
	for _, a := range e.Aliases {
		if equalFoldASCII(a, name) {
			return true
		}
	}
	return false
}

// catalog 是内置命令的单一权威列表。
//
// 顺序即 /help 的展示顺序，按「日常 → 会话 → 上下文 → 设置 → 工作流」排列。
// 只收录 CoFellow 真实具备能力的命令；原版有而 CoFellow 尚无对应实现的
// （/goal、/rewind、/expert、/dwf、/share、/bug、/login、/logout）不列入，
// 避免 /help 承诺做不到的事。
var catalog = []Entry{
	{
		Name:    "help",
		Usage:   "/help [command]",
		Summary: "显示斜杠命令帮助。",
		Details: []string{
			"只在本机输出，不会创建会话或发送模型请求。",
			"可带命令名（有无前导斜杠均可）查看该命令的详细说明。",
		},
		Kind: KindLocal,
	},
	{
		Name:    "new",
		Usage:   "/new",
		Summary: "新建一个任务会话。",
		Details: []string{
			"在当前工作区新建独立会话；已有会话不受影响，可随时切回。",
		},
		Kind: KindSession,
	},
	{
		Name:    "resume",
		Aliases: []string{"continue"},
		Usage:   "/resume [sessionId]",
		Summary: "恢复一个已保存的会话。",
		Details: []string{
			"省略参数时打开会话选择器；给出 sessionId 则直接恢复该会话。",
		},
		Kind: KindSession,
	},
	{
		Name:    "stop",
		Usage:   "/stop",
		Summary: "停止当前响应。",
		Details: []string{
			"中断正在执行的轮次，已收到的半轮正文会保留。",
		},
		Kind: KindLocal,
	},
	{
		Name:    "clear",
		Usage:   "/clear",
		Summary: "清空当前会话上下文（原地，不新建任务）。",
		Details: []string{
			"保留当前会话本身，只把历史消息清空，适合在同一个任务里重开话题。",
			"注意与原版 ZCode 不同：原版里 /clear 是 /new 的别名。",
		},
		Kind: KindLocal,
	},
	{
		Name:    "compact",
		Usage:   "/compact [instructions]",
		Summary: "手动压缩当前会话上下文。",
		Details: []string{
			"把较早的对话总结成一段摘要，腾出上下文容量。",
			"可附加自定义指令，指明摘要应保留哪些信息。",
		},
		Kind: KindLocal,
	},
	{
		Name:    "model",
		Usage:   "/model [list|provider/model]",
		Summary: "查看或切换当前会话的模型与思考档位。",
		Details: []string{
			"不带参数或带 list 时列出可选模型。",
			"给出 provider/model 直接用该模型；思考档位请另行切换。",
		},
		Kind: KindPanel,
	},
	{
		Name:    "effort",
		Aliases: []string{"variant"},
		Usage:   "/effort [list|<level>]",
		Summary: "查看或切换当前会话的思考档位。",
		Details: []string{
			"带 list 列出当前模型支持的档位；给出档位名直接切换。",
		},
		Kind: KindPanel,
	},
	{
		Name:    "mode",
		Usage:   "/mode [plan|build|edit|yolo|guarded]",
		Summary: "查看或切换当前权限模式。",
		Details: []string{
			"不带参数时显示当前模式；给出模式名直接切换。",
			"可切换的模式：plan、build、edit、yolo、guarded。",
		},
		Kind: KindPanel,
	},
	{
		Name:    "skills",
		Usage:   "/skills",
		Summary: "查看已加载的技能。",
		Kind:    KindLocal,
	},
	{
		Name:     "settings",
		Usage:    "/settings",
		Summary:  "打开设置。",
		Kind:     KindPanel,
		Surfaces: []Surface{SurfaceDesktop},
	},
	{
		Name:    "side",
		Aliases: []string{"btw"},
		Usage:   "/side [问题]",
		Summary: "开一段辅助对话（继承当前历史）。",
		Details: []string{
			"裸命令只打开空的辅助对话页；带文字参数时直接在该页提问。",
			"/btw 是 /side 的别名。",
		},
		Kind:     KindPanel,
		Surfaces: []Surface{SurfaceDesktop},
	},
	{
		Name:    "init",
		Usage:   "/init [notes]",
		Summary: "创建或更新工作区的 AGENTS.md。",
		Details: []string{
			"跑一个普通轮次检查当前工作区，创建或更新 AGENTS.md。",
			"已存在时应编辑而不是覆盖；目标是工作区根目录，不是用户级 AGENTS.md。",
		},
		Kind: KindPrompt,
	},
	{
		Name:    "agents",
		Usage:   "/agents",
		Summary: "查看子智能体的运行实例。",
		Details: []string{
			"列出由本会话派生的子智能体及其状态、步数与最近使用的工具。",
		},
		Kind:     KindLocal,
		Surfaces: []Surface{SurfaceCLI},
	},
	{
		Name:    "plan",
		Usage:   "/plan",
		Summary: "查看当前实施方案与权限申请。",
		Details: []string{
			"显示计划模式下的方案正文、状态与申请的权限项。",
		},
		Kind:     KindLocal,
		Surfaces: []Surface{SurfaceCLI},
	},
	{
		Name:    "approve",
		Usage:   "/approve",
		Summary: "批准当前的实施方案。",
		Details: []string{
			"批准后模型才可以开始执行修改操作。",
		},
		Kind:     KindLocal,
		Surfaces: []Surface{SurfaceCLI},
	},
	{
		Name:    "cron",
		Usage:   "/cron [run|pause|del|history] [id]",
		Summary: "查看与管理定时/延迟任务。",
		Details: []string{
			"裸命令列出当前工作区的任务。",
			"run <id> 立即运行；pause <id> 暂停或恢复；del <id> 删除；history <id> 查看运行历史。",
		},
		Kind:     KindLocal,
		Surfaces: []Surface{SurfaceCLI},
	},
	{
		Name:    "offpeak",
		Usage:   "/offpeak [run|cancel] [id]",
		Summary: "查看与消费闲时/低峰计算队列。",
		Details: []string{
			"裸命令列出排队的闲时任务。",
			"run 立即消费下一个任务；cancel <id> 取消指定任务。",
		},
		Kind:     KindLocal,
		Surfaces: []Surface{SurfaceCLI},
	},
	{
		Name:    "import",
		Usage:   "/import",
		Summary: "从原生 ZCode 目录导入记忆与任务。",
		Details: []string{
			"只读检测 ~/.zcode，然后全量导入记忆与任务（不做逐项勾选）。",
		},
		Kind:     KindLocal,
		Surfaces: []Surface{SurfaceCLI},
	},
	{
		Name:    "skill",
		Usage:   "/skill [<skill-name> [task]]",
		Summary: "列出技能，或强制下一次提示词加载某个技能。",
		Details: []string{
			"不带技能名时列出当前工作区可发现的技能。",
			"带技能名时会重写下一次提示词，要求先调用 Skill 工具加载该技能。",
		},
		Kind: KindPrompt,
	},
}

// catalogIndex 是名字与别名到下标的反查表，包初始化时建一次。
var catalogIndex = func() map[string]int {
	idx := make(map[string]int, len(catalog)*2)
	for i, e := range catalog {
		idx[lowerASCII(e.Name)] = i
		for _, a := range e.Aliases {
			if _, exists := idx[lowerASCII(a)]; exists {
				continue // 主名优先，别名不覆盖已有条目
			}
			idx[lowerASCII(a)] = i
		}
	}
	return idx
}()

// Catalog 返回内置命令目录的副本，按 /help 展示顺序排列。
//
// 返回副本而不是内部切片：调用方（UI、Web、测试）可能排序或过滤，
// 直接暴露内部切片会让一次疏忽改写全局状态。
func Catalog() []Entry {
	out := make([]Entry, len(catalog))
	copy(out, catalog)
	return out
}

// Lookup 按名字或别名查找一条命令。名字可带前导斜杠，大小写不敏感。
func Lookup(name string) (Entry, bool) {
	i, ok := catalogIndex[lowerASCII(trimSlash(name))]
	if !ok {
		return Entry{}, false
	}
	return catalog[i], true
}

// Names 返回当前门控下可见命令的带斜杠名字，按目录顺序。
//
// 与 Available 同源同序：需要名字的地方用它，需要完整条目（usage 等）用 Available。
func Names(g Gate) []string {
	entries := Available(g)
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, "/"+e.Name)
	}
	return out
}

// Available 按门控开关过滤出当前可用的可见命令。
func Available(g Gate) []Entry {
	out := make([]Entry, 0, len(catalog))
	for _, e := range catalog {
		if e.Hidden || !e.Available(g) {
			continue
		}
		out = append(out, e)
	}
	return out
}

// AllNames 返回全部命令名（含隐藏项），用于诊断与测试。
func AllNames() []string {
	out := make([]string, 0, len(catalog))
	for _, e := range catalog {
		out = append(out, e.Name)
	}
	sort.Strings(out)
	return out
}
