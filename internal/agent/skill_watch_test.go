package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/skills"
)

func writeSkillFile(t *testing.T, root, name, description string) {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir skill: %v", err)
	}
	content := "---\nname: " + name + "\ndescription: " + description + "\n---\n\n# " + name + "\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(content), 0o644); err != nil {
		t.Fatalf("write skill: %v", err)
	}
}

func TestSkillSourcesFingerprint_DetectsAddAndEdit(t *testing.T) {
	root := t.TempDir()
	sources := []skills.SourceDir{{Path: root, Source: skills.SourceUserCofellow}}

	if got := skillSourcesFingerprint(sources); got != skillSourcesFingerprint(sources) {
		t.Fatal("fingerprint must be stable when nothing changes")
	}
	empty := skillSourcesFingerprint(sources)

	writeSkillFile(t, root, "alpha", "first")
	added := skillSourcesFingerprint(sources)
	if added == empty {
		t.Fatal("adding a skill must change the fingerprint")
	}

	// 同一秒内改写时 mtime 可能完全相同，显式把修改时间推后一秒。
	writeSkillFile(t, root, "alpha", "second version")
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(filepath.Join(root, "alpha", "SKILL.md"), future, future); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	edited := skillSourcesFingerprint(sources)
	if edited == added {
		t.Fatal("editing SKILL.md must change the fingerprint")
	}

	if err := os.RemoveAll(filepath.Join(root, "alpha")); err != nil {
		t.Fatalf("remove skill: %v", err)
	}
	if got := skillSourcesFingerprint(sources); got != empty {
		t.Fatalf("removing the skill must restore the empty fingerprint, got %q", got)
	}
}

// TestWatchSkills_ReloadsAndNotifies 验证「新建 SKILL.md → 自动进入注册表」的链路，
// 这是技能生成器产出的技能能否立刻可用的关键。
func TestWatchSkills_ReloadsAndNotifies(t *testing.T) {
	root := t.TempDir()
	writeSkillFile(t, root, "alpha", "base skill")

	rt := &Runtime{}
	rt.setSkillSources([]skills.SourceDir{{Path: root, Source: skills.SourceUserCofellow}})
	rt.ReloadSkills()
	if _, ok := rt.SkillRegistry().Get("alpha"); !ok {
		t.Fatal("alpha must be registered before watching")
	}

	notified := make(chan struct{}, 1)
	rt.SetOnSkillsChanged(func() {
		select {
		case notified <- struct{}{}:
		default:
		}
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rt.WatchSkills(ctx, 20*time.Millisecond)
	// 等监听协程拍下初始指纹，再制造变化。
	time.Sleep(60 * time.Millisecond)

	writeSkillFile(t, root, "beta", "created after watching")

	select {
	case <-notified:
	case <-time.After(2 * time.Second):
		t.Fatal("watcher did not notify after SKILL.md was created")
	}
	if _, ok := rt.SkillRegistry().Get("beta"); !ok {
		t.Fatal("newly created skill must be registered after reload")
	}
}
