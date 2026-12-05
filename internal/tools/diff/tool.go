package diff

import (
	"context"
	"encoding/json"
	"fmt"
	"liyp.cc/cofellow/internal/tools"
	"os"
)

// DiffTool 计算并展示文件差异
type DiffTool struct{}

func (t *DiffTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:           "diff",
		Category:       "代码操作",
		DisplayTitle:   "diff",
		Icon:           "diff",
		Description:    "计算并展示两个文件之间、或单个文件与新文本之间的统一差异 (Unified Diff / Hunk)。支持比较磁盘上的两个文件，或将磁盘文件与内存新文本进行对比。",
		ReadOnly:       true,
		Destructive:    false,
		ConcurrentSafe: true,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"file_path": map[string]interface{}{
					"type":        "string",
					"description": "原始基准文件路径",
				},
				"compare_path": map[string]interface{}{
					"type":        "string",
					"description": "要与之对比的另一个文件路径 (二选一)",
				},
				"new_content": map[string]interface{}{
					"type":        "string",
					"description": "直接传入待对比的修改后文本内容 (二选一)",
				},
				"context_lines": map[string]interface{}{
					"type":        "integer",
					"description": "差异块周围保留的上下文行数，默认 3",
				},
			},
			"required": []string{"file_path"},
		},
	}
}

type DiffInput struct {
	FilePath     string `json:"file_path"`
	ComparePath  string `json:"compare_path,omitempty"`
	NewContent   string `json:"new_content,omitempty"`
	ContextLines int    `json:"context_lines,omitempty"`
}

func (t *DiffTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var input DiffInput
	if err := json.Unmarshal(rawInput, &input); err != nil {
		return "", fmt.Errorf("invalid diff input: %w", err)
	}

	if input.FilePath == "" {
		return "", fmt.Errorf("file_path cannot be empty")
	}

	oldBytes, err := os.ReadFile(input.FilePath)
	if err != nil {
		return "", fmt.Errorf("failed to read base file %s: %w", input.FilePath, err)
	}
	oldContent := string(oldBytes)

	var newContent string
	var newLabel string

	if input.ComparePath != "" {
		newBytes, err := os.ReadFile(input.ComparePath)
		if err != nil {
			return "", fmt.Errorf("failed to read compare file %s: %w", input.ComparePath, err)
		}
		newContent = string(newBytes)
		newLabel = input.ComparePath
	} else if input.NewContent != "" {
		newContent = input.NewContent
		newLabel = input.FilePath + " (modified)"
	} else {
		return "", fmt.Errorf("must specify either compare_path or new_content for diff")
	}

	ctxLines := input.ContextLines
	if ctxLines <= 0 {
		ctxLines = 3
	}

	diffText, stats := ComputeUnified(input.FilePath, newLabel, oldContent, newContent, ctxLines)
	if stats.Added == 0 && stats.Deleted == 0 {
		return diffText, nil
	}

	return fmt.Sprintf("Summary: +%d / -%d lines changed across %d hunk(s)\n\n%s", stats.Added, stats.Deleted, len(stats.Hunks), diffText), nil
}
