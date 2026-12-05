package ui

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"liyp.cc/cofellow/internal/config"
)

// uiStateMu 串行化侧栏偏好写盘。
// 不能用「每次改动起一个 goroutine 各写一遍」：并发写会让后完成的旧快照覆盖新状态，
// 表现为重启后偶发没恢复到上次的展开态。
var uiStateMu sync.Mutex

// 侧栏折叠状态与草稿在两次启动之间保持。
// 优先沉淀在统一的 SQLite 数据库 (~/.cofellow/db.sqlite) 的 ui_settings 与 input_drafts 表中，
// 提供真正的单行原子更新与 ACID 保护。

// sidebarState 侧栏持久化偏好 + 按会话 Composer 草稿。
// Drafts 的键是 sessionId（新任务态为 __new_task__），值就是输入框原文。
type sidebarState struct {
	ProjectsExpanded bool              `json:"projectsExpanded"`
	TasksExpanded    bool              `json:"tasksExpanded"`
	ShowMoreTasks    bool              `json:"showMoreTasks"`
	ExpandedProjects map[string]bool   `json:"expandedProjects"`
	Drafts           map[string]string `json:"drafts,omitempty"`
	// SidebarView 是侧栏任务区的视图（projects/grouped/timeline/unread，见 sidebar_filter.go）。
	// 缺字段或未知值回落到 projects，已有用户的 ui-state.json 不需要迁移。
	SidebarView string `json:"sidebarView,omitempty"`
	// OnboardingDone 标记首启引导已结束（点过「跳过」或完成导入）。
	// 缺字段按 false 处理：已有用户的 ui-state.json 没有这个键，会再看一次引导；
	// 引导不阻塞，跳过即永久消失，因此不需要额外的迁移逻辑。
	OnboardingDone bool `json:"onboardingDone,omitempty"`
}

// sidebarStatePath 侧栏偏好文件路径。
func sidebarStatePath() string {
	return filepath.Join(config.AppHome(), "ui-state.json")
}

// loadSidebarStateFromLegacyJSON 从旧版 ui-state.json 读取（仅用于无损导入，严禁自动删除）。
func loadSidebarStateFromLegacyJSON() *sidebarState {
	data, err := os.ReadFile(sidebarStatePath())
	if err != nil {
		return nil
	}
	var parsed sidebarState
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil
	}
	return &parsed
}

// loadSidebarState 读取上次退出时的侧栏状态与草稿。
// 优先从 SQLite 读取；若 SQLite 无数据且存在旧版 JSON，则自动执行幂等导入。
func loadSidebarState() *sidebarState {
	db, err := openProjectsDBLocked()
	if err != nil {
		return loadSidebarStateFromLegacyJSON()
	}
	defer db.Close()

	schema := `
	CREATE TABLE IF NOT EXISTS ui_settings (
		id INTEGER PRIMARY KEY CHECK (id = 1),
		projects_expanded INTEGER NOT NULL DEFAULT 1,
		tasks_expanded INTEGER NOT NULL DEFAULT 1,
		show_more_tasks INTEGER NOT NULL DEFAULT 0,
		expanded_projects_json TEXT,
		sidebar_view TEXT,
		onboarding_done INTEGER NOT NULL DEFAULT 0,
		updated_at TIMESTAMP NOT NULL
	);
	CREATE TABLE IF NOT EXISTS input_drafts (
		session_id TEXT PRIMARY KEY,
		draft_text TEXT NOT NULL,
		updated_at TIMESTAMP NOT NULL
	);
	`
	if _, err := db.Exec(schema); err != nil {
		return loadSidebarStateFromLegacyJSON()
	}

	var pExp, tExp, smTasks, onDone int
	var expProjJSON, sideView sql.NullString
	row := db.QueryRow("SELECT projects_expanded, tasks_expanded, show_more_tasks, expanded_projects_json, sidebar_view, onboarding_done FROM ui_settings WHERE id = 1")
	err = row.Scan(&pExp, &tExp, &smTasks, &expProjJSON, &sideView, &onDone)
	if err != nil {
		legacy := loadSidebarStateFromLegacyJSON()
		if legacy != nil {
			_ = saveSidebarStateToDB(db, legacy)
			return legacy
		}
		return nil
	}

	st := &sidebarState{
		ProjectsExpanded: pExp != 0,
		TasksExpanded:    tExp != 0,
		ShowMoreTasks:    smTasks != 0,
		ExpandedProjects: make(map[string]bool),
		Drafts:           make(map[string]string),
		SidebarView:      sideView.String,
		OnboardingDone:   onDone != 0,
	}
	if expProjJSON.Valid && expProjJSON.String != "" {
		_ = json.Unmarshal([]byte(expProjJSON.String), &st.ExpandedProjects)
	}

	draftRows, err := db.Query("SELECT session_id, draft_text FROM input_drafts")
	if err == nil {
		defer draftRows.Close()
		for draftRows.Next() {
			var sid, dtext string
			if err := draftRows.Scan(&sid, &dtext); err == nil {
				st.Drafts[sid] = dtext
			}
		}
	}
	// 兼容备份可能比 SQLite 更新，也可能来自旧版本；onboardingDone 只会 0→1，
	// 读取时做 OR 合并，避免任一存储被旧值覆盖后重复弹出首启引导。
	if legacy := loadSidebarStateFromLegacyJSON(); legacy != nil && legacy.OnboardingDone {
		st.OnboardingDone = true
	}
	return st
}

