package webapi

import (
	"encoding/json"
	"net/http"
	"strconv"
	"sync"

	"golang.org/x/net/websocket"
	"liyp.cc/cofellow/internal/terminal"
)

// handleTerminalWS 承载网页端嵌入式 PTY 终端会话 (WebSocket)
// 支持两类入口：
// 1. /api/sessions/{id}/terminal (会话工作区对齐)
// 2. /api/terminal/ws?sessionId=...&projectId=...&dir=...
func (s *Server) handleTerminalWS(w http.ResponseWriter, r *http.Request) {
	wsServer := websocket.Server{
		Handshake: func(config *websocket.Config, req *http.Request) error {
			// 允许所有 Origin（对齐 Web 服务的全局 CORS 策略，支撑 Vite 代理与本地调试）
			return nil
		},
		Handler: func(ws *websocket.Conn) {
			s.serveTerminalConn(ws, r)
		},
	}
	wsServer.ServeHTTP(w, r)
}

// serveTerminalConn 处理单个 WebSocket 终端连接生命周期
func (s *Server) serveTerminalConn(ws *websocket.Conn, r *http.Request) {
	defer ws.Close()

	// 1. 解析初始终端尺寸
	cols := terminal.DefaultCols
	rows := terminal.DefaultRows
	if c, err := strconv.Atoi(r.URL.Query().Get("cols")); err == nil && c > 0 {
		cols = c
	}
	if rowsParam, err := strconv.Atoi(r.URL.Query().Get("rows")); err == nil && rowsParam > 0 {
		rows = rowsParam
	}

	// 2. 推导工作目录 (Session 工作区优先 > Project 物理路径 > query dir > 默认工作区)
	dir := s.resolveTerminalDir(r)

	// 3. 启动本地 PTY 会话
	termSess, err := terminal.New(dir, cols, rows)
	if err != nil {
		_ = websocket.JSON.Send(ws, map[string]any{
			"type":  "error",
			"error": "failed to start terminal: " + err.Error(),
		})
		return
	}
	defer termSess.Close()

	var writeMu sync.Mutex
	safeSendJSON := func(v any) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return websocket.JSON.Send(ws, v)
	}

	// 4. 发送握手成功报文
	_ = safeSendJSON(map[string]any{
		"type":  "connected",
		"dir":   dir,
		"shell": terminal.ShellName(terminal.Shell()),
		"cols":  cols,
		"rows":  rows,
	})

	// 5. 监听 PTY 输出并实时下发到 WebSocket
	cancel := termSess.AddOutputListener(func(chunk []byte) {
		if len(chunk) == 0 {
			return
		}
		_ = safeSendJSON(map[string]any{
			"type": "stdout",
			"data": string(chunk),
		})
	})
	defer cancel()

	// 6. 监听 shell 退出事件
	termSess.OnUpdate = func() {
		if termSess.Exited() {
			_ = safeSendJSON(map[string]any{
				"type": "exit",
			})
		}
	}

	// 7. 接收客户端按键指令与窗口调整
	for {
		var rawMsg string
		err := websocket.Message.Receive(ws, &rawMsg)
		if err != nil {
			// 客户端断开连接，defer termSess.Close() 会回收 PTY
			break
		}

		var cmd struct {
			Type string `json:"type"`
			Data string `json:"data"`
			Cols int    `json:"cols"`
			Rows int    `json:"rows"`
		}

		if err := json.Unmarshal([]byte(rawMsg), &cmd); err == nil && cmd.Type != "" {
			switch cmd.Type {
			case "stdin":
				_ = termSess.Write([]byte(cmd.Data))
			case "resize":
				if cmd.Cols > 0 && cmd.Rows > 0 {
					termSess.Resize(cmd.Cols, cmd.Rows)
				}
			case "ping":
				_ = safeSendJSON(map[string]any{"type": "pong"})
			}
		} else {
			// 若非格式化 JSON，直接作为按键原始字节流写入 PTY
			_ = termSess.Write([]byte(rawMsg))
		}
	}
}

// resolveTerminalDir 根据请求路径与参数推导终端启动目录，复用全局统一的 resolveRequestWorkspace 逻辑
func (s *Server) resolveTerminalDir(r *http.Request) string {
	return s.resolveRequestWorkspace(r)
}
