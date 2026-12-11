package builtin

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

func newReadSessionFixture(t *testing.T) (*ReadSessionTool, *session.Session, *session.Session) {
	t.Helper()
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target, err := store.CreateSession(t.TempDir(), "被引用的任务")
	if err != nil {
		t.Fatal(err)
	}
	target.Messages = []types.ModelMessage{
		{ID: "m1", Role: types.RoleUser, Content: types.NewTextContent("第一问"), CreatedAt: time.Now()},
		{ID: "m2", Role: types.RoleAssistant, Content: types.NewTextContent("第一答"), CreatedAt: time.Now()},
		// synthetic 提醒与压缩摘要都不是用户看到的对话，读取时必须剔除。
		{ID: "m3", Role: types.RoleUser, Content: types.NewTextContent("隐藏提醒"), Synthetic: true},
		{ID: "m4", Role: types.RoleSystem, Content: types.NewTextContent("压缩摘要"), CompactSummary: true},
		// 只有工具调用、没有正文的 assistant 消息不占页。
		{ID: "m5", Role: types.RoleAssistant, Content: types.NewTextContent(""), ToolCalls: []types.ModelToolCall{{ID: "c1", Name: "read"}}},
		{ID: "m6", Role: types.RoleTool, Content: types.NewTextContent("工具结果"), ToolCallID: "c1"},
	}
	if err := store.SaveSession(target); err != nil {
		t.Fatal(err)
	}
	return NewReadSessionTool(store), target, target
}

func runReadSession(t *testing.T, tool *ReadSessionTool, input ReadSessionInput) (string, error) {
	t.Helper()
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	return tool.Execute(context.Background(), raw)
}

func TestReadSession_Summary(t *testing.T) {
	tool, target, _ := newReadSessionFixture(t)
	out, err := runReadSession(t, tool, ReadSessionInput{SessionID: target.ID, View: "summary"})
	if err != nil {
		t.Fatalf("summary: %v", err)
	}
	var got struct {
		Session struct {
			SessionID     string `json:"sessionId"`
			WorkspacePath string `json:"workspacePath"`
		} `json:"session"`
		Title        string `json:"title"`
		MessageCount int    `json:"messageCount"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("decode summary: %v (%s)", err, out)
	}
	if got.Session.SessionID != target.ID || got.Title != "被引用的任务" {
		t.Fatalf("summary = %+v", got)
	}
	if got.MessageCount != len(target.Messages) {
		t.Fatalf("messageCount = %d, want %d", got.MessageCount, len(target.Messages))
	}
}

func TestReadSession_MessagesFilterHiddenAndPageByOffset(t *testing.T) {
	tool, target, _ := newReadSessionFixture(t)
	out, err := runReadSession(t, tool, ReadSessionInput{SessionID: target.ID, View: "messages", Limit: 1})
	if err != nil {
		t.Fatalf("messages: %v", err)
	}
	var page struct {
		Messages   []readSessionMessage `json:"messages"`
		NextCursor string               `json:"nextCursor"`
	}
	if err := json.Unmarshal([]byte(out), &page); err != nil {
		t.Fatalf("decode messages: %v (%s)", err, out)
	}
	if len(page.Messages) != 1 || page.Messages[0].ID != "m1" {
		t.Fatalf("first page = %+v", page.Messages)
	}
	if page.NextCursor != "offset:1" {
		t.Fatalf("nextCursor = %q, want offset:1", page.NextCursor)
	}

	out, err = runReadSession(t, tool, ReadSessionInput{SessionID: target.ID, View: "messages", Cursor: page.NextCursor, Limit: 10})
	if err != nil {
		t.Fatalf("second page: %v", err)
	}
	page = struct {
		Messages   []readSessionMessage `json:"messages"`
		NextCursor string               `json:"nextCursor"`
	}{}
	if err := json.Unmarshal([]byte(out), &page); err != nil {
		t.Fatalf("decode messages: %v (%s)", err, out)
	}
	var ids []string
	for _, message := range page.Messages {
		ids = append(ids, message.ID)
	}
	// 可见序列是 m1,m2,m6：m3/m4 是隐藏消息，m5 无正文。
	want := []string{"m2", "m6"}
	if strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Fatalf("second page ids = %v, want %v", ids, want)
	}
	if page.NextCursor != "" {
		t.Fatalf("unexpected nextCursor %q after the last page", page.NextCursor)
	}
}

func TestReadSession_RejectsBadInputAndMissingSession(t *testing.T) {
	tool, _, _ := newReadSessionFixture(t)
	cases := []ReadSessionInput{
		{SessionID: "not-a-session", View: "summary"},
		{SessionID: "sess_x", View: "history"},
		{SessionID: "sess_x", View: "summary"},
	}
	for _, input := range cases {
		if _, err := runReadSession(t, tool, input); err == nil {
			t.Fatalf("input %+v should fail", input)
		}
	}
	// 非法 cursor 必须拒绝，而不是静默从第一页重读。
	if _, err := runReadSession(t, tool, ReadSessionInput{SessionID: "sess_missing", View: "messages", Cursor: "page2"}); err == nil {
		t.Fatal("invalid cursor should fail")
	}
}

func TestReadSession_TruncatesHugeMessage(t *testing.T) {
	store, err := session.NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target, err := store.CreateSession(t.TempDir(), "长日志")
	if err != nil {
		t.Fatal(err)
	}
	target.Messages = []types.ModelMessage{{
		ID:      "m1",
		Role:    types.RoleTool,
		Content: types.NewTextContent(strings.Repeat("日志行\n", 5000)),
	}}
	if err := store.SaveSession(target); err != nil {
		t.Fatal(err)
	}
	tool := NewReadSessionTool(store)
	out, err := runReadSession(t, tool, ReadSessionInput{SessionID: target.ID, View: "messages"})
	if err != nil {
		t.Fatalf("messages: %v", err)
	}
	var page struct {
		Messages  []readSessionMessage `json:"messages"`
		Truncated bool                 `json:"truncated"`
	}
	if err := json.Unmarshal([]byte(out), &page); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(page.Messages) != 1 || !page.Truncated {
		t.Fatalf("expected one truncated message, got %+v", page)
	}
	if len(page.Messages[0].Text) > readSessionTextBudgetBytes {
		t.Fatalf("message text %d bytes exceeds budget %d", len(page.Messages[0].Text), readSessionTextBudgetBytes)
	}
}
