package zcode

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/session"
)

// TestImportIsReadOnly 验证「零写入」红线：导入不会改动源目录里任何文件。
//
// 这是本包最重要的不变量：源数据属于另一个正在运行的进程，
// 只读是产品承诺，不只是实现细节。用修改时间比对而不是内容哈希，
// 因为 SQLite 的 mode=ro&immutable=1 也依赖「不碰文件」这个前提。
func TestImportIsReadOnly(t *testing.T) {
	isolateImportRecord(t)
	zcodeDir := t.TempDir()

	projHash := "proj_test_hash"
	memDir := filepath.Join(zcodeDir, "cli", "memories", "projects", projHash, "memory")
	if err := os.MkdirAll(memDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rawMemory := "---\nname: zcode-legacy-fact\ndescription: 原生 ZCode 中积累的历史经验\nmetadata:\n  type: feedback\n---\n\n" +
		"这是在原生 ZCode 中形成的事实，必须无损安全导入到新系统。\n"
	sourceFile := filepath.Join(memDir, "zcode-legacy-fact.md")
	if err := os.WriteFile(sourceFile, []byte(rawMemory), 0o644); err != nil {
		t.Fatal(err)
	}

	dbPath := filepath.Join(zcodeDir, "cli", "db", "db.sqlite")
	writeFakeZCodeDB(t, dbPath, []fakeSession{{
		ID: "sess_legacy_001", Title: "Refactor auth logic", Directory: "/tmp/ws",
		CreatedAt: 1, UpdatedAt: 2,
		Messages: []fakeMessage{
			{Role: "user", Parts: []fakePart{{Type: "text", Text: "How do we migrate auth?"}}},
			{Role: "assistant", Parts: []fakePart{{Type: "text", Text: "We can use JWT tokens with pure Go."}}},
		},
	}})

	statBefore, err := os.Stat(sourceFile)
	if err != nil {
		t.Fatal(err)
	}
	dbStatBefore, err := os.Stat(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	dbDirBefore := dirEntries(t, filepath.Dir(dbPath))

	sessStore, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	imp := NewZCodeImporter(zcodeDir)
	res, err := imp.Import(ImportOptions{
		Selection: ImportSelection{Memories: true, Sessions: true},
	}, sessStore)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if res.MemoriesImported != 1 || res.SessionsImported != 1 {
		t.Fatalf("imported = %d memories / %d sessions, want 1 / 1 (errors: %v)",
			res.MemoriesImported, res.SessionsImported, res.Errors)
	}

	// 目标侧内容正确：记忆正文完整、会话进入目标库。
	targetFile := filepath.Join(config.MemoriesDir(), "projects", projHash, "memory", "zcode-legacy-fact.md")
	data, err := os.ReadFile(targetFile)
	if err != nil {
		t.Fatalf("target memory missing: %v", err)
	}
	if !strings.Contains(string(data), "无损安全导入到新系统") {
		t.Fatalf("imported memory content corrupted: %s", data)
	}

	// 红线：源文件与源库的修改时间都没变，库目录也没有新增 -wal / -shm 之类的附属文件。
	statAfter, _ := os.Stat(sourceFile)
	if !statAfter.ModTime().Equal(statBefore.ModTime()) {
		t.Fatal("FATAL: source memory file was modified (zero-mutation violated)")
	}
	dbStatAfter, _ := os.Stat(dbPath)
	if !dbStatAfter.ModTime().Equal(dbStatBefore.ModTime()) {
		t.Fatal("FATAL: source database was modified (zero-mutation violated)")
	}
	if got := dirEntries(t, filepath.Dir(dbPath)); strings.Join(got, ",") != strings.Join(dbDirBefore, ",") {
		t.Fatalf("source db dir changed: before=%v after=%v", dbDirBefore, got)
	}
}

// dirEntries 返回目录下的文件名（排序后），用于比较「有没有新增文件」。
func dirEntries(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}
