package tui

import (
	"testing"
)

func TestEditor_InsertAndText(t *testing.T) {
	e := NewEditor()
	e.Insert("你好")
	if got := e.Text(); got != "你好" {
		t.Fatalf("Text()=%q", got)
	}
	e.Insert("世界")
	if got := e.Text(); got != "你好世界" {
		t.Fatalf("Text()=%q", got)
	}
}

// TestEditor_MultilinePaste 钉住多行粘贴：不能把换行塞进同一行。
func TestEditor_MultilinePaste(t *testing.T) {
	e := NewEditor()
	e.Insert("第一行\n第二行\n第三行")
	if got := e.Text(); got != "第一行\n第二行\n第三行" {
		t.Fatalf("多行粘贴结果=%q", got)
	}
	// 光标应在最后一行末尾。
	row, col := e.Cursor()
	if row != 2 || col != len([]rune("第三行")) {
		t.Fatalf("光标在 (%d,%d)，期望 (2,%d)", row, col, len([]rune("第三行")))
	}
}

func TestEditor_NewLineSplitsAtCursor(t *testing.T) {
	e := NewEditor()
	e.Insert("abcd")
	e.MoveLeft()
	e.MoveLeft()
	e.NewLine()
	if got := e.Text(); got != "ab\ncd" {
		t.Fatalf("换行结果=%q", got)
	}
	if row, col := e.Cursor(); row != 1 || col != 0 {
		t.Fatalf("光标应在第二行行首，实际 (%d,%d)", row, col)
	}
}

// TestEditor_BackspaceAtLineStartMerges 行首退格应与上一行合并。
func TestEditor_BackspaceAtLineStartMerges(t *testing.T) {
	e := NewEditor()
	e.Insert("ab\ncd")
	e.MoveLineStart()
	e.Backspace()
	if got := e.Text(); got != "abcd" {
		t.Fatalf("合并结果=%q", got)
	}
	if row, col := e.Cursor(); row != 0 || col != 2 {
		t.Fatalf("光标应在合并点，实际 (%d,%d)", row, col)
	}
}

func TestEditor_DeleteAtLineEndMerges(t *testing.T) {
	e := NewEditor()
	e.Insert("ab\ncd")
	e.row, e.col = 0, 2 // 第一行行尾
	e.Delete()
	if got := e.Text(); got != "abcd" {
		t.Fatalf("合并结果=%q", got)
	}
}

// TestEditor_MoveUpDownWithinLines 多行内上下移动保持列位置。
func TestEditor_MoveUpDownWithinLines(t *testing.T) {
	e := NewEditor()
	e.Insert("abcdef\nghijkl")
	if moved := e.MoveUp(); !moved {
		t.Fatal("应能在行间上移")
	}
	if e.row != 0 {
		t.Fatalf("应在第 0 行，实际 %d", e.row)
	}
	// 列超长时要被夹到行尾。
	e.col = 6
	e.MoveDown()
	if e.row != 1 || e.col != 6 {
		t.Fatalf("下移后 (%d,%d)", e.row, e.col)
	}
}

// TestEditor_HistoryNavigation 覆盖历史翻页与草稿恢复。
func TestEditor_HistoryNavigation(t *testing.T) {
	e := NewEditor()

	e.Insert("第一条")
	e.Commit()
	e.Insert("第二条")
	e.Commit()
	if !e.IsEmpty() {
		t.Fatal("提交后编辑器应清空")
	}

	e.Insert("正在编辑")
	// 向上翻两条历史。
	e.MoveUp()
	if e.Text() != "第二条" {
		t.Fatalf("第一次上翻=%q", e.Text())
	}
	e.MoveUp()
	if e.Text() != "第一条" {
		t.Fatalf("第二次上翻=%q", e.Text())
	}
	// 再往上没有历史，应停在第一条。
	e.MoveUp()
	if e.Text() != "第一条" {
		t.Fatalf("顶部不应再变：%q", e.Text())
	}
	// 往下翻回草稿。
	e.MoveDown()
	e.MoveDown()
	if e.Text() != "正在编辑" {
		t.Fatalf("回到草稿失败：%q", e.Text())
	}
}

