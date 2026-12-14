// Package gitgraph parses and draws Mermaid's gitGraph diagrams.
//
// It is a self-contained implementation of the DSL (commit / branch /
// checkout / merge / cherry-pick, directions LR and TB) and a small lane-based
// renderer: commits advance along the time axis, branches occupy lanes, and
// merges draw a curve from the merged branch. Output uses render.Doc and is
// safe for MyGo's SVG renderer.
package gitgraph

// Direction is the time axis of a git graph.
type Direction string

const (
	LR Direction = "LR"
	TB Direction = "TB"
)

// Branch is one branch lane.
type Branch struct {
	Name  string
	Lane  int
	Order int
	Head  string // commit id, "" before the first commit
}

// Commit is one commit node.
type Commit struct {
	ID      string
	Message string
	Tag     string
	Type    string // "", "NORMAL", "HIGHLIGHT", "REVERSE"
	Branch  string
	Parents []string
	Order   int
	Lane    int
	X, Y    float64
}

// Diagram is a parsed git graph.
type Diagram struct {
	Title     string
	Direction Direction
	Branches  []*Branch
	ByName    map[string]*Branch
	Commits   []*Commit
	Current   string
}

// BranchByName returns a branch or nil.
func (d *Diagram) BranchByName(name string) *Branch {
	if d == nil {
		return nil
	}
	return d.ByName[name]
}

// CommitByID returns a commit or nil.
func (d *Diagram) CommitByID(id string) *Commit {
	for _, c := range d.Commits {
		if c.ID == id {
			return c
		}
	}
	return nil
}
