package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// stubCompleter 是固定候选的补全源。
type stubCompleter struct {
	slash []Completion
	file  []Completion
}

func (s *stubCompleter) Complete(kind CompletionKind, prefix string, limit int) []Completion {
	switch kind {
	case CompleteSlash:
		return MatchPrefix(s.slash, prefix, limit)
	case CompleteFile:
		return MatchPrefix(s.file, prefix, limit)
	}
	return nil
}

func slashCompleter() *stubCompleter {
	return &stubCompleter{slash: []Completion{
		{Insert: "help", Label: "help", Hint: "显示帮助", Kind: CompleteSlash},
		{Insert: "compact", Label: "compact", Hint: "压缩上下文", Kind: CompleteSlash},
		{Insert: "clear", Label: "clear", Hint: "清空上下文", Kind: CompleteSlash},
		{Insert: "new", Label: "new", Hint: "新建任务", Kind: CompleteSlash},
	}}
}

// TestCompletion_TriggersOnSlash 敲 `/` 应弹出补全。
func TestCompletion_TriggersOnSlash(t *testing.T) {
	app, _ := newTestApp(t)
	app.SetCompleter(slashCompleter())

	app.handleKey(Key{Runes: []rune("/")})
	if !app.CompletionVisible() {
		t.Fatal("敲 / 应弹出补全")
	}
	if len(app.CompletionItems()) != 4 {
		t.Fatalf("应列出全部 4 条命令，实际 %d", len(app.CompletionItems()))
	}
}

// TestCompletion_FiltersByPrefix 继续输入应过滤候选。
func TestCompletion_FiltersByPrefix(t *testing.T) {
	app, _ := newTestApp(t)
	app.SetCompleter(slashCompleter())

	for _, r := range "/co" {
		app.handleKey(Key{Runes: []rune{r}})
	}
	items := app.CompletionItems()
	if len(items) != 1 || items[0].Label != "compact" {
		t.Fatalf("应只剩 compact，实际 %+v", items)
	}
}

// TestCompletion_TabInserts 选中候选后 Tab 写进输入框。
//
// 关键：触发符 `/` 必须保留，不能被候选吃掉。
func TestCompletion_TabInserts(t *testing.T) {
	app, _ := newTestApp(t)
	app.SetCompleter(slashCompleter())

	for _, r := range "/he" {
		app.handleKey(Key{Runes: []rune{r}})
	}
	app.handleKey(Key{Name: "tab"})

	if got := app.EditorText(); got != "/help" {
		t.Fatalf("补全后输入框=%q，期望 /help", got)
	}
	if app.CompletionVisible() {
		t.Fatal("补全后浮层应收起")
	}
}

// TestCompletion_EnterAlsoInserts 回车也是补全，不是提交。
//
// 用户在选候选时回车多半是想确认它；若当成提交，
// 会把半截命令 `/he` 发给模型。
func TestCompletion_EnterAlsoInserts(t *testing.T) {
	app, _ := newTestApp(t)
	app.SetCompleter(slashCompleter())
	submitted := false
	app.SetOnSubmit(func(string) { submitted = true })

	for _, r := range "/ne" {
		app.handleKey(Key{Runes: []rune{r}})
	}
	app.handleKey(Key{Name: "enter"})

	if submitted {
		t.Fatal("补全打开时回车不应提交")
	}
	if got := app.EditorText(); got != "/new" {
		t.Fatalf("回车补全后输入框=%q，期望 /new", got)
	}
}

// TestCompletion_ArrowsMoveSelection 上下键在补全里移动，不翻历史。
func TestCompletion_ArrowsMoveSelection(t *testing.T) {
	app, _ := newTestApp(t)
	app.SetCompleter(slashCompleter())

	app.handleKey(Key{Runes: []rune("/")})
	app.handleKey(Key{Name: "down"})
	app.handleKey(Key{Name: "tab"})
	if got := app.EditorText(); got != "/compact" {
		t.Fatalf("下移一格应选中 compact，实际 %q", got)
	}
}

// TestCompletion_EscCloses Esc 关掉补全但保留输入。
func TestCompletion_EscCloses(t *testing.T) {
	app, _ := newTestApp(t)
	app.SetCompleter(slashCompleter())

	for _, r := range "/cl" {
		app.handleKey(Key{Runes: []rune{r}})
	}
	app.handleKey(Key{Name: "esc"})

	if app.CompletionVisible() {
		t.Fatal("Esc 应关掉补全")
	}
	if got := app.EditorText(); got != "/cl" {
		t.Fatalf("Esc 不该清空输入，实际 %q", got)
	}
}

// TestCompletion_NoTriggerForPlainText 普通文本不弹补全。
func TestCompletion_NoTriggerForPlainText(t *testing.T) {
	app, _ := newTestApp(t)
	app.SetCompleter(slashCompleter())

	for _, r := range "帮我看看" {
		app.handleKey(Key{Runes: []rune{r}})
	}
	if app.CompletionVisible() {
		t.Fatal("普通文本不应弹补全")
	}
	if got := app.EditorText(); got != "帮我看看" {
		t.Fatalf("输入=%q", got)
	}
}

