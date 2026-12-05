package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/automation"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/memory/store"
	"liyp.cc/cofellow/internal/tools"
)

// memoryFactModel 模拟记忆提炼模型：固定返回一条项目事实。
type memoryFactModel struct{}

func (m *memoryFactModel) Chat(ctx context.Context, messages []types.ModelMessage, toolDefs []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	return &loop.ModelStepResponse{
		Text: `[
			{
				"name": "test-fact",
				"title": "测试事实",
				"description": "记忆整理测试写入的项目事实",
				"type": "project",
				"content": "这个项目的长期约束是必须保持 CGO_ENABLED=0。\n\n**Why:** 纯 Go 分发。\n**How to apply:** 构建时始终使用 CGO_ENABLED=0。"
			}
		]`,
	}, nil
}

// TestRuntime_MemoryMaintenanceTemplate 验证原生模板：
//   - 在目标项目内读取会话；
//   - 经 MemoryExtractor 写入项目记忆库与 MEMORY.md；
//   - 自动化会话里留下简短报告；
//   - 不把自动化 prompt 当普通用户消息发给模型。
func TestRuntime_MemoryMaintenanceTemplate(t *testing.T) {
	rt := newTestRuntime(t)
	rt.ModelClient = &memoryFactModel{}
	rt.SetMemoryEnabled(true)

	source, err := rt.SessStore.CreateSessionWithProject(rt.workspacePath, "开发会话", "proj_work", "")
	if err != nil {
		t.Fatalf("create source session: %v", err)
	}
	source.Messages = append(source.Messages,
		types.ModelMessage{
			Role:    types.RoleUser,
			Content: types.NewTextContent("这个项目的长期约束是必须保持 CGO_ENABLED=0，因为要单二进制纯 Go 分发，不能引入 CGO 依赖。"),
		},
		types.ModelMessage{
			Role:    types.RoleAssistant,
			Content: types.NewTextContent("明白，我会在构建和测试时保持纯 Go。"),
		},
	)
	if err := rt.SessStore.SaveSession(source); err != nil {
		t.Fatalf("save source session: %v", err)
	}

	origin, err := rt.SessStore.CreateSessionWithProject(rt.workspacePath, "小满", "proj_buddy", "")
	if err != nil {
		t.Fatalf("create origin session: %v", err)
	}
	origin.Messages = append(origin.Messages, types.ModelMessage{
		Role:    types.RoleUser,
		Content: types.NewTextContent("整理一下 CoFellow 的项目记忆"),
	})
	if err := rt.SessStore.SaveSession(origin); err != nil {
		t.Fatalf("save origin session: %v", err)
	}
	rt.SetAssistantSessionResolver(func(sessionID string) bool { return sessionID == origin.ID })

	auto, err := rt.Scheduler.CreateAutomation(automation.CreateOptions{
		Title:           "整理项目记忆",
		Template:        automation.TemplateMemoryMaintenance,
		ExecutionScope:  automation.ExecutionScopeProject,
		ProjectID:       "proj_work",
		WorkspacePath:   rt.workspacePath,
		OriginSessionID: origin.ID,
		PermissionMode:  "build",
		Recurring:       true,
		Cron:            "0 9 * * *",
	})
	if err != nil {
		t.Fatalf("CreateAutomation: %v", err)
	}
	if auto.SessionID == source.ID {
		t.Fatal("memory maintenance must not execute in a source conversation")
	}

	if err := rt.Scheduler.Trigger(context.Background(), auto.ID); err != nil {
		t.Fatalf("Trigger: %v", err)
	}
	updated := waitAutomationRunCount(t, rt.Scheduler.Store(), auto.ID, 1)
	if updated.LastError != "" {
		t.Fatalf("memory maintenance failed: %s", updated.LastError)
	}
	if !strings.Contains(updated.LastOutput, "记忆整理完成") {
		t.Fatalf("unexpected report: %q", updated.LastOutput)
	}
	if updated.SessionID == "" || updated.SessionID == source.ID {
		t.Fatalf("memory maintenance session = %q, want a dedicated session", updated.SessionID)
	}

	memDir := config.ProjectMemoryDir(store.ComputeProjectHash(rt.workspacePath))
	body, err := os.ReadFile(filepath.Join(memDir, "test-fact.md"))
	if err != nil {
		t.Fatalf("expected extracted memory file: %v", err)
	}
	if !strings.Contains(string(body), "CGO_ENABLED=0") {
		t.Fatalf("memory body missing fact: %s", body)
	}
	index, err := os.ReadFile(filepath.Join(memDir, "MEMORY.md"))
	if err != nil {
		t.Fatalf("expected MEMORY.md: %v", err)
	}
	if !strings.Contains(string(index), "test-fact.md") {
		t.Fatalf("MEMORY.md missing index pointer: %s", index)
	}

	execSession, err := rt.SessStore.LoadSession(updated.SessionID)
	if err != nil {
		t.Fatalf("load automation session: %v", err)
	}
	if len(execSession.Messages) < 2 {
		t.Fatalf("expected prompt + report in automation session, got %d messages", len(execSession.Messages))
	}
	last := execSession.Messages[len(execSession.Messages)-1]
	if last.Role != types.RoleAssistant || !strings.Contains(last.Content.PlainText(), "记忆整理完成") {
		t.Fatalf("last message should be the maintenance report, got %+v", last)
	}
	first := execSession.Messages[0]
	if first.Role != types.RoleUser || first.DisplayText != "整理本项目记忆" {
		t.Fatalf("first message should be a short synthetic prompt, got %+v", first)
	}

	// 项目任务完成后，宿主给创建它的助手会话追加一条报告；不额外跑模型，
	// 也不把整段执行过程写进对话。
	reloadedOrigin, err := rt.SessStore.LoadSession(origin.ID)
	if err != nil {
		t.Fatalf("load origin session: %v", err)
	}
	originLast := reloadedOrigin.Messages[len(reloadedOrigin.Messages)-1]
	if originLast.Role != types.RoleAssistant || !strings.Contains(originLast.Content.PlainText(), "自动化报告") {
		t.Fatalf("assistant origin should receive a host report, got %+v", originLast)
	}
	if !strings.Contains(originLast.Content.PlainText(), execSession.ID) {
		t.Fatalf("report should link to the execution session, got %q", originLast.Content.PlainText())
	}
}

