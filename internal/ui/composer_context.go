package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/composer"
	"liyp.cc/cofellow/internal/tools/search"
)

// SkillItem 是 / 菜单使用的技能快照，避免 UI 持有 skills.Registry 指针。
type SkillItem struct {
	Name        string
	Description string
	Path        string
	Content     string
	// Source 是技能来源（project-cofellow/project-agents/user-cofellow/user-agents/plugin…），
	// 设置页用它显示来源标签与过滤作用域。
	Source string
	// Disabled 表示技能被持久化关闭；零值 false = 启用，避免所有旧调用方
	// （测试、预览、外部快照）构造 SkillItem 时必须显式写 Enabled:true。
	Disabled bool
	// PluginName 是技能的来源插件名；空串表示用户/工作区直装技能。
	// 设置页据此把技能按插件分组（与原版 skill.scope=plugin 的分组同构）。
	PluginName string
}

// slashCandidate 同时承载内置命令、插件命令与技能，菜单按类型分组展示。
type slashCandidate struct {
	Name        string
	Description string
	Path        string
	Content     string
	IsSkill     bool
	// IsPluginCommand 表示这是插件提供的斜杠命令（commands/*.md 投影）。
	// 选中时插入命令名，发送时由 resolveSlashPrompt 展开成提示词模板。
	IsPluginCommand bool
	// AppCommand 表示这是输入框本地操作（/new、/settings…），选中即执行，
	// 不插入文本也不发送，对齐原版 app command 的语义。
	AppCommand bool
	// Prompt 是插件命令的正文模板（展开 $ARGUMENTS 后发给模型）。
	Prompt string
}

// builtinSlashCommands 是 Composer 内置命令。执行动作在 resolveSlashPrompt 里分发。
var builtinSlashCommands = []slashCandidate{
	{Name: "new", Description: "新建任务", AppCommand: true},
	{Name: "model", Description: "切换模型与思考档位", AppCommand: true},
	{Name: "settings", Description: "打开设置", AppCommand: true},
	{Name: "skills", Description: "查看已加载技能", AppCommand: true},
	{Name: "stop", Description: "停止当前响应", AppCommand: true},
	// /clear 与 /compact 对齐 Cindy：原地处理当前会话上下文，不新建、不切会话。
	{Name: "clear", Description: "清空当前会话上下文（原地，不新建任务）", AppCommand: true},
	{Name: "compact", Description: "手动压缩当前会话上下文", AppCommand: true},
	// /side 与 /btw 是等价的辅助侧栏对话入口（适配不同输入习惯）。
	// 带参数时（`/side 问题`）直接在新辅助对话里提这个问；裸命令只打开空 tab。
	{Name: "side", Description: "开一段辅助对话（继承当前历史）", AppCommand: true},
	{Name: "btw", Description: "顺便问一嘴（同 /side）", AppCommand: true},
}

// slashMenuMaxVisible 是 `/` 面板每个分组（命令、技能）最多展示的候选条数。
//
// 原来硬截断为 6 条：内置命令就占 5 条，装任何插件或技能后最多只剩 1 条可见，
// 用户看不到自己装了什么。现在按「面板可见高度」限制并用滚动承载更多条目，
// 数字本身只作为一次渲染的安全上限（候选再多也不至于把整帧撑爆）。
const slashMenuMaxVisible = 24

// slashMenuMaxHeight 是 `/` 面板列表的可视高度上限：约 6 行候选，超出后滚动。
// 行高 30（单行：命令名 + 说明同行），行距 1；再高就会盖住空态问候语。
const slashMenuMaxHeight float32 = 30*6 + 5

// slashCandidates 返回过滤后的命令与技能。
//
// 顺序：内置命令 → 插件命令 → 技能。三类都有独立的能力来源
// （内置硬编码、plugin.ProjectedCommand、skills.Registry），不交叉去重：
// 插件命令统一带 `<plugin>:` 前缀，天然不会与技能重名。
func (app *ChatApp) slashCandidates() []slashCandidate {
	return app.slashCandidatesFor(app.SlashMenuQuery, false)
}

// skillCandidates 是 `$` / `¥` / `￥` 面板的候选：只列已启用技能，不混入命令。
func (app *ChatApp) skillCandidates() []slashCandidate {
	return app.slashCandidatesFor(app.SkillMenuQuery, true)
}

func (app *ChatApp) slashCandidatesFor(query string, skillsOnly bool) []slashCandidate {
	q := strings.TrimSpace(query)
	match := func(c slashCandidate) bool {
		_, ok := scoreSlashCandidate(c, q)
		return ok
	}

	commands := make([]slashCandidate, 0, len(builtinSlashCommands)+len(app.cachedPluginCommands))
	if !skillsOnly {
		// 伙伴主会话里 /new 会绕开 send_to_session 的归属与 ReportToBuddy 回报链，
		// 菜单不展示；执行入口仍会再拦一次（手输/快捷键）。
		hideNew := app.currentSessionIsBuddyCanonical()
		for _, cmd := range builtinSlashCommands {
			if hideNew && cmd.Name == "new" {
				continue
			}
			if match(cmd) {
				commands = append(commands, cmd)
			}
		}
		for _, cmd := range app.pluginSlashCatalog() {
			if match(cmd) {
				commands = append(commands, cmd)
			}
		}
		if len(commands) > slashMenuMaxVisible {
			commands = commands[:slashMenuMaxVisible]
		}
	}

	skills := make([]slashCandidate, 0, 16)
	if app.SkillCatalog != nil {
		for _, s := range app.SkillCatalog() {
			if s.Disabled {
				continue
			}
			candidate := slashCandidate{
				Name:        s.Name,
				Description: s.Description,
				Path:        s.Path,
				Content:     s.Content,
				IsSkill:     true,
			}
			if match(candidate) {
				skills = append(skills, candidate)
			}
		}
	}
	if len(skills) > slashMenuMaxVisible {
		skills = skills[:slashMenuMaxVisible]
	}

	out := make([]slashCandidate, 0, len(commands)+len(skills))
	out = append(out, commands...)
	out = append(out, skills...)
	return out
}

// pluginSlashCatalog 把宿主注入的插件命令快照转成候选，并缓存到本次技能缓存周期内。
//
// 缓存理由：slashCandidates 在每次输入 `/` 的每一帧都会被调用，宿主回调会做目录扫描
// （LoadPluginCommands 会读文件）。缓存与 skillsCache 一起由 InvalidateSkillsCache 失效，
// 因此插件安装/启停后调用一次 InvalidateSkillsCache 即可看到新命令。
func (app *ChatApp) pluginSlashCatalog() []slashCandidate {
	if app.PluginCommandCatalog == nil {
		return nil
	}
	if app.cachedPluginCommands != nil {
		return app.cachedPluginCommands
	}
	cmds := app.PluginCommandCatalog()
	if len(cmds) == 0 {
		// 空结果也缓存，避免每帧重复调用宿主回调。
		app.cachedPluginCommands = []slashCandidate{}
		return nil
	}
	out := make([]slashCandidate, 0, len(cmds))
	for _, c := range cmds {
		name := c.FullName
		if name == "" {
			name = c.Name
		}
		desc := c.Description
		if desc == "" {
			desc = "插件命令"
		}
		out = append(out, slashCandidate{
			Name:            name,
			Description:     desc,
			Path:            c.Path,
			Content:         c.Prompt,
			Prompt:          c.Prompt,
			IsPluginCommand: true,
		})
	}
	app.cachedPluginCommands = out
	return out
}

