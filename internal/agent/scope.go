package agent

import (
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/hooks"
	"liyp.cc/cofellow/internal/memory/store"
	"liyp.cc/cofellow/internal/skills"
	"liyp.cc/cofellow/internal/tools"
)

// sessionScope 是一个会话执行时需要的**工作区相关快照**。
//
// 为什么单独抽出来：这些字段都取决于「执行目录 + 项目主目录」，以前分散在
// NewSessionRunner 与 automation_runner 里各自装配，稍不留神就有一处漏了
// 按会话取值（2026-12-10 的串项目事故正是这样来的）。集中到一个构造函数后，
// 「新会话/后台轮/子代理」共用同一条装配口径。
//
// 它不是缓存：每次构造 runner 时取一次快照，避免把可变状态跨轮共享。
// 后续阶段（插件池、MCP lease）会在此基础上增加按 scopeKey 的缓存。
type sessionScope struct {
	SessionID     string
	WorkspacePath string // 执行目录（worktree 会话 = worktree cwd，已转绝对路径）
	ProjectRoot   string // 项目主目录（记忆、项目设置、插件/MCP 作用域）

	MemoryDir string

	ProjectInstructions     string
	ProjectInstructionsPath string

	// SkillsPrompt 是本项目可见的技能清单（用户级 + 项目级 + 本项目插件）。
	SkillsPrompt string

	// Hooks 是本项目的用户 hooks + 项目级插件 hooks 执行器。
	Hooks *hooks.Runner

	// Registry 是基础工具 + 本执行目录的插件工具快照。
	Registry *tools.Registry
}

// buildSessionScope 按会话自己的执行目录与项目根装配一份快照。
//
// toolRoot 必须是规范化后的执行目录；projectRoot 是项目主目录
// （worktree 会话下为源仓库，普通任务与执行目录相同）。
func (r *Runtime) buildSessionScope(sessionID, toolRoot, projectRoot string) *sessionScope {
	memoryDir := ""
	if r.memoryEnabledValue() {
		memoryDir = config.ProjectMemoryDir(store.ComputeProjectHash(projectRoot))
	}
	projectInstructions, projectInstructionsPath := config.LoadProjectInstructions(toolRoot)
	skillReg := r.skillsRegistryFor(toolRoot, projectRoot)
	registry := r.registryForWorkspace(sessionID, toolRoot, projectRoot)
	// Skill 工具也必须按会话的工作区解析：只换提示词不换工具，会出现
	// 「提示词列 A 的技能、Skill 工具从 B 加载」的分裂。
	if r.skillTool != nil && registry != nil {
		registry = registry.With(skills.NewSkillTool(skillReg))
	}
	return &sessionScope{
		SessionID:               sessionID,
		WorkspacePath:           toolRoot,
		ProjectRoot:             projectRoot,
		MemoryDir:               memoryDir,
		ProjectInstructions:     projectInstructions,
		ProjectInstructionsPath: projectInstructionsPath,
		SkillsPrompt:            skillReg.FormatSkillsPromptExcluding(r.disabledSkillsForBuiltinTools()),
		Hooks:                   hooks.NewRunner(r.hooksConfigFor(projectRoot)),
		Registry:                registry,
	}
}
