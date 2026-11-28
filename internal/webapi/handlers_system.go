package webapi

import (
	"net/http"
	"os"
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
		"hostname":      hostnameOrEmpty(),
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

// hostnameOrEmpty 返回本机主机名；取不到时返回空串。
//
// 为什么单独一个函数而不是内联：手机端要靠它区分「连的是哪台电脑」。
// 取不到主机名的环境（容器、受限沙箱）不该让 /api/system 失败——
// 远控是可选能力，缺一个展示字段不影响任何功能。
func hostnameOrEmpty() string {
	name, err := os.Hostname()
	if err != nil {
		return ""
	}
	return name
}
