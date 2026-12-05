package zcode

import (
	"os"
	"path/filepath"
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/session"
)

// 本文件验证「按项目 / 按任务 / 按记忆」的选择性导入。
// 对齐 docs/status/zcode-import-onboarding-spec.md §5 的验收场景 3–8。

// writeMemoryFile 在源库的指定记忆目录下写一条记忆。
func writeMemoryFile(t *testing.T, zcodeDir, projectDir, filename, body string) {
	t.Helper()
	dir := filepath.Join(zcodeDir, "cli", "memories", "projects", projectDir, "memory")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := "---\nname: " + filename + "\ndescription: 说明\nmetadata:\n  type: project\n---\n\n" + body + "\n"
	if err := os.WriteFile(filepath.Join(dir, filename+".md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestDetectBucketsByProject 验证探测结果按源项目分桶。
//
// 分桶键的选择依据：会话侧只有 directory 一个稳定维度，记忆侧目录名末尾是
// sha256(路径)[:16]，与 store.ComputeProjectHash 一致，两边靠 hash 对齐。
func TestDetectBucketsByProject(t *testing.T) {
	isolateImportRecord(t)
	zcodeDir := t.TempDir()
	dbPath := filepath.Join(zcodeDir, "cli", "db", "db.sqlite")

	// 两个项目：/tmp/proj-a 有 2 个会话，/tmp/proj-b 有 1 个。
	writeFakeZCodeDB(t, dbPath, []fakeSession{
		{ID: "a1", Title: "A1", Directory: "/tmp/proj-a", CreatedAt: 1, UpdatedAt: 30},
		{ID: "a2", Title: "A2", Directory: "/tmp/proj-a/", CreatedAt: 2, UpdatedAt: 20}, // 尾斜杠
		{ID: "b1", Title: "B1", Directory: "/tmp/proj-b", CreatedAt: 3, UpdatedAt: 10},
	})
	// 项目 a 的记忆目录名带 slug + hash；hash 取 /tmp/proj-a 的规范值。
	projAHash := bucketKeyForPath("/tmp/proj-a")
	writeMemoryFile(t, zcodeDir, "proj-a-"+projAHash, "note-a", "A 的记忆")

	imp := NewZCodeImporter(zcodeDir)
	det, err := imp.Detect()
	if err != nil {
		t.Fatalf("detect: %v", err)
	}
	if len(det.Projects) != 2 {
		t.Fatalf("buckets = %d, want 2 (尾斜杠不应分裂成两个桶): %+v", len(det.Projects), det.Projects)
	}
	if det.SessionCount != 3 {
		t.Errorf("session count = %d, want 3", det.SessionCount)
	}
	if det.MemoryCount != 1 {
		t.Errorf("memory count = %d, want 1", det.MemoryCount)
	}

	// 桶按会话数倒序：proj-a（2 个）在前。
	a := det.Projects[0]
	if a.SessionCount != 2 {
		t.Errorf("first bucket sessions = %d, want 2", a.SessionCount)
	}
	if a.MemoryCount != 1 {
		t.Errorf("first bucket memories = %d, want 1", a.MemoryCount)
	}
	if a.Name != "proj-a" {
		t.Errorf("bucket name = %q, want proj-a (记忆目录去掉 hash 后缀)", a.Name)
	}
	if a.Key != "proj-a-"+projAHash {
		t.Errorf("bucket key = %q, want 记忆目录名", a.Key)
	}
	if len(a.Sessions) != 2 || a.Sessions[0].ID != "a1" {
		t.Errorf("bucket sessions = %+v, want a1 在前（更新时间倒序）", a.Sessions)
	}
}

// TestDetectMarksImportedSessions 验证已导入会话在桶里被标记，且不计入可导入数。
func TestDetectMarksImportedSessions(t *testing.T) {
	isolateImportRecord(t)
	zcodeDir := t.TempDir()
	dbPath := filepath.Join(zcodeDir, "cli", "db", "db.sqlite")
	writeFakeZCodeDB(t, dbPath, []fakeSession{
		{ID: "s1", Title: "已导入", Directory: "/tmp/p", CreatedAt: 1, UpdatedAt: 10},
		{ID: "s2", Title: "未导入", Directory: "/tmp/p", CreatedAt: 2, UpdatedAt: 20},
	})

	rec := loadImportRecord()
	rec.Sessions["s1"] = true
	if err := saveImportRecord(rec); err != nil {
		t.Fatal(err)
	}

	imp := NewZCodeImporter(zcodeDir)
	det, err := imp.Detect()
	if err != nil {
		t.Fatalf("detect: %v", err)
	}
	if det.SessionCount != 1 {
		t.Errorf("available sessions = %d, want 1", det.SessionCount)
	}
	if len(det.Projects) != 1 {
		t.Fatalf("buckets = %d, want 1", len(det.Projects))
	}
	b := det.Projects[0]
	if b.SessionCount != 2 || b.Imported != 1 {
		t.Errorf("bucket = %d sessions / %d imported, want 2 / 1", b.SessionCount, b.Imported)
	}
	if b.AvailableSessions() != 1 {
		t.Errorf("available = %d, want 1", b.AvailableSessions())
	}
}

// TestImportOnlySelectedSessions 验证按任务白名单导入：
// 未勾选的会话即使属于同一个项目也不能写入。
func TestImportOnlySelectedSessions(t *testing.T) {
	isolateImportRecord(t)
	zcodeDir := t.TempDir()
	dbPath := filepath.Join(zcodeDir, "cli", "db", "db.sqlite")
	writeFakeZCodeDB(t, dbPath, []fakeSession{
		{ID: "keep", Title: "要导入", Directory: "/tmp/p", CreatedAt: 1, UpdatedAt: 20, Messages: []fakeMessage{
			{Role: "user", Parts: []fakePart{{Type: "text", Text: "问题"}}},
		}},
		{ID: "skip", Title: "不导入", Directory: "/tmp/p", CreatedAt: 2, UpdatedAt: 10, Messages: []fakeMessage{
			{Role: "user", Parts: []fakePart{{Type: "text", Text: "问题"}}},
		}},
	})

	sessStore, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	imp := NewZCodeImporter(zcodeDir)
	res, err := imp.Import(ImportOptions{
		Selection: ImportSelection{Sessions: true, SessionIDs: []string{"keep"}},
	}, sessStore)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if res.SessionsImported != 1 {
		t.Fatalf("imported = %d, want 1 (errors: %v)", res.SessionsImported, res.Errors)
	}
	if res.SessionsSkipped != 1 {
		t.Errorf("skipped = %d, want 1（未勾选的会话应计入跳过）", res.SessionsSkipped)
	}
	list, _ := sessStore.ListSessions()
	if len(list) != 1 || list[0].ID != importedSessionPrefix+"keep" {
		t.Errorf("sessions = %+v, want only keep", list)
	}
}

// TestImportOnlySelectedMemories 验证记忆白名单：只导勾选项目的记忆。
func TestImportOnlySelectedMemories(t *testing.T) {
	isolateImportRecord(t)
	zcodeDir := t.TempDir()
	writeMemoryFile(t, zcodeDir, "alpha-1111111111111111", "a-note", "A")
	writeMemoryFile(t, zcodeDir, "beta-2222222222222222", "b-note", "B")

	targets := map[string]string{}
	imp := NewZCodeImporter(zcodeDir)
	res, err := imp.Import(ImportOptions{
		Selection: ImportSelection{
			Memories:   true,
			MemoryKeys: []string{"alpha-1111111111111111/a-note.md"},
		},
		MemoryDirFor: func(dir string) string {
			d := filepath.Join(t.TempDir(), dir)
			targets[dir] = d
			return d
		},
	}, nil)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if res.MemoriesImported != 1 {
		t.Fatalf("imported = %d, want 1 (errors: %v)", res.MemoriesImported, res.Errors)
	}
	if res.MemoriesSkipped != 1 {
		t.Errorf("skipped = %d, want 1", res.MemoriesSkipped)
	}
	if _, ok := targets["beta-2222222222222222"]; ok {
		t.Error("未勾选项目的记忆不应被写入")
	}
	if _, err := os.Stat(filepath.Join(targets["alpha-1111111111111111"], "a-note.md")); err != nil {
		t.Errorf("勾选项目的记忆未落盘: %v", err)
	}
}

// TestImportMemoriesDefaultBucketsBySourceHash 验证默认落盘目录按源项目分桶。
//
// 两个项目的记忆必须写进各自的 ProjectMemoryDir，不能全倒进同一个桶。
func TestImportMemoriesDefaultBucketsBySourceHash(t *testing.T) {
	isolateImportRecord(t)

	zcodeDir := t.TempDir()
	writeMemoryFile(t, zcodeDir, "alpha-1111111111111111", "a-note", "A")
	writeMemoryFile(t, zcodeDir, "beta-2222222222222222", "b-note", "B")

	imp := NewZCodeImporter(zcodeDir)
	res, err := imp.Import(ImportOptions{Selection: ImportSelection{Memories: true}}, nil)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if res.MemoriesImported != 2 {
		t.Fatalf("imported = %d, want 2 (errors: %v)", res.MemoriesImported, res.Errors)
	}

	// 默认落盘目录：config.ProjectMemoryDir(<源项目 hash>)，与源项目目录名末尾一节的 hash 对齐。
	home := config.AppHome()
	for _, c := range []struct{ hash, file string }{
		{"1111111111111111", "a-note.md"},
		{"2222222222222222", "b-note.md"},
	} {
		path := filepath.Join(home, "memories", "projects", c.hash, "memory", c.file)
		if _, err := os.Stat(path); err != nil {
			t.Errorf("记忆未按源项目分桶落盘 %s: %v", path, err)
		}
	}
}

// TestImportResolveProject 验证宿主回调决定会话归属，且结果汇总到 ProjectsTouched。
func TestImportResolveProject(t *testing.T) {
	isolateImportRecord(t)
	zcodeDir := t.TempDir()
	dbPath := filepath.Join(zcodeDir, "cli", "db", "db.sqlite")
	writeFakeZCodeDB(t, dbPath, []fakeSession{
		{ID: "s1", Title: "S1", Directory: "/tmp/proj-a", CreatedAt: 1, UpdatedAt: 20, Messages: []fakeMessage{
			{Role: "user", Parts: []fakePart{{Type: "text", Text: "问题"}}},
		}},
		{ID: "s2", Title: "S2", Directory: "/tmp/proj-b", CreatedAt: 2, UpdatedAt: 10, Messages: []fakeMessage{
			{Role: "user", Parts: []fakePart{{Type: "text", Text: "问题"}}},
		}},
	})

	sessStore, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	imp := NewZCodeImporter(zcodeDir)
	res, err := imp.Import(ImportOptions{
		Selection: ImportSelection{Sessions: true},
		ResolveProject: func(sourcePath string) string {
			if sourcePath == "/tmp/proj-a" {
				return "proj-A"
			}
			return "" // 空 → 落到兜底项目
		},
	}, sessStore)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if res.SessionsImported != 2 {
		t.Fatalf("imported = %d, want 2 (errors: %v)", res.SessionsImported, res.Errors)
	}

	got := map[string]string{}
	for _, id := range []string{"s1", "s2"} {
		sess, err := sessStore.LoadSession(importedSessionPrefix + id)
		if err != nil {
			t.Fatalf("load %s: %v", id, err)
		}
		got[id] = sess.ProjectID
	}
	if got["s1"] != "proj-A" {
		t.Errorf("s1 project = %q, want proj-A", got["s1"])
	}
	if got["s2"] != importedSessionsProject {
		t.Errorf("s2 project = %q, want 兜底 %q", got["s2"], importedSessionsProject)
	}
	if len(res.ProjectsTouched) != 2 {
		t.Errorf("ProjectsTouched = %v, want 2 个项目", res.ProjectsTouched)
	}
}

// TestImportZeroSelectionIsNoop 验证零值 Selection 什么都不做（不报错、不写记录）。
func TestImportZeroSelectionIsNoop(t *testing.T) {
	isolateImportRecord(t)
	zcodeDir := t.TempDir()
	writeFakeZCodeDB(t, filepath.Join(zcodeDir, "cli", "db", "db.sqlite"), []fakeSession{
		{ID: "s1", Title: "S1", Directory: "/tmp/p", CreatedAt: 1, UpdatedAt: 10, Messages: []fakeMessage{
			{Role: "user", Parts: []fakePart{{Type: "text", Text: "问题"}}},
		}},
	})
	sessStore, _ := session.NewSessionStore(t.TempDir())

	imp := NewZCodeImporter(zcodeDir)
	res, err := imp.Import(ImportOptions{}, sessStore)
	if err != nil {
		t.Fatalf("zero selection must not error: %v", err)
	}
	if res.SessionsImported != 0 || res.MemoriesImported != 0 {
		t.Errorf("zero selection imported something: %+v", res)
	}
	list, _ := sessStore.ListSessions()
	if len(list) != 0 {
		t.Errorf("session store has %d sessions, want 0", len(list))
	}
}

// TestNormalizeSourcePathTrimsTrailingSeparator 验证路径归一化：
// ZCode 的 directory 列大量带尾斜杠，不归一化会让同一项目分裂成两个桶。
func TestNormalizeSourcePathTrimsTrailingSeparator(t *testing.T) {
	cases := map[string]string{
		"/tmp/a/":  "/tmp/a",
		"/tmp/a":   "/tmp/a",
		"/tmp/a//": "/tmp/a",
		"  /tmp/a": "/tmp/a",
		"":         "",
	}
	for in, want := range cases {
		if got := normalizeSourcePath(in); got != want {
			t.Errorf("normalizeSourcePath(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestMemoryDirSlugAndHash 验证记忆目录名的解析：<slug>-<16位hash>。
func TestMemoryDirSlugAndHash(t *testing.T) {
	if got := memoryDirSlug("myclash-51f6f82d1addbfe1"); got != "myclash" {
		t.Errorf("slug = %q, want myclash", got)
	}
	if got := memoryDirHash("myclash-51f6f82d1addbfe1"); got != "51f6f82d1addbfe1" {
		t.Errorf("hash = %q, want 51f6f82d1addbfe1", got)
	}
	// 无 hash 后缀的历史目录：整名返回，保证仍能分桶。
	if got := memoryDirHash("legacy-project"); got != "legacy-project" {
		t.Errorf("legacy hash = %q, want 原名", got)
	}
	// 末段不是 16 位 hex 时不能误判。
	if got := memoryDirSlug("project.dce7d1610bbf24d"); got != "project.dce7d1610bbf24d" {
		t.Errorf("slug = %q, want 原名（末段不是 16 位）", got)
	}
}
