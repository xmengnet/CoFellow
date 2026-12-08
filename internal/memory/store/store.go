package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

// MemoryType 记忆分类
type MemoryType string

const (
	TypeUser      MemoryType = "user"      // 用户画像、技术栈偏好
	TypeFeedback  MemoryType = "feedback"  // 行为规范纠偏 (包含 Why 与 How to apply)
	TypeProject   MemoryType = "project"   // 独立项目背景与业务约束
	TypeReference MemoryType = "reference" // 外部系统指针与链接
)

// MemoryMetadata YAML Frontmatter 内部的元数据
type MemoryMetadata struct {
	Type MemoryType `yaml:"type"`
}

// MemoryFrontmatter YAML 头结构
type MemoryFrontmatter struct {
	Name        string         `yaml:"name"`
	Description string         `yaml:"description"`
	Metadata    MemoryMetadata `yaml:"metadata"`
}

// MemoryEntry 完整记忆实体
type MemoryEntry struct {
	Filename    string     `json:"filename"`    // 如 "prefer-pure-go.md"
	Name        string     `json:"name"`        // slug，如 "prefer-pure-go"
	Description string     `json:"description"` // 摘要
	Type        MemoryType `json:"type"`        // 分类
	Content     string     `json:"content"`     // Markdown 正文
	Title       string     `json:"title"`       // 在 MEMORY.md 索引中展示的中文/英文标题
}

// MemoryManifestItem 供轻量 Selector 模型评估的条目摘要
type MemoryManifestItem struct {
	Filename    string     `json:"filename"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Type        MemoryType `json:"type"`
}

// MemoryFileInfo 是设置页浏览用的记忆文件摘要。
// 与 MemoryManifestItem 的区别：带标题、更新时间与绝对路径，供 UI 排序/展示/打开，
// 不参与召回评估，因此不替换 ListManifest。
type MemoryFileInfo struct {
	Filename    string     `json:"filename"`
	Name        string     `json:"name"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	Type        MemoryType `json:"type"`
	UpdatedAt   time.Time  `json:"updatedAt"`
	Path        string     `json:"path"`
}

// MemoryStore 统一管理项目记忆的本地文件化存储
type MemoryStore struct {
	mu      sync.RWMutex
	baseDir string // 指向 memory 目录，如 ~/.zcode/cli/memories/projects/<hash>/memory/
}

// NewMemoryStore 初始化 MemoryStore
func NewMemoryStore(baseDir string) (*MemoryStore, error) {
	if err := os.MkdirAll(baseDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create memory directory %q: %w", baseDir, err)
	}
	return &MemoryStore{
		baseDir: baseDir,
	}, nil
}

// ComputeProjectHash 计算项目工作区路径的标准哈希（Sha256 前 16 位），匹配 ZCode 规范
func ComputeProjectHash(workspacePath string) string {
	cleaned := filepath.Clean(workspacePath)
	hash := sha256.Sum256([]byte(cleaned))
	return hex.EncodeToString(hash[:8])
}

// BaseDir 获取记忆根目录绝对路径
func (s *MemoryStore) BaseDir() string {
	return s.baseDir
}

// SaveMemory 保存或更新单个记忆文件，并同步更新 MEMORY.md 索引
func (s *MemoryStore) SaveMemory(entry *MemoryEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if entry.Name == "" {
		return fmt.Errorf("memory name cannot be empty")
	}
	if entry.Filename == "" {
		entry.Filename = entry.Name + ".md"
	}
	if !strings.HasSuffix(entry.Filename, ".md") {
		entry.Filename += ".md"
	}
	if entry.Title == "" {
		entry.Title = entry.Name
	}

	// 1. 组装 Frontmatter
	fm := MemoryFrontmatter{
		Name:        entry.Name,
		Description: entry.Description,
		Metadata: MemoryMetadata{
			Type: entry.Type,
		},
	}
	fmBytes, err := yaml.Marshal(fm)
	if err != nil {
		return fmt.Errorf("failed to marshal frontmatter: %w", err)
	}

	var buf bytes.Buffer
	buf.WriteString("---\n")
	buf.Write(fmBytes)
	buf.WriteString("---\n\n")
	buf.WriteString(strings.TrimSpace(entry.Content))
	buf.WriteString("\n")

	filePath := filepath.Join(s.baseDir, entry.Filename)
	if err := os.WriteFile(filePath, buf.Bytes(), 0644); err != nil {
		return fmt.Errorf("failed to write memory file %q: %w", filePath, err)
	}

	// 2. 同步更新 MEMORY.md 索引
	return s.updateMemoryIndexLocked(entry)
}

