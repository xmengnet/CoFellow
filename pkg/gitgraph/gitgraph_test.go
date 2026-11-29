package gitgraph

import (
	"strings"
	"testing"
	"time"
)

// commit 造一条测试提交。parents 按 git 的顺序（第一父是主线）。
func commit(hash string, parents ...string) Commit {
	return Commit{
		Hash:       hash,
		Parents:    parents,
		Subject:    "subject " + hash,
		AuthorName: "tester",
		AuthoredAt: time.Unix(1700000000, 0),
	}
}

func TestParseLog_Fields(t *testing.T) {
	// 真实 git log 的输出形状：字段用 \x00 分隔，记录用 \x1e 分隔。
	stdout := "aaa\x00bbb ccc\x00liyp\x001700000000\x00feat: 主题\x00HEAD -> main, tag: v1.0, origin/main\x1e" +
		"bbb\x00ccc\x00liyp\x001700000000\x00second\x00\x1e"

	commits := ParseLog(stdout)
	if len(commits) != 2 {
		t.Fatalf("len(commits) = %d, want 2", len(commits))
	}

	first := commits[0]
	if first.Hash != "aaa" {
		t.Errorf("Hash = %q, want aaa", first.Hash)
	}
	if got, want := len(first.Parents), 2; got != want {
		t.Fatalf("len(Parents) = %d, want %d", got, want)
	}
	if first.Parents[0] != "bbb" || first.Parents[1] != "ccc" {
		t.Errorf("Parents = %v, want [bbb ccc]", first.Parents)
	}
	if first.AuthorName != "liyp" {
		t.Errorf("AuthorName = %q", first.AuthorName)
	}
	if first.Subject != "feat: 主题" {
		t.Errorf("Subject = %q", first.Subject)
	}
	if got, want := first.AuthoredAt.Unix(), int64(1700000000); got != want {
		t.Errorf("AuthoredAt = %d, want %d", got, want)
	}

	// HEAD -> main 会同时产出 head 与 branch 两个引用。
	kinds := map[RefKind][]string{}
	for _, ref := range first.Refs {
		kinds[ref.Kind] = append(kinds[ref.Kind], ref.Name)
	}
	if names := kinds[RefHead]; len(names) != 1 || names[0] != "HEAD" {
		t.Errorf("head refs = %v, want [HEAD]", names)
	}
	if names := kinds[RefBranch]; len(names) != 1 || names[0] != "main" {
		t.Errorf("branch refs = %v, want [main]", names)
	}
	if names := kinds[RefTag]; len(names) != 1 || names[0] != "v1.0" {
		t.Errorf("tag refs = %v, want [v1.0]", names)
	}
	if names := kinds[RefRemote]; len(names) != 1 || names[0] != "origin/main" {
		t.Errorf("remote refs = %v, want [origin/main]", names)
	}

	// 第二条没有装饰引用，不能是 nil 崩溃点。
	if len(commits[1].Refs) != 0 {
		t.Errorf("second commit refs = %v, want none", commits[1].Refs)
	}
}

func TestParseLog_SkipsBlankRecords(t *testing.T) {
	if got := ParseLog("\x1e\x1e\x00\x00"); len(got) != 0 {
		t.Fatalf("ParseLog of blank output = %v, want empty", got)
	}
}

func TestParseLog_HandlesMissingTrailingFields(t *testing.T) {
	// 主题含空格、装饰为空，字段数不足也不能丢记录。
	commits := ParseLog("abc\x00\x00someone\x001700000000\x00只有一个字段\x1e")
	if len(commits) != 1 {
		t.Fatalf("len = %d, want 1", len(commits))
	}
	if commits[0].Subject != "只有一个字段" {
		t.Errorf("Subject = %q", commits[0].Subject)
	}
	if len(commits[0].Parents) != 0 {
		t.Errorf("Parents = %v, want none", commits[0].Parents)
	}
}

