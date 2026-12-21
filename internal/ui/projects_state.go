package ui

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/project"
	"liyp.cc/cofellow/internal/sqliteutil"
	"liyp.cc/cofellow/locales"
	_ "modernc.org/sqlite"
)

// 项目清单持久化：新建项目要跨重启保留。
// 优先沉淀在统一的 SQLite 数据库 (~/.cofellow/db.sqlite) 的 projects 表中；
// 首次启动时自动幂等导入旧版 projects.json，不删除原文件。
// 与侧栏折叠偏好（ui-state.json）分开：项目是业务实体，UI 折叠只是展示偏好。

type projectFile struct {
	Projects []*ProjectItem `json:"projects"`
}

var projectsFileMu sync.Mutex

// projectsStatePath 项目清单文件路径（仅用于老数据迁移与安全检查）。
func projectsStatePath() string {
	return filepath.Join(config.AppHome(), "projects.json")
}

func openProjectsDBLocked() (*sql.DB, error) {
	dbPath := config.DBPath()
	if err := os.MkdirAll(filepath.Dir(dbPath), 0755); err != nil {
		return nil, fmt.Errorf("create db dir: %w", err)
	}
	db, err := sql.Open("sqlite", sqliteutil.DSN(dbPath))
	if err != nil {
		return nil, err
	}
	schema := `
	CREATE TABLE IF NOT EXISTS storage_migrations (
		id TEXT PRIMARY KEY,
		applied_at TIMESTAMP NOT NULL
	);
	CREATE TABLE IF NOT EXISTS projects (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL,
		path TEXT NOT NULL,
		pinned INTEGER NOT NULL DEFAULT 0,
		execution_json TEXT,
		sort_order INTEGER NOT NULL DEFAULT 0,
		created_at TIMESTAMP NOT NULL,
		updated_at TIMESTAMP NOT NULL
	);
	-- 辅助对话页签的跨启动记录：只存身份与编号，消息以 child 会话历史为准。
	CREATE TABLE IF NOT EXISTS side_chat_tabs (
		parent_session_id TEXT NOT NULL,
		child_session_id TEXT PRIMARY KEY,
		ordinal INTEGER NOT NULL DEFAULT 0
	);
	`
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init projects schema: %w", err)
	}
	// 旧库没有 sort_order；与内核 Store 共用同一次幂等迁移。
	// 索引必须在补列之后建，否则旧表会在 CREATE INDEX 处直接报 no such column。
	project.EnsureProjectSortOrder(db)
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_projects_sort ON projects(pinned DESC, sort_order ASC)`)
	return db, nil
}

// loadProjectsFromLegacyJSONLocked 读取旧版 JSON 项目清单（仅供无损迁移使用，严禁删除原文件）。
func loadProjectsFromLegacyJSONLocked() []*ProjectItem {
	data, err := os.ReadFile(projectsStatePath())
	if err != nil {
		return nil
	}
	var parsed projectFile
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil
	}
	return parsed.Projects
}

// LoadProjects 读取项目清单。
//
// 收口至内核 project.Store（SQLite projects 表）；如果初始化异常则回退读取旧版 json。
func LoadProjects() []*ProjectItem {
	projectsFileMu.Lock()
	defer projectsFileMu.Unlock()

	store := project.NewStore()
	list, err := store.ListProjects()
	if err == nil && list != nil {
		// Store 返回的是「展示顺序」（置顶优先）；ChatApp.Projects 保存的是基础顺序，
		// 置顶只在侧栏渲染投影里浮到顶部。不在这里还原基础顺序的话，一次保存就会把
		// 置顶造成的位移固化进 sort_order，取消置顶后回不到原位。
		sort.SliceStable(list, func(i, j int) bool { return list[i].SortOrder < list[j].SortOrder })
		return list
	}
	return loadProjectsFromLegacyJSONLocked()
}

// ReloadProjects 从库重读项目清单，覆盖侧栏的内存投影。
//
// 谁需要它：项目表可能被**别的入口**写过——最典型的是手机经内嵌 webapi
// 的 POST /api/projects 直写同一张 SQLite 表。那种写入不经过本进程的
// AddProject，app.Projects 仍是启动时的旧快照，侧栏看不到新项目，直到重启。
// webapi 写成功后会经 Mounted.OnProjectsChanged 回调到这里。
//
// 为什么以库为准整表覆盖、而不是做增量合并：库是项目的唯一事实来源，
// 桌面与手机写的是同一张表；合并两份快照反而会把"谁新谁旧"的判断引入
// 渲染路径。调用方负责切到 UI 线程（Dispatcher），这里不再自己判线程。
func (app *ChatApp) ReloadProjects() {
	list := LoadProjects()
	app.mu.Lock()
	app.Projects = list
	app.mu.Unlock()
}

// backgroundWriteWG 跟踪「后台异步写盘」的进行中数量。
//
// 为什么需要它：几处写盘为了不阻塞输入会丢进 goroutine（项目偏好、侧栏状态等）。
// 但写盘是「最后一步」，进程退出或测试清理临时目录时它可能还没开始。表现就是
// TempDir RemoveAll 报 directory not empty——文件在清理之后才写进去，或者退出时丢写。
// 用一个可等待的计数器把这类写入纳入生命周期：测试 Cleanup 与宿主退出前调用
// WaitBackgroundWrites，保证不丢写、不留残影。
var backgroundWriteWG sync.WaitGroup

// SaveProjects 原子写回项目清单到 SQLite。
//
// 写盘经 config.GuardedWrite：测试进程若没隔离 AppHome 会直接报错，
// 避免污染用户真实数据。
func SaveProjects(projects []*ProjectItem) error {
	projectsFileMu.Lock()
	defer projectsFileMu.Unlock()

	return config.GuardedWrite("projects.json", func() error {
		db, err := openProjectsDBLocked()
		if err != nil {
			return err
		}
		defer db.Close()

		return saveProjectsToDBLocked(db, projects)
	})
}

// SaveProjectsAsync 在后台写回项目清单，并把这次写入登记到 projectsWriteWG。
//
// 调用方本来就要开 goroutine（不阻塞输入区）；统一走这里才能保证
// WaitProjectsWrites 覆盖到全部异步写盘。
func SaveProjectsAsync(projects []*ProjectItem) {
	backgroundWriteWG.Add(1)
	go func() {
		defer backgroundWriteWG.Done()
		_ = SaveProjects(projects)
	}()
}

// WaitBackgroundWrites 等待全部后台异步写盘完成。
//
// 用途：测试 Cleanup 删除临时 AppHome 之前、宿主退出保存草稿之后。
// 不等待时写入会落在「目录已被删掉」之后，表现为 TempDir cleanup 报
// directory not empty，或进程退出时丢写。
func WaitBackgroundWrites() {
	backgroundWriteWG.Wait()
}

// saveProjectsToDBLocked 在事务内原子更新 projects 表。
//
// 内存里的切片顺序就是项目的基础顺序（置顶只在渲染投影里浮到顶部），
// 落盘时写入 sort_order，读取端不再依赖 updated_at 猜顺序。时间戳按项目
// 自身事实保留（新建时由 CreateProject/AddProject 填好），整表重插不再把
// 它们统统改写成 now，否则「最近更新」这一列就失去意义。
func saveProjectsToDBLocked(db *sql.DB, projects []*ProjectItem) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec("DELETE FROM projects"); err != nil {
		return err
	}

	now := time.Now()
	stmt, err := tx.Prepare("INSERT INTO projects (id, name, path, pinned, execution_json, sort_order, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)")
	if err != nil {
		return err
	}
	defer stmt.Close()

	for i, p := range projects {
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
		createdAt, updatedAt := p.CreatedAt, p.UpdatedAt
		if createdAt.IsZero() {
			createdAt = now
		}
		if updatedAt.IsZero() {
			updatedAt = now
		}
		if _, err := stmt.Exec(p.ID, p.Name, p.Path, pinnedInt, execJSON, i, createdAt, updatedAt); err != nil {
			return err
		}
	}

	return tx.Commit()
}

// uniqueProjectID 生成不重复的项目 ID：优先用名称，冲突时追加序号。
// 调用方需自行持锁。
func (app *ChatApp) uniqueProjectID(name string) string {
	id := name
	for i := 2; ; i++ {
		conflict := false
		for _, p := range app.Projects {
			if p.ID == id || p.Name == name {
				conflict = true
				break
			}
		}
		if !conflict {
			return id
		}
		id = fmt.Sprintf("%s-%d", name, i)
	}
}

// AddProject 登记新项目：写内存列表 + 持久化，并默认展开。
// 新项目放在列表最前面（原版侧栏新建的项目/任务都在顶部可见）。
func (app *ChatApp) AddProject(p *ProjectItem) {
	app.mu.Lock()
	app.Projects = append([]*ProjectItem{p}, app.Projects...)
	if app.ExpandedProjects == nil {
		app.ExpandedProjects = make(map[string]bool)
	}
	app.ExpandedProjects[p.ID] = true
	projects := append([]*ProjectItem(nil), app.Projects...)
	app.mu.Unlock()

	_ = SaveProjects(projects)
	app.saveSidebarState()
}

// RemoveProject 移除单个项目（对齐原版「移除」语义）：只从项目清单/侧栏移除，
// 会话退回「任务」区，不删除会话、记忆或磁盘文件。
func (app *ChatApp) RemoveProject(id string) {
	app.RemoveProjects([]string{id})
}

// RemoveProjects 批量移除项目。写盘与侧栏偏好各只做一次，避免批量操作留下中间态；
// 当前草稿与打开会话若属于被移除项目，先同步脱离，防止下一条消息把旧 ProjectID 写回。
func (app *ChatApp) RemoveProjects(ids []string) {
	if len(ids) == 0 {
		return
	}
	removed := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id != "" {
			removed[id] = true
		}
	}
	if len(removed) == 0 {
		return
	}

	app.mu.Lock()
	var remaining []*ProjectItem
	count := 0
	for _, p := range app.Projects {
		if removed[p.ID] {
			count++
			continue
		}
		remaining = append(remaining, p)
	}
	if count == 0 {
		app.mu.Unlock()
		return
	}
	app.Projects = remaining
	for id := range removed {
		delete(app.ExpandedProjects, id)
	}
	if removed[app.DraftProjectID] {
		app.DraftProjectID = ""
		app.DraftProjectName = ""
		app.DraftWorkspacePath = config.DefaultWorkspaceDir()
	}
	if app.CurrentSession != nil && removed[app.CurrentSession.ProjectID] {
		app.CurrentSession.ProjectID = ""
	}
	app.mu.Unlock()

	// 会话事实不在项目清单里：只改归属，不删会话。
	if app.SessionStore != nil {
		if list, err := app.SessionStore.ListSessions(); err == nil {
			for _, m := range list {
				if removed[m.ProjectID] {
					_ = app.SessionStore.UpdateSessionProjectAndGroup(m.ID, "", m.GroupID)
				}
			}
			app.invalidateSessionMetaCache()
		}
	}

	_ = SaveProjects(remaining)
	app.saveSidebarState()
	app.mu.Lock()
	app.SettingsDraft.ProjectManager.clear()
	app.StatusMessage = locales.ProjectsRemoved(count)
	app.mu.Unlock()
	app.toast(feedback.ToastSuccess, locales.ProjectsRemovedTitle(), locales.ProjectsRemoved(count))
}

// UpdateProject 保存编辑项目弹窗的改动（名称与源文件夹），并同步所有引用点。
//
// 项目 ID 不变：会话归属、记忆哈希、worktree 布局都按 ID/路径引用项目，
// 换 ID 等于把这些关系全断掉。改名只影响展示；换路径要连带把「会话用的就是旧路径」
// 的那些会话一起迁到新目录，否则它们会挂着已不存在的 cwd。
func (app *ChatApp) UpdateProject(id, name, path string) error {
	name = strings.TrimSpace(name)
	path = strings.TrimSpace(path)
	if name == "" {
		return fmt.Errorf("%s", locales.ProjectsNameRequired())
	}
	if path == "" {
		return fmt.Errorf("%s", locales.ProjectsSourceFolderRequired())
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("%s: %w", locales.ProjectsResolvePathFailed(), err)
	}
	path = abs
	if info, statErr := os.Stat(path); statErr != nil || !info.IsDir() {
		return fmt.Errorf("%s: %s", locales.ProjectsSourceFolderInvalid(), path)
	}

	app.mu.Lock()
	var target *ProjectItem
	for _, p := range app.Projects {
		if p.ID == id {
			target = p
			continue
		}
		// 同一路径不允许被两个项目占用（与新建时的校验一致）。
		if p.Path == path {
			app.mu.Unlock()
			return fmt.Errorf("%s", locales.ProjectsFolderTaken(p.Name))
		}
	}
	if target == nil {
		app.mu.Unlock()
		return fmt.Errorf("%s", locales.ProjectsNotFound())
	}

	oldName, oldPath := target.Name, target.Path
	target.Name = name
	target.Path = path
	target.UpdatedAt = time.Now()

	// 草稿正引用这个项目时，头部 chip 与提交路径都要跟着换。
	if app.DraftProjectID == id {
		app.DraftProjectName = name
		app.DraftWorkspacePath = path
	}
	projects := append([]*ProjectItem(nil), app.Projects...)
	app.mu.Unlock()

	if err := SaveProjects(projects); err != nil {
		return fmt.Errorf("%s: %w", locales.ProjectsSaveFailed(), err)
	}

	// 会话的工作目录是复制值，不随项目改动；只有「原来就指向旧路径」的会话才跟随迁移。
	if oldPath != path && app.SessionStore != nil {
		if list, err := app.SessionStore.ListSessions(); err == nil {
			for _, m := range list {
				if m.ProjectID == id && filepath.Clean(m.WorkspacePath) == filepath.Clean(oldPath) {
					_ = app.SessionStore.UpdateSessionWorkspacePath(m.ID, path)
				}
			}
			app.invalidateSessionMetaCache()
		}
	}

	app.mu.Lock()
	app.StatusMessage = locales.ProjectsUpdated(name)
	app.mu.Unlock()
	if oldName != name {
		app.toast(feedback.ToastSuccess, locales.ProjectsUpdatedTitle(), oldName+" → "+name)
	} else {
		app.toast(feedback.ToastSuccess, locales.ProjectsUpdatedTitle(), name)
	}
	return nil
}

// moveProjectItem 把 draggedID 移到 targetID 的前面或后面，返回新切片（不改入参）。
//
// 对齐原版 ZCode 的重排口径：只在同一置顶区内重排，跨置顶边界直接拒绝
// （原版 index.tsx 的 reorder 遇到 source.pinned !== target.pinned 直接 return）。
// 置顶 / 非置顶两条链各自独立排序，靠「置顶只在渲染投影里浮顶」维持两组互不干扰。
//
// 返回 nil 表示「什么都不做」：拖动自身、两个 ID 有一个不在清单里（孤儿项目、
// 已被删除）、跨置顶区、或移动后顺序与原来一致。
func moveProjectItem(projects []*ProjectItem, draggedID, targetID string, after bool) []*ProjectItem {
	if draggedID == "" || targetID == "" || draggedID == targetID {
		return nil
	}
	from, to := -1, -1
	for i, p := range projects {
		if p == nil {
			continue
		}
		switch p.ID {
		case draggedID:
			from = i
		case targetID:
			to = i
		}
	}
	if from < 0 || to < 0 {
		return nil
	}
	// 跨置顶区不重排：置顶项只能在置顶区内挪，普通项只能在普通区内挪。
	if projects[from].Pinned != projects[to].Pinned {
		return nil
	}

	moved := projects[from]
	rest := make([]*ProjectItem, 0, len(projects)-1)
	rest = append(rest, projects[:from]...)
	rest = append(rest, projects[from+1:]...)

	// 在去掉被拖项之后的切片里重新定位目标，避免 from < to 时的下标偏移。
	insert := -1
	for i, p := range rest {
		if p != nil && p.ID == targetID {
			insert = i
			break
		}
	}
	if insert < 0 {
		return nil
	}
	if after {
		insert++
	}

	out := make([]*ProjectItem, 0, len(projects))
	out = append(out, rest[:insert]...)
	out = append(out, moved)
	out = append(out, rest[insert:]...)

	// 顺序没变：不必落盘，也不该触发重渲染。
	changed := false
	for i := range out {
		if out[i] != projects[i] {
			changed = true
			break
		}
	}
	if !changed {
		return nil
	}
	return out
}

// MoveProject 把项目拖到另一个项目的前面或后面，并落盘。
//
// 顺序是显式展示偏好（projects.sort_order），不是「最近更新」：落盘后重启顺序稳定。
// 拖拽是低频的一次性操作，同步写盘即可把失败反馈给用户（不会卡输入）。
func (app *ChatApp) MoveProject(draggedID, targetID string, after bool) bool {
	app.mu.Lock()
	moved := moveProjectItem(app.Projects, draggedID, targetID, after)
	if moved == nil {
		app.mu.Unlock()
		return false
	}
	previous := app.Projects
	app.Projects = moved
	projects := append([]*ProjectItem(nil), app.Projects...)
	app.mu.Unlock()

	if err := SaveProjects(projects); err != nil {
		// 回滚内存顺序：不留「界面已换序、库里还是旧的」这种重启即复原的假象。
		app.mu.Lock()
		app.Projects = previous
		app.StatusMessage = locales.ProjectsSortSaveFailed() + err.Error()
		app.mu.Unlock()
		return false
	}
	return true
}
