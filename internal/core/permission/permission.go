package permission

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"liyp.cc/cofellow/internal/tools"
)

// Mode 权限档位。字符串与 config.PermissionConfig.Mode 保持一致。
//
// 注意：**plan 不是档位**。计划模式是独立开关，只控制「只读闸门」（见 Check 的第 2 步）。
// 旧实现把 plan 当作档位之一，导致 ApprovePlan 之后 mode 仍是 plan、闸门继续生效，
// 方案批准后依然写不了文件。
type Mode string

const (
	ModeYolo    Mode = "yolo"
	ModeGuarded Mode = "guarded"
	ModeBuild   Mode = "build"
	ModeEdit    Mode = "edit"
)

// ParseMode 把配置字符串收敛为合法档位；未知值回落到 guarded。
// 历史配置里的 "plan" 也走 default 分支——迁移由 config.PermissionConfig.Normalize
// 负责拆成 build + planEnabled，运行时不再保留 plan 档位。
func ParseMode(raw string) Mode {
	switch Mode(strings.TrimSpace(raw)) {
	case ModeYolo:
		return ModeYolo
	case ModeGuarded:
		return ModeGuarded
	case ModeBuild:
		return ModeBuild
	case ModeEdit:
		return ModeEdit
	default:
		return ModeGuarded
	}
}

// Kind 一次权限判定的结果。
type Kind string

const (
	Allow Kind = "allow"
	Ask   Kind = "ask"
	Deny  Kind = "deny"
)

// Scope 用户批准的有效范围。once 只对本次调用生效，session 写入会话级 always-allow。
type Scope string

const (
	ScopeOnce    Scope = "once"
	ScopeSession Scope = "session"
)

// Risk 工具调用的风险等级，由 RiskClassifier 计算。
type Risk int

const (
	RiskNormal Risk = iota
	RiskDangerous
	RiskDestructive
)

// Rule 单条权限规则。Pattern 语义由工具决定：
// bash 按命令前缀匹配，文件工具按路径 glob 匹配，其它工具忽略。
type Rule struct {
	Tool    string
	Pattern string
	Action  Kind
}

// Options 初始化 Service 的规则集合。
type Options struct {
	Mode            Mode
	Allow           []Rule
	Ask             []Rule
	Deny            []Rule
	DisallowedTools []string
}

// Request 一次工具调用的权限判定请求。
type Request struct {
	ToolName string
	Input    json.RawMessage
	Meta     tools.ToolMetadata
	// PlanMode 允许调用方覆盖 Service 上的 Plan 状态（测试/子代理使用）。
	PlanMode bool
	// ModeOverride 允许调用方按规格收紧本轮档位（子代理 permissionMode）。
	// 只能更严格：Check 会取它与当前生效档位中更严的一个，不能用来放宽。
	ModeOverride *Mode
	// SessionID 是本次调用所属的会话。
	//
	// 会话级授权（「本会话始终允许」与方案批准的 allowed_prompts）必须按它隔离：
	// 改造前授权表是 Service 实例级、键只到「工具+参数」，同进程多会话时会互相泄漏——
	// A 会话点过「始终允许」，B 会话的同一条命令也会被静默放行。
	// 为空表示无会话归属（无头测试等），此时退化为不带会话维度的键，行为与改造前一致。
	SessionID string
	// ToolCallID 是模型本次工具调用的 ID（ModelToolCall.ID）。
	//
	// 协议适配层（ACP 的 session/request_permission）必须用它与已经上报的
	// 工具卡精确绑定。只靠「工具名 + 入参」在并行调用同名同参工具时会串卡，
	// 所以由 loop 在调用点直接带上，不做推断。
	// 为空表示调用方没有提供（老测试桩），适配层退化为按工具名匹配。
	ToolCallID string
}

// Decision 权限判定结果。
type Decision struct {
	Kind         Kind
	Reason       string
	UpdatedInput json.RawMessage
	Scope        Scope
}

// RiskClassifier 由运行时注入：bash 用 AST 分析，其它工具默认 Normal。
// 这样 core/permission 不需要反向依赖具体工具实现。
type RiskClassifier func(tool string, input json.RawMessage) Risk