// LoadMemory 读取并解析单个记忆文件
func (s *MemoryStore) LoadMemory(filename string) (*MemoryEntry, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	filePath := filepath.Join(s.baseDir, filename)
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to read memory file %q: %w", filePath, err)
	}

	return parseMemoryFile(filename, data)
}

// ListManifest 遍历扫描所有记忆文件的 Frontmatter，生成用于 Selector 评估的轻量条目清单
func (s *MemoryStore) ListManifest() ([]MemoryManifestItem, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	entries, err := os.ReadDir(s.baseDir)
	if err != nil {
		return nil, fmt.Errorf("failed to list memory directory: %w", err)
	}

	var items []MemoryManifestItem
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") || entry.Name() == "MEMORY.md" {
			continue
		}

		filePath := filepath.Join(s.baseDir, entry.Name())
		data, err := os.ReadFile(filePath)
		if err != nil {
			continue
		}

		mem, err := parseMemoryFile(entry.Name(), data)
		if err != nil {
			continue
		}

		items = append(items, MemoryManifestItem{
			Filename:    mem.Filename,
			Name:        mem.Name,
			Description: mem.Description,
			Type:        mem.Type,
		})
	}
	return items, nil
}

// ListFiles 遍历记忆目录，返回设置页浏览所需的完整摘要（含 mtime 与绝对路径）。
//
// 与 ListManifest 不同：这里需要展示更新时间与打开文件，所以额外读取文件信息；
// MEMORY.md 是索引而不是一条记忆，浏览列表里跳过它。解析失败的文件也跳过，
// 避免一条损坏的手工记忆让整个列表报错。
func (s *MemoryStore) ListFiles() ([]MemoryFileInfo, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	entries, err := os.ReadDir(s.baseDir)
	if err != nil {
		return nil, fmt.Errorf("failed to list memory directory: %w", err)
	}

	items := make([]MemoryFileInfo, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") || entry.Name() == "MEMORY.md" {
			continue
		}

		filePath := filepath.Join(s.baseDir, entry.Name())
		info, err := entry.Info()
		if err != nil {
			continue
		}
		data, err := os.ReadFile(filePath)
		if err != nil {
			continue
		}
		mem, err := parseMemoryFile(entry.Name(), data)
		if err != nil {
			continue
		}

		items = append(items, MemoryFileInfo{
			Filename:    mem.Filename,
			Name:        mem.Name,
			Title:       mem.Title,
			Description: mem.Description,
			Type:        mem.Type,
			UpdatedAt:   info.ModTime(),
			Path:        filePath,
		})
	}

	// 最近更新的排在前面；同一时间戳按文件名稳定排序。
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].UpdatedAt.Equal(items[j].UpdatedAt) {
			return items[i].Filename < items[j].Filename
		}
		return items[i].UpdatedAt.After(items[j].UpdatedAt)
	})
	return items, nil
}

// LoadIndexContent 获取 MEMORY.md 的完整文本（注入 System Prompt 使用）
func (s *MemoryStore) LoadIndexContent() (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	indexPath := filepath.Join(s.baseDir, "MEMORY.md")
	data, err := os.ReadFile(indexPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	return string(data), nil
}

// IndexRevision 返回 MEMORY.md 的版本号（mtime，纳秒）。
//
// 供提示词侧判断索引是否变化：Extraction / Dream 在会话中途重写索引后，
// 下一轮可以重读；没变化时调用方继续用缓存，保证提示词逐字稳定。
// 文件不存在返回 0（视为「没有索引」，不必反复重试）。
func (s *MemoryStore) IndexRevision() int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()

	info, err := os.Stat(filepath.Join(s.baseDir, "MEMORY.md"))
	if err != nil {
		return 0
	}
	return info.ModTime().UnixNano()
}

// 索引注入的尺寸上限，与原版 ZCode 的 index-content.ts 一致：
// 索引本身只该是「一行一条指针」，超限说明有人把正文写进了 MEMORY.md。
const (
	MemoryIndexLineLimit = 200
	MemoryIndexCharLimit = 25_000
	// 被截断处附带的首行预览上限（含省略号）。
	memoryIndexPreviewMax = 80
)

