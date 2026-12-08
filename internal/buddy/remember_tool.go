package buddy

// remember_tool.go：伙伴主动记忆的唯一入口。
//
// 为什么只做一个工具：lobehub 那套记忆工具面向「记忆管理」场景（多 query
// 检索、分层写入、身份增删改），而伙伴的场景是「和用户聊天」。一个 remember
// 覆盖「记住我不喜欢 X」这类显式请求就够了，其余交给后台提炼与画像蒸馏。
// 工具越多，模型误用的机会越大。
//
// 为什么由 Go 决定能写什么类型：如果把 type 完全交给模型，它会把「项目正在
// 改记忆系统」这类进展也写进伙伴记忆，而那本该属于项目库。这里只放行
// user / feedback / reference —— 它们是「关于用户」的稳定事实。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"liyp.cc/cofellow/internal/memory/store"
	"liyp.cc/cofellow/internal/tools"
)

// rememberTool 把一条关于用户的事实写进伙伴自己的记忆库。
type rememberTool struct {
	home  *Home
	store *store.MemoryStore
}

// rememberInput 是工具入参。
type rememberInput struct {
	Fact  string `json:"fact"`
	Title string `json:"title"`
	Type  string `json:"type"`
	Slug  string `json:"slug"`
}

// allowedRememberTypes 是伙伴可以主动记录的记忆类型。
//
// project 被排除：项目进展、约束与决策属于项目记忆，不该由「和伙伴的对话」
// 决定。reference 保留：外部链接（文档、看板）通常是用户级、跨项目的。
var allowedRememberTypes = map[store.MemoryType]bool{
	store.TypeUser:      true,
	store.TypeFeedback:  true,
	store.TypeReference: true,
}

func (t *rememberTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:         "Remember",
		Category:     "伙伴",
		DisplayTitle: "记住这件事",
		Icon:         "brain",
		Description: "把关于用户的稳定事实记进你的长期记忆（下一轮生效）。" +
			"只用于「用户是谁、希望你怎么工作」这类跨会话仍然成立的事实，" +
			"例如称呼偏好、沟通风格、常用技术栈。不要记项目进展、临时任务状态、代码细节或密钥——" +
			"项目进展属于项目记忆，会由后台整理写入。同一个主题请复用已有 slug，不要制造重复条目。",
		ReadOnly:       false,
		ConcurrentSafe: true,
		Parameters: objSchema(map[string]any{
			"fact":  strProp("要记住的事实本身（必填，一到两句，写成独立完整的陈述，不要用代词指代用户）。"),
			"title": strProp("简短标题，用于列表展示。"),
			"type":  strProp("类型：user（用户身份/偏好）| feedback（对工作方式的纠正或确认）| reference（外部链接）。省略时为 user。"),
			"slug":  strProp("可选：记忆的稳定标识（只允许字母数字、- 和 _）。同一主题复用同一个 slug，会覆盖旧内容而不是新增。"),
		}, "fact"),
	}
}

func (t *rememberTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var in rememberInput
	if err := json.Unmarshal(rawInput, &in); err != nil {
		return "", fmt.Errorf("invalid Remember input: %w", err)
	}

	fact := strings.TrimSpace(in.Fact)
	if fact == "" {
		return "", fmt.Errorf("fact cannot be empty")
	}

	typ := store.MemoryType(strings.TrimSpace(in.Type))
	if typ == "" {
		typ = store.TypeUser
	}
	if !allowedRememberTypes[typ] {
		return "", fmt.Errorf("type %q is not allowed here: only user / feedback / reference belong to buddy memory; project facts go to project memory", typ)
	}

	slug := sanitizeSlug(in.Slug)
	if slug == "" {
		slug = deriveSlug(firstNonEmpty(in.Title, fact), fact)
	}

	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = truncateRunes(fact, 40)
	}
	description := truncateRunes(fact, 100)

	entry := &store.MemoryEntry{
		Name:        slug,
		Title:       title,
		Description: description,
		Type:        typ,
		Content:     fact,
	}
	// 同一 slug 覆盖而不是新增：这是「不膨胀」的第一道闸。
	//
	// 哈希兜底的 slug 每次都会算出一模一样的结果（同一句 fact），所以重复
	// 说同一件事仍是覆盖；但换个说法就会变成新文件 —— 因此再补一道：如果
	// 已存在描述完全相同或事实正文包含关系的条目，就并到那一条上。
	if existing := t.findEquivalent(description, fact); existing != "" {
		entry.Name = strings.TrimSuffix(existing, ".md")
		entry.Filename = existing
	}
	if err := t.store.SaveMemory(entry); err != nil {
		return "", fmt.Errorf("failed to save memory: %w", err)
	}

	out, _ := json.Marshal(map[string]string{
		"status":   "remembered",
		"slug":     slug,
		"filename": slug + ".md",
		"note":     "下一轮生效；用户可以在设置里编辑或删除。",
	})
	return string(out), nil
}

// findEquivalent 找一条与新事实等价的已有记忆，返回其文件名。
//
// 判定故意保守：描述完全相同、或新旧正文互相包含。宁可漏判（多留一条），
// 也不要误判把两条不同的事实合成一条 —— 记忆丢失比记忆冗余严重得多。
func (t *rememberTool) findEquivalent(description, fact string) string {
	files, err := t.store.ListFiles()
	if err != nil {
		return ""
	}
	desc := strings.TrimSpace(description)
	newBody := strings.TrimSpace(fact)
	for _, f := range files {
		if desc != "" && strings.TrimSpace(f.Description) == desc {
			return f.Filename
		}
	}
	for _, f := range files {
		entry, loadErr := t.store.LoadMemory(f.Filename)
		if loadErr != nil {
			continue
		}
		oldBody := strings.TrimSpace(entry.Content)
		if oldBody == "" || newBody == "" {
			continue
		}
		if strings.Contains(oldBody, newBody) || strings.Contains(newBody, oldBody) {
			return f.Filename
		}
	}
	return ""
}

// firstNonEmpty 返回第一个非空字符串。
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// deriveSlug 从标题派生标识；纯中文标题派生不出 ASCII 时可读前缀 + 内容哈希兜底。
//
// 为什么需要哈希兜底：用户与模型都可能给中文标题（「称呼与语气偏好」），
// 而 slugFromText 只保留 ASCII —— 直接失败会让「记住我不喜欢被称呼为您」
// 这种最典型的用法不可用。
func deriveSlug(text, fact string) string {
	if s := slugFromText(text); s != "" {
		return s
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(fact)))
	return "memo-" + hex.EncodeToString(sum[:4])
}

// slugFromText 从标题或事实里派生一个 kebab-case 标识。
//
// 只保留 ASCII 字母数字：文件名要跨平台稳定，中文 slug 在 Windows 与
// 某些同步工具上容易出问题。派生失败时调用方会要求模型显式给 slug。
func slugFromText(text string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(text) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			prevDash = false
		default:
			if !prevDash && b.Len() > 0 {
				b.WriteByte('-')
				prevDash = true
			}
		}
		if b.Len() >= 48 {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}

// sanitizeSlug 把入参收敛成安全的文件名片段。
func sanitizeSlug(slug string) string {
	slug = strings.ToLower(strings.TrimSpace(slug))
	var b strings.Builder
	for _, r := range slug {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), "-_")
}