// Broker 把 Ask 变成真实用户决策。UI/CLI 实现；没有 Broker 时 Ask 会被降级为 Deny。
type Broker interface {
	AskPermission(ctx context.Context, req Request) (Decision, error)
}

// Checker 是执行层唯一读到的权限入口。
type Checker interface {
	Check(ctx context.Context, req Request) (Decision, error)
	// Remember 记录用户选择的「本会话始终允许」。
	Remember(req Request, d Decision)
}

// planGateAllowlist 是 Plan 模式下即使不是只读也允许通过的工具。
// ExitPlanMode 自身的阻塞审批在工具内部完成，权限层不再拦。
var planGateAllowlist = map[string]bool{
	"EnterPlanMode":   true,
	"ExitPlanMode":    true,
	"AskUserQuestion": true,
	"TodoRead":        true,
	"TodoWrite":       true,
}

// Service 是 Checker 的默认实现。
type Service struct {
	mu           sync.RWMutex
	mode         Mode
	sessionModes map[string]Mode
	allow        []Rule
	ask          []Rule
	deny         []Rule
	disallowed   map[string]bool
	sessionAllow map[string]bool
	// grantedTools 是方案批准后放行的工具（会话级）；只对工具名，不区分命令/路径。
	grantedTools map[string]bool
	risk         RiskClassifier
	planMode     func() bool
	// planModeFor 是**按会话**的计划模式读取器（多会话并行后必须按会话判定）。
	// 与 planMode 并存：planMode 是无会话身份时的兜底（CLI/测试），
	// planModeFor 在 Request.SessionID 非空时优先。
	planModeFor func(sessionID string) bool
}

// NewService 构造权限服务。risk 为 nil 时所有工具按 Normal 处理。
func NewService(opts Options, risk RiskClassifier) *Service {
	if risk == nil {
		risk = func(string, json.RawMessage) Risk { return RiskNormal }
	}
	mode := opts.Mode
	if mode == "" {
		mode = ModeGuarded
	}
	disallowed := make(map[string]bool, len(opts.DisallowedTools))
	for _, name := range opts.DisallowedTools {
		disallowed[name] = true
	}
	return &Service{
		mode:         ParseMode(string(mode)),
		sessionModes: make(map[string]Mode),
		allow:        opts.Allow,
		ask:          opts.Ask,
		deny:         opts.Deny,
		disallowed:   disallowed,
		sessionAllow: make(map[string]bool),
		grantedTools: make(map[string]bool),
		risk:         risk,
	}
}

// Mode 返回当前默认模式。
func (s *Service) Mode() Mode {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.mode
}

// ModeFor 返回指定会话当前的模式，无专属配置时回退到默认模式。
func (s *Service) ModeFor(sessionID string) Mode {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if sessionID != "" && s.sessionModes != nil {
		if m, ok := s.sessionModes[sessionID]; ok && m != "" {
			return m
		}
	}
	return s.mode
}

// SetMode 更新默认模式（UI 切换 / 全局应用）。
func (s *Service) SetMode(mode Mode) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mode = ParseMode(string(mode))
}

// SetModeFor 更新指定会话的模式，实现多会话模式隔离与即时生效。
func (s *Service) SetModeFor(sessionID string, mode Mode) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sessionID == "" {
		s.mode = ParseMode(string(mode))
		return
	}
	if s.sessionModes == nil {
		s.sessionModes = make(map[string]Mode)
	}
	s.sessionModes[sessionID] = ParseMode(string(mode))
}

// SetPlanModeProvider 注入 Plan 状态读取器（Runtime 指向 plan.Controller）。
// 无会话身份时使用；有 SessionID 时优先 planModeFor。
func (s *Service) SetPlanModeProvider(fn func() bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.planMode = fn
}

// SetPlanModeProviderFor 注入按会话的 Plan 状态读取器（plan.Registry）。
//
// 为什么必须有它：计划模式是会话级状态。用全局读取器时，会话 A 进入计划模式
// 会拦住会话 B 的写操作——多会话并行后这是必然的误拦。
func (s *Service) SetPlanModeProviderFor(fn func(sessionID string) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.planModeFor = fn
}

