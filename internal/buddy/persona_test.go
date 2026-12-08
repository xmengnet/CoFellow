package buddy

// persona_test.go：把 user 类记忆蒸馏成常驻画像。
//
// 为什么需要：user 类记忆（「用中文」「基于 MyGo」）只能靠每轮 selector
// 碰运气选中；选不中就等于伙伴不知道。而 USER.md 是每轮必注入的常驻槽位，
// 天然该装这些。实测小O 有 4 条 user 记忆、USER.md 却是 0 字节。
//
// 契约（都从「不能伤害用户数据」推出来）：
//   - 只吸收 user / feedback，不动 project / reference（后者是任务背景，不该进画像）；
//   - 用户手写的内容必须保留，蒸馏只负责「追加/刷新自动生成的段」；
//   - 模型失败时不动原文件；
//   - 输出有上限，超了要压缩而不是无限增长。

import (
	"context"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/config"
	memstore "liyp.cc/cofellow/internal/memory/store"
)

// ---- 候选筛选 ----

func TestSelectPersonaCandidates_OnlyUserAndFeedback(t *testing.T) {
	entries := []*memstore.MemoryEntry{
		{Name: "a", Type: memstore.TypeUser, Content: "用户偏好中文"},
		{Name: "b", Type: memstore.TypeFeedback, Content: "不要用 emoji"},
		{Name: "c", Type: memstore.TypeProject, Content: "CoFellow 正在改记忆系统"},
		{Name: "d", Type: memstore.TypeReference, Content: "https://example.com"},
	}

	got := selectPersonaCandidates(entries)
	if len(got) != 2 {
		t.Fatalf("want 2 candidates (user+feedback), got %d: %+v", len(got), got)
	}
	for _, e := range got {
		if e.Type != memstore.TypeUser && e.Type != memstore.TypeFeedback {
			t.Errorf("unexpected type %q in persona candidates", e.Type)
		}
	}
}

// ---- 合并策略：保留用户手写内容 ----

func TestMergePersona_PreservesHandwrittenSection(t *testing.T) {
	// 用户在「## 我自己的笔记」下手写过内容，蒸馏不得抹掉。
	existing := "## 我自己的笔记\n\n我讨厌被称呼为「您」。\n"
	generated := "## 沟通偏好\n\n- 使用中文\n"

	got := mergePersona(existing, generated)

	if !strings.Contains(got, "我讨厌被称呼为「您」") {
		t.Fatalf("handwritten content was lost:\n%s", got)
	}
	if !strings.Contains(got, "使用中文") {
		t.Fatalf("generated content missing:\n%s", got)
	}
}

// 重复蒸馏必须幂等：不能每次都在文件末尾再追加一段。
func TestMergePersona_IsIdempotent(t *testing.T) {
	generated := "## 沟通偏好\n\n- 使用中文\n"
	first := mergePersona("", generated)
	second := mergePersona(first, generated)

	if first != second {
		t.Fatalf("merge is not idempotent:\nfirst:\n%s\nsecond:\n%s", first, second)
	}
}

// 重新蒸馏出新内容时，旧的自动段要被替换而不是累积。
func TestMergePersona_ReplacesStaleGeneratedSection(t *testing.T) {
	first := mergePersona("", "## 沟通偏好\n\n- 使用中文\n")
	second := mergePersona(first, "## 沟通偏好\n\n- 使用中文\n- 回答简短\n")

	if strings.Count(second, "## 沟通偏好") != 1 {
		t.Fatalf("generated section duplicated:\n%s", second)
	}
	if !strings.Contains(second, "回答简短") {
		t.Errorf("new fact missing:\n%s", second)
	}
}

// ---- 预算 ----

func TestFitPersonaToBudget_TruncatesWithNotice(t *testing.T) {
	huge := strings.Repeat("用户偏好非常长的描述。", 2000)
	got := fitPersonaToBudget(huge)

	if len([]rune(got)) > userProfilePromptBudgetRunes+200 {
		t.Fatalf("persona not bounded: %d runes", len([]rune(got)))
	}
	if !strings.Contains(got, "截断") {
		t.Error("truncated persona must say so")
	}
}

func TestFitPersonaToBudget_KeepsSmall(t *testing.T) {
	small := "用户使用中文交流。"
	if got := fitPersonaToBudget(small); got != small {
		t.Fatalf("small persona should pass through, got %q", got)
	}
}

// ---- 端到端：写盘 ----