// composerWorkspaceRoot 返回 Composer 当前应绑定的工作区：
// 草稿态优先用 DraftWorkspacePath（「在项目 X 下新建任务」），否则回落到当前会话。
func (app *ChatApp) composerWorkspaceRoot() string {
	if app.Draft && strings.TrimSpace(app.DraftWorkspacePath) != "" {
		return app.DraftWorkspacePath
	}
	return app.resolveCurrentWorkspaceRoot()
}

// mentionCandidate 是 @ 菜单的一条文件或文件夹候选。
// 文件夹在插入时补末尾 "/"，发送侧把它当引用而非附件读取。
type mentionCandidate struct {
	Path  string
	IsDir bool
}

// mentionMenuMaxVisible 是 @ 面板一次最多展示的候选条数。
// 面板本身限高并可滚动，这里只是防止超大仓库把整帧撑爆。
const mentionMenuMaxVisible = 20

// mentionCandidates 返回 @ 菜单的文件/文件夹候选，带 3 秒工作区缓存。
func (app *ChatApp) mentionCandidates() []mentionCandidate {
	root := app.composerWorkspaceRoot()
	now := time.Now()
	if app.mentionCache == nil || app.mentionCacheRoot != root || now.Sub(app.mentionCacheAt) > 3*time.Second {
		entries := search.ListWorkspaceEntries(root, search.DefaultFileListLimit)
		if entries == nil {
			// 空工作区也要缓存成非 nil，否则每帧都会重新遍历目录。
			entries = []search.WorkspaceEntry{}
		}
		app.mentionCache = entries
		app.mentionCacheRoot = root
		app.mentionCacheAt = now
	}
	entries := search.FilterWorkspaceEntries(app.mentionCache, app.MentionMenuQuery, mentionMenuMaxVisible)
	out := make([]mentionCandidate, 0, len(entries))
	for _, entry := range entries {
		out = append(out, mentionCandidate{Path: entry.Path, IsDir: entry.IsDir})
	}
	return out
}

// sessionCandidate 是 # 菜单的一条会话引用。
type sessionCandidate struct {
	ID          string
	Title       string
	Description string
}

const sessionMenuMaxVisible = 20

// sessionCandidates 返回 # 菜单的会话候选，按最近更新时间排序。
// 缓存只存最近 2 秒的全量列表，查询过滤仍按当前 query 实时计算。
func (app *ChatApp) sessionCandidates() []sessionCandidate {
	all := app.sessionMentionCandidates()
	q := strings.TrimSpace(app.SessionMenuQuery)
	if strings.TrimSpace(q) == "" {
		if len(all) > sessionMenuMaxVisible {
			return append([]sessionCandidate(nil), all[:sessionMenuMaxVisible]...)
		}
		return append([]sessionCandidate(nil), all...)
	}
	globalQuery := strings.ToLower(q)
	type scored struct {
		candidate sessionCandidate
		score     int
	}
	matches := make([]scored, 0, len(all))
	for _, c := range all {
		score, ok := scoreSessionCandidate(c, globalQuery)
		if !ok {
			continue
		}
		matches = append(matches, scored{candidate: c, score: score})
	}
	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score < matches[j].score
		}
		return matches[i].candidate.Title < matches[j].candidate.Title
	})
	if len(matches) > sessionMenuMaxVisible {
		matches = matches[:sessionMenuMaxVisible]
	}
	out := make([]sessionCandidate, len(matches))
	for i, m := range matches {
		out[i] = m.candidate
	}
	return out
}

func (app *ChatApp) sessionMentionCandidates() []sessionCandidate {
	now := time.Now()
	if app.sessionMentionCache != nil && now.Sub(app.sessionMentionCacheAt) < 2*time.Second {
		return app.sessionMentionCache
	}
	app.sessionMentionCacheAt = now
	if app.SessionStore == nil {
		// 空结果也缓存成非 nil，避免每帧重复进入这里。
		app.sessionMentionCache = []sessionCandidate{}
		return nil
	}
	metas, err := app.SessionStore.ListSessions()
	if err != nil {
		app.sessionMentionCache = nil
		return nil
	}
	sort.SliceStable(metas, func(i, j int) bool {
		return metas[i].UpdatedAt.After(metas[j].UpdatedAt)
	})
	out := make([]sessionCandidate, 0, sessionMenuMaxVisible)
	for _, meta := range metas {
		if app.CurrentSession != nil && meta.ID == app.CurrentSession.ID {
			continue
		}
		title := strings.TrimSpace(meta.Title)
		if title == "" {
			title = "未命名任务"
		} else {
			title = app.displaySessionTitle(meta)
		}
		description := formatRelativeTime(meta.UpdatedAt)
		if root := strings.TrimRight(meta.WorkspacePath, "/\\"); root != "" {
			if base := filepath.Base(root); base != "" && base != "." {
				description = base + " · " + description
			}
		}
		out = append(out, sessionCandidate{ID: meta.ID, Title: title, Description: description})
		if len(out) >= 50 {
			break
		}
	}
	app.sessionMentionCache = out
	return out
}

func scoreSessionCandidate(c sessionCandidate, query string) (int, bool) {
	if strings.TrimSpace(query) == "" {
		return 0, true
	}
	best := 0
	found := false
	if score, ok := composerTextScore(c.Title, query); ok {
		best = score
		found = true
	}
	if score, ok := composerTextScore(c.Description, query); ok {
		score += 250
		if !found || score < best {
			best = score
			found = true
		}
	}
	if strings.Contains(strings.ToLower(c.ID), strings.ToLower(query)) {
		score := 300
		if !found || score < best {
			best = score
			found = true
		}
	}
	return best, found
}

// activeComposerToken 返回当前活动 token，并在文本未变、光标仍在 token 内时复用快照。
//
// 快照的意义与 ZCode 的 activePromptInputToken 一致：方向键只移动光标，
// 不该让候选面板按光标前缀反复重过滤；光标离开 token 才关闭。
func (app *ChatApp) activeComposerToken() (composerTokenInfo, bool) {
	if snap := app.composerTokenSnap; snap != nil && snap.Input == app.Input {
		if app.composerCaret > snap.Start && app.composerCaret <= snap.Caret {
			return composerTokenInfo{
				Kind:  snap.Kind,
				Query: snap.Query,
				Start: snap.Start,
				Caret: snap.Caret,
			}, true
		}
	}

	tok, ok := composerTokenAt(app.Input, app.composerCaret)
	if !ok {
		app.composerTokenSnap = nil
		return composerTokenInfo{}, false
	}
	app.composerTokenSnap = &composerTokenState{
		Input: app.Input,
		Kind:  tok.Kind,
		Query: tok.Query,
		Start: tok.Start,
		Caret: tok.Caret,
	}
	return tok, true
}

// composerTokens 扫描整段输入，找出所有 @提及 与 /技能 片段。
//
// 边界规则来自 internal/composer，与 activeComposerToken、发送侧
// mentionPaths 共用同一套语义。返回的区间是 rune 下标。
func composerTokens(input string) []composerSpan {
	spans := composer.Spans(input)
	if len(spans) == 0 {
		return nil
	}
	out := make([]composerSpan, 0, len(spans))
	for _, s := range spans {
		out = append(out, composerSpan{Kind: string(s.Kind), Start: s.Start, End: s.End})
	}
	return out
}

