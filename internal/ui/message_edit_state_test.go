package ui

// message_edit_state_test.go：内联编辑态与「从底部输入框发送」的互斥。
//
// 用户反馈：点某条消息的编辑按钮后，不保存也不取消，直接在下方的输入框
// 发新消息，上面那条消息仍然停在编辑态。发送新消息应当收起所有内联编辑。

import (
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

func TestComposerSendCancelsInlineEdit(t *testing.T) {
	runner := &mockSteerRunner{}
	app := NewChatApp(runner, nil, nil, nil)
	app.CurrentSession = &session.Session{ID: "sess_edit_send"}
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "你可以做什么", Editing: true, EditText: "你可以做什么"},
	}

	app.SubmitPrompt("新消息")

	app.mu.Lock()
	defer app.mu.Unlock()
	for _, m := range app.Messages {
		if m == nil || m.ID != 1 {
			continue
		}
		if m.Editing || m.EditText != "" {
			t.Fatalf("inline edit should be cancelled by a composer send: %+v", m)
		}
		return
	}
	t.Fatal("edited message disappeared from the list")
}
