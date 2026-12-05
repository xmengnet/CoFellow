package zcode

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// isolateImportRecord 隔离测试对导入记录目录的写入。
//
// 必须用 config.SetCustomAppHome 而不是只改 HOME：AppHome() 首次调用后会把
// 结果缓存在包级变量里，之后再改 HOME 无效，多个用例会共用同一份
// imports/zcode.json，表现为「前一个用例导过的记忆让后一个用例直接跳过」。
// （这是 spec §10 记录过的那类路径串味问题的测试侧对应形态。）
func isolateImportRecord(t *testing.T) {
	t.Helper()
	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })
}

// writeFakeZCodeDB 构造一个与原生 ZCode 同构的最小 SQLite 会话库。
// 只建导入用到的三张表与关键列，足以覆盖 message/part 聚合逻辑。
func writeFakeZCodeDB(t *testing.T, path string, sessions []fakeSession) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir db dir: %v", err)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatalf("open fake db: %v", err)
	}
	defer func() { _ = db.Close() }()

	stmts := []string{
		`CREATE TABLE session (
			id text primary key, title text not null, directory text not null,
			time_created integer not null, time_updated integer not null, time_deleted integer,
			task_type text not null default 'interactive')`,
		`CREATE TABLE message (
			id text primary key, session_id text not null, sequence integer,
			time_created integer not null, data text not null)`,
		`CREATE TABLE part (
			id text primary key, message_id text not null, session_id text not null,
			sequence integer, time_created integer not null, data text not null)`,
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("create table: %v", err)
		}
	}

	for _, sess := range sessions {
		taskType := sess.TaskType
		if taskType == "" {
			taskType = "interactive"
		}
		if _, err := db.Exec(`INSERT INTO session (id,title,directory,time_created,time_updated,time_deleted,task_type)
			VALUES (?,?,?,?,?,NULL,?)`, sess.ID, sess.Title, sess.Directory, sess.CreatedAt, sess.UpdatedAt, taskType); err != nil {
			t.Fatalf("insert session: %v", err)
		}
		for i, msg := range sess.Messages {
			msgID := sess.ID + "-m" + string(rune('0'+i))
			msgTime := msg.CreatedAt
			if msgTime == 0 {
				msgTime = sess.CreatedAt
			}
			data, _ := json.Marshal(map[string]string{"role": msg.Role})
			if _, err := db.Exec(`INSERT INTO message (id,session_id,sequence,time_created,data)
				VALUES (?,?,?,?,?)`, msgID, sess.ID, i, msgTime, string(data)); err != nil {
				t.Fatalf("insert message: %v", err)
			}
			for j, part := range msg.Parts {
				partData, _ := json.Marshal(part)
				partID := msgID + "-p" + string(rune('0'+j))
				if _, err := db.Exec(`INSERT INTO part (id,message_id,session_id,sequence,time_created,data)
					VALUES (?,?,?,?,?,?)`, partID, msgID, sess.ID, j, sess.CreatedAt, string(partData)); err != nil {
					t.Fatalf("insert part: %v", err)
				}
			}
		}
	}
}

type fakeSession struct {
	ID        string
	Title     string
	Directory string
	CreatedAt int64
	UpdatedAt int64
	// TaskType 对应源库的 task_type；空值按 interactive 处理。
	TaskType string
	Messages []fakeMessage
}

type fakeMessage struct {
	Role      string
	CreatedAt int64
	Parts     []fakePart
}

type fakePart struct {
	Type      string `json:"type"`
	Text      string `json:"text,omitempty"`
	Synthetic bool   `json:"synthetic,omitempty"`
	Metadata  *struct {
		Visibility string `json:"visibility"`
	} `json:"metadata,omitempty"`
}

// hiddenPart 构造系统注入的 text part（synthetic + model-only），不应进入正文。
func hiddenPart(text string) fakePart {
	return fakePart{
		Type:      "text",
		Text:      text,
		Synthetic: true,
		Metadata: &struct {
			Visibility string `json:"visibility"`
		}{Visibility: "model-only"},
	}
}

