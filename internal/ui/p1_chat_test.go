package ui

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/model"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/tools"
)

func TestRefreshComposerMenus(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.Input = "/"
	app.composerCaret = 1
	app.refreshComposerMenus()
	if !app.SlashMenuOpen {
		t.Fatal("slash menu should open for leading /")
	}

	app.Input = "@mai"
	app.composerCaret = 4
	app.refreshComposerMenus()
	if !app.MentionMenuOpen {
		t.Fatal("mention menu should open for @token")
	}

	// 光标还停在触发符前面时不能当成活动 token；等光标跟上后再打开。
	app.Input = "@"
	app.composerCaret = 0
	app.refreshComposerMenus()
	if app.MentionMenuOpen {
		t.Fatal("mention menu should stay closed while caret is before @")
	}
	app.composerCaret = 1
	app.refreshComposerMenus()
	if !app.MentionMenuOpen {
		t.Fatal("mention menu should open once caret follows @")
	}

	// 选中候选后的下一帧：文本已经以 @ 开头，但光标可能被回读成 0。
	// 这里不能 panic；候选已经写入并 dismiss，菜单也不该重新弹出来。
	app.Input = "@aaa.go "
	app.composerCaret = 0
	app.refreshComposerMenus()
	if app.SlashMenuOpen || app.MentionMenuOpen {
		t.Fatal("menus should stay dismissed after a mention is inserted")
	}

	app.Input = "hello"
	app.refreshComposerMenus()
	if app.SlashMenuOpen || app.MentionMenuOpen {
		t.Fatal("menus should close when no token is active")
	}
}

func TestMentionPathsAndWorkspaceResolution(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := mentionPaths("check @main.go, and @missing.txt please")
	if len(got) != 2 || got[0] != "main.go" || got[1] != "missing.txt" {
		t.Fatalf("unexpected mentions: %v", got)
	}

	attachments := attachmentsFromMentions(root, "check @main.go")
	if len(attachments) != 1 || attachments[0].Kind != AttachmentText || attachments[0].Text != "package main" {
		t.Fatalf("unexpected attachments: %+v", attachments)
	}

	if _, ok := resolveWorkspaceFile(root, "../escape.txt"); ok {
		t.Fatal("workspace escape must be rejected")
	}
}

// TestMentionPathsUseTriggerBoundaries 锁住发送侧 @ 解析与输入框菜单同源：
// 中文标点/汉字后能读到路径，汉字紧邻的域名形态和邮箱不误判。
func TestMentionPathsUseTriggerBoundaries(t *testing.T) {
	tests := []struct {
		prompt string
		want   []string
	}{
		{prompt: "看看，@main.go", want: []string{"main.go"}},
		{prompt: "看看@main", want: []string{"main"}},
		{prompt: "看看@main.go", want: nil},
		{prompt: "邮箱 a@b.com", want: nil},
		{prompt: "path @pkg/util.go", want: []string{"pkg/util.go"}},
		{prompt: "@a@b", want: nil},
	}
	for _, tc := range tests {
		got := mentionPaths(tc.prompt)
		if len(got) != len(tc.want) {
			t.Fatalf("mentionPaths(%q) = %v, want %v", tc.prompt, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("mentionPaths(%q) = %v, want %v", tc.prompt, got, tc.want)
			}
		}
	}
}

func TestContentWithAttachmentsRoundTrip(t *testing.T) {
	atts := []*Attachment{
		{ID: "1", Name: "a.txt", Kind: AttachmentText, MediaType: "text/plain", Text: "body"},
		{ID: "2", Name: "b.png", Kind: AttachmentImage, MediaType: "image/png", DataURL: "data:image/png;base64,AAAA"},
	}
	content := contentWithAttachments("hello", atts)
	if content.IsText || len(content.Blocks) != 3 {
		t.Fatalf("unexpected content: %+v", content)
	}
	if content.PlainText() != "hello" {
		t.Fatalf("plain text = %q", content.PlainText())
	}
	restored := attachmentsFromContent(content)
	if len(restored) != 2 || restored[0].Kind != AttachmentText || restored[1].Kind != AttachmentImage {
		t.Fatalf("unexpected restored attachments: %+v", restored)
	}
}