var (
	// 开头的 YAML frontmatter 不属于索引正文。
	leadingFrontmatterRe = regexp.MustCompile(`(?s)^---\s*\n.*?\n---\s*\n?`)
	// 顶层 HTML 注释对模型无意义，注入前剥掉（原版同样处理）。
	htmlCommentRe = regexp.MustCompile(`(?s)<!--.*?-->`)
)

// FormattedIndexContent 返回可直接注入提示词的索引正文。
//
// 超限时截断并在末尾附一条警告，让模型知道「索引不全，别据此断定
// 某条记忆不存在」。完全为空时返回空串（调用方据此跳过注入）。
//
// 关键：同一份文件在同一次调用里结果稳定，调用方据此保证系统提示词
// 逐轮不变（前缀缓存的前提）。
func (s *MemoryStore) FormattedIndexContent() (string, error) {
	raw, err := s.LoadIndexContent()
	if err != nil || raw == "" {
		return "", err
	}
	// 索引超限时不能按文件顺序砍尾巴：后写入的 user/feedback 常排在末尾，
	// 正好是被截掉的那批。manifest 提供每行的记忆类型，用于决定谁先被省略。
	manifest, manifestErr := s.ListManifest()
	if manifestErr != nil {
		manifest = nil
	}
	return FormatMemoryIndexContentWithManifest(raw, manifest), nil
}

// IndexStatus 描述 MEMORY.md 相对注入上限的状态。
//
// 供宿主判断「索引已经装不下」并主动触发整理：注入侧只能截断，
// 真正让索引收敛必须靠合并记忆条目，这需要调用方拿到可判定的信号。
type IndexStatus struct {
	// Lines / Chars 是索引正文（剥掉 frontmatter 与注释后）的规模。
	Lines int
	Chars int
	// OverLimit 表示注入时会发生截断。
	OverLimit bool
	// OmittedLines 是超限时会被省略的指针行数（不超限时为 0）。
	OmittedLines int
}

// IndexStatus 返回当前索引相对注入上限的状态。
//
// 读失败按「没有索引」处理，与 FormattedIndexContent 的容错口径一致：
// 索引是辅助上下文，不能因为它让调用方失败。
func (s *MemoryStore) IndexStatus() (IndexStatus, error) {
	raw, err := s.LoadIndexContent()
	if err != nil || raw == "" {
		return IndexStatus{}, err
	}
	trimmed := normalizeIndexSource(raw)
	if trimmed == "" {
		return IndexStatus{}, nil
	}
	lines := indexBodyLines(trimmed)
	status := IndexStatus{Lines: len(lines), Chars: len(trimmed)}
	if len(lines) > MemoryIndexLineLimit || len(trimmed) > MemoryIndexCharLimit {
		status.OverLimit = true
		status.OmittedLines = len(lines) - MemoryIndexLineLimit
		if status.OmittedLines < 0 {
			// 行数没超、只有字节超：省略条数无法从行数推出，至少报 1。
			status.OmittedLines = 1
		}
	}
	return status, nil
}

// normalizeIndexSource 做注入前的清洗：去 BOM、统一换行、剥 frontmatter 与顶层注释。
func normalizeIndexSource(content string) string {
	trimmed := strings.TrimPrefix(content, "\ufeff")
	trimmed = strings.ReplaceAll(trimmed, "\r\n", "\n")
	trimmed = leadingFrontmatterRe.ReplaceAllString(trimmed, "")
	trimmed = htmlCommentRe.ReplaceAllString(trimmed, "")
	return strings.TrimSpace(trimmed)
}

// indexBodyLines 返回非空的索引行，供规模统计与重排使用。
func indexBodyLines(trimmed string) []string {
	raw := strings.Split(trimmed, "\n")
	lines := make([]string, 0, len(raw))
	for _, l := range raw {
		if s := strings.TrimSpace(l); s != "" {
			lines = append(lines, s)
		}
	}
	return lines
}

// indexTypePriority 是截断时保留记忆指针的优先级，数字越小越先保住。
//
// 取舍依据「丢了以后能不能重新得到」：
//   - user / feedback：用户偏好与行为纠偏，丢了模型就会重犯同样的错；
//   - project：项目约束，虽然仓库里也写了，但读到的成本更高；
//   - reference：外部链接与指针，最容易被重新发现。
//
// 未知类型排在 project 之后、reference 之前：宁可保住来路不明的条目，
// 也不要因为类型解析失败而把它丢掉。
func indexTypePriority(t MemoryType) int {
	switch t {
	case TypeUser:
		return 0
	case TypeFeedback:
		return 1
	case TypeProject:
		return 2
	case "":
		return 3
	case TypeReference:
		return 4
	default:
		return 3
	}
}

