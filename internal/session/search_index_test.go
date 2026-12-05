package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

// 索引只收录用户/助手正文：推理块、工具消息都不进搜索。
// 口径见 docs/ui/sidebar-search-filter-spec.md §3。
func TestSearchableTextOfSkipsReasoningAndTool(t *testing.T) {
	messages := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("用户说的话")},
		{Role: types.RoleAssistant, Content: types.ModelMessageContent{
			IsText: false,
			Blocks: []types.ContentBlock{
				{Type: types.BlockReasoning, Text: "思考过程不该被搜到"},
				{Type: types.BlockText, Text: "助手可见正文"},
			},
		}},
		{Role: types.RoleTool, Content: types.NewTextContent("工具输出也不该被搜到")},
		{Role: types.RoleSystem, Content: types.NewTextContent("系统提示词")},
	}

	text := searchableTextOf(messages)
	if !strings.Contains(text, "用户说的话") || !strings.Contains(text, "助手可见正文") {
		t.Errorf("visible text missing: %q", text)
	}
	for _, forbidden := range []string{"思考过程", "工具输出", "系统提示词"} {
		if strings.Contains(text, forbidden) {
			t.Errorf("%q must not be indexed, got %q", forbidden, text)
		}
	}
}

// 单会话正文必须截断到 maxSearchBodyRunes，避免长会话把索引撑爆。
func TestSearchableTextOfCapsLength(t *testing.T) {
	long := strings.Repeat("字", maxSearchBodyRunes*2)
	messages := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent(long)},
	}
	if runes := []rune(searchableTextOf(messages)); len(runes) != maxSearchBodyRunes {
		t.Errorf("expected %d runes, got %d", maxSearchBodyRunes, len(runes))
	}
}

// Bodies 按 mtime+size 增量刷新：文件未变化时复用缓存，写入后重新解析。
func TestSearchIndexRefreshesChangedFiles(t *testing.T) {
	dir := t.TempDir()
	store, err := NewSessionStore(dir)
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	sess, err := store.CreateSession(".", "索引测试")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	idx := NewSearchIndex(store.BaseDir())
	first := idx.Bodies()
	if _, ok := first[sess.ID]; !ok {
		t.Fatalf("expected session %s in the index, got %+v", sess.ID, first)
	}

	// 追加消息后重新读取：正文必须更新。
	sess.Messages = append(sess.Messages, types.ModelMessage{
		Role: types.RoleUser, Content: types.NewTextContent("新写入的关键词"),
	})
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	second := idx.Bodies()
	if !strings.Contains(second[sess.ID], "新写入的关键词") {
		t.Errorf("index should pick up the rewritten file, got %q", second[sess.ID])
	}

	// 删除文件后缓存条目必须清理，不留悬挂正文。
	if err := os.Remove(filepath.Join(dir, sess.ID+".json")); err != nil {
		t.Fatalf("remove session file: %v", err)
	}
	third := idx.Bodies()
	if _, ok := third[sess.ID]; ok {
		t.Errorf("index must drop removed sessions, got %+v", third)
	}
	if _, ok := idx.entries[sess.ID+".json"]; ok {
		t.Errorf("cache entry must be removed too")
	}
}

// 坏文件只影响自己：其它会话仍然可搜。
func TestSearchIndexToleratesBrokenFiles(t *testing.T) {
	dir := t.TempDir()
	store, err := NewSessionStore(dir)
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	good, err := store.CreateSession(".", "好的会话")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	good.Messages = []types.ModelMessage{{Role: types.RoleUser, Content: types.NewTextContent("可搜索内容")}}
	if err := store.SaveSession(good); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	broken := filepath.Join(dir, "sess_broken.json")
	if err := os.WriteFile(broken, []byte("{not json"), 0o644); err != nil {
		t.Fatalf("write broken session: %v", err)
	}

	bodies := NewSearchIndex(store.BaseDir()).Bodies()
	if !strings.Contains(bodies[good.ID], "可搜索内容") {
		t.Errorf("valid session must stay indexed, got %q", bodies[good.ID])
	}
	if bodies["sess_broken"] != "" {
		t.Errorf("broken session must index as empty, got %q", bodies["sess_broken"])
	}
}

// 超大文件只按空正文处理：解析大 JSON 的代价远超搜索收益。
func TestSearchIndexSkipsHugeFiles(t *testing.T) {
	dir := t.TempDir()
	huge := filepath.Join(dir, "sess_huge.json")
	payload := map[string]any{
		"id": "sess_huge",
		"messages": []map[string]any{{
			"role":    "user",
			"content": strings.Repeat("x", maxIndexedSessionBytes+1),
		}},
	}
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := os.WriteFile(huge, data, 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	if got := NewSearchIndex(dir).Bodies()["sess_huge"]; got != "" {
		t.Errorf("oversized session must not be parsed, got %d chars", len(got))
	}
}

// 索引按文件时间戳判断是否需要重读：内容新鲜但 mtime 未变时仍走缓存。
func TestSearchIndexCachesUntilFileChanges(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sess_x.json")
	data, err := json.Marshal(map[string]any{
		"id":       "sess_x",
		"messages": []map[string]any{{"role": "user", "content": "第一次内容"}},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	stamp := time.Now().Add(-time.Minute)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatalf("chtimes: %v", err)
	}

	idx := NewSearchIndex(dir)
	if got := idx.Bodies()["sess_x"]; !strings.Contains(got, "第一次内容") {
		t.Fatalf("first read failed: %q", got)
	}

	// 不改变文件：命中缓存。
	size := int64(len(data))
	idx.entries["sess_x.json"] = searchIndexEntry{modTime: stamp, size: size, body: "缓存值"}
	if got := idx.Bodies()["sess_x"]; got != "缓存值" {
		t.Errorf("unchanged file should reuse the cached body, got %q", got)
	}
}