// Check 按「硬禁用 → Plan 闸门 → 工具强制交互 → 会话授权 → 用户规则 → 档位策略」判定。
//
// Plan 闸门只看三件事：调用方显式要求（req.PlanMode）、注入的计划状态读取器
// （s.planMode → plan.Controller）、以及任务级计划开关（若配置了）。
// **不读 mode**：plan 已从档位中拆出，否则批准方案后闸门仍会生效。
func (s *Service) Check(ctx context.Context, req Request) (Decision, error) {
	s.mu.RLock()
	mode := s.mode
	if req.SessionID != "" && s.sessionModes != nil {
		if sm, ok := s.sessionModes[req.SessionID]; ok && sm != "" {
			mode = sm
		}
	}
	disallowed := s.disallowed[req.ToolName]
	sessionAllowed := s.sessionAllow[scopeKey(req)]
	granted := s.grantedTools[grantKey(req.SessionID, req.ToolName)]
	planModeFn := s.planMode
	planModeForFn := s.planModeFor
	denyRule, denyOK := matchRule(s.deny, req)
	askRule, askOK := matchRule(s.ask, req)
	allowRule, allowOK := matchRule(s.allow, req)
	s.mu.RUnlock()

	mode = stricterMode(mode, req.ModeOverride)

	// 按会话优先：有身份时看该会话自己的计划状态，避免 A 的计划模式拦住 B。
	planMode := req.PlanMode
	if !planMode {
		if planModeForFn != nil && req.SessionID != "" {
			planMode = planModeForFn(req.SessionID)
		} else if planModeFn != nil {
			planMode = planModeFn()
		}
	}

	risk := s.risk(req.ToolName, req.Input)

	// 1. 硬禁用：配置禁用清单永远拒绝，不受模式影响。
	if disallowed {
		return Decision{Kind: Deny, Reason: fmt.Sprintf("tool %q is disabled by configuration", req.ToolName)}, nil
	}
	// 破坏性命令按档位分流：自主模式把它并入「白名单外 → 询问用户」通道，
	// 不再直接拒绝——用户连审批弹窗都看不到就被拒，是自主模式最大的痛点；
	// 其余档位保持硬拒绝：yolo 承诺不再打扰用户（无法询问），
	// build/edit 的「先确认」面向普通变更，不给破坏性操作留放行通道。
	if risk == RiskDestructive && mode != ModeGuarded {
		return Decision{Kind: Deny, Reason: "command is classified as destructive and is always denied"}, nil
	}

	// 2. Plan 闸门：只读与白名单工具放行，其余一律拒绝（优先于 YOLO）。
	if planMode {
		if allowedInPlan(req, risk) {
			return Decision{Kind: Allow, Reason: "allowed in plan mode (read-only)"}, nil
		}
		return Decision{Kind: Deny, Reason: "plan mode only allows read-only tools; call ExitPlanMode to submit the plan"}, nil
	}

	// 3. 工具本身要求用户确认：任何模式都不能静默放行。
	if req.Meta.RequiresUserInteraction {
		return Decision{Kind: Ask, Reason: "tool requires user interaction"}, nil
	}

	// 4. 会话级 always-allow（用户上一次选择「本会话始终允许」）。
	if sessionAllowed {
		return Decision{Kind: Allow, Reason: "always allowed in this session"}, nil
	}

	// 5. 用户规则：deny > granted > ask > allow。
	if denyOK {
		return Decision{Kind: Deny, Reason: ruleReason("denied by rule", denyRule)}, nil
	}
	if granted {
		return Decision{Kind: Allow, Reason: "granted by approved plan"}, nil
	}
	if askOK {
		return Decision{Kind: Ask, Reason: ruleReason("user rule requires approval", askRule)}, nil
	}
	if allowOK {
		return Decision{Kind: Allow, Reason: ruleReason("allowed by rule", allowRule)}, nil
	}

	// 6. 档位策略。plan 不在这里——它是独立开关，只在第 2 步的闸门生效。
	switch mode {
	case ModeYolo:
		return Decision{Kind: Allow, Reason: "yolo mode"}, nil

	case ModeGuarded:
		// 自主模式承诺「在有风险时询问」：只读白名单自动放行，白名单外的
		// 一律弹审批让用户决定——既不静默放行（write/edit/MCP 此前直接放行），
		// 也不直接拒绝（破坏性命令此前连弹窗都没有就拒了）。
		if isReadOnlyRequest(req, risk) {
			return Decision{Kind: Allow, Reason: "guarded mode allows read-only operations"}, nil
		}
		return Decision{Kind: Ask, Reason: "guarded mode requires confirmation outside the read-only allowlist"}, nil

	case ModeBuild:
		if req.Meta.ReadOnly {
			return Decision{Kind: Allow, Reason: "build mode allows read-only operations"}, nil
		}
		// 只有 bash 的 Normal 才代表「AST 判定为只读」；其它工具的 Normal 不代表无副作用。
		if req.ToolName == "bash" && risk == RiskNormal {
			return Decision{Kind: Allow, Reason: "build mode allows read-only bash commands"}, nil
		}
		return Decision{Kind: Ask, Reason: "build mode requires confirmation before changes"}, nil

	case ModeEdit:
		if req.Meta.ReadOnly {
			return Decision{Kind: Allow, Reason: "edit mode allows read-only operations"}, nil
		}
		if req.ToolName == "bash" && risk == RiskNormal {
			return Decision{Kind: Allow, Reason: "edit mode allows read-only bash commands"}, nil
		}
		if isFileMutation(req.ToolName) {
			return Decision{Kind: Allow, Reason: "edit mode allows file edits"}, nil
		}
		return Decision{Kind: Ask, Reason: "edit mode requires confirmation for non-file operations"}, nil

	default:
		return Decision{Kind: Deny, Reason: "unknown permission mode; denied by default"}, nil
	}
}

