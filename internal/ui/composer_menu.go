package ui

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/command"
	"liyp.cc/cofellow/locales"
)

// composerMenuIcon 是分组面板行首的图标类型。
type composerMenuIcon int

const (
	composerIconCommand composerMenuIcon = iota
	composerIconSkill
	composerIconFile
	composerIconFolder
	composerIconSession
)

// composerMenuItem 是分组面板的一行。ID 只用于测试定位与可访问标签，
// Label/Description 是展示文案；选中后的插入/执行由 apply*Candidate 负责。
type composerMenuItem struct {
	ID          string
	Label       string
	Description string
	Tag         string
	// TagKind 是稳定分类（skill/local/plugin/folder），颜色等逻辑只认它，
	// 不认展示文案；否则切语言会把颜色判断改坏。
	TagKind string
	Icon    composerMenuIcon
	// LabelGrow 让路径/标题占据剩余宽度，描述固定在右侧；命令类则相反。
	LabelGrow bool
}

type composerMenuSection struct {
	Title string
	Items []composerMenuItem
}

// composerMenuSections 按触发符构造分组。视觉顺序固定：
// / 命令 → 技能；$ 技能；@ 文件与文件夹；# 对话。
func (app *ChatApp) composerMenuSections(kind string) []composerMenuSection {
	switch kind {
	case "slash":
		return app.slashMenuSections()
	case "skill":
		return app.skillMenuSections()
	case "mention":
		return app.mentionMenuSections()
	case "session":
		return app.sessionMenuSections()
	}
	return nil
}

func (app *ChatApp) slashMenuSections() []composerMenuSection {
	candidates := app.slashCandidates()
	commands := make([]composerMenuItem, 0, len(candidates))
	skills := make([]composerMenuItem, 0, 8)
	for _, candidate := range candidates {
		if candidate.IsSkill {
			skills = append(skills, composerMenuItem{
				ID:          "slash:" + candidate.Name,
				Label:       "/" + candidate.Name,
				Description: candidate.Description,
				Tag:         locales.ComposerMenuTagSkill(),
				TagKind:     "skill",
				Icon:        composerIconSkill,
			})
			continue
		}
		tag, tagKind := "", ""
		switch {
		case candidate.AppCommand:
			tag, tagKind = locales.ComposerMenuTagLocal(), "local"
		case candidate.IsPluginCommand:
			tag, tagKind = locales.ComposerMenuTagPlugin(), "plugin"
		}
		commands = append(commands, composerMenuItem{
			ID:          "slash:" + candidate.Name,
			Label:       "/" + candidate.Name,
			Description: candidate.Description,
			Tag:         tag,
			TagKind:     tagKind,
			Icon:        composerIconCommand,
		})
	}
	return []composerMenuSection{
		{Title: locales.ComposerMenuCommands(), Items: commands},
		{Title: locales.ComposerMenuSkills(), Items: skills},
	}
}

func (app *ChatApp) skillMenuSections() []composerMenuSection {
	candidates := app.skillCandidates()
	items := make([]composerMenuItem, 0, len(candidates))
	for _, candidate := range candidates {
		items = append(items, composerMenuItem{
			ID:          "skill:" + candidate.Name,
			Label:       "$" + candidate.Name,
			Description: candidate.Description,
			Icon:        composerIconSkill,
		})
	}
	return []composerMenuSection{{Title: locales.ComposerMenuSkills(), Items: items}}
}

// composerMentionItem 是 @ 面板的一行：文件/文件夹，或一条会话引用。
//
// 两种候选合成一个列表，上下键才能跨分组连续移动；分区只是渲染分组。
type composerMentionItem struct {
	File      mentionCandidate
	Session   sessionCandidate
	IsSession bool
}

