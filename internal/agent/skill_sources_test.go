package agent

import (
	"path/filepath"
	"testing"

	"liyp.cc/cofellow/internal/skills"
)

// TestSkillSourcesFor_PriorityOrder 钉住统一扫描顺序：
// 用户级 > 项目级（与原版 ZCode 对齐）：
// 用户 .cofellow > 用户 .agents > 执行目录 > 项目主目录，且每级内部 .cofellow 优先于 .agents。
func TestSkillSourcesFor_PriorityOrder(t *testing.T) {
	root := t.TempDir()
	worktree := filepath.Join(root, "worktree")
	repo := filepath.Join(root, "repo")
	appHome := filepath.Join(root, "apphome")
	userHome := filepath.Join(root, "home")

	got := skillSourcesFor(worktree, repo, appHome, userHome)
	want := []skills.SourceDir{
		{Path: filepath.Join(appHome, "skills"), Source: skills.SourceUserCofellow},
		{Path: filepath.Join(userHome, ".agents", "skills"), Source: skills.SourceUserAgents},
		{Path: filepath.Join(worktree, ".cofellow", "skills"), Source: skills.SourceProjectCofellow},
		{Path: filepath.Join(worktree, ".agents", "skills"), Source: skills.SourceProjectAgents},
		{Path: filepath.Join(repo, ".cofellow", "skills"), Source: skills.SourceProjectCofellow},
		{Path: filepath.Join(repo, ".agents", "skills"), Source: skills.SourceProjectAgents},
	}

	if len(got) != len(want) {
		t.Fatalf("sources = %+v, want %d entries", got, len(want))
	}
	for i := range want {
		if filepath.Clean(got[i].Path) != filepath.Clean(want[i].Path) || got[i].Source != want[i].Source {
			t.Fatalf("sources[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

// TestSkillSourcesFor_SameDirDeduplicates 普通任务 executionDir == projectRoot 时
// 项目目录只出现一次，避免同一目录扫两遍并制造无意义的覆盖记录。
func TestSkillSourcesFor_SameDirDeduplicates(t *testing.T) {
	root := t.TempDir()
	workspace := filepath.Join(root, "workspace")
	appHome := filepath.Join(root, "apphome")
	userHome := filepath.Join(root, "home")

	got := skillSourcesFor(workspace, workspace, appHome, userHome)
	if len(got) != 4 {
		t.Fatalf("sources = %+v, want 4 entries (2 project + 2 user)", got)
	}
	seen := map[string]bool{}
	for _, src := range got {
		key := filepath.Clean(src.Path)
		if seen[key] {
			t.Fatalf("duplicate source path: %s", key)
		}
		seen[key] = true
	}
}
