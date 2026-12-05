package webapi

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/types"
)

// 产物读取：/api/artifacts/{sessionID}/{callID}/{artifactID}
//
// callID 正常是工具调用 ID；模型直出的图片没有工具调用，约定用
// "generated" 定位 assistant 消息上的 Artifacts（见 assistantArtifactCallID）。
//
// 只允许读取会话产物目录（~/.cofellow/artifacts/<sessionID>）下的文件：
// 工具可以把任意工作区文件登记成产物，但 Web/手机端不该因此获得一个
// 「按路径读主机任意文件」的接口。桌面端直接走本地路径预览，不经过这里。

// assistantArtifactCallID 是模型直出图片在 URL 里的占位 callID。
const assistantArtifactCallID = "generated"

func (s *Server) handleArtifactByID(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	rel := strings.TrimPrefix(r.URL.Path, "/api/artifacts/")
	parts := strings.Split(strings.Trim(rel, "/"), "/")
	if len(parts) != 3 {
		writeError(w, http.StatusBadRequest, "expected /api/artifacts/{sessionID}/{callID}/{artifactID}")
		return
	}
	sessionID, callID, artifactID := parts[0], parts[1], parts[2]
	if sessionID == "" || callID == "" || artifactID == "" {
		writeError(w, http.StatusBadRequest, "sessionID, callID and artifactID are required")
		return
	}

	sess, err := s.store.LoadSession(sessionID)
	if err != nil || sess == nil {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}

	artifact, ok := findSessionArtifact(sess.Messages, callID, artifactID)
	if !ok {
		writeError(w, http.StatusNotFound, "artifact not found")
		return
	}

	root := config.ArtifactsDir(sessionID)
	if !pathWithinRoot(artifact.Path, root) {
		writeError(w, http.StatusForbidden, "artifact is outside the session artifact directory")
		return
	}

	if artifact.MIME != "" {
		w.Header().Set("Content-Type", artifact.MIME)
	}
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeFile(w, r, artifact.Path)
}

func findSessionArtifact(messages []types.ModelMessage, callID, artifactID string) (types.ToolArtifact, bool) {
	for _, m := range messages {
		if callID == assistantArtifactCallID {
			// 模型直出图片挂在 assistant 消息上；同一轮可能有多个步骤各出图。
			if m.Role != types.RoleAssistant {
				continue
			}
		} else if m.Role != types.RoleTool || m.ToolCallID != callID {
			continue
		}
		for _, a := range m.Artifacts {
			if a.ID == artifactID {
				return a, true
			}
		}
	}
	return types.ToolArtifact{}, false
}

// pathWithinRoot 判断 path 是否落在 root 内（解析软链后比较）。
func pathWithinRoot(path, root string) bool {
	if strings.TrimSpace(path) == "" || strings.TrimSpace(root) == "" {
		return false
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	resolvedPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(resolvedRoot, resolvedPath)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	stat, err := os.Stat(resolvedPath)
	return err == nil && stat.Mode().IsRegular()
}
