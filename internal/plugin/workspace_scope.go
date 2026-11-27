package plugin

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// NormalizeWorkspaceKey 把工作区/项目路径收敛成覆盖文件的键。
//
// 使用项目主目录（worktree 会话传源仓库）的绝对路径，保证同一项目下的
// worktree 共用一份项目级插件启停覆盖。
func NormalizeWorkspaceKey(workspacePath string) string {
	p := strings.TrimSpace(workspacePath)
	if p == "" {
		return ""
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	return filepath.Clean(p)
}

type workspaceOverridesFile struct {
	Version    int                        `json:"version"`
	Workspaces map[string]map[string]bool `json:"workspaces"`
}

func (s *Store) loadWorkspaceOverridesLocked() map[string]map[string]bool {
	data, err := os.ReadFile(s.workspaceOverridesPath)
	if err != nil {
		return nil
	}
	var f workspaceOverridesFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil
	}
	return f.Workspaces
}

func (s *Store) saveWorkspaceOverridesLocked(workspaces map[string]map[string]bool) error {
	if workspaces == nil {
		workspaces = map[string]map[string]bool{}
	}
	f := workspaceOverridesFile{Version: 1, Workspaces: workspaces}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return atomicWriteFile(s.workspaceOverridesPath, data)
}

// WorkspacePluginOverrides 返回某个项目显式设置的插件启停覆盖。
// 返回副本；没有覆盖时是 nil。
func (s *Store) WorkspacePluginOverrides(workspaceKey string) map[string]bool {
	key := NormalizeWorkspaceKey(workspaceKey)
	if key == "" {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	states := s.loadWorkspaceOverridesLocked()[key]
	if len(states) == 0 {
		return nil
	}
	out := make(map[string]bool, len(states))
	for id, enabled := range states {
		out[id] = enabled
	}
	return out
}

// SetPluginEnabledForWorkspace 写入项目级显式启停覆盖。
// 安装/缓存/安装记录仍是用户级；这里只影响该项目绑定时的投影。
func (s *Store) SetPluginEnabledForWorkspace(workspaceKey, pluginID string, enabled bool) error {
	key := NormalizeWorkspaceKey(workspaceKey)
	id := strings.TrimSpace(pluginID)
	if key == "" || id == "" {
		return fmt.Errorf("workspace key and plugin id are required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	workspaces := s.loadWorkspaceOverridesLocked()
	if workspaces == nil {
		workspaces = map[string]map[string]bool{}
	}
	states := workspaces[key]
	if states == nil {
		states = map[string]bool{}
		workspaces[key] = states
	}
	states[id] = enabled
	return s.saveWorkspaceOverridesLocked(workspaces)
}

// ClearPluginWorkspaceOverrides 删除某个项目的单个插件覆盖，恢复用户默认。
func (s *Store) ClearPluginWorkspaceOverrides(workspaceKey, pluginID string) error {
	key := NormalizeWorkspaceKey(workspaceKey)
	id := strings.TrimSpace(pluginID)
	if key == "" || id == "" {
		return fmt.Errorf("workspace key and plugin id are required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	workspaces := s.loadWorkspaceOverridesLocked()
	if workspaces == nil {
		return nil
	}
	states := workspaces[key]
	if states == nil {
		return nil
	}
	delete(states, id)
	if len(states) == 0 {
		delete(workspaces, key)
	}
	return s.saveWorkspaceOverridesLocked(workspaces)
}

// EffectivePluginsForWorkspace 在用户级 EffectivePlugins 上叠加项目覆盖。
// workspaceKey 为空时等价于 EffectivePlugins（用户视图）。
func (s *Store) EffectivePluginsForWorkspace(workspaceKey string) []EffectivePlugin {
	plugins := s.EffectivePlugins()
	overrides := s.WorkspacePluginOverrides(workspaceKey)
	if len(overrides) == 0 {
		return plugins
	}
	for i := range plugins {
		if enabled, ok := overrides[plugins[i].ID]; ok {
			plugins[i].Enabled = enabled
			plugins[i].EnabledSource = "workspace"
		}
	}
	return plugins
}
