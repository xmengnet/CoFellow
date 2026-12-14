package gitgraph

import (
	"os"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/pkg/mermaid/render"
)

const sample = `gitGraph
    commit id: "init"
    branch feature
    checkout feature
    commit id: "feat-1" tag: "v0.1"
    commit id: "feat-2"
    checkout main
    commit id: "hotfix"
    merge feature id: "merge-feat" tag: "v0.2"
    commit id: "release"
`

func TestParseGraph(t *testing.T) {
	d, err := Parse(sample)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Commits) != 6 {
		t.Fatalf("commits = %d, want 6", len(d.Commits))
	}
	if len(d.Branches) != 2 {
		t.Fatalf("branches = %d, want 2", len(d.Branches))
	}
	merge := d.CommitByID("merge-feat")
	if merge == nil || len(merge.Parents) != 2 {
		t.Fatalf("merge commit = %+v", merge)
	}
	if d.CommitByID("feat-1").Tag != "v0.1" {
		t.Errorf("tag not parsed")
	}
	if _, err := Parse("gitGraph\n checkout nope\n"); err == nil {
		t.Error("checkout of an unknown branch should fail")
	}
}

func TestRenderGraph(t *testing.T) {
	d, err := Parse(sample)
	if err != nil {
		t.Fatal(err)
	}
	svg, err := Render(d, render.DefaultTheme(false))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ui.ParseSVG([]byte(svg)); err != nil {
		t.Fatalf("ParseSVG: %v", err)
	}
	os.MkdirAll("/tmp/cofellow-mermaid", 0o755)
	os.WriteFile("/tmp/cofellow-mermaid/gitgraph.svg", []byte(svg), 0o644)
}

func TestRenderEmpty(t *testing.T) {
	d, err := Parse("gitGraph\n")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Render(d, render.DefaultTheme(false)); err != nil {
		t.Fatal(err)
	}
}
