package tui

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"liyp.cc/cofellow/internal/composer"
)

// 输入补全浮层：`/` 命令、`@` 文件、`$` 技能。
//
// 触发规则**不在这里重写**：直接复用 internal/composer 的 TokenAt，
// 它已经是桌面端、Web 与手机端共用的权威实现（`/`、`$` 只认首个
// 非空白 token；`@` 允许行首/空白/汉字前缀等）。表现层只负责
// 「拿到候选 → 画出来 → 选中后替换 token」。

// CompletionKind 是补全类型。
type CompletionKind int

const (
	// CompleteSlash 是 `/` 命令。
	CompleteSlash CompletionKind = iota
	// CompleteSkill 是 `$` 技能。
	CompleteSkill
	// CompleteFile 是 `@` 文件。
	CompleteFile
)

// Completion 是一条候选。
type Completion struct {
	// Insert 是选中后插入的文本（不含触发符）。
	Insert string
	// Label 是列表里显示的主文本。
	Label string
	// Hint 是右侧的补充说明（命令摘要、文件类型…）。
	Hint string
	// Kind 决定图标与分组。
	Kind CompletionKind
}

// Completer 提供候选来源。
//
// 抽成接口而不是让 tui 直接依赖 internal/command 与文件系统：
// 候选的数量与来源属于宿主（CLI 有插件命令、技能、工作区），
// 渲染层只关心「给定前缀，给我一组候选」。
type Completer interface {
	// Complete 返回匹配 prefix 的候选，最多 limit 条。
	Complete(kind CompletionKind, prefix string, limit int) []Completion
}

// CompletionMenu 是补全浮层的状态。
type CompletionMenu struct {
	Kind   CompletionKind
	Query  string
	Items  []Completion
	Cursor int
	// Start 是 token 在整段输入里的起始 rune 下标（替换时用）。
	Start int
	// Caret 是触发时的光标位置（rune 下标）。
	Caret int
	// Trigger 是触发符本身（'/'、'$'（或 ¥/￥）、'@'）。
	Trigger rune
	// Visible 表示浮层是否显示。
	Visible bool
}

// NewCompletionMenu 创建补全菜单。
func NewCompletionMenu() *CompletionMenu {
	return &CompletionMenu{}
}

// MaxCompletionItems 是列表一次最多展示的候选数。
//
// 与桌面端的 slashMenuMaxVisible 同量级：面板本身限高，
// 这个数字只是防止超大仓库把整帧撑爆。
const MaxCompletionItems = 20

// CompletionMaxHeight 是面板的可视行数上限（超出后滚动）。
const CompletionMaxHeight = 8

// Update 根据输入与光标刷新浮层。
//
// 返回是否发生了变化（调用方据此决定要不要重绘）。
func (m *CompletionMenu) Update(input string, caret int, completer Completer) bool {
	if completer == nil {
		changed := m.Visible
		m.Visible = false
		return changed
	}

	tok, ok := composer.TokenAt(input, caret)
	if !ok {
		changed := m.Visible
		m.Visible = false
		m.Items = nil
		return changed
	}

	kind, trigger := tokenKindToCompletion(tok)
	if kind < 0 {
		changed := m.Visible
		m.Visible = false
		m.Items = nil
		return changed
	}

	// token 起点决定替换范围：触发符本身要保留，所以从 Start+1 开始替换。
	start := tok.Start
	if m.Visible && m.Kind == kind && m.Query == tok.Query && m.Start == start {
		// 输入没变（比如只是移动光标），复用已有列表，不重算。
		return false
	}

	items := completer.Complete(kind, tok.Query, MaxCompletionItems)
	m.Kind = kind
	m.Query = tok.Query
	m.Start = start + 1
	m.Caret = caret
	m.Trigger = trigger
	m.Items = items
	m.Cursor = 0
	// 只有一条候选且前缀已完全匹配时不必打扰用户。
	m.Visible = len(items) > 0
	return true
}

// tokenKindToCompletion 把 composer 的 Token 映射成补全类型。
//
// 技能触发符有 `$`、`¥`、`￥` 三种写法，这里统一成 `$` 插入，
// 与桌面端一致（发送侧把 `$name` 展开成技能正文）。
func tokenKindToCompletion(tok composer.Token) (CompletionKind, rune) {
	switch tok.Kind {
	case composer.KindSlash:
		return CompleteSlash, '/'
	case composer.KindSkill:
		return CompleteSkill, '$'
	case composer.KindMention:
		return CompleteFile, '@'
	default:
		return -1, 0
	}
}

// Move 上下移动选中项（循环）。
func (m *CompletionMenu) Move(delta int) {
	if !m.Visible || len(m.Items) == 0 {
		return
	}
	m.Cursor = (m.Cursor + delta + len(m.Items)) % len(m.Items)
}

// Current 返回当前选中的候选。
func (m *CompletionMenu) Current() (Completion, bool) {
	if !m.Visible || m.Cursor < 0 || m.Cursor >= len(m.Items) {
		return Completion{}, false
	}
	return m.Items[m.Cursor], true
}

