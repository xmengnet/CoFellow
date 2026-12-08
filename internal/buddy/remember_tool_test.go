package buddy

// remember_tool_test.go：伙伴主动记忆。
//
// 为什么需要：伙伴有 SaveBuddySkill（能自己存技能），却没有任何记忆工具 ——
// 用户在对话里说「记住我不喜欢奉承」，它只能回「好的」，然后依赖异步提炼
// 的运气。这个不对称是功能缺失，不是设计取舍。
//
// 设计上只做一个工具而不是照搬 lobehub 的 9 个 API：伙伴的场景是「聊天」，
// 不是「管理记忆库」。一个 remember 覆盖显式记忆需求即可，其余交给后台提炼。
//
// 契约（都从「不搞乱用户的记忆库」推出来）：
//   - 只写 user / feedback / reference（project 属于项目，不该由伙伴对话决定）；
//   - 同名 slug 覆盖而不是新增（避免同义反复堆条目）；
//   - 写进伙伴自己的记忆桶，不串到别的伙伴或项目。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/config"
	memstore "liyp.cc/cofellow/internal/memory/store"
)

func newRememberTool(t *testing.T, buddyID string) *rememberTool {
	t.Helper()
	home := OpenHome(buddyID)
	if err := home.Ensure("测试伙伴"); err != nil {
		t.Fatalf("ensure home: %v", err)
	}
	st, err := memstore.NewMemoryStore(config.ProjectMemoryDir(memstore.ComputeProjectHash(home.Workspace)))
	if err != nil {
		t.Fatalf("memory store: %v", err)
	}
	return &rememberTool{home: home, store: st}
}

