package web

import (
	"net/http"
	"runtime"
	"time"

	"zcode-go/internal/config"
)

var serverStartTime = time.Now()

// handleHealth 极简健康检查接口
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"time":    time.Now().Format(time.RFC3339),
		"appName": config.AppName,
	})
}

// handleSystemInfo 返回系统诊断与运行指标信息
func (s *Server) handleSystemInfo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	var m runtime.MemStats
	runtime.ReadMemStats(&m)

	uptimeSeconds := int64(time.Since(serverStartTime).Seconds())

	info := map[string]any{
		"appName":       config.AppName,
		"version":       "1.0.0",
		"goVersion":     runtime.Version(),
		"os":            runtime.GOOS,
		"arch":          runtime.GOARCH,
		"numCPU":        runtime.NumCPU(),
		"numGoroutines": runtime.NumGoroutine(),
		"memoryMB": map[string]float64{
			"alloc":      float64(m.Alloc) / 1024 / 1024,
			"totalAlloc": float64(m.TotalAlloc) / 1024 / 1024,
			"sys":        float64(m.Sys) / 1024 / 1024,
		},
		"uptimeSeconds": uptimeSeconds,
		"workspacePath": s.cfg.WorkspacePath,
		"appHome":       config.AppHome(),
	}

	writeJSON(w, http.StatusOK, info)
}