type stubPersonaWriter struct {
	out string
	err error
}

func (s *stubPersonaWriter) WritePersona(ctx context.Context, input PersonaInput) (string, error) {
	if s.err != nil {
		return "", s.err
	}
	return s.out, nil
}

func TestDistillPersona_WritesUserProfile(t *testing.T) {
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
	for i, e := range []*memstore.MemoryEntry{
		{Name: "prefers-chinese", Title: "用中文", Description: "用户使用中文", Type: memstore.TypeUser, Content: "用户使用中文交流。"},
		{Name: "uses-mygo", Title: "MyGo", Description: "基于 MyGo", Type: memstore.TypeUser, Content: "用户基于 MyGo 开发桌面应用。"},
	} {
		e.Content += itoaTest(i)
		if err := st.SaveMemory(e); err != nil {
			t.Fatalf("save: %v", err)
		}
	}

	d := NewPersonaDistiller(home, st, &stubPersonaWriter{out: "## 沟通与背景\n\n- 使用中文交流\n- 基于 MyGo 开发"})
	ok, err := d.Distill(context.Background())
	if err != nil {
		t.Fatalf("Distill: %v", err)
	}
	if !ok {
		t.Fatal("expected persona to be written")
	}

	got, err := home.UserProfile()
	if err != nil {
		t.Fatalf("read profile: %v", err)
	}
	if !strings.Contains(got, "使用中文交流") {
		t.Fatalf("profile not written:\n%s", got)
	}
}

// 模型失败必须不动原文件：画像坏了比画像旧严重得多。
func TestDistillPersona_ModelFailureLeavesFileUntouched(t *testing.T) {
	env := newTestEnv(t)
	profile, err := env.svc.Create(context.Background(), CreateInput{DisplayName: "小O"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	home := OpenHome(profile.ID)
	if err := home.Ensure("小O"); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	original := "## 我手写的\n\n不要奉承我。\n"
	if err := home.WriteUserProfile(original); err != nil {
		t.Fatalf("write: %v", err)
	}

	st, err := memstore.NewMemoryStore(config.ProjectMemoryDir(memstore.ComputeProjectHash(home.Workspace)))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	if err := st.SaveMemory(&memstore.MemoryEntry{Name: "a", Type: memstore.TypeUser, Content: "x"}); err != nil {
		t.Fatalf("save: %v", err)
	}

	d := NewPersonaDistiller(home, st, &stubPersonaWriter{err: errPersonaBoom{}})
	if _, err := d.Distill(context.Background()); err == nil {
		t.Fatal("expected error to surface")
	}

	got, _ := home.UserProfile()
	if got != original {
		t.Fatalf("file must be untouched on failure, got:\n%s", got)
	}
}

// 没有可吸收的记忆时不应该白跑一次模型调用、也不该覆盖文件。
func TestDistillPersona_NoCandidatesSkips(t *testing.T) {
	env := newTestEnv(t)
	profile, err := env.svc.Create(context.Background(), CreateInput{DisplayName: "小O"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	home := OpenHome(profile.ID)
	_ = home.Ensure("小O")

	st, err := memstore.NewMemoryStore(config.ProjectMemoryDir(memstore.ComputeProjectHash(home.Workspace)))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	// 只有 project 类：不该进画像。
	if err := st.SaveMemory(&memstore.MemoryEntry{Name: "p", Type: memstore.TypeProject, Content: "x"}); err != nil {
		t.Fatalf("save: %v", err)
	}

	called := false
	d := NewPersonaDistiller(home, st, &stubPersonaWriter{out: "x"})
	d.onModelCall = func() { called = true }
	ok, err := d.Distill(context.Background())
	if err != nil {
		t.Fatalf("Distill: %v", err)
	}
	if ok || called {
		t.Fatal("must not call the model when there are no user/feedback memories")
	}
}

type errPersonaBoom struct{}

func (errPersonaBoom) Error() string { return "boom" }

func itoaTest(i int) string {
	return string(rune('a' + i))
}


func TestStripCodeFence(t *testing.T) {
	cases := map[string]string{
		"## A\n- x":                   "## A\n- x",
		"```markdown\n## A\n- x\n```": "## A\n- x",
		"```\n## A\n```":              "## A",
	}
	for in, want := range cases {
		if got := stripCodeFence(in); got != want {
			t.Errorf("stripCodeFence(%q) = %q, want %q", in, got, want)
		}
	}
}
