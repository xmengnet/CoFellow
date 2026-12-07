package webapi

import (
	"net/http"
	"os"
	"strings"

	"liyp.cc/cofellow/internal/agent"
	"liyp.cc/cofellow/internal/command"
	"liyp.cc/cofellow/internal/config"
)

// handleSkills 返回当前所有已就绪并加载的 Agent 技能列表
func (s *Server) handleSkills(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	skills := s.runtime.SkillRegistry().List()
	res := make([]map[string]any, 0, len(skills))
	for _, sk := range skills {
		res = append(res, map[string]any{
			"name":        sk.Name,
			"description": sk.Description,
			"path":        sk.Path,
			"source":      string(sk.Source),
			"scope":       sk.Source.Scope(),
			"pluginName":  sk.PluginName,
			"enabled":     sk.Enabled,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"skills": res,
		"count":  len(res),
	})
}

// handleTools 返回核心工具清单与基础风险定义
func (s *Server) handleTools(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	tools := s.runtime.Registry.List()
	res := make([]map[string]any, 0, len(tools))
	for _, t := range tools {
		risk := agent.ToolRiskLevel(t.Name, nil)
		res = append(res, map[string]any{
			"name":        t.Name,
			"description": t.Description,
			"baseRisk":    risk,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"tools": res,
		"count": len(res),
	})
}

// handleCommands 返回内置命令、自定义命令与插件命令。
//
// 响应按 source 字段区分三类：
//   - builtin：internal/command 的权威目录（桌面 / CLI 读同一份）；
//   - custom：用户/工作区的 commands/*.md；
//   - plugin：已启用插件投影的命令。
//
// 移动端/Web 端只展示，不需要再自己维护一份内置命令名单。
func (s *Server) handleCommands(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.runtime == nil {
		writeError(w, http.StatusServiceUnavailable, "runtime unavailable")
		return
	}

	builtins := command.Available(command.Gate{})
	res := make([]map[string]any, 0, len(builtins)+8)
	for _, e := range builtins {
		res = append(res, map[string]any{
			"name":         e.Name,
			"usage":        e.Usage,
			"description":  e.Summary,
			"argumentHint": argumentHintFromUsage(e.Usage, e.Name),
			"aliases":      e.Aliases,
			"kind":         string(e.Kind),
			"source":       "builtin",
		})
	}

	// 自定义命令：与桌面端同一套发现规则（项目级优先于用户级）。
	if cwd, err := os.Getwd(); err == nil {
		dirs := command.CustomDirs(cwd, cwd, config.AppHome())
		for _, c := range command.LoadCustom(dirs) {
			res = append(res, map[string]any{
				"name":         c.Name,
				"description":  c.Description,
				"argumentHint": c.ArgumentHint,
				"source":       "custom",
				"scope":        c.Source,
			})
		}
	}

	for _, cmd := range s.runtime.PluginCommands() {
		res = append(res, map[string]any{
			"name":         cmd.Name,
			"fullName":     cmd.FullName,
			"description":  cmd.Description,
			"argumentHint": cmd.ArgumentHint,
			"pluginId":     cmd.PluginID,
			"source":       "plugin",
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"commands": res,
		"count":    len(res),
	})
}

// argumentHintFromUsage 从 usage 串里截出参数部分（"/model [list|…]" → "[list|…]"）。
func argumentHintFromUsage(usage, name string) string {
	trimmed := strings.TrimSpace(usage)
	prefix := "/" + name
	if !strings.HasPrefix(trimmed, prefix) {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(trimmed, prefix))
}