// composerSpan 是输入框里一段需要上色的片段（rune 区间）。
type composerSpan struct {
	Kind  string // "mention" 文件提及 / "slash" 命令技能
	Start int
	End   int
}

// composerHighlightRanges 把扫描结果转成 mygo 的 TextRange 列表。
//
// 配色对齐原版 ZCode 的语义分组：文件用链接蓝，命令/技能用紫。
// Weight 600 让它们在一段普通文字里立刻跳出来（图一的效果）。
func composerHighlightRanges(input string, tk *theme.Tokens) []ui.TextRange {
	spans := composerTokens(input)
	if len(spans) == 0 {
		return nil
	}
	ranges := make([]ui.TextRange, 0, len(spans))
	for _, s := range spans {
		ranges = append(ranges, ui.TextRange{
			Start:  s.Start,
			End:    s.End,
			Color:  composerSpanColor(s.Kind, tk),
			Weight: 600,
		})
	}
	return ranges
}

// composerSpanColor 是输入框与消息气泡共用的 token 配色：
// 文件蓝、命令/技能紫、会话青。
func composerSpanColor(kind string, tk *theme.Tokens) ui.Color {
	switch kind {
	case "slash", "skill":
		return tk.Purple
	case "session":
		return tk.Cyan
	default:
		return tk.Blue
	}
}

// composerRichSpans 与 composerHighlightRanges 同源同色，供不支持 TextRange 的
// 文本元素使用（例如用户消息气泡的 ui.RichText）：`@文件` 蓝、`/命令` 与
// `$技能` 紫、`#会话` 青，其余文字不设样式，继承调用方的正文颜色与字号。
func composerRichSpans(input string, tk *theme.Tokens) []ui.Span {
	spans := composerTokens(input)
	if len(spans) == 0 {
		return []ui.Span{{Text: input}}
	}
	runes := []rune(input)
	out := make([]ui.Span, 0, len(spans)+1)
	cursor := 0
	for _, s := range spans {
		if s.Start > cursor {
			out = append(out, ui.Span{Text: string(runes[cursor:s.Start])})
		}
		out = append(out, ui.Span{
			Text:   string(runes[s.Start:s.End]),
			Color:  composerSpanColor(s.Kind, tk),
			Weight: 600,
		})
		cursor = s.End
	}
	if cursor < len(runes) {
		out = append(out, ui.Span{Text: string(runes[cursor:])})
	}
	return out
}

// refreshComposerMenus 根据当前输入与光标刷新菜单开关。每帧渲染前调用。
//
// 规则与 ZCode 对齐：
//   - 只有 trigger:query 签名变化时才重算默认选中项（跨候选取评分最佳）；
//   - Esc 记录的是签名，不是整段输入，换一个 token 仍能重新打开；
//   - 光标在 token 内移动时复用快照，不按光标前缀重新过滤。
func (app *ChatApp) refreshComposerMenus() {
	tok, ok := app.activeComposerToken()
	if !ok {
		app.SlashMenuOpen = false
		app.SkillMenuOpen = false
		app.MentionMenuOpen = false
		app.SessionMenuOpen = false
		app.SlashMenuIndex = 0
		app.SkillMenuIndex = 0
		app.MentionMenuIndex = 0
		app.SessionMenuIndex = 0
		app.menuSignature = ""
		app.menuDismissedSignature = ""
		return
	}

	signature := tok.Kind + ":" + tok.Query
	dismissed := app.menuDismissedSignature != "" && app.menuDismissedSignature == signature
	app.SlashMenuOpen = tok.Kind == "slash" && !dismissed
	app.SkillMenuOpen = tok.Kind == "skill" && !dismissed
	app.MentionMenuOpen = tok.Kind == "mention" && !dismissed
	app.SessionMenuOpen = tok.Kind == "session" && !dismissed
	switch tok.Kind {
	case "slash":
		app.SlashMenuQuery = tok.Query
	case "skill":
		app.SkillMenuQuery = tok.Query
	case "mention":
		app.MentionMenuQuery = tok.Query
	case "session":
		app.SessionMenuQuery = tok.Query
	}

	if signature != app.menuSignature {
		app.menuSignature = signature
		app.SlashMenuIndex = 0
		app.SkillMenuIndex = 0
		app.MentionMenuIndex = 0
		app.SessionMenuIndex = 0
		app.composerMenuReveal = true
		if !dismissed {
			app.setBestComposerMenuIndex(tok.Kind, tok.Query)
		}
	}

	if !dismissed {
		app.clampComposerMenuIndex(tok.Kind)
	}
}

// composerMenuState 返回某个触发面板的 open/index/query 字段地址。
// 四个面板共用导航与关闭逻辑，避免每个面板各写一份状态机。
func (app *ChatApp) composerMenuState(kind string) (open *bool, index *int, query *string) {
	switch kind {
	case "slash":
		return &app.SlashMenuOpen, &app.SlashMenuIndex, &app.SlashMenuQuery
	case "skill":
		return &app.SkillMenuOpen, &app.SkillMenuIndex, &app.SkillMenuQuery
	case "mention":
		return &app.MentionMenuOpen, &app.MentionMenuIndex, &app.MentionMenuQuery
	case "session":
		return &app.SessionMenuOpen, &app.SessionMenuIndex, &app.SessionMenuQuery
	}
	return nil, nil, nil
}

// activeComposerMenuKind 返回当前打开的面板类型；同一时刻最多只有一个。
func (app *ChatApp) activeComposerMenuKind() string {
	switch {
	case app.SlashMenuOpen:
		return "slash"
	case app.SkillMenuOpen:
		return "skill"
	case app.MentionMenuOpen:
		return "mention"
	case app.SessionMenuOpen:
		return "session"
	}
	return ""
}

func (app *ChatApp) composerMenuCount(kind string) int {
	switch kind {
	case "slash":
		return len(app.slashCandidates())
	case "skill":
		return len(app.skillCandidates())
	case "mention":
		return len(app.mentionCandidates())
	case "session":
		return len(app.sessionCandidates())
	}
	return 0
}

func (app *ChatApp) setBestComposerMenuIndex(kind, query string) {
	_, index, _ := app.composerMenuState(kind)
	if index == nil {
		return
	}
	switch kind {
	case "slash":
		*index = bestSlashIndex(app.slashCandidates(), query)
	case "skill":
		*index = bestSlashIndex(app.skillCandidates(), query)
	default:
		*index = 0
	}
}

func (app *ChatApp) clampComposerMenuIndex(kind string) {
	_, index, _ := app.composerMenuState(kind)
	if index == nil {
		return
	}
	n := app.composerMenuCount(kind)
	if n == 0 || *index < 0 {
		*index = 0
	} else if *index >= n {
		*index = n - 1
	}
}

func (app *ChatApp) moveComposerMenu(kind string, delta int, wrap bool) bool {
	_, index, _ := app.composerMenuState(kind)
	if index == nil {
		return false
	}
	n := app.composerMenuCount(kind)
	if n == 0 {
		return false
	}
	next := *index + delta
	if wrap {
		next = (next%n + n) % n
	} else if next < 0 {
		next = 0
	} else if next >= n {
		next = n - 1
	}
	*index = next
	app.composerMenuReveal = true
	return true
}

func (app *ChatApp) applyComposerMenuCandidate(kind string) bool {
	switch kind {
	case "slash":
		return app.applySlashCandidate()
	case "skill":
		return app.applySkillCandidate()
	case "mention":
		return app.applyMentionCandidate()
	case "session":
		return app.applySessionCandidate()
	}
	return false
}

