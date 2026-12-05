package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/agent"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/plan"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/memory/store"
)

// isolateAppHome 把 ~/.cofellow 重定向到临时目录。
// E2E 会真实创建会话、记忆与配置，不隔离就会把测试数据写进开发者本机的应用目录。
func isolateAppHome(t *testing.T) {
	t.Helper()
	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })
}

func sendSSE(w http.ResponseWriter, flusher http.Flusher, payload any) {
	b, _ := json.Marshal(payload)
	fmt.Fprintf(w, "data: %s\n\n", string(b))
	flusher.Flush()
}

func sendToolCallDelta(w http.ResponseWriter, flusher http.Flusher, id, name, args string) {
	delta := map[string]any{
		"choices": []any{
			map[string]any{
				"delta": map[string]any{
					"tool_calls": []any{
						map[string]any{
							"index": 0,
							"id":    id,
							"type":  "function",
							"function": map[string]any{
								"name":      name,
								"arguments": args,
							},
						},
					},
				},
			},
		},
	}
	sendSSE(w, flusher, delta)
}

func sendToolArgsDelta(w http.ResponseWriter, flusher http.Flusher, partialArgs string) {
	delta := map[string]any{
		"choices": []any{
			map[string]any{
				"delta": map[string]any{
					"tool_calls": []any{
						map[string]any{
							"index": 0,
							"function": map[string]any{
								"arguments": partialArgs,
							},
						},
					},
				},
			},
		},
	}
	sendSSE(w, flusher, delta)
}