// TestCompletion_SlashNotAtStart composer 只认首个非空白 token。
func TestCompletion_SlashNotAtStart(t *testing.T) {
	app, _ := newTestApp(t)
	app.SetCompleter(slashCompleter())

	for _, r := range "看这个 /cl" {
		app.handleKey(Key{Runes: []rune{r}})
	}
	if app.CompletionVisible() {
		t.Fatal("/ 不在首个 token 时不应弹补全")
	}
}

// TestMatchPrefix_ExactBeforeContains 前缀匹配优先于包含匹配。
func TestMatchPrefix_ExactBeforeContains(t *testing.T) {
	cands := []Completion{
		{Label: "myclear"}, {Label: "clear"},
	}
	got := MatchPrefix(cands, "cl", 10)
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	if got[0].Label != "clear" {
		t.Fatalf("前缀匹配应排在前面，实际 %+v", got)
	}
}

// TestListFiles_SkipsHiddenAndNoisy 目录扫描跳过隐藏与重目录。
func TestListFiles_SkipsHiddenAndNoisy(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, root, "main.go", "package main")
	mustWrite(t, root, ".env", "secret")
	if err := mkdirAll(root, "node_modules"); err != nil {
		t.Fatal(err)
	}
	if err := mkdirAll(root, "src"); err != nil {
		t.Fatal(err)
	}

	got := ListFiles(root, "", 20)
	var labels []string
	for _, g := range got {
		labels = append(labels, g.Label)
	}
	joined := strings.Join(labels, ",")
	if strings.Contains(joined, ".env") {
		t.Errorf("不应出现隐藏文件：%s", joined)
	}
	if strings.Contains(joined, "node_modules") {
		t.Errorf("不应出现 node_modules：%s", joined)
	}
	if !strings.Contains(joined, "main.go") || !strings.Contains(joined, "src/") {
		t.Errorf("应包含普通文件与目录：%s", joined)
	}
	// 目录排在文件前面。
	if len(got) >= 2 && got[0].Label != "src/" {
		t.Errorf("目录应优先，实际 %s", got[0].Label)
	}
}

// TestEditor_ReplaceRange 覆盖补全用的区间替换。
func TestEditor_ReplaceRange(t *testing.T) {
	e := NewEditor()
	e.Insert("/com")
	// 替换 "com"（下标 1..4）为 "compact"
	e.ReplaceRange(1, 4, "compact")
	if got := e.Text(); got != "/compact" {
		t.Fatalf("Text=%q", got)
	}
	// 光标应落在替换内容末尾。
	row, col := e.Cursor()
	if row != 0 || col != 8 {
		t.Fatalf("光标在 (%d,%d)，期望 (0,8)", row, col)
	}
}

// TestEditor_RuneOffsetAt 行列到偏移的换算。
func TestEditor_RuneOffsetAt(t *testing.T) {
	e := NewEditor()
	e.Insert("ab\ncd")
	if got := e.runeOffsetAt(0, 2); got != 2 {
		t.Errorf("(0,2)=%d，期望 2", got)
	}
	// 第二行开头是 3（含换行）。
	if got := e.runeOffsetAt(1, 0); got != 3 {
		t.Errorf("(1,0)=%d，期望 3", got)
	}
	if got := e.runeOffsetAt(1, 2); got != 5 {
		t.Errorf("(1,2)=%d，期望 5", got)
	}
}

func mustWrite(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mkdirAll(dir, name string) error {
	return os.MkdirAll(filepath.Join(dir, name), 0o755)
}

// TestPaste_InsertsWholeBlock 粘贴整段插入，换行不触发提交。
//
// 没有 bracketed paste 时，多行粘贴会被当成多次回车：
// 每行都把提示词发出去一次。
func TestPaste_InsertsWholeBlock(t *testing.T) {
	app, _ := newTestApp(t)
	submitted := 0
	app.SetOnSubmit(func(string) { submitted++ })

	app.handleKey(Key{Paste: "第一行\n第二行\n第三行"})
	if submitted != 0 {
		t.Fatalf("粘贴不应触发提交，实际提交 %d 次", submitted)
	}
	want := "第一行\n第二行\n第三行"
	if got := app.EditorText(); got != want {
		t.Fatalf("粘贴后输入框=%q，期望 %q", got, want)
	}
}

// TestPaste_ParsedFromTerminalBytes 从原始字节解析粘贴序列。
func TestPaste_ParsedFromTerminalBytes(t *testing.T) {
	keys := ParseKeys([]byte("\x1b[200~你好\n世界\x1b[201~"))
	if len(keys) != 1 {
		t.Fatalf("应解析出 1 个按键，实际 %d：%+v", len(keys), keys)
	}
	if keys[0].Paste != "你好\n世界" {
		t.Fatalf("Paste=%q", keys[0].Paste)
	}
}

// TestPaste_IgnoredWhenOverlayOpen 浮层打开时不接收粘贴。
func TestPaste_IgnoredWhenOverlayOpen(t *testing.T) {
	app, _ := newTestApp(t)
	app.ShowPermission(&PermissionAskedView{RequestID: "r", ToolName: "bash"})

	app.handleKey(Key{Paste: "一大段文本"})
	if got := app.EditorText(); got != "" {
		t.Fatalf("浮层打开时粘贴应被忽略，实际输入框=%q", got)
	}
}
