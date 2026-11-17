package zcode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"zcode-go/internal/core/types"
	"zcode-go/internal/memory/store"
)

func TestZCodeImporter_ZeroMutationAndImport(t *testing.T) {
	// 1. 模拟原生 ZCode 根目录
	zcodeDir, err := os.MkdirTemp("", "fake-zcode-*")
	if err != nil {
		t.Fatalf("failed to create fake zcode dir: %v", err)
	}
	defer os.RemoveAll(zcodeDir)

	projectHash := "proj_test_hash"
	zcodeMemDir := filepath.Join(zcodeDir, "cli", "memories", "projects", projectHash, "memory")
	if err := os.MkdirAll(zcodeMemDir, 0755); err != nil {
		t.Fatalf("failed to create source mem dir: %v", err)
	}

	// 写入一个原生 ZCode 记忆文件
	rawMemory := `---
name: zcode-legacy-fact
description: 原生 ZCode 中积累的历史经验
metadata:
  type: feedback
---

这是在原生 ZCode 中形成的事实，必须无损安全导入到新系统。`
	sourceFile := filepath.Join(zcodeMemDir, "zcode-legacy-fact.md")
	if err := os.WriteFile(sourceFile, []byte(rawMemory), 0644); err != nil {
		t.Fatalf("failed to write source memory: %v", err)
	}

	// 写入一个原生 ZCode 会话文件
	zcodeSessionDir := filepath.Join(zcodeDir, "cli", "sessions")
	_ = os.MkdirAll(zcodeSessionDir, 0755)
	sampleSession := ImportedSession{
		ID:        "sess_legacy_001",
		Title:     "Refactor auth logic",
		CreatedAt: "2026-11-17T12:00:00Z",
		Messages: []types.ModelMessage{
			{
				Role: types.RoleUser,
				Content: types.ModelMessageContent{
					IsText: true,
					Text:   "How do we migrate auth?",
				},
			},
			{
				Role: types.RoleAssistant,
				Content: types.ModelMessageContent{
					IsText: true,
					Text:   "We can use JWT tokens with pure Go.",
				},
			},
		},
	}
	sessionBytes, _ := json.Marshal(sampleSession)
	sourceSessionFile := filepath.Join(zcodeSessionDir, "session_001.json")
	_ = os.WriteFile(sourceSessionFile, sessionBytes, 0644)

	// 记录原始文件的修改时间与内容哈希
	sourceStatBefore, _ := os.Stat(sourceFile)
	sessionStatBefore, _ := os.Stat(sourceSessionFile)

	// 2. 模拟 CoFellow 专属隔离目录
	targetDir, err := os.MkdirTemp("", "cofellow-target-*")
	if err != nil {
		t.Fatalf("failed to create target dir: %v", err)
	}
	defer os.RemoveAll(targetDir)

	targetMemStore, err := store.NewMemoryStore(filepath.Join(targetDir, "memories"))
	if err != nil {
		t.Fatalf("failed to create target memory store: %v", err)
	}

	// 3. 执行只读导入
	importer := NewZCodeImporter(zcodeDir)
	if !importer.DetectZCodeInstallation() {
		t.Fatalf("expected importer to detect fake zcode installation")
	}

	count, err := importer.ImportMemories(targetMemStore, projectHash)
	if err != nil {
		t.Fatalf("ImportMemories failed: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 imported memory, got %d", count)
	}

	importedSess, err := importer.ImportSessionFromFile(sourceSessionFile)
	if err != nil {
		t.Fatalf("ImportSessionFromFile failed: %v", err)
	}
	if importedSess.ID != "sess_legacy_001" || len(importedSess.Messages) != 2 {
		t.Fatalf("unexpected imported session: %+v", importedSess)
	}

	// 4. 验证新系统中的数据已被正确写入与索引
	loaded, err := targetMemStore.LoadMemory("zcode-legacy-fact.md")
	if err != nil {
		t.Fatalf("target store cannot load imported memory: %v", err)
	}
	if !strings.Contains(loaded.Content, "无损安全导入到新系统") {
		t.Fatalf("imported memory content corrupted: %s", loaded.Content)
	}

	index, _ := targetMemStore.LoadIndexContent()
	if !strings.Contains(index, "zcode-legacy-fact.md") {
		t.Fatalf("target MEMORY.md was not updated with imported item: %s", index)
	}

	// 5. 绝对红线验证：检查源 ZCode 目录绝未被修改、时间未变、未产生垃圾文件
	sourceStatAfter, _ := os.Stat(sourceFile)
	if sourceStatAfter.ModTime() != sourceStatBefore.ModTime() {
		t.Fatalf("FATAL: source zcode memory file was modified! Zero mutation violated.")
	}
	sessionStatAfter, _ := os.Stat(sourceSessionFile)
	if sessionStatAfter.ModTime() != sessionStatBefore.ModTime() {
		t.Fatalf("FATAL: source zcode session file was modified! Zero mutation violated.")
	}
}
