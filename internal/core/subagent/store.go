package subagent

import (
	"encoding/json"
	"fmt"
	"liyp.cc/cofellow/internal/config"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// StateFile 存储子智能体的停用名单与内置模型覆盖
type StateFile struct {
	DisabledAgentIDs               []string                  `json:"disabledAgentIds"`
	BuiltInModelSelectionOverrides map[string]ModelSelection `json:"builtInModelSelectionOverrides"`
}

// Store 负责子智能体磁盘持久化（用户 Markdown、工作区 Markdown、状态配置）
type Store struct {
	mu            sync.RWMutex
	appHome       string
	workspacePath string
	// pluginAgentDirs 是插件投影器注入的只读子代理目录（已展开的绝对路径）。
	// 与用户/工作区目录分开：插件目录不能被设置页写入，重投影时整体替换。
	pluginAgentDirs []string
}

// SetPluginAgentDirs 替换插件子代理目录列表。由 Runtime 在每次插件投影后调用。
// 传入的目录应该是已存在且经过启用态与门控筛选的；这里不做存在性检查，
// 但 LoadAll 会忽略读不到的目录。
func (s *Store) SetPluginAgentDirs(dirs []string) {
	clean := make([]string, 0, len(dirs))
	for _, d := range dirs {
		if trimmed := strings.TrimSpace(d); trimmed != "" {
			clean = append(clean, trimmed)
		}
	}
	s.mu.Lock()
	s.pluginAgentDirs = clean
	s.mu.Unlock()
}

// NewStore 创建子智能体存储器
func NewStore(appHome string, workspacePath string) *Store {
	if appHome == "" {
		appHome = config.AppHome()
	}
	return &Store{
		appHome:       appHome,
		workspacePath: workspacePath,
	}
}

// SetWorkspacePath 动态切换工作区路径
func (s *Store) SetWorkspacePath(p string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.workspacePath = p
}

// WatchDirs 返回需要热监听的子代理定义目录（用户 / 工作区 / 插件）。
//
// 只给监听器用来算指纹；目录可能不存在（用户从未创建），指纹函数会按空处理。
// 插件目录随投影整体替换，因此每次读取都取当前快照。
func (s *Store) WatchDirs() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	dirs := []string{s.userAgentsDir()}
	if ws := s.workspaceAgentsDir(); ws != "" {
		dirs = append(dirs, ws)
	}
	dirs = append(dirs, s.pluginAgentDirs...)
	return dirs
}

// StatePath 返回启用/模型覆盖状态文件路径（监听器一并纳入指纹：
// 设置页切换启用态后，外部进程改写该文件也应触发重载）。
func (s *Store) StatePath() string {
	return s.stateFilePath()
}

func (s *Store) userAgentsDir() string {
	return filepath.Join(s.appHome, "agents")
}

func (s *Store) stateFilePath() string {
	return filepath.Join(s.appHome, "v2", "agents-state.json")
}

func (s *Store) workspaceAgentsDir() string {
	if s.workspacePath == "" {
		return ""
	}
	return filepath.Join(s.workspacePath, ".zcode", "agents")
}

// readStateLocked 读取状态文件
func (s *Store) readStateLocked() StateFile {
	path := s.stateFilePath()
	data, err := os.ReadFile(path)
	if err != nil {
		return StateFile{
			DisabledAgentIDs:               []string{},
			BuiltInModelSelectionOverrides: make(map[string]ModelSelection),
		}
	}

	var sf StateFile
	if err := json.Unmarshal(data, &sf); err != nil {
		return StateFile{
			DisabledAgentIDs:               []string{},
			BuiltInModelSelectionOverrides: make(map[string]ModelSelection),
		}
	}
	if sf.DisabledAgentIDs == nil {
		sf.DisabledAgentIDs = []string{}
	}
	if sf.BuiltInModelSelectionOverrides == nil {
		sf.BuiltInModelSelectionOverrides = make(map[string]ModelSelection)
	}
	return sf
}

// writeStateLocked 原子写入状态文件
func (s *Store) writeStateLocked(sf StateFile) error {
	dir := filepath.Dir(s.stateFilePath())
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}

	data, err := json.MarshalIndent(sf, "", "  ")
	if err != nil {
		return err
	}

	return config.GuardedWrite("subagent state file", func() error {
		tmpFile, err := os.CreateTemp(dir, "agents-state-*.json.tmp")
		if err != nil {
			return err
		}
		tmpPath := tmpFile.Name()
		defer os.Remove(tmpPath)

		if _, err := tmpFile.Write(data); err != nil {
			_ = tmpFile.Close()
			return err
		}
		if err := tmpFile.Sync(); err != nil {
			_ = tmpFile.Close()
			return err
		}
		if err := tmpFile.Close(); err != nil {
			return err
		}

		return os.Rename(tmpPath, s.stateFilePath())
	})
}

// LoadAll 加载内置规格、用户规格、工作区规格，并应用停用状态和模型覆盖
func (s *Store) LoadAll() ([]SubagentSpec, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadAllLocked(s.workspaceAgentsDir(), s.pluginAgentDirs)
}

