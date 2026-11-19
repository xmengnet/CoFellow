package zcode

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite" // 纯 Go SQLite 驱动（无需 CGO，跨平台一致）

	"zcode-go/internal/config"
	"zcode-go/internal/core/types"
	"zcode-go/internal/memory/store"
	"zcode-go/internal/session"
)

// 本文件实现从原生 ZCode 的 SQLite 会话库只读导入历史会话。
//
// 现状问题：旧版 ImportSessionFromFile 期望一个并不存在的「ZCode 会话 JSON 文件」
// 格式（{id,title,createdAt,messages}），没有任何真实数据源能产出它，等于空转。
// 真实会话保存在 ~/.zcode/cli/db/db.sqlite 的 session / message / part 三张表里，
// 必须解析 SQLite 才能拿到（见 docs/zcode-import-onboarding-spec.md §1、§7）。

const (
	// sqliteRelativePath 会话库相对于 ZCode 根目录的位置。
	sqliteRelativePath = "cli/db/db.sqlite"
	// memoryRelativeDir 记忆库相对于 ZCode 根目录的位置。
	memoryRelativeDir = "cli/memories/projects"
	// importedSessionsProject 导入会话统一归属的项目 ID。
	importedSessionsProject = "zcode-imported"
	// importedSessionPrefix 导入会话的稳定 ID 前缀，保证重复导入不产生新会话。
	importedSessionPrefix = "sess_imported_"

	// importableSessionFilter 是 SQL 侧可导入会话的过滤条件。
	//
	// 源库用 task_type 区分三种会话（本机实测 interactive 318 / fork 18 / subagent_child 169）：
	// subagent_child 是子智能体内部会话，属于某个主任务的分支工作，搬过来只会让
	// 任务列表里混进几百个点进去看不懂的条目。这里只导入用户可见的主会话
	// （interactive 与显式 fork）。未软删除的也一并排除。
	importableSessionFilter = `task_type IN ('interactive', 'fork')`
)

// Detection 是导入前的探测结果，供引导页与设置页展示。
type Detection struct {
	// Found 表示本机存在原生 ZCode 数据目录。
	Found bool
	// MemoryCount 是可导入的记忆条数（不含 MEMORY.md 索引）。
	MemoryCount int
	// SessionCount 是可导入的会话条数（已导入的会被排除）。
	SessionCount int
	// DatabasePath 是会话库路径，仅用于界面展示（不存在时为空）。
	DatabasePath string
	// Projects 是可导入记忆所属的项目 hash 列表，用于按项目分桶导入。
	Projects []string
}

// ImportOptions 选择要导入的数据类型与目标位置。
type ImportOptions struct {
	Memories bool
	Sessions bool
	// TargetDir 是目标 MemoryStore 根目录（记忆导入写这里）。
	TargetDir string
	// WorkspacePath 用于把记忆归入对应项目的 hash 桶（空表示 global）。
	WorkspacePath string
}

// ImportResult 是一次导入的结果摘要。
type ImportResult struct {
	MemoriesImported int
	SessionsImported int
	MemoriesSkipped  int
	SessionsSkipped  int
	Errors           []string
}

// importRecord 是持久化的导入记录，用于幂等。
type importRecord struct {
	Memories  map[string]bool `json:"memories"`
	Sessions  map[string]bool `json:"sessions"`
	UpdatedAt time.Time       `json:"updatedAt"`
}

// sqliteSessionRow 是 session 表里需要的一列。
type sqliteSessionRow struct {
	ID        string
	Title     string
	Directory string
	CreatedAt int64
	UpdatedAt int64
}

// sqliteMessageRow 是 message 表里需要的一列。
type sqliteMessageRow struct {
	ID        string
	SessionID string
	Sequence  int64
	Data      string
}

// zcodeMessageData 是 message.data 的最小解析结构。
type zcodeMessageData struct {
	Role string `json:"role"`
}

// zcodePartData 是 part.data 的最小解析结构。
// 只关心 part 类型与正文；synthetic / visibility 决定是否属于用户可见正文。
type zcodePartData struct {
	Type      string `json:"type"`
	Text      string `json:"text"`
	Synthetic bool   `json:"synthetic"`
	Metadata  struct {
		Visibility string `json:"visibility"`
	} `json:"metadata"`
}

// SQLitePath 返回会话库的绝对路径。
func (imp *ZCodeImporter) SQLitePath() string {
	return filepath.Join(imp.zcodeBaseDir, filepath.FromSlash(sqliteRelativePath))
}

