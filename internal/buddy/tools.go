package buddy

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"liyp.cc/cofellow/internal/config"
	memstore "liyp.cc/cofellow/internal/memory/store"
	"liyp.cc/cofellow/internal/skills"
	"liyp.cc/cofellow/internal/tools"
)

// tools.go：伙伴的跨会话工具面。
//
// 只挂在两类 runner 上（见 Service.RunnerOverlay）：
//   - 伙伴 canonical 会话：全部工具；
//   - 伙伴开出的 delegation 任务：只有 ReportToBuddy。
//
// 所有写操作（SendToSession / SteerSession / StopSessionTurn / ReportToBuddy）
// 的 ReadOnly=false，走会话当前权限档位，不新增旁路。

// buddyTools 组装伙伴主会话的工具面。
//
// skillReg 是伙伴自己的技能注册表：Skill 工具必须换成绑定它的实例，
// 否则模型调用 Skill 时读到的是全局技能目录。
func (s *Service) buddyTools(profile *Profile, canonicalSessionID string, skillReg *skills.Registry) []tools.Tool {
	home := OpenHome(profile.ID)
	// 记忆库按伙伴 workspace 分桶，与 RunnerOverlay 给会话用的是同一个键。
	memStore, _ := memstore.NewMemoryStore(config.ProjectMemoryDir(memstore.ComputeProjectHash(home.Workspace)))

	out := []tools.Tool{
		&sendToSessionTool{svc: s, buddyID: profile.ID, workspace: OpenHome(profile.ID).Workspace},
		&listSessionsTool{svc: s},
		&getChatHistoryTool{svc: s},
		&getTaskDigestTool{svc: s},
		&getCurrentSessionTool{buddyID: profile.ID, canonicalSessionID: canonicalSessionID},
		&listBuddiesTool{svc: s},
		&steerSessionTool{svc: s},
		&stopSessionTurnTool{svc: s},
		&saveBuddySkillTool{home: home},
		&deleteBuddySkillTool{home: home},
	}
	// 记忆工具只在记忆库可打开时挂载：拿不到 store 时宁可不给这个能力，
	// 也不要让模型调用一个必定失败的写工具。
	if memStore != nil {
		out = append(out, &rememberTool{home: home, store: memStore})
	}
	if skillReg != nil {
		out = append(out, skills.NewSkillTool(skillReg))
	}
	return out
}

// ---- SendToSession ----

// SendToSessionInput 是「发消息 / 开任务」的模型可见入参。
//
// 没有 IdempotencyKey、Origin、BuddyID：归属与去重由宿主负责，模型不能指定。
type SendToSessionInput struct {
	TargetSessionID string `json:"target_session_id,omitempty"`
	Message         string `json:"message"`
	Title           string `json:"title,omitempty"`
	ProjectPath     string `json:"project_path,omitempty"`
	WorkingDir      string `json:"working_dir,omitempty"`
}

// SendToSessionResult 是回执（面向模型与调用方）。
type SendToSessionResult struct {
	TargetSessionID string `json:"targetSessionId"`
	Title           string `json:"title,omitempty"`
	Created         bool   `json:"created"`
	Queued          bool   `json:"queued"`
	TurnID          string `json:"turnId,omitempty"`
	ProjectID       string `json:"projectId,omitempty"`
	ProjectNote     string `json:"projectNote,omitempty"`
	Workspace       string `json:"workspace,omitempty"`
}

type sendToSessionTool struct {
	svc       *Service
	buddyID   string
	workspace string
}

func (t *sendToSessionTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:         "SendToSession",
		Category:     "伙伴",
		DisplayTitle: "发消息 / 开任务",
		Icon:         "send",
		Description: "把一条消息发给已有任务（传 TargetSessionID），或新建一个普通任务（省略 TargetSessionID）。" +
			"新建时用 ProjectPath 指定活儿所属的项目目录、Title 指定标题；Message 写成任务能独立执行的 brief（目标、约束、验收标准）。" +
			"新建任务会出现在用户任务列表，完成后应要求它用 ReportToBuddy 把结果发回本对话。" +
			"不要用它承接只服务当前回答的临时检查或子步骤；目标忙时消息自动排队。",
		ReadOnly:       false,
		Destructive:    false,
		ConcurrentSafe: true,
		Parameters: objSchema(map[string]any{
			"target_session_id": strProp("要发消息的已有任务 id；省略表示新建任务。"),
			"message":           strProp("发送给对方的内容原文；新建任务时是任务的首条 brief。"),
			"title":             strProp("仅新建：任务标题（建议用业务对象命名，如「修复登录接口」）；省略用消息首行。"),
			"project_path":      strProp("仅新建：活儿所属项目的绝对目录；省略则落在伙伴自己的项目里。"),
			"working_dir":       strProp("仅新建：执行目录（已存在的绝对路径）；省略则等于 project_path 或伙伴项目。"),
		}, "message"),
	}
}

