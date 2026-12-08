package webapi

// handlers_buddies.go：伙伴管理接口。
//
// 只做 HTTP 投影：创建/查询/发消息/改身份/删除全部调用 internal/buddy.Service，
// 不在这里读写伙伴表或 Home 文件。鉴权沿用现有形态（默认回环；对外走 gateway）。

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"liyp.cc/cofellow/internal/buddy"
)

func (s *Server) handleBuddies(w http.ResponseWriter, r *http.Request) {
	if s.buddies == nil {
		writeError(w, http.StatusServiceUnavailable, "buddy service is not configured")
		return
	}
	switch r.Method {
	case http.MethodGet:
		list, err := s.buddies.List(r.Context())
		if err != nil {
			writeBuddyError(w, err)
			return
		}
		// 顺带下发孤儿遗留（库内已无 Profile、磁盘上还有 Home 与记忆）。
		//
		// 附加在同一响应里而不是新开路由：既有的桌面/手机客户端只读
		// buddies 与 count，多一个字段不会破坏它们；而新增路由需要三端
		// 各接一次，为一个低频的恢复入口不值得。
		//
		// 查询失败不影响主列表：孤儿信息是辅助信息，不能因为它让伙伴
		// 列表整体报错。
		response := map[string]any{
			"buddies": list,
			"count":   len(list),
		}
		if orphans, err := s.buddies.ListOrphans(r.Context()); err == nil && len(orphans) > 0 {
			response["orphans"] = orphans
			response["orphanCount"] = len(orphans)
		}
		writeJSON(w, http.StatusOK, response)
	case http.MethodPost:
		var in buddy.CreateInput
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		profile, err := s.buddies.Create(r.Context(), in)
		if err != nil {
			writeBuddyError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, profile)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// handleBuddyAvatarPresets 下发创建页可选的预设头像。
//
// 为什么由桌面下发而不是手机端自己拼：预设是「12 造型 × 7 色循环」这段
// 代码的结果（internal/buddy/avatar.go），手机端复制一份数组就一定会与
// 桌面漂移——桌面加造型、改默认头像后手机还在画旧的一组。这里只搬数据，
// 渲染仍按 token 走 BuddyAvatar 的矢量解析。
func (s *Server) handleBuddyAvatarPresets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	presets := buddy.AvatarPresets()
	writeJSON(w, http.StatusOK, map[string]any{
		"presets": presets,
		"default": buddy.DefaultAvatar,
		"count":   len(presets),
	})
}

func (s *Server) handleBuddyByID(w http.ResponseWriter, r *http.Request) {
	if s.buddies == nil {
		writeError(w, http.StatusServiceUnavailable, "buddy service is not configured")
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/api/buddies/")
	parts := strings.SplitN(rest, "/", 2)
	id := strings.TrimSpace(parts[0])
	action := ""
	if len(parts) == 2 {
		action = strings.Trim(parts[1], "/")
	}
	if id == "" {
		writeError(w, http.StatusBadRequest, "buddy id is required")
		return
	}

	switch action {
	case "":
		s.handleBuddyRoot(w, r, id)
	case "messages":
		s.handleBuddyMessages(w, r, id)
	case "interrupt":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if err := s.buddies.Interrupt(r.Context(), id); err != nil {
			writeBuddyError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case "files":
		s.handleBuddyFiles(w, r, id)
	default:
		writeError(w, http.StatusNotFound, "unknown buddy action")
	}
}

func (s *Server) handleBuddyRoot(w http.ResponseWriter, r *http.Request, id string) {
	switch r.Method {
	case http.MethodGet:
		profile, err := s.buddies.Get(r.Context(), id)
		if err != nil {
			writeBuddyError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"buddy":   profile,
			"homeDir": s.buddies.HomeDir(id),
		})
	case http.MethodPatch:
		var in buddy.UpdateInput
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		profile, err := s.buddies.Update(r.Context(), id, in)
		if err != nil {
			writeBuddyError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, profile)
	case http.MethodDelete:
		res, err := s.buddies.Delete(r.Context(), id)
		if err != nil {
			writeBuddyError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleBuddyMessages(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var in struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	res, err := s.buddies.Send(r.Context(), id, in.Text)
	if err != nil {
		writeBuddyError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleBuddyFiles(w http.ResponseWriter, r *http.Request, id string) {
	switch r.Method {
	case http.MethodGet:
		files, err := s.buddies.Files(r.Context(), id)
		if err != nil {
			writeBuddyError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, files)
	case http.MethodPut:
		var patch buddy.FilesPatch
		if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		if err := s.buddies.UpdateFiles(r.Context(), id, patch); err != nil {
			writeBuddyError(w, err)
			return
		}
		files, err := s.buddies.Files(r.Context(), id)
		if err != nil {
			writeBuddyError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, files)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// writeBuddyError 把领域错误映射成状态码：找不到 404，其余 400。
func writeBuddyError(w http.ResponseWriter, err error) {
	if errors.Is(err, buddy.ErrNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeError(w, http.StatusBadRequest, err.Error())
}