// LoadAllAt 按指定的执行目录与插件目录加载规格，不读取 Store 自己的
// workspace/plugin 快照。子代理派生时用它按父轮项目解析，而不是全局活动项目。
func (s *Store) LoadAllAt(workspacePath string, pluginDirs []string) ([]SubagentSpec, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	wsDir := ""
	if strings.TrimSpace(workspacePath) != "" {
		wsDir = filepath.Join(workspacePath, ".zcode", "agents")
	}
	return s.loadAllLocked(wsDir, pluginDirs)
}

func (s *Store) loadAllLocked(wsDir string, pluginDirs []string) ([]SubagentSpec, error) {
	state := s.readStateLocked()
	disabledSet := make(map[string]bool)
	for _, id := range state.DisabledAgentIDs {
		disabledSet[id] = true
	}

	var results []SubagentSpec

	// 1. 内置规格
	builtinSpecs := []SubagentSpec{
		{
			ID:           CreateAgentStateId(SourceBuiltin, ScopeBuiltin, "general-purpose"),
			Name:         "general-purpose",
			Type:         TypeGeneralPurpose,
			Description:  "通用子智能体，具备多步推理与代码编写能力",
			SystemPrompt: "You are a specialized subagent working on a delegated task. Focus strictly on the assigned task and provide a concise, factual final report.",
			MaxSteps:     15,
			Scope:        ScopeBuiltin,
			Source:       SourceBuiltin,
			Enabled:      true,
			ReadOnly:     true,
		},
		{
			ID:           CreateAgentStateId(SourceBuiltin, ScopeBuiltin, "explore"),
			Name:         "explore",
			Type:         TypeExplore,
			Description:  "代码与文件探索只读子智能体，仅具备只读工具权限，杜绝副作用污染",
			SystemPrompt: "You are an exploration subagent. Search and inspect the files or code thoroughly, synthesize your findings, and provide a clear structured summary without modifying any files. Use glob for broad file pattern matching, grep for searching file contents, and bash only for read-only commands (ls, git status, git log, git diff, find, cat, head, tail). Prefer parallel tool calls for grepping and reading files.",
			AllowedTools: []string{"read", "diff", "bash", "glob", "grep", "web_fetch", "WebSearch", "TodoWrite"},
			MaxSteps:     10,
			Scope:        ScopeBuiltin,
			Source:       SourceBuiltin,
			Enabled:      true,
			ReadOnly:     true,
		},
		{
			ID:           CreateAgentStateId(SourceBuiltin, ScopeBuiltin, "code-search"),
			Name:         "code-search",
			Type:         TypeCodeSearch,
			Description:  "代码符号与结构搜索子智能体",
			SystemPrompt: "You are a code search subagent. Locate the target symbols, definitions, and references, and report exact file paths and line numbers. Use glob to find candidate files, grep to search symbols and references, and bash only for read-only commands (ls, git status, git log, git diff, find, cat, head, tail).",
			AllowedTools: []string{"read", "diff", "bash", "glob", "grep"},
			MaxSteps:     8,
			Scope:        ScopeBuiltin,
			Source:       SourceBuiltin,
			Enabled:      true,
			ReadOnly:     true,
		},
	}

	for _, bs := range builtinSpecs {
		if ov, ok := state.BuiltInModelSelectionOverrides[string(bs.Type)]; ok {
			sel := ov
			bs.ModelSelection = &sel
		}
		results = append(results, bs)
	}

	// 2. 用户规格 (~/.cofellow/agents/*.md)
	userFiles, _ := s.listMarkdownFiles(s.userAgentsDir())
	for _, f := range userFiles {
		content, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		spec, err := ParseSubagentMarkdown(string(content), f, ScopeUser)
		if err != nil {
			continue
		}
		if disabledSet[spec.ID] {
			spec.Enabled = false
		}
		results = append(results, *spec)
	}

	// 3. 工作区规格 (.zcode/agents/*.md)
	if wsDir != "" {
		wsFiles, _ := s.listMarkdownFiles(wsDir)
		for _, f := range wsFiles {
			content, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			spec, err := ParseSubagentMarkdown(string(content), f, ScopeWorkspace)
			if err != nil {
				continue
			}
			results = append(results, *spec)
		}
	}

	// 4. 插件提供的规格（由插件投影器注入的只读目录列表）。
	// 插件目录是只读来源：来源标为 SourcePlugin、ScopeUser，不参与用户目录的增删。
	for _, dir := range pluginDirs {
		pluginFiles, _ := s.listMarkdownFiles(dir)
		for _, f := range pluginFiles {
			content, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			spec, err := ParseSubagentMarkdown(string(content), f, ScopeUser)
			if err != nil {
				continue
			}
			spec.Source = SourcePlugin
			results = append(results, *spec)
		}
	}

	return results, nil
}

func (s *Store) listMarkdownFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := strings.ToLower(e.Name())
		if strings.HasSuffix(name, ".md") || strings.HasSuffix(name, ".markdown") {
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(files)
	return files, nil
}