// 记忆功能关闭时模板必须明确失败，不能悄悄跳过。
func TestRuntime_MemoryMaintenanceRequiresMemoryEnabled(t *testing.T) {
	rt := newTestRuntime(t)
	rt.SetMemoryEnabled(false)

	auto, err := rt.Scheduler.CreateAutomation(automation.CreateOptions{
		Title:          "整理项目记忆",
		Template:       automation.TemplateMemoryMaintenance,
		ExecutionScope: automation.ExecutionScopeProject,
		ProjectID:      "proj_work",
		WorkspacePath:  rt.workspacePath,
		PermissionMode: "build",
		Recurring:      true,
		Cron:           "0 9 * * *",
	})
	if err != nil {
		t.Fatalf("CreateAutomation: %v", err)
	}
	if err := rt.Scheduler.Trigger(context.Background(), auto.ID); err != nil {
		t.Fatalf("Trigger: %v", err)
	}
	// 手动运行失败不累加 run_count（MarkManualRunDispatched 只在成功时结算），
	// 因此这里等运行台账的终态，而不是等 RunCount。
	var failedRun *automation.AutomationRun
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		runs, _ := rt.Scheduler.Store().ListRuns(auto.ID, 5)
		if len(runs) > 0 && runs[0].Outcome == automation.OutcomeFailed {
			failedRun = runs[0]
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if failedRun == nil {
		t.Fatal("expected a failed run record")
	}
	if !strings.Contains(failedRun.Error, "memory is disabled") {
		t.Fatalf("expected explicit memory-disabled error, got %q", failedRun.Error)
	}
}
