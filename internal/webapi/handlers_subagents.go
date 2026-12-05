package webapi

import (
	"net/http"
	"strings"

	"liyp.cc/cofellow/internal/agent/service"
)

// handleSessionSubagents 返回某个会话派生的子智能体列表。
//
// 响应形状对齐原版 ZCode 的 listSessionSubagents：
//
//	{ "items": [ { childSessionId, agentId, subagentType, title, status, ... } ] }
//
// 客户端拿 childSessionId 直接打开只读详情页（复用 /api/sessions/{id}
// 与 /api/sessions/{id}/events），不需要任何子智能体专用协议。
func (s *Server) handleSessionSubagents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	id := extractSessionID(r.URL.Path, "/api/sessions/")
	id = strings.TrimSuffix(id, "/subagents")
	if id == "" {
		writeError(w, http.StatusBadRequest, "session id is required")
		return
	}

	items, err := s.service.ListSubagents(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		// 空列表固定编码成 []：nil 切片会序列化成 null，前端得为两种空值写分支。
		items = []service.SubagentSummary{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