// TestDetectCounts 验证探测数字：记忆与未导入会话分别计数，已导入的会话被排除。
func TestDetectCounts(t *testing.T) {
	isolateImportRecord(t)
	zcodeDir := t.TempDir()

	memDir := filepath.Join(zcodeDir, "cli", "memories", "projects", "proj_hash", "memory")
	if err := os.MkdirAll(memDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// MEMORY.md 是索引，不计数。
	for _, name := range []string{"a.md", "b.md", "MEMORY.md"} {
		if err := os.WriteFile(filepath.Join(memDir, name), []byte("---\nname: x\n---\ntext\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	dbPath := filepath.Join(zcodeDir, "cli", "db", "db.sqlite")
	writeFakeZCodeDB(t, dbPath, []fakeSession{
		{ID: "s1", Title: "T1", Directory: "/tmp/a", CreatedAt: 1, UpdatedAt: 10},
		{ID: "s2", Title: "T2", Directory: "/tmp/b", CreatedAt: 2, UpdatedAt: 20},
	})

	imp := NewZCodeImporter(zcodeDir)
	det, err := imp.Detect()
	if err != nil {
		t.Fatalf("detect: %v", err)
	}
	if !det.Found {
		t.Fatal("expected Found for existing dir")
	}
	if det.MemoryCount != 2 {
		t.Errorf("memory count = %d, want 2", det.MemoryCount)
	}
	if det.SessionCount != 2 {
		t.Errorf("session count = %d, want 2", det.SessionCount)
	}
	if det.DatabasePath == "" {
		t.Error("expected database path to be reported")
	}

	// 标记 s1 已导入后，计数应减到 1。
	rec := loadImportRecord()
	rec.Sessions["s1"] = true
	if err := saveImportRecord(rec); err != nil {
		t.Fatal(err)
	}
	det, err = imp.Detect()
	if err != nil {
		t.Fatalf("detect again: %v", err)
	}
	if det.SessionCount != 1 {
		t.Errorf("session count after record = %d, want 1", det.SessionCount)
	}
}

// TestDetectWithoutZCode 验证未安装 ZCode 时返回 Found=false 且不报错。
func TestDetectWithoutZCode(t *testing.T) {
	isolateImportRecord(t)
	imp := NewZCodeImporter(filepath.Join(t.TempDir(), "missing"))
	det, err := imp.Detect()
	if err != nil {
		t.Fatalf("detect on missing dir must not error: %v", err)
	}
	if det.Found {
		t.Error("expected Found=false for missing dir")
	}
}

// TestLoadZCodeMessagesSkipsSystemInjection 验证 part 聚合规则：
// synthetic / model-only 的系统注入、reasoning、tool 都不进正文；
// 同一消息的多条可见 text 以空行拼接。
func TestLoadZCodeMessagesSkipsSystemInjection(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "db.sqlite")
	writeFakeZCodeDB(t, dbPath, []fakeSession{{
		ID: "s1", Title: "T", Directory: "/tmp", CreatedAt: 1, UpdatedAt: 2,
		Messages: []fakeMessage{
			{Role: "user", Parts: []fakePart{
				{Type: "text", Text: "第一段"},
				{Type: "text", Text: "第二段"},
				hiddenPart("system injection"),
			}},
			{Role: "assistant", Parts: []fakePart{
				{Type: "reasoning", Text: "思考过程"},
				{Type: "tool", Text: ""},
				{Type: "text", Text: "回复正文"},
			}},
			{Role: "system", Parts: []fakePart{
				{Type: "text", Text: "系统提示词"},
			}},
		},
	}})

	db, err := openZCodeDB(dbPath)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = db.Close() }()

	msgs, err := loadZCodeMessages(db, "s1")
	if err != nil {
		t.Fatalf("load messages: %v", err)
	}
	if len(msgs) != 2 {
		t.Fatalf("got %d messages, want 2 (user + assistant)", len(msgs))
	}
	if msgs[0].Role != types.RoleUser || msgs[0].Content.Text != "第一段\n\n第二段" {
		t.Errorf("user message = %+v", msgs[0])
	}
	if msgs[1].Role != types.RoleAssistant || msgs[1].Content.Text != "回复正文" {
		t.Errorf("assistant message = %+v", msgs[1])
	}
}

// TestImportSessionsIsIdempotent 验证会话导入的可重复执行性：
// 同一源库导入两次，第二次不应新增会话，而是计入 Skipped。
func TestImportSessionsIsIdempotent(t *testing.T) {
	isolateImportRecord(t)
	zcodeDir := t.TempDir()
	dbPath := filepath.Join(zcodeDir, "cli", "db", "db.sqlite")
	writeFakeZCodeDB(t, dbPath, []fakeSession{{
		ID: "s1", Title: "被导入的会话", Directory: "/tmp/ws", CreatedAt: 1, UpdatedAt: 2,
		Messages: []fakeMessage{{Role: "user", Parts: []fakePart{{Type: "text", Text: "问题"}}}},
	}})

	sessStore, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	imp := NewZCodeImporter(zcodeDir)
	res, err := imp.Import(ImportOptions{Selection: ImportSelection{Sessions: true}}, sessStore)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if res.SessionsImported != 1 {
		t.Fatalf("first import = %d sessions, want 1 (errors: %v)", res.SessionsImported, res.Errors)
	}

	// 目标库里应出现稳定 ID 的外来会话。
	list, err := sessStore.ListSessions()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("session store has %d sessions, want 1", len(list))
	}
	if list[0].ID != importedSessionPrefix+"s1" {
		t.Errorf("session id = %q, want %q", list[0].ID, importedSessionPrefix+"s1")
	}
	if list[0].UpdatedAt.IsZero() {
		t.Error("imported session should keep source updated time")
	}

	// 第二次导入：全部跳过，不新增。
	res2, err := imp.Import(ImportOptions{Selection: ImportSelection{Sessions: true}}, sessStore)
	if err != nil {
		t.Fatalf("second import: %v", err)
	}
	if res2.SessionsImported != 0 {
		t.Errorf("second import = %d sessions, want 0", res2.SessionsImported)
	}
	if res2.SessionsSkipped != 1 {
		t.Errorf("second import skipped = %d, want 1", res2.SessionsSkipped)
	}
	list, _ = sessStore.ListSessions()
	if len(list) != 1 {
		t.Errorf("session store has %d sessions after re-import, want 1", len(list))
	}
}

// TestImportMemoriesWritesTargetStore 验证记忆导入写入目标库并记录进度。
func TestImportMemoriesWritesTargetStore(t *testing.T) {
	isolateImportRecord(t)
	zcodeDir := t.TempDir()
	memDir := filepath.Join(zcodeDir, "cli", "memories", "projects", "proj_hash", "memory")
	if err := os.MkdirAll(memDir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := "---\nname: legacy\ndescription: 历史经验\nmetadata:\n  type: feedback\n---\n\n正文内容\n"
	if err := os.WriteFile(filepath.Join(memDir, "legacy.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	// 目标目录里应出现同名记忆文件与重建的索引。
	target := filepath.Join(t.TempDir(), "memories", "projects", "proj_hash", "memory")
	imp := NewZCodeImporter(zcodeDir)
	res, err := imp.Import(ImportOptions{
		Selection:    ImportSelection{Memories: true},
		MemoryDirFor: func(string) string { return target },
	}, nil)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if res.MemoriesImported != 1 {
		t.Fatalf("imported = %d memories, want 1 (errors: %v)", res.MemoriesImported, res.Errors)
	}

	if _, err := os.Stat(filepath.Join(target, "legacy.md")); err != nil {
		t.Errorf("target memory file missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "MEMORY.md")); err != nil {
		t.Errorf("memory index not rebuilt: %v", err)
	}

	// 再导入一次：全部跳过。
	res2, err := imp.Import(ImportOptions{
		Selection:    ImportSelection{Memories: true},
		MemoryDirFor: func(string) string { return target },
	}, nil)
	if err != nil {
		t.Fatalf("re-import: %v", err)
	}
	if res2.MemoriesImported != 0 {
		t.Errorf("re-import = %d memories, want 0", res2.MemoriesImported)
	}
}

// TestSubagentSessionsExcluded 验证子智能体内部会话不进入导入范围。
//
// 源库用 task_type 区分主会话与子智能体会话（本机实测 subagent_child 有 169 个）。
// 把这些搬进任务列表只会让用户看到一堆点开看不懂的内部分支，因此导入与探测
// 都只认 interactive / fork。
func TestSubagentSessionsExcluded(t *testing.T) {
	isolateImportRecord(t)
	zcodeDir := t.TempDir()
	dbPath := filepath.Join(zcodeDir, "cli", "db", "db.sqlite")
	writeFakeZCodeDB(t, dbPath, []fakeSession{
		{ID: "main", Title: "主会话", Directory: "/tmp", CreatedAt: 1, UpdatedAt: 10, Messages: []fakeMessage{
			{Role: "user", Parts: []fakePart{{Type: "text", Text: "问题"}}},
		}},
		{ID: "sub", Title: "子智能体会话", Directory: "/tmp", CreatedAt: 2, UpdatedAt: 20, TaskType: "subagent_child",
			Messages: []fakeMessage{{Role: "user", Parts: []fakePart{{Type: "text", Text: "内部任务"}}}}},
	})

	imp := NewZCodeImporter(zcodeDir)
	det, err := imp.Detect()
	if err != nil {
		t.Fatalf("detect: %v", err)
	}
	if det.SessionCount != 1 {
		t.Errorf("detected %d sessions, want 1 (subagent excluded)", det.SessionCount)
	}

	sessStore, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	res, err := imp.Import(ImportOptions{Selection: ImportSelection{Sessions: true}}, sessStore)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if res.SessionsImported != 1 {
		t.Errorf("imported %d sessions, want 1", res.SessionsImported)
	}
	list, _ := sessStore.ListSessions()
	if len(list) != 1 {
		t.Errorf("session store has %d sessions, want 1", len(list))
	}
	if list[0].ID != importedSessionPrefix+"main" {
		t.Errorf("imported session = %q, want the interactive one", list[0].ID)
	}
}

// TestParseMemoryLenientOnInvalidYAML 验证 frontmatter 里出现未加引号的冒号时
// 仍能导入：ZCode 写记忆时不做 YAML 转义，严格解析会整条失败；
// 这类文件正文完好，只回落到宽松解析，不能丢内容。
func TestParseMemoryLenientOnInvalidYAML(t *testing.T) {
	// description 里的 "topics: DNS" 是真实数据中出现过的形态。
	raw := "---\n" +
		"name: user-interview-prep\n" +
		"description: User is working through questions (topics: DNS, Prometheus)\n" +
		"metadata:\n" +
		"  type: user\n" +
		"---\n" +
		"\n" +
		"Topics covered so far: dig vs nslookup.\n"

	entry, err := parseImportedMemory("hash", "user-interview-prep.md", []byte(raw))
	if err != nil {
		t.Fatalf("lenient parse should succeed: %v", err)
	}
	if entry.Name != "user-interview-prep" {
		t.Errorf("name = %q", entry.Name)
	}
	if !strings.Contains(entry.Description, "topics: DNS") {
		t.Errorf("description should keep the colon intact, got %q", entry.Description)
	}
	if entry.Type != "user" {
		t.Errorf("type = %q, want user", entry.Type)
	}
	if !strings.Contains(entry.Content, "dig vs nslookup") {
		t.Errorf("body lost, got %q", entry.Content)
	}
}

// TestParseMemoryWithoutFrontmatter 验证没有 frontmatter 的文件按整篇正文导入。
func TestParseMemoryWithoutFrontmatter(t *testing.T) {
	entry, err := parseImportedMemory("hash", "plain.md", []byte("只有正文，没有头部。\n"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if entry.Name != "plain" {
		t.Errorf("name should derive from filename, got %q", entry.Name)
	}
	if !strings.Contains(entry.Content, "只有正文") {
		t.Errorf("body lost, got %q", entry.Content)
	}
}

// TestTimeFromMillis 验证毫秒时间戳转换：0 视为未知（保持零值）。
func TestTimeFromMillis(t *testing.T) {
	if got := timeFromMillis(0); !got.IsZero() {
		t.Errorf("0 should map to zero time, got %v", got)
	}
	if got := timeFromMillis(1795058570011); got.UnixMilli() != 1795058570011 {
		t.Errorf("roundtrip mismatch: %v", got)
	}
	_ = time.Now
}

func TestImportZCodeMessagesPreservesMessageCreatedAt(t *testing.T) {
	isolateImportRecord(t)
	zcodeDir := t.TempDir()
	zcodeDB := filepath.Join(zcodeDir, "cli", "db", "db.sqlite")
	sessTime := int64(1795058000000)
	uTime := int64(1795058570011)
	aTime := int64(1795058599123)
	writeFakeZCodeDB(t, zcodeDB, []fakeSession{{
		ID:        "sess_msg_time",
		Title:     "导入消息时间戳",
		Directory: "/tmp/proj",
		CreatedAt: sessTime,
		UpdatedAt: aTime,
		Messages: []fakeMessage{
			{Role: "user", CreatedAt: uTime, Parts: []fakePart{{Type: "text", Text: "问"}}},
			{Role: "assistant", CreatedAt: aTime, Parts: []fakePart{{Type: "text", Text: "答"}}},
		},
	}})

	store, err := session.NewSqliteSessionStore(filepath.Join(t.TempDir(), "out.db"))
	if err != nil {
		t.Fatalf("NewSqliteSessionStore: %v", err)
	}
	defer store.Close()

	imp := NewZCodeImporter(zcodeDir)
	if _, err := imp.Import(ImportOptions{Selection: ImportSelection{Sessions: true}}, store); err != nil {
		t.Fatalf("Import: %v", err)
	}
	loaded, err := store.LoadSession(importedSessionPrefix + "sess_msg_time")
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if len(loaded.Messages) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(loaded.Messages))
	}
	if loaded.Messages[0].CreatedAt.UnixMilli() != uTime || loaded.Messages[1].CreatedAt.UnixMilli() != aTime {
		t.Fatalf("imported timestamps mismatch: u=%d a=%d",
			loaded.Messages[0].CreatedAt.UnixMilli(), loaded.Messages[1].CreatedAt.UnixMilli())
	}
}