// saveSidebarStateToDB 将状态原子写入 SQLite
func saveSidebarStateToDB(db *sql.DB, st *sidebarState) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	pExp := 0
	if st.ProjectsExpanded {
		pExp = 1
	}
	tExp := 0
	if st.TasksExpanded {
		tExp = 1
	}
	smTasks := 0
	if st.ShowMoreTasks {
		smTasks = 1
	}
	onDone := 0
	if st.OnboardingDone {
		onDone = 1
	}
	expProjJSON, _ := json.Marshal(st.ExpandedProjects)

	now := time.Now()
	_, err = tx.Exec(`
	INSERT INTO ui_settings (id, projects_expanded, tasks_expanded, show_more_tasks, expanded_projects_json, sidebar_view, onboarding_done, updated_at)
	VALUES (1, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(id) DO UPDATE SET
		projects_expanded = excluded.projects_expanded,
		tasks_expanded = excluded.tasks_expanded,
		show_more_tasks = excluded.show_more_tasks,
		expanded_projects_json = excluded.expanded_projects_json,
		sidebar_view = excluded.sidebar_view,
		-- onboardingDone 是单调事实：旧进程/旧快照的 false 不能覆盖 true。
		onboarding_done = MAX(ui_settings.onboarding_done, excluded.onboarding_done),
		updated_at = excluded.updated_at
	`, pExp, tExp, smTasks, string(expProjJSON), st.SidebarView, onDone, now)
	if err != nil {
		return err
	}

	// 更新草稿
	if _, err := tx.Exec("DELETE FROM input_drafts"); err != nil {
		return err
	}
	if len(st.Drafts) > 0 {
		stmt, err := tx.Prepare("INSERT INTO input_drafts (session_id, draft_text, updated_at) VALUES (?, ?, ?)")
		if err != nil {
			return err
		}
		defer stmt.Close()
		for sid, dtext := range st.Drafts {
			if _, err := stmt.Exec(sid, dtext, now); err != nil {
				return err
			}
		}
	}

	err = tx.Commit()
	return err
}

func saveSidebarStateLegacyFile(st *sidebarState) {
	// 旧 JSON 只是兼容备份，同样不能让 false 覆盖已有的 true。
	if legacy := loadSidebarStateFromLegacyJSON(); legacy != nil && legacy.OnboardingDone {
		st.OnboardingDone = true
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return
	}
	dir := filepath.Dir(sidebarStatePath())
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, ".ui-state-*")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return
	}
	if err := tmp.Close(); err != nil {
		return
	}
	_ = os.Rename(tmpName, sidebarStatePath())
}

// saveSidebarState 把侧栏状态写回磁盘（SQLite 为主事实源，附带兼容 JSON 文件）。
// captureSidebarState 把需要持久化的 UI 状态收拢成快照（map 复制副本）。
// 同步路径（saveSidebarState）与写方同 goroutine，可直接调用；
// **异步**落盘必须先在 app.mu 内调用本函数收好快照，再在锁外 persist。
func (app *ChatApp) captureSidebarState() sidebarState {
	st := sidebarState{
		TasksExpanded:    app.TasksExpanded,
		ShowMoreTasks:    app.ShowMoreTasks,
		SidebarView:      persistedSidebarView(app.SidebarFilter.View),
		OnboardingDone:   app.onboardingDone,
		ProjectsExpanded: app.ProjectsExpanded,
	}
	// map 一律复制：goroutine 落盘期间 UI 线程还会写这两个 map，
	// 直接引用活 map 迭代会数据竞态（-race 实测，K2.5 顺带修复）。
	if app.ExpandedProjects != nil {
		st.ExpandedProjects = make(map[string]bool, len(app.ExpandedProjects))
		for k, v := range app.ExpandedProjects {
			st.ExpandedProjects[k] = v
		}
	}
	if app.InputDrafts != nil {
		st.Drafts = make(map[string]string, len(app.InputDrafts))
		for k, v := range app.InputDrafts {
			st.Drafts[k] = v
		}
	}
	return st
}