// Render 渲染补全浮层。
func (m *CompletionMenu) Render(width int) []string {
	if !m.Visible || len(m.Items) == 0 {
		return nil
	}
	start := 0
	// 光标超出可视区时滚动，让选中项始终可见。
	if m.Cursor >= CompletionMaxHeight {
		start = m.Cursor - CompletionMaxHeight + 1
	}
	end := start + CompletionMaxHeight
	if end > len(m.Items) {
		end = len(m.Items)
	}

	var lines []string
	for i := start; i < end; i++ {
		item := m.Items[i]
		icon := completionIcon(item.Kind)
		pointer := "  "
		if i == m.Cursor {
			pointer = "❯ "
		}
		text := pointer + icon + " " + item.Label
		if item.Hint != "" {
			text += "  " + Dim + item.Hint + Reset
		}
		if i == m.Cursor {
			text = FgGreen + Bold + text + Reset
		}
		lines = append(lines, Wrap(text, width)...)
	}
	// 始终给出操作提示：只有一条候选时用户更需要知道「按什么确认」，
	// 否则容易以为它只是预览。
	hint := "  Tab/Enter 补全 · Esc 关闭"
	if len(m.Items) > 1 {
		hint = "  ↑/↓ 选择 · Tab/Enter 补全 · Esc 关闭"
	}
	lines = append(lines, Dim+hint+Reset)
	return lines
}

// completionIcon 返回候选类型图标。
func completionIcon(kind CompletionKind) string {
	switch kind {
	case CompleteSlash:
		return "/"
	case CompleteSkill:
		return "$"
	case CompleteFile:
		return "@"
	default:
		return "·"
	}
}

// ---------- 内置的候选来源 ----------

// FuncCompleter 用函数提供候选（便于宿主注入）。
type FuncCompleter struct {
	Slash func(prefix string, limit int) []Completion
	Skill func(prefix string, limit int) []Completion
	File  func(prefix string, limit int) []Completion
}

// Complete 实现 Completer。
func (f *FuncCompleter) Complete(kind CompletionKind, prefix string, limit int) []Completion {
	switch kind {
	case CompleteSlash:
		if f.Slash != nil {
			return f.Slash(prefix, limit)
		}
	case CompleteSkill:
		if f.Skill != nil {
			return f.Skill(prefix, limit)
		}
	case CompleteFile:
		if f.File != nil {
			return f.File(prefix, limit)
		}
	}
	return nil
}

// MatchPrefix 是候选过滤的统一实现：前缀匹配优先，其次包含匹配。
//
// 命令名很短，模糊匹配反而让「/co」匹配到「/compact」和「/config」
// 之外的无关项；这里用朴素的前缀 + 包含两档，行为可预期。
func MatchPrefix(candidates []Completion, prefix string, limit int) []Completion {
	prefix = strings.ToLower(strings.TrimSpace(prefix))
	var exact, contains []Completion
	for _, c := range candidates {
		name := strings.ToLower(c.Label)
		switch {
		case prefix == "":
			exact = append(exact, c)
		case strings.HasPrefix(name, prefix):
			exact = append(exact, c)
		case strings.Contains(name, prefix):
			contains = append(contains, c)
		}
	}
	out := append(exact, contains...)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// ListFiles 返回工作区里匹配 prefix 的文件候选。
//
// 只做浅层扫描（当前目录 + 一层子目录）：补全不是文件浏览器，
// 递归整个仓库在大型项目上会明显卡顿，而用户输入的往往是
// 相对路径的开头几个字符。
func ListFiles(root, prefix string, limit int) []Completion {
	root = strings.TrimSpace(root)
	if root == "" {
		return nil
	}
	prefix = filepath.ToSlash(strings.TrimSpace(prefix))

	// 把 prefix 里的目录部分拆出来作为扫描起点。
	dirPart := ""
	if idx := strings.LastIndex(prefix, "/"); idx >= 0 {
		dirPart = prefix[:idx+1]
	}
	scanDir := filepath.Join(root, filepath.FromSlash(strings.TrimSuffix(dirPart, "/")))
	namePrefix := strings.TrimPrefix(prefix, dirPart)

	entries, err := os.ReadDir(scanDir)
	if err != nil {
		return nil
	}
	var out []Completion
	for _, e := range entries {
		name := e.Name()
		// 跳过隐藏文件与常见的重目录：它们在补全列表里只会挤占位置。
		if strings.HasPrefix(name, ".") {
			continue
		}
		if e.IsDir() && isNoisyDir(name) {
			continue
		}
		if !strings.HasPrefix(strings.ToLower(name), strings.ToLower(namePrefix)) {
			continue
		}
		insert := dirPart + name
		hint := "文件"
		if e.IsDir() {
			insert += "/"
			hint = "目录"
		}
		out = append(out, Completion{
			Insert: insert,
			Label:  insert,
			Hint:   hint,
			Kind:   CompleteFile,
		})
	}
	// 目录优先：用户多半想继续往目录里走。
	sort.SliceStable(out, func(i, j int) bool {
		di := strings.HasPrefix(out[i].Hint, "目录")
		dj := strings.HasPrefix(out[j].Hint, "目录")
		if di != dj {
			return di
		}
		return out[i].Label < out[j].Label
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// isNoisyDir 是补全里不值得展示的目录名。
func isNoisyDir(name string) bool {
	switch name {
	case "node_modules", "vendor", "target", "dist", "build", ".git":
		return true
	}
	return false
}
