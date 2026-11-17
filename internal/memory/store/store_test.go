package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMemoryStore_Lifecycle(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "zcode-memory-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	memStore, err := NewMemoryStore(tmpDir)
	if err != nil {
		t.Fatalf("failed to init MemoryStore: %v", err)
	}

	// 1. 保存第一条记忆
	entry1 := &MemoryEntry{
		Name:        "prefer-pure-go",
		Title:       "纯 Go 无 CGO 约束",
		Description: "强调必须使用纯 Go 实现，杜绝引入任何 CGO 依赖",
		Type:        TypeFeedback,
		Content:     "用户要求所有功能必须保持 CGO_ENABLED=0 编译。\n\n**Why:** 极致便携。\n**How to apply:** 拒绝引入 C 库。",
	}
	if err := memStore.SaveMemory(entry1); err != nil {
		t.Fatalf("failed to save memory: %v", err)
	}

	// 验证文件在磁盘上正确包含 Frontmatter
	rawFileBytes, err := os.ReadFile(filepath.Join(tmpDir, "prefer-pure-go.md"))
	if err != nil {
		t.Fatalf("failed to read raw memory file: %v", err)
	}
	rawStr := string(rawFileBytes)
	if !strings.Contains(rawStr, "name: prefer-pure-go") || !strings.Contains(rawStr, "type: feedback") {
		t.Fatalf("raw memory file missing frontmatter fields: %s", rawStr)
	}

	// 验证 MEMORY.md 索引正确生成
	indexContent, err := memStore.LoadIndexContent()
	if err != nil {
		t.Fatalf("failed to load index content: %v", err)
	}
	expectedLine := "- [纯 Go 无 CGO 约束](prefer-pure-go.md) — 强调必须使用纯 Go 实现，杜绝引入任何 CGO 依赖"
	if !strings.Contains(indexContent, expectedLine) {
		t.Fatalf("MEMORY.md does not contain expected index line: %s", indexContent)
	}

	// 2. 读取记忆并验证
	loaded, err := memStore.LoadMemory("prefer-pure-go.md")
	if err != nil {
		t.Fatalf("failed to load memory: %v", err)
	}
	if loaded.Name != "prefer-pure-go" || loaded.Type != TypeFeedback {
		t.Fatalf("loaded entry metadata mismatch: %+v", loaded)
	}
	if !strings.Contains(loaded.Content, "**Why:** 极致便携。") {
		t.Fatalf("loaded entry content mismatch: %s", loaded.Content)
	}

	// 3. 更新记忆，验证 MEMORY.md 索引被更新且没有重复行
	entry1Updated := &MemoryEntry{
		Name:        "prefer-pure-go",
		Title:       "纯 Go 无 CGO 铁律 (已升级)",
		Description: "绝对禁止 CGO 依赖，所有调用走 purego",
		Type:        TypeFeedback,
		Content:     "升级版约束...",
	}
	if err := memStore.SaveMemory(entry1Updated); err != nil {
		t.Fatalf("failed to update memory: %v", err)
	}
	newIndexContent, _ := memStore.LoadIndexContent()
	if strings.Contains(newIndexContent, "强调必须使用纯 Go 实现") {
		t.Fatalf("old index line still present in MEMORY.md: %s", newIndexContent)
	}
	if !strings.Contains(newIndexContent, "纯 Go 无 CGO 铁律 (已升级)") {
		t.Fatalf("updated index line not found: %s", newIndexContent)
	}
	// 验证只有一行
	lines := strings.Split(strings.TrimSpace(newIndexContent), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected exactly 1 index line, got %d: %v", len(lines), lines)
	}

	// 4. 保存第二条记忆并测试 ListManifest
	entry2 := &MemoryEntry{
		Name:        "user-role",
		Title:       "用户角色与定位",
		Description: "资深系统架构师",
		Type:        TypeUser,
		Content:     "关注性能、并发安全与工程一致性。",
	}
	_ = memStore.SaveMemory(entry2)

	manifest, err := memStore.ListManifest()
	if err != nil {
		t.Fatalf("failed to list manifest: %v", err)
	}
	if len(manifest) != 2 {
		t.Fatalf("expected 2 manifest items, got %d", len(manifest))
	}
}

// TestMemoryStore_ListFiles 验证设置页浏览所需字段：标题、类型、mtime、绝对路径，
// 并确保 MEMORY.md 索引与目录不会被当成记忆条目。
func TestMemoryStore_ListFiles(t *testing.T) {
	tmpDir := t.TempDir()
	memStore, err := NewMemoryStore(tmpDir)
	if err != nil {
		t.Fatalf("NewMemoryStore: %v", err)
	}

	older := &MemoryEntry{
		Name:        "old-rule",
		Title:       "旧约束",
		Description: "早期沉淀的约束",
		Type:        TypeProject,
		Content:     "旧内容",
	}
	if err := memStore.SaveMemory(older); err != nil {
		t.Fatalf("SaveMemory older: %v", err)
	}
	newer := &MemoryEntry{
		Name:        "new-rule",
		Title:       "新约束",
		Description: "最近沉淀的纠偏",
		Type:        TypeFeedback,
		Content:     "新内容",
	}
	if err := memStore.SaveMemory(newer); err != nil {
		t.Fatalf("SaveMemory newer: %v", err)
	}

	// 显式拉开 mtime，验证列表按最近更新时间倒序。
	oldPath := filepath.Join(tmpDir, "old-rule.md")
	if err := os.Chtimes(oldPath, time.Now().Add(-2*time.Hour), time.Now().Add(-2*time.Hour)); err != nil {
		t.Fatalf("Chtimes: %v", err)
	}

	files, err := memStore.ListFiles()
	if err != nil {
		t.Fatalf("ListFiles: %v", err)
	}
	if len(files) != 2 {
		t.Fatalf("expected 2 memory files, got %d", len(files))
	}
	for _, f := range files {
		if f.Filename == "MEMORY.md" {
			t.Fatal("MEMORY.md index must not be listed as a memory file")
		}
		if f.Path == "" || f.UpdatedAt.IsZero() {
			t.Fatalf("missing path or mtime: %+v", f)
		}
	}
	if files[0].Filename != "new-rule.md" || files[1].Filename != "old-rule.md" {
		t.Fatalf("expected newest first, got %q then %q", files[0].Filename, files[1].Filename)
	}
	if files[1].Name != "old-rule" || files[1].Type != TypeProject {
		t.Fatalf("metadata not preserved: %+v", files[1])
	}
	if files[1].Path != oldPath {
		t.Fatalf("expected absolute path %q, got %q", oldPath, files[1].Path)
	}
}