// indexLineFilename 从 "- [title](file.md) — hook" 里取出文件名。
// 解析不出来时返回空串，调用方按未知类型处理。
func indexLineFilename(line string) string {
	open := strings.Index(line, "](")
	if open < 0 {
		return ""
	}
	rest := line[open+2:]
	close := strings.Index(rest, ")")
	if close <= 0 {
		return ""
	}
	return strings.TrimSpace(rest[:close])
}

// prioritizeIndexLines 在索引超限时按类型重要性重排指针行。
//
// 为什么必须重排而不是只改截断位置：updateMemoryIndexLocked 永远把新条目
// 追加到末尾，而截断砍的正是末尾。不重排的话，越新的记忆越早被丢掉，
// 恰好与「越新越重要」相反。
//
// 契约：只在超限时重排（未超限必须逐字返回原顺序，前缀缓存依赖确定性）；
// 同一输入多次调用结果必须完全一致 —— 同优先级内按文件名稳定排序。
func prioritizeIndexLines(content string, manifest []MemoryManifestItem) string {
	lines := indexBodyLines(content)
	if len(lines) <= MemoryIndexLineLimit && len(content) <= MemoryIndexCharLimit {
		return content
	}

	typeByFile := make(map[string]MemoryType, len(manifest))
	for _, m := range manifest {
		typeByFile[m.Filename] = m.Type
	}

	type keyedLine struct {
		line  string
		key   int
		order int
	}
	keyed := make([]keyedLine, 0, len(lines))
	for i, l := range lines {
		fn := indexLineFilename(l)
		keyed = append(keyed, keyedLine{line: l, key: indexTypePriority(typeByFile[fn]), order: i})
	}
	sort.SliceStable(keyed, func(i, j int) bool {
		if keyed[i].key != keyed[j].key {
			return keyed[i].key < keyed[j].key
		}
		return keyed[i].order < keyed[j].order
	})

	ordered := make([]string, 0, len(keyed))
	for _, k := range keyed {
		ordered = append(ordered, k.line)
	}
	return strings.Join(ordered, "\n")
}

// compactIndexLines 压缩索引行的描述部分，保留每一条指针。
//
// 索引行的格式是 "- [标题](file.md) — 描述"。超限时优先把描述截短，
// 而不是整行丢弃：模型仍然知道「有这样一条记忆」，需要时可以自己去读；
// 指针丢失则是彻底的信息损失，实测 184 条的记忆库会丢掉 15%。
//
// 档位要一直探到 0：中文 UTF-8 每字 3 字节，而长标题 + 文件名的前缀
// 动辄上百字节，184 条的纯前缀就能吃掉 17KB 预算 —— 只试到 24 字符
// 仍然超限，会白走压缩再退回丢弃。档位按 rune 递减，最终一定能收敛到
// 「只留指针」。
func compactIndexLines(lines []string) string {
	if len(lines) == 0 {
		return ""
	}

	for _, limit := range []int{60, 40, 24, 16, 12, 8, 4, 0} {
		out := make([]string, 0, len(lines))
		for _, l := range lines {
			out = append(out, compactIndexLine(l, limit))
		}
		joined := strings.Join(out, "\n")
		if len(joined) <= MemoryIndexCharLimit {
			return joined
		}
	}
	return ""
}

// compactIndexLine 把单行的描述截到 maxDesc 个字符（按 rune 计，避免切碎 UTF-8）。
//
// 不是标准索引行（没有 "](" 或没有描述分隔符）时原样返回：格式异常的行
// 不该被这里的压缩逻辑改写成更奇怪的样子。
func compactIndexLine(line string, maxDesc int) string {
	open := strings.Index(line, "](")
	if open < 0 {
		return line
	}
	sep := strings.Index(line[open:], ") — ")
	if sep < 0 {
		// 也接受 "-" 分隔的写法，但要求两侧有空白，避免误伤文件名里的连字符。
		sep = strings.Index(line[open:], ") - ")
		if sep < 0 {
			return line
		}
	}
	sep += open
	// sep 指向 ")" 的位置。
	prefix := line[:sep+1]
	desc := strings.TrimSpace(line[sep+1:])
	// 去掉分隔符（— 或 -）与空白。
	desc = strings.TrimLeft(desc, "—- \t")
	if maxDesc <= 0 {
		return prefix
	}
	runes := []rune(desc)
	if len(runes) <= maxDesc {
		return prefix + " — " + desc
	}
	return prefix + " — " + string(runes[:maxDesc]) + "…"
}

