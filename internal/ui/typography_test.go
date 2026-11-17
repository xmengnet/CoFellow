package ui

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestNoHardcodedTextFontSizes 防止 UI 代码重新引入裸字号。
// 所有 display.TextProps 的 FontSize 必须引用 internal/ui/typography 的语义角色
// （通过包内别名 FontCaption/FontSmall/...），否则字号会再次按页面漂移。
func TestNoHardcodedTextFontSizes(t *testing.T) {
	hardcoded := regexp.MustCompile(`FontSize:\s*[0-9]`)

	for _, dir := range []string{".", "components"} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("read dir %s: %v", dir, err)
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || filepath.Ext(name) != ".go" ||
				strings.HasPrefix(name, "_") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			path := filepath.Join(dir, name)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}
			if loc := hardcoded.FindIndex(data); loc != nil {
				t.Errorf("%s contains a hardcoded text font size; use a typography token instead", path)
			}
		}
	}
}
