package diagram

import "strings"

// StripFrontmatter removes a leading YAML front-matter block and returns the
// diagram body plus its title. An unterminated block is left untouched so a
// missing closing --- does not silently swallow the source.
func StripFrontmatter(src string) (body, title string) {
	lines := strings.Split(src, "\n")
	i := 0
	for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
		i++
	}
	if i >= len(lines) || strings.TrimSpace(lines[i]) != "---" {
		return src, ""
	}
	j := i + 1
	for j < len(lines) && strings.TrimSpace(lines[j]) != "---" {
		k, v, ok := strings.Cut(lines[j], ":")
		if ok && strings.EqualFold(strings.TrimSpace(k), "title") {
			title = strings.Trim(strings.TrimSpace(v), `"'`)
		}
		j++
	}
	if j >= len(lines) {
		return src, title
	}
	return strings.Join(lines[j+1:], "\n"), title
}
