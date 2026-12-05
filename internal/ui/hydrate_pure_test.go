package ui

import (
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// TestHydrateMessages_PureNoAppState 锁定抽取后的纯函数行为：
// 不依赖 ChatApp，就能把持久化历史还原成按轮次聚合的行。
//
// 这条路径是子智能体详情页的渲染基础——它必须与主对话完全一致，
// 否则同一份 transcript 在两个视图里会呈现不同的轮次切分。
func TestHydrateMessages_PureNoAppState(t *testing.T) {
	history := []types.ModelMessage{
		{Role: types.RoleSystem, Content: types.NewTextContent("system prompt")},
		{Role: types.RoleUser, Content: types.NewTextContent("调研一下")},
		{
			Role:      types.RoleAssistant,
			Content:   types.NewTextContent("我先看看"),
			ToolCalls: []types.ModelToolCall{{ID: "call_1", Name: "read", Input: []byte(`{"path":"a.go"}`)}},
		},
		{Role: types.RoleTool, ToolCallID: "call_1", Content: types.NewTextContent("package a")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("报告正文")},
	}

	items := hydrateMessages(history, hydrateOptions{})
	if len(items) != 2 {
		t.Fatalf("got %d rows, want 2 (user + assistant)", len(items))
	}
	if items[0].Role != types.RoleUser || items[0].Text != "调研一下" {
		t.Errorf("user row = %+v", items[0])
	}
	assist := items[1]
	if assist.Role != types.RoleAssistant {
		t.Fatalf("assistant row role = %q", assist.Role)
	}
	if !assist.Done {
		t.Error("assistant row must be Done when all tool calls are closed")
	}
	// 正文与工具卡都在 parts 里，且顺序保留（先文字再工具再文字）。
	if len(assist.Parts) < 3 {
		t.Fatalf("expect text + tool + text parts, got %d: %+v", len(assist.Parts), assist.Parts)
	}
	var sawTool bool
	for _, p := range assist.Parts {
		if p.Kind == PartTool && p.Tool != nil && p.Tool.ToolCallID == "call_1" {
			sawTool = true
			if p.Tool.Output != "package a" {
				t.Errorf("tool output = %q, want package a", p.Tool.Output)
			}
		}
	}
	if !sawTool {
		t.Fatalf("tool part missing: %+v", assist.Parts)
	}
	// system 消息不能变成可见行。
	for _, m := range items {
		if m.Role == types.RoleSystem || m.Role == types.RoleTool {
			t.Errorf("system/tool message must not be rendered as a row: %+v", m)
		}
	}
}

// TestHydrateMessages_PendingToolCallMarksUndone 覆盖「这一轮没有完整落盘」：
// 悬空工具调用让 Done=false，UI 据此不显示「已完成」操作栏。
func TestHydrateMessages_PendingToolCallMarksUndone(t *testing.T) {
	history := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("跑个命令")},
		{
			Role:      types.RoleAssistant,
			ToolCalls: []types.ModelToolCall{{ID: "call_open", Name: "bash"}},
		},
	}
	items := hydrateMessages(history, hydrateOptions{})
	if len(items) != 2 {
		t.Fatalf("got %d rows, want 2", len(items))
	}
	if items[1].Done {
		t.Error("assistant row must not be Done while a tool call is still pending")
	}
}

// TestHydrateMessages_IndependentIDSpace 验证两个调用方的消息 ID 空间互不影响：
// 子智能体详情用 tab 自己的计数器，主对话用 app.nextMsgID。
func TestHydrateMessages_IndependentIDSpace(t *testing.T) {
	history := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("q1")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("a1")},
		{Role: types.RoleUser, Content: types.NewTextContent("q2")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("a2")},
	}

	var subSeq int
	sub := hydrateMessages(history, hydrateOptions{nextMsgID: func() int {
		subSeq++
		return subSeq
	}})
	if len(sub) != 4 {
		t.Fatalf("got %d rows, want 4", len(sub))
	}
	// 每次调用从 1 开始，不与主会话共享（否则 MyGo 会复用错误的元素状态）。
	if sub[0].ID != 1 || sub[3].ID != 4 {
		t.Errorf("subagent ids = %d..%d, want 1..4", sub[0].ID, sub[3].ID)
	}
}

// TestHydrateMessages_SkipsInterruptNoticeBubble 验证中断标记不产生用户气泡：
// 它是模型上下文提示，不是用户真的发了一条消息。
func TestHydrateMessages_SkipsInterruptNoticeBubble(t *testing.T) {
	history := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("做事")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("做了一半")},
		{Role: types.RoleUser, Content: types.NewTextContent("[Request interrupted by user]")},
	}
	items := hydrateMessages(history, hydrateOptions{})
	for _, m := range items {
		if m.Role == types.RoleUser && m.Text == "[Request interrupted by user]" {
			t.Fatalf("interrupt notice must not render as a user bubble: %+v", m)
		}
	}
}

// TestHydrateMessages_RestoresGeneratedImages 验证切回会话后模型直出图片仍在：
// 它们来自 assistant 消息的 Artifacts，属于回复内容，不能混进工具卡。
func TestHydrateMessages_RestoresGeneratedImages(t *testing.T) {
	gen := types.ToolArtifact{
		ID: "gen-1", Kind: "image", Path: "/tmp/cofellow/gen-1.png",
		Name: "gen-1.png", MIME: "image/png", Label: "模型生成图片",
	}
	history := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("画只猫")},
		{
			Role:      types.RoleAssistant,
			Content:   types.NewTextContent("画好了"),
			Artifacts: []types.ToolArtifact{gen},
		},
	}
	items := hydrateMessages(history, hydrateOptions{})
	if len(items) != 2 {
		t.Fatalf("got %d rows, want 2", len(items))
	}
	assist := items[1]
	if len(assist.GeneratedImages) != 1 || assist.GeneratedImages[0].Path != gen.Path {
		t.Fatalf("generated images = %+v, want %+v", assist.GeneratedImages, gen)
	}
	for _, p := range assist.Parts {
		if p.Kind == PartTool {
			t.Fatalf("assistant artifact must not become a tool part: %+v", p)
		}
	}
}

// TestSyncGeneratedImagesFromHistory_CollectsEveryStep 验证模型在中间步骤出图、
// 随后继续调工具时，图片仍归到该轮（不能只看最后一条 assistant 消息）。
func TestSyncGeneratedImagesFromHistory_CollectsEveryStep(t *testing.T) {
	first := types.ToolArtifact{ID: "g1", Kind: "image", Path: "/tmp/g1.png", Name: "g1.png"}
	second := types.ToolArtifact{ID: "g2", Kind: "image", Path: "/tmp/g2.png", Name: "g2.png"}
	history := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.NewTextContent("先画图再写文件")},
		{Role: types.RoleAssistant, Artifacts: []types.ToolArtifact{first}},
		{Role: types.RoleTool, ToolCallID: "c1", Content: types.NewTextContent("ok")},
		{Role: types.RoleAssistant, Content: types.NewTextContent("完成"), Artifacts: []types.ToolArtifact{second}},
	}
	msg := &ChatMessageItem{Role: types.RoleAssistant}
	syncGeneratedImagesFromHistory(msg, history, 0)
	if len(msg.GeneratedImages) != 2 {
		t.Fatalf("generated images = %+v, want 2", msg.GeneratedImages)
	}
	// 重复收尾必须整份替换，不能叠加出重复图片。
	syncGeneratedImagesFromHistory(msg, history, 0)
	if len(msg.GeneratedImages) != 2 {
		t.Fatalf("re-sync duplicated images: %+v", msg.GeneratedImages)
	}
}
