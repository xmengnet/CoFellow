package ui

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// newQueuePanelTestApp 构造一个会话态应用：有消息、有会话、无内核服务。
// 队列操作只测 UI 状态机；内核语义由 agent/service 的 queue_test 覆盖。
func newQueuePanelTestApp(t *testing.T) *ChatApp {
	t.Helper()
	withTempHome(t)
	app := NewChatApp(&mockSteerRunner{}, nil, nil, nil)
	app.Service = nil
	app.Draft = false
	sess := &session.Session{ID: "sess_queue_ui"}
	app.CurrentSession = sess
	app.Messages = []*ChatMessageItem{{ID: 1, Role: types.RoleUser, Text: "hello", Done: true}}
	return app
}

// 回车排队后的面板必须有立即/编辑/删除三个动作与附件第二行。
func TestQueuePanel_RendersActionsAndAttachments(t *testing.T) {
	app := newQueuePanelTestApp(t)
	sess := app.CurrentSession
	app.QueuedPrompts[sess.ID] = []QueuedPrompt{{
		ID:        1,
		Text:      "继续补计划模式",
		ClientRef: "ref_1",
		Attachments: []*Attachment{
			{ID: "img", Name: "image.png", Kind: AttachmentImage, MediaType: "image/png"},
		},
	}}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	for _, want := range []string{"继续补计划模式", "image.png", "立即"} {
		if !tt.HasText(want) {
			t.Fatalf("queue panel missing %q; texts=%v", want, tt.Texts())
		}
	}
	if _, ok := tt.Find("send-now-queued:继续补计划模式"); !ok {
		t.Fatalf("send-now button missing; texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("edit-queued:继续补计划模式"); !ok {
		t.Fatalf("edit button missing; texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("remove-queued:继续补计划模式"); !ok {
		t.Fatalf("remove button missing; texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("drag-queued:继续补计划模式"); !ok {
		t.Fatalf("drag handle missing; texts=%v", tt.Texts())
	}
}

// 流式期间占位文案切换为「继续输入以排队后续修改」。
func TestQueuePanel_PlaceholderFollowsQueueMode(t *testing.T) {
	app := newQueuePanelTestApp(t)
	seat, err := app.Seats.Seat(app.CurrentSession.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seat.Submit(agentsession.Submission{SessionID: app.CurrentSession.ID}); err != nil {
		t.Fatal(err)
	}

	tt := ui.NewTester(app.View, 1180, 800)
	tt.Frame()
	info, ok := tt.Access("消息输入")
	if !ok {
		t.Fatal("composer input not found")
	}
	if info.Placeholder != "继续输入以排队后续修改" {
		t.Fatalf("placeholder = %q", info.Placeholder)
	}
}

// 原位编辑：载入正文与附件、暂存草稿；取消后恢复。
func TestQueueEdit_LoadsAndCancels(t *testing.T) {
	app := newQueuePanelTestApp(t)
	sess := app.CurrentSession
	app.Input = "当前草稿"
	app.PendingAttachments = []*Attachment{{ID: "draft", Name: "draft.txt", Kind: AttachmentText}}
	app.QueuedPrompts[sess.ID] = []QueuedPrompt{{
		ID:        1,
		Text:      "排队中的问题",
		ClientRef: "ref_1",
		Attachments: []*Attachment{
			{ID: "q", Name: "queued.png", Kind: AttachmentImage},
		},
	}}

	if !app.EditQueuedPrompt(1) {
		t.Fatal("enter queue edit failed")
	}
	if app.Input != "排队中的问题" {
		t.Fatalf("composer input = %q", app.Input)
	}
	if len(app.PendingAttachments) != 1 || app.PendingAttachments[0].Name != "queued.png" {
		t.Fatalf("attachments = %+v", app.PendingAttachments)
	}
	if app.QueueEdit == nil || app.QueueEdit.ItemID != 1 {
		t.Fatalf("queue edit state = %+v", app.QueueEdit)
	}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()
	if !tt.HasText("正在编辑排队消息") || !tt.HasText("正在下方编辑") {
		t.Fatalf("edit indicators missing; texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("cancel-queued-edit"); !ok {
		t.Fatalf("cancel edit button missing; texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("send-now-queued:排队中的问题"); ok {
		t.Fatal("editing row must hide send-now action")
	}

	app.CancelQueueEdit()
	if app.QueueEdit != nil {
		t.Fatalf("queue edit state should clear, got %+v", app.QueueEdit)
	}
	if app.Input != "当前草稿" {
		t.Fatalf("restored input = %q", app.Input)
	}
	if len(app.PendingAttachments) != 1 || app.PendingAttachments[0].Name != "draft.txt" {
		t.Fatalf("restored attachments = %+v", app.PendingAttachments)
	}
}

// 提交原位编辑：队列项原地更新，输入框恢复进入编辑前的草稿。
func TestQueueEdit_SubmitReplacesQueuedText(t *testing.T) {
	app := newQueuePanelTestApp(t)
	sess := app.CurrentSession
	app.Input = "当前草稿"
	app.QueuedPrompts[sess.ID] = []QueuedPrompt{{
		ID:        1,
		Text:      "旧问题",
		ClientRef: "ref_1",
	}}
	if !app.EditQueuedPrompt(1) {
		t.Fatal("enter queue edit failed")
	}

	app.SubmitPrompt("改过的问题")

	if app.QueueEdit != nil {
		t.Fatalf("queue edit state should clear, got %+v", app.QueueEdit)
	}
	queued := app.queuedForCurrentLocked()
	if len(queued) != 1 || queued[0].Text != "改过的问题" {
		t.Fatalf("queued item = %+v", queued)
	}
	if app.Input != "当前草稿" {
		t.Fatalf("restored input = %q", app.Input)
	}
}

// 本地重排：拖到目标行前面/后面都按原版锚点语义落到正确位置。
func TestQueueReorder_LocalOrder(t *testing.T) {
	app := newQueuePanelTestApp(t)
	sess := app.CurrentSession
	app.QueuedPrompts[sess.ID] = []QueuedPrompt{
		{ID: 1, Text: "a"},
		{ID: 2, Text: "b"},
		{ID: 3, Text: "c"},
	}

	// 把 a 拖到 b 上：向下拖，放到 b 之后。
	if !app.MoveQueuedPrompt(1, 2) {
		t.Fatal("move a over b failed")
	}
	if got := queueTexts(app.queuedForCurrentLocked()); got != "b,a,c" {
		t.Fatalf("order after a over b = %s", got)
	}
	// 把 c 拖到 b 上：向上拖，放到 b 之前。
	if !app.MoveQueuedPrompt(3, 2) {
		t.Fatal("move c over b failed")
	}
	if got := queueTexts(app.queuedForCurrentLocked()); got != "c,b,a" {
		t.Fatalf("order after c over b = %s", got)
	}
}

func queueTexts(items []QueuedPrompt) string {
	out := ""
	for i, item := range items {
		if i > 0 {
			out += ","
		}
		out += item.Text
	}
	return out
}

// TestQueuePanelSnapshot 写出队列面板快照，便于人工核对接通后的排版。
func TestQueuePanelSnapshot(t *testing.T) {
	app := newQueuePanelTestApp(t)
	sess := app.CurrentSession
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "还有你看下实际的计划模式是不是没实现，计划模式是很其他模式不一样的，你可以研究一下", Done: true},
		{ID: 2, Role: types.RoleAssistant, Text: "我看一下。", Done: true},
	}
	app.QueuedPrompts[sess.ID] = []QueuedPrompt{
		{
			ID:        1,
			Text:      "还有你看下实际的计划模式是不是没实现，计划模式是很其他模式不一样的，你可以研...",
			ClientRef: "ref_1",
			Attachments: []*Attachment{
				{ID: "img", Name: "image.png", Kind: AttachmentImage, MediaType: "image/png"},
			},
		},
		{ID: 2, Text: "再补一条：队列面板要能立即发送、编辑和删除", ClientRef: "ref_2"},
	}
	seat, err := app.Seats.Seat(sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seat.Submit(agentsession.Submission{SessionID: sess.ID}); err != nil {
		t.Fatal(err)
	}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()
	savePNG(t, "/tmp/cofellow-queue-panel.png", tt.Image())
}

// gatedQueueRunner 复用 mockSteerRunner 的其余方法，只把 ExecuteTurnWithContent
// 换成「记录起跑文本 + 可选闸门」，用于验证 UI → service 的排队操作。
type gatedQueueRunner struct {
	mockSteerRunner
	mu      sync.Mutex
	started []string
	gate    chan struct{}
}

func (r *gatedQueueRunner) ExecuteTurnWithContent(ctx context.Context, content types.ModelMessageContent, history []types.ModelMessage) ([]types.ModelMessage, error) {
	r.mu.Lock()
	r.started = append(r.started, content.PlainText())
	gate := r.gate
	r.mu.Unlock()

	turnID := types.TurnIDFromContext(ctx)
	if turnID == "" {
		turnID = "test-turn"
	}
	types.EmitTurnEventFor(ctx, turnID, types.EventTurnStarted, types.TurnStartedPayload{})
	var err error
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			err = ctx.Err()
		}
	}
	status := types.TurnUsageCompleted
	if err != nil {
		status = types.TurnUsageCancelled
	}
	types.EmitTurnEventFor(ctx, turnID, types.EventTurnFinished, types.TurnFinishedPayload{Status: string(status)})
	if err == nil {
		history = append(history, types.ModelMessage{Role: types.RoleAssistant, Content: types.NewTextContent("ok")})
	}
	return history, err
}

func (r *gatedQueueRunner) startedTexts() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.started...)
}

func waitRunnerText(t *testing.T, runner *gatedQueueRunner, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		for _, got := range runner.startedTexts() {
			if got == want {
				return
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("runner did not start %q; started=%v", want, runner.startedTexts())
}

// 真实 service 链路：排队后原位编辑，当前轮结束后应该起跑编辑后的正文。
func TestQueueEdit_ServiceIntegration(t *testing.T) {
	withTempHome(t)
	runner := &gatedQueueRunner{gate: make(chan struct{})}
	app := NewChatApp(runner, nil, nil, nil)
	app.Draft = false
	sess := &session.Session{ID: "sess_queue_int"}
	app.CurrentSession = sess
	app.Messages = []*ChatMessageItem{{ID: 1, Role: types.RoleAssistant, Text: "ready", Done: true}}

	app.SubmitPrompt("first")
	app.SubmitPrompt("second")

	queued := app.queuedForCurrentLocked()
	if len(queued) != 1 || queued[0].Text != "second" || queued[0].ClientRef == "" {
		t.Fatalf("queued after submit = %+v", queued)
	}
	ref := queued[0].ClientRef
	if app.Service.QueueHeld(ref) {
		t.Fatal("queued item should not be held before edit")
	}
	if !app.EditQueuedPrompt(queued[0].ID) {
		t.Fatal("enter queue edit failed")
	}
	if !app.Service.QueueHeld(ref) {
		t.Fatal("edit should hold the queued item")
	}

	app.Input = "edited"
	app.SubmitPrompt("edited")
	if app.QueueEdit != nil {
		t.Fatalf("edit state should clear after submit: %+v", app.QueueEdit)
	}

	close(runner.gate)
	waitRunnerText(t, runner, "first")
	waitRunnerText(t, runner, "edited")

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(app.queuedForCurrentLocked()) == 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := app.queuedForCurrentLocked(); len(got) != 0 {
		t.Fatalf("queue should drain after edited turn starts, got %+v", got)
	}
	foundBubble := false
	for _, msg := range app.Messages {
		if msg.Role == types.RoleUser && msg.Text == "edited" {
			foundBubble = true
			break
		}
	}
	if !foundBubble {
		t.Fatalf("edited user bubble missing; messages=%v", app.Messages)
	}
}

// 真实 service 链路：立即发送会打断当前轮并优先起跑目标项。
func TestQueueSendNow_ServiceIntegration(t *testing.T) {
	withTempHome(t)
	runner := &gatedQueueRunner{gate: make(chan struct{})}
	app := NewChatApp(runner, nil, nil, nil)
	app.Draft = false
	sess := &session.Session{ID: "sess_queue_sendnow"}
	app.CurrentSession = sess
	app.Messages = []*ChatMessageItem{{ID: 1, Role: types.RoleAssistant, Text: "ready", Done: true}}

	app.SubmitPrompt("first")
	app.SubmitPrompt("second")

	queued := app.queuedForCurrentLocked()
	if len(queued) != 1 {
		t.Fatalf("queued = %+v", queued)
	}
	if !app.SendQueuedNow(queued[0].ID) {
		t.Fatal("send now failed")
	}
	close(runner.gate)
	waitRunnerText(t, runner, "first")
	waitRunnerText(t, runner, "second")

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(app.queuedForCurrentLocked()) == 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := app.queuedForCurrentLocked(); len(got) != 0 {
		t.Fatalf("queue should drain after send now, got %+v", got)
	}
}

// TestQueueEditSnapshot 写出原位编辑态快照：编辑条 + 「正在下方编辑」占位。
func TestQueueEditSnapshot(t *testing.T) {
	app := newQueuePanelTestApp(t)
	sess := app.CurrentSession
	app.Messages = []*ChatMessageItem{
		{ID: 1, Role: types.RoleUser, Text: "先跑一下测试", Done: true},
		{ID: 2, Role: types.RoleAssistant, Text: "测试通过了。", Done: true},
	}
	app.QueuedPrompts[sess.ID] = []QueuedPrompt{
		{
			ID:        1,
			Text:      "把队列面板做成原版样式",
			ClientRef: "ref_edit",
			Attachments: []*Attachment{
				{ID: "img", Name: "image.png", Kind: AttachmentImage, MediaType: "image/png"},
			},
		},
		{ID: 2, Text: "再把手机端也补上", ClientRef: "ref_next"},
	}
	if !app.EditQueuedPrompt(1) {
		t.Fatal("enter queue edit failed")
	}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()
	savePNG(t, "/tmp/cofellow-queue-edit.png", tt.Image())
}

// 拖拽手势：从 a 的手柄拖到 c 行上，落到 c 之后（原版 resolveV4QueueReorderAnchor 语义）。
func TestQueueReorder_DragGesture(t *testing.T) {
	app := newQueuePanelTestApp(t)
	sess := app.CurrentSession
	app.QueuedPrompts[sess.ID] = []QueuedPrompt{
		{ID: 1, Text: "a"},
		{ID: 2, Text: "b"},
		{ID: 3, Text: "c"},
	}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	from, ok := tt.Find("drag-queued:a")
	if !ok {
		t.Fatalf("drag handle a not found; texts=%v", tt.Texts())
	}
	to, ok := tt.Find("queued:c")
	if !ok {
		t.Fatalf("row c not found; texts=%v", tt.Texts())
	}
	fx, fy := from.X+from.W/2, from.Y+from.H/2
	tx, ty := to.X+to.W/2, to.Y+to.H/2

	tt.Move(fx, fy)
	tt.Press(fx, fy)
	for i := 1; i <= 8; i++ {
		k := float32(i) / 8
		tt.Move(fx+(tx-fx)*k, fy+(ty-fy)*k)
		tt.Frame()
	}
	tt.Release(tx, ty)
	tt.Frame()
	tt.Frame()

	if got := queueTexts(app.queuedForCurrentLocked()); got != "b,c,a" {
		t.Fatalf("drag order = %s, want b,c,a", got)
	}
}

// 面板按钮必须接上状态机：立即 → 状态提示；编辑 → 进入编辑态；删除 → 移除行。
func TestQueuePanel_ButtonClicks(t *testing.T) {
	app := newQueuePanelTestApp(t)
	sess := app.CurrentSession
	app.QueuedPrompts[sess.ID] = []QueuedPrompt{
		{ID: 1, Text: "alpha", ClientRef: ""},
		{ID: 2, Text: "beta", ClientRef: ""},
	}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	if err := tt.Click("send-now-queued:alpha"); err != nil {
		t.Fatalf("click send now: %v", err)
	}
	tt.Frame()
	if app.StatusMessage != "已请求立即发送" {
		t.Fatalf("status after send now = %q", app.StatusMessage)
	}

	if err := tt.Click("edit-queued:alpha"); err != nil {
		t.Fatalf("click edit: %v", err)
	}
	tt.Frame()
	if app.QueueEdit == nil || app.QueueEdit.ItemID != 1 {
		t.Fatalf("edit state = %+v", app.QueueEdit)
	}
	if err := tt.Click("cancel-queued-edit"); err != nil {
		t.Fatalf("click cancel edit: %v", err)
	}
	tt.Frame()
	if app.QueueEdit != nil {
		t.Fatalf("edit state should clear, got %+v", app.QueueEdit)
	}

	if err := tt.Click("remove-queued:beta"); err != nil {
		t.Fatalf("click remove: %v", err)
	}
	tt.Frame()
	queued := app.queuedForCurrentLocked()
	if len(queued) != 1 || queued[0].Text != "alpha" {
		t.Fatalf("queue after remove = %+v", queued)
	}
}

// Stop 后面板显示暂停横幅；点「继续」恢复自动续发。
//
// 线程模型必须与生产一致：生产 dispatcher 是 win.Update(fn)，收尾闭包永远
// 落在 UI 线程；这里用 testUIDispatcher 把「后台轮次写状态」与「渲染读状态」
// 串到同一协程，否则 nil dispatcher 会让收尾闭包直接跑在 service 协程上，
// 与 headless 渲染线程并发读写 app.LastBreakdown / LastPromptTokens。
func TestQueuePanel_StopPausesAndResumeBanner(t *testing.T) {
	withTempHome(t)
	runner := &gatedQueueRunner{gate: make(chan struct{})}
	disp := &testUIDispatcher{}
	app := NewChatApp(runner, nil, nil, disp.Post)
	app.Draft = false
	sess := &session.Session{ID: "sess_queue_pause"}
	app.CurrentSession = sess

	app.SubmitPrompt("first")
	app.SubmitPrompt("second")
	app.StopCurrentTurn()
	if !app.QueuePaused() {
		t.Fatal("queue should pause after stop with queued items")
	}
	close(runner.gate)
	waitRunnerText(t, runner, "first")
	// 不能睡固定时长再 Drain：CI 上收尾闭包可能晚于 100ms 才投递，
	// 那样 Drain 什么也没跑到，队列已经自动续发，「保持暂停」的断言
	// 就会偶发失败。改为泵送直到本轮真正收尾（与生产同序）。
	waitForTurnIdlePumping(t, app, disp.Drain)
	if got := app.queuedForCurrentLocked(); len(got) != 1 {
		t.Fatalf("queue should stay paused, got %+v", got)
	}

	tt := ui.NewTesterWith(disp.View(app.View), 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()
	if !tt.HasText("由于你中断了当前响应，队列已暂停") {
		t.Fatalf("paused banner missing; texts=%v", tt.Texts())
	}
	savePNG(t, "/tmp/cofellow-queue-paused.png", tt.Image())
	if err := tt.Click("resume-queued-queue"); err != nil {
		t.Fatalf("click resume: %v", err)
	}
	waitRunnerText(t, runner, "second")
	if app.QueuePaused() {
		t.Fatal("queue should be resumed")
	}
	// 第二轮也要收尾：否则 t.TempDir 的 RemoveAll 会与后台 SaveSession
	// 并发（偶发 "directory not empty"）。闸门已在前面关闭，这里只需泵送。
	waitForTurnIdlePumping(t, app, disp.Drain)
}
