package search

import (
	"io/fs"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
)

// DefaultFileListLimit 单次文件枚举的硬上限，避免超大仓库拖慢 UI。
const DefaultFileListLimit = 5000

// WorkspaceEntry 是工作区索引里的一条文件或文件夹。
// Path 始终用斜杠分隔且不带末尾斜杠；展示/插入时由调用方决定是否补 "/"。
type WorkspaceEntry struct {
	Path  string
	IsDir bool
}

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

// ListWorkspaceEntries 返回工作区内的文件与文件夹条目，供 @ 提及菜单使用。
// 与 ListWorkspaceFiles 的遍历规则一致：跳过依赖/版本库目录与隐藏目录，不读文件内容。
func ListWorkspaceEntries(root string, limit int) []WorkspaceEntry {
	if strings.TrimSpace(root) == "" {
		return nil
	}
	if limit <= 0 {
		limit = DefaultFileListLimit
	}

	var entries []WorkspaceEntry
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if p == root {
				return nil
			}
			if DefaultIgnoredDirs[name] || strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			rel, relErr := filepath.Rel(root, p)
			if relErr != nil {
				return nil
			}
			entries = append(entries, WorkspaceEntry{Path: filepath.ToSlash(rel), IsDir: true})
			if len(entries) >= limit {
				return fs.SkipAll
			}
			return nil
		}
		if !d.Type().IsRegular() || strings.HasPrefix(name, ".") {
			return nil
		}
		rel, relErr := filepath.Rel(root, p)
		if relErr != nil {
			return nil
		}
		entries = append(entries, WorkspaceEntry{Path: filepath.ToSlash(rel)})
		if len(entries) >= limit {
			return fs.SkipAll
		}
		return nil
	})

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Path < entries[j].Path
	})
	return entries
}

// FilterWorkspaceEntries 对文件/文件夹条目做大小写不敏感的匹配与排序：
//   - 空 query：文件优先，再按路径排序；
//   - 有 query：复用 fileMatchScore 的子串/子序列规则，同分时文件优先。
func FilterWorkspaceEntries(entries []WorkspaceEntry, query string, limit int) []WorkspaceEntry {
	q := strings.ToLower(strings.TrimSpace(query))
	if limit <= 0 {
		limit = 20
	}
	if q == "" {
		out := append([]WorkspaceEntry(nil), entries...)
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].IsDir != out[j].IsDir {
				return !out[i].IsDir
			}
			return out[i].Path < out[j].Path
		})
		if len(out) > limit {
			out = out[:limit]
		}
		return out
	}

	type scored struct {
		entry WorkspaceEntry
		score int
	}
	matches := make([]scored, 0, len(entries))
	for _, entry := range entries {
		lower := strings.ToLower(entry.Path)
		base := strings.ToLower(path.Base(entry.Path))
		score, ok := fileMatchScore(lower, base, q)
		if !ok {
			continue
		}
		matches = append(matches, scored{entry: entry, score: score})
	}

	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score < matches[j].score
		}
		if matches[i].entry.IsDir != matches[j].entry.IsDir {
			return !matches[i].entry.IsDir
		}
		return matches[i].entry.Path < matches[j].entry.Path
	})

	if len(matches) > limit {
		matches = matches[:limit]
	}
	out := make([]WorkspaceEntry, len(matches))
	for i, m := range matches {
		out[i] = m.entry
	}
	return out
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
	// 中文 query 不走子序列：逐字符子序列对 CJK 过宽（「型置」会命中
	// 「模型设置」），中文用户预期的是连续子串命中。
	if containsHan(q) {
		return 0, false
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

func containsHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}