func TestParseDecorations_HeadDetached(t *testing.T) {
	// detached HEAD 只会输出 HEAD，不带箭头。
	refs := parseDecorations("HEAD")
	if len(refs) != 1 || refs[0].Kind != RefHead {
		t.Fatalf("refs = %+v, want single head", refs)
	}
}

func TestParseDecorations_Dedupes(t *testing.T) {
	refs := parseDecorations("main, main, refs/heads/main")
	if len(refs) != 1 {
		t.Fatalf("refs = %+v, want deduped single", refs)
	}
}

func TestParseDecorations_BareNameWithSlashIsRemote(t *testing.T) {
	refs := parseDecorations("origin/feature")
	if len(refs) != 1 || refs[0].Kind != RefRemote {
		t.Fatalf("refs = %+v, want remote", refs)
	}
}

func TestLayout_LinearHistorySingleLane(t *testing.T) {
	commits := []Commit{
		commit("c", "b"),
		commit("b", "a"),
		commit("a"),
	}
	res := Layout(commits)

	if res.LaneCount != 1 {
		t.Errorf("LaneCount = %d, want 1", res.LaneCount)
	}
	for i, lane := range res.Rows {
		if lane != 0 {
			t.Errorf("Rows[%d] = %d, want 0", i, lane)
		}
	}
	// 线性历史：每对相邻提交一条线，共 2 条。
	if got, want := len(res.Lines), 2; got != want {
		t.Errorf("len(Lines) = %d, want %d", got, want)
	}
}

func TestLayout_Empty(t *testing.T) {
	res := Layout(nil)
	if res.LaneCount != 1 {
		t.Errorf("LaneCount = %d, want 1", res.LaneCount)
	}
	if len(res.Rows) != 0 || len(res.Lines) != 0 {
		t.Errorf("empty layout should have no rows/lines, got %+v", res)
	}
}

func TestLayout_MergeUsesSecondLane(t *testing.T) {
	// 一次合并：m 有 b(主线) 与 a(分支) 两个 parent，b 也接回 a。
	commits := []Commit{
		commit("m", "b", "side"),
		commit("b", "base"),
		commit("side", "base"),
		commit("base"),
	}
	res := Layout(commits)

	if res.LaneCount < 2 {
		t.Fatalf("LaneCount = %d, want >= 2 for a merge", res.LaneCount)
	}
	if len(res.Lines) == 0 {
		t.Fatal("merge layout produced no lines")
	}
	// 至少有两条线跨列（合并线与分叉线）。
	crossLane := 0
	for _, line := range res.Lines {
		if line.From.Lane != line.To.Lane {
			crossLane++
		}
	}
	if crossLane == 0 {
		t.Error("expected at least one line crossing lanes")
	}
}

func TestLayout_ParentOutsideWindowTruncates(t *testing.T) {
	// 分页窗口外：最后一条提交的 parent 不在列表里，不能把线画到窗口底部。
	commits := []Commit{
		commit("b", "outside"),
		commit("a", "outside"),
	}
	res := Layout(commits)

	for _, line := range res.Lines {
		if line.To.Row >= len(commits) {
			t.Errorf("line ends at row %d beyond window of %d: %+v", line.To.Row, len(commits), line)
		}
	}
}

func TestLayout_Deterministic(t *testing.T) {
	commits := []Commit{
		commit("m", "b", "side"),
		commit("b", "base"),
		commit("side", "base"),
		commit("base"),
	}
	first := Layout(commits)
	second := Layout(commits)
	if first.LaneCount != second.LaneCount || len(first.Lines) != len(second.Lines) {
		t.Fatal("Layout is not deterministic")
	}
	for i := range first.Rows {
		if first.Rows[i] != second.Rows[i] {
			t.Fatalf("Rows[%d] differ: %d vs %d", i, first.Rows[i], second.Rows[i])
		}
	}
	for i := range first.Lines {
		if first.Lines[i] != second.Lines[i] {
			t.Fatalf("Lines[%d] differ: %+v vs %+v", i, first.Lines[i], second.Lines[i])
		}
	}
}

