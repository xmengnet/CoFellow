package flow

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/pkg/mermaid/render"
)

// TestCorpus parses and renders Mermaid's own flowchart corpus. It is opt-in
// because the corpus lives outside this repository:
//
//	COFELLOW_FLOW_CORPUS=~/VSCode/mermaid/e2e/diagrams/flowchart go test ./pkg/mermaid/flow/ -run TestCorpus
func TestCorpus(t *testing.T) {
	dir := os.Getenv("COFELLOW_FLOW_CORPUS")
	if dir == "" {
		t.Skip("set COFELLOW_FLOW_CORPUS to the mermaid flowchart corpus directory")
	}
	var files []string
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if strings.HasSuffix(path, ".mmd") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatalf("no .mmd files under %s", dir)
	}
	th := render.DefaultTheme(false)
	failures := 0
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		d, err := Parse(string(data))
		if err != nil {
			failures++
			t.Logf("parse %s: %v", filepath.Base(file), err)
			continue
		}
		svg, err := Render(d, th)
		if err != nil {
			failures++
			t.Logf("render %s: %v", filepath.Base(file), err)
			continue
		}
		if _, err := ui.ParseSVG([]byte(svg)); err != nil {
			failures++
			t.Logf("svg %s: %v", filepath.Base(file), err)
		}
	}
	if failures > 0 {
		t.Fatalf("%d of %d corpus diagrams failed", failures, len(files))
	}
	t.Logf("rendered %d corpus diagrams", len(files))
}