// mentionMenuCandidates 返回 @ 面板的全部候选：文件与文件夹在前，会话在后。
//
// 顺序对齐原版 CONTEXT_GROUP_ORDER（files → sessions；CoFellow 没有
// plugins/whiteboards 两类输入框引用）。
func (app *ChatApp) mentionMenuCandidates() []composerMentionItem {
	files := app.mentionCandidates()
	sessions := app.mentionSessionCandidates()
	out := make([]composerMentionItem, 0, len(files)+len(sessions))
	for _, candidate := range files {
		out = append(out, composerMentionItem{File: candidate})
	}
	for _, candidate := range sessions {
		out = append(out, composerMentionItem{Session: candidate, IsSession: true})
	}
	return out
}

func (app *ChatApp) mentionMenuSections() []composerMenuSection {
	files := app.mentionCandidates()
	fileItems := make([]composerMenuItem, 0, len(files))
	for _, candidate := range files {
		label := candidate.Path
		tag := ""
		icon := composerIconFile
		if candidate.IsDir {
			label += "/"
			tag = locales.ComposerMenuTagFolder()
			icon = composerIconFolder
		}
		fileItems = append(fileItems, composerMenuItem{
			ID:        "mention:" + candidate.Path,
			Label:     label,
			Tag:       tag,
			Icon:      icon,
			LabelGrow: true,
		})
	}

	sessions := app.mentionSessionCandidates()
	sessionItems := make([]composerMenuItem, 0, len(sessions))
	for _, candidate := range sessions {
		sessionItems = append(sessionItems, composerMenuItem{
			ID:          "mention-session:" + candidate.ID,
			Label:       "#" + candidate.Title,
			Description: candidate.Description,
			Icon:        composerIconSession,
			LabelGrow:   true,
		})
	}

	return []composerMenuSection{
		{Title: locales.ComposerMenuFilesAndFolders(), Items: fileItems},
		{Title: locales.ComposerMenuConversations(), Items: sessionItems},
	}
}

func (app *ChatApp) sessionMenuSections() []composerMenuSection {
	candidates := app.sessionCandidates()
	items := make([]composerMenuItem, 0, len(candidates))
	for _, candidate := range candidates {
		items = append(items, composerMenuItem{
			ID:          "session:" + candidate.ID,
			Label:       "#" + candidate.Title,
			Description: candidate.Description,
			Icon:        composerIconSession,
			LabelGrow:   true,
		})
	}
	return []composerMenuSection{{Title: locales.ComposerMenuConversations(), Items: items}}
}

func composerMenuTexts(kind string) (emptyText, footer string) {
	switch kind {
	case "slash":
		return locales.ComposerMenuNoCommandMatches(), locales.ComposerMenuSearchCommandsHint()
	case "skill":
		return locales.ComposerMenuNoSkillMatches(), locales.ComposerMenuSearchSkillsHint()
	case "mention":
		return locales.ComposerMenuNoFileOrSessionMatches(), locales.ComposerMenuSearchFilesHint()
	case "session":
		return locales.ComposerMenuNoSessionMatches(), locales.ComposerMenuSearchSessionsHint()
	}
	return locales.ComposerMenuNoMatches(), ""
}

// renderComposerMenus 在输入卡上方渲染当前触发面板。
//
// 面板挂在卡片上（PopoverBase → overlay 层），不占卡片布局：展开、关闭都不改变
// 输入框的位置与高度。按下外部或 Esc 由浮层负责关闭，这里补记「这次输入已忽略」，
// 否则下一帧 refreshComposerMenus 看到输入仍是同一个 token 会立刻重开。
func (app *ChatApp) renderComposerMenus(c *ui.Context, anchor ui.Element, width float32, tk *theme.Tokens) {
	kind := app.activeComposerMenuKind()
	if kind == "" {
		return
	}
	open, index, _ := app.composerMenuState(kind)
	if open == nil || index == nil {
		return
	}
	sections := app.composerMenuSections(kind)
	emptyText, footer := composerMenuTexts(kind)
	selected := *index
	reveal := app.composerMenuReveal
	app.composerMenuReveal = false

	ui.PopoverBase(c, anchor, open, func(panel ui.Element) {
		composerMenuPanel(panel, anchor, width, tk)
		panel.Children(func() {
			app.renderComposerMenuBody(c, tk, kind, sections, selected, reveal, emptyText, footer)
		})
	})
	if !*open {
		app.dismissComposerMenus()
	}
}