// TestE2E_FullAgentAutonomousWorkflow 真实全链路端到端闭环测试：
// 1. 模拟标准 OpenAI / DeepSeek SSE 协议服务端，流式发送思考、文字及切片式 ToolCall；
// 2. 真实启动纯 Go Agent Runtime，调度底层 Read/Write/Bash 真实工具操作沙箱磁盘；
// 3. 验证 SSE 流式 Token 回调与 UI 收集无损；
// 4. 验证会话原子持久化恢复与双轮次记忆沉淀闭环。
func TestE2E_FullAgentAutonomousWorkflow(t *testing.T) {
	tmpWorkspace, err := os.MkdirTemp("", "cofellow-e2e-workspace-*")
	if err != nil {
		t.Fatalf("failed to create temp workspace: %v", err)
	}
	defer os.RemoveAll(tmpWorkspace)
	isolateAppHome(t)

	targetFile := filepath.Join(tmpWorkspace, "main.go")
	scriptFile := filepath.Join(tmpWorkspace, "test.sh")

	var turnCounter atomic.Int32

	// 构造 SSE 模型模拟服务
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)

		turn := turnCounter.Add(1)

		switch turn {
		case 1:
			// 轮次 1：助手产生思考，流式切片发送 write 工具参数写入 main.go
			sendSSE(w, flusher, map[string]any{
				"choices": []any{
					map[string]any{"delta": map[string]any{"reasoning_content": "User wants a Go HTTP server. I will generate main.go."}},
				},
			})
			sendSSE(w, flusher, map[string]any{
				"choices": []any{
					map[string]any{"delta": map[string]any{"content": "I will write main.go for you."}},
				},
			})

			argsRaw, _ := json.Marshal(map[string]any{
				"file_path": targetFile,
				"content":   "package main\n\nfunc main() { println(\"hello\") }\n",
			})
			half := len(argsRaw) / 2
			sendToolCallDelta(w, flusher, "call_write_main", "write", string(argsRaw[:half]))
			sendToolArgsDelta(w, flusher, string(argsRaw[half:]))

			fmt.Fprintf(w, "data: [DONE]\n\n")
			flusher.Flush()

		case 2:
			// 轮次 2：收到 write 成功后，助手写入 test.sh
			sendSSE(w, flusher, map[string]any{
				"choices": []any{
					map[string]any{"delta": map[string]any{"reasoning_content": "Now creating test script."}},
				},
			})
			shArgs, _ := json.Marshal(map[string]any{
				"file_path": scriptFile,
				"content":   "echo e2e-success\n",
			})
			sendToolCallDelta(w, flusher, "call_write_sh", "write", string(shArgs))

			fmt.Fprintf(w, "data: [DONE]\n\n")
			flusher.Flush()

		case 3:
			// 轮次 3：收到 test.sh 创建后，助手执行 bash 工具运行脚本
			sendSSE(w, flusher, map[string]any{
				"choices": []any{
					map[string]any{"delta": map[string]any{"reasoning_content": "Running test.sh via bash tool."}},
				},
			})
			bashArgs, _ := json.Marshal(map[string]any{
				"command": fmt.Sprintf("sh %s", scriptFile),
			})
			sendToolCallDelta(w, flusher, "call_run_sh", "bash", string(bashArgs))

			fmt.Fprintf(w, "data: [DONE]\n\n")
			flusher.Flush()

		case 4:
			// 轮次 4：bash 运行成功，助手输出最终汇报文本，无工具调用，闭环完成
			sendSSE(w, flusher, map[string]any{
				"choices": []any{
					map[string]any{"delta": map[string]any{"reasoning_content": "All tasks completed successfully."}},
				},
			})
			sendSSE(w, flusher, map[string]any{
				"choices": []any{
					map[string]any{"delta": map[string]any{"content": "### ✅ All tasks finished!\n\n1. Created " + targetFile + "\n2. Created script and verified output: `e2e-success`."}},
				},
			})
			fmt.Fprintf(w, "data: [DONE]\n\n")
			flusher.Flush()
		}
	}))
	defer server.Close()

	// 配置环境变量指向 Mock Server
	os.Setenv("COFELLOW_BASE_URL", server.URL)
	os.Setenv("COFELLOW_API_KEY", "sk-e2e-test-key")
	os.Setenv("COFELLOW_MODEL", "deepseek-chat")
	defer func() {
		os.Unsetenv("COFELLOW_BASE_URL")
		os.Unsetenv("COFELLOW_API_KEY")
		os.Unsetenv("COFELLOW_MODEL")
	}()

	var mu sync.Mutex
	var streamedReasoning strings.Builder
	var streamedText strings.Builder

	// 父轮流走 ctx 里的 TurnSink（StreamCallbacks.OnText/OnReasoning 已退役），
	// E2E 必须订阅真实通道，否则永远收不到正文/思考。
	sink := &types.SeqSink{OnEvent: func(ev types.TurnEvent) {
		var payload types.DeltaPayload
		if err := ev.DecodePayload(&payload); err != nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch ev.Kind {
		case types.EventReasoning:
			streamedReasoning.WriteString(payload.Text)
		case types.EventText:
			streamedText.WriteString(payload.Text)
		}
	}}
	ctx := types.WithTurnSink(context.Background(), sink)
	rt, err := agent.NewRuntime(ctx, agent.RuntimeConfig{
		WorkspacePath: tmpWorkspace,
	})
	if err != nil {
		t.Fatalf("NewRuntime failed: %v", err)
	}
	defer rt.Close()

	sess, err := rt.EnsureDefaultSession(tmpWorkspace)
	if err != nil {
		t.Fatalf("EnsureDefaultSession failed: %v", err)
	}

	// 执行完整自主循环
	finalHistory, err := rt.TurnLoop.ExecuteTurn(ctx, "Please create main.go and verify with a test script", sess.Messages)
	if err != nil {
		t.Fatalf("ExecuteTurn failed: %v", err)
	}

	// 1. 验证磁盘真实物理文件被写入
	mainContent, err := os.ReadFile(targetFile)
	if err != nil {
		t.Fatalf("targetFile was not written on disk: %v", err)
	}
	if !strings.Contains(string(mainContent), "println") {
		t.Fatalf("mainContent mismatch: %s", string(mainContent))
	}

	shContent, err := os.ReadFile(scriptFile)
	if err != nil {
		t.Fatalf("scriptFile was not written on disk: %v", err)
	}
	if !strings.Contains(string(shContent), "e2e-success") {
		t.Fatalf("shContent mismatch: %s", string(shContent))
	}

	// 2. 验证流式 Token 完整到达 UI 回调
	mu.Lock()
	collectedReasoning := streamedReasoning.String()
	collectedText := streamedText.String()
	mu.Unlock()

	if !strings.Contains(collectedReasoning, "I will generate main.go") {
		t.Fatalf("streamed reasoning not captured: %s", collectedReasoning)
	}
	if !strings.Contains(collectedText, "All tasks finished") {
		t.Fatalf("streamed text not captured: %s", collectedText)
	}

	// 3. 验证历史消息严格闭合 (包含 System, User, 多个 Assistant+Tool, 最终 Assistant)
	var toolCallsCount int
	var toolResultsCount int
	for _, m := range finalHistory {
		if m.Role == types.RoleAssistant && len(m.ToolCalls) > 0 {
			toolCallsCount += len(m.ToolCalls)
		}
		if m.Role == types.RoleTool {
			toolResultsCount++
		}
	}
	if toolCallsCount != 3 || toolResultsCount != 3 {
		t.Fatalf("tool call invariant broken: calls=%d, results=%d", toolCallsCount, toolResultsCount)
	}

	// 4. 验证会话持久化与恢复无损
	sess.Messages = finalHistory
	if err := rt.SessStore.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession failed: %v", err)
	}

	loadedSess, err := rt.SessStore.LoadSession(sess.ID)
	if err != nil {
		t.Fatalf("LoadSession failed: %v", err)
	}
	if len(loadedSess.Messages) != len(finalHistory) {
		t.Fatalf("loaded session message count mismatch: got %d, expected %d", len(loadedSess.Messages), len(finalHistory))
	}

	// 5. 验证记忆系统跨轮次召回
	_ = rt.MemStore.SaveMemory(&store.MemoryEntry{
		Name:        "e2e-preference",
		Title:       "E2E Preference",
		Description: "Always verify bash scripts with strict flags",
		Type:        store.TypeFeedback,
		Content:     "Set -e in bash scripts.\n**Why:** Prevent cascading errors.",
	})

	recalledBlock, _, err := rt.Retriever.Recall(ctx, "How should we write bash scripts in this project?")
	if err != nil {
		t.Fatalf("Recall failed: %v", err)
	}
	if !strings.Contains(recalledBlock, "Set -e in bash scripts") {
		t.Fatalf("memory recall did not retrieve expected entry: %s", recalledBlock)
	}
}

