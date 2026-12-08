package buddy

// persona_schedule_test.go：画像蒸馏的节流。
//
// 蒸馏要读记忆库 + 一次模型调用，不能每轮都跑：那既浪费调用，也会因为模型
// 的非确定性让 USER.md 每轮都变，进而让系统提示词前缀缓存持续失效。

import (
	"context"
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/config"
	memstore "liyp.cc/cofellow/internal/memory/store"
)

func TestShouldDistillPersona_FirstRunAllowed(t *testing.T) {
	dir := t.TempDir()
	if !shouldDistillPersona(dir, time.Now()) {
		t.Fatal("first run with no state should be allowed")
	}
}

func TestShouldDistillPersona_ThrottlesAfterSuccess(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	markPersonaDistill(dir, true, now)

	if shouldDistillPersona(dir, now.Add(time.Minute)) {
		t.Fatalf("must wait %v after a successful distillation", personaMinInterval)
	}
	if !shouldDistillPersona(dir, now.Add(personaMinInterval+time.Minute)) {
		t.Fatalf("should be allowed after %v", personaMinInterval)
	}
}

func TestShouldDistillPersona_DebouncesFailure(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	markPersonaDistill(dir, false, now)

	if shouldDistillPersona(dir, now.Add(30*time.Second)) {
		t.Fatalf("must debounce failures for %v", personaDebounce)
	}
	if !shouldDistillPersona(dir, now.Add(personaDebounce+time.Second)) {
		t.Fatal("should retry after the debounce window")
	}
}

// DistillIfNeeded 在节流窗口内必须完全跳过：连模型都不该调用。
func TestDistillIfNeeded_SkipsWithinThrottleWindow(t *testing.T) {
	env := newTestEnv(t)
	profile, err := env.svc.Create(context.Background(), CreateInput{DisplayName: "小O"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	home := OpenHome(profile.ID)
	if err := home.Ensure("小O"); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	st, err := memstore.NewMemoryStore(config.ProjectMemoryDir(memstore.ComputeProjectHash(home.Workspace)))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	if err := st.SaveMemory(&memstore.MemoryEntry{Name: "u", Type: memstore.TypeUser, Content: "用中文"}); err != nil {
		t.Fatalf("save: %v", err)
	}

	// 刚成功蒸馏过：窗口内应当直接跳过，模型不被调用。
	markPersonaDistill(home.Root, true, time.Now())

	called := false
	d := NewPersonaDistiller(home, st, &stubPersonaWriter{out: "## 新\n- x"})
	d.onModelCall = func() { called = true }

	ok, err := d.DistillIfNeeded(context.Background())
	if err != nil {
		t.Fatalf("DistillIfNeeded: %v", err)
	}
	if ok || called {
		t.Fatal("throttled distillation must skip entirely")
	}
}

// 首次运行（无状态）应当放行。
func TestDistillIfNeeded_FirstRunProceeds(t *testing.T) {
	env := newTestEnv(t)
	profile, err := env.svc.Create(context.Background(), CreateInput{DisplayName: "小O"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	home := OpenHome(profile.ID)
	if err := home.Ensure("小O"); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	st, err := memstore.NewMemoryStore(config.ProjectMemoryDir(memstore.ComputeProjectHash(home.Workspace)))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	if err := st.SaveMemory(&memstore.MemoryEntry{Name: "u", Type: memstore.TypeUser, Content: "用中文"}); err != nil {
		t.Fatalf("save: %v", err)
	}

	d := NewPersonaDistiller(home, st, &stubPersonaWriter{out: "## 沟通\n- 使用中文"})
	ok, err := d.DistillIfNeeded(context.Background())
	if err != nil {
		t.Fatalf("DistillIfNeeded: %v", err)
	}
	if !ok {
		t.Fatal("first run should distill")
	}
	if got, _ := home.UserProfile(); !strings.Contains(got, "使用中文") {
		t.Fatalf("profile not written:\n%s", got)
	}
}
