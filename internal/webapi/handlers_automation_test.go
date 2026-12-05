package webapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/automation"
	"liyp.cc/cofellow/internal/project"
)

// 本文件覆盖 Web 端自动化/闲时 API 的完整生命周期与安全边界：
//   - 创建时归属与权限只能由宿主注入，客户端自填 origin_session_id 无效（A7）；
//   - 终态任务不可被 toggle 复活（A5）；
//   - 手动运行不推进原计划（§2.2 #6）；
//   - 运行历史可查（A14）；
//   - 闲时任务不占 20 条名额，且空权限不会隐式提权。

func automationTestClient(t *testing.T) (*httptest.Server, *http.Client, func()) {
	t.Helper()
	server, cleanup := setupTestServer(t)
	ts := httptest.NewServer(server.mux)
	client := &http.Client{Timeout: 5 * time.Second}
	return ts, client, func() {
		ts.Close()
		cleanup()
	}
}

func decodeJSON(t *testing.T, resp *http.Response, out any) {
	t.Helper()
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		t.Fatalf("decode response failed: %v", err)
	}
}

// 定时任务完整生命周期：创建 → 列表 → 详情 → 编辑 → 立即运行 → 历史 → 暂停/恢复 → 删除。
func TestWebAPI_AutomationLifecycle(t *testing.T) {
	ts, client, cleanup := automationTestClient(t)
	defer cleanup()

	// 1. 创建（cron 驱动，非 interval）
	body := `{"title":"每日巡检","prompt":"run lint","cron":"0 9 * * *","recurring":true}`
	resp, err := client.Post(ts.URL+"/api/automations", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("POST /api/automations: %v", err)
	}
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create status = %d, want 201", resp.StatusCode)
	}
	var created automation.Automation
	decodeJSON(t, resp, &created)
	if created.ID == "" {
		t.Fatal("expected non-empty automation id")
	}
	if created.NextRun.Hour() != 9 || created.NextRun.Minute() != 0 {
		t.Fatalf("cron not honored by create: next run = %s", created.NextRun)
	}

	// 2. 列表
	resp, err = client.Get(ts.URL + "/api/automations")
	if err != nil {
		t.Fatalf("GET /api/automations: %v", err)
	}
	var listResp struct {
		Automations []automation.Automation `json:"automations"`
		Count       int                     `json:"count"`
	}
	decodeJSON(t, resp, &listResp)
	if listResp.Count != 1 {
		t.Fatalf("list count = %d, want 1", listResp.Count)
	}

	// 3. 详情
	resp, err = client.Get(ts.URL + "/api/automations/" + created.ID)
	if err != nil {
		t.Fatalf("GET detail: %v", err)
	}
	var detail automation.Automation
	decodeJSON(t, resp, &detail)
	if detail.Title != "每日巡检" {
		t.Fatalf("detail title = %q", detail.Title)
	}

	// 4. 编辑：改 cron 必须重算 next_run
	patch := `{"title":"每周巡检","cron":"0 8 * * 1"}`
	req, _ := http.NewRequest(http.MethodPatch, ts.URL+"/api/automations/"+created.ID, strings.NewReader(patch))
	req.Header.Set("Content-Type", "application/json")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("PATCH: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("patch status = %d, want 200", resp.StatusCode)
	}
	var updated automation.Automation
	decodeJSON(t, resp, &updated)
	if updated.Title != "每周巡检" {
		t.Fatalf("title not updated: %q", updated.Title)
	}
	if updated.NextRun.Hour() != 8 || updated.NextRun.Weekday() != time.Monday {
		t.Fatalf("cron edit did not recompute next run: %s", updated.NextRun)
	}
	plannedNext := updated.NextRun

	// 5. 立即运行：不推进原计划
	resp, err = client.Post(ts.URL+"/api/automations/"+created.ID+"/run", "application/json", nil)
	if err != nil {
		t.Fatalf("POST run: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("run status = %d, want 200", resp.StatusCode)
	}
	resp.Body.Close()

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		resp, err = client.Get(ts.URL + "/api/automations/" + created.ID)
		if err != nil {
			t.Fatalf("GET detail after run: %v", err)
		}
		var cur automation.Automation
		decodeJSON(t, resp, &cur)
		if cur.RunCount >= 1 && !cur.Running {
			if cur.NextRun.UnixMilli() != plannedNext.UnixMilli() {
				t.Fatalf("manual run moved the plan: %s -> %s", plannedNext, cur.NextRun)
			}
			if cur.ScheduledRunCount != 0 {
				t.Fatalf("manual run consumed scheduled quota: %d", cur.ScheduledRunCount)
			}
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	// 6. 运行历史
	resp, err = client.Get(ts.URL + "/api/automations/" + created.ID + "/runs")
	if err != nil {
		t.Fatalf("GET runs: %v", err)
	}
	var runsResp struct {
		Runs  []automation.AutomationRun `json:"runs"`
		Count int                        `json:"count"`
	}
	decodeJSON(t, resp, &runsResp)
	if runsResp.Count == 0 {
		t.Fatal("expected at least one run record")
	}
	if runsResp.Runs[0].Trigger != automation.TriggerManual {
		t.Fatalf("trigger = %s, want manual", runsResp.Runs[0].Trigger)
	}

	// 7. 暂停 / 恢复
	resp, err = client.Post(ts.URL+"/api/automations/"+created.ID+"/toggle", "application/json", nil)
	if err != nil {
		t.Fatalf("toggle: %v", err)
	}
	var toggleResp struct {
		Status automation.AutomationStatus `json:"status"`
	}
	decodeJSON(t, resp, &toggleResp)
	if toggleResp.Status != automation.StatusPaused {
		t.Fatalf("status after toggle = %s, want paused", toggleResp.Status)
	}

	// 8. 删除
	req, _ = http.NewRequest(http.MethodDelete, ts.URL+"/api/automations/"+created.ID, nil)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("DELETE: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete status = %d, want 200", resp.StatusCode)
	}
	resp.Body.Close()

	resp, _ = client.Get(ts.URL + "/api/automations/" + created.ID)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("deleted automation still readable: %d", resp.StatusCode)
	}
	resp.Body.Close()
}