// stricterMode 返回 base 与 override 中更严格的一个；override 为空时原样返回 base。
//
// 严格程度：yolo < edit < build < guarded。guarded 连文件修改都要确认，
// build 对所有非只读调用都要确认，edit 静默放行文件修改，yolo 全部放行。
func stricterMode(base Mode, override *Mode) Mode {
	if override == nil || *override == "" {
		return base
	}
	if modeStrictness(*override) > modeStrictness(base) {
		return ParseMode(string(*override))
	}
	return base
}

func modeStrictness(m Mode) int {
	switch ParseMode(string(m)) {
	case ModeYolo:
		return 0
	case ModeEdit:
		return 1
	case ModeBuild:
		return 2
	case ModeGuarded:
		return 3
	default:
		return 3
	}
}

// Remember 记录「本会话始终允许」。只对 Allow + ScopeSession 生效。
func (s *Service) Remember(req Request, d Decision) {
	if d.Kind != Allow || d.Scope != ScopeSession {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessionAllow[scopeKey(req)] = true
}

// GrantTools 记录方案批准后允许的工具（会话级，大小写不敏感）。
//
// 无会话维度，等价于 GrantToolsFor("", tools)：用于 CLI 等无会话归属的场景。
func (s *Service) GrantTools(list []string) {
	s.GrantToolsFor("", list)
}

// GrantToolsFor 记录指定会话方案批准后允许的工具。
//
// 按会话隔离的理由同 sessionAllow：并行的两个会话各自批准自己的方案，
// 不能互相放行对方的工具。
// 授权随 seat 生命周期（不落盘、不跨进程）由调用方保证——这里只负责按键存储。
func (s *Service) GrantToolsFor(sessionID string, list []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range list {
		t = strings.ToLower(strings.TrimSpace(t))
		if t == "" || t == "*" {
			continue
		}
		s.grantedTools[grantKey(sessionID, t)] = true
	}
}

// grantKey 是 grantedTools 的键：有会话归属时带上会话维度。
// 无会话归属时与改造前的纯工具名键一致。
func grantKey(sessionID, tool string) string {
	tool = strings.ToLower(strings.TrimSpace(tool))
	if sessionID == "" {
		return tool
	}
	return sessionID + "\x00" + tool
}

// RevokeSession 丢弃某会话的全部会话级授权（always-allow + 方案批准的工具）。
//
// 会话关闭 / seat 回收时调用。授权语义是「本次会话本次运行」，
// 不落盘、不跨 seat、不跨进程——回收动作必须真实清表，
// 否则 id 复用（同一 workspace 重建会话）会继承旧授权。
func (s *Service) RevokeSession(sessionID string) {
	if sessionID == "" {
		return
	}
	prefix := sessionID + "\x00"
	s.mu.Lock()
	defer s.mu.Unlock()
	for k := range s.sessionAllow {
		if strings.HasPrefix(k, prefix) {
			delete(s.sessionAllow, k)
		}
	}
	for k := range s.grantedTools {
		if strings.HasPrefix(k, prefix) {
			delete(s.grantedTools, k)
		}
	}
	if s.sessionModes != nil {
		delete(s.sessionModes, sessionID)
	}
}

// isReadOnlyRequest 判断调用是否落在「只读白名单」内：工具自身声明只读，
// 或 bash 经 AST 判定为纯只读命令（bash 元数据恒为 ReadOnly=false，必须看风险分级，
// 与 build/edit/plan 闸门保持同一口径）。
func isReadOnlyRequest(req Request, risk Risk) bool {
	if req.Meta.ReadOnly {
		return true
	}
	return req.ToolName == "bash" && risk == RiskNormal
}

// allowedInPlan 判断 Plan 模式下是否放行：只读白名单 + 计划工具。
// 计划/提问工具单列：它们在只读之外也没有副作用（ExitPlanMode 自身的阻塞审批在工具内部完成）。
func allowedInPlan(req Request, risk Risk) bool {
	return isReadOnlyRequest(req, risk) || planGateAllowlist[req.ToolName]
}

func isFileMutation(tool string) bool {
	switch tool {
	case "write", "edit":
		return true
	default:
		return false
	}
}

func ruleReason(prefix string, r Rule) string {
	if r.Tool == "" {
		return prefix
	}
	if r.Pattern == "" {
		return fmt.Sprintf("%s: %s", prefix, r.Tool)
	}
	return fmt.Sprintf("%s: %s %q", prefix, r.Tool, r.Pattern)
}

func matchRule(rules []Rule, req Request) (Rule, bool) {
	for _, r := range rules {
		if ruleMatches(r, req) {
			return r, true
		}
	}
	return Rule{}, false
}

func ruleMatches(r Rule, req Request) bool {
	if r.Tool != "" && r.Tool != "*" && r.Tool != req.ToolName {
		return false
	}
	if r.Pattern == "" {
		return true
	}
	if req.ToolName == "bash" {
		var in struct {
			Command string `json:"command"`
		}
		_ = json.Unmarshal(req.Input, &in)
		return strings.HasPrefix(strings.TrimSpace(in.Command), r.Pattern)
	}
	var in struct {
		FilePath string `json:"file_path"`
	}
	_ = json.Unmarshal(req.Input, &in)
	if in.FilePath == "" {
		return true
	}
	ok, err := filepath.Match(r.Pattern, in.FilePath)
	return err == nil && ok
}

// scopeKey 生成 always-allow 的匹配键：bash 精确到命令，文件工具精确到路径，
// 其它工具按工具名。用精确键避免「允许一次 write」意外放行其它文件。
//
// 有会话归属时把 SessionID 作为键前缀：授权必须按会话隔离，
// 否则同进程多会话时 A 会话的「本会话始终允许」会放行 B 会话的同一条命令。
// 无会话归属（空 SessionID）时保持改造前的键，历史行为不变。
func scopeKey(req Request) string {
	inner := scopeKeyWithoutSession(req)
	if req.SessionID == "" {
		return inner
	}
	return req.SessionID + "\x00" + inner
}

// scopeKeyWithoutSession 是「工具 + 参数」维度的键，与改造前完全一致。
func scopeKeyWithoutSession(req Request) string {
	switch req.ToolName {
	case "bash":
		var in struct {
			Command string `json:"command"`
		}
		_ = json.Unmarshal(req.Input, &in)
		return req.ToolName + "\x00" + strings.TrimSpace(in.Command)
	case "read", "write", "edit":
		var in struct {
			FilePath string `json:"file_path"`
		}
		_ = json.Unmarshal(req.Input, &in)
		return req.ToolName + "\x00" + filepath.Clean(in.FilePath)
	default:
		return req.ToolName
	}
}