func TestE2E_PlanModeAndSubagentWorkflow(t *testing.T) {
	tmpWorkspace, err := os.MkdirTemp("", "cofellow-e2e-plan-*")
	if err != nil {
		t.Fatalf("failed to create temp workspace: %v", err)
	}
	defer os.RemoveAll(tmpWorkspace)
	isolateAppHome(t)

	var turnCounter atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)

		reqBytes, _ := io.ReadAll(r.Body)
		reqStr := string(reqBytes)

		// 拦截识别子智能体的独立请求 (子智能体拥有隔离的历史上下文)
		if strings.Contains(reqStr, "Check if modernc.org/sqlite is present") && !strings.Contains(reqStr, "call_agent_sub") {
			sendSSE(w, flusher, map[string]any{
				"choices": []any{
					map[string]any{"delta": map[string]any{"content": "Exploration report: modernc.org/sqlite is ready."}},
				},
			})
			fmt.Fprintf(w, "data: [DONE]\n\n")
			flusher.Flush()
			return
		}

		turn := turnCounter.Add(1)

		switch turn {
		case 1:
			// 步 1: 进入计划模式
			sendSSE(w, flusher, map[string]any{
				"choices": []any{
					map[string]any{"delta": map[string]any{"reasoning_content": "Entering plan mode first."}},
				},
			})
			sendToolCallDelta(w, flusher, "call_enter_plan", "EnterPlanMode", "{}")
			fmt.Fprintf(w, "data: [DONE]\n\n")
			flusher.Flush()

		case 2:
			// 步 2: 提出架构决策问题
			qArgs, _ := json.Marshal(map[string]any{
				"questions": []any{
					map[string]any{
						"question":    "Which database engine should we adopt?",
						"header":      "Database",
						"multiSelect": false,
						"options": []any{
							map[string]any{"label": "SQLite", "description": "Local embedded file"},
							map[string]any{"label": "PostgreSQL", "description": "Client-server RDMS"},
						},
					},
				},
			})
			sendToolCallDelta(w, flusher, "call_ask_q", "AskUserQuestion", string(qArgs))
			fmt.Fprintf(w, "data: [DONE]\n\n")
			flusher.Flush()

		case 3:
			// 步 3: 产出规划并请求审批退出计划模式
			planArgs, _ := json.Marshal(map[string]any{
				"plan": "# Architecture Plan\n\nAdopt SQLite with pure Go driver.",
				"allowedPrompts": []any{
					map[string]any{"tool": "bash", "prompt": "install sqlite driver"},
				},
			})
			sendToolCallDelta(w, flusher, "call_exit_plan", "ExitPlanMode", string(planArgs))
			fmt.Fprintf(w, "data: [DONE]\n\n")
			flusher.Flush()

		case 4:
			// 步 4: 计划获批后，派发只读子智能体进行代码扫描
			subagentArgs, _ := json.Marshal(map[string]any{
				"description":   "Scan for existing db imports",
				"prompt":        "Check if modernc.org/sqlite is present",
				"subagent_type": "explore",
			})
			sendToolCallDelta(w, flusher, "call_agent_sub", "Agent", string(subagentArgs))
			fmt.Fprintf(w, "data: [DONE]\n\n")
			flusher.Flush()

		case 5:
			// 步 5: 最终总结完成
			sendSSE(w, flusher, map[string]any{
				"choices": []any{
					map[string]any{"delta": map[string]any{"content": "Plan approved and subagent exploration completed."}},
				},
			})
			fmt.Fprintf(w, "data: [DONE]\n\n")
			flusher.Flush()
		}
	}))
	defer server.Close()

	os.Setenv("COFELLOW_BASE_URL", server.URL)
	os.Setenv("COFELLOW_API_KEY", "sk-e2e-plan-key")
	defer func() {
		os.Unsetenv("COFELLOW_BASE_URL")
		os.Unsetenv("COFELLOW_API_KEY")
	}()

	ctx := context.Background()
	rt, err := agent.NewRuntime(ctx, agent.RuntimeConfig{WorkspacePath: tmpWorkspace})
	if err != nil {
		t.Fatalf("NewRuntime failed: %v", err)
	}
	defer rt.Close()

	rt.PlanCtrl.SetAnswerResolver(func(q plan.Question) string {
		return "SQLite"
	})

	// ExitPlanMode 现在会阻塞到真实审批；后台模拟用户点击 Approve。
	approved := make(chan struct{})
	go func() {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if rt.PlanCtrl.GetStatus() == plan.StatusPendingReview {
				if err := rt.PlanCtrl.ApprovePlan(); err == nil {
					close(approved)
					return
				}
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()

	finalHistory, err := rt.TurnLoop.ExecuteTurn(ctx, "Let's design database layer", nil)
	if err != nil {
		t.Fatalf("ExecuteTurn failed: %v", err)
	}

	select {
	case <-approved:
	case <-time.After(5 * time.Second):
		t.Fatal("plan approval was not observed")
	}

	for i, m := range finalHistory {
		t.Logf("[%d] role=%s text=%q toolCalls=%d", i, m.Role, m.Content.Text, len(m.ToolCalls))
	}

	// 审批通过后方案内容保留，状态为 approved。
	content, _, status := rt.PlanCtrl.GetPlan()
	if status != plan.StatusApproved {
		t.Fatalf("expected plan status approved, got %s", status)
	}
	if !strings.Contains(content, "Adopt SQLite") {
		t.Fatalf("plan content mismatch: %s", content)
	}

	// 验证子智能体已成功完成并返回成果
	lastMsg := finalHistory[len(finalHistory)-1]
	if !strings.Contains(lastMsg.Content.Text, "subagent exploration completed") {
		t.Fatalf("final message mismatch: %s", lastMsg.Content.Text)
	}
}
