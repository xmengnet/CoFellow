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
	Filename    string     // 如 "prefer-pure-go.md"
	Name        string     // slug，如 "prefer-pure-go"
	Description string     // 摘要
	Type        MemoryType // 分类
	Content     string     // Markdown 正文
	Title       string     // 在 MEMORY.md 索引中展示的中文/英文标题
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
	Filename    string
	Name        string
	Title       string
	Description string
	Type        MemoryType
	UpdatedAt   time.Time
	Path        string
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