func TestClassifyTurnError(t *testing.T) {
	rate := classifyTurnError(fmt.Errorf("model chat failed: %w", &model.APIError{StatusCode: 429, Body: "slow down"}))
	if rate.Title != "请求过于频繁" || !rate.Retryable {
		t.Fatalf("unexpected rate limit classification: %+v", rate)
	}
	auth := classifyTurnError(&model.APIError{StatusCode: 401, Body: "bad key"})
	if auth.Title != "密钥无效或无权限" || auth.Retryable {
		t.Fatalf("unexpected auth classification: %+v", auth)
	}
	netErr := classifyTurnError(&model.NetworkError{Provider: "model", Op: "request", Err: errors.New("connection refused")})
	if netErr.Title != "网络连接失败" || !netErr.Retryable {
		t.Fatalf("unexpected network classification: %+v", netErr)
	}
	// 400 参数错误必须带上 HTTP 状态与原始响应体，且默认不可重试。
	badReq := classifyTurnError(&model.APIError{
		StatusCode: 400,
		Body:       `{"error":{"message":"Invalid value for temperature"}}`,
	})
	if badReq.HTTPStatus != 400 || badReq.Retryable {
		t.Fatalf("unexpected 400 classification: %+v", badReq)
	}
	if !strings.Contains(badReq.Title, "HTTP 400") || !strings.Contains(badReq.Detail, "Invalid value for temperature") {
		t.Fatalf("400 detail lost: %+v", badReq)
	}
	// 200 SSE error 是 provider 主动停止：业务错误不展示重试按钮，
	// 避免用户一点又把同一段失败上下文发回去。
	streamErr := classifyTurnError(&model.ProviderStreamError{
		Provider:  "model",
		ErrorType: "invalid_request_error",
		ErrorCode: "model_not_found",
		Message:   "unsupported model gpt-x",
	})
	if streamErr.Title != "模型流被上游停止" || streamErr.Retryable ||
		!strings.Contains(streamErr.Detail, "unsupported model gpt-x") {
		t.Fatalf("unexpected stream error classification: %+v", streamErr)
	}
	// 上游用 finish_reason=error 提前终止：要有独立标题与原因，不能只留半截内容。
	abort := classifyTurnError(&types.StreamAbortError{ProviderID: "magpie", FinishReason: "error"})
	if abort.Title != "模型流被上游中断" || !abort.Retryable || !strings.Contains(abort.Detail, "finish_reason=error") {
		t.Fatalf("unexpected stream abort classification: %+v", abort)
	}
}

func TestSubmitPromptQueuesWhileStreaming(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	// 运行态由归属会话决定（IsStreaming 是派生值），因此先放一个纯内存会话再声明归属。
	sess := &session.Session{ID: "sess_queue_test", Title: "queue test"}
	app.mu.Lock()
	app.CurrentSession = sess
	app.setRunningTurnLocked(sess.ID, func(error) {})
	app.mu.Unlock()
	app.Input = "queued question"

	app.SubmitPrompt("queued question")

	if app.Input != "" {
		t.Fatalf("input should be cleared, got %q", app.Input)
	}
	app.mu.Lock()
	queued := app.queuedForCurrentLocked()
	app.mu.Unlock()
	if len(queued) != 1 || queued[0].Text != "queued question" {
		t.Fatalf("unexpected queue: %+v", queued)
	}

	app.mu.Lock()
	app.clearRunningTurnLocked(sess.ID)
	app.mu.Unlock()
	item, ok := app.takeQueuedForCurrent()
	if !ok || item.Text != "queued question" {
		t.Fatalf("expected queued item, got %+v ok=%v", item, ok)
	}
}

func TestResolveSlashPrompt(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.SkillCatalog = func() []SkillItem {
		return []SkillItem{{Name: "review", Description: "review code", Path: "/skills/review/SKILL.md", Content: "do review"}}
	}

	handled, expanded := app.resolveSlashPrompt("/review check auth")
	if !handled || !strings.Contains(expanded, "do review") || !strings.Contains(expanded, "check auth") {
		t.Fatalf("unexpected skill expansion: handled=%v expanded=%q", handled, expanded)
	}

	handled, expanded = app.resolveSlashPrompt("/new")
	if !handled || expanded != "" || !app.Draft {
		t.Fatalf("builtin /new not handled: handled=%v expanded=%q draft=%v", handled, expanded, app.Draft)
	}

	handled, _ = app.resolveSlashPrompt("/unknown-thing")
	if handled {
		t.Fatal("unknown slash command should fall through to normal prompt")
	}
}

