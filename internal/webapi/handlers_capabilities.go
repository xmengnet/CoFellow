package webapi

import (
	"net/http"

	"zcode-go/internal/agent"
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