// FormatMemoryIndexContent 按原版口径格式化 / 截断索引正文。
func FormatMemoryIndexContent(content string) string {
	return FormatMemoryIndexContentWithManifest(content, nil)
}

// FormatMemoryIndexContentWithManifest 在格式化时按记忆类型决定截断时的保留顺序。
//
// 收敛分两级，顺序不能颠倒：
//  1. 先压缩每条指针的描述（hook），保住「所有条目都可见」——模型至少知道
//     这条记忆存在，可以自己去读；指针缺失比描述变短严重得多。
//  2. 压缩后仍超限才按类型丢弃指针，reference 先丢。
//
// manifest 为空时退化为「按文件原顺序截断」（与原版一致）。
func FormatMemoryIndexContentWithManifest(content string, manifest []MemoryManifestItem) string {
	trimmed := normalizeIndexSource(content)
	if trimmed == "" {
		return ""
	}
	if len(manifest) > 0 {
		trimmed = prioritizeIndexLines(trimmed, manifest)
	}

	lines := strings.Split(trimmed, "\n")
	if len(lines) <= MemoryIndexLineLimit && len(trimmed) <= MemoryIndexCharLimit {
		return trimmed
	}

	// 第 1 级：压缩描述，保留全部指针。
	if compacted := compactIndexLines(lines); compacted != "" {
		cl := strings.Split(compacted, "\n")
		if len(cl) <= MemoryIndexLineLimit && len(compacted) <= MemoryIndexCharLimit {
			// 描述被截短后必须告知模型：否则它会以为这就是记忆的完整摘要，
			// 据以判断「不相关」而漏掉本该读的条目。
			return compacted + "\n\n> NOTES: MEMORY.md 已超限，索引描述被自动压缩以保住全部指针。" +
				"描述仅供定位，判断相关性前请用 read 读取对应文件；" +
				"整理时优先合并语义重复的条目，而不是继续追加。"
		}
		lines = cl
	}

	// 第 2 级：仍超限，按现有顺序（已按类型优先级排过）丢弃尾部指针。
	lineCount := len(lines)
	charCount := len(strings.Join(lines, "\n"))
	lineTruncated := lineCount > MemoryIndexLineLimit
	charTruncated := charCount > MemoryIndexCharLimit
	truncated := strings.Join(lines, "\n")
	if lineTruncated {
		truncated = strings.Join(lines[:MemoryIndexLineLimit], "\n")
	}
	if len(truncated) > MemoryIndexCharLimit {
		// 优先在字符上限处分行的位置切断，避免切在 UTF-8 中间。
		cut := strings.LastIndex(truncated[:MemoryIndexCharLimit], "\n")
		if cut <= 0 {
			cut = MemoryIndexCharLimit
		}
		truncated = truncated[:cut]
	}

	sizeDescription := formatIndexSizeDescription(lineTruncated, charTruncated, lineCount, charCount)
	retainedLines := 0
	if lineTruncated {
		retainedLines = len(strings.Split(truncated, "\n"))
	}
	omitted := ""
	full := strings.Join(lines, "\n")
	if rest := full[len(truncated):]; rest != "" {
		firstLine := strings.SplitN(strings.TrimPrefix(rest, "\n"), "\n", 2)[0]
		omitted = previewIndexLine(strings.TrimSpace(firstLine))
	}
	omittedDescription := "the rest of the file was cut off"
	switch {
	case retainedLines == 0:
		omittedDescription = fmt.Sprintf("everything after the first %d characters of line 1 was cut off", len(truncated))
	case lineCount-retainedLines > 0:
		omittedDescription = fmt.Sprintf("%d of %d lines were cut off, starting at line %d",
			lineCount-retainedLines, lineCount, retainedLines+1)
		if omitted != "" {
			omittedDescription += fmt.Sprintf(" (%q)", omitted)
		}
	}

	return truncated + "\n\n> WARNING: MEMORY.md is " + sizeDescription +
		". Only part of it was loaded: " + omittedDescription +
		". Keep index entries to one line under ~200 chars; move detail into topic files. " +
		"整理方式：合并语义重复或过期的条目，而不是继续追加新条目。"
}

