package webapi

import (
	"net/http"
	"os"
	"runtime"
	"time"

	"liyp.cc/cofellow/internal/buildinfo"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/diag"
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

// serverFeatures 是当前桌面二进制支持、且需要客户端显式感知的能力。
//
// 只追加不删除：手机端按 includes 判断入口是否显示。worktree 需要
// POST /api/sessions 识别 worktree 参数——旧桌面会静默忽略它并创建普通会话，
// 无法从响应上区分，所以必须靠这个标记而不是参数是否成功。
func serverFeatures() []string {
	return []string{"worktree"}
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

	// 手机端按发行版显示品牌图标：runtime.GOOS 只能区分 linux/darwin/windows，
	// 这里额外给出 os-release 的 ID 与人读名称。
	osID, osName, osPlatform := detectOSIdentity()

	info := map[string]any{
		"appName":       config.AppName,
		"version":       buildinfo.EffectiveVersion(),
		"hostname":      hostnameOrEmpty(),
		"goVersion":     runtime.Version(),
		"os":            osPlatform,
		"osId":          osID,
		"osName":        osName,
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
		// features 是给客户端做能力判定的稳定标记：
		// 旧桌面没有该字段，手机端据此隐藏新入口；新增能力只追加不删除。
		"features": serverFeatures(),
	}

	// 远控接入地址（只有 origin）：手机端存一条配对记录后，靠这里自动补全
	// 网关/局域网两条路。未开启远控时整个字段省略，旧客户端不受影响。
	if s.cfg.RemoteEndpoints != nil {
		if remote := s.cfg.RemoteEndpoints(); remote.Gateway != "" || len(remote.LAN) > 0 || remote.LANEnabled {
			info["remote"] = remote
		}
	}

	// builds 只在诊断开关（COFELLOW_PPROF）打开时出现，计的是「视图重建」。
	// 空闲时 builds 不再增长但 CPU/GPU 仍高，说明有元素在请求纯重绘
	// （Painter.AnimationFrame / After 那条路径）——见 internal/diag 的说明。
	if diag.Enabled() {
		info["builds"] = map[string]any{
			"total": diag.Builds(),
			"fps":   diag.BuildFPS(),
		}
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