func (t *sendToSessionTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var in SendToSessionInput
	if err := json.Unmarshal(rawInput, &in); err != nil {
		return "", fmt.Errorf("invalid SendToSession input: %w", err)
	}
	res, err := t.svc.SendToSession(ctx, t.buddyID, t.workspace, in)
	if err != nil {
		return "", err
	}
	out, _ := json.Marshal(res)
	return string(out), nil
}

// ---- ListSessions ----

type listSessionsTool struct{ svc *Service }

func (t *listSessionsTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:         "ListSessions",
		Category:     "伙伴",
		DisplayTitle: "任务列表",
		Icon:         "list",
		Description: "列出本机任务（不含辅助侧栏对话），用于在开任务前查是否已有同一件事的任务。" +
			"默认只列未归档任务，最多 50 条。",
		ReadOnly:       true,
		ConcurrentSafe: true,
		Parameters: objSchema(map[string]any{
			"archived":     boolProp("为 true 时列出已归档任务；默认 false。"),
			"project_path": strProp("只列某个项目目录下的任务（绝对路径）。"),
			"query":        strProp("按标题子串过滤。"),
			"limit":        intProp("返回条数上限，默认 20，最大 50。"),
		}),
	}
}

func (t *listSessionsTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var in struct {
		Archived    bool   `json:"archived"`
		ProjectPath string `json:"project_path"`
		Query       string `json:"query"`
		Limit       int    `json:"limit"`
	}
	if len(rawInput) > 0 {
		if err := json.Unmarshal(rawInput, &in); err != nil {
			return "", fmt.Errorf("invalid ListSessions input: %w", err)
		}
	}
	out, err := t.svc.ListSessions(ctx, in.Archived, in.ProjectPath, in.Query, in.Limit)
	if err != nil {
		return "", err
	}
	raw, _ := json.Marshal(out)
	return string(raw), nil
}

// ---- GetChatHistory ----

type getChatHistoryTool struct{ svc *Service }

func (t *getChatHistoryTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:         "GetChatHistory",
		Category:     "伙伴",
		DisplayTitle: "读会话历史",
		Icon:         "file-text",
		Description: "读取某个任务的历史消息（从最近往前取，正文有长度上限）。" +
			"只在需要细节时用；判断进度用 GetTaskDigest。",
		ReadOnly:       true,
		ConcurrentSafe: true,
		Parameters: objSchema(map[string]any{
			"session_id": strProp("要读取的任务 id。"),
			"limit":      intProp("最多返回多少条消息，默认 30，最大 200。"),
			"roles": map[string]any{
				"type":        "array",
				"description": "只保留这些角色（user / assistant / tool）；省略表示全部。",
				"items":       map[string]any{"type": "string"},
			},
		}, "session_id"),
	}
}

func (t *getChatHistoryTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var in struct {
		SessionID string   `json:"session_id"`
		Limit     int      `json:"limit"`
		Roles     []string `json:"roles"`
	}
	if err := json.Unmarshal(rawInput, &in); err != nil {
		return "", fmt.Errorf("invalid GetChatHistory input: %w", err)
	}
	if strings.TrimSpace(in.SessionID) == "" {
		return "", fmt.Errorf("session_id is required")
	}
	out, err := t.svc.ChatHistory(ctx, in.SessionID, in.Limit, in.Roles)
	if err != nil {
		return "", err
	}
	raw, _ := json.Marshal(out)
	return string(raw), nil
}

// ---- GetTaskDigest ----

type getTaskDigestTool struct{ svc *Service }

func (t *getTaskDigestTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:         "GetTaskDigest",
		Category:     "伙伴",
		DisplayTitle: "任务摘要",
		Icon:         "activity",
		Description: "看一眼任务现在到哪了：状态、最近一轮用户/助手内容、待处理交互与用量。" +
			"有界输出、不阻塞；不要循环轮询。",
		ReadOnly:       true,
		ConcurrentSafe: true,
		Parameters: objSchema(map[string]any{
			"session_id": strProp("要查看的任务 id。"),
		}, "session_id"),
	}
}

