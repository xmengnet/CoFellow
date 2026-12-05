package webapi

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/session"
)

// handleTruncate 截断会话历史到指定索引（不含），用于「编辑消息后重新发送」与回退。
// 内核拥有截断语义（service.TruncateAt），Web 端不直写 Messages，避免与执行路径分叉。
func (s *Server) handleTruncate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	id := extractSessionID(r.URL.Path, "/api/sessions/")
	id = strings.TrimSuffix(id, "/truncate")
	if id == "" {
		writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	var req struct {
		Index *int `json:"index"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Index == nil {
		writeError(w, http.StatusBadRequest, "index is required")
		return
	}

	if err := s.service.TruncateAt(id, *req.Index); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	snap, err := s.service.Snapshot(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

type sessionSearchHit struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	ProjectID  string `json:"projectId,omitempty"`
	UpdatedAt  string `json:"updatedAt"`
	Snippet    string `json:"snippet"`
	MatchedIn  string `json:"matchedIn"` // "title" | "body"
	MessageCnt int    `json:"messageCount"`
}

// handleSessionSearch 跨会话检索：标题命中优先，其次匹配历史正文（SQLite 单次查询）。
// 只返回轻量命中项（含上下文摘要），不返回完整历史，避免大响应。
func (s *Server) handleSessionSearch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if query == "" {
		writeError(w, http.StatusBadRequest, "q (query) is required")
		return
	}

	limit := 30
	if lStr := r.URL.Query().Get("limit"); lStr != "" {
		if parsed, err := strconv.Atoi(lStr); err == nil && parsed > 0 && parsed <= 200 {
			limit = parsed
		}
	}

	metas, err := s.store.ListSessions()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	metaByID := make(map[string]session.SessionMeta, len(metas))
	for _, m := range metas {
		metaByID[m.ID] = m
	}

	lowerQ := strings.ToLower(query)
	hits := make([]sessionSearchHit, 0, limit)
	seen := make(map[string]bool, limit)

	// 1. 标题命中优先
	for _, m := range metas {
		if len(hits) >= limit {
			break
		}
		if strings.Contains(strings.ToLower(m.Title), lowerQ) {
			hits = append(hits, sessionSearchHit{
				ID:         m.ID,
				Title:      m.Title,
				ProjectID:  m.ProjectID,
				UpdatedAt:  m.UpdatedAt.Format("2006-01-02T15:04:05Z07:00"),
				Snippet:    m.Title,
				MatchedIn:  "title",
				MessageCnt: m.MessageCount,
			})
			seen[m.ID] = true
		}
	}

	// 2. 正文命中（覆盖已归档/非标题命中会话）
	if len(hits) < limit {
		bodies := s.store.SearchBodies()
		ids := make([]string, 0, len(bodies))
		for id := range bodies {
			ids = append(ids, id)
		}
		sort.Strings(ids)

		for _, id := range ids {
			if len(hits) >= limit {
				break
			}
			if seen[id] {
				continue
			}
			body := bodies[id]
			idx := strings.Index(strings.ToLower(body), lowerQ)
			if idx < 0 {
				continue
			}
			m := metaByID[id]
			hits = append(hits, sessionSearchHit{
				ID:         id,
				Title:      m.Title,
				ProjectID:  m.ProjectID,
				UpdatedAt:  m.UpdatedAt.Format("2006-01-02T15:04:05Z07:00"),
				Snippet:    snippetAround(body, idx, len(query), 60),
				MatchedIn:  "body",
				MessageCnt: m.MessageCount,
			})
			seen[id] = true
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"query": query,
		"hits":  hits,
		"count": len(hits),
	})
}

// snippetAround 按 rune 边界截取命中位置前后窗口，避免切断多字节字符。
func snippetAround(body string, byteIdx, queryLen, window int) string {
	start := byteIdx - window
	if start < 0 {
		start = 0
	}
	// 向前对齐到合法 rune 边界
	for start > 0 && !utf8.RuneStart(body[start]) {
		start--
	}
	end := byteIdx + queryLen + window
	if end > len(body) {
		end = len(body)
	}
	for end < len(body) && !utf8.RuneStart(body[end]) {
		end++
	}
	snippet := strings.TrimSpace(body[start:end])
	snippet = strings.Join(strings.Fields(snippet), " ")
	if start > 0 {
		snippet = "…" + snippet
	}
	if end < len(body) {
		snippet += "…"
	}
	return snippet
}

// handleSkillByName 返回单个技能的完整详情（含 SKILL.md 正文）。
func (s *Server) handleSkillByName(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/api/skills/")
	name = strings.TrimSpace(name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "skill name is required")
		return
	}

	sk, ok := s.runtime.SkillRegistry().Get(name)
	if !ok || sk == nil {
		writeError(w, http.StatusNotFound, "skill not found")
		return
	}

	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{
			"name":        sk.Name,
			"description": sk.Description,
			"path":        sk.Path,
			"dir":         sk.Dir,
			"source":      string(sk.Source),
			"enabled":     sk.Enabled,
			"content":     sk.Content,
			"metadata":    sk.Metadata,
		})

	case http.MethodPatch, http.MethodPost:
		var req struct {
			Enabled *bool `json:"enabled"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Enabled == nil {
			writeError(w, http.StatusBadRequest, "enabled is required")
			return
		}
		// 插件技能随插件启停：单独关闭会和插件的启用态分裂。
		if strings.TrimSpace(sk.PluginName) != "" {
			writeError(w, http.StatusBadRequest, "plugin skills follow the plugin enable state")
			return
		}
		cfg, err := config.LoadConfig()
		if err != nil {
			cfg = config.DefaultConfig()
		}
		cfg.SetSkillEnabled(sk.Path, *req.Enabled)
		if err := config.SaveConfig(cfg); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.runtime.ReloadSkillsWithConfig(cfg)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"name":    sk.Name,
			"enabled": *req.Enabled,
		})

	case http.MethodDelete:
		// 插件技能只能随插件停用/卸载；删除由 Runtime 做受控根校验。
		if strings.TrimSpace(sk.PluginName) != "" {
			writeError(w, http.StatusBadRequest, "plugin skills cannot be deleted individually")
			return
		}
		if err := s.runtime.DeleteSkill(sk.Name, sk.Path); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": sk.Name})

	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}
