package ui

import (
	"image"
	"testing"

	"github.com/egoist/mygo/ui"
)

// 本文件是 Git 图谱弹窗的真实渲染验收：用 mygo 无头 Tester 把弹窗画出来，
// 断言标题、提交行、泳道像素都真的落在图上，而不只是数据层算对。
//
// 语义测试在 pkg/gitgraph 与 git_graph_test.go；这里只回答「画出来对不对」。

func TestGitGraphDialog_RendersRowsAndLanes(t *testing.T) {
	_, state, tt := openGitGraph(t, true)
	defer savePNG(t, "/tmp/cofellow_git_graph.png", tt.Image())

	// 弹窗标题与四列表头必须出现。
	for _, want := range []string{"Git 图谱", "描述", "日期", "作者", "提交"} {
		if !tt.HasText(want) {
			t.Errorf("missing text %q in git graph dialog", want)
		}
	}

	// 测试仓库的提交主题必须渲染出来（不再被挤成省略号）。
	if !tt.HasText("merge feature") {
		t.Fatalf("expected merge commit subject on screen, got %v", tt.Texts())
	}
	if !tt.HasText("first") {
		t.Errorf("expected root commit subject on screen")
	}

	// 泳道区域必须真的画上了饱和色像素。
	app := &ChatApp{}
	app.mu.Lock()
	lanes := state.Graph.LaneCount
	app.mu.Unlock()
	if lanes < 2 {
		t.Fatalf("test fixture should produce >= 2 lanes, got %d", lanes)
	}

	img := tt.Image()
	if !hasSaturatedPixels(img, 200, 900, 60, 700) {
		t.Fatal("no lane pixels painted in the graph column")
	}
}

func TestGitGraphDialog_LightTheme(t *testing.T) {
	_, _, tt := openGitGraph(t, false)
	defer savePNG(t, "/tmp/cofellow_git_graph_light.png", tt.Image())

	if !tt.HasText("Git 图谱") {
		t.Fatal("light theme git graph dialog is missing")
	}
}

func TestGitGraphDialog_ClickRowExpandsDetail(t *testing.T) {
	app, state, tt := openGitGraph(t, true)

	app.mu.Lock()
	first := state.Commits[0]
	app.mu.Unlock()

	// 用完整哈希定位详情（详情里显示全哈希，列表里是短哈希）。
	if err := tt.Click(first.Subject); err != nil {
		if err := tt.Click(first.ShortHash()); err != nil {
			t.Fatalf("click commit row: %v", err)
		}
	}
	tt.Frame()

	app.mu.Lock()
	expanded := state.ExpandedHash
	app.mu.Unlock()
	if expanded != first.Hash {
		t.Fatalf("ExpandedHash = %q, want %q", expanded, first.Hash)
	}
	if !tt.HasText(first.Hash) {
		t.Error("detail panel should show the full commit hash")
	}

	// 再点一次同一行应收起。
	if err := tt.Click(first.Subject); err != nil {
		_ = tt.Click(first.ShortHash())
	}
	tt.Frame()
	app.mu.Lock()
	stillExpanded := state.ExpandedHash
	app.mu.Unlock()
	if stillExpanded != "" {
		t.Errorf("clicking the same row again should collapse it, got %q", stillExpanded)
	}
}

// hasSaturatedPixels 在给定区域内找「颜色明显饱和」的像素：
// 泳道用的是 primary/purple/success/warning，与灰阶背景差异很大。
func hasSaturatedPixels(img *image.RGBA, x0, x1, y0, y1 int) bool {
	if img == nil {
		return false
	}
	b := img.Bounds()
	if x1 > b.Max.X {
		x1 = b.Max.X
	}
	if y1 > b.Max.Y {
		y1 = b.Max.Y
	}
	for x := x0; x < x1; x++ {
		for y := y0; y < y1; y++ {
			c := img.RGBAAt(x, y)
			r, g, bl := int(c.R), int(c.G), int(c.B)
			if r+g+bl < 90 {
				continue
			}
			hi, lo := r, r
			for _, v := range []int{g, bl} {
				if v > hi {
					hi = v
				}
				if v < lo {
					lo = v
				}
			}
			if hi-lo > 24 {
				return true
			}
		}
	}
	return false
}

func TestGitGraphDialog_EscapeCloses(t *testing.T) {
	app, _, tt := openGitGraph(t, true)

	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	app.mu.Lock()
	open := app.GitGraphOpen
	app.mu.Unlock()
	if open {
		t.Error("Escape should close the git graph dialog")
	}

	// 关掉之后必须还能重新打开（不能因为状态没同步而卡死）。
	app.OpenGitGraph()
	tt.Frame()
	app.mu.Lock()
	reopened := app.GitGraphOpen
	app.mu.Unlock()
	if !reopened {
		t.Error("dialog should reopen after being closed with Escape")
	}
}
