package project

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
	"zcode-go/internal/config"
)

// ProjectExecution 项目级执行偏好快照 (模型、档位与权限)
type ProjectExecution struct {
	ProviderID     string `json:"providerId,omitempty"`
	ModelID        string `json:"modelId,omitempty"`
	ReasoningLevel string `json:"reasoningLevel,omitempty"`
	PermissionMode string `json:"permissionMode,omitempty"`
	PlanEnabled    *bool  `json:"planEnabled,omitempty"`
}

// ProjectItem 描述一个项目实体（具有明确绑定的物理工作区根目录）
type ProjectItem struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Path         string            `json:"path"` // 项目物理工作区绝对路径
	Pinned       bool              `json:"pinned,omitempty"`
	Execution    *ProjectExecution `json:"execution,omitempty"`
	SessionCount int               `json:"sessionCount,omitempty"` // 聚合统计关联的会话数量
	CreatedAt    time.Time         `json:"createdAt"`
	UpdatedAt    time.Time         `json:"updatedAt"`
}

var (
	storeMu sync.Mutex
)

// Store 项目数据持久化接口
type Store interface {
	ListProjects() ([]*ProjectItem, error)
	GetProject(id string) (*ProjectItem, error)
	CreateProject(item *ProjectItem) error
	UpdateProject(item *ProjectItem) error
	DeleteProject(id string) error
}

type sqliteStore struct {
	dbPath string
}

// NewStore 创建基于 SQLite 的项目存储实例
func NewStore() Store {
	return &sqliteStore{
		dbPath: config.DBPath(),
	}
}

func (s *sqliteStore) openDB() (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(s.dbPath), 0755); err != nil {
		return nil, fmt.Errorf("create db dir: %w", err)
	}
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)", filepath.ToSlash(s.dbPath))
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	schema := `
	CREATE TABLE IF NOT EXISTS projects (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL,
		path TEXT NOT NULL,
		pinned INTEGER NOT NULL DEFAULT 0,
		execution_json TEXT,
		created_at TIMESTAMP NOT NULL,
		updated_at TIMESTAMP NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_projects_sort ON projects(pinned DESC, updated_at DESC);
	CREATE TABLE IF NOT EXISTS storage_migrations (
		id TEXT PRIMARY KEY,
		applied_at TIMESTAMP NOT NULL
	);
	`
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init projects schema: %w", err)
	}

	// 首次启动时自动幂等导入旧版 projects.json，不删除原文件
	var migrated int
	_ = db.QueryRow("SELECT COUNT(*) FROM storage_migrations WHERE id = 'projects_json_migrated'").Scan(&migrated)
	if migrated == 0 {
		migrateLegacyProjectsFile(db)
		_, _ = db.Exec("INSERT OR REPLACE INTO storage_migrations (id, applied_at) VALUES ('projects_json_migrated', ?)", time.Now())
	}

	return db, nil
}

func migrateLegacyProjectsFile(db *sql.DB) {
	jsonPath := filepath.Join(config.AppHome(), "projects.json")
	data, err := os.ReadFile(jsonPath)
	if err != nil {
		return
	}
	var parsed struct {
		Projects []*ProjectItem `json:"projects"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil || len(parsed.Projects) == 0 {
		return
	}
	now := time.Now()
	for i, p := range parsed.Projects {
		if p == nil || p.ID == "" {
			continue
		}
		pinnedInt := 0
		if p.Pinned {
			pinnedInt = 1
		}
		var execJSON string
		if p.Execution != nil {
			if b, err := json.Marshal(p.Execution); err == nil {
				execJSON = string(b)
			}
		}
		itemTime := now.Add(time.Duration(i) * time.Millisecond)
		_, _ = db.Exec(`INSERT OR IGNORE INTO projects (id, name, path, pinned, execution_json, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			p.ID, p.Name, p.Path, pinnedInt, execJSON, itemTime, itemTime)
	}
}