func (t *getTaskDigestTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var in struct {
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(rawInput, &in); err != nil {
		return "", fmt.Errorf("invalid GetTaskDigest input: %w", err)
	}
	if strings.TrimSpace(in.SessionID) == "" {
		return "", fmt.Errorf("session_id is required")
	}
	out, err := t.svc.Digest(ctx, in.SessionID)
	if err != nil {
		return "", err
	}
	raw, _ := json.Marshal(out)
	return string(raw), nil
}

// ---- GetCurrentSession ----

type getCurrentSessionTool struct {
	buddyID            string
	canonicalSessionID string
}

func (t *getCurrentSessionTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:           "GetCurrentSession",
		Category:       "伙伴",
		DisplayTitle:   "当前身份",
		Icon:           "user",
		Description:    "返回你自己的伙伴 id、当前会话 id 与主会话 id。给任务写回报要求时需要。",
		ReadOnly:       true,
		ConcurrentSafe: true,
		Parameters:     objSchema(map[string]any{}),
	}
}

func (t *getCurrentSessionTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	out := map[string]string{
		"buddyId":            t.buddyID,
		"sessionId":          tools.SessionFromContext(ctx),
		"canonicalSessionId": t.canonicalSessionID,
	}
	raw, _ := json.Marshal(out)
	return string(raw), nil
}

// ---- ListBuddies ----

type listBuddiesTool struct{ svc *Service }

func (t *listBuddiesTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:           "ListBuddies",
		Category:       "伙伴",
		DisplayTitle:   "伙伴列表",
		Icon:           "users",
		Description:    "列出本机的伙伴及其主会话 id。",
		ReadOnly:       true,
		ConcurrentSafe: true,
		Parameters:     objSchema(map[string]any{}),
	}
}

func (t *listBuddiesTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	profiles, err := t.svc.List(ctx)
	if err != nil {
		return "", err
	}
	type row struct {
		ID                 string `json:"id"`
		Name               string `json:"name"`
		Description        string `json:"description,omitempty"`
		Status             Status `json:"status"`
		CanonicalSessionID string `json:"canonicalSessionId,omitempty"`
	}
	out := make([]row, 0, len(profiles))
	for _, p := range profiles {
		out = append(out, row{ID: p.ID, Name: p.DisplayName, Description: p.Description, Status: p.Status, CanonicalSessionID: p.CanonicalSessionID})
	}
	raw, _ := json.Marshal(out)
	return string(raw), nil
}

// ---- SteerSession / StopSessionTurn ----

type steerSessionTool struct{ svc *Service }

func (t *steerSessionTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:           "SteerSession",
		Category:       "伙伴",
		DisplayTitle:   "插话",
		Icon:           "message-square",
		Description:    "向正在运行的任务注入一条引导消息（不打断当前轮）。",
		ReadOnly:       false,
		ConcurrentSafe: true,
		Parameters: objSchema(map[string]any{
			"target_session_id": strProp("目标任务 id。"),
			"message":           strProp("要注入的内容。"),
		}, "target_session_id", "message"),
	}
}

func (t *steerSessionTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var in struct {
		TargetSessionID string `json:"target_session_id"`
		Message         string `json:"message"`
	}
	if err := json.Unmarshal(rawInput, &in); err != nil {
		return "", fmt.Errorf("invalid SteerSession input: %w", err)
	}
	if err := t.svc.Steer(ctx, in.TargetSessionID, in.Message); err != nil {
		return "", err
	}
	return "ok", nil
}

type stopSessionTurnTool struct{ svc *Service }

func (t *stopSessionTurnTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:           "StopSessionTurn",
		Category:       "伙伴",
		DisplayTitle:   "停止任务",
		Icon:           "square",
		Description:    "停止某个任务当前正在跑的轮次；已产出的半轮内容会保留。",
		ReadOnly:       false,
		ConcurrentSafe: true,
		Parameters: objSchema(map[string]any{
			"target_session_id": strProp("目标任务 id。"),
		}, "target_session_id"),
	}
}

func (t *stopSessionTurnTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var in struct {
		TargetSessionID string `json:"target_session_id"`
	}
	if err := json.Unmarshal(rawInput, &in); err != nil {
		return "", fmt.Errorf("invalid StopSessionTurn input: %w", err)
	}
	if err := t.svc.Stop(ctx, in.TargetSessionID); err != nil {
		return "", err
	}
	return "ok", nil
}

// ---- ReportToBuddy ----

// ReportToBuddyInput 是委派任务的回报内容。目标会话由工具实例注入，模型不可指定。
type ReportToBuddyInput struct {
	Summary   string   `json:"summary"`
	Artifacts []string `json:"artifacts,omitempty"`
}

type reportToBuddyTool struct {
	svc           *Service
	buddyID       string
	canonicalID   string
	taskSessionID string
}

