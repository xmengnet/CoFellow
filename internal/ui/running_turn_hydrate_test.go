package ui

import (
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/types"
)

// TestChatApp_ActivateSessionLocked_RunningTurnNotDuplicated 覆盖「同一轮被画两遍」。
//
// 现场：轮次跑到 1 分钟以上，侧栏点一下这个任务（或切走再切回），
// 同一段旁白与同一批工具卡出现两次——前半段是中途检查点落盘的半成品，
// 后半段是仍在流式接收的活跃消息。
//
// 成因：activateSessionLocked 的既有假设是「正在跑的轮次不在 sess.Messages 里，
// 历史只在轮次结束时写回」。中途检查点（agent/session/checkpoint.go）把这个
// 假设打破了：它每 10 秒把本轮稳定前缀写进同一个 store，hydrate 就会读到一份
// 半成品，再 append 活跃消息，同一轮于是有了两份。
func TestChatApp_ActivateSessionLocked_RunningTurnNotDuplicated(t *testing.T) {
	model := newGatedModel()
	app, store, a, _ := newReproApp(t, model)

	app.mu.Lock()
	app.activateSessionLocked(a, false)
	app.mu.Unlock()
	app.SubmitPrompt("问题 A")

	// 等流式正文到达：此时活跃消息已有一份「部分输出」。
	ok := waitUntil(t, 3e9, func() bool {
		app.mu.Lock()
		defer app.mu.Unlock()
		live := app.activeAssistFor(a.ID)
		return live != nil && strings.Contains(live.Text, "部分输出")
	})
	if !ok {
		model.finish()
		t.Fatal("streaming text never reached the live message")
	}

	// 模拟 10 秒检查点：把本轮已产生的稳定前缀写进 store（用户消息 + 半成品助手消息）。
	stored, err := store.LoadSession(a.ID)
	if err != nil {
		model.finish()
		t.Fatalf("LoadSession: %v", err)
	}
	stored.Messages = append(stored.Messages, types.ModelMessage{
		Role:    types.RoleAssistant,
		Content: types.NewTextContent("部分输出"),
	})
	if err := store.SaveSession(stored); err != nil {
		model.finish()
		t.Fatalf("SaveSession: %v", err)
	}

	// 用户从侧栏点回这个正在跑的任务。
	app.mu.Lock()
	app.activateSessionLocked(stored, false)
	assistCount := 0
	for _, m := range app.Messages {
		if m.Role == types.RoleAssistant && strings.Contains(m.Text, "部分输出") {
			assistCount++
		}
	}
	app.mu.Unlock()
	model.finish()

	if assistCount != 1 {
		t.Fatalf("running turn rendered %d times after re-activation, want 1", assistCount)
	}
}

// TestStripHydratedRunningTail_KeepsCompletedHistory 防止去重误删真正的往轮内容。
//
// 只有「检查点写下的本轮半成品」才该摘掉。上一轮已经完整收尾、正文与活跃消息
// 毫无关联时必须原样保留——否则用户切回会话会莫名丢掉最后一轮回答。
func TestStripHydratedRunningTail_KeepsCompletedHistory(t *testing.T) {
	prev := &ChatMessageItem{ID: 2, Role: types.RoleAssistant, Text: "上一轮的完整回答", Parts: []MessagePart{{Kind: PartText, Text: "上一轮的完整回答"}}}
	user := &ChatMessageItem{ID: 3, Role: types.RoleUser, Text: "本轮提问"}
	live := &ChatMessageItem{ID: 4, Role: types.RoleAssistant, Text: "本轮正在写的回答", Parts: []MessagePart{{Kind: PartText, Text: "本轮正在写的回答"}}}

	items := []*ChatMessageItem{prev, user, live}
	got := stripHydratedRunningTail(items, live)
	if len(got) != len(items) {
		t.Fatalf("completed history was dropped: got %d items, want %d", len(got), len(items))
	}

	// 活跃消息本身也在 items 里时（例如重复调用），同样不能误删往轮。
	got = stripHydratedRunningTail(items, &ChatMessageItem{ID: 5, Role: types.RoleAssistant, Text: "完全无关的另一段"})
	if len(got) != len(items) {
		t.Fatalf("unrelated live text must not drop history: got %d items, want %d", len(got), len(items))
	}
}

// TestStripHydratedRunningTail_SteerBubblesKept 覆盖轮中插话。
//
// 插话会在本轮中间插入一条真实用户消息，把本轮切成「插话前 / 插话后」两段助手
// 消息。检查点落盘后两段都会出现在 hydrate 结果里，去重必须把两段助手都摘掉，
// 同时保留提问气泡与插话气泡——用户亲手输入的内容一条都不能消失。
func TestStripHydratedRunningTail_SteerBubblesKept(t *testing.T) {
	start := time.Now()
	live := &ChatMessageItem{
		ID:            5,
		Role:          types.RoleAssistant,
		Text:          "第一段旁白\n\n第二段旁白",
		Parts:         []MessagePart{{Kind: PartText, Text: "第一段旁白"}, {Kind: PartText, Text: "第二段旁白"}},
		TurnStartedAt: start,
	}

	completedPrev := &ChatMessageItem{ID: 1, Role: types.RoleUser, Text: "上一轮提问", CreatedAt: start.Add(-time.Minute)}
	completedPrevAssist := &ChatMessageItem{ID: 2, Role: types.RoleAssistant, Text: "上一轮回答", CreatedAt: start.Add(-50 * time.Second)}
	userAsk := &ChatMessageItem{ID: 3, Role: types.RoleUser, Text: "本轮提问", CreatedAt: start}
	staleBeforeSteer := &ChatMessageItem{ID: 4, Role: types.RoleAssistant, Text: "第一段旁白", Parts: []MessagePart{{Kind: PartText, Text: "第一段旁白"}}, CreatedAt: start.Add(5 * time.Second)}
	steer := &ChatMessageItem{ID: 6, Role: types.RoleUser, Text: "插话内容", CreatedAt: start.Add(8 * time.Second)}
	staleAfterSteer := &ChatMessageItem{ID: 7, Role: types.RoleAssistant, Text: "第二段旁白", Parts: []MessagePart{{Kind: PartText, Text: "第二段旁白"}}, CreatedAt: start.Add(10 * time.Second)}

	items := []*ChatMessageItem{completedPrev, completedPrevAssist, userAsk, staleBeforeSteer, steer, staleAfterSteer}
	got := stripHydratedRunningTail(items, live)

	want := []int{1, 2, 3, 6}
	if len(got) != len(want) {
		t.Fatalf("got %d items, want %d: %+v", len(got), len(want), got)
	}
	for i, id := range want {
		if got[i].ID != id {
			t.Fatalf("item %d has ID %d, want %d", i, got[i].ID, id)
		}
	}
}