// 终态任务不允许被 toggle 复活：completed / failed 必须返回冲突。
func TestWebAPI_AutomationTerminalCannotBeRevived(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()
	ts := httptest.NewServer(server.mux)
	defer ts.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	store := server.runtime.Scheduler.Store()
	completed := &automation.Automation{
		ID: "auto_done_web", Title: "已完成", Prompt: "p",
		Status: automation.StatusCompleted, Enabled: false,
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	if err := store.Add(completed); err != nil {
		t.Fatalf("seed completed automation: %v", err)
	}

	resp, err := client.Post(ts.URL+"/api/automations/auto_done_web/toggle", "application/json", nil)
	if err != nil {
		t.Fatalf("POST toggle: %v", err)
	}
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("toggle completed status = %d, want 409", resp.StatusCode)
	}
	resp.Body.Close()

	// restart 只允许 failed，completed 也必须拒绝。
	resp, err = client.Post(ts.URL+"/api/automations/auto_done_web/restart", "application/json", nil)
	if err != nil {
		t.Fatalf("POST restart: %v", err)
	}
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("restart completed status = %d, want 409", resp.StatusCode)
	}
	resp.Body.Close()

	// 状态必须没被改写。
	stored, ok := store.Get("auto_done_web")
	if !ok || stored.Status != automation.StatusCompleted {
		t.Fatalf("completed automation was rewritten: %+v", stored)
	}
}

// 客户端自填 origin_session_id 必须被忽略：归属只由宿主注入。
func TestWebAPI_AutomationIgnoresClientSuppliedOrigin(t *testing.T) {
	ts, client, cleanup := automationTestClient(t)
	defer cleanup()

	body := `{"title":"伪造归属","prompt":"x","cron":"0 9 * * *","recurring":true,
	          "origin_session_id":"sess_victim","originSessionId":"sess_victim",
	          "permission_mode":"yolo"}`
	resp, err := client.Post(ts.URL+"/api/automations", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create status = %d", resp.StatusCode)
	}
	var created automation.Automation
	decodeJSON(t, resp, &created)

	if created.OriginSessionID != "" {
		t.Fatalf("client-supplied origin must be ignored, got %q", created.OriginSessionID)
	}
	if created.PermissionMode == "yolo" {
		t.Fatal("client-supplied permission_mode=yolo must not be honored")
	}
}

// 指定 session_id 时归属由宿主校验：不存在/已归档都拒绝。
func TestWebAPI_AutomationValidatesBoundSession(t *testing.T) {
	ts, client, cleanup := automationTestClient(t)
	defer cleanup()

	body := `{"title":"绑定不存在会话","prompt":"x","cron":"0 9 * * *","recurring":true,"session_id":"sess_missing"}`
	resp, err := client.Post(ts.URL+"/api/automations", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 for missing session", resp.StatusCode)
	}
	resp.Body.Close()
}