func TestRememberTool_WritesMemoryIntoBuddyBucket(t *testing.T) {
	tool := newRememberTool(t, "buddy_remember_test")

	out, err := tool.Execute(context.Background(), json.RawMessage(`{
		"fact": "用户不喜欢被称呼为「您」，也不喜欢奉承式开场",
		"title": "称呼与语气偏好",
		"type": "user"
	}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "remembered") {
		t.Fatalf("unexpected output: %s", out)
	}

	files, err := tool.store.ListFiles()
	if err != nil {
		t.Fatalf("ListFiles: %v", err)
	}
	if len(files) != 1 {
		t.Fatalf("want 1 memory, got %d", len(files))
	}
	if files[0].Type != memstore.TypeUser {
		t.Fatalf("type = %q, want user", files[0].Type)
	}
	entry, err := tool.store.LoadMemory(files[0].Filename)
	if err != nil {
		t.Fatalf("LoadMemory: %v", err)
	}
	if !strings.Contains(entry.Content, "不喜欢奉承") {
		t.Fatalf("content missing: %s", entry.Content)
	}
}

// project 类不该由伙伴对话决定：那是项目记忆的事。
func TestRememberTool_RejectsProjectType(t *testing.T) {
	tool := newRememberTool(t, "buddy_remember_project")

	_, err := tool.Execute(context.Background(), json.RawMessage(`{
		"fact": "CoFellow 正在改记忆系统",
		"title": "项目进展",
		"type": "project"
	}`))
	if err == nil {
		t.Fatal("project type must be rejected; project facts belong to project memory")
	}
}

// 同义反复不应该堆成多条：给了 slug 就覆盖。
func TestRememberTool_SameSlugOverwrites(t *testing.T) {
	tool := newRememberTool(t, "buddy_remember_overwrite")

	for _, fact := range []string{"用户喜欢简洁回答", "用户喜欢简洁回答，且不要用 emoji"} {
		body, _ := json.Marshal(map[string]string{
			"fact": fact, "title": "回答风格", "type": "user", "slug": "answer-style",
		})
		if _, err := tool.Execute(context.Background(), body); err != nil {
			t.Fatalf("Execute: %v", err)
		}
	}

	files, err := tool.store.ListFiles()
	if err != nil {
		t.Fatalf("ListFiles: %v", err)
	}
	if len(files) != 1 {
		t.Fatalf("same slug must overwrite, got %d memories", len(files))
	}
	entry, _ := tool.store.LoadMemory(files[0].Filename)
	if !strings.Contains(entry.Content, "不要用 emoji") {
		t.Fatalf("newer content should win: %s", entry.Content)
	}
}

// 空事实必须拒绝：写进去只会是空壳，还占一行索引。
func TestRememberTool_RejectsEmptyFact(t *testing.T) {
	tool := newRememberTool(t, "buddy_remember_empty")
	if _, err := tool.Execute(context.Background(), json.RawMessage(`{"fact":"   ","type":"user"}`)); err == nil {
		t.Fatal("empty fact must be rejected")
	}
}

func TestRememberTool_DefaultsToUserType(t *testing.T) {
	tool := newRememberTool(t, "buddy_remember_default")
	if _, err := tool.Execute(context.Background(), json.RawMessage(`{"fact":"用户是后端工程师"}`)); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	files, _ := tool.store.ListFiles()
	if len(files) != 1 || files[0].Type != memstore.TypeUser {
		t.Fatalf("default type should be user, got %+v", files)
	}
}

// 工具元数据必须声明为写操作，否则权限层会当只读放行。
func TestRememberTool_Metadata(t *testing.T) {
	tool := newRememberTool(t, "buddy_remember_meta")
	md := tool.Metadata()
	if md.ReadOnly {
		t.Error("remember writes to disk and must not be marked read-only")
	}
	if md.Name != "Remember" {
		t.Errorf("name = %q, want Remember", md.Name)
	}
}

// 纯中文标题派生不出 ASCII slug，但不能因此不可用。
func TestRememberTool_ChineseTitleStillWorks(t *testing.T) {
	tool := newRememberTool(t, "buddy_remember_cjk")
	if _, err := tool.Execute(context.Background(), json.RawMessage(`{
		"fact": "用户不喜欢被称呼为「您」",
		"title": "称呼与语气偏好",
		"type": "user"
	}`)); err != nil {
		t.Fatalf("Chinese title must still work: %v", err)
	}
	files, _ := tool.store.ListFiles()
	if len(files) != 1 {
		t.Fatalf("want 1 memory, got %d", len(files))
	}
	if !strings.HasPrefix(files[0].Filename, "memo-") {
		t.Errorf("expected hashed fallback slug, got %q", files[0].Filename)
	}
}

// 同一句话重复说，不能每次都新建文件。
func TestRememberTool_RepeatedFactDoesNotGrow(t *testing.T) {
	tool := newRememberTool(t, "buddy_remember_repeat")
	body := json.RawMessage(`{"fact":"用户偏好中文回答","title":"语言","type":"user"}`)
	for i := 0; i < 3; i++ {
		if _, err := tool.Execute(context.Background(), body); err != nil {
			t.Fatalf("execute %d: %v", i, err)
		}
	}
	files, _ := tool.store.ListFiles()
	if len(files) != 1 {
		t.Fatalf("repeating the same fact must not grow the store, have %d", len(files))
	}
}

// 换个说法但语义相同（正文互相包含）时，并入旧条目而不是新增。
func TestRememberTool_EquivalentFactMergesIntoExisting(t *testing.T) {
	tool := newRememberTool(t, "buddy_remember_equiv")

	if _, err := tool.Execute(context.Background(), json.RawMessage(`{
		"fact":"用户偏好中文回答","title":"语言","type":"user","slug":"language"
	}`)); err != nil {
		t.Fatalf("first: %v", err)
	}
	// 新的说法包含旧正文。
	if _, err := tool.Execute(context.Background(), json.RawMessage(`{
		"fact":"用户偏好中文回答，不要夹杂英文术语","title":"语言偏好","type":"user"
	}`)); err != nil {
		t.Fatalf("second: %v", err)
	}

	files, _ := tool.store.ListFiles()
	if len(files) != 1 {
		t.Fatalf("equivalent fact should merge, have %d files", len(files))
	}
	entry, _ := tool.store.LoadMemory(files[0].Filename)
	if !strings.Contains(entry.Content, "不要夹杂英文术语") {
		t.Fatalf("merged content missing the new detail: %s", entry.Content)
	}
}

// 两条真正不同的事实必须各自保留：宁可冗余，不可误合。
func TestRememberTool_DistinctFactsStaySeparate(t *testing.T) {
	tool := newRememberTool(t, "buddy_remember_distinct")
	for _, body := range []string{
		`{"fact":"用户偏好中文回答","title":"语言","type":"user","slug":"lang"}`,
		`{"fact":"用户使用 Neovim 作为主要编辑器","title":"编辑器","type":"user","slug":"editor"}`,
	} {
		if _, err := tool.Execute(context.Background(), json.RawMessage(body)); err != nil {
			t.Fatalf("execute: %v", err)
		}
	}
	files, _ := tool.store.ListFiles()
	if len(files) != 2 {
		t.Fatalf("distinct facts must not be merged, have %d", len(files))
	}
}

// 工具必须真的挂在伙伴工具面上：只实现不挂载等于没做。
func TestBuddyTools_IncludesRemember(t *testing.T) {
	env := newTestEnv(t)
	profile, err := env.svc.Create(context.Background(), CreateInput{DisplayName: "小O"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	tools := env.svc.buddyTools(profile, profile.CanonicalSessionID, nil)

	var found bool
	for _, tl := range tools {
		if tl.Metadata().Name == "Remember" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("Remember tool is not attached to buddy tools; the model could never call it")
	}
}
