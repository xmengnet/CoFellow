package webapi

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/tools/bash"
)

// backgroundOutputTailBytes 与桌面侧边栏一致：只回最近 32 KiB。
// 手机一秒一拉，整份日志（可能到 5 GiB）经由网关传回来既慢又无意义。
const backgroundOutputTailBytes = 32 * 1024

// backgroundTaskJSON 是后台任务的线上形状。
//
// 不直接序列化 bash.BackgroundTaskSnapshot：那是内核结构，字段名与时间格式
// 由 Go 决定（time.Time 会变成 RFC3339Nano 没错，但字段名是 ID/OutputPath），
// 客户端需要稳定的小驼峰契约，改内核字段不该顺手改协议。
type backgroundTaskJSON struct {
	ID          string `json:"id"`
	Command     string `json:"command"`
	Description string `json:"description,omitempty"`
	SessionID   string `json:"sessionId"`
	OutputPath  string `json:"outputPath,omitempty"`
	StartedAt   string `json:"startedAt"`
	FinishedAt  string `json:"finishedAt,omitempty"`
	Running     bool   `json:"running"`
	Canceled    bool   `json:"canceled,omitempty"`
	ExitCode    int    `json:"exitCode"`
}

// handleSessionBackgroundTasks 处理 /api/sessions/{id}/background-tasks[/...]：
//
//	GET  /api/sessions/{id}/background-tasks               → { items: [...] }
//	GET  /api/sessions/{id}/background-tasks/{taskId}/output → { output, truncated }
//	POST /api/sessions/{id}/background-tasks/{taskId}/stop  → { stopped, task }
//
// 路径由 routes.go 的 /api/sessions/ 前缀分支按 "background-tasks" 段分发进来。
// 任务必须属于路径上的会话：快照按 taskId 是全局表，不校验归属就会让
// 任何持有配对链接的手机读到别的会话的命令与输出。
func (s *Server) handleSessionBackgroundTasks(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/sessions/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) < 2 || parts[1] != "background-tasks" || parts[0] == "" {
		writeError(w, http.StatusNotFound, "api route not found")
		return
	}
	sessionID := parts[0]
	bg := s.backgroundManager()
	if bg == nil {
		writeError(w, http.StatusServiceUnavailable, "background tasks are not available")
		return
	}

	switch {
	case len(parts) == 2:
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.writeBackgroundTaskList(w, bg, sessionID)
	case len(parts) == 4 && parts[3] == "output":
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.writeBackgroundTaskOutput(w, bg, sessionID, parts[2])
	case len(parts) == 4 && parts[3] == "stop":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		s.stopBackgroundTask(w, bg, sessionID, parts[2])
	default:
		writeError(w, http.StatusNotFound, "api route not found")
	}
}

// backgroundManager 取运行时持有的后台执行器；无头测试宿主可能没有。
func (s *Server) backgroundManager() *bash.BackgroundManager {
	if s == nil || s.runtime == nil {
		return nil
	}
	return s.runtime.Background
}

// writeBackgroundTaskList 返回会话内的任务快照，按启动时间升序保证稳定顺序。
func (s *Server) writeBackgroundTaskList(w http.ResponseWriter, bg *bash.BackgroundManager, sessionID string) {
	snaps := bg.Snapshot(sessionID)
	sort.SliceStable(snaps, func(i, j int) bool {
		if snaps[i].StartedAt.Equal(snaps[j].StartedAt) {
			return snaps[i].ID < snaps[j].ID
		}
		return snaps[i].StartedAt.Before(snaps[j].StartedAt)
	})
	// 固定编码成 []：nil 切片会变成 null，客户端得为空值写两条分支。
	items := make([]backgroundTaskJSON, 0, len(snaps))
	for _, snap := range snaps {
		items = append(items, backgroundTaskToJSON(snap))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// writeBackgroundTaskOutput 返回任务输出文件的尾部。
func (s *Server) writeBackgroundTaskOutput(w http.ResponseWriter, bg *bash.BackgroundManager, sessionID, taskID string) {
	snap, ok := bg.SnapshotByID(taskID)
	if !ok || snap.SessionID != sessionID {
		writeError(w, http.StatusNotFound, fmt.Sprintf("background task %q not found", taskID))
		return
	}
	text, truncated, err := bg.ReadOutput(taskID, backgroundOutputTailBytes)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"output":    text,
		"truncated": truncated,
	})
}

// stopBackgroundTask 终止任务。已结束的任务按幂等返回 stopped:false，
// 客户端据此刷新状态而不是弹错误——快照和点击之间本来就可能刚好跑完。
func (s *Server) stopBackgroundTask(w http.ResponseWriter, bg *bash.BackgroundManager, sessionID, taskID string) {
	snap, ok := bg.SnapshotByID(taskID)
	if !ok || snap.SessionID != sessionID {
		writeError(w, http.StatusNotFound, fmt.Sprintf("background task %q not found", taskID))
		return
	}
	if !snap.Running {
		writeJSON(w, http.StatusOK, map[string]any{
			"stopped": false,
			"task":    backgroundTaskToJSON(snap),
		})
		return
	}
	if err := bg.Stop(taskID); err != nil {
		// Stop 与进程退出竞争：再查一次，已经结束就当幂等成功。
		if fresh, still := bg.SnapshotByID(taskID); still && !fresh.Running {
			writeJSON(w, http.StatusOK, map[string]any{
				"stopped": false,
				"task":    backgroundTaskToJSON(fresh),
			})
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"stopped": true})
}

// backgroundTaskToJSON 做内核快照到线上契约的转换。
func backgroundTaskToJSON(snap bash.BackgroundTaskSnapshot) backgroundTaskJSON {
	out := backgroundTaskJSON{
		ID:          snap.ID,
		Command:     snap.Command,
		Description: snap.Description,
		SessionID:   snap.SessionID,
		OutputPath:  snap.OutputPath,
		StartedAt:   snap.StartedAt.Format(time.RFC3339Nano),
		Running:     snap.Running,
		Canceled:    snap.Canceled,
		ExitCode:    snap.ExitCode,
	}
	if !snap.FinishedAt.IsZero() {
		out.FinishedAt = snap.FinishedAt.Format(time.RFC3339Nano)
	}
	return out
}