func TestHydrateUserAttachments(t *testing.T) {
	withTempHome(t)
	store, err := session.NewSessionStore(filepath.Join(t.TempDir(), "sessions"))
	if err != nil {
		t.Fatal(err)
	}
	sess, err := store.CreateSession("/tmp/ws", "attachments")
	if err != nil {
		t.Fatal(err)
	}
	sess.Messages = []types.ModelMessage{{
		Role: types.RoleUser,
		Content: types.ModelMessageContent{IsText: false, Blocks: []types.ContentBlock{
			{Type: types.BlockText, Text: "hello"},
			{Type: types.BlockImage, Name: "a.png", MediaType: "image/png", DataURL: "data:image/png;base64,AAAA"},
			{Type: types.BlockFile, Name: "b.txt", MediaType: "text/plain", Text: "body"},
		}},
	}}
	if err := store.SaveSession(sess); err != nil {
		t.Fatal(err)
	}

	app := NewChatApp(nil, store, nil, nil)
	app.SelectSession(sess.ID)
	if len(app.Messages) != 1 {
		t.Fatalf("expected 1 hydrated row, got %d", len(app.Messages))
	}
	item := app.Messages[0]
	if item.Text != "hello" || len(item.Attachments) != 2 {
		t.Fatalf("unexpected hydrated item: %+v", item)
	}
}

func TestComposerRendersAttachmentsAndQueue(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = false
	sess := &session.Session{ID: "sess_queue_render"}
	app.CurrentSession = sess
	app.Messages = []*ChatMessageItem{{ID: 1, Role: types.RoleUser, Text: "hello", Done: true}}
	app.PendingAttachments = []*Attachment{
		{ID: "a", Name: "notes.txt", Kind: AttachmentText, Size: 5, Text: "hello"},
	}
	app.QueuedPrompts[sess.ID] = []QueuedPrompt{{ID: 1, Text: "next question"}}

	tt := ui.NewTester(app.View, 1180, 800)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("notes.txt") {
		t.Fatalf("attachment chip not rendered; texts=%v", tt.Texts())
	}
	if !tt.HasText("next question") {
		t.Fatalf("queue row not rendered; texts=%v", tt.Texts())
	}
	if !tt.HasText("立即") {
		t.Fatalf("queue send-now action not rendered; texts=%v", tt.Texts())
	}
}

func TestErrorCardRendersRetry(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Messages = []*ChatMessageItem{{
		ID:             1,
		Role:           types.RoleAssistant,
		Done:           true,
		SourceIndex:    -1,
		Failed:         true,
		ErrorTitle:     "请求过于频繁",
		ErrorDetail:    "slow down",
		ErrorRetryable: true,
	}}
	tt := ui.NewTester(app.View, 1180, 800)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("请求过于频繁") || !tt.HasText("重试") {
		t.Fatalf("error card missing; texts=%v", tt.Texts())
	}
}