func newReportToBuddyTool(svc *Service, buddyID, canonicalID, taskSessionID string) tools.Tool {
	return &reportToBuddyTool{svc: svc, buddyID: buddyID, canonicalID: canonicalID, taskSessionID: taskSessionID}
}

func (t *reportToBuddyTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:         "ReportToBuddy",
		Category:     "伙伴",
		DisplayTitle: "回报结果",
		Icon:         "reply",
		Description: "把本任务的结果发回开启它的伙伴对话。完成、被阻塞、需要决策或失败时调用；" +
			"回报内容写成结论 + 改了什么 + 怎么验证 + 待决事项。同一结论重复调用不会重复发送。",
		ReadOnly:       false,
		ConcurrentSafe: true,
		Parameters: objSchema(map[string]any{
			"summary": strProp("回报正文。"),
			"artifacts": map[string]any{
				"type":        "array",
				"description": "可选：产物路径或链接。",
				"items":       map[string]any{"type": "string"},
			},
		}, "summary"),
	}
}

func (t *reportToBuddyTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var in ReportToBuddyInput
	if err := json.Unmarshal(rawInput, &in); err != nil {
		return "", fmt.Errorf("invalid ReportToBuddy input: %w", err)
	}
	// 归属校验：回报只能从宿主登记的任务会话发出，模型改不了目标。
	if current := tools.SessionFromContext(ctx); current != "" && current != t.taskSessionID {
		return "", fmt.Errorf("ReportToBuddy is only available from its own task session")
	}
	if err := t.svc.Report(ctx, t.buddyID, t.canonicalID, t.taskSessionID, in); err != nil {
		return "", err
	}
	return "reported", nil
}

// ---- SaveBuddySkill / DeleteBuddySkill ----

// SaveBuddySkillInput 是伙伴保存自有技能的入参。
type SaveBuddySkillInput struct {
	Slug        string `json:"slug,omitempty"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Body        string `json:"body"`
}

type saveBuddySkillTool struct{ home *Home }

func (t *saveBuddySkillTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:         "SaveBuddySkill",
		Category:     "伙伴",
		DisplayTitle: "保存技能",
		Icon:         "book-open",
		Description: "把你自己的可复用流程保存成技能（写入你的 skills/ 目录，下一轮生效）。" +
			"先查是否已有同名技能：更新用同名覆盖，不要制造重复技能。" +
			"正文写成步骤、检查清单与要避免的坑；只属于当前任务的临时做法不要存。",
		ReadOnly:       false,
		ConcurrentSafe: true,
		Parameters: objSchema(map[string]any{
			"name":        strProp("技能名字（必填，最多 80 字）。"),
			"description": strProp("一句话说明什么时候用它。"),
			"body":        strProp("技能正文（Markdown 步骤/清单）。"),
			"slug":        strProp("可选：目录名（只允许字母数字、- 和 _）。省略时由名字生成。"),
		}, "name", "body"),
	}
}

func (t *saveBuddySkillTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var in SaveBuddySkillInput
	if err := json.Unmarshal(rawInput, &in); err != nil {
		return "", fmt.Errorf("invalid SaveBuddySkill input: %w", err)
	}
	slug, err := t.home.SaveSkill(in.Slug, in.Name, in.Description, in.Body)
	if err != nil {
		return "", err
	}
	out, _ := json.Marshal(map[string]string{
		"slug": slug,
		"path": filepath.Join(t.home.Root, skillsDirName, slug, "SKILL.md"),
		"note": "下一轮生效；用户可以在设置里编辑或停用。",
	})
	return string(out), nil
}

type deleteBuddySkillTool struct{ home *Home }

func (t *deleteBuddySkillTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:           "DeleteBuddySkill",
		Category:       "伙伴",
		DisplayTitle:   "删除技能",
		Icon:           "trash-2",
		Description:    "删除你自己保存的一个技能（按目录名 slug）。只删 skills/ 下由你创建的技能。",
		ReadOnly:       false,
		ConcurrentSafe: true,
		Parameters: objSchema(map[string]any{
			"slug": strProp("技能目录名（SaveBuddySkill 回执里的 slug）。"),
		}, "slug"),
	}
}

func (t *deleteBuddySkillTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var in struct {
		Slug string `json:"slug"`
	}
	if err := json.Unmarshal(rawInput, &in); err != nil {
		return "", fmt.Errorf("invalid DeleteBuddySkill input: %w", err)
	}
	if err := t.home.DeleteSkill(in.Slug); err != nil {
		return "", err
	}
	return "deleted", nil
}

// ---- schema helpers ----

func objSchema(props map[string]any, required ...string) map[string]any {
	schema := map[string]any{
		"type":       "object",
		"properties": props,
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func strProp(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

func boolProp(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}

func intProp(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}