func (app *ChatApp) selectComposerMenuIndex(kind string, index int) bool {
	_, idx, _ := app.composerMenuState(kind)
	if idx == nil {
		return false
	}
	*idx = index
	return app.applyComposerMenuCandidate(kind)
}

// handleComposerKey 统一处理 Composer 的菜单导航与发送键。
//
// 注意：不能在这里使用渲染时捕获的 ui.Element。OnTextKey 回调在 build pass 之外触发，
// 旧 Element 句柄会 panic（element from pass N used in pass N）；文本替换改为直接改
// app.Input，光标位置由 pendingCaret 在下一帧构建 TextArea 时恢复。
func (app *ChatApp) handleComposerKey(k ui.TextKey) bool {
	if kind := app.activeComposerMenuKind(); kind != "" {
		switch k.Key {
		case ui.KeyDown:
			if !app.moveComposerMenu(kind, 1, kind == "mention" || kind == "session") {
				return false
			}
			return true
		case ui.KeyUp:
			if !app.moveComposerMenu(kind, -1, kind == "mention" || kind == "session") {
				return false
			}
			return true
		case ui.KeyTab:
			if app.applyComposerMenuCandidate(kind) {
				return true
			}
		case ui.KeyEnter:
			// Shift+Enter 在菜单里仍然换行，只有裸 Enter 选中候选项。
			if k.Mods&ui.Shift == 0 && app.applyComposerMenuCandidate(kind) {
				return true
			}
		case ui.KeyEscape:
			app.dismissComposerMenus()
			return true
		}
	}

	// 发送键语义由「设置 → 常规 → 消息输入 → 使用 Ctrl+Enter 发送」决定：
	//   - 关闭（默认）：Enter 发送，Shift+Enter 换行；
	//   - 开启：Ctrl/Cmd+Enter 发送，单独 Enter 交给编辑器换行。
	// Shift+Enter 在两种模式下都换行。流式中同样允许提交：
	// submitContent 会按会话入队，不再静默丢弃输入。
	isCmdEnter := k.Key == ui.KeyEnter && (k.Mods&ui.Cmd != 0 || k.Mods&ui.Ctrl != 0)
	isPlainEnter := k.Key == ui.KeyEnter && k.Mods == 0 && !app.CtrlEnterSend
	if isPlainEnter || isCmdEnter {
		text := strings.TrimSpace(k.Text())
		if text != "" {
			k.SetText("")
			if app.isStreamingLocked() {
				app.SubmitSteerOrPrompt(text)
			} else {
				app.SubmitPrompt(text)
			}
			return true
		}
	}
	return false
}

// dismissComposerMenus 按当前 trigger:query 签名记住这次关闭，Esc 与外部点击共用。
// 换成另一个 token 或修改 query 后签名变化，菜单可以重新打开。
func (app *ChatApp) dismissComposerMenus() {
	if app.menuSignature != "" {
		app.menuDismissedSignature = app.menuSignature
	}
	app.SlashMenuOpen = false
	app.SkillMenuOpen = false
	app.MentionMenuOpen = false
	app.SessionMenuOpen = false
	app.SlashMenuIndex = 0
	app.SkillMenuIndex = 0
	app.MentionMenuIndex = 0
	app.SessionMenuIndex = 0
	app.composerMenuReveal = false
}

func (app *ChatApp) applySlashCandidate() bool {
	cands := app.slashCandidates()
	if len(cands) == 0 {
		return false
	}
	idx := app.SlashMenuIndex
	if idx < 0 || idx >= len(cands) {
		idx = 0
	}
	candidate := cands[idx]
	if candidate.AppCommand {
		// app command 选中即执行：先从输入里移除 /xxx，再跑本地动作。
		// 不插入 mention、不发送模型请求，对齐原版 SlashCommandPlugin 的 appCommands 分支。
		app.replaceActiveToken("slash", "", candidate.Name)
		// 不把焦点抢回主输入框：/side 等动作会打开辅助对话并自行聚焦，
		// 主输入框若在下一帧 Focus() 会把焦点夺回来。
		app.pendingCaretSet = false
		app.menuDismissedSignature = ""
		app.SlashMenuOpen = false
		app.resolveSlashPrompt("/" + candidate.Name)
		return true
	}
	app.replaceActiveToken("slash", "/"+candidate.Name+" ", candidate.Name)
	app.menuDismissedSignature = ""
	app.SlashMenuOpen = false
	return true
}

func (app *ChatApp) applySkillCandidate() bool {
	cands := app.skillCandidates()
	if len(cands) == 0 {
		return false
	}
	idx := app.SkillMenuIndex
	if idx < 0 || idx >= len(cands) {
		idx = 0
	}
	candidate := cands[idx]
	// 统一插入 ASCII $，即使触发时敲的是 ¥ / ￥；发送侧会把 $name 展开成技能正文。
	app.replaceActiveToken("skill", "$"+candidate.Name+" ", candidate.Name)
	app.menuDismissedSignature = ""
	app.SkillMenuOpen = false
	return true
}

func (app *ChatApp) applyMentionCandidate() bool {
	cands := app.mentionCandidates()
	if len(cands) == 0 {
		return false
	}
	idx := app.MentionMenuIndex
	if idx < 0 || idx >= len(cands) {
		idx = 0
	}
	candidate := cands[idx]
	value := candidate.Path
	if candidate.IsDir && !strings.HasSuffix(value, "/") {
		value += "/"
	}
	app.replaceActiveToken("mention", "@"+value+" ", candidate.Path)
	app.menuDismissedSignature = ""
	app.MentionMenuOpen = false
	return true
}

func (app *ChatApp) applySessionCandidate() bool {
	cands := app.sessionCandidates()
	if len(cands) == 0 {
		return false
	}
	idx := app.SessionMenuIndex
	if idx < 0 || idx >= len(cands) {
		idx = 0
	}
	candidate := cands[idx]
	app.replaceActiveToken("session", "#"+candidate.ID+" ", candidate.ID)
	app.menuDismissedSignature = ""
	app.SessionMenuOpen = false
	return true
}

// replaceActiveToken 按活动 token 与候选值替换当前补全片段。
//
// 替换范围不是「触发符到下一个空白」：空 query 只替换触发符本身，
// 非空 query 只额外吃掉候选值尚未输入且能对上的后缀。这样在已有文字前
// 敲 / 或 @ 时不会把后面的正文一起删掉。
func (app *ChatApp) replaceActiveToken(kind, replacement, candidate string) {
	tok, ok := app.activeComposerToken()
	if !ok || tok.Kind != kind {
		return
	}

	runes := []rune(app.Input)
	start := tok.Start
	if start < 0 || start >= len(runes) {
		return
	}
	base := tok.Caret
	if base < start+1 {
		base = start + 1
	}
	if base > len(runes) {
		base = len(runes)
	}
	tail := composerTokenTailLength(kind, tok.Query, string(runes[base:]), candidate)
	end := base + tail
	if end > len(runes) {
		end = len(runes)
	}
	app.replaceComposerToken(start, end, replacement)
}

