package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// TestComposerBranchMenu_ScrollsLongBranchList 复现「分支下拉溢出」：
// 分支多时 Popover 面板会被窗口剩余空间裁短，列表必须在面板内部滚动，
// 末尾几行不能把面板背景甩在后面、直接画到输入框上（用户截图）。
func TestComposerBranchMenu_ScrollsLongBranchList(t *testing.T) {
	withTempHome(t)

	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatalf("write HEAD: %v", err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.NewTaskWithProject("proj_branch_menu", "CoFellow", repo)

	branches := []string{"main"}
	for i := 0; i < 20; i++ {
		branches = append(branches, fmt.Sprintf("feat/branch-%02d", i))
	}
	app.BranchChoices = branches
	// 时间设到未来，避免渲染时触发 RefreshBranches 把列表换回真实仓库分支。
	app.BranchChoicesAt = time.Now().Add(time.Hour)
	app.BranchMenuOpen = true

	// 窗口压到 760：输入框贴近底部，面板只剩约一屏的高度，
	// 完整列表放不下。旧实现会把尾部行画到面板外、垫在输入框上。
	tt := ui.NewTesterWith(app.View, 1180, 760, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	if !tt.HasText("切换分支") {
		t.Fatalf("branch menu should be open, texts=%v", tt.Texts())
	}
	for _, want := range []string{"feat/branch-00"} {
		if r, ok := tt.Find(want); !ok || r.H <= 0 {
			t.Fatalf("expected %q inside the visible list, got %+v (found=%v)", want, r, ok)
		}
	}

	// 末尾分支必须被滚动容器裁掉，而不是溢出面板背景。
	last := "feat/branch-19"
	if r, ok := tt.Find(last); ok && r.W > 0 && r.H > 0 {
		t.Fatalf("long list must scroll inside the menu, but %q is laid out at %+v", last, r)
	}

	// 滚轮滚到底后末尾分支出现，说明列表是在滚动而不是被丢弃。
	first, ok := tt.Find("feat/branch-00")
	if !ok {
		t.Fatalf("branch row is missing")
	}
	tt.Scroll(first.X+first.W/2, first.Y+first.H/2, 0, 4000)
	tt.Frame()
	tt.Frame()
	if r, ok := tt.Find(last); !ok || r.H <= 0 {
		t.Fatalf("scrolling to the end should reveal %q, got %+v (found=%v)", last, r, ok)
	}

	// 固定尾部「Git 图谱」不应被列表滚动带走。
	if _, ok := tt.Find("Git 图谱"); !ok {
		t.Fatalf("pinned graph row should stay visible, texts=%v", tt.Texts())
	}
}