func (app *ChatApp) renderComposerMenuBody(c *ui.Context, tk *theme.Tokens, kind string, sections []composerMenuSection, selected int, reveal bool, emptyText, footer string) {
	total := 0
	for _, section := range sections {
		total += len(section.Items)
	}
	if total == 0 {
		ui.Row(c).FillWidth().Padding(6, 8).Children(func() {
			display.Text(c, emptyText, display.TextProps{
				Type: display.TextSecondary, FontSize: FontSmall,
			})
		})
		return
	}

	ui.Scroll(c).Vertical().MaxHeight(slashMenuMaxHeight).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Gap(1).Children(func() {
			itemIndex := 0
			for _, section := range sections {
				if len(section.Items) == 0 {
					continue
				}
				ui.Row(c).FillWidth().Height(26).Padding(0, 8).AlignItems(ui.Center).Children(func() {
					display.Text(c, section.Title, display.TextProps{
						Type: display.TextSecondary, FontSize: FontSmall, Strong: true,
					})
				})
				for _, item := range section.Items {
					idx := itemIndex
					app.renderComposerMenuRow(c, tk, kind, item, idx, idx == selected, reveal)
					itemIndex++
				}
			}
		})
	})

	ui.Row(c).FillWidth().Padding(6, 8).AlignItems(ui.Center).Gap(4).Children(func() {
		display.Icon(c, lucide.Info(), display.IconProps{Size: 12}).TextColor(tk.TextTertiary)
		display.Text(c, footer, display.TextProps{
			Type: display.TextSecondary, FontSize: FontCaption,
		})
	})
}

func (app *ChatApp) renderComposerMenuRow(c *ui.Context, tk *theme.Tokens, kind string, item composerMenuItem, idx int, selected, reveal bool) {
	row := ui.ButtonBase(c).FillWidth().Height(30).Padding(0, 8).Radius(tk.BorderRadius).
		AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(item.ID)
	if selected {
		row.Background(tk.FillTertiary)
	} else if row.Hovered() {
		row.Background(tk.FillQuaternary)
	}
	row.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			display.Icon(c, composerMenuIconSVG(item.Icon), display.IconProps{Size: display.IconSmall}).
				TextColor(composerMenuIconColor(item.Icon, tk)).Shrink(0)
			label := display.Text(c, item.Label, display.TextProps{
				FontSize: FontSmall, Strong: true, Rows: 1,
			})
			if item.LabelGrow {
				label.Grow(1).Basis(0).MinWidth(0)
			} else {
				label.Shrink(0)
			}
			if item.Description != "" {
				desc := display.Text(c, item.Description, display.TextProps{
					Type: display.TextSecondary, FontSize: FontSmall, Rows: 1,
				})
				if item.LabelGrow {
					desc.Shrink(0)
				} else {
					desc.Grow(1).Basis(0).MinWidth(0)
				}
			} else {
				ui.Spacer(c)
			}
			if item.Tag != "" {
				display.Tag(c, item.Tag, display.TagProps{
					Size: theme.Small, Color: composerMenuTagColor(item.TagKind),
				}).Shrink(0)
			}
		})
	})
	// 键盘把选中项移出可视区时，下一次渲染把它带回视口一次；
	// 用户手动滚动不会被每帧强制拉回。
	if selected && reveal {
		row.ScrollIntoView()
	}
	if row.Clicked() {
		app.selectComposerMenuIndex(kind, idx)
	}
}

func composerMenuIconSVG(icon composerMenuIcon) *ui.SVG {
	switch icon {
	case composerIconSkill:
		return lucide.WandSparkles()
	case composerIconFile:
		return lucide.File()
	case composerIconFolder:
		return lucide.Folder()
	case composerIconSession:
		return lucide.MessageSquare()
	default:
		return lucide.SquareSlash()
	}
}