// CreateUserAgent 创建新的用户自定义子智能体
func (s *Store) CreateUserAgent(spec SubagentSpec) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := ValidateAgentName(spec.Name); err != nil {
		return err
	}
	if strings.TrimSpace(spec.Description) == "" {
		return fmt.Errorf("description cannot be empty")
	}
	if strings.TrimSpace(spec.SystemPrompt) == "" {
		return fmt.Errorf("system prompt cannot be empty")
	}

	dir := s.userAgentsDir()
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}

	filePath := filepath.Join(dir, spec.Name+".md")
	if _, err := os.Stat(filePath); err == nil {
		return fmt.Errorf("agent %q already exists", spec.Name)
	}

	spec.Scope = ScopeUser
	spec.Source = SourceUser
	spec.Path = filePath
	spec.Type = SubagentType(strings.ToLower(spec.Name))
	spec.ID = CreateAgentStateId(SourceUser, ScopeUser, spec.Name)
	spec.Enabled = true

	data, err := SerializeSubagentMarkdown(spec)
	if err != nil {
		return err
	}

	return config.GuardedWrite("create user subagent markdown", func() error {
		tmpFile, err := os.CreateTemp(dir, spec.Name+"-*.md.tmp")
		if err != nil {
			return err
		}
		tmpPath := tmpFile.Name()
		defer os.Remove(tmpPath)

		if _, err := tmpFile.Write(data); err != nil {
			_ = tmpFile.Close()
			return err
		}
		if err := tmpFile.Sync(); err != nil {
			_ = tmpFile.Close()
			return err
		}
		if err := tmpFile.Close(); err != nil {
			return err
		}
		return os.Rename(tmpPath, filePath)
	})
}

// UpdateUserAgent 更新用户自定义子智能体
func (s *Store) UpdateUserAgent(spec SubagentSpec) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if strings.TrimSpace(spec.Description) == "" {
		return fmt.Errorf("description cannot be empty")
	}
	if strings.TrimSpace(spec.SystemPrompt) == "" {
		return fmt.Errorf("system prompt cannot be empty")
	}

	filePath := spec.Path
	if filePath == "" {
		filePath = filepath.Join(s.userAgentsDir(), spec.Name+".md")
	}

	dir := filepath.Dir(filePath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}

	data, err := SerializeSubagentMarkdown(spec)
	if err != nil {
		return err
	}

	return config.GuardedWrite("update user subagent markdown", func() error {
		tmpFile, err := os.CreateTemp(dir, "subagent-update-*.md.tmp")
		if err != nil {
			return err
		}
		tmpPath := tmpFile.Name()
		defer os.Remove(tmpPath)

		if _, err := tmpFile.Write(data); err != nil {
			_ = tmpFile.Close()
			return err
		}
		if err := tmpFile.Sync(); err != nil {
			_ = tmpFile.Close()
			return err
		}
		if err := tmpFile.Close(); err != nil {
			return err
		}
		return os.Rename(tmpPath, filePath)
	})
}

// DeleteUserAgent 删除用户自定义子智能体
func (s *Store) DeleteUserAgent(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	filePath := filepath.Join(s.userAgentsDir(), name+".md")
	if _, err := os.Stat(filePath); os.IsNotExist(err) {
		// 尝试 case-insensitive 匹配
		files, _ := s.listMarkdownFiles(s.userAgentsDir())
		targetLower := strings.ToLower(name) + ".md"
		for _, f := range files {
			if strings.ToLower(filepath.Base(f)) == targetLower {
				filePath = f
				break
			}
		}
	}

	return config.GuardedWrite("delete user subagent markdown", func() error {
		_ = os.Remove(filePath)
		// 清理可能遗留在 disabled 中的 id
		state := s.readStateLocked()
		targetID := CreateAgentStateId(SourceUser, ScopeUser, name)
		var newDisabled []string
		for _, id := range state.DisabledAgentIDs {
			if id != targetID {
				newDisabled = append(newDisabled, id)
			}
		}
		if len(newDisabled) != len(state.DisabledAgentIDs) {
			state.DisabledAgentIDs = newDisabled
			_ = s.writeStateLocked(state)
		}
		return nil
	})
}

// SetAgentEnabled 切换 Agent 启用状态
func (s *Store) SetAgentEnabled(id string, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	state := s.readStateLocked()
	disabledSet := make(map[string]bool)
	for _, dID := range state.DisabledAgentIDs {
		disabledSet[dID] = true
	}

	if enabled {
		delete(disabledSet, id)
	} else {
		disabledSet[id] = true
	}

	var updated []string
	for dID := range disabledSet {
		updated = append(updated, dID)
	}
	sort.Strings(updated)
	state.DisabledAgentIDs = updated

	return s.writeStateLocked(state)
}

// SetBuiltInModelOverride 设置内置规格的模型覆盖
func (s *Store) SetBuiltInModelOverride(subType string, model ModelSelection) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	state := s.readStateLocked()
	if model.ModelID == "" && model.ProviderID == "" {
		delete(state.BuiltInModelSelectionOverrides, subType)
	} else {
		state.BuiltInModelSelectionOverrides[subType] = model
	}

	return s.writeStateLocked(state)
}
