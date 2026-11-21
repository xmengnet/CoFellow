package automation

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// Store 持久化自动化任务存储管理器。
// 优先沉淀在统一的 SQLite 数据库 (~/.cofellow/db.sqlite) 的 automations 表中，
// 首次启动时自动幂等导入旧版 automations.json，不删除原文件。
type Store struct {
	mu          sync.RWMutex
	filePath    string
	dbPath      string
	db          *sql.DB
	automations map[string]*Automation
}

// NewStore 创建或从本地磁盘恢复自动化任务存储
func NewStore(filePath string) (*Store, error) {
	dir := filepath.Dir(filePath)
	dbPath := filepath.Join(dir, "db.sqlite")

	s := &Store{
		filePath:    filePath,
		dbPath:      dbPath,
		automations: make(map[string]*Automation),
	}

	if err := s.initDB(); err != nil {
		// SQLite 初始化若失败回退到文件模式
		_ = s.loadFromLegacyJSON()
		return s, nil
	}

	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) initDB() error {
	if err := os.MkdirAll(filepath.Dir(s.dbPath), 0755); err != nil {
		return fmt.Errorf("create db dir: %w", err)
	}
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)", filepath.ToSlash(s.dbPath))
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return err
	}
	schema := `
	CREATE TABLE IF NOT EXISTS automations (
		id TEXT PRIMARY KEY,
		title TEXT NOT NULL,
		prompt TEXT NOT NULL,
		recurring INTEGER NOT NULL DEFAULT 0,
		cron_expr TEXT,
		status TEXT NOT NULL,
		payload_json TEXT NOT NULL,
		created_at TIMESTAMP NOT NULL,
		updated_at TIMESTAMP NOT NULL
	);
	`
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return err
	}
	s.db = db
	return nil
}

// Close 关闭底层数据库连接
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db != nil {
		return s.db.Close()
	}
	return nil
}

func (s *Store) loadFromLegacyJSON() []*Automation {
	if _, err := os.Stat(s.filePath); os.IsNotExist(err) {
		return nil
	}
	data, err := os.ReadFile(s.filePath)
	if err != nil || len(data) == 0 {
		return nil
	}
	var list []*Automation
	if err := json.Unmarshal(data, &list); err != nil {
		return nil
	}
	return list
}

func (s *Store) load() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.db != nil {
		var count int
		_ = s.db.QueryRow("SELECT COUNT(*) FROM automations").Scan(&count)
		if count == 0 {
			// 尝试从 legacy json 导入
			legacy := s.loadFromLegacyJSON()
			for _, a := range legacy {
				_ = s.saveAutomationToDBLocked(a)
			}
		}

		rows, err := s.db.Query("SELECT payload_json FROM automations ORDER BY created_at ASC")
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var payload string
				if err := rows.Scan(&payload); err == nil {
					var a Automation
					if err := json.Unmarshal([]byte(payload), &a); err == nil {
						s.automations[a.ID] = &a
					}
				}
			}
			return nil
		}
	}

	// 回退读取旧版 JSON
	legacy := s.loadFromLegacyJSON()
	for _, a := range legacy {
		s.automations[a.ID] = a
	}
	return nil
}

func (s *Store) saveAutomationToDBLocked(a *Automation) error {
	if s.db == nil {
		return nil
	}
	payload, err := json.Marshal(a)
	if err != nil {
		return err
	}
	recInt := 0
	if a.Recurring {
		recInt = 1
	}
	now := time.Now()
	_, err = s.db.Exec(`
	INSERT INTO automations (id, title, prompt, recurring, cron_expr, status, payload_json, created_at, updated_at)
	VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(id) DO UPDATE SET
		title = excluded.title,
		prompt = excluded.prompt,
		recurring = excluded.recurring,
		cron_expr = excluded.cron_expr,
		status = excluded.status,
		payload_json = excluded.payload_json,
		updated_at = excluded.updated_at
	`, a.ID, a.Title, a.Prompt, recInt, a.Cron, string(a.Status), string(payload), a.CreatedAt, now)
	return err
}

func (s *Store) deleteFromDBLocked(id string) error {
	if s.db == nil {
		return nil
	}
	_, err := s.db.Exec("DELETE FROM automations WHERE id = ?", id)
	return err
}

func (s *Store) saveLocked() error {
	dir := filepath.Dir(s.filePath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("mkdir %s failed: %w", dir, err)
	}

	list := make([]*Automation, 0, len(s.automations))
	for _, a := range s.automations {
		list = append(list, a)
	}

	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal automations failed: %w", err)
	}

	tmpFile, err := os.CreateTemp(dir, ".automations-tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file failed: %w", err)
	}
	tmpName := tmpFile.Name()
	defer os.Remove(tmpName)

	if _, err := tmpFile.Write(data); err != nil {
		tmpFile.Close()
		return fmt.Errorf("write temp file failed: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("close temp file failed: %w", err)
	}

	return os.Rename(tmpName, s.filePath)
}

// Add 增加新任务并持久化落盘
func (s *Store) Add(a *Automation) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if a.ID == "" {
		return fmt.Errorf("automation ID cannot be empty")
	}
	stored := a.Clone()
	s.automations[a.ID] = stored
	_ = s.saveAutomationToDBLocked(stored)
	return s.saveLocked()
}

// Get 根据 ID 获取任务快照（独立副本，读方可在其上自由改写后再 Update）。
func (s *Store) Get(id string) (*Automation, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	a, ok := s.automations[id]
	if !ok {
		return nil, false
	}
	return a.Clone(), true
}

// Update 更新任务状态并持久化落盘。存入的是副本：
// 调用方持有的指针此后与 Store 内部对象无关，互不干扰。
func (s *Store) Update(a *Automation) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	stored := a.Clone()
	s.automations[a.ID] = stored
	_ = s.saveAutomationToDBLocked(stored)
	return s.saveLocked()
}

// Delete 删除指定任务并持久化落盘
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.automations[id]; !ok {
		return fmt.Errorf("automation %q not found", id)
	}
	delete(s.automations, id)
	_ = s.deleteFromDBLocked(id)
	return s.saveLocked()
}

// List 列出所有任务快照 (按创建时间升序排列)。
// 每项都是独立副本：调度扫描与 UI 展示可以并发读，任务协程的写互不干扰。
func (s *Store) List() []*Automation {
	s.mu.RLock()
	defer s.mu.RUnlock()

	list := make([]*Automation, 0, len(s.automations))
	for _, a := range s.automations {
		list = append(list, a.Clone())
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].CreatedAt.Before(list[j].CreatedAt)
	})
	return list
}
