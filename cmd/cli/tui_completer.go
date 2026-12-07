package main

import (
	"os"
	"sort"

	"liyp.cc/cofellow/internal/agent"
	"liyp.cc/cofellow/internal/command"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/tui"
)

// 给 TUI 补全浮层提供候选。
//
// 候选来源三处，与桌面端同构：
//   - `/` → internal/command 的权威目录（再加自定义命令 commands/*.md）；
//   - `$` → 技能注册表；
//   - `@` → 工作区文件（浅层扫描）。
//
// 这里不重复实现匹配逻辑：过滤统一走 tui.MatchPrefix，
// 保证「同一个前缀在补全列表里的排序」是单一实现。

// newTUICompleter 装配补全来源。
func newTUICompleter(rt *agent.Runtime) tui.Completer {
	// 工作区取当前目录：TUI 是在项目目录里启动的，补全的也是这里的文件。
	cwd, _ := os.Getwd()
	return &tui.FuncCompleter{
		Slash: func(prefix string, limit int) []tui.Completion {
			return slashCompletions(rt, prefix, limit)
		},
		Skill: func(prefix string, limit int) []tui.Completion {
			return skillCompletions(rt, prefix, limit)
		},
		File: func(prefix string, limit int) []tui.Completion {
			return tui.ListFiles(cwd, prefix, limit)
		},
	}
}

// slashCompletions 汇总内置命令与自定义命令。
//
// 内置目录是唯一权威来源：桌面端菜单、CLI 的 --help、Web 的 /api/commands
// 与这里的补全都读同一份，新增命令不需要在多处登记。
func slashCompletions(rt *agent.Runtime, prefix string, limit int) []tui.Completion {
	var out []tui.Completion
	for _, e := range command.Available(command.Gate{Surface: command.SurfaceCLI}) {
		out = append(out, tui.Completion{
			Insert: e.Name,
			Label:  e.Name,
			Hint:   e.Summary,
			Kind:   tui.CompleteSlash,
		})
	}

	// 自定义命令：与桌面端同一套发现规则（项目级优先于用户级）。
	cwd, _ := os.Getwd()
	dirs := command.CustomDirs(cwd, cwd, config.AppHome())
	for _, c := range command.LoadCustom(dirs) {
		out = append(out, tui.Completion{
			Insert: c.Name,
			Label:  c.Name,
			Hint:   c.Description,
			Kind:   tui.CompleteSlash,
		})
	}

	// 按名字去重：同一个命令可能既是内置又在自定义目录里被忽略过，
	// 这里再兜一次，避免候选里出现两行同名。
	seen := make(map[string]bool, len(out))
	unique := out[:0]
	for _, c := range out {
		if seen[c.Label] {
			continue
		}
		seen[c.Label] = true
		unique = append(unique, c)
	}
	return tui.MatchPrefix(unique, prefix, limit)
}

// skillCompletions 列出已启用技能。
func skillCompletions(rt *agent.Runtime, prefix string, limit int) []tui.Completion {
	if rt == nil {
		return nil
	}
	list := rt.SkillRegistry().List()
	out := make([]tui.Completion, 0, len(list))
	for _, s := range list {
		out = append(out, tui.Completion{
			Insert: s.Name,
			Label:  s.Name,
			Hint:   s.Description,
			Kind:   tui.CompleteSkill,
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Label < out[j].Label })
	return tui.MatchPrefix(out, prefix, limit)
}