func TestBuild_Geometry(t *testing.T) {
	commits := []Commit{
		commit("b", "a"),
		commit("a"),
	}
	g := Build(commits)

	if g.Style.RowHeight != 42 {
		t.Errorf("RowHeight = %v, want 42", g.Style.RowHeight)
	}
	if got, want := g.LaneCount, 1; got != want {
		t.Errorf("LaneCount = %d, want %d", got, want)
	}
	if g.Width <= 0 || g.Height <= 0 {
		t.Errorf("Width/Height = %v/%v, want positive", g.Width, g.Height)
	}
	// 第一行节点在 TopPadding，二行相差一个 RowHeight。
	if got, want := g.Style.Y(0), float32(20); got != want {
		t.Errorf("Y(0) = %v, want %v", got, want)
	}
	if got, want := g.Style.Y(1)-g.Style.Y(0), float32(42); got != want {
		t.Errorf("row pitch = %v, want %v", got, want)
	}
	// 单泳道时，垂直线的控制点与端点重合。
	for _, line := range g.Lines {
		if line.X1 != line.X2 {
			t.Fatalf("expected vertical line, got %+v", line)
		}
		if line.CX1 != line.X1 || line.CY1 != line.Y1 {
			t.Errorf("vertical line control points should collapse, got %+v", line)
		}
	}
}

func TestBuild_CurveControlPoints(t *testing.T) {
	line := Line{
		From:        Point{Lane: 0, Row: 0},
		To:          Point{Lane: 1, Row: 1},
		Lane:        1,
		SourceHash:  "x",
		TargetHash:  "y",
		LockedFirst: true,
	}
	px := buildPixelLine(line, DefaultGraphStyle())

	if px.X1 == px.X2 {
		t.Fatal("expected a line crossing lanes")
	}
	// LockedFirst=true：控制点贴近起点一侧。
	if px.CY1 < px.Y1 || px.CY1 > px.Y2 {
		t.Errorf("CY1 = %v, want between %v and %v", px.CY1, px.Y1, px.Y2)
	}
	if len(px.Related) != 2 {
		t.Errorf("Related = %v, want 2 hashes", px.Related)
	}
}

func TestBuild_SelfLineHasSingleRelatedHash(t *testing.T) {
	line := Line{
		From:       Point{Lane: 0, Row: 0},
		To:         Point{Lane: 0, Row: 1},
		SourceHash: "same",
		TargetHash: "same",
	}
	px := buildPixelLine(line, DefaultGraphStyle())
	if len(px.Related) != 1 || px.Related[0] != "same" {
		t.Errorf("Related = %v, want [same]", px.Related)
	}
}

func TestGraphStyle_ZeroValueUsesDefaults(t *testing.T) {
	g := BuildWithStyle([]Commit{commit("a")}, GraphStyle{})
	if g.Style.RowHeight != 42 || g.Style.LaneGap != 18 {
		t.Errorf("style = %+v, want defaults", g.Style)
	}
}

func TestIsNoCommitsError(t *testing.T) {
	cases := []struct {
		stderr string
		want   bool
	}{
		{"fatal: your current branch 'main' does not have any commits yet", true},
		{"fatal: bad default revision 'HEAD'", true},
		{"fatal: ambiguous argument 'HEAD': unknown revision", true},
		{"fatal: not a git repository", false},
	}
	for _, tc := range cases {
		if got := isNoCommitsError(tc.stderr); got != tc.want {
			t.Errorf("isNoCommitsError(%q) = %v, want %v", tc.stderr, got, tc.want)
		}
	}
}

func TestFindRepoRoot(t *testing.T) {
	// 本仓库自身就是一个 Git 仓库：从子目录应能上溯到根。
	root, err := FindRepoRoot(".")
	if err != nil {
		t.Skipf("not in a git repo: %v", err)
	}
	if root == "" || !strings.Contains(root, "CoFellow") {
		t.Errorf("FindRepoRoot(.) = %q", root)
	}
	if !IsRepo(".") {
		t.Error("IsRepo(.) = false")
	}
}
