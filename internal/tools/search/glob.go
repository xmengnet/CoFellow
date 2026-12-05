package search

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"liyp.cc/cofellow/internal/tools"
	"path/filepath"
	"sort"
	"strings"
)

// GlobTool 快速按通配符查找匹配的文件路径
// Root 是工作区根目录：未显式给 path 时以它为搜索起点。
type GlobTool struct{ Root string }

func (t *GlobTool) SetWorkspaceRoot(root string) { t.Root = root }

// CloneWithRoot 产出绑定指定根的独立副本。
func (t *GlobTool) CloneWithRoot(root string) any { return &GlobTool{Root: root} }

func (t *GlobTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:           "glob",
		Category:       "检索定位",
		DisplayTitle:   "glob",
		Icon:           "file-search",
		Description:    "快速按 Glob 通配符模式 (支持 *, **, ?) 递归查找工程内的匹配文件路径，自动忽略 .git, node_modules 等干扰目录。",
		ReadOnly:       true,
		Destructive:    false,
		ConcurrentSafe: true,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"pattern": map[string]interface{}{
					"type":        "string",
					"description": "Glob 通配符模式，例如 '**/*.go', 'src/**/*.ts', 'config.*'",
				},
				"path": map[string]interface{}{
					"type":        "string",
					"description": "起始搜索根目录，默认为当前目录 '.'",
				},
				"max_results": map[string]interface{}{
					"type":        "integer",
					"description": "最多返回的结果文件数，默认 100",
				},
			},
			"required": []string{"pattern"},
		},
	}
}

type GlobInput struct {
	Pattern    string `json:"pattern"`
	Path       string `json:"path,omitempty"`
	MaxResults int    `json:"max_results,omitempty"`
}

func (t *GlobTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var input GlobInput
	if err := json.Unmarshal(rawInput, &input); err != nil {
		return "", fmt.Errorf("invalid glob input: %w", err)
	}

	pattern := strings.TrimSpace(input.Pattern)
	if pattern == "" {
		return "", fmt.Errorf("pattern cannot be empty")
	}

	searchRoot := input.Path
	if searchRoot == "" {
		searchRoot = "."
	}
	searchRoot = tools.ResolvePath(t.Root, searchRoot)

	maxResults := input.MaxResults
	if maxResults <= 0 {
		maxResults = 100
	}

	var matches []string

	err := filepath.WalkDir(searchRoot, func(p string, d fs.DirEntry, err error) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		if err != nil {
			return nil
		}

		if d.IsDir() {
			name := d.Name()
			if DefaultIgnoredDirs[name] {
				return filepath.SkipDir
			}
			return nil
		}

		relPath, err := filepath.Rel(searchRoot, p)
		if err != nil {
			relPath = p
		}

		if MatchGlob(pattern, relPath) {
			matches = append(matches, filepath.ToSlash(relPath))
			if len(matches) >= maxResults {
				return fs.SkipAll
			}
		}
		return nil
	})

	if err != nil && err != fs.SkipAll && err != context.Canceled {
		return "", fmt.Errorf("glob search failed: %w", err)
	}

	if len(matches) == 0 {
		return fmt.Sprintf("No files matching pattern %q found in %s", pattern, searchRoot), nil
	}

	sort.Strings(matches)
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Found %d file(s) matching %q:\n", len(matches), pattern))
	for _, m := range matches {
		sb.WriteString(m)
		sb.WriteString("\n")
	}

	return strings.TrimRight(sb.String(), "\n"), nil
}
