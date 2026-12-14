package webapi

import (
	"encoding/json"
	"net/http"

	"liyp.cc/cofellow/internal/core/permission"
)

// handlePermissionResponse 处理工具调用权限审批确认
func (s *Server) handlePermissionResponse(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	var req struct {
		RequestID string `json:"requestId"`
		Kind      string `json:"kind"`  // "allow" | "deny"
		Scope     string `json:"scope"` // "once" | "session"
		Reason    string `json:"reason,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.RequestID == "" {
		writeError(w, http.StatusBadRequest, "requestId is required")
		return
	}

	decisionKind := permission.Allow
	if req.Kind == "deny" {
		decisionKind = permission.Deny
	}

	scope := permission.ScopeOnce
	if req.Scope == "session" {
		scope = permission.ScopeSession
	}

	err := s.service.RespondPermission(req.RequestID, permission.Decision{
		Kind:   decisionKind,
		Scope:  scope,
		Reason: req.Reason,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleQuestionsResponse 处理 Agent 澄清提问的用户回答
func (s *Server) handleQuestionsResponse(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	var req struct {
		SessionID string            `json:"sessionId"`
		RequestID string            `json:"requestId"`
		Answers   map[string]string `json:"answers"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.RequestID == "" || req.SessionID == "" {
		writeError(w, http.StatusBadRequest, "sessionId and requestId are required")
		return
	}

	err := s.service.RespondQuestions(req.SessionID, req.RequestID, req.Answers)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handlePlanApprovalResponse 处理实施方案的批准与驳回
func (s *Server) handlePlanApprovalResponse(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	var req struct {
		SessionID string `json:"sessionId"`
		RequestID string `json:"requestId"`
		Approved  bool   `json:"approved"`
		// Declined 显式忽略审批（Esc / 忽略），与 approved=false + reason 的
		// “驳回并给修改意见”不是同一语义：前者让本轮在工具结果后停止。
		Declined bool   `json:"declined,omitempty"`
		Reason   string `json:"reason,omitempty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.RequestID == "" || req.SessionID == "" {
		writeError(w, http.StatusBadRequest, "sessionId and requestId are required")
		return
	}

	var err error
	if req.Declined {
		err = s.service.DeclinePlanApproval(req.SessionID, req.RequestID)
	} else {
		err = s.service.RespondPlanApproval(req.SessionID, req.RequestID, req.Approved, req.Reason)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