// replaceComposerToken 用直接改写 app.Input 的方式替换光标 token。
// TextArea 绑定的字符串会在下一帧同步到编辑器，pendingCaret 用来恢复光标。
func (app *ChatApp) replaceComposerToken(start, end int, replacement string) {
	runes := []rune(app.Input)
	if start < 0 {
		start = 0
	}
	if end > len(runes) {
		end = len(runes)
	}
	if start > end {
		start = end
	}
	out := make([]rune, 0, len(runes)-(end-start)+len([]rune(replacement)))
	out = append(out, runes[:start]...)
	out = append(out, []rune(replacement)...)
	out = append(out, runes[end:]...)
	app.Input = string(out)
	app.composerCaret = start + len([]rune(replacement))
	app.pendingCaret = app.composerCaret
	app.pendingCaretSet = true
	// 输入已经变化，下一帧必须按新文本重新提取 token，不能复用旧快照。
	app.composerTokenSnap = nil
}

// resolveSlashPrompt 处理内置命令、技能与插件命令展开。
// `/` 走命令/技能/插件命令三级；`$`、`¥`、`￥` 只解析技能。
// handled=true 且 expanded="" 表示纯命令，不需要发模型请求。
func (app *ChatApp) resolveSlashPrompt(prompt string) (handled bool, expanded string) {
	fields := strings.Fields(prompt)
	if len(fields) == 0 {
		return false, ""
	}
	first := fields[0]
	triggerRunes := []rune(first)
	if len(triggerRunes) == 0 {
		return false, ""
	}
	trigger := triggerRunes[0]
	switch trigger {
	case '/', '$', '¥', '￥':
	default:
		return false, ""
	}
	name := strings.TrimLeft(first, "/$¥￥")
	if name == "" {
		return false, ""
	}
	// 输入可能带前导空白：先 trim 再剥第一个 field，否则 args 会把命令本身也算进去。
	args := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(prompt), first))

	if trigger == '/' {
		switch strings.ToLower(name) {
		case "new":
			// 伙伴主会话的任务必须由伙伴用 send_to_session 开，才会带归属、
			// link 与 ReportToBuddy 回报；/new 走普通 NewTask 会绕开这套语义。
			if app.automationIsAssistantSession() {
				app.StatusMessage = "伙伴对话不支持直接新建任务"
				app.toast(feedback.ToastWarning, "伙伴对话不能直接新建任务",
					"让伙伴在对应项目里开任务，或回到任务列表新建")
				return true, ""
			}
			app.NewTask()
			return true, ""
		case "model":
			app.ModelMenuOpen = true
			return true, ""
		case "settings":
			app.OpenSettings(SettingsSectionGeneral)
			return true, ""
		case "skills":
			app.OpenSettings(SettingsSectionSkill)
			return true, ""
		case "stop":
			app.StopCurrentTurn()
			return true, ""
		case "clear":
			app.ClearCurrentSession()
			return true, ""
		case "compact":
			app.CompactCurrentSession()
			return true, ""
		case "side", "btw":
			// 辅助侧栏对话：裸命令只开空 tab；带文字参数时在同一路径创建并立即发送。
			tab := app.OpenSideChatTab()
			if tab == nil {
				return true, ""
			}
			if args != "" {
				app.SubmitSideChatPrompt(tab, args)
			}
			return true, ""
		}
	}

	if app.SkillCatalog != nil {
		for _, s := range app.SkillCatalog() {
			if !strings.EqualFold(s.Name, name) {
				continue
			}
			if s.Disabled {
				app.StatusMessage = fmt.Sprintf("技能 %q 已停用，请在设置 → 技能 中启用", s.Name)
				app.toast(feedback.ToastWarning, "技能已停用", s.Name)
				return true, ""
			}
			// 与 CLI 保持同一模板，保证桌面端与终端行为一致。
			return true, fmt.Sprintf("Load and execute skill %q (path: %s).\nArguments: %s\n\nInstructions:\n%s",
				s.Name, s.Path, args, s.Content)
		}
	}

	// `$` / ¥ / ￥ 只找技能；找不到就按普通文本发送，不能误当插件命令执行。
	if trigger != '/' {
		return false, ""
	}

	// 插件命令：`<plugin>:<command>`。用完整名精确匹配，避免把 `/ralph-loop`
	// 错配成另一个插件的同名命令。
	for _, cmd := range app.pluginSlashCatalog() {
		if !strings.EqualFold(cmd.Name, name) {
			continue
		}
		prompt := cmd.Prompt
		args = strings.TrimSpace(args)
		if strings.Contains(prompt, "$ARGUMENTS") {
			prompt = strings.ReplaceAll(prompt, "$ARGUMENTS", args)
		} else if args != "" {
			prompt = prompt + "\n\nArguments: " + args
		}
		if strings.TrimSpace(prompt) == "" {
			prompt = "Run the plugin command /" + cmd.Name + "."
		}
		return true, prompt
	}
	return false, ""
}

// ---------------------------------------------------------------
// 附件操作
// ---------------------------------------------------------------

// addAttachmentPaths 读取并追加附件；超限/失败静默忽略，最多保留上限数量。
// 返回真正读取成功的文件数（去重后没增加附件也算成功），粘贴路径据此决定
// 是否吞掉这次输入。
func (app *ChatApp) addAttachmentPaths(paths []string) int {
	app.mu.Lock()
	defer app.mu.Unlock()
	var loaded []*Attachment
	for _, p := range paths {
		if len(app.PendingAttachments)+len(loaded) >= maxAttachmentCount {
			break
		}
		a, err := loadAttachment(p)
		if err == nil {
			loaded = append(loaded, a)
		}
	}
	app.PendingAttachments = mergeAttachments(app.PendingAttachments, loaded)
	if len(loaded) > 0 {
		app.StatusMessage = fmt.Sprintf("已添加 %d 个附件", len(loaded))
	}
	return len(loaded)
}

// addPastedImage 把剪贴板图片加入附件。
func (app *ChatApp) addPastedImage(data []byte) {
	a, err := loadPastedImage(data)
	if err != nil {
		app.mu.Lock()
		app.StatusMessage = "剪贴板中没有可用图片"
		app.mu.Unlock()
		return
	}
	app.mu.Lock()
	defer app.mu.Unlock()
	app.PendingAttachments = mergeAttachments(app.PendingAttachments, []*Attachment{a})
	app.StatusMessage = "已粘贴剪贴板图片"
}

// removePendingAttachment 删除一个待发送附件。
func (app *ChatApp) removePendingAttachment(id string) {
	app.mu.Lock()
	defer app.mu.Unlock()
	app.PendingAttachments = removeAttachment(app.PendingAttachments, id)
}

// clearPendingAttachments 清空待发送附件。
func (app *ChatApp) clearPendingAttachments() {
	app.mu.Lock()
	defer app.mu.Unlock()
	app.PendingAttachments = nil
	delete(app.AttachmentDrafts, app.currentDraftKeyLocked())
}

// takePendingAttachments 取出并清空当前附件（提交时调用）。
func (app *ChatApp) takePendingAttachments() []*Attachment {
	app.mu.Lock()
	defer app.mu.Unlock()
	out := app.PendingAttachments
	app.PendingAttachments = nil
	delete(app.AttachmentDrafts, app.currentDraftKeyLocked())
	return out
}

// stashAttachmentsLocked 随会话草稿暂存附件。调用方需持有 app.mu。
func (app *ChatApp) stashAttachmentsLocked() {
	if app.AttachmentDrafts == nil {
		app.AttachmentDrafts = make(map[string][]*Attachment)
	}
	key := app.currentDraftKeyLocked()
	if len(app.PendingAttachments) == 0 {
		delete(app.AttachmentDrafts, key)
		return
	}
	app.AttachmentDrafts[key] = append([]*Attachment(nil), app.PendingAttachments...)
}