// TestEditor_DeleteWordBackward 覆盖 Ctrl+W。
func TestEditor_DeleteWordBackward(t *testing.T) {
	e := NewEditor()
	e.Insert("git commit -m 修复")
	e.DeleteWordBackward()
	if got := e.Text(); got != "git commit -m " {
		t.Fatalf("删词后=%q", got)
	}
	e.DeleteWordBackward()
	if got := e.Text(); got != "git commit " {
		t.Fatalf("删词后=%q", got)
	}
}

// TestEditor_CursorColumnCJK 光标列按显示宽度算，不是 rune 数。
func TestEditor_CursorColumnCJK(t *testing.T) {
	e := NewEditor()
	e.Insert("中文")
	if got := e.CursorColumn(); got != 4 {
		t.Fatalf("中文后光标列=%d，期望 4", got)
	}
	e.Insert("ab")
	if got := e.CursorColumn(); got != 6 {
		t.Fatalf("追加后光标列=%d，期望 6", got)
	}
}

// TestEditor_EmptyCommitDoesNotPolluteHistory 空白提交不进历史。
func TestEditor_EmptyCommitDoesNotPolluteHistory(t *testing.T) {
	e := NewEditor()
	e.Insert("   ")
	e.Commit()
	e.MoveUp()
	if e.Text() != "" {
		t.Fatalf("空白输入不应进入历史，翻出了 %q", e.Text())
	}
}

// TestContainer_StacksChildren 容器按顺序竖排。
func TestContainer_StacksChildren(t *testing.T) {
	c := NewContainer(NewText("a"), NewText("b"))
	lines := c.Render(20)
	if len(lines) != 2 || lines[0] != "a" || lines[1] != "b" {
		t.Fatalf("got %#v", lines)
	}
}

// TestContainer_CachesWhenClean 未变化时返回同一份缓存。
func TestContainer_CachesWhenClean(t *testing.T) {
	c := NewContainer(NewText("a"))
	first := c.Render(20)
	second := c.Render(20)
	if &first[0] != &second[0] {
		t.Error("未标脏时应返回同一份缓存，避免每帧重新分配")
	}
}

// TestStreamingText_AppendMarksDirty 追加后才重算。
func TestStreamingText_AppendMarksDirty(t *testing.T) {
	s := NewStreamingText("")
	s.Append("a")
	first := s.Render(20)
	if len(first) != 1 || first[0] != "a" {
		t.Fatalf("got %#v", first)
	}
	// 不追加时返回缓存。
	second := s.Render(20)
	if &first[0] != &second[0] {
		t.Error("未追加时应复用缓存")
	}
	s.Append("b")
	if got := s.Text(); got != "ab" {
		t.Fatalf("Text()=%q", got)
	}
}

// TestStreamingText_NewlinesBecomeLines 正文里的换行要变成多行。
func TestStreamingText_NewlinesBecomeLines(t *testing.T) {
	s := NewStreamingText("")
	s.Append("第一段\n第二段")
	lines := s.Render(20)
	if len(lines) != 2 || lines[0] != "第一段" || lines[1] != "第二段" {
		t.Fatalf("got %#v", lines)
	}
}

// TestText_WrapsToWidth 文本按宽度换行。
func TestText_WrapsToWidth(t *testing.T) {
	txt := NewText("abcdefgh")
	lines := txt.Render(4)
	if len(lines) != 2 {
		t.Fatalf("应换成 2 行，实际 %#v", lines)
	}
	for _, line := range lines {
		if w := StringWidth(line); w > 4 {
			t.Errorf("行宽 %d 超过 4：%q", w, line)
		}
	}
}
