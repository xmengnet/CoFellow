package buddy

// 伙伴领域的端到端测试：用真实 SQLite 伙伴表 + 真实会话存储 + 桩 runner。
// 不启动真实模型：所有「执行」都由 stubRunner 立即收尾，测试关注的是
// 归属、装配、隔离与生命周期语义。

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	agentservice "liyp.cc/cofellow/internal/agent/service"
	agentsession "liyp.cc/cofellow/internal/agent/session"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	memstore "liyp.cc/cofellow/internal/memory/store"
	"liyp.cc/cofellow/internal/project"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/tools"
)

// ---- 测试桩 ----

type stubRunner struct {
	mu      sync.Mutex
	started int
	added   []types.ModelMessage
	gate    chan struct{}
}

func (r *stubRunner) ExecuteTurnWithContent(ctx context.Context, content types.ModelMessageContent, history []types.ModelMessage) ([]types.ModelMessage, error) {
	r.mu.Lock()
	r.started++
	r.added = nil
	gate := r.gate
	turnID := types.TurnIDFromContext(ctx)
	if turnID == "" {
		turnID = fmt.Sprintf("turn_%d", r.started)
	}
	r.mu.Unlock()

	types.EmitTurnEventFor(ctx, turnID, types.EventTurnStarted, types.TurnStartedPayload{})
	var turnErr error
	defer func() {
		status := types.TurnUsageCompleted
		if turnErr != nil {
			status = types.TurnUsageError
			if errors.Is(turnErr, context.Canceled) {
				status = types.TurnUsageCancelled
			}
		}
		types.EmitTurnEventFor(ctx, turnID, types.EventTurnFinished, types.TurnFinishedPayload{Status: string(status)})
	}()

	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			turnErr = ctx.Err()
			return history, turnErr
		}
	}
	history = append(history, types.ModelMessage{Role: types.RoleAssistant, Content: types.NewTextContent("ok")})
	r.mu.Lock()
	r.added = append(r.added, history[len(history)-1])
	r.mu.Unlock()
	return history, nil
}

func (r *stubRunner) TurnAddedMessages() []types.ModelMessage {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]types.ModelMessage(nil), r.added...)
}

func (r *stubRunner) TurnCompactBoundary() *types.CompactBoundary { return nil }
func (r *stubRunner) LastTurnDetail(status types.TurnUsageStatus) types.TurnUsageRecord {
	return types.TurnUsageRecord{Status: status}
}
func (r *stubRunner) LastTurnUsage() types.TokenUsage                      { return types.TokenUsage{} }
func (r *stubRunner) LastPromptTokens() int                                { return 0 }
func (r *stubRunner) LastContextBreakdown() types.ContextBreakdown         { return types.ContextBreakdown{} }
func (r *stubRunner) Steer(types.ModelMessageContent) error                { return nil }
func (r *stubRunner) SetModel(loop.ModelClient)                            {}
func (r *stubRunner) SetModelInfo(string, string)                          {}
func (r *stubRunner) UpdateOptions(func(*loop.TurnLoopOptions))            {}
func (r *stubRunner) SetMemory(loop.MemoryRetriever, loop.MemoryExtractor) {}
func (r *stubRunner) HasMemory() bool                                      { return false }
func (r *stubRunner) ModelIdentity() (string, string)                      { return "", "" }
func (r *stubRunner) ResetMachine()                                        {}

var _ agentsession.TurnRunner = (*stubRunner)(nil)