// restoreAttachmentsLocked 恢复当前会话的附件草稿。调用方需持有 app.mu。
func (app *ChatApp) restoreAttachmentsLocked() {
	if app.AttachmentDrafts == nil {
		app.PendingAttachments = nil
		return
	}
	app.PendingAttachments = append([]*Attachment(nil), app.AttachmentDrafts[app.currentDraftKeyLocked()]...)
}

// ---------------------------------------------------------------
// Composer 附件 / 队列 / 菜单渲染
// ---------------------------------------------------------------

// renderAttachmentRow 渲染待发送附件 chip。
//
// 图片 chip 只显示缩略图与大小，不显示文件名：截图/剪贴板粘贴出来的名字
// （clipboard.png 或用户原始的超长文件名）对识别内容没有帮助，却会把 chip
// 拉得很宽。缩略图本身就是预览入口——此前图片 chip 完全不可点，粘贴的截图
// 只能等发送后才能放大，属于实现缺失。
// 文本/二进制仍显示文件名与大小：没有缩略图时，名字是唯一的识别信息。
func (app *ChatApp) renderAttachmentRow(c *ui.Context, tk *theme.Tokens) {
	app.mu.Lock()
	items := append([]*Attachment(nil), app.PendingAttachments...)
	app.mu.Unlock()
	if len(items) == 0 {
		return
	}

	ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
		for _, a := range items {
			att := a
			chip := ui.ButtonBase(c).Height(40).Padding(4, 6).Radius(tk.BorderRadius).
				Background(tk.FillTertiary).AlignItems(ui.Center).Cursor(ui.CursorDefault).
				Label("attachment:" + att.Name)
			chip.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					if bmp := att.thumbnail(); bmp != nil {
						// 缩略图本身是按钮：点击打开预览弹窗。用 ButtonBase 而不是
						// 给 Image 挂回调，保证键盘焦点与可点击语义一致。
						thumb := ui.ButtonBase(c).Size(32, 32).Radius(tk.BorderRadiusSM).
							Cursor(ui.CursorPointer).Label("预览图片 " + att.Name)
						thumb.Children(func() {
							ui.Image(c, bmp).Size(32, 32).Radius(tk.BorderRadiusSM)
						})
						if thumb.Clicked() {
							app.openImagePreview(att)
						}
						display.Text(c, attachmentDisplaySize(att.Size), display.TextProps{
							Type: display.TextSecondary, FontSize: FontCaption,
						})
					} else {
						ui.Box(c).Size(32, 32).Radius(tk.BorderRadiusSM).Background(tk.FillSecondary).
							AlignItems(ui.Center).Justify(ui.Center).Children(func() {
							display.Icon(c, lucide.FileText(), display.IconProps{Size: display.IconSmall})
						})
						ui.Column(c).Gap(1).Children(func() {
							display.Text(c, att.Name, display.TextProps{FontSize: FontSmall, Rows: 1})
							display.Text(c, attachmentDisplaySize(att.Size), display.TextProps{
								Type: display.TextSecondary, FontSize: FontCaption,
							})
						})
					}
					remove := ui.ButtonBase(c).Size(20, 20).Radius(10).AlignItems(ui.Center).
						Justify(ui.Center).Cursor(ui.CursorPointer).Label("remove-attachment:" + att.Name)
					remove.Children(func() {
						display.Icon(c, lucide.X(), display.IconProps{Size: 11}).TextColor(tk.TextTertiary)
					})
					if remove.Clicked() {
						app.removePendingAttachment(att.ID)
					}
				})
			})
		}
	})
}

// renderQueuePanel 渲染输入卡上方的待发送队列面板。
//
// 视觉对齐原版 ConversationQueuePanel：独立表面、圆角只保留上沿，并用负下边距
// 让输入卡压住底边；每行是「拖拽手柄 + 单行文本 + 附件名 + 立即/编辑/删除」。
// 队列为空时不占位，输入卡保持原来的贴底位置。
func (app *ChatApp) renderQueuePanel(c *ui.Context) {
	tk := theme.TokensOf(c)
	// 编辑目标可能已被提升执行：先校正状态，再按校正后的队列渲染。
	app.reconcileQueueEdit()

	app.mu.Lock()
	items := append([]QueuedPrompt(nil), app.queuedForCurrentLocked()...)
	edit := app.queueEditForCurrentLocked()
	app.mu.Unlock()
	if len(items) == 0 {
		return
	}

	panel := ui.Column(c).FillWidth().Padding(4, 4, 28, 4).
		Radius(composerRadius, composerRadius, 0, 0).
		Background(tk.BgElevated).Border(1, tk.BorderSecondary).
		Margin(0, 0, -24, 0)
	panel.Children(func() {
		if app.QueuePaused() {
			app.renderQueuePausedBanner(c, tk)
		}
		for _, item := range items {
			app.renderQueueRow(c, tk, item, edit)
		}
	})
}

// renderQueuePausedBanner 渲染 Stop 之后的队列暂停横幅（原版 paused banner）。
func (app *ChatApp) renderQueuePausedBanner(c *ui.Context, tk *theme.Tokens) {
	ui.Row(c).FillWidth().MinHeight(32).Padding(4, 8).Radius(tk.BorderRadius).
		Background(tk.FillSecondary).AlignItems(ui.Center).Gap(6).Children(func() {
		display.Text(c, "由于你中断了当前响应，队列已暂停", display.TextProps{
			FontSize: FontCaption, Type: display.TextSecondary,
		})
		ui.Spacer(c)
		resume := ui.ButtonBase(c).Height(22).Padding(0, 8).Radius(tk.BorderRadiusSM).
			Cursor(ui.CursorPointer).Label("resume-queued-queue")
		if resume.Hovered() {
			resume.Background(tk.FillTertiary)
		}
		resume.Children(func() {
			display.Text(c, "继续", display.TextProps{FontSize: FontCaption, Strong: true})
		})
		if resume.Clicked() {
			app.ResumeQueue()
		}
	})
}

