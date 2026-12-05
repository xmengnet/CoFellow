package webapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/websocket"
	"liyp.cc/cofellow/internal/plugin"
)

// TestWebServer_PluginMarketplaceAndLifecycle 覆盖插件生态全套 Web 接口 (v1.6)：
// 包括目录查询、关键词搜索、分类过滤、已安装列表、启停切换与卸载
func TestWebServer_PluginMarketplaceAndLifecycle(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	// 1. 查询全部市场目录列表 (GET /api/plugins/marketplaces)
	resp, err := client.Get(ts.URL + "/api/plugins/marketplaces")
	if err != nil {
		t.Fatalf("GET /api/plugins/marketplaces: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected 200, got %d", resp.StatusCode)
	}

	var marketData struct {
		Count        int                             `json:"count"`
		Marketplaces []plugin.KnownMarketplaceRecord `json:"marketplaces"`
		Plugins      []PluginMarketplaceItem         `json:"plugins"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&marketData); err != nil {
		t.Fatalf("decode marketplaces json: %v", err)
	}
	t.Logf("✅ 成功拉取到 %d 个市场源，当前插件条目数: %d", len(marketData.Marketplaces), marketData.Count)

	// 2. 关键词检索与分类过滤 (GET /api/plugins/marketplaces?q=...)
	respSearch, err := client.Get(ts.URL + "/api/plugins/marketplaces?q=browser")
	if err != nil {
		t.Fatalf("GET search plugins: %v", err)
	}
	defer respSearch.Body.Close()
	var searchData struct {
		Count   int                     `json:"count"`
		Plugins []PluginMarketplaceItem `json:"plugins"`
	}
	_ = json.NewDecoder(respSearch.Body).Decode(&searchData)
	t.Logf("✅ 关键词 'browser' 检索命中 %d 个插件", searchData.Count)

	// 3. 获取已安装/生效插件清单 (GET /api/plugins/installed)
	respInst, err := client.Get(ts.URL + "/api/plugins/installed")
	if err != nil {
		t.Fatalf("GET installed plugins: %v", err)
	}
	defer respInst.Body.Close()
	if respInst.StatusCode != http.StatusOK {
		t.Errorf("expected 200 for installed plugins, got %d", respInst.StatusCode)
	}

	var instData struct {
		Count   int                      `json:"count"`
		Plugins []plugin.EffectivePlugin `json:"plugins"`
	}
	_ = json.NewDecoder(respInst.Body).Decode(&instData)
	t.Logf("✅ 当前生效插件总数: %d", instData.Count)
	if len(instData.Plugins) == 0 {
		t.Fatal("expected at least one effective plugin")
	}

	// 4. 插件启用/禁用切换 (POST /api/plugins/{id}/toggle)
	testPluginID := instData.Plugins[0].ID
	toggleReq, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/api/plugins/%s/toggle", ts.URL, testPluginID),
		strings.NewReader(`{"enabled":false}`))
	toggleReq.Header.Set("Content-Type", "application/json")
	toggleResp, err := client.Do(toggleReq)
	if err != nil {
		t.Fatalf("POST toggle plugin: %v", err)
	}
	defer toggleResp.Body.Close()
	if toggleResp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 for toggle, got %d", toggleResp.StatusCode)
	}

	var toggleResult struct {
		OK      bool   `json:"ok"`
		ID      string `json:"id"`
		Enabled bool   `json:"enabled"`
	}
	_ = json.NewDecoder(toggleResp.Body).Decode(&toggleResult)
	if toggleResult.Enabled != false {
		t.Errorf("expected plugin to be disabled, got %v", toggleResult.Enabled)
	}

	// 重新启用
	toggleReq2, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/api/plugins/%s/toggle", ts.URL, testPluginID),
		strings.NewReader(`{"enabled":true}`))
	toggleReq2.Header.Set("Content-Type", "application/json")
	toggleResp2, err := client.Do(toggleReq2)
	if err != nil {
		t.Fatalf("POST re-enable plugin: %v", err)
	}
	defer toggleResp2.Body.Close()
	var toggleResult2 struct {
		Enabled bool `json:"enabled"`
	}
	_ = json.NewDecoder(toggleResp2.Body).Decode(&toggleResult2)
	if toggleResult2.Enabled != true {
		t.Errorf("expected plugin to be re-enabled, got %v", toggleResult2.Enabled)
	}

	// 5. 诊断接口 (GET /api/plugins/diagnostics)
	diagResp, err := client.Get(ts.URL + "/api/plugins/diagnostics")
	if err != nil {
		t.Fatalf("GET diagnostics: %v", err)
	}
	defer diagResp.Body.Close()
	if diagResp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 for diagnostics, got %d", diagResp.StatusCode)
	}

	// 6. 卸载/停用接口 (DELETE /api/plugins/{id})
	delReq, _ := http.NewRequest(http.MethodDelete, fmt.Sprintf("%s/api/plugins/%s", ts.URL, testPluginID), nil)
	delResp, err := client.Do(delReq)
	if err != nil {
		t.Fatalf("DELETE plugin: %v", err)
	}
	defer delResp.Body.Close()
	if delResp.StatusCode != http.StatusOK {
		t.Errorf("expected 200 for delete plugin, got %d", delResp.StatusCode)
	}
}

// TestWebServer_TerminalWebSocket 覆盖网页端嵌入式 PTY 终端 (v1.6 WebSocket)：
// 包括 WebSocket 握手连通、shell 启动、实时 stdout 接收、stdin 按键写入、尺寸调整与 ping/pong
func TestWebServer_TerminalWebSocket(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real shell PTY")
	}

	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()

	// 1. 建立 WebSocket 客户端连接到 /api/terminal/ws
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/terminal/ws?cols=100&rows=25"
	origin := "http://127.0.0.1:5735"

	ws, err := websocket.Dial(wsURL, "", origin)
	if err != nil {
		t.Fatalf("websocket.Dial failed: %v", err)
	}
	defer ws.Close()

	// 2. 读取握手成功首帧消息 (connected)
	var firstMsg map[string]any
	if err := websocket.JSON.Receive(ws, &firstMsg); err != nil {
		t.Fatalf("receive handshake frame: %v", err)
	}
	if firstMsg["type"] != "connected" {
		t.Errorf("expected 'connected' frame, got: %+v", firstMsg)
	}
	t.Logf("✅ 终端已连接: shell=%v, cwd=%v, cols=%v, rows=%v",
		firstMsg["shell"], firstMsg["dir"], firstMsg["cols"], firstMsg["rows"])

	// 3. 测试 ping/pong 保持心跳
	if err := websocket.JSON.Send(ws, map[string]any{"type": "ping"}); err != nil {
		t.Fatalf("send ping: %v", err)
	}

	// 4. 测试向 PTY 写入按键指令并收集回显 stdout
	testEcho := "V16_WS_PTY_OK"
	if err := websocket.JSON.Send(ws, map[string]any{
		"type": "stdin",
		"data": fmt.Sprintf("echo %s\r", testEcho),
	}); err != nil {
		t.Fatalf("send stdin: %v", err)
	}

	// 5. 循环读取帧，直到收到包含测试标记的 stdout 或 pong
	deadline := time.Now().Add(5 * time.Second)
	foundEcho := false
	for time.Now().Before(deadline) {
		var frame map[string]any
		_ = ws.SetReadDeadline(time.Now().Add(1 * time.Second))
		err := websocket.JSON.Receive(ws, &frame)
		if err != nil {
			continue
		}

		if frame["type"] == "stdout" {
			data, _ := frame["data"].(string)
			if strings.Contains(data, testEcho) {
				foundEcho = true
				break
			}
		}
	}

	if !foundEcho {
		t.Errorf("did not receive echo token %q from WebSocket terminal within timeout", testEcho)
	} else {
		t.Logf("✅ 成功经 WebSocket PTY 终端接收到回显标记: %s", testEcho)
	}

	// 6. 测试动态调整尺寸 (resize)
	if err := websocket.JSON.Send(ws, map[string]any{
		"type": "resize",
		"cols": 80,
		"rows": 24,
	}); err != nil {
		t.Errorf("send resize: %v", err)
	}
}

// TestWebServer_PluginWorkspaceScope 覆盖插件 API 的项目级启停：
// installed 按 workspace 返回覆盖视图；toggle 写项目覆盖且不改用户视图。
func TestWebServer_PluginWorkspaceScope(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()
	ts := httptest.NewServer(server.mux)
	defer ts.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	type installedResp struct {
		Count        int                      `json:"count"`
		Scope        string                   `json:"scope"`
		WorkspaceKey string                   `json:"workspaceKey"`
		Plugins      []plugin.EffectivePlugin `json:"plugins"`
	}
	getInstalled := func(query string) installedResp {
		t.Helper()
		resp, err := client.Get(ts.URL + "/api/plugins/installed" + query)
		if err != nil {
			t.Fatalf("GET installed%s: %v", query, err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET installed%s status = %d", query, resp.StatusCode)
		}
		var out installedResp
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("decode installed: %v", err)
		}
		return out
	}

	user := getInstalled("")
	if len(user.Plugins) == 0 {
		t.Fatal("expected effective plugins")
	}
	target := user.Plugins[0]
	if target.Builtin {
		// 内置插件同样允许项目覆盖；这里只要求拿到一个稳定 ID。
	}
	find := func(list []plugin.EffectivePlugin, id string) *plugin.EffectivePlugin {
		for i := range list {
			if list[i].ID == id {
				return &list[i]
			}
		}
		return nil
	}

	workspace := t.TempDir()
	key := plugin.NormalizeWorkspaceKey(workspace)
	body := fmt.Sprintf(`{"enabled":false,"scope":"workspace","workspacePath":%q}`, workspace)
	resp, err := client.Post(ts.URL+"/api/plugins/"+target.ID+"/toggle", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("toggle workspace: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("toggle workspace status = %d", resp.StatusCode)
	}

	project := getInstalled("?scope=workspace&workspacePath=" + workspace)
	if project.Scope != "workspace" || project.WorkspaceKey != key {
		t.Fatalf("workspace resp scope=%q key=%q, want workspace/%q", project.Scope, project.WorkspaceKey, key)
	}
	got := find(project.Plugins, target.ID)
	if got == nil || got.Enabled || got.EnabledSource != "workspace" {
		t.Fatalf("workspace plugin = %+v", got)
	}
	// 用户视图不受项目覆盖影响。
	userAfter := getInstalled("")
	got = find(userAfter.Plugins, target.ID)
	if got == nil || got.Enabled != target.Enabled || got.EnabledSource != "user" {
		t.Fatalf("user view changed by workspace toggle: before=%+v after=%+v", target, got)
	}

	// 恢复用户默认：删除项目覆盖，项目视图重新继承用户状态。
	resetBody := fmt.Sprintf(`{"scope":"workspace","workspacePath":%q}`, workspace)
	resetResp, err := client.Post(ts.URL+"/api/plugins/"+target.ID+"/reset", "application/json", strings.NewReader(resetBody))
	if err != nil {
		t.Fatalf("reset workspace override: %v", err)
	}
	defer resetResp.Body.Close()
	if resetResp.StatusCode != http.StatusOK {
		t.Fatalf("reset status = %d", resetResp.StatusCode)
	}
	project = getInstalled("?scope=workspace&workspacePath=" + workspace)
	got = find(project.Plugins, target.ID)
	if got == nil || got.Enabled != target.Enabled || got.EnabledSource != "user" {
		t.Fatalf("reset should inherit user state: %+v", got)
	}

	bad, err := client.Get(ts.URL + "/api/plugins/installed?scope=bogus")
	if err != nil {
		t.Fatal(err)
	}
	defer bad.Body.Close()
	if bad.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid scope status = %d, want 400", bad.StatusCode)
	}
}