// ListProjects 查询所有项目（优先按置顶、其次按更新时间倒序）
func (s *sqliteStore) ListProjects() ([]*ProjectItem, error) {
	storeMu.Lock()
	defer storeMu.Unlock()

	db, err := s.openDB()
	if err != nil {
		return nil, err
	}
	defer db.Close()

	// 联合查询聚合出每个项目的 session 计数 (如果 sessions 表已存在)
	query := `
	SELECT p.id, p.name, p.path, p.pinned, p.execution_json, p.created_at, p.updated_at,
	       (SELECT COUNT(*) FROM sessions s WHERE s.project_id = p.id) AS session_count
	FROM projects p
	ORDER BY p.pinned DESC, p.updated_at DESC
	`
	rows, err := db.Query(query)
	if err != nil {
		// 若 sessions 表暂未创建，降级查 projects
		fallbackQuery := `SELECT id, name, path, pinned, execution_json, created_at, updated_at, 0 FROM projects ORDER BY pinned DESC, updated_at DESC`
		rows, err = db.Query(fallbackQuery)
		if err != nil {
			return nil, err
		}
	}
	defer rows.Close()

	var list []*ProjectItem
	for rows.Next() {
		var p ProjectItem
		var pinnedInt int
		var execJSON sql.NullString
		if err := rows.Scan(&p.ID, &p.Name, &p.Path, &pinnedInt, &execJSON, &p.CreatedAt, &p.UpdatedAt, &p.SessionCount); err != nil {
			continue
		}
		p.Pinned = pinnedInt != 0
		if execJSON.Valid && strings.TrimSpace(execJSON.String) != "" {
			var exec ProjectExecution
			if err := json.Unmarshal([]byte(execJSON.String), &exec); err == nil {
				p.Execution = &exec
			}
		}
		list = append(list, &p)
	}

	if list == nil {
		list = []*ProjectItem{}
	}
	return list, nil
}

// GetProject 获取单个项目详情
func (s *sqliteStore) GetProject(id string) (*ProjectItem, error) {
	storeMu.Lock()
	defer storeMu.Unlock()

	db, err := s.openDB()
	if err != nil {
		return nil, err
	}
	defer db.Close()

	var p ProjectItem
	var pinnedInt int
	var execJSON sql.NullString
	query := `
	SELECT p.id, p.name, p.path, p.pinned, p.execution_json, p.created_at, p.updated_at,
	       (SELECT COUNT(*) FROM sessions s WHERE s.project_id = p.id) AS session_count
	FROM projects p WHERE p.id = ?
	`
	err = db.QueryRow(query, id).Scan(&p.ID, &p.Name, &p.Path, &pinnedInt, &execJSON, &p.CreatedAt, &p.UpdatedAt, &p.SessionCount)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("project not found: %s", id)
		}
		// 降级
		fb := `SELECT id, name, path, pinned, execution_json, created_at, updated_at, 0 FROM projects WHERE id = ?`
		err = db.QueryRow(fb, id).Scan(&p.ID, &p.Name, &p.Path, &pinnedInt, &execJSON, &p.CreatedAt, &p.UpdatedAt, &p.SessionCount)
		if err != nil {
			return nil, err
		}
	}
	p.Pinned = pinnedInt != 0
	if execJSON.Valid && strings.TrimSpace(execJSON.String) != "" {
		var exec ProjectExecution
		if err := json.Unmarshal([]byte(execJSON.String), &exec); err == nil {
			p.Execution = &exec
		}
	}
	return &p, nil
}

// CreateProject 新建项目
func (s *sqliteStore) CreateProject(p *ProjectItem) error {
	storeMu.Lock()
	defer storeMu.Unlock()

	db, err := s.openDB()
	if err != nil {
		return err
	}
	defer db.Close()

	now := time.Now()
	p.CreatedAt = now
	p.UpdatedAt = now
	if p.ID == "" {
		p.ID = fmt.Sprintf("proj_%d", now.UnixNano())
	}

	pinnedInt := 0
	if p.Pinned {
		pinnedInt = 1
	}
	var execJSON string
	if p.Execution != nil {
		if data, err := json.Marshal(p.Execution); err == nil {
			execJSON = string(data)
		}
	}

	stmt := `INSERT INTO projects (id, name, path, pinned, execution_json, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`
	_, err = db.Exec(stmt, p.ID, p.Name, p.Path, pinnedInt, execJSON, p.CreatedAt, p.UpdatedAt)
	return err
}

// UpdateProject 更新项目信息
func (s *sqliteStore) UpdateProject(p *ProjectItem) error {
	storeMu.Lock()
	defer storeMu.Unlock()

	db, err := s.openDB()
	if err != nil {
		return err
	}
	defer db.Close()

	p.UpdatedAt = time.Now()
	pinnedInt := 0
	if p.Pinned {
		pinnedInt = 1
	}
	var execJSON string
	if p.Execution != nil {
		if data, err := json.Marshal(p.Execution); err == nil {
			execJSON = string(data)
		}
	}

	stmt := `UPDATE projects SET name = ?, path = ?, pinned = ?, execution_json = ?, updated_at = ? WHERE id = ?`
	res, err := db.Exec(stmt, p.Name, p.Path, pinnedInt, execJSON, p.UpdatedAt, p.ID)
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return fmt.Errorf("project not found: %s", p.ID)
	}
	return nil
}

// DeleteProject 删除项目（不物理删除对应的磁盘工作区目录）
func (s *sqliteStore) DeleteProject(id string) error {
	storeMu.Lock()
	defer storeMu.Unlock()

	db, err := s.openDB()
	if err != nil {
		return err
	}
	defer db.Close()

	stmt := `DELETE FROM projects WHERE id = ?`
	_, err = db.Exec(stmt, id)
	return err
}