// TestP1ComposerSnapshot 写出带附件/队列的 Composer 快照，便于人工复核布局。
func TestP1ComposerSnapshot(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true

	img := image.NewRGBA(image.Rect(0, 0, 48, 48))
	for y := 0; y < 48; y++ {
		for x := 0; x < 48; x++ {
			img.Set(x, y, color.RGBA{R: 90, G: 140, B: 230, A: 255})
		}
	}
	imgPath := filepath.Join(t.TempDir(), "preview.png")
	f, err := os.Create(imgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	imageAttachment, err := loadAttachment(imgPath)
	if err != nil {
		t.Fatal(err)
	}
	app.PendingAttachments = []*Attachment{
		imageAttachment,
		{ID: "txt", Name: "notes.txt", Kind: AttachmentText, Size: 12, Text: "hello"},
	}
	app.QueuedPrompts[draftKeyNewTask] = []QueuedPrompt{{ID: 1, Text: "后续问题"}}

	tt := ui.NewTester(app.View, 1180, 800)
	tt.Frame()
	tt.Frame()
	savePNG(t, "/tmp/cofellow-p1-composer.png", tt.Image())
}

// TestP1ErrorCardSnapshot 写出失败卡片快照。
func TestP1ErrorCardSnapshot(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = false
	app.Messages = []*ChatMessageItem{{
		ID:          1,
		Role:        types.RoleUser,
		Text:        "请用这个模型生成一个页面",
		Done:        true,
		SourceIndex: 0,
	}, {
		ID:              2,
		Role:            types.RoleAssistant,
		Done:            true,
		SourceIndex:     -1,
		Failed:          true,
		ErrorTitle:      "模型请求失败 · HTTP 400",
		ErrorSummary:    "Invalid value for 'reasoning_effort': supported values are 'low', 'medium', 'high'",
		ErrorHTTPStatus: 400,
		ErrorDetail:     `{"error":{"message":"Invalid value for 'reasoning_effort': supported values are 'low', 'medium', 'high'","type":"invalid_request_error","param":"reasoning_effort","code":"invalid_parameter"}}`,
		ErrorRetryable:  false,
		ErrorOpen:       true,
	}}
	tt := ui.NewTester(app.View, 1180, 800)
	tt.Frame()
	tt.Frame()
	savePNG(t, "/tmp/cofellow-p1-error-400.png", tt.Image())
}

// TestP1TurnFileSummarySnapshot 写出记忆召回行与每轮文件摘要图三布局，便于人工核对层级。
func TestP1TurnFileSummarySnapshot(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = false
	app.Messages = []*ChatMessageItem{
		{Role: types.RoleUser, Text: "帮我修一下聊天错误和文件汇总", Done: true, CreatedAt: time.Now().Add(-time.Minute)},
		{
			ID: 2, Role: types.RoleAssistant, Done: true,
			TurnDurationMs: 24 * time.Second,
			Parts: []MessagePart{
				{
					Kind: PartMemoryRecall,
					MemoryRecall: &MemoryRecallItem{
						Items: []types.RecalledMemoryItem{
							{Filename: "prefer-pure-go.md", Title: "纯 Go 无 CGO 约束", Type: "feedback"},
							{Filename: "zcode-ui.md", Title: "Lobe Token 规范", Type: "project"},
						},
					},
				},
				{Kind: PartText, Text: "已经补上错误详情和本轮文件摘要。\n\n- 400 会显示原始响应体\n- 每轮结束后显示改动文件"},
			},
			FileChangesOpen: false,
			FileChanges: []*TurnFileChange{
				{Path: "apps/zcode-go/internal/model/openai.go", FileName: "openai.go", Operation: "edited", Added: 18, Removed: 2},
				{Path: "apps/zcode-go/internal/ui/conversation.go", FileName: "conversation.go", Operation: "edited", Added: 24, Removed: 1},
				{Path: "apps/zcode-go/internal/ui/turn_file_summary.go", FileName: "turn_file_summary.go", Operation: "created", Added: 132, Removed: 0},
				{Path: "apps/zcode-go/internal/ui/side_pane.go", FileName: "side_pane.go", Operation: "edited", Added: 42, Removed: 4},
				{Path: "apps/zcode-go/internal/ui/side_pane_view.go", FileName: "side_pane_view.go", Operation: "edited", Added: 15, Removed: 6},
			},
		},
	}
	tt := ui.NewTesterWith(app.View, 1280, 900, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()
	savePNG(t, "/tmp/cofellow-p1-file-summary.png", tt.Image())
}

// TestSlashMenuSelectionInsertsCommand 验证点击技能候选会把命令写回输入框。
// app command（/new、/model 等）是选中即执行，不走插入路径，另有用例覆盖。
func TestSlashMenuSelectionInsertsCommand(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true
	app.SkillCatalog = func() []SkillItem {
		return []SkillItem{{Name: "review", Description: "代码审查", Path: "/tmp/review/SKILL.md", Content: "# review"}}
	}

	tt := ui.NewTester(app.View, 1180, 800)
	tt.Frame()
	tt.Type("/rev")
	tt.Frame()
	if !app.SlashMenuOpen {
		t.Fatal("slash menu did not open")
	}
	if err := tt.Click("slash:review"); err != nil {
		t.Fatalf("click slash:review: %v", err)
	}
	tt.Frame()
	if !strings.HasPrefix(app.Input, "/review") {
		t.Fatalf("input not replaced: %q", app.Input)
	}
	tt.Type("abc")
	tt.Frame()
	if !strings.Contains(app.Input, "abc") {
		t.Fatalf("focus lost after menu click, input=%q", app.Input)
	}
}

// TestSlashMenuArrowSelectionExecutesAppCommand 验证方向键移动 + Enter 选中
// app command 时直接执行本地动作，不把 /model 插进输入框。
//
// 输入完整的 /model 而不是只敲 "/" + 一次下键：命令目录有 14 条，
// 第一项已不是 model，靠「按几次下键」定位会把测试绑死在目录顺序上。
func TestSlashMenuArrowSelectionExecutesAppCommand(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true

	tt := ui.NewTester(app.View, 1180, 800)
	tt.Frame()
	tt.Type("/model")
	tt.Frame()
	if !app.SlashMenuOpen {
		t.Fatal("slash menu did not open")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if app.Input != "" {
		t.Fatalf("app command should be removed from input, got %q", app.Input)
	}
	if !app.ModelMenuOpen {
		t.Fatal("selecting /model should execute the model menu action")
	}
}

// TestSlashMenuArrowSelectionInsertsSkill 验证方向键选中技能后仍走插入路径。
func TestSlashMenuArrowSelectionInsertsSkill(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true
	app.SkillCatalog = func() []SkillItem {
		return []SkillItem{{Name: "review", Description: "代码审查", Path: "/tmp/review/SKILL.md", Content: "# review"}}
	}

	tt := ui.NewTester(app.View, 1180, 800)
	tt.Frame()
	tt.Type("/rev")
	tt.Frame()
	if !app.SlashMenuOpen {
		t.Fatal("slash menu did not open")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !strings.HasPrefix(app.Input, "/review") {
		t.Fatalf("arrow selection did not insert /review: %q", app.Input)
	}
}

// TestMentionMenuSelectionInsertsPath 验证 @ 候选会把相对路径写回输入框。
func TestMentionMenuSelectionInsertsPath(t *testing.T) {
	withTempHome(t)
	ws := config.EnsureDefaultWorkspaceDir()
	if err := os.WriteFile(filepath.Join(ws, "composer.go"), []byte("package ui\n"), 0644); err != nil {
		t.Fatalf("write fixture file: %v", err)
	}
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true

	tt := ui.NewTester(app.View, 1180, 800)
	tt.Frame()
	tt.Type("@composer.go")
	tt.Frame()
	if !app.MentionMenuOpen {
		t.Fatal("mention menu did not open")
	}
	if err := tt.Click("mention:composer.go"); err != nil {
		t.Fatalf("click mention:composer.go: %v", err)
	}
	tt.Frame()
	if !strings.Contains(app.Input, "@composer.go") {
		t.Fatalf("input not replaced: %q", app.Input)
	}
	// 插入候选后光标必须落在新文本末尾：若停在 0，下一帧用 0 解析以 @ 开头的
	// 输入就会越界（见 composerToken 的 caret 保护）。
	if want := len([]rune(app.Input)); app.composerCaret != want {
		t.Fatalf("caret after insert = %d, want %d (input %q)", app.composerCaret, want, app.Input)
	}
	// 再走一帧，确认 insert 之后的刷新不会 panic、也不会重新打开菜单。
	tt.Frame()
	if app.MentionMenuOpen {
		t.Fatal("mention menu reopened after insertion")
	}
}

// TestSelectAllKeepsComposerCaret 验证 Ctrl+A 全选后 composerCaret 不被记成 0。
//
// 曾经的写法取 TextSelection() 的 start 当光标：Ctrl+A 时 anchor=0、caret=len，
// 排序后 start 就是 0，于是下一帧用 0 去解析以 @ 开头的输入，runes[1:0] 越界闪退。
func TestSelectAllKeepsComposerCaret(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true

	tt := ui.NewTester(app.View, 1180, 800)
	tt.Frame()
	tt.Type("@task-20261125-105556/pelican_bike.svg")
	tt.Frame()
	n := len([]rune(app.Input))
	if app.composerCaret != n {
		t.Fatalf("caret before select-all = %d, want %d", app.composerCaret, n)
	}

	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Frame()
	if app.composerCaret == 0 {
		t.Fatal("composerCaret became 0 after Ctrl+A: selection start used as caret")
	}
	for i := 0; i < 3; i++ {
		tt.Frame()
	}
	if !strings.HasPrefix(app.Input, "@") {
		t.Fatalf("input changed unexpectedly: %q", app.Input)
	}
}

// TestQueuedPromptAutoSendsAfterTurn 验证流式中排队的消息会在本轮结束后自动发送。
func TestQueuedPromptAutoSendsAfterTurn(t *testing.T) {
	withTempHome(t)
	client := &blockingQueueModel{
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	tl := loop.NewTurnLoop(tools.NewRegistry(), client, loop.TurnLoopOptions{})
	app := NewChatApp(tl, nil, nil, nil)
	app.Draft = true

	app.SubmitPrompt("first")
	select {
	case <-client.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("first turn did not start")
	}

	app.SubmitPrompt("second")
	app.mu.Lock()
	queued := app.queuedForCurrentLocked()
	app.mu.Unlock()
	if len(queued) != 1 {
		t.Fatalf("expected 1 queued prompt, got %d", len(queued))
	}

	close(client.release)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if atomic.LoadInt32(&client.calls) >= 2 && !app.IsStreamingSnapshot() {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := atomic.LoadInt32(&client.calls); got != 2 {
		t.Fatalf("expected 2 model calls (first + queued), got %d", got)
	}
	app.mu.Lock()
	remaining := len(app.queuedForCurrentLocked())
	app.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("queue should be drained, got %d", remaining)
	}
}

type blockingQueueModel struct {
	calls   int32
	entered chan struct{}
	release chan struct{}
}

func (m *blockingQueueModel) Chat(ctx context.Context, messages []types.ModelMessage, toolDefs []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	n := atomic.AddInt32(&m.calls, 1)
	if n == 1 {
		close(m.entered)
		<-m.release
	}
	return &loop.ModelStepResponse{Text: "ok"}, nil
}

// TestModelListOnlyShowsEnabledProviders 模型列表只展示启用供应商的启用模型。
func TestModelListOnlyShowsEnabledProviders(t *testing.T) {
	withTempHome(t)
	cfg := config.DefaultConfig()
	for i := range cfg.Providers {
		switch cfg.Providers[i].ID {
		case "kimi":
			cfg.Providers[i].Disabled = true
		case "deepseek":
			for j := range cfg.Providers[i].Models {
				if cfg.Providers[i].Models[j].ID == "deepseek-reasoner" {
					cfg.Providers[i].Models[j].Disabled = true
				}
			}
		}
	}
	cfg.Selection = config.Selection{ProviderID: "deepseek", ModelID: "deepseek-chat"}
	// 新规则下没有 Key 的供应商模型按可用性自动关闭；这里显式给 deepseek 配 Key，
	// 让它成为可用供应商，才能验证「启用模型出现 / 禁用供应商模型隐藏」。
	for i := range cfg.Providers {
		if cfg.Providers[i].ID == "deepseek" {
			cfg.Providers[i].APIKey = "sk-test"
		}
	}
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	app.ModelMenuOpen = true
	tt.Frame()

	if _, ok := tt.Find("选择模型 deepseek-chat"); !ok {
		t.Fatalf("enabled model missing; texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("选择模型 moonshot-v1-128k"); ok {
		t.Fatalf("disabled provider model should be hidden")
	}
	if _, ok := tt.Find("选择模型 deepseek-reasoner"); ok {
		t.Fatalf("disabled model should be hidden")
	}
}

// TestEffortSelectorAppliesLevel 点击推理强度滑杆会立即切换档位。
//
// 控件已从「每个档位一个分段细条」改为单条宽滑杆
// （见 docs/ui-reference/13-composer-model-switch.md §4.5 与 internal/ui/effort_slider.go），
// 因此不再有「思考强度 低」这类逐档标签；点击位置决定档位。
func TestEffortSelectorAppliesLevel(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.ApplyModelSelection("zai", "glm-4.6", "high")
	if len(app.CurrentReasoningLevels) == 0 {
		t.Fatal("expected model reasoning levels")
	}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	app.ModelMenuOpen = true
	tt.Frame()
	// 滑杆是单一控件，用它的标签定位；标题行渲染「推理强度」。
	if !tt.HasText("推理强度") || !tt.HasText("思考强度滑杆") {
		t.Fatalf("effort slider not rendered; texts=%v", tt.Texts())
	}

	// Click 落在控件中心：3 档模型上即中间档，与原来的「高」不同即可证明点击生效。
	if err := tt.Click("思考强度滑杆"); err != nil {
		t.Fatalf("click effort slider: %v", err)
	}
	tt.Frame()
	if app.ThoughtLevel == "高" {
		t.Fatalf("center click did not change level (still %q)", app.ThoughtLevel)
	}
}

// TestContextPopoverShowsBreakdown 上下文弹层展示分类占用与缓存命中率。
func TestContextPopoverShowsBreakdown(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.CurrentContextWindow = 1000
	app.LastPromptTokens = 100
	app.LastCachedTokens = 99
	app.LastBreakdown = loop.ContextBreakdown{
		Messages: 80, SystemTools: 10, MCPTools: 5, MetaUserContext: 3, Skills: 1, SystemPrompt: 1, Total: 100,
	}

	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	app.ContextMenuOpen = true
	tt.Frame()
	tt.Frame()
	for _, want := range []string{"上下文容量", "消息", "系统工具", "MCP 工具", "上下文注入", "技能", "系统提示词", "平均缓存命中率", "80.0%", "99.0%"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q in context popover; texts=%v", want, tt.Texts())
		}
	}
}

// TestP1ModelMenuSnapshot 模型列表与推理强度面板快照。
func TestP1ModelMenuSnapshot(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.ApplyModelSelection("zai", "glm-4.6", "high")

	app.ModelMenuOpen = true
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	time.Sleep(50 * time.Millisecond)
	tt.Frame()
	if r, ok := tt.Find("选择模型 glm-4.6"); ok {
		t.Logf("model row rect = %+v", r)
	} else {
		t.Logf("model row label not found; texts=%v", tt.Texts())
	}
	savePNG(t, "/tmp/cofellow-p1-model-menu.png", tt.Image())
}

func TestP1EffortSnapshot(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.ApplyModelSelection("zai", "glm-4.6", "high")

	app.ModelMenuOpen = true
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	time.Sleep(50 * time.Millisecond)
	tt.Frame()
	savePNG(t, "/tmp/cofellow-p1-effort.png", tt.Image())
}

func TestP1ContextSnapshot(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.CurrentContextWindow = 1050000
	app.LastPromptTokens = 459000
	app.LastCachedTokens = 456000
	app.LastBreakdown = loop.ContextBreakdown{
		Messages: 439000, SystemTools: 12400, MCPTools: 3700, Other: 1400, Skills: 1400, SystemPrompt: 1100, Total: 459000,
	}

	app.ContextMenuOpen = true
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	time.Sleep(50 * time.Millisecond)
	tt.Frame()
	savePNG(t, "/tmp/cofellow-p1-context.png", tt.Image())
}

// TestP1SlashMenuSnapshot 写出 / 菜单快照，确认面板能正常展开。
func TestP1SlashMenuSnapshot(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true
	app.SkillCatalog = func() []SkillItem {
		return []SkillItem{{Name: "review", Description: "审查当前改动"}}
	}

	tt := ui.NewTester(app.View, 1180, 800)
	tt.Frame()
	tt.Type("/")
	tt.Frame()
	tt.Frame()
	if !app.SlashMenuOpen {
		t.Fatalf("slash menu did not open; input=%q caret=%d", app.Input, app.composerCaret)
	}
	savePNG(t, "/tmp/cofellow-p1-slash.png", tt.Image())
}

// TestSlashMenuDoesNotSqueezeComposer 验证 / 面板是浮在输入卡上方的独立弹层：
// 打开后输入框的盒子（位置与高度）完全不变，面板整体位于输入框上方。
// 旧实现把面板内联在输入卡里，展开时卡片被撑高、输入框被挤到面板下方。
func TestSlashMenuDoesNotSqueezeComposer(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true

	tt := ui.NewTester(app.View, 1180, 800)
	tt.Frame()
	before, ok := tt.Find("消息输入")
	if !ok {
		t.Fatal("composer input not found before opening the menu")
	}

	tt.Type("/")
	tt.Frame()
	tt.Frame()
	if !app.SlashMenuOpen {
		t.Fatalf("slash menu did not open; input=%q caret=%d", app.Input, app.composerCaret)
	}

	after, ok := tt.Find("消息输入")
	if !ok {
		t.Fatal("composer input not found after opening the menu")
	}
	if after != before {
		t.Fatalf("opening the menu moved or resized the composer input: before=%+v after=%+v", before, after)
	}

	panel, ok := tt.Find("命令")
	if !ok {
		t.Fatal("slash panel command section header not found")
	}
	if panel.Y+panel.H > after.Y {
		t.Fatalf("slash panel overlaps the composer input: panel=%+v input=%+v", panel, after)
	}

	// 点面板外部应关闭且下一帧不重开：关闭后必须记下「这次输入已忽略」，
	// 否则 refreshComposerMenus 看到输入仍以 / 开头会立刻把面板弹回来。
	tt.ClickAt(700, 90)
	tt.Frame()
	tt.Frame()
	if app.SlashMenuOpen {
		t.Fatal("clicking outside did not dismiss the slash menu")
	}
}