// renderQueueRow 渲染一条排队消息。
func (app *ChatApp) renderQueueRow(c *ui.Context, tk *theme.Tokens, item QueuedPrompt, edit *QueueEditState) {
	editing := edit != nil && edit.ItemID == item.ID
	row := ui.ButtonBase(c).FillWidth().Padding(4, 6).Radius(tk.BorderRadiusLG).
		AlignItems(ui.Center).Cursor(ui.CursorDefault).Label("queued:" + item.Text)
	if row.Hovered() {
		row.Background(tk.FillTertiary)
	}
	if !editing {
		// 拖到另一行即重排：Drop 在松手帧返回载荷，DragOver 给悬停行高亮。
		if v, ok := ui.Drop[queueDragValue](row); ok {
			app.MoveQueuedPrompt(v.ID, item.ID)
		}
		if v, ok := ui.DragOver[queueDragValue](row); ok && v.ID != item.ID {
			row.Background(tk.FillQuaternary)
		}
	}
	row.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			if editing {
				ui.Box(c).Size(20, 24).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					display.Icon(c, lucide.GripVertical(), display.IconProps{Size: display.IconSmall}).
						TextColor(tk.TextQuaternary)
				})
			} else {
				grip := ui.ButtonBase(c).Size(20, 24).AlignItems(ui.Center).Justify(ui.Center).
					Cursor(ui.CursorGrab).Label("drag-queued:" + item.Text).
					Drag(queueDragValue{ID: item.ID, ClientRef: item.ClientRef})
				grip.Children(func() {
					display.Icon(c, lucide.GripVertical(), display.IconProps{Size: display.IconSmall}).
						TextColor(tk.TextTertiary)
				})
			}

			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(1).Children(func() {
				display.Text(c, item.Text, display.TextProps{FontSize: FontSmall, Rows: 1})
				if names := queueAttachmentNames(item.Attachments); names != "" {
					display.Text(c, names, display.TextProps{
						Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
					})
				}
			})

			if editing {
				display.Text(c, "正在下方编辑", display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption,
				})
				return
			}

			// 立即：提到队首并打断当前轮（与原版 sendQueuedNow 同语义）。
			sendNow := ui.ButtonBase(c).Height(24).Padding(0, 8).Radius(composerControlRadius).
				Background(tk.FillSecondary).AlignItems(ui.Center).Gap(4).
				Cursor(ui.CursorPointer).Label("send-now-queued:" + item.Text)
			if sendNow.Hovered() {
				sendNow.Background(tk.FillTertiary)
			}
			sendNow.Children(func() {
				display.Icon(c, lucide.ArrowUpFromLine(), display.IconProps{Size: 12}).
					TextColor(tk.TextSecondary)
				display.Text(c, "立即", display.TextProps{FontSize: FontCaption})
			})
			if sendNow.Clicked() {
				app.SendQueuedNow(item.ID)
			}

			editBtn := iconButton(c, lucide.Pencil(), iconButtonProps{
				Label: "edit-queued:" + item.Text,
				Tip:   "编辑这条排队消息",
				Size:  iconBtnMiddle,
			})
			if editBtn.Clicked() {
				app.EditQueuedPrompt(item.ID)
			}

			removeBtn := iconButton(c, lucide.Trash2(), iconButtonProps{
				Label:  "remove-queued:" + item.Text,
				Tip:    "移除这条排队消息",
				Size:   iconBtnMiddle,
				Danger: true,
			})
			if removeBtn.Clicked() {
				app.RemoveQueuedPrompt(item.ID)
			}
		})
	})
}

// renderQueueEditBar 渲染输入卡顶部的排队消息编辑状态条（取消入口）。
func (app *ChatApp) renderQueueEditBar(c *ui.Context, tk *theme.Tokens) {
	app.mu.Lock()
	editing := app.queueEditForCurrentLocked() != nil
	app.mu.Unlock()
	if !editing {
		return
	}

	ui.Row(c).FillWidth().Height(28).Padding(0, 8).Radius(tk.BorderRadius).
		Background(tk.FillTertiary).AlignItems(ui.Center).Gap(6).Children(func() {
		display.Icon(c, lucide.Pencil(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextSecondary)
		display.Text(c, "正在编辑排队消息", display.TextProps{FontSize: FontCaption})
		ui.Spacer(c)
		cancel := ui.ButtonBase(c).Height(22).Padding(0, 8).Radius(tk.BorderRadiusSM).
			Cursor(ui.CursorPointer).Label("cancel-queued-edit")
		if cancel.Hovered() {
			cancel.Background(tk.FillSecondary)
		}
		cancel.Children(func() {
			display.Text(c, "取消", display.TextProps{FontSize: FontCaption, Type: display.TextSecondary})
		})
		if cancel.Clicked() {
			app.CancelQueueEdit()
		}
	})
}

// renderPlusMenu 渲染「+」附件菜单（选择文件 / 粘贴图片 / 清空附件）。
func (app *ChatApp) renderPlusMenu(c *ui.Context, trigger ui.Element, tk *theme.Tokens) {
	composerPopover(c, trigger, &app.PlusMenuOpen, func() {
		panel := ui.Column(c).Width(240).Gap(2)
		panel.Children(func() {
			app.renderPlusMenuKnowledgeRow(c, tk)
			row := ui.ButtonBase(c)
			if menuRow(c, row, tk, "选择文件…", lucide.Paperclip(), "", false) {
				app.PlusMenuOpen = false
				if app.OnPickFiles != nil {
					paths, err := app.OnPickFiles()
					if err == nil && len(paths) > 0 {
						app.addAttachmentPaths(paths)
					}
				} else {
					app.mu.Lock()
					app.StatusMessage = "当前环境不支持文件选择"
					app.mu.Unlock()
				}
			}

			row = ui.ButtonBase(c)
			if menuRow(c, row, tk, "粘贴剪贴板图片", lucide.Image(), "", false) {
				app.PlusMenuOpen = false
				if app.OnPasteImage != nil {
					if data, err := app.OnPasteImage(); err == nil && len(data) > 0 {
						app.addPastedImage(data)
					}
				}
			}

			app.mu.Lock()
			hasAttachments := len(app.PendingAttachments) > 0
			app.mu.Unlock()
			if hasAttachments {
				menuDivider(c, tk)
				row = ui.ButtonBase(c)
				if menuRow(c, row, tk, "清空附件", lucide.Trash2(), "", true) {
					app.PlusMenuOpen = false
					app.clearPendingAttachments()
				}
			}
		})
	})
}

// composerMenuPanel 把 `/`、`@`、`$`、`#` 面板贴到输入卡上沿：宽度与卡片一致、间距 6，
// 与输入卡组成上下相接的两块表面（对齐原版 ZCode 的面板观感）。
func composerMenuPanel(panel, anchor ui.Element, width float32, tk *theme.Tokens) {
	panel.AttachTo(anchor, ui.AnchorTopStart, ui.AnchorBottomStart).
		Margin(0, 0, 6, 0).AttachedOrigin()
	composerMenuShell(panel, tk)
	panel.Radius(tk.BorderRadiusLG).Width(width)
}

// pasteClipboardImage 处理输入框的粘贴事件：剪贴板里是图片或文件列表时收成附件，
// 并吞掉这次粘贴。
//
// 为什么不复用 OnPasteImage 钩子：那个钩子（mygo.Clipboard.ReadImage）只在「+」菜单里
// 被显式调用，走的是"按钮点一下就读一次剪贴板"。输入框的 Ctrl+V 需要的是"粘贴发生时
// 判断剪贴板里是文本还是图片/文件"——纯图片或纯文件列表时 mygo 给出的 text 是空串，
// 此时必须主动去读剪贴板，否则用户会看到「按了 Ctrl+V 但什么都没发生」。
//
// 返回值遵循 mygo OnPaste 契约：true = 已接管这次粘贴（不插入任何文本），
// false = 交给输入框按默认行为粘贴文本。
//
// 注意：该回调在帧与帧之间运行，此时 Element 已经失效，因此这里只改 app 状态，
// 不碰任何 UI 元素；附件行会在下一帧按新状态重建。
func (app *ChatApp) pasteClipboardImage(text string) bool {
	// 文件管理器里「复制」文件给出的是 URI：KDE 系工具把 file:// 列表同时写进
	// text/plain，GNOME 只给 text/uri-list（此时 text 为空，走下面的兜底分支）。
	// 这段文本不是用户想写进正文的内容，收成附件，否则输入框里会留下一串
	// `file:///home/dev/Downloads/xxx.jpg`。
	if paths, ok := localFilePaths(text); ok {
		if app.addAttachmentPaths(paths) > 0 {
			return true
		}
		// 读盘失败（不存在/超限/无权限）：不吞这次粘贴，让 URI 作为文本落下来，
		// 至少用户能看到粘贴确实发生了。
		return false
	}
	// 有文本就按默认粘贴走：截图工具常会同时放文本与图片，此时尊重用户的文本意图。
	if strings.TrimSpace(text) != "" {
		return false
	}
	if app.OnPasteImage != nil {
		data, err := app.OnPasteImage()
		if err == nil && len(data) > 0 {
			app.addPastedImage(data)
			return true
		}
	}
	// 既没有正文也没有位图：GNOME 系复制文件时只剩 text/uri-list，
	// 交给宿主读文件列表。
	if app.OnPasteFiles != nil {
		if files, err := app.OnPasteFiles(); err == nil && len(files) > 0 {
			if app.addAttachmentPaths(files) > 0 {
				return true
			}
		}
	}
	// 剪贴板没有可用内容（例如复制的是空白）：让默认粘贴继续，不吞事件。
	return false
}

// localFilePaths 把一段粘贴文本解析成本地文件路径列表。
//
// 判定刻意收得很窄：整段文本必须都是 file:// URI（多文件按 RFC 2483 用 CRLF
// 分隔，空行与 # 注释忽略），且每个目标都真实存在、不是目录。普通正文里
// 恰好提到一个 file:// 链接时仍按文本粘贴，不会被吞成附件。
func localFilePaths(text string) ([]string, bool) {
	if strings.TrimSpace(text) == "" {
		return nil, false
	}
	var paths []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !strings.HasPrefix(strings.ToLower(line), "file:") {
			return nil, false
		}
		path, ok := fileURLPath(line)
		if !ok {
			return nil, false
		}
		info, err := os.Stat(path)
		if err != nil || info.IsDir() {
			return nil, false
		}
		paths = append(paths, path)
	}
	if len(paths) == 0 {
		return nil, false
	}
	return paths, true
}