// 闲时任务：创建、列表、暂停/恢复、取消、删除，以及空权限不提权。
func TestWebAPI_OffPeakLifecycle(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()
	// 调度器启动后的第一轮 tick 与 enqueue 存在竞态：-race 下 goroutine 被拖慢，
	// 首轮 tick 可能晚于本测试的创建请求，于是任务被立即认领成 running，
	// toggle 便返回 409（「不能暂停运行中的任务」）。
	//
	// 这是产品语义（系统空闲时消费闲时任务）而非缺陷，被打破的是测试假设
	// 「任务会一直停在 queued」。这里用调度器自带的 canRunIdle 开关表达
	// 「本次不消费」，执行器接线保持原样，测的就还是 HTTP 生命周期本身。
	server.runtime.Scheduler.SetOffPeakExecutor(
		server.runtime.OffPeakQueue,
		func(context.Context, *automation.OffPeakTask) (string, string, bool, error) {
			t.Fatal("off-peak task must not run in the lifecycle test")
			return "", "", false, nil
		},
		func() bool { return false },
	)
	ts := httptest.NewServer(server.mux)
	defer ts.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	body := `{"title":"重构 utils","prompt":"refactor utils dir"}`
	resp, err := client.Post(ts.URL+"/api/offpeak/tasks", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("create offpeak: %v", err)
	}
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create status = %d, want 201", resp.StatusCode)
	}
	var created struct {
		Task          automation.OffPeakTask `json:"task"`
		QueuePosition int                    `json:"queuePosition"`
	}
	decodeJSON(t, resp, &created)
	if created.Task.ID == "" {
		t.Fatal("expected off-peak task id")
	}
	if created.Task.PermissionMode == "yolo" {
		t.Fatal("empty permission must not become yolo")
	}
	if created.QueuePosition != 1 {
		t.Fatalf("queue position = %d, want 1", created.QueuePosition)
	}

	// 列表
	resp, err = client.Get(ts.URL + "/api/offpeak/tasks")
	if err != nil {
		t.Fatalf("list offpeak: %v", err)
	}
	var listResp struct {
		Tasks []automation.OffPeakTask `json:"tasks"`
		Count int                      `json:"count"`
	}
	decodeJSON(t, resp, &listResp)
	if listResp.Count != 1 {
		t.Fatalf("off-peak count = %d, want 1", listResp.Count)
	}

	// 暂停 → 恢复
	resp, err = client.Post(ts.URL+"/api/offpeak/tasks/"+created.Task.ID+"/toggle", "application/json", nil)
	if err != nil {
		t.Fatalf("toggle offpeak: %v", err)
	}
	var toggleResp struct {
		Status automation.OffPeakStatus `json:"status"`
	}
	decodeJSON(t, resp, &toggleResp)
	if toggleResp.Status != automation.OffPeakPaused {
		t.Fatalf("off-peak status = %s, want paused", toggleResp.Status)
	}

	// 取消
	resp, err = client.Post(ts.URL+"/api/offpeak/tasks/"+created.Task.ID+"/cancel", "application/json", nil)
	if err != nil {
		t.Fatalf("cancel offpeak: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("cancel status = %d, want 200", resp.StatusCode)
	}
	resp.Body.Close()

	// 删除（已取消的可以删）
	req, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/offpeak/tasks/"+created.Task.ID, nil)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("delete offpeak: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("delete status = %d, want 200", resp.StatusCode)
	}
	resp.Body.Close()
}

// 闲时任务不占 20 条定时任务名额。
func TestWebAPI_OffPeakDoesNotConsumeAutomationQuota(t *testing.T) {
	ts, client, cleanup := automationTestClient(t)
	defer cleanup()

	for i := 0; i < automation.AutomationCreateLimit; i++ {
		body := fmt.Sprintf(`{"title":"t%d","prompt":"p","cron":"0 9 * * *","recurring":true}`, i)
		resp, err := client.Post(ts.URL+"/api/automations", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatalf("create automation #%d: %v", i, err)
		}
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create #%d status = %d", i, resp.StatusCode)
		}
		resp.Body.Close()
	}

	// 第 21 条必须冲突
	resp, err := client.Post(ts.URL+"/api/automations", "application/json",
		strings.NewReader(`{"title":"overflow","prompt":"p","cron":"0 9 * * *","recurring":true}`))
	if err != nil {
		t.Fatalf("create overflow: %v", err)
	}
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("21st automation status = %d, want 409", resp.StatusCode)
	}
	resp.Body.Close()

	// 闲时任务依然可以创建
	resp, err = client.Post(ts.URL+"/api/offpeak/tasks", "application/json",
		strings.NewReader(`{"title":"still allowed","prompt":"p"}`))
	if err != nil {
		t.Fatalf("create offpeak: %v", err)
	}
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("off-peak create status = %d, want 201 (independent quota)", resp.StatusCode)
	}
	resp.Body.Close()
}

// Web 创建入口也要把 workspace_path 解析成已登记项目，并落 ProjectID/scope；
// 不能像旧实现那样留下「不归属项目」的后台任务。
func TestWebAPI_AutomationResolvesProjectFromWorkspace(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	projectPath := t.TempDir()
	if err := server.projects.CreateProject(&project.ProjectItem{
		ID:   "proj_web",
		Name: "Web 项目",
		Path: projectPath,
		Execution: &project.ProjectExecution{
			PermissionMode: "guarded",
		},
	}); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	ts := httptest.NewServer(server.mux)
	defer ts.Close()

	body := fmt.Sprintf(`{"title":"接口任务","prompt":"do it","cron":"0 9 * * *","workspace_path":%q}`, projectPath)
	resp, err := http.Post(ts.URL+"/api/automations", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create status = %d, want 201", resp.StatusCode)
	}
	var created automation.Automation
	decodeJSON(t, resp, &created)
	if created.ProjectID != "proj_web" {
		t.Fatalf("project = %q, want proj_web", created.ProjectID)
	}
	if created.ExecutionScope != automation.ExecutionScopeProject {
		t.Fatalf("scope = %q, want project", created.ExecutionScope)
	}
	if created.PermissionMode != "guarded" {
		t.Fatalf("permission = %q, want project default guarded", created.PermissionMode)
	}
}