// importRecordPath 返回导入记录文件路径。
//
// 必须放在目标应用自己的目录（config.AppHome()）而不是硬拼 ~/.cofellow：
//   - 测试通过 SetCustomAppHome 隔离，硬拼家目录会让测试污染真实安装；
//   - 用户可以把数据目录改到别处，记录必须跟着数据走。
func importRecordPath() string {
	return filepath.Join(config.AppHome(), "imports", "zcode.json")
}

// loadImportRecord 读取导入记录；文件缺失或损坏时返回空记录。
func loadImportRecord() importRecord {
	rec := importRecord{Memories: map[string]bool{}, Sessions: map[string]bool{}}
	path := importRecordPath()
	if path == "" {
		return rec
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return rec
	}
	var parsed importRecord
	if err := json.Unmarshal(data, &parsed); err != nil {
		return rec
	}
	if parsed.Memories == nil {
		parsed.Memories = map[string]bool{}
	}
	if parsed.Sessions == nil {
		parsed.Sessions = map[string]bool{}
	}
	return parsed
}

// saveImportRecord 原子写回导入记录。
func saveImportRecord(rec importRecord) error {
	path := importRecordPath()
	if path == "" {
		return nil
	}
	rec.UpdatedAt = time.Now()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".zcode-import-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// Detect 探测本机可导入的 ZCode 数据量。
//
// 记忆与会话分别统计：记忆按文件名去重（不含 MEMORY.md），会话按未导入的 ID 去重。
// 任一数据源缺失时不报错，只把对应计数留 0 —— 引导页据此决定展示哪些选项。
func (imp *ZCodeImporter) Detect() (Detection, error) {
	var det Detection
	info, err := os.Stat(imp.zcodeBaseDir)
	if err != nil || !info.IsDir() {
		return det, nil
	}
	det.Found = true

	// 1. 记忆：遍历 cli/memories/projects/*/memory/*.md
	memRoot := filepath.Join(imp.zcodeBaseDir, filepath.FromSlash(memoryRelativeDir))
	if entries, err := os.ReadDir(memRoot); err == nil {
		for _, proj := range entries {
			if !proj.IsDir() {
				continue
			}
			memDir := filepath.Join(memRoot, proj.Name(), "memory")
			files, err := os.ReadDir(memDir)
			if err != nil {
				continue
			}
			hasFile := false
			for _, f := range files {
				if f.IsDir() || !strings.HasSuffix(f.Name(), ".md") || f.Name() == "MEMORY.md" {
					continue
				}
				det.MemoryCount++
				if !hasFile {
					hasFile = true
				}
			}
			if hasFile {
				det.Projects = append(det.Projects, proj.Name())
			}
		}
	}

	// 2. 会话：打开只读库统计未导入的会话数。
	sqlitePath := imp.SQLitePath()
	if _, err := os.Stat(sqlitePath); err == nil {
		det.DatabasePath = sqlitePath
		db, err := openZCodeDB(sqlitePath)
		if err != nil {
			return det, fmt.Errorf("打开 ZCode 会话库失败: %w", err)
		}
		defer func() { _ = db.Close() }()

		rows, err := db.Query(`SELECT id FROM session WHERE time_deleted IS NULL AND ` + importableSessionFilter)
		if err != nil {
			return det, fmt.Errorf("读取会话列表失败: %w", err)
		}
		defer func() { _ = rows.Close() }()

		rec := loadImportRecord()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				continue
			}
			if !rec.Sessions[id] {
				det.SessionCount++
			}
		}
	}
	return det, nil
}