// formatIndexSizeDescription 描述索引体积，便于模型判断截断程度。
func formatIndexSizeDescription(lineTruncated, charTruncated bool, lineCount, charCount int) string {
	switch {
	case charTruncated && !lineTruncated:
		return fmt.Sprintf("%d bytes (limit: %d bytes) — index entries are too long", charCount, MemoryIndexCharLimit)
	case lineTruncated && !charTruncated:
		return fmt.Sprintf("%d lines (limit: %d)", lineCount, MemoryIndexLineLimit)
	default:
		return fmt.Sprintf("%d lines and %d bytes", lineCount, charCount)
	}
}

// previewIndexLine 生成被截断首行的短预览；超长时停在词边界。
func previewIndexLine(line string) string {
	if len(line) <= memoryIndexPreviewMax {
		return line
	}
	cut := strings.LastIndex(line[:memoryIndexPreviewMax], " ")
	if cut <= 0 {
		cut = memoryIndexPreviewMax
	}
	return line[:cut] + "…"
}

// updateMemoryIndexLocked 更新 MEMORY.md 中的索引行
// DeleteMemory 删除指定记忆文件并同步从 MEMORY.md 索引中剔除对应指针行
func (s *MemoryStore) DeleteMemory(filename string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	filePath := filepath.Join(s.baseDir, filename)
	_ = os.Remove(filePath)

	indexPath := filepath.Join(s.baseDir, "MEMORY.md")
	indexBytes, err := os.ReadFile(indexPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	targetPattern := fmt.Sprintf("](%s)", filename)
	lines := strings.Split(string(indexBytes), "\n")
	var remaining []string
	for _, l := range lines {
		trimmed := strings.TrimSpace(l)
		if trimmed == "" {
			continue
		}
		if !strings.Contains(trimmed, targetPattern) {
			remaining = append(remaining, trimmed)
		}
	}

	var content string
	if len(remaining) > 0 {
		content = strings.Join(remaining, "\n") + "\n"
	}
	return os.WriteFile(indexPath, []byte(content), 0644)
}

func (s *MemoryStore) updateMemoryIndexLocked(entry *MemoryEntry) error {
	indexPath := filepath.Join(s.baseDir, "MEMORY.md")
	indexBytes, _ := os.ReadFile(indexPath)
	lines := strings.Split(string(indexBytes), "\n")

	newLine := fmt.Sprintf("- [%s](%s) — %s", entry.Title, entry.Filename, entry.Description)
	found := false
	var updatedLines []string

	targetPattern := fmt.Sprintf("](%s)", entry.Filename)
	for _, l := range lines {
		trimmed := strings.TrimSpace(l)
		if trimmed == "" {
			continue
		}
		if strings.Contains(trimmed, targetPattern) {
			updatedLines = append(updatedLines, newLine)
			found = true
		} else {
			updatedLines = append(updatedLines, trimmed)
		}
	}

	if !found {
		updatedLines = append(updatedLines, newLine)
	}

	content := strings.Join(updatedLines, "\n") + "\n"
	return os.WriteFile(indexPath, []byte(content), 0644)
}

var frontmatterRegexp = regexp.MustCompile(`(?s)^---\r?\n(.*?)\r?\n---\r?\n(.*)$`)

func parseMemoryFile(filename string, data []byte) (*MemoryEntry, error) {
	matches := frontmatterRegexp.FindSubmatch(data)
	if len(matches) < 3 {
		return nil, fmt.Errorf("file %q does not contain valid YAML frontmatter", filename)
	}

	rawFM := matches[1]
	body := string(matches[2])

	var fm MemoryFrontmatter
	if err := yaml.Unmarshal(rawFM, &fm); err != nil {
		return nil, fmt.Errorf("failed to parse YAML frontmatter in %q: %w", filename, err)
	}

	return &MemoryEntry{
		Filename:    filename,
		Name:        fm.Name,
		Description: fm.Description,
		Type:        fm.Metadata.Type,
		Content:     strings.TrimSpace(body),
		Title:       fm.Name,
	}, nil
}
