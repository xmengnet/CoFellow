package ui

import (
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/plugin"
)

// TestSlashCandidatesNotTruncatedToSix 覆盖 `/` 菜单硬截断的回归：
// 旧实现最多 6 条，内置命令占 5 条后只能看到 1 个技能；现在必须能看到全部技能。
func TestSlashCandidatesNotTruncatedToSix(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.SkillCatalog = func() []SkillItem {
		var items []SkillItem
		for _, name := range []string{"alpha", "beta", "gamma", "delta", "epsilon", "zeta"} {
			items = append(items, SkillItem{Name: name, Description: name + " skill"})
		}
		return items
	}

	cands := app.slashCandidates()
	// 7 个内置（含 /side、/btw）+ 6 个技能 = 13，全部应可见（上限 24 不触发）。
	want := len(builtinSlashCommands) + 6
	if len(cands) != want {
		t.Fatalf("expected %d candidates (%d builtin + 6 skills), got %d: %+v",
			want, len(builtinSlashCommands), len(cands), candNames(cands))
	}
	for _, want := range []string{"zeta", "epsilon"} {
		if !containsCandidate(cands, want) {
			t.Errorf("skill %q missing from slash candidates: %+v", want, candNames(cands))
		}
	}
}

// TestSlashCandidatesIncludePluginCommands 覆盖插件命令进入 `/` 菜单：
// 插件命令应带 `<plugin>:<command>` 名字与「插件」分类，且排在内置命令之后、技能之前。
func TestSlashCandidatesIncludePluginCommands(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.PluginCommandCatalog = func() []plugin.ProjectedCommand {
		return []plugin.ProjectedCommand{{
			Name:        "run",
			FullName:    "ralph-loop:run",
			Description: "Start the loop",
			Prompt:      "Run with: $ARGUMENTS",
		}}
	}
	app.SkillCatalog = func() []SkillItem {
		return []SkillItem{{Name: "review", Description: "review code"}}
	}

	cands := app.slashCandidates()
	if !containsCandidate(cands, "ralph-loop:run") {
		t.Fatalf("plugin command missing: %+v", candNames(cands))
	}
	// 顺序：内置 → 插件 → 技能（技能恒排在插件命令之后）。
	pluginIdx := candidateIndex(cands, "ralph-loop:run")
	skillIdx := candidateIndex(cands, "review")
	if pluginIdx > skillIdx {
		t.Errorf("plugin command should precede skills: plugin=%d skill=%d", pluginIdx, skillIdx)
	}
	if cands[pluginIdx].IsPluginCommand != true {
		t.Error("plugin command candidate must be tagged IsPluginCommand")
	}
}

// TestResolvePluginSlashCommandExpandsPrompt 覆盖插件命令的发送展开路径。
func TestResolvePluginSlashCommandExpandsPrompt(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.PluginCommandCatalog = func() []plugin.ProjectedCommand {
		return []plugin.ProjectedCommand{{
			Name:     "run",
			FullName: "ralph-loop:run",
			Prompt:   "Execute the loop with: $ARGUMENTS",
		}}
	}

	handled, expanded := app.resolveSlashPrompt("/ralph-loop:run fix the bug")
	if !handled {
		t.Fatalf("plugin command not handled")
	}
	if !strings.Contains(expanded, "Execute the loop with: fix the bug") {
		t.Fatalf("$ARGUMENTS not expanded: %q", expanded)
	}

	// 未知命令仍应回落到普通文本发送路径（handled=false）。
	handled, _ = app.resolveSlashPrompt("/no-such-plugin-cmd")
	if handled {
		t.Fatal("unknown command must not be consumed")
	}
}

// TestInvalidateSkillsCacheClearsPluginCommands 覆盖缓存失效：
// 插件安装/启停后必须让 `/` 菜单重新拉取插件命令，否则新装命令永远不出现。
func TestInvalidateSkillsCacheClearsPluginCommands(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	calls := 0
	app.PluginCommandCatalog = func() []plugin.ProjectedCommand {
		calls++
		if calls == 1 {
			return nil
		}
		return []plugin.ProjectedCommand{{Name: "run", FullName: "p:run", Prompt: "x"}}
	}

	// 第一次调用：空结果也要缓存，避免每帧回调宿主。
	if cands := app.pluginSlashCatalog(); len(cands) != 0 {
		t.Fatalf("expected empty plugin catalog, got %+v", cands)
	}
	// 缓存命中：不再调用宿主。
	if cands := app.pluginSlashCatalog(); len(cands) != 0 {
		t.Fatalf("expected cached empty catalog, got %+v", cands)
	}
	if calls != 1 {
		t.Fatalf("host callback should be cached, got %d calls", calls)
	}

	app.InvalidateSkillsCache()
	if cands := app.pluginSlashCatalog(); len(cands) != 1 || cands[0].Name != "p:run" {
		t.Fatalf("expected refreshed plugin command after invalidation, got %+v", cands)
	}
}

func candNames(cands []slashCandidate) []string {
	out := make([]string, 0, len(cands))
	for _, c := range cands {
		out = append(out, c.Name)
	}
	return out
}

func containsCandidate(cands []slashCandidate, name string) bool {
	return candidateIndex(cands, name) >= 0
}

func candidateIndex(cands []slashCandidate, name string) int {
	for i, c := range cands {
		if c.Name == name {
			return i
		}
	}
	return -1
}