func composerMenuIconColor(icon composerMenuIcon, tk *theme.Tokens) ui.Color {
	switch icon {
	case composerIconSkill:
		return tk.Purple
	case composerIconFile, composerIconFolder:
		return tk.Blue
	case composerIconSession:
		return tk.Cyan
	default:
		return tk.TextSecondary
	}
}

func composerMenuTagColor(tag string) display.TagColor {
	switch tag {
	case "plugin", "local":
		return display.TagBlue
	default:
		return display.TagGray
	}
}

// builtinSlashCommands 是 Composer 内置命令，由 internal/command 的权威目录派生。
//
// 这里只做一次投影（目录 → 菜单候选），不维护任何第二份名单：
// /help 文案、CLI 的 switch、Web 端的命令接口都读同一份目录，
// 新增命令只需改 internal/command/catalog.go 一处。
// 执行动作仍在 resolveSlashPrompt 里分发。
var builtinSlashCommands = func() []slashCandidate {
	entries := command.Available(command.Gate{Surface: command.SurfaceDesktop})
	out := make([]slashCandidate, 0, len(entries))
	for _, e := range entries {
		if e.Hidden {
			continue
		}
		out = append(out, slashCandidate{
			Name:         e.Name,
			Description:  e.Summary,
			ArgumentHint: argumentHintFromUsage(e.Usage, e.Name),
			AppCommand:   true,
			commandEntry: e,
		})
	}
	return out
}()

