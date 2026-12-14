package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/core/types"
)

// TestChatApp_ExportKnowledgeCitationSnapshot 导出「知识库检索 + 正文引用角标 + 来源列表」
// 的视觉快照，便于人工核对渲染效果（项目没有 golden image 对比）。
func TestChatApp_ExportKnowledgeCitationSnapshot(t *testing.T) {
	app, store, _ := newIsolatedChatApp(t)
	sess, err := store.CreateSession(".", "知识库引用视觉验收")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	kbOutput := "1. [cite:kc_abc] 《金三WMS操作手册》 片段#0 字节 0-140 相关度 0.512（hybrid）\n" +
		"承运商配置有误：接口信息里有重复的工厂号，删除重复工厂后再保存。\n\n" +
		"2. [cite:kc_def] 《金三WMS操作手册》 片段#7 字节 210-360 相关度 0.486（hybrid）\n" +
		"面单订购服务不存在时，请先向供应商订购该物流公司的电子面单。"
	sess.Messages = []types.ModelMessage{
		{Role: types.RoleSystem, Content: types.ModelMessageContent{IsText: true, Text: "system prompt"}},
		{Role: types.RoleUser, Content: types.ModelMessageContent{IsText: true, Text: "根据知识库查询：常见的获取运单失败怎么处理？"}},
		{
			Role:    types.RoleAssistant,
			Content: types.ModelMessageContent{IsText: true, Text: "我来帮你在知识库中查询「获取运单失败」的相关处理。"},
			ToolCalls: []types.ModelToolCall{
				{ID: "call_kb", Name: "kb_search", Input: []byte(`{"query":"获取运单失败处理"}`)},
			},
		},
		{Role: types.RoleTool, ToolCallID: "call_kb", Content: types.ModelMessageContent{IsText: true, Text: kbOutput}},
		{
			Role: types.RoleAssistant,
			Content: types.ModelMessageContent{IsText: true, Text: "根据知识库检索，获取运单失败的常见原因与处理如下：\n\n" +
				"### 一、承运商配置问题\n\n" +
				"- **接口信息匹配到多个工厂号**：承运商配置有误，删除重复工厂后再保存。[cite:kc_abc]\n" +
				"- **面单订购服务不存在**：先向供应商订购该物流公司的电子面单。[cite:kc_def]\n\n" +
				"以上均来自知识库《金三WMS操作手册》。"},
		},
	}
	if err := store.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	app.SelectSession(sess.ID)

	tt := ui.NewTesterWith(app.View, 1180, 900, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()
	savePNG(t, "/tmp/cofellow_kb_citation.png", tt.Image())
}
