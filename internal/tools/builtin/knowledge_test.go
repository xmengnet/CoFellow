package builtin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/knowledge"
	"liyp.cc/cofellow/internal/tools"
)

func newKnowledgeFixture(t *testing.T) (*knowledge.Service, string, string) {
	t.Helper()
	svc, err := knowledge.Open(filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatalf("knowledge.Open() error = %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := context.Background()
	base, err := svc.CreateBase(ctx, "员工手册", "差旅与假期")
	if err != nil {
		t.Fatalf("CreateBase() error = %v", err)
	}
	item, err := svc.ImportText(ctx, base.ID, "手册.md",
		"# 差旅制度\n\n住宿费标准为每晚 600 元。\n\n# 年假制度\n\n入职满一年享有 5 天年假。")
	if err != nil {
		t.Fatalf("ImportText() error = %v", err)
	}
	return svc, base.ID, item.ID
}

func TestKnowledgeTools_Search(t *testing.T) {
	svc, _, _ := newKnowledgeFixture(t)
	tool := NewKnowledgeSearchTool(svc)

	raw, _ := json.Marshal(map[string]any{"query": "住宿费标准", "top_k": 5})
	out, err := tool.Execute(context.Background(), raw)
	if err != nil {
		t.Fatalf("kb_search error = %v", err)
	}
	if !strings.Contains(out, "[cite:") || !strings.Contains(out, "住宿费") {
		t.Errorf("kb_search output missing citation or content: %q", out)
	}
}

func TestKnowledgeTools_ReadAndList(t *testing.T) {
	svc, baseID, itemID := newKnowledgeFixture(t)
	ctx := context.Background()

	readRaw, _ := json.Marshal(map[string]any{"item_id": itemID, "pattern": "年假"})
	out, err := NewKnowledgeReadTool(svc).Execute(ctx, readRaw)
	if err != nil {
		t.Fatalf("kb_read pattern error = %v", err)
	}
	if !strings.Contains(out, "年假制度") {
		t.Errorf("kb_read pattern output = %q", out)
	}

	listRaw, _ := json.Marshal(map[string]any{"base_id": baseID})
	out, err = NewKnowledgeListTool(svc).Execute(ctx, listRaw)
	if err != nil {
		t.Fatalf("kb_list error = %v", err)
	}
	if !strings.Contains(out, "手册.md") || !strings.Contains(out, itemID) {
		t.Errorf("kb_list output = %q", out)
	}

	out, err = NewKnowledgeListTool(svc).Execute(ctx, json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("kb_list bases error = %v", err)
	}
	if !strings.Contains(out, "员工手册") {
		t.Errorf("kb_list bases output = %q", out)
	}
}

// 会话启用知识库后，kb_search 只能在启用范围内检索，且不能靠 base_ids 绕过。
func TestKnowledgeSearchTool_Scope(t *testing.T) {
	svc, err := knowledge.Open(filepath.Join(t.TempDir(), "k.db"))
	if err != nil {
		t.Fatalf("knowledge.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	ctx := context.Background()
	allowed, _ := svc.CreateBase(ctx, "允许", "")
	other, _ := svc.CreateBase(ctx, "其它", "")
	if _, err := svc.ImportText(ctx, allowed.ID, "a.md", "允许库内容：翠鸟协议。"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ImportText(ctx, other.ID, "b.md", "其它库内容：翠鸟协议。"); err != nil {
		t.Fatal(err)
	}

	tool := NewKnowledgeSearchTool(svc)
	tool.Scope = func(sessionID string) []string {
		if sessionID == "sess_a" {
			return []string{allowed.ID}
		}
		return nil
	}

	raw, _ := json.Marshal(map[string]any{"query": "翠鸟协议", "top_k": 5})
	sctx := tools.ContextWithSession(ctx, "sess_a")
	out, err := tool.Execute(sctx, raw)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "允许") {
		t.Errorf("allowed base not returned: %s", out)
	}
	if strings.Contains(out, "其它") {
		t.Errorf("other base leaked into scoped results: %s", out)
	}

	// 显式传入其它库的 base_ids 也不能绕过作用域。
	raw, _ = json.Marshal(map[string]any{"query": "翠鸟协议", "base_ids": []string{other.ID}})
	out, err = tool.Execute(sctx, raw)
	if err != nil {
		t.Fatalf("Execute with base_ids: %v", err)
	}
	if strings.Contains(out, "其它") {
		t.Errorf("base_ids bypassed the session scope: %s", out)
	}
}

// kb_manage 覆盖创建、更新、添加资料、重建与删除。
func TestKnowledgeManageTool_Lifecycle(t *testing.T) {
	svc, err := knowledge.Open(filepath.Join(t.TempDir(), "k.db"))
	if err != nil {
		t.Fatalf("knowledge.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	tool := NewKnowledgeManageTool(svc)
	ctx := context.Background()

	run := func(input map[string]any) string {
		t.Helper()
		raw, _ := json.Marshal(input)
		out, err := tool.Execute(ctx, raw)
		if err != nil {
			t.Fatalf("kb_manage %v: %v", input["action"], err)
		}
		return out
	}

	out := run(map[string]any{"action": "create", "name": "手册", "description": "初始"})
	if !strings.Contains(out, "已创建知识库") {
		t.Fatalf("create output = %q", out)
	}
	bases, _ := svc.ListBases(ctx)
	if len(bases) != 1 {
		t.Fatalf("bases = %d", len(bases))
	}
	baseID := bases[0].ID

	run(map[string]any{"action": "update", "base_id": baseID, "name": "新手册", "top_k": 10})
	b, _ := svc.GetBase(ctx, baseID)
	if b.Name != "新手册" || b.TopK != 10 {
		t.Fatalf("after update = %+v", b)
	}

	path := filepath.Join(t.TempDir(), "doc.md")
	if err := os.WriteFile(path, []byte("# 章节\n\n正文：翠鸟。"), 0o644); err != nil {
		t.Fatal(err)
	}
	out = run(map[string]any{"action": "add", "base_id": baseID, "path": path})
	if !strings.Contains(out, "已导入 1 个文件") {
		t.Fatalf("add output = %q", out)
	}
	items, _ := svc.ListItems(ctx, baseID)
	if len(items) != 1 {
		t.Fatalf("items = %d", len(items))
	}

	// 未配置嵌入模型时重建是显式的空操作提示，而不是报错。
	out = run(map[string]any{"action": "reindex", "base_id": baseID})
	if !strings.Contains(out, "纯全文检索") {
		t.Fatalf("reindex output = %q", out)
	}

	run(map[string]any{"action": "delete", "base_id": baseID})
	if _, err := svc.GetBase(ctx, baseID); err == nil {
		t.Fatal("base should be deleted")
	}
}

func TestKnowledgeManageTool_RejectsBadInput(t *testing.T) {
	svc, _ := knowledge.Open(filepath.Join(t.TempDir(), "k.db"))
	t.Cleanup(func() { _ = svc.Close() })
	tool := NewKnowledgeManageTool(svc)

	cases := []map[string]any{
		{"action": "create"},                  // 缺 name
		{"action": "update", "name": "x"},     // 缺 base_id
		{"action": "add", "base_id": "kb_x"},  // 缺 path
		{"action": "nope", "base_id": "kb_x"}, // 未知动作
	}
	for _, in := range cases {
		raw, _ := json.Marshal(in)
		if _, err := tool.Execute(context.Background(), raw); err == nil {
			t.Errorf("expected error for %v", in)
		}
	}
}

// 会话作用域同样约束管理动作。
func TestKnowledgeManageTool_Scope(t *testing.T) {
	svc, _ := knowledge.Open(filepath.Join(t.TempDir(), "k.db"))
	t.Cleanup(func() { _ = svc.Close() })
	allowed, _ := svc.CreateBase(context.Background(), "允许", "")
	other, _ := svc.CreateBase(context.Background(), "其它", "")

	tool := NewKnowledgeManageTool(svc)
	tool.Scope = func(string) []string { return []string{allowed.ID} }
	ctx := tools.ContextWithSession(context.Background(), "sess")

	raw, _ := json.Marshal(map[string]any{"action": "delete", "base_id": other.ID})
	if _, err := tool.Execute(ctx, raw); err == nil {
		t.Fatal("deleting a base outside the session scope must fail")
	}
	raw, _ = json.Marshal(map[string]any{"action": "update", "base_id": allowed.ID, "name": "改名"})
	if _, err := tool.Execute(ctx, raw); err != nil {
		t.Fatalf("in-scope update should succeed: %v", err)
	}
}

// TestKnowledgeListTool_Scope 回归：kb_list 的 base_id 分支必须受会话作用域约束。
//
// 原先只有「列出全部知识库」做了过滤，显式传 base_id 时可以直接列出
// 用户没启用的库的条目清单，绕过 kb_search / kb_read 的限制。
func TestKnowledgeListTool_Scope(t *testing.T) {
	svc, err := knowledge.Open(filepath.Join(t.TempDir(), "k.db"))
	if err != nil {
		t.Fatalf("knowledge.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	ctx := context.Background()
	allowed, _ := svc.CreateBase(ctx, "允许", "")
	other, _ := svc.CreateBase(ctx, "其它", "")
	if _, err := svc.ImportText(ctx, other.ID, "secret.md", "未授权内容：夜莺计划。"); err != nil {
		t.Fatal(err)
	}

	tool := NewKnowledgeListTool(svc)
	tool.Scope = func(sessionID string) []string {
		if sessionID == "sess_a" {
			return []string{allowed.ID}
		}
		return nil
	}
	sctx := tools.ContextWithSession(ctx, "sess_a")

	// 允许的库可以列。
	raw, _ := json.Marshal(map[string]any{"base_id": allowed.ID})
	if _, err := tool.Execute(sctx, raw); err != nil {
		t.Fatalf("allowed base should be listable: %v", err)
	}

	// 未启用的库必须被拒绝，且不能泄露条目标题。
	raw, _ = json.Marshal(map[string]any{"base_id": other.ID})
	out, err := tool.Execute(sctx, raw)
	if err == nil {
		t.Fatalf("listing an out-of-scope base should fail, got: %s", out)
	}
	if strings.Contains(out, "secret.md") {
		t.Errorf("out-of-scope item leaked: %s", out)
	}

	// 没有作用域（CLI/自动化）时不受限制。
	raw, _ = json.Marshal(map[string]any{"base_id": other.ID})
	if _, err := tool.Execute(ctx, raw); err != nil {
		t.Fatalf("unscoped session should list any base: %v", err)
	}
}

// TestKnowledgeManageTool_UpdateCanClearFields 回归：update 必须能清空描述、取消重叠。
//
// 原先用值类型 + `> 0` 判断，description 传空串、chunk_overlap 传 0
// 都会被当成「没传」，这两个操作永远无法表达。
func TestKnowledgeManageTool_UpdateCanClearFields(t *testing.T) {
	svc, err := knowledge.Open(filepath.Join(t.TempDir(), "k.db"))
	if err != nil {
		t.Fatalf("knowledge.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	ctx := context.Background()
	base, err := svc.CreateBase(ctx, "可清空", "初始描述")
	if err != nil {
		t.Fatalf("CreateBase: %v", err)
	}
	tool := NewKnowledgeManageTool(svc)

	// 清空描述 + 把重叠设为 0。
	raw, _ := json.Marshal(map[string]any{
		"action":        "update",
		"base_id":       base.ID,
		"description":   "",
		"chunk_overlap": 0,
	})
	if _, err := tool.Execute(ctx, raw); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	got, err := svc.GetBase(ctx, base.ID)
	if err != nil {
		t.Fatalf("GetBase: %v", err)
	}
	if got.Description != "" {
		t.Errorf("description = %q, want empty", got.Description)
	}
	if got.ChunkOverlap != 0 {
		t.Errorf("chunk_overlap = %d, want 0", got.ChunkOverlap)
	}

	// 只改 TopK 时，其它字段不能被零值覆盖。
	raw, _ = json.Marshal(map[string]any{
		"action":  "update",
		"base_id": base.ID,
		"top_k":   9,
	})
	if _, err := tool.Execute(ctx, raw); err != nil {
		t.Fatalf("Execute(top_k): %v", err)
	}
	got, err = svc.GetBase(ctx, base.ID)
	if err != nil {
		t.Fatalf("GetBase: %v", err)
	}
	if got.TopK != 9 {
		t.Errorf("top_k = %d, want 9", got.TopK)
	}
	if got.Name != "可清空" {
		t.Errorf("name = %q, want unchanged", got.Name)
	}
	if got.ChunkSize != knowledge.DefaultChunkSize {
		t.Errorf("chunk_size = %d, want unchanged %d", got.ChunkSize, knowledge.DefaultChunkSize)
	}
}

// kb_search 省略 top_k 时使用知识库配置的 top_k。
func TestKnowledgeSearchTool_DefaultsToBaseTopK(t *testing.T) {
	svc, baseID, _ := newKnowledgeFixture(t)
	ctx := context.Background()
	if _, err := svc.ImportText(ctx, baseID, "补充.md", "住宿费标准补充：每晚 800 元。"); err != nil {
		t.Fatalf("ImportText: %v", err)
	}
	one := 1
	if _, err := svc.UpdateBase(ctx, baseID, knowledge.BasePatch{TopK: &one}); err != nil {
		t.Fatalf("UpdateBase: %v", err)
	}

	out, err := NewKnowledgeSearchTool(svc).Execute(ctx, json.RawMessage(`{"query":"住宿费标准"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got := strings.Count(out, "[cite:"); got != 1 {
		t.Errorf("hits = %d, want 1 (base top_k), output=%q", got, out)
	}
}
