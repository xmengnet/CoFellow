package search

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"liyp.cc/cofellow/internal/tools"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// GrepTool 在工程中执行极速多文件正则/关键字搜索
// Root 是工作区根目录：未显式给 path 时以它为搜索起点。
type GrepTool struct{ Root string }

func (t *GrepTool) SetWorkspaceRoot(root string) { t.Root = root }

// CloneWithRoot 产出绑定指定根的独立副本。
func (t *GrepTool) CloneWithRoot(root string) any { return &GrepTool{Root: root} }

func (t *GrepTool) Metadata() tools.ToolMetadata {
	return tools.ToolMetadata{
		Name:           "grep",
		Category:       "检索定位",
		DisplayTitle:   "grep",
		Icon:           "search",
		Description:    "在目录树的文本文件中通过正则表达式或关键字快速搜索，输出包含匹配项的文件名、行号与该行内容。自动忽略二进制文件与 .git 等依赖目录。",
		ReadOnly:       true,
		Destructive:    false,
		ConcurrentSafe: true,
		Parameters: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"pattern": map[string]interface{}{
					"type":        "string",
					"description": "要搜索的正则表达式或关键字",
				},
				"path": map[string]interface{}{
					"type":        "string",
					"description": "起始搜索根目录，默认为当前目录 '.'",
				},
				"include": map[string]interface{}{
					"type":        "string",
					"description": "文件通配符筛选条件 (如 '*.go', '*.ts')",
				},
				"case_sensitive": map[string]interface{}{
					"type":        "boolean",
					"description": "是否大小写敏感，默认 false (大小写不敏感)",
				},
				"max_matches": map[string]interface{}{
					"type":        "integer",
					"description": "最多返回的匹配条数，默认 100",
				},
			},
			"required": []string{"pattern"},
		},
	}
}

type GrepInput struct {
	Pattern       string `json:"pattern"`
	Path          string `json:"path,omitempty"`
	Include       string `json:"include,omitempty"`
	CaseSensitive bool   `json:"case_sensitive,omitempty"`
	MaxMatches    int    `json:"max_matches,omitempty"`
}

type GrepMatch struct {
	File    string
	LineNum int
	Line    string
}

func (t *GrepTool) Execute(ctx context.Context, rawInput json.RawMessage) (string, error) {
	var input GrepInput
	if err := json.Unmarshal(rawInput, &input); err != nil {
		return "", fmt.Errorf("invalid grep input: %w", err)
	}

	pat := strings.TrimSpace(input.Pattern)
	if pat == "" {
		return "", fmt.Errorf("pattern cannot be empty")
	}

	if !input.CaseSensitive && !strings.HasPrefix(pat, "(?i)") {
		pat = "(?i)" + pat
	}

	re, err := regexp.Compile(pat)
	if err != nil {
		return "", fmt.Errorf("invalid regular expression %q: %w", pat, err)
	}

	searchRoot := input.Path
	if searchRoot == "" {
		searchRoot = "."
	}
	searchRoot = tools.ResolvePath(t.Root, searchRoot)

	maxMatches := input.MaxMatches
	if maxMatches <= 0 {
		maxMatches = 100
	}

	var matches []GrepMatch

	walkErr := filepath.WalkDir(searchRoot, func(p string, d fs.DirEntry, err error) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		if err != nil {
			return nil
		}

		if d.IsDir() {
			if DefaultIgnoredDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}

		relPath, err := filepath.Rel(searchRoot, p)
		if err != nil {
			relPath = p
		}
		relPath = filepath.ToSlash(relPath)

		if input.Include != "" && !MatchGlob(input.Include, relPath) {
			return nil
		}

		// 跳过二进制文件
		if IsBinaryFile(p) {
			return nil
		}

		file, err := os.Open(p)
		if err != nil {
			return nil
		}
		defer file.Close()

		scanner := bufio.NewScanner(file)
		// 支持单行长文本
		scanner.Buffer(make([]byte, 64*1024), 512*1024)

		lineNum := 0
		for scanner.Scan() {
			lineNum++
			lineText := scanner.Text()
			if re.MatchString(lineText) {
				matches = append(matches, GrepMatch{
					File:    relPath,
					LineNum: lineNum,
					Line:    strings.TrimSpace(lineText),
				})
				if len(matches) >= maxMatches {
					return fs.SkipAll
				}
			}
		}

		return nil
	})

	if walkErr != nil && walkErr != fs.SkipAll && walkErr != context.Canceled {
		return "", fmt.Errorf("grep search failed: %w", walkErr)
	}

	if len(matches) == 0 {
		return fmt.Sprintf("No matches found for %q in %s", input.Pattern, searchRoot), nil
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Found %d match(es) for %q:\n", len(matches), input.Pattern))
	for _, m := range matches {
		sb.WriteString(fmt.Sprintf("%s:%d: %s\n", m.File, m.LineNum, m.Line))
	}

	return strings.TrimRight(sb.String(), "\n"), nil
}