type testEnv struct {
	svc    *Service
	sess   *session.SessionStore
	store  *Store
	runner *stubRunner
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })

	sess, err := session.NewSessionStore(filepath.Join(config.AppHome(), "sessions"))
	if err != nil {
		t.Fatalf("session store: %v", err)
	}
	store, err := OpenStore(filepath.Join(config.AppHome(), "db.sqlite"))
	if err != nil {
		t.Fatalf("buddy store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	runner := &stubRunner{}
	agentSvc := agentservice.New(agentservice.Deps{
		Store: sess,
		Runners: func(string, string) agentsession.TurnRunner {
			return runner
		},
	})
	svc, err := NewService(Config{
		Store:    store,
		Sessions: sess,
		Agent:    agentSvc,
		Projects: project.NewStore(),
	})
	if err != nil {
		t.Fatalf("buddy service: %v", err)
	}
	return &testEnv{svc: svc, sess: sess, store: store, runner: runner}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

// ---- 创建与 canonical ----

func TestCreateBuddyProvisionsHomeAndCanonical(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	profile, err := env.svc.Create(ctx, CreateInput{DisplayName: "小满", Description: "测试伙伴"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	home := OpenHome(profile.ID)
	for _, rel := range []string{SoulFileName, "workspace/AGENTS.md", "workspace/.agents/skills/hand-off/SKILL.md", "memories/USER.md", OverlayFileName} {
		if _, err := os.Stat(filepath.Join(home.Root, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("missing %s: %v", rel, err)
		}
	}
	soul, err := os.ReadFile(filepath.Join(home.Root, SoulFileName))
	if err != nil || !strings.Contains(string(soul), "小满") {
		t.Fatalf("SOUL should carry the name: %q / %v", string(soul), err)
	}

	sess, err := env.sess.LoadSession(profile.CanonicalSessionID)
	if err != nil || sess == nil {
		t.Fatalf("canonical session: %v", err)
	}
	if sess.WorkspacePath != home.Workspace || sess.ProjectRoot != home.Workspace {
		t.Fatalf("canonical workspace/root mismatch: %q / %q", sess.WorkspacePath, sess.ProjectRoot)
	}
	if sess.Title != "小满" {
		t.Fatalf("canonical title = %q", sess.Title)
	}

	// 伙伴项目必须出现在普通项目列表里，send_to_session 才能按路径归属。
	projects, err := project.NewStore().ListProjects()
	if err != nil {
		t.Fatalf("list projects: %v", err)
	}
	found := false
	for _, p := range projects {
		if p != nil && p.Path == home.Workspace {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("buddy workspace is not registered as a project: %+v", projects)
	}

	// 二次读取的 canonical 镜像来自 links，而不是 Profile 的旧值。
	got, err := env.svc.Get(ctx, profile.ID)
	if err != nil || got.CanonicalSessionID != sess.ID {
		t.Fatalf("canonical mirror mismatch: %+v / %v", got, err)
	}
}

func TestEnsureCanonicalRebuildsWhenSessionMissing(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	profile, err := env.svc.Create(ctx, CreateInput{DisplayName: "重建"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	first, err := env.svc.EnsureCanonical(ctx, profile.ID)
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if err := env.sess.DeleteSession(first.ID); err != nil {
		t.Fatalf("delete canonical: %v", err)
	}
	second, err := env.svc.EnsureCanonical(ctx, profile.ID)
	if err != nil {
		t.Fatalf("ensure after delete: %v", err)
	}
	if second.ID == first.ID {
		t.Fatalf("canonical should be recreated, still %q", second.ID)
	}
	link, err := env.store.CanonicalLink(ctx, profile.ID)
	if err != nil || link.SessionID != second.ID {
		t.Fatalf("canonical link not updated: %+v / %v", link, err)
	}
	// 第三次调用必须复用第二条，不能每次都新建。
	third, err := env.svc.EnsureCanonical(ctx, profile.ID)
	if err != nil || third.ID != second.ID {
		t.Fatalf("ensure should reuse canonical: %q vs %q / %v", third.ID, second.ID, err)
	}
}

// ---- 发消息 / 开任务 ----

func TestSendToSessionCreatesOrdinaryTask(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	profile, err := env.svc.Create(ctx, CreateInput{DisplayName: "派活"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	workDir := t.TempDir()

	res, err := env.svc.SendToSession(ctx, profile.ID, OpenHome(profile.ID).Workspace, SendToSessionInput{
		Message:     "修复登录接口的空指针",
		Title:       "修复登录接口",
		ProjectPath: workDir,
	})
	if err != nil {
		t.Fatalf("send_to_session: %v", err)
	}
	if !res.Created || res.TargetSessionID == "" || res.Title != "修复登录接口" {
		t.Fatalf("unexpected receipt: %+v", res)
	}

	var task *session.Session
	waitFor(t, "task session to be persisted", func() bool {
		s, err := env.sess.LoadSession(res.TargetSessionID)
		if err != nil || s == nil {
			return false
		}
		task = s
		return s.TaskType == session.BuddyTaskType && len(s.Messages) >= 2
	})
	if task.WorkspacePath != workDir || task.ProjectRoot != workDir {
		t.Fatalf("task workspace/root mismatch: %q / %q", task.WorkspacePath, task.ProjectRoot)
	}
	var firstUser string
	for _, m := range task.Messages {
		if m.Role == types.RoleUser && m.Content.Text != "" {
			firstUser = m.Content.Text
			break
		}
	}
	if !strings.Contains(firstUser, "修复登录接口的空指针") || !strings.Contains(firstUser, "ReportToBuddy") {
		t.Fatalf("task brief should carry the request and the report request: %q", firstUser)
	}
	link, err := env.store.LinkForSession(ctx, res.TargetSessionID)
	if err != nil || link.Role != RoleDelegation || link.BuddyID != profile.ID {
		t.Fatalf("delegation link mismatch: %+v / %v", link, err)
	}
}

func TestSendToSessionQueuesWhenBusy(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	profile, err := env.svc.Create(ctx, CreateInput{DisplayName: "排队"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	gate := make(chan struct{})
	env.runner.mu.Lock()
	env.runner.gate = gate
	env.runner.mu.Unlock()

	if _, err := env.svc.Send(ctx, profile.ID, "第一问"); err != nil {
		t.Fatalf("send: %v", err)
	}
	waitFor(t, "first turn to start", func() bool {
		env.runner.mu.Lock()
		defer env.runner.mu.Unlock()
		return env.runner.started >= 1
	})

	res, err := env.svc.Send(ctx, profile.ID, "第二问")
	if err != nil {
		t.Fatalf("second send: %v", err)
	}
	if !res.Queued {
		t.Fatalf("second send should be queued: %+v", res)
	}
	close(gate)
	waitFor(t, "queued turn to run", func() bool {
		env.runner.mu.Lock()
		defer env.runner.mu.Unlock()
		return env.runner.started >= 2
	})
}

func TestReportToBuddyIsIdempotent(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	profile, err := env.svc.Create(ctx, CreateInput{DisplayName: "回报"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	task, err := env.sess.CreateSessionWithProject(t.TempDir(), "子任务", "", "")
	if err != nil {
		t.Fatalf("task session: %v", err)
	}
	if err := env.store.LinkSession(ctx, &Link{BuddyID: profile.ID, SessionID: task.ID, Role: RoleDelegation}); err != nil {
		t.Fatalf("link: %v", err)
	}

	gate := make(chan struct{})
	env.runner.mu.Lock()
	env.runner.gate = gate
	env.runner.mu.Unlock()

	canonical := profile.CanonicalSessionID
	in := ReportToBuddyInput{Summary: "已修复并自测通过", Artifacts: []string{"PR #42"}}
	// 第一次回报先挂住，第二次同内容必须在同一个幂等窗口里被吸收。
	if err := env.svc.Report(ctx, profile.ID, canonical, task.ID, in); err != nil {
		t.Fatalf("first report: %v", err)
	}
	if err := env.svc.Report(ctx, profile.ID, canonical, task.ID, in); err != nil {
		t.Fatalf("second report: %v", err)
	}
	close(gate)
	waitFor(t, "report turn to finish", func() bool {
		env.runner.mu.Lock()
		defer env.runner.mu.Unlock()
		return env.runner.started >= 1
	})

	var bodies []string
	var origins []*types.MessageOrigin
	waitFor(t, "canonical message persisted", func() bool {
		sess, err := env.sess.LoadSession(canonical)
		if err != nil || sess == nil {
			return false
		}
		bodies = bodies[:0]
		origins = origins[:0]
		for _, m := range sess.Messages {
			if m.Role == types.RoleUser && m.Origin != nil && m.Origin.Kind == types.OriginKindBuddyReport {
				bodies = append(bodies, m.Content.Text)
				origins = append(origins, m.Origin)
			}
		}
		return len(bodies) >= 1
	})
	if len(bodies) != 1 {
		t.Fatalf("duplicate report produced %d messages: %v", len(bodies), bodies)
	}
	// 正文必须干净：来源改由 Origin 承载，不再拼 `[来自任务 xxx]`。
	if strings.Contains(bodies[0], "[来自任务 ") {
		t.Fatalf("report body must not carry host provenance text: %q", bodies[0])
	}
	if !strings.Contains(bodies[0], "已修复并自测通过") {
		t.Fatalf("report body missing summary: %q", bodies[0])
	}
	// 来源要能定位回那件任务，UI 才有得跳。
	if got := origins[0].SessionID; got != task.ID {
		t.Fatalf("report origin sessionId = %q, want %q", got, task.ID)
	}
}

// ---- 生命周期 ----

func TestBuddyDeleteKeepsHome(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	profile, err := env.svc.Create(ctx, CreateInput{DisplayName: "要删的"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	home := OpenHome(profile.ID)
	soulPath := filepath.Join(home.Root, SoulFileName)
	if err := os.WriteFile(soulPath, []byte("user identity"), 0600); err != nil {
		t.Fatalf("write soul: %v", err)
	}

	res, err := env.svc.Delete(ctx, profile.ID)
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := os.Stat(res.HomeDir); err != nil {
		t.Fatalf("home should be kept: %v", err)
	}
	if _, err := os.Stat(res.Workspace); err != nil {
		t.Fatalf("workspace should be kept: %v", err)
	}
	if _, err := env.svc.Get(ctx, profile.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("profile should be gone, got %v", err)
	}
	sess, err := env.sess.LoadSession(profile.CanonicalSessionID)
	if err != nil || sess == nil {
		t.Fatalf("canonical session should still exist: %v", err)
	}
	if !sess.Archived {
		t.Fatal("canonical session should be archived, not deleted")
	}
}

func TestPauseResume(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	profile, err := env.svc.Create(ctx, CreateInput{DisplayName: "暂停"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := env.svc.Pause(ctx, profile.ID); err != nil {
		t.Fatalf("pause: %v", err)
	}
	got, _ := env.svc.Get(ctx, profile.ID)
	if got.Status != StatusPaused {
		t.Fatalf("status = %s", got.Status)
	}
	if err := env.svc.Resume(ctx, profile.ID); err != nil {
		t.Fatalf("resume: %v", err)
	}
	got, _ = env.svc.Get(ctx, profile.ID)
	if got.Status != StatusActive {
		t.Fatalf("status = %s", got.Status)
	}
}

// ---- Prompt / 覆盖层 ----

func TestBuddyPromptLayers(t *testing.T) {
	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })
	home := OpenHome("buddy_prompt")
	if err := home.Ensure("小满"); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if err := home.WriteSoul("SOUL-MARK 你是小满"); err != nil {
		t.Fatalf("soul: %v", err)
	}
	if err := home.WriteUserProfile("USER-MARK 用户偏好中文"); err != nil {
		t.Fatalf("user: %v", err)
	}
	if err := home.WriteOverlay("OVERLAY-MARK 回答简短"); err != nil {
		t.Fatalf("overlay: %v", err)
	}

	stable, ctxText := BuildPrompt(PromptInput{
		DisplayName:      "小满",
		Soul:             "SOUL-MARK 你是小满",
		UserProfile:      "USER-MARK 用户偏好中文",
		Overlay:          "OVERLAY-MARK 回答简短",
		UserInstructions: "GLOBAL-MARK 用中文注释",
		HomeDir:          home.Root,
		Workspace:        home.Workspace,
	})
	for _, want := range []string{"SOUL-MARK", "SendToSession", "ReportToBuddy", home.Workspace} {
		if !strings.Contains(stable, want) {
			t.Fatalf("stable prompt missing %q:\n%s", want, stable)
		}
	}
	for _, want := range []string{"USER-MARK", "OVERLAY-MARK", "GLOBAL-MARK"} {
		if !strings.Contains(ctxText, want) {
			t.Fatalf("context prompt missing %q:\n%s", want, ctxText)
		}
	}

	// 技能索引独立于两段提示词（volatile），且技能可被伙伴注册表读到。
	skillDir := filepath.Join(home.Root, skillsDirName, "demo")
	if err := os.MkdirAll(skillDir, 0755); err != nil {
		t.Fatalf("skill dir: %v", err)
	}
	skillFile := filepath.Join(skillDir, "SKILL.md")
	if err := os.WriteFile(skillFile, []byte("---\nname: demo\ndescription: 演示技能\n---\n正文"), 0644); err != nil {
		t.Fatalf("skill file: %v", err)
	}
	reg, prompt := home.SkillRegistry(nil)
	if _, ok := reg.Get("demo"); !ok {
		t.Fatalf("buddy skill not registered: %s", prompt)
	}
	if !strings.Contains(prompt, "demo") {
		t.Fatalf("skill prompt missing demo: %s", prompt)
	}

	rev1 := home.Revision(prompt)
	if err := home.WriteSoul("SOUL-MARK v2"); err != nil {
		t.Fatalf("rewrite soul: %v", err)
	}
	if rev2 := home.Revision(prompt); rev2 == rev1 {
		t.Fatal("revision must change after SOUL edit")
	}
}

func TestRunnerOverlayForCanonicalAndDelegation(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	profile, err := env.svc.Create(ctx, CreateInput{DisplayName: "装配"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	overlay, ok := env.svc.RunnerOverlay(profile.CanonicalSessionID)
	if !ok {
		t.Fatal("canonical session should have an overlay")
	}
	if !strings.Contains(overlay.SystemPromptOverride, "装配") || overlay.SkillsPromptOverride == "" {
		t.Fatalf("canonical overlay missing prompt/skills: %+v", overlay)
	}
	names := map[string]bool{}
	for _, tool := range overlay.Tools {
		names[tool.Metadata().Name] = true
	}
	for _, want := range []string{"SendToSession", "GetTaskDigest", "SaveBuddySkill", "Skill"} {
		if !names[want] {
			t.Fatalf("canonical toolset missing %q: %v", want, names)
		}
	}

	rev1 := overlay.Revision
	if err := env.svc.UpdateFiles(ctx, profile.ID, FilesPatch{Soul: strPtr("新的身份")}); err != nil {
		t.Fatalf("update soul: %v", err)
	}
	overlay2, ok := env.svc.RunnerOverlay(profile.CanonicalSessionID)
	if !ok || overlay2.Revision == rev1 {
		t.Fatalf("revision should change after SOUL edit: %q -> %q", rev1, overlay2.Revision)
	}
	if !strings.Contains(overlay2.SystemPromptOverride, "新的身份") {
		t.Fatal("new identity should appear in rebuilt prompt")
	}

	res, err := env.svc.SendToSession(ctx, profile.ID, OpenHome(profile.ID).Workspace, SendToSessionInput{Message: "做一件事", WorkingDir: t.TempDir()})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	delegation, ok := env.svc.RunnerOverlay(res.TargetSessionID)
	if !ok {
		t.Fatal("delegation session should have an overlay")
	}
	if !strings.Contains(delegation.SystemPromptExtra, "ReportToBuddy") {
		t.Fatalf("delegation prompt missing report guidance: %q", delegation.SystemPromptExtra)
	}
	if len(delegation.Tools) != 1 || delegation.Tools[0].Metadata().Name != "ReportToBuddy" {
		t.Fatalf("delegation toolset should be ReportToBuddy only: %+v", delegation.Tools)
	}
}

func TestHomeRejectsPathEscape(t *testing.T) {
	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })
	home := OpenHome("buddy_escape")
	if err := home.Ensure("逃逸"); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if err := home.WriteText("../outside.md", "x", 1024); err == nil {
		t.Fatal("path escape must be rejected")
	}
}

func strPtr(s string) *string { return &s }

// ReportToBuddy 的目标由宿主注入：模型即使伪造上下文会话也不能把结果写进别处。
func TestReportToBuddyToolRejectsForeignSession(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	profile, err := env.svc.Create(ctx, CreateInput{DisplayName: "归属"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	task, err := env.sess.CreateSessionWithProject(t.TempDir(), "任务", "", "")
	if err != nil {
		t.Fatalf("task: %v", err)
	}
	tool := newReportToBuddyTool(env.svc, profile.ID, profile.CanonicalSessionID, task.ID)
	wrong := tools.ContextWithSession(context.Background(), "sess_other")
	if _, err := tool.Execute(wrong, []byte(`{"summary":"x"}`)); err == nil {
		t.Fatal("report from a foreign session must be rejected")
	}
	right := tools.ContextWithSession(context.Background(), task.ID)
	if _, err := tool.Execute(right, []byte(`{"summary":"x"}`)); err != nil {
		t.Fatalf("report from the task session should be accepted: %v", err)
	}
	// 等异步轮次落盘再结束：否则 TempDir 清理会与执行协程写文件赛跑。
	waitFor(t, "report persisted", func() bool {
		sess, err := env.sess.LoadSession(profile.CanonicalSessionID)
		if err != nil || sess == nil {
			return false
		}
		for _, m := range sess.Messages {
			if m.Role == types.RoleUser && m.Origin != nil && m.Origin.Kind == types.OriginKindBuddyReport {
				return true
			}
		}
		return false
	})
}

// 伙伴技能只能通过类型化入口写入 skills/，且 slug 不能逃出目录。
func TestSaveBuddySkill(t *testing.T) {
	prev := config.AppHome()
	config.SetCustomAppHome(t.TempDir())
	t.Cleanup(func() { config.SetCustomAppHome(prev) })
	home := OpenHome("buddy_skill")
	if err := home.Ensure("技能"); err != nil {
		t.Fatalf("ensure: %v", err)
	}

	slug, err := home.SaveSkill("", "发布检查", "发布前按步骤检查", "1. 跑测试\n2. 看 diff")
	if err != nil {
		t.Fatalf("save skill: %v", err)
	}
	if slug == "" {
		t.Fatal("slug should be generated")
	}
	path := filepath.Join(home.Root, skillsDirName, slug, "SKILL.md")
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read skill: %v", err)
	}
	for _, want := range []string{"name: 发布检查", "description: 发布前按步骤检查", "1. 跑测试"} {
		if !strings.Contains(string(content), want) {
			t.Fatalf("skill file missing %q:\n%s", want, content)
		}
	}

	// 下一轮技能面能看到它；技能目录指纹变化会让 revision 改变。
	rev1 := home.Revision("")
	reg, prompt := home.SkillRegistry(nil)
	if _, ok := reg.Get("发布检查"); !ok {
		t.Fatalf("skill not registered: %s", prompt)
	}
	if rev2 := home.Revision(prompt); rev2 == rev1 {
		t.Fatal("revision should change after saving a skill")
	}

	// 覆盖同名技能不新增目录。
	slug2, err := home.SaveSkill(slug, "发布检查", "更新后的描述", "新的步骤")
	if err != nil || slug2 != slug {
		t.Fatalf("overwrite skill: %q / %v", slug2, err)
	}

	// 路径逃逸必须被拒绝。
	if _, err := home.SaveSkill("../escape", "x", "", "body"); err == nil {
		t.Fatal("slug with .. must be rejected")
	}
	if _, err := home.SaveSkill("a/b", "x", "", "body"); err == nil {
		t.Fatal("slug with separator must be rejected")
	}
	// 超长正文必须被拒绝。
	if _, err := home.SaveSkill("big", "big", "", strings.Repeat("x", buddySkillMaxBody+1)); err == nil {
		t.Fatal("oversized body must be rejected")
	}

	if err := home.DeleteSkill(slug); err != nil {
		t.Fatalf("delete skill: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("skill file should be removed, stat err = %v", err)
	}
}

// 伙伴技能可以启停，且停用后下一轮技能面不再包含它。
func TestBuddySkillsListingAndToggle(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	profile, err := env.svc.Create(ctx, CreateInput{DisplayName: "技能管理"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	home := OpenHome(profile.ID)
	slug, err := home.SaveSkill("", "发布检查", "发布前检查", "1. 跑测试")
	if err != nil {
		t.Fatalf("save skill: %v", err)
	}

	skills, err := env.svc.Skills(ctx, profile.ID)
	if err != nil || len(skills) != 1 || !skills[0].Enabled {
		t.Fatalf("skills = %+v / %v", skills, err)
	}
	if skills[0].Slug != slug || skills[0].Name != "发布检查" {
		t.Fatalf("unexpected skill info: %+v", skills[0])
	}

	if err := env.svc.SetSkillEnabled(ctx, profile.ID, slug, false); err != nil {
		t.Fatalf("disable skill: %v", err)
	}
	skills, _ = env.svc.Skills(ctx, profile.ID)
	if len(skills) != 1 || skills[0].Enabled {
		t.Fatalf("skill should be disabled: %+v", skills)
	}
	_, prompt := home.SkillRegistry(nil)
	if strings.Contains(prompt, "发布检查") {
		t.Fatalf("disabled skill must not appear in the skill prompt: %s", prompt)
	}

	if err := env.svc.SetSkillEnabled(ctx, profile.ID, slug, true); err != nil {
		t.Fatalf("enable skill: %v", err)
	}
	_, prompt = home.SkillRegistry(nil)
	if !strings.Contains(prompt, "发布检查") {
		t.Fatalf("re-enabled skill should appear again: %s", prompt)
	}

	if err := env.svc.DeleteSkill(ctx, profile.ID, slug); err != nil {
		t.Fatalf("delete skill: %v", err)
	}
	skills, _ = env.svc.Skills(ctx, profile.ID)
	if len(skills) != 0 {
		t.Fatalf("deleted skill should be gone: %+v", skills)
	}
}

// ---- 默认伙伴播种 ----

func TestEnsureDefaultCreatesOnceAndStaysDeleted(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	created, err := env.svc.EnsureDefault(ctx)
	if err != nil {
		t.Fatalf("ensure default: %v", err)
	}
	if created == nil || created.DisplayName != DefaultBuddyName {
		t.Fatalf("default buddy = %+v", created)
	}
	if created.Avatar != DefaultAvatar {
		t.Fatalf("default avatar = %q, want %q", created.Avatar, DefaultAvatar)
	}

	// 第二次调用不新建。
	again, err := env.svc.EnsureDefault(ctx)
	if err != nil {
		t.Fatalf("ensure default again: %v", err)
	}
	if again != nil {
		t.Fatalf("second ensure created another buddy: %+v", again)
	}
	list, err := env.svc.List(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("buddies = %d (%v), want 1", len(list), err)
	}

	// 用户删掉默认伙伴后，墓碑阻止复活。
	if _, err := env.svc.Delete(ctx, created.ID); err != nil {
		t.Fatalf("delete default: %v", err)
	}
	revived, err := env.svc.EnsureDefault(ctx)
	if err != nil {
		t.Fatalf("ensure default after delete: %v", err)
	}
	if revived != nil {
		t.Fatal("deleted default buddy must not be recreated")
	}
	list, err = env.svc.List(ctx)
	if err != nil || len(list) != 0 {
		t.Fatalf("buddies after delete = %d (%v), want 0", len(list), err)
	}
}

func TestEnsureDefaultSkipsWhenBuddyExists(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	if _, err := env.svc.Create(ctx, CreateInput{DisplayName: "已有伙伴"}); err != nil {
		t.Fatalf("create existing: %v", err)
	}
	created, err := env.svc.EnsureDefault(ctx)
	if err != nil {
		t.Fatalf("ensure default: %v", err)
	}
	if created != nil {
		t.Fatalf("must not add a default buddy when one already exists: %+v", created)
	}
	list, err := env.svc.List(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("buddies = %d (%v), want 1", len(list), err)
	}
}

func TestCreateBuddyPersistsAvatarAndModel(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	profile, err := env.svc.Create(ctx, CreateInput{
		DisplayName:    "Kiro",
		Avatar:         "agent:3:2",
		ProviderID:     "kiro",
		ModelID:        "minimax-m2.1",
		ReasoningLevel: "medium",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if profile.Avatar != "agent:3:2" {
		t.Fatalf("avatar = %q", profile.Avatar)
	}
	sess, err := env.sess.LoadSession(profile.CanonicalSessionID)
	if err != nil || sess == nil {
		t.Fatalf("canonical session: %v", err)
	}
	if sess.ProviderID != "kiro" || sess.ModelID != "minimax-m2.1" || sess.ReasoningLevel != "medium" {
		t.Fatalf("session model = %q/%q/%q", sess.ProviderID, sess.ModelID, sess.ReasoningLevel)
	}

	// 不传头像时落默认预设。
	other, err := env.svc.Create(ctx, CreateInput{DisplayName: "无头像"})
	if err != nil {
		t.Fatalf("create without avatar: %v", err)
	}
	if other.Avatar != DefaultAvatar {
		t.Fatalf("empty avatar -> %q, want %q", other.Avatar, DefaultAvatar)
	}
}

// TestCreateBuddyWithUploadedAvatarImage 手机端只上传原图路径 + 裁剪框，
// 桌面负责裁成 256×256 的 data URL 落进 Profile。
func TestCreateBuddyWithUploadedAvatarImage(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	dir := filepath.Join(config.AppHome(), "attachments")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("attachments dir: %v", err)
	}
	path := filepath.Join(dir, "avatar.png")
	if err := os.WriteFile(path, makeSplitPNG(t, 200, 100), 0o644); err != nil {
		t.Fatalf("write image: %v", err)
	}

	profile, err := env.svc.Create(ctx, CreateInput{
		DisplayName:     "自定义头像",
		AvatarImagePath: path,
		AvatarCrop:      &AvatarCrop{CenterX: 0.25, CenterY: 0.5, Radius: 0.4},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !IsDataAvatar(profile.Avatar) {
		t.Fatalf("avatar = %.40q, want image data URL", profile.Avatar)
	}
	if strings.HasPrefix(profile.Avatar, "data:image/png;base64,") == false {
		t.Fatalf("avatar must be PNG, got %.40q", profile.Avatar)
	}

	// 附件目录之外的路径必须被拒绝，不能变成任意文件读取。
	outside := filepath.Join(t.TempDir(), "secret.png")
	if err := os.WriteFile(outside, makeSplitPNG(t, 10, 10), 0o644); err != nil {
		t.Fatalf("write outside: %v", err)
	}
	if _, err := env.svc.Create(ctx, CreateInput{
		DisplayName:     "越界头像",
		AvatarImagePath: outside,
	}); err == nil {
		t.Fatal("avatar image outside attachments must be rejected")
	}
}

// TestBuddyMemoryIsolatedFromOtherProject 伙伴主会话的记忆桶按伙伴 workspace 隔离，
// 与任意普通项目不同；这是「伙伴记忆不串味」的最终落点。
func TestBuddyMemoryIsolatedFromOtherProject(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	profile, err := env.svc.Create(ctx, CreateInput{DisplayName: "小满"})
	if err != nil {
		t.Fatalf("create buddy: %v", err)
	}
	canonical, err := env.sess.LoadSession(profile.CanonicalSessionID)
	if err != nil || canonical == nil {
		t.Fatalf("canonical session: %v", err)
	}
	home := OpenHome(profile.ID)
	if canonical.ProjectRoot != home.Workspace {
		t.Fatalf("canonical ProjectRoot = %q, want buddy workspace %q", canonical.ProjectRoot, home.Workspace)
	}

	otherProject := filepath.Join(t.TempDir(), "other-project")
	buddyBucket := config.ProjectMemoryDir(memstore.ComputeProjectHash(canonical.ProjectRoot))
	projectBucket := config.ProjectMemoryDir(memstore.ComputeProjectHash(otherProject))
	if buddyBucket == projectBucket {
		t.Fatalf("buddy memory bucket collides with a normal project: %q", buddyBucket)
	}
}

// IsCanonicalSession 只认当前有效的 canonical 关联：助手主会话不能被
// 调度器当成普通任务执行现场复用。
func TestService_IsCanonicalSession(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	profile, err := env.svc.Create(ctx, CreateInput{DisplayName: "小满"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !env.svc.IsCanonicalSession(profile.CanonicalSessionID) {
		t.Fatal("canonical session should be recognized")
	}

	other, err := env.sess.CreateSession(t.TempDir(), "普通任务")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if env.svc.IsCanonicalSession(other.ID) {
		t.Fatal("ordinary task must not be treated as canonical")
	}
	if env.svc.IsCanonicalSession("") {
		t.Fatal("empty session id must be false")
	}
}

// 派活消息必须自带结构化来源：目标会话 UI 靠它区分「伙伴发的」与「用户发的」，
// 而不是靠正文里的文案（docs/kernel/cross-session-message-origin-spec.md §3）。
func TestSendToSession_StampsDispatchOrigin(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	profile, err := env.svc.Create(ctx, CreateInput{DisplayName: "盖章"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	res, err := env.svc.SendToSession(ctx, profile.ID, OpenHome(profile.ID).Workspace, SendToSessionInput{
		Message: "查一下构建为什么失败",
	})
	if err != nil {
		t.Fatalf("send_to_session: %v", err)
	}

	var origin *types.MessageOrigin
	waitFor(t, "dispatch origin persisted", func() bool {
		sess, err := env.sess.LoadSession(res.TargetSessionID)
		if err != nil || sess == nil {
			return false
		}
		for _, m := range sess.Messages {
			if m.Role != types.RoleUser || m.Origin == nil {
				continue
			}
			origin = m.Origin
			return true
		}
		return false
	})

	if origin.Kind != types.OriginKindBuddyDispatch {
		t.Fatalf("kind = %q, want %q", origin.Kind, types.OriginKindBuddyDispatch)
	}
	if origin.BuddyID != profile.ID || origin.BuddyName != "盖章" {
		t.Fatalf("伙伴身份不符: %+v", origin)
	}
	// SessionID 指向伙伴主会话，UI 才有得跳转。
	if origin.SessionID != profile.CanonicalSessionID {
		t.Fatalf("origin sessionId = %q, want canonical %q", origin.SessionID, profile.CanonicalSessionID)
	}
	// 正文里的回报要求是给模型看的提示，不能出现在 DisplayText（UI 读它）。
	for _, m := range mustLoad(t, env, res.TargetSessionID).Messages {
		if m.Role == types.RoleUser && m.DisplayText != "" && strings.Contains(m.DisplayText, "ReportToBuddy") {
			t.Fatalf("DisplayText 被宿主文案污染: %q", m.DisplayText)
		}
	}
}

// 给已有任务发消息同样要盖章：否则「伙伴插话」在目标会话里仍像用户自己说的。
func TestSendToSessionToExistingTask_StampsDispatchOrigin(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	profile, err := env.svc.Create(ctx, CreateInput{DisplayName: "插话"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	target, err := env.sess.CreateSessionWithProject(t.TempDir(), "已有任务", "", "")
	if err != nil {
		t.Fatalf("target: %v", err)
	}

	res, err := env.svc.SendToSession(ctx, profile.ID, OpenHome(profile.ID).Workspace, SendToSessionInput{
		TargetSessionID: target.ID,
		Message:         "顺带把测试也补上",
	})
	if err != nil {
		t.Fatalf("send_to_session: %v", err)
	}
	if res.Created {
		t.Fatal("jump 分支不该新建任务")
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		sess, err := env.sess.LoadSession(target.ID)
		if err == nil && sess != nil {
			for _, m := range sess.Messages {
				if m.Role == types.RoleUser && m.Origin != nil &&
					m.Origin.Kind == types.OriginKindBuddyDispatch &&
					m.Origin.BuddyID == profile.ID {
					return
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("插话消息缺少派活来源")
}

// mustLoad 读会话，失败直接终止测试。
func mustLoad(t *testing.T, env *testEnv, id string) *session.Session {
	t.Helper()
	sess, err := env.sess.LoadSession(id)
	if err != nil || sess == nil {
		t.Fatalf("load session %q: %v", id, err)
	}
	return sess
}
