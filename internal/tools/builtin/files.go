package builtin

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/diff"
	"os"
	"path/filepath"
	"strings"
)

// ReadTool 读取文件内容并附带行号
// Root 是工作区根目录：模型给的相对路径按它解析，避免落到进程启动目录。
type ReadTool struct{ Root string }

func (t *ReadTool) SetWorkspaceRoot(root string) { t.Root = root }

// CloneWithRoot 产出绑定指定根的独立副本（并行会话不能共享可写根）。
func (t *ReadTool) CloneWithRoot(root string) any { return &ReadTool{Root: root} }

type ReadInput struct {
	FilePath string `json:"file_path"`
	Offset   int    `json:"offset,omitempty"`
	Limit    int    `json:"limit,omitempty"`
}

func (t *ReadTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:           "read",
		Category:       "代码操作",
		DisplayTitle:   "read",
		Icon:           "file-text",
		Description:    "读取指定路径文件的文本内容，附带行号，支持按行分页。",
		ReadOnly:       true,
		Destructive:    false,
		ConcurrentSafe: true,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"file_path": map[string]interface{}{"type": "string", "description": "文件的绝对路径或相对路径"},
				"offset":    map[string]interface{}{"type": "integer", "description": "起始行号（从 1 开始）"},
				"limit":     map[string]interface{}{"type": "integer", "description": "最多读取的行数，默认 2000"},
			},
			"required": []string{"file_path"},
		},
	}
}

func (t *ReadTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var input ReadInput
	if err := json.Unmarshal(rawInput, &input); err != nil {
		return "", fmt.Errorf("invalid read input: %w", err)
	}
	if input.FilePath == "" {
		return "", fmt.Errorf("file_path cannot be empty")
	}
	input.FilePath = tools.ResolvePath(t.Root, input.FilePath)

	info, err := os.Stat(input.FilePath)
	if err != nil {
		return "", fmt.Errorf("cannot read file %q: %w", input.FilePath, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("%q is a directory, not a regular file", input.FilePath)
	}

	file, err := os.Open(input.FilePath)
	if err != nil {
		return "", fmt.Errorf("failed to open file %q: %w", input.FilePath, err)
	}
	defer file.Close()

	offset := input.Offset
	if offset <= 0 {
		offset = 1
	}
	limit := input.Limit
	if limit <= 0 {
		limit = 2000
	}

	scanner := bufio.NewScanner(file)
	// 允许单行大文本 (最长 1MB)
	buf := make([]byte, 64*1024)
	scanner.Buffer(buf, 1024*1024)

	var sb strings.Builder
	currentLine := 0
	collected := 0

	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		default:
		}

		currentLine++
		if currentLine < offset {
			continue
		}
		if collected >= limit {
			break
		}

		sb.WriteString(fmt.Sprintf("%6d\t%s\n", currentLine, scanner.Text()))
		collected++
	}

	if err := scanner.Err(); err != nil && err != io.EOF {
		return "", fmt.Errorf("error reading %q: %w", input.FilePath, err)
	}

	return sb.String(), nil
}

// WriteTool 全量原子写入文件
// Root 是工作区根目录：模型给的相对路径按它解析。
type WriteTool struct{ Root string }

func (t *WriteTool) SetWorkspaceRoot(root string) { t.Root = root }

// CloneWithRoot 产出绑定指定根的独立副本。
func (t *WriteTool) CloneWithRoot(root string) any { return &WriteTool{Root: root} }

type WriteInput struct {
	FilePath string `json:"file_path"`
	Content  string `json:"content"`
}

func (t *WriteTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:           "write",
		Category:       "代码操作",
		DisplayTitle:   "write",
		Icon:           "file-plus",
		Description:    "全量写入文件内容。若目录不存在将自动创建；采用临时文件重命名实现原子写入。",
		ReadOnly:       false,
		Destructive:    true,
		ConcurrentSafe: false,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"file_path": map[string]interface{}{"type": "string", "description": "写入的目标文件路径"},
				"content":   map[string]interface{}{"type": "string", "description": "要写入的完整文本内容"},
			},
			"required": []string{"file_path", "content"},
		},
	}
}

