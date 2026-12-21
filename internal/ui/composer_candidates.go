package ui

import (
	"path/filepath"
	"sort"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/command"
	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/tools/search"
	"liyp.cc/cofellow/locales"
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

// slashCandidate 同时承载内置命令、自定义命令、插件命令与技能，菜单按类型分组展示。
type slashCandidate struct {
	Name        string
	Description string
	Path        string
	Content     string
	IsSkill     bool
	// IsPluginCommand 表示这是插件提供的斜杠命令（commands/*.md 投影）。
	// 选中时插入命令名，发送时由 resolveSlashPrompt 展开成提示词模板。
	IsPluginCommand bool
	// IsCustomCommand 表示这是用户/工作区的自定义命令（.cofellow/commands/*.md）。
	// 与插件命令一样选中即插入、发送时展开模板，但名字不带 `<plugin>:` 前缀。
	IsCustomCommand bool
	// AppCommand 表示这是输入框本地操作（/new、/settings…），选中即执行，
	// 不插入文本也不发送，对齐原版 app command 的语义。
	AppCommand bool
	// Prompt 是插件/自定义命令的正文模板（展开 $ARGUMENTS 后发给模型）。
	Prompt string
	// ArgumentHint 是参数提示（frontmatter argument-hint），补全列表里跟在名字后面。
	ArgumentHint string
	// commandEntry 是内置命令的目录条目，AppCommand 时用于门控与帮助。
	commandEntry command.Entry
}

// Available 判断内置命令在当前门控下是否可用。非内置候选一律返回 true：
// 门控只对目录声明的命令有意义（伙伴会话屏蔽 /new 等）。
func (c slashCandidate) Available(g command.Gate) bool {
	if !c.AppCommand {
		return true
	}
	if c.commandEntry.Name == "" {
		// 目录投影失败的兜底：保留旧行为（总是可用）。
		return true
	}
	return c.commandEntry.Available(g)
}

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

	commands := make([]slashCandidate, 0, len(builtinSlashCommands)+len(app.cachedPluginCommands)+len(app.cachedCustomCommands))
	if !skillsOnly {
		// 伙伴主会话里 /new 会绕开 send_to_session 的归属与 ReportToBuddy 回报链，
		// 菜单不展示；执行入口仍会再拦一次（手输/快捷键）。门控统一在
		// command.Gate 里表达，避免「菜单藏了但执行没拦」这类分裂。
		gate := command.Gate{BuddyCanonical: app.currentSessionIsBuddyCanonical()}
		for _, cmd := range builtinSlashCommands {
			if !cmd.Available(gate) {
				continue
			}
			if match(cmd) {
				commands = append(commands, cmd)
			}
		}
		for _, cmd := range app.customSlashCatalog() {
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
			desc = locales.ComposerCandidatePluginCommand()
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

// customSlashCatalog 把用户/工作区的自定义命令（commands/*.md）转成候选，
// 与插件命令共用同一份技能缓存周期。
//
// 缓存理由同 pluginSlashCatalog：`/` 面板每一帧都会调用，而发现过程要读目录。
// 由 InvalidateSkillsCache 统一失效，因此新建/修改命令文件后打开设置再回来
// 就能看到（与原版「/reload」的可用性一致）。
func (app *ChatApp) customSlashCatalog() []slashCandidate {
	if app.cachedCustomCommands != nil {
		return app.cachedCustomCommands
	}
	workspace := app.composerWorkspaceRoot()
	dirs := command.CustomDirs(workspace, workspace, config.AppHome())
	cmds := command.LoadCustom(dirs)
	if len(cmds) == 0 {
		// 空结果也缓存，避免每帧重复扫目录。
		app.cachedCustomCommands = []slashCandidate{}
		return nil
	}
	out := make([]slashCandidate, 0, len(cmds))
	for _, c := range cmds {
		desc := c.Description
		if desc == "" {
			desc = locales.ComposerCandidateCustomCommand()
		}
		out = append(out, slashCandidate{
			Name:            c.Name,
			Description:     desc,
			Path:            c.Path,
			Content:         c.Prompt,
			Prompt:          c.Prompt,
			ArgumentHint:    c.ArgumentHint,
			IsCustomCommand: true,
		})
	}
	app.cachedCustomCommands = out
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
	// WorkspacePath 只用于 @ 面板的「当前工作区」过滤，不参与展示。
	WorkspacePath string
}

// sessionCandidates 返回 # 菜单的会话候选，按最近更新时间排序。
// 缓存只存最近 2 秒的全量列表，查询过滤仍按当前 query 实时计算。
func (app *ChatApp) sessionCandidates() []sessionCandidate {
	return app.sessionCandidatesFor(app.SessionMenuQuery, "", false)
}

// mentionSessionCandidates 返回 @ 面板「对话」分组的候选。
//
// 与原版一致：@ 只列**当前工作区**的会话，跨工作区的引用留给 # 面板
// （原版路由见 mentions/mentionPanelRouting.ts 的 getSessionMentionWorkspaceScope）。
func (app *ChatApp) mentionSessionCandidates() []sessionCandidate {
	root := app.composerWorkspaceRoot()
	if strings.TrimSpace(root) == "" {
		// 草稿没有工作区时不过滤：不能让面板凭空变空。
		return app.sessionCandidatesFor(app.MentionMenuQuery, "", false)
	}
	return app.sessionCandidatesFor(app.MentionMenuQuery, root, true)
}

// sessionCandidatesFor 按 query 过滤并按更新时间排序，最多 sessionMenuMaxVisible 条。
// scopeRoot 非空时只保留该工作区的会话（@ 面板的 current-workspace 口径）。
func (app *ChatApp) sessionCandidatesFor(q, scopeRoot string, scopeToWorkspace bool) []sessionCandidate {
	all := app.sessionMentionCandidates()
	if scopeToWorkspace {
		scoped := make([]sessionCandidate, 0, len(all))
		for _, candidate := range all {
			if sameWorkspacePath(candidate.WorkspacePath, scopeRoot) {
				scoped = append(scoped, candidate)
			}
		}
		all = scoped
	}
	q = strings.TrimSpace(q)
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
			title = locales.ComposerCandidateUntitledTask()
		} else {
			title = app.displaySessionTitle(meta)
		}
		description := formatRelativeTime(meta.UpdatedAt)
		if root := strings.TrimRight(meta.WorkspacePath, "/\\"); root != "" {
			if base := filepath.Base(root); base != "" && base != "." {
				description = base + " · " + description
			}
		}
		out = append(out, sessionCandidate{ID: meta.ID, Title: title, Description: description, WorkspacePath: meta.WorkspacePath})
		// 全量列表只做安全上限：@ 面板还要按工作区过滤，过早截断会让老会话
		// 在所在项目里搜不到（展示层再按 20 条截断）。
		if len(out) >= 200 {
			break
		}
	}
	app.sessionMentionCache = out
	return out
}

// sameWorkspacePath 比较两个工作区是否同一个目录。
// 只做尾部分隔符归一：会话库里存的是绝对路径，路径大小写与符号链接差异
// 按不同目录处理（宁可少列一条，也不把别的项目会话塞进 @ 面板）。
func sameWorkspacePath(a, b string) bool {
	trim := func(p string) string { return strings.TrimRight(strings.TrimSpace(p), "/\\") }
	return trim(a) != "" && trim(a) == trim(b)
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
