package search

import (
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
)

// DefaultFileListLimit 单次文件枚举的硬上限，避免超大仓库拖慢 UI。
const DefaultFileListLimit = 5000

// ListWorkspaceFiles 返回工作区内的相对文件路径（斜杠分隔），供 @ 提及菜单使用。
// 只做目录遍历，不读取文件内容；跳过依赖/版本库目录与隐藏目录。
func ListWorkspaceFiles(root string, limit int) []string {
	if strings.TrimSpace(root) == "" {
		return nil
	}
	if limit <= 0 {
		limit = DefaultFileListLimit
	}

	var files []string
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if path == root {
				return nil
			}
			if DefaultIgnoredDirs[name] || strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || strings.HasPrefix(name, ".") {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return nil
		}
		files = append(files, filepath.ToSlash(rel))
		if len(files) >= limit {
			return fs.SkipAll
		}
		return nil
	})

	sort.Strings(files)
	return files
}

// FilterFilePaths 对文件路径做大小写不敏感的匹配与排序：
//  1. 子串命中优先，路径越短、基名命中越靠前；
//  2. 子序列命中次之；
//  3. 其余丢弃。
func FilterFilePaths(files []string, query string, limit int) []string {
	q := strings.ToLower(strings.TrimSpace(query))
	if limit <= 0 {
		limit = 20
	}
	if q == "" {
		if len(files) > limit {
			return append([]string(nil), files[:limit]...)
		}
		return append([]string(nil), files...)
	}

	type scored struct {
		path  string
		score int
	}
	var matches []scored
	for _, p := range files {
		lower := strings.ToLower(p)
		base := strings.ToLower(filepath.Base(p))
		score, ok := fileMatchScore(lower, base, q)
		if !ok {
			continue
		}
		matches = append(matches, scored{path: p, score: score})
	}

	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score < matches[j].score
		}
		return matches[i].path < matches[j].path
	})

	if len(matches) > limit {
		matches = matches[:limit]
	}
	out := make([]string, len(matches))
	for i, m := range matches {
		out[i] = m.path
	}
	return out
}

func fileMatchScore(lowerPath, lowerBase, q string) (int, bool) {
	if idx := strings.Index(lowerBase, q); idx >= 0 {
		return idx, true
	}
	if idx := strings.Index(lowerPath, q); idx >= 0 {
		return 100 + idx + len(lowerPath), true
	}
	if gaps, ok := subsequenceGaps(lowerPath, q); ok {
		return 1000 + gaps + len(lowerPath), true
	}
	return 0, false
}

// subsequenceGaps 判断 query 是否为 path 的子序列，返回跳过字符数。
func subsequenceGaps(path, query string) (int, bool) {
	q := []rune(query)
	i := 0
	gaps := 0
	for _, r := range path {
		if i < len(q) && r == q[i] {
			i++
			continue
		}
		if i > 0 {
			gaps++
		}
	}
	return gaps, i == len(q)
}
