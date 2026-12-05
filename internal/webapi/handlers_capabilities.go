package webapi

import (
	"net/http"

	"liyp.cc/cofellow/internal/agent"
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

// handleCommands 返回已启用插件提供的斜杠命令。
//
// app 命令（/new、/settings…）是客户端本地动作，不在这里返回；移动端自己
// 维护一份并合并展示。未知/停用插件不会出现（Runtime 已按工作区过滤）。
func (s *Server) handleCommands(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.runtime == nil {
		writeError(w, http.StatusServiceUnavailable, "runtime unavailable")
		return
	}

	commands := s.runtime.PluginCommands()
	res := make([]map[string]any, 0, len(commands))
	for _, cmd := range commands {
		res = append(res, map[string]any{
			"name":         cmd.Name,
			"fullName":     cmd.FullName,
			"description":  cmd.Description,
			"argumentHint": cmd.ArgumentHint,
			"pluginId":     cmd.PluginID,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"commands": res,
		"count":    len(res),
	})
}