// persistSidebarState 把状态快照落盘（SQLite 优先 + 兼容 JSON 备份）。
func (app *ChatApp) persistSidebarState(st sidebarState) {
	uiStateMu.Lock()
	defer uiStateMu.Unlock()

	// 写盘经 config.GuardedWrite：测试进程若把 AppHome 还原到真实目录，
	// 这里会拒绝写入，避免把 onboardingDone=false 等 UI 状态污染用户 profile。
	_ = config.GuardedWrite("ui-state.json", func() error {
		// 1. 优先事务落盘到 SQLite
		if db, err := openProjectsDBLocked(); err == nil {
			_ = saveSidebarStateToDB(db, &st)
			_ = db.Close()
		}

		// 2. 兼容写出备份 JSON
		saveSidebarStateLegacyFile(&st)
		return nil
	})
}

// saveSidebarState 同步落盘（UI 事件路径调用，与状态写方同 goroutine）。
// 不在这里取 app.mu：部分调用方已持锁，重入会死锁。
// 异步落盘必须用 saveSidebarStateAsync（goroutine 内锁内取快照），
// 不能提前拍快照再落盘——过期快照会把更新的状态覆盖回去。
func (app *ChatApp) saveSidebarState() {
	app.persistSidebarState(app.captureSidebarState())
}

// saveSidebarStateAsync 异步落盘：goroutine 内**锁内**取快照再写。
// 直接在 goroutine 里读活 map 会与 UI 写竞态；提前拍快照又会被
// 覆盖为过期状态（K2.5 实测缺陷），两者都不能要。
func (app *ChatApp) saveSidebarStateAsync() {
	// 登记到 backgroundWriteWG：否则测试清理临时 AppHome 时这次写盘可能还没落，
	// 表现为 TempDir RemoveAll 报 directory not empty；进程退出时也会丢写。
	backgroundWriteWG.Add(1)
	go func() {
		defer backgroundWriteWG.Done()
		app.mu.Lock()
		st := app.captureSidebarState()
		app.mu.Unlock()
		app.persistSidebarState(st)
	}()
}

// SaveDrafts 在窗口关闭前把按会话草稿落到 ui-state.json。
// 自绘关闭按钮会调用；系统强制杀进程时不保证执行。
func (app *ChatApp) SaveDrafts() {
	app.mu.Lock()
	defer app.mu.Unlock()
	app.saveSidebarState()
}

// ToggleAllProjects 折叠/展开全部项目：
// 只要有任一项目展开就全部收起，全收起时再点击则全部展开（与原版 Fold 按钮语义一致）。
func (app *ChatApp) ToggleAllProjects() {
	app.mu.Lock()
	defer app.mu.Unlock()

	anyExpanded := false
	for _, p := range app.Projects {
		if app.ExpandedProjects[p.ID] {
			anyExpanded = true
			break
		}
	}

	if anyExpanded {
		app.ExpandedProjects = make(map[string]bool)
		app.StatusMessage = "已折叠全部项目"
	} else {
		next := make(map[string]bool, len(app.Projects))
		for _, p := range app.Projects {
			next[p.ID] = true
		}
		app.ExpandedProjects = next
		app.StatusMessage = "已展开全部项目"
	}
	app.saveSidebarState()
}

// SetProjectsExpanded 设置「项目」分区展开态并持久化。
func (app *ChatApp) SetProjectsExpanded(expanded bool) {
	app.ProjectsExpanded = expanded
	app.saveSidebarState()
}

// SetTasksExpanded 设置「任务」分区展开态并持久化。
func (app *ChatApp) SetTasksExpanded(expanded bool) {
	app.TasksExpanded = expanded
	app.saveSidebarState()
}

// SetProjectExpanded 设置单个项目展开态并持久化。
func (app *ChatApp) SetProjectExpanded(id string, expanded bool) {
	app.mu.Lock()
	if app.ExpandedProjects == nil {
		app.ExpandedProjects = make(map[string]bool)
	}
	app.ExpandedProjects[id] = expanded
	app.mu.Unlock()
	app.saveSidebarState()
}

// AnyProjectExpanded 判断当前是否存在展开的项目（决定折叠按钮的语义与图标）。
func (app *ChatApp) AnyProjectExpanded() bool {
	app.mu.Lock()
	defer app.mu.Unlock()
	for _, p := range app.Projects {
		if app.ExpandedProjects[p.ID] {
			return true
		}
	}
	return false
}