// renderPlusMenuKnowledgeRow 在「+」菜单里插入可展开的「知识库」分组。
//
// 不用 mygo 的 SubmenuItem：子菜单需要宿主 MenuParts，而「+」本身是一个
// Popover；在里面再套一个 ContextMenuBase 并共用同一个 open 指针，会让
// 悬停/点击互相把对方关掉（实测点不开）。这里改成菜单内联展开，
// 交互更稳，也更容易在无头测试里点击验证。
func (app *ChatApp) renderPlusMenuKnowledgeRow(c *ui.Context, tk *theme.Tokens) {
	if app.Knowledge == nil {
		return
	}
	expanded := app.KnowledgePage.KnowledgeMenuOpen
	// 展开指示用 menuRow 的 trailing 槽位（弱化色小箭头），
	// 不再把「▸」拼进文案：拼进去会和正文同色同字号，看起来像标题的一部分。
	trailing := "›"
	if expanded {
		trailing = "⌄"
	}
	row := ui.ButtonBase(c).Label("切换知识库分组")
	if menuRow(c, row, tk, "知识库", lucide.BookOpen(), trailing, false) {
		app.KnowledgePage.KnowledgeMenuOpen = !expanded
		// 展开时刷新一次快照：菜单内容读的是页面快照，不刷新会看到
		// 打开应用前的旧列表（新建的库不出现）。
		if !expanded {
			app.ReloadKnowledgeBases()
		}
	}
	if !expanded {
		return
	}
	// 展开后把库列表缩进画在菜单里，勾选即启用/停用。
	ui.Column(c).FillWidth().Padding(0, 6, 4, 12).Gap(1).Children(func() {
		app.renderKnowledgeEnableMenu(c, tk)
	})
	menuDivider(c, tk)
}

// renderKnowledgeEnableMenu 渲染「知识库」子菜单内容：勾选即启用/停用。
//
// 这个勾选不是全局设置：它只影响当前会话（草稿态随首条提交写入），
// 作用域会传给 kb_search / kb_read / kb_list。
func (app *ChatApp) renderKnowledgeEnableMenu(c *ui.Context, tk *theme.Tokens) {
	// 用页面快照而不是每帧查库：菜单展开期间每帧一次 ListBases 会持续
	// 占用 SQLite 连接，而库列表只在创建/删除/导入后变化。
	bases := app.KnowledgePage.Bases
	if len(bases) == 0 {
		display.Text(c, "还没有知识库", display.TextProps{
			Type: display.TextSecondary, FontSize: FontSmall,
		})
		return
	}

	enabled := make(map[string]struct{}, len(app.KnowledgePage.EnabledBaseIDs))
	for _, id := range app.KnowledgePage.EnabledBaseIDs {
		enabled[id] = struct{}{}
	}

	ui.Column(c).FillWidth().Gap(1).Children(func() {
		for _, base := range bases {
			base := base
			_, on := enabled[base.ID]
			// 每行都用同一个前置图标（保证文字起点对齐），勾选态放在右侧：
			// 往文案里拼「✓ 」会让已选项与未选项错位，看起来像两列。
			trailing := ""
			if on {
				trailing = "✓"
			}
			if menuRow(c, ui.ButtonBase(c).Label("启用知识库 "+base.Name), tk, base.Name, lucide.BookOpen(), trailing, false) {
				app.ToggleKnowledgeBaseEnabled(base.ID)
			}
		}
	})
}

// renderKnowledgeEnabledRow 输入框上方的常驻「已启用知识库」胶囊行。
//
// 与 Cherry Studio 一致：一旦在「+ → 知识库」里勾选，就常驻显示，提示模型
// 本轮可以检索哪些资料；点胶囊上的 × 直接停用，不用再进菜单。
func (app *ChatApp) renderKnowledgeEnabledRow(c *ui.Context, tk *theme.Tokens) {
	app.mu.Lock()
	ids := append([]string(nil), app.KnowledgePage.EnabledBaseIDs...)
	names := append([]string(nil), app.KnowledgePage.EnabledNames...)
	app.mu.Unlock()
	if len(ids) == 0 {
		return
	}

	ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
		for i, id := range ids {
			baseID := id
			name := baseID
			if i < len(names) && names[i] != "" {
				name = names[i]
			}
			// 整块可点：点了打开该知识库的详情页（用户想「看看里面有什么」是
			// 最自然的动作）。× 单独处理停用，两者命中区不重叠。
			chip := ui.ButtonBase(c).Height(knowledgeChipHeight).Padding(0, knowledgeChipPaddingX).Radius(knowledgeChipHeight/2).
				Background(tk.FillSecondary).Border(1, tk.BorderSecondary).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("打开知识库 " + name)
			chip.Children(func() {
				display.Icon(c, lucide.BookOpen(), display.IconProps{Size: 12}).TextColor(tk.Primary)
				display.Text(c, name, display.TextProps{FontSize: FontCaption, Rows: 1})
				remove := ui.ButtonBase(c).Size(16, 16).Radius(8).AlignItems(ui.Center).
					Justify(ui.Center).Cursor(ui.CursorPointer).Label("停用知识库 " + name)
				remove.Children(func() {
					display.Icon(c, lucide.X(), display.IconProps{Size: 10}).TextColor(tk.TextTertiary)
				})
				if remove.Clicked() {
					app.ToggleKnowledgeBaseEnabled(baseID)
				}
			})
			if chip.Clicked() {
				app.OpenKnowledgeBase(baseID)
			}
		}
	})
}