// openZCodeDB 以只读方式打开 ZCode 的 SQLite 库。
//
// 必须用 mode=ro + immutable=1：源库属于另一个正在运行的进程，
// 只读且不可变模式既能避免加锁干扰，也能防止我们无意中改写用户数据。
func openZCodeDB(path string) (*sql.DB, error) {
	dsn := fmt.Sprintf("file:%s?mode=ro&immutable=1", filepath.ToSlash(path))
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// SQLite 单连接即可避免只读模式下的锁竞争。
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// listZCodeSessions 读取会话行（按更新时间倒序，最多 limit 条）。
func listZCodeSessions(db *sql.DB, limit int) ([]sqliteSessionRow, error) {
	query := `SELECT id, title, directory, time_created, time_updated
	          FROM session WHERE time_deleted IS NULL AND ` + importableSessionFilter + `
	          ORDER BY time_updated DESC`
	if limit > 0 {
		query += fmt.Sprintf(" LIMIT %d", limit)
	}
	rows, err := db.Query(query)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []sqliteSessionRow
	for rows.Next() {
		var r sqliteSessionRow
		if err := rows.Scan(&r.ID, &r.Title, &r.Directory, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// loadZCodeMessages 把某个会话的 message + part 聚合成正文消息。
//
// 规则见 spec §7：只保留 user / assistant 的可见 text part，跳过 synthetic、
// model-only 的系统注入、reasoning、tool、timeline 等中间态。
// 同一条消息里的多条 text 以空行拼接，与 hydrateMessages 的合并规则一致。
func loadZCodeMessages(db *sql.DB, sessionID string) ([]types.ModelMessage, error) {
	msgRows, err := db.Query(`SELECT id, data FROM message
	                          WHERE session_id = ? ORDER BY sequence, time_created, id`, sessionID)
	if err != nil {
		return nil, err
	}
	type msgEntry struct{ id, role string }
	var entries []msgEntry
	for msgRows.Next() {
		var id, data string
		if err := msgRows.Scan(&id, &data); err != nil {
			_ = msgRows.Close()
			return nil, err
		}
		var parsed zcodeMessageData
		if err := json.Unmarshal([]byte(data), &parsed); err != nil {
			continue
		}
		role := parsed.Role
		if role != "user" && role != "assistant" {
			continue
		}
		entries = append(entries, msgEntry{id: id, role: role})
	}
	_ = msgRows.Close()
	if err := msgRows.Err(); err != nil {
		return nil, err
	}

	partRows, err := db.Query(`SELECT message_id, data FROM part
	                           WHERE session_id = ? ORDER BY message_id, sequence, time_created, id`, sessionID)
	if err != nil {
		return nil, err
	}
	texts := map[string][]string{}
	for partRows.Next() {
		var msgID, data string
		if err := partRows.Scan(&msgID, &data); err != nil {
			_ = partRows.Close()
			return nil, err
		}
		var part zcodePartData
		if err := json.Unmarshal([]byte(data), &part); err != nil {
			continue
		}
		if part.Type != "text" || part.Synthetic || part.Metadata.Visibility == "model-only" {
			continue
		}
		if text := strings.TrimSpace(part.Text); text != "" {
			texts[msgID] = append(texts[msgID], text)
		}
	}
	_ = partRows.Close()
	if err := partRows.Err(); err != nil {
		return nil, err
	}

	var out []types.ModelMessage
	for _, e := range entries {
		chunks := texts[e.id]
		if len(chunks) == 0 {
			continue
		}
		role := types.RoleAssistant
		if e.role == "user" {
			role = types.RoleUser
		}
		out = append(out, types.ModelMessage{
			Role:    role,
			Content: types.NewTextContent(strings.Join(chunks, "\n\n")),
		})
	}
	return out, nil
}

// memoryFile 是待导入的一条记忆。
type memoryFile struct {
	ProjectHash string
	Filename    string
	Data        []byte
}

// collectMemories 收集指定项目 hash 下（或全部项目下）尚未导入的记忆文件。
// 空 hash 表示收集全部项目。
func (imp *ZCodeImporter) collectMemories(projectHash string) ([]memoryFile, error) {
	memRoot := filepath.Join(imp.zcodeBaseDir, filepath.FromSlash(memoryRelativeDir))
	rec := loadImportRecord()

	var out []memoryFile
	projectDirs, err := os.ReadDir(memRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	for _, proj := range projectDirs {
		if !proj.IsDir() {
			continue
		}
		if projectHash != "" && proj.Name() != projectHash {
			continue
		}
		memDir := filepath.Join(memRoot, proj.Name(), "memory")
		files, err := os.ReadDir(memDir)
		if err != nil {
			continue
		}
		for _, f := range files {
			if f.IsDir() || !strings.HasSuffix(f.Name(), ".md") || f.Name() == "MEMORY.md" {
				continue
			}
			// 导入记录以「项目 hash + 文件名」为键，避免不同项目下同名记忆互相覆盖。
			key := proj.Name() + "/" + f.Name()
			if rec.Memories[key] {
				continue
			}
			data, err := os.ReadFile(filepath.Join(memDir, f.Name()))
			if err != nil {
				continue
			}
			out = append(out, memoryFile{ProjectHash: proj.Name(), Filename: f.Name(), Data: data})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ProjectHash != out[j].ProjectHash {
			return out[i].ProjectHash < out[j].ProjectHash
		}
		return out[i].Filename < out[j].Filename
	})
	return out, nil
}

// projectHashFor 返回导入目标的工作区 hash（空工作区回落到 global）。
func projectHashFor(workspacePath string) string {
	if strings.TrimSpace(workspacePath) == "" {
		return "global"
	}
	return store.ComputeProjectHash(workspacePath)
}

// Import 执行导入：记忆写目标 MemoryStore，会话写目标 SessionStore。
//
// 幂等由 ~/.cofellow/imports/zcode.json 保证：已记录的项目/文件或会话 ID 直接跳过。
// 所有源数据只读，绝不回写 ~/.zcode。
func (imp *ZCodeImporter) Import(opts ImportOptions, sessStore *session.SessionStore) (ImportResult, error) {
	var res ImportResult
	if !imp.DetectZCodeInstallation() {
		return res, fmt.Errorf("未检测到本机 ZCode 数据目录: %s", imp.zcodeBaseDir)
	}
	rec := loadImportRecord()
	dirty := false

	// 1. 记忆
	if opts.Memories && opts.TargetDir != "" {
		target, err := store.NewMemoryStore(opts.TargetDir)
		if err != nil {
			res.Errors = append(res.Errors, "打开目标记忆库失败: "+err.Error())
		} else {
			files, err := imp.collectMemories("")
			if err != nil {
				res.Errors = append(res.Errors, "扫描 ZCode 记忆失败: "+err.Error())
			}
			for _, f := range files {
				key := f.ProjectHash + "/" + f.Filename
				entry, parseErr := parseImportedMemory(f.ProjectHash, f.Filename, f.Data)
				if parseErr != nil {
					res.Errors = append(res.Errors, f.Filename+": "+parseErr.Error())
					continue
				}
				if err := target.SaveMemory(entry); err != nil {
					res.Errors = append(res.Errors, f.Filename+": "+err.Error())
					continue
				}
				rec.Memories[key] = true
				dirty = true
				res.MemoriesImported++
			}
			if len(files) == 0 {
				res.MemoriesSkipped = 0
			}
		}
	} else if opts.Memories {
		res.Errors = append(res.Errors, "记忆导入缺少目标目录")
	}

	// 2. 会话
	if opts.Sessions {
		if sessStore == nil {
			res.Errors = append(res.Errors, "会话存储未初始化")
		} else if err := imp.importSessions(sessStore, &rec, &res); err != nil {
			res.Errors = append(res.Errors, "导入会话失败: "+err.Error())
		} else {
			dirty = true
		}
	}

	if dirty {
		if err := saveImportRecord(rec); err != nil {
			res.Errors = append(res.Errors, "写入导入记录失败: "+err.Error())
		}
	}
	return res, nil
}

// importSessions 逐个会话读取并写入目标 SessionStore。
func (imp *ZCodeImporter) importSessions(sessStore *session.SessionStore, rec *importRecord, res *ImportResult) error {
	sqlitePath := imp.SQLitePath()
	if _, err := os.Stat(sqlitePath); err != nil {
		return fmt.Errorf("会话库不存在: %s", sqlitePath)
	}
	db, err := openZCodeDB(sqlitePath)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	rows, err := listZCodeSessions(db, 0)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if rec.Sessions[row.ID] {
			res.SessionsSkipped++
			continue
		}
		messages, err := loadZCodeMessages(db, row.ID)
		if err != nil {
			res.Errors = append(res.Errors, row.ID+": "+err.Error())
			continue
		}
		if len(messages) == 0 {
			// 空会话没有导入价值，标记为已处理避免重复扫描。
			rec.Sessions[row.ID] = true
			res.SessionsSkipped++
			continue
		}

		sess := &session.Session{
			ID:            importedSessionPrefix + row.ID,
			Title:         importedTitle(row.Title),
			WorkspacePath: row.Directory,
			ProjectID:     importedSessionsProject,
			CreatedAt:     timeFromMillis(row.CreatedAt),
			UpdatedAt:     timeFromMillis(row.UpdatedAt),
			Messages:      messages,
		}
		if err := sessStore.SaveSession(sess); err != nil {
			res.Errors = append(res.Errors, row.ID+": "+err.Error())
			continue
		}
		rec.Sessions[row.ID] = true
		res.SessionsImported++
	}
	return nil
}

// importedTitle 规整导入会话标题。
func importedTitle(raw string) string {
	title := strings.TrimSpace(raw)
	if title == "" {
		return "未命名任务（导入）"
	}
	return title
}

// timeFromMillis 把 ZCode 的毫秒时间戳转成 time.Time（0 视为未知，返回零值）。
func timeFromMillis(ms int64) time.Time {
	if ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms)
}

// parseImportedMemory 把源记忆文件解析成可写入目标 MemoryStore 的条目。
//
// 源文件已是 Markdown + frontmatter，属性同构，因此优先用 store 自己的解析。
// 但源库里存在「description 含未加引号的 `: `」的文件（ZCode 写记忆时不做
// YAML 转义，本机实测有这类文件），严格 YAML 解析会整条失败；这类文件正文
// 完好、只有头部不合规，退回到逐行宽松解析，避免整条记忆丢失。
func parseImportedMemory(projectHash, filename string, data []byte) (*store.MemoryEntry, error) {
	if entry, err := parseMemoryStrict(filename, data); err == nil {
		return entry, nil
	}
	return parseMemoryLenient(filename, data)
}

// parseMemoryStrict 用 store 的 YAML 解析读取单条记忆。
func parseMemoryStrict(filename string, data []byte) (*store.MemoryEntry, error) {
	tempDir, err := os.MkdirTemp("", "zcode-import-parse-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(tempDir) }()

	tempFile := filepath.Join(tempDir, filename)
	if err := os.WriteFile(tempFile, data, 0o644); err != nil {
		return nil, err
	}
	s, err := store.NewMemoryStore(tempDir)
	if err != nil {
		return nil, err
	}
	return s.LoadMemory(filename)
}

// parseMemoryLenient 逐行解析 frontmatter，容忍未加引号的冒号与特殊字符。
//
// 只认 name / description / metadata.type 三个字段（写入目标库只需要这些），
// 正文（第二个 `---` 之后）原样保留。头部无法识别时按「整个文件都是正文」处理，
// 并用文件名推导 name —— 宁可少一点元数据，也不丢正文。
func parseMemoryLenient(filename string, data []byte) (*store.MemoryEntry, error) {
	content := strings.ReplaceAll(string(data), "\r\n", "\n")
	name := strings.TrimSuffix(filename, ".md")
	description := ""
	entryType := store.MemoryType("reference")
	body := content

	if head, rest, ok := splitFrontmatter(content); ok {
		body = rest
		inMetadata := false
		for _, line := range strings.Split(head, "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}
			// metadata 块内的行是缩进的，只有它下面的 type 才是分类。
			if strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "\t") {
				if inMetadata {
					if k, v, ok := splitYAMLField(trimmed); ok && k == "type" {
						entryType = store.MemoryType(v)
					}
				}
				continue
			}
			k, v, ok := splitYAMLField(trimmed)
			if !ok {
				continue
			}
			inMetadata = false
			switch k {
			case "metadata":
				inMetadata = true
			case "name":
				if v != "" {
					name = v
				}
			case "description":
				description = v
			}
		}
	}

	if body = strings.TrimSpace(body); body == "" {
		return nil, fmt.Errorf("%s: 记忆正文为空", filename)
	}
	return &store.MemoryEntry{
		Filename:    filename,
		Name:        name,
		Description: description,
		Type:        entryType,
		Content:     body,
		Title:       name,
	}, nil
}

// splitFrontmatter 把 "---\n<head>\n---\n<body>" 拆成头部与正文。
// 文件不以 frontmatter 开头时返回 ok=false，调用方按整篇正文处理。
func splitFrontmatter(content string) (head, body string, ok bool) {
	if !strings.HasPrefix(content, "---") {
		return "", "", false
	}
	rest := strings.TrimPrefix(content[len("---"):], "\n")
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return "", "", false
	}
	head = rest[:end]
	body = strings.TrimLeft(rest[end+len("\n---"):], "\n")
	return head, body, true
}

// splitYAMLField 把 "key: value" 拆成两段，并去掉值两侧的引号。
// 只按第一个冒号拆分，这样值里再出现冒号也不会截断（无法区分时宁可保留全值）。
func splitYAMLField(line string) (key, value string, ok bool) {
	idx := strings.Index(line, ":")
	if idx < 0 {
		return "", "", false
	}
	key = strings.TrimSpace(line[:idx])
	value = strings.TrimSpace(line[idx+1:])
	value = strings.Trim(value, `"'`)
	return key, value, key != ""
}