func (t *WriteTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var input WriteInput
	if err := json.Unmarshal(rawInput, &input); err != nil {
		return "", fmt.Errorf("invalid write input: %w", err)
	}
	if input.FilePath == "" {
		return "", fmt.Errorf("file_path cannot be empty")
	}
	input.FilePath = tools.ResolvePath(t.Root, input.FilePath)

	// 写前镜像：撤销依赖它还原到本轮开始前的状态（未配置 sink 时是空操作）。
	tools.CapturePreImage(ctx, input.FilePath)

	dir := filepath.Dir(input.FilePath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", fmt.Errorf("failed to create directory %q: %w", dir, err)
	}

	// 写入临时文件后原子重命名
	tmpFile, err := os.CreateTemp(dir, ".zcode-write-tmp-*")
	if err != nil {
		return "", fmt.Errorf("failed to create temp file: %w", err)
	}
	tmpName := tmpFile.Name()
	defer os.Remove(tmpName) // 若未重命名成功则自动清理

	if _, err := tmpFile.WriteString(input.Content); err != nil {
		tmpFile.Close()
		return "", fmt.Errorf("failed to write content to temp file: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return "", fmt.Errorf("failed to close temp file: %w", err)
	}

	if err := os.Rename(tmpName, input.FilePath); err != nil {
		return "", fmt.Errorf("failed to atomicaly rename %q to %q: %w", tmpName, input.FilePath, err)
	}

	return fmt.Sprintf("File successfully written to %s (%d bytes)", input.FilePath, len(input.Content)), nil
}

// EditTool 严格唯一匹配替换
// Root 是工作区根目录：模型给的相对路径按它解析。
type EditTool struct{ Root string }

func (t *EditTool) SetWorkspaceRoot(root string) { t.Root = root }

// CloneWithRoot 产出绑定指定根的独立副本。
func (t *EditTool) CloneWithRoot(root string) any { return &EditTool{Root: root} }

type EditInput struct {
	FilePath   string `json:"file_path"`
	OldString  string `json:"old_string"`
	NewString  string `json:"new_string"`
	ReplaceAll bool   `json:"replace_all,omitempty"`
}

func (t *EditTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:           "edit",
		Category:       "代码操作",
		DisplayTitle:   "edit",
		Icon:           "file-pen",
		Description:    "精确替换文件中的特定文本段落。old_string 必须在文件中全局唯一匹配，否则报错拒绝。",
		ReadOnly:       false,
		Destructive:    false,
		ConcurrentSafe: false,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"file_path":   map[string]interface{}{"type": "string", "description": "目标文件路径"},
				"old_string":  map[string]interface{}{"type": "string", "description": "被替换的原文本（必须完全精确匹配）"},
				"new_string":  map[string]interface{}{"type": "string", "description": "替换后的新文本"},
				"replace_all": map[string]interface{}{"type": "boolean", "description": "是否替换所有出现的旧字符串，默认 false"},
			},
			"required": []string{"file_path", "old_string", "new_string"},
		},
	}
}

func (t *EditTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var input EditInput
	if err := json.Unmarshal(rawInput, &input); err != nil {
		return "", fmt.Errorf("invalid edit input: %w", err)
	}
	if input.FilePath == "" {
		return "", fmt.Errorf("file_path cannot be empty")
	}
	if input.OldString == "" {
		return "", fmt.Errorf("old_string cannot be empty")
	}
	if input.OldString == input.NewString {
		return "", fmt.Errorf("new_string is identical to old_string; no edit performed")
	}
	input.FilePath = tools.ResolvePath(t.Root, input.FilePath)

	contentBytes, err := os.ReadFile(input.FilePath)
	if err != nil {
		return "", fmt.Errorf("failed to read file %q for editing: %w", input.FilePath, err)
	}
	content := string(contentBytes)

	count := strings.Count(content, input.OldString)
	if count == 0 {
		return "", fmt.Errorf("old_string not found in %s; ensure exact character and whitespace match", input.FilePath)
	}
	if !input.ReplaceAll && count > 1 {
		return "", fmt.Errorf("old_string appears %d times in %s; edit requires uniqueness. Provide more surrounding context lines or set replace_all=true", count, input.FilePath)
	}

	var newContent string
	if input.ReplaceAll {
		newContent = strings.ReplaceAll(content, input.OldString, input.NewString)
	} else {
		newContent = strings.Replace(content, input.OldString, input.NewString, 1)
	}

	// 原子写入
	writeTool := &WriteTool{}
	writePayload, _ := json.Marshal(WriteInput{
		FilePath: input.FilePath,
		Content:  newContent,
	})
	if _, err := writeTool.Execute(ctx, writePayload); err != nil {
		return "", err
	}

	diffText, _ := diff.ComputeUnified(input.FilePath, input.FilePath, content, newContent, 2)
	return fmt.Sprintf("Successfully edited %s (replaced %d occurrence(s)):\n%s", input.FilePath, count, diffText), nil
}