// argumentHintFromUsage 从 usage 串里截出参数部分（"/model [list|…]" → "[list|…]"）。
//
// 目录里只维护 Usage 一份文案，参数提示由它派生，避免两处各写一遍而漂移。
func argumentHintFromUsage(usage, name string) string {
	trimmed := strings.TrimSpace(usage)
	prefix := "/" + name
	if !strings.HasPrefix(trimmed, prefix) {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(trimmed, prefix))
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

// mentionMenuMaxVisible 是 @ 面板一次最多展示的候选条数。
// 面板本身限高并可滚动，这里只是防止超大仓库把整帧撑爆。
const mentionMenuMaxVisible = 20

const sessionMenuMaxVisible = 20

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
		return len(app.mentionMenuCandidates())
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

	// 录音中按 Escape：取消录音并删除已写入的临时语音文字。
	if k.Key == ui.KeyEscape && k.Mods == 0 && app.cancelVoiceIfRecording() {
		return true
	}

	// 发送键语义由「设置 → 常规 → 消息输入 → 使用 Ctrl+Enter 发送」决定：
	//   - 关闭（默认）：Enter 发送，Shift+Enter 换行；
	//   - 开启：Ctrl/Cmd+Enter 发送，单独 Enter 交给编辑器换行。
	// Shift+Enter 在两种模式下都换行。流式中同样允许提交：
	// submitContent 会按会话入队，不再静默丢弃输入。
	isCmdEnter := k.Key == ui.KeyEnter && (k.Mods&ui.Cmd != 0 || k.Mods&ui.Ctrl != 0)
	isPlainEnter := k.Key == ui.KeyEnter && k.Mods == 0 && !app.CtrlEnterSend
	if isPlainEnter || isCmdEnter {
		// 录音中按发送：先等最终定稿写回输入框，再按当时内容发送。
		if app.voiceRecordingActive() {
			app.submitAfterVoice()
			return true
		}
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
	cands := app.mentionMenuCandidates()
	if len(cands) == 0 {
		return false
	}
	idx := app.MentionMenuIndex
	if idx < 0 || idx >= len(cands) {
		idx = 0
	}
	candidate := cands[idx]
	if candidate.IsSession {
		// 会话引用统一落成 canonical `#sess_…`：发送侧与提醒注入都只认这一种载体，
		// 不再额外造第二套 `@session` 语法。
		app.replaceActiveToken("mention", "#"+candidate.Session.ID+" ", candidate.Session.ID)
	} else {
		value := candidate.File.Path
		if candidate.File.IsDir && !strings.HasSuffix(value, "/") {
			value += "/"
		}
		app.replaceActiveToken("mention", "@"+value+" ", candidate.File.Path)
	}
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
		// 内置命令统一经目录归一化：别名（/btw → side、/variant → effort、
		// /continue → resume）在这里折叠到主名，下面的分支只认主名。
		if inv, ok := command.Parse(first); ok && inv.Known {
			name = inv.Name
			args = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(prompt), first))
		}
		switch strings.ToLower(name) {
		case "help":
			app.showCommandHelp(args)
			return true, ""
		case "new":
			// 伙伴主会话的任务必须由伙伴用 send_to_session 开，才会带归属、
			// link 与 ReportToBuddy 回报；/new 走普通 NewTask 会绕开这套语义。
			if app.automationIsAssistantSession() {
				app.StatusMessage = locales.ComposerMenuBuddyNoNewTask()
				app.toast(feedback.ToastWarning, locales.ComposerMenuBuddyNoNewTaskTitle(),
					locales.ComposerMenuBuddyNoNewTaskDesc())
				return true, ""
			}
			app.NewTask()
			return true, ""
		case "resume":
			app.commandUnsupported("resume", locales.ComposerMenuResumeHint())
			return true, ""
		case "model":
			// 输入框上方的模型菜单：切换当前会话的模型与思考档位。
			app.ModelMenuOpen = true
			return true, ""
		case "effort":
			// 思考档位与模型在同一张菜单里，一起打开。
			app.ModelMenuOpen = true
			return true, ""
		case "mode":
			// 权限模式在「行为与工具」分区，与审批策略放在一起。
			app.OpenSettings(SettingsSectionAgentBehavior)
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
			// /compact 后面的文字是本次摘要的自定义要求；没有参数时不传。
			app.CompactCurrentSession(args)
			return true, ""
		case "init":
			return true, initWorkspacePrompt()
		case "skill":
			// /skill 的目录语义：无参数列出技能，有参数强制下一次加载该技能。
			// 与「/ + 技能名」的快捷入口共用同一展开模板。
			skillName, task := splitSkillCommandArgs(args)
			if skillName == "" {
				app.listSkills()
				return true, ""
			}
			if prompt, ok := app.skillPrompt(skillName, task); ok {
				return true, prompt
			}
			app.StatusMessage = locales.ComposerMenuSkillNotFound(skillName)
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
		// 自定义命令（.cofellow/commands/*.md）：展开模板发给模型。
		// 放在内置分支之后、技能之前：内置命令是保留字，名字冲突时内置优先。
		for _, cmd := range app.customSlashCatalog() {
			if !strings.EqualFold(cmd.Name, name) {
				continue
			}
			return true, command.ExpandCustom(command.Custom{
				Name:         cmd.Name,
				Description:  cmd.Description,
				ArgumentHint: cmd.ArgumentHint,
				Prompt:       cmd.Prompt,
				Path:         cmd.Path,
			}, args)
		}
	}

	if app.SkillCatalog != nil {
		for _, s := range app.SkillCatalog() {
			if !strings.EqualFold(s.Name, name) {
				continue
			}
			if s.Disabled {
				app.StatusMessage = locales.ComposerMenuSkillDisabled(s.Name)
				app.toast(feedback.ToastWarning, locales.ComposerMenuSkillDisabledTitle(), s.Name)
				return true, ""
			}
			// 与 /skill <name> 共用同一展开模板，保证两个入口行为一致。
			return true, skillExpansionPrompt(s, args)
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

// composerMenuPanel 把 `/`、`@`、`$`、`#` 面板贴到输入卡上沿：宽度与卡片一致、间距 6，
// 与输入卡组成上下相接的两块表面（对齐原版 ZCode 的面板观感）。
func composerMenuPanel(panel, anchor ui.Element, width float32, tk *theme.Tokens) {
	panel.AttachTo(anchor, ui.AnchorTopStart, ui.AnchorBottomStart).
		Margin(0, 0, 6, 0).AttachedOrigin()
	composerMenuShell(panel, tk)
	panel.Radius(tk.BorderRadiusLG).Width(width)
}
