package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestComposerTokenAtTriggerBoundaries 覆盖 / 与 @ 的触发边界。
//
// / 只在「首个非空白 token」触发；@ 额外允许汉字与中文标点紧邻，
// 但汉字紧邻的域名形态（看看@main.go）按原版规则拒绝。
func TestComposerTokenAtTriggerBoundaries(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		caret     int
		wantKind  string
		wantQuery string
		wantStart int
		wantCaret int
		wantOK    bool
	}{
		{name: "slash 行首", input: "/", caret: 1, wantKind: "slash", wantStart: 0, wantCaret: 1, wantOK: true},
		{name: "slash 光标在触发符前", input: "/", caret: 0, wantOK: false},
		{name: "slash 带查询", input: "/rev", caret: 4, wantKind: "slash", wantQuery: "rev", wantStart: 0, wantCaret: 4, wantOK: true},
		{name: "slash 前导空格", input: "  /rev", caret: 6, wantKind: "slash", wantQuery: "rev", wantStart: 2, wantCaret: 6, wantOK: true},
		{name: "slash 前导换行", input: "\n\n/model", caret: 8, wantKind: "slash", wantQuery: "model", wantStart: 2, wantCaret: 8, wantOK: true},
		{name: "slash 位于句中不触发", input: "hello /rev", caret: 10, wantOK: false},
		{name: "slash 路径不触发", input: "path/to/x.go", caret: 13, wantOK: false},
		{name: "slash 光标在 token 前", input: "/rev", caret: 0, wantOK: false},
		{name: "slash 光标在 token 中", input: "/model", caret: 5, wantKind: "slash", wantQuery: "mode", wantStart: 0, wantCaret: 5, wantOK: true},
		{name: "slash 二次触发符关闭", input: "/foo@bar", caret: 8, wantOK: false},

		{name: "mention 空格后", input: "look @main", caret: 10, wantKind: "mention", wantQuery: "main", wantStart: 5, wantCaret: 10, wantOK: true},
		{name: "mention 路径斜杠", input: "look @pkg/util.go", caret: 17, wantKind: "mention", wantQuery: "pkg/util.go", wantStart: 5, wantCaret: 17, wantOK: true},
		{name: "mention 中文标点后", input: "看看，@main.go", caret: 11, wantKind: "mention", wantQuery: "main.go", wantStart: 3, wantCaret: 11, wantOK: true},
		{name: "mention 汉字紧邻无点", input: "看看@main", caret: 7, wantKind: "mention", wantQuery: "main", wantStart: 2, wantCaret: 7, wantOK: true},
		{name: "mention 汉字紧邻域名形态不触发", input: "看看@main.go", caret: 10, wantOK: false},
		{name: "mention 邮箱不触发", input: "foo@bar.com", caret: 11, wantOK: false},
		{name: "mention 光标在触发符前", input: "@", caret: 0, wantOK: false},
		{name: "mention 换行后光标在触发符前", input: "line1\n@", caret: 6, wantOK: false},
		{name: "mention 空输入紧跟触发符", input: "@", caret: 1, wantKind: "mention", wantStart: 0, wantCaret: 1, wantOK: true},
		{name: "mention 光标在触发符前", input: "@foo", caret: 0, wantOK: false},
		{name: "mention 光标紧跟触发符", input: "@foo", caret: 1, wantKind: "mention", wantStart: 0, wantCaret: 1, wantOK: true},
		{name: "mention 查询", input: "@foo", caret: 4, wantKind: "mention", wantQuery: "foo", wantStart: 0, wantCaret: 4, wantOK: true},
		{name: "mention 连续触发符不触发", input: "@a@b", caret: 4, wantOK: false},
		{name: "mention 其他触发符截断", input: "@foo$bar", caret: 8, wantOK: false},

		{name: "skill 行首", input: "$review", caret: 7, wantKind: "skill", wantQuery: "review", wantStart: 0, wantCaret: 7, wantOK: true},
		{name: "skill 前导空格", input: "  $review", caret: 9, wantKind: "skill", wantQuery: "review", wantStart: 2, wantCaret: 9, wantOK: true},
		{name: "skill 空查询", input: "$", caret: 1, wantKind: "skill", wantStart: 0, wantCaret: 1, wantOK: true},
		{name: "skill 半角人民币别名", input: "¥review", caret: 7, wantKind: "skill", wantQuery: "review", wantStart: 0, wantCaret: 7, wantOK: true},
		{name: "skill 全角人民币别名", input: "￥review", caret: 7, wantKind: "skill", wantQuery: "review", wantStart: 0, wantCaret: 7, wantOK: true},
		{name: "skill 位于句中不触发", input: "hello $review", caret: 13, wantOK: false},
		{name: "skill 二次触发符关闭", input: "$a$b", caret: 4, wantOK: false},

		{name: "session 行首", input: "#sess_123", caret: 9, wantKind: "session", wantQuery: "sess_123", wantStart: 0, wantCaret: 9, wantOK: true},
		{name: "session 空白后", input: "see #sess_1", caret: 11, wantKind: "session", wantQuery: "sess_1", wantStart: 4, wantCaret: 11, wantOK: true},
		{name: "session 汉字紧邻不触发", input: "看看#sess", caret: 7, wantOK: false},
		{name: "session 第二个 token", input: "#a #b", caret: 5, wantKind: "session", wantQuery: "b", wantStart: 3, wantCaret: 5, wantOK: true},
		{name: "session 触发符截断", input: "#sess$foo", caret: 9, wantOK: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := composerTokenAt(tc.input, tc.caret)
			if ok != tc.wantOK {
				t.Fatalf("composerTokenAt(%q,%d) ok = %v, want %v", tc.input, tc.caret, ok, tc.wantOK)
			}
			if !ok {
				return
			}
			if got.Kind != tc.wantKind || got.Query != tc.wantQuery || got.Start != tc.wantStart || got.Caret != tc.wantCaret {
				t.Fatalf("composerTokenAt(%q,%d) = %+v, want kind=%q query=%q start=%d caret=%d",
					tc.input, tc.caret, got, tc.wantKind, tc.wantQuery, tc.wantStart, tc.wantCaret)
			}
		})
	}
}

// TestComposerTokenTailLength 覆盖补全写回的尾部替换规则：
// 空 query 不吞后文；非空 query 只删除候选值尚未输入的那一段后缀。
func TestComposerTokenTailLength(t *testing.T) {
	tests := []struct {
		name       string
		kind       string
		query      string
		textAfter  string
		candidates []string
		want       int
	}{
		{name: "空 query 不吞后文", kind: "slash", query: "", textAfter: "hello", candidates: []string{"new"}, want: 0},
		{name: "完整后缀", kind: "slash", query: "go", textAfter: "al", candidates: []string{"goal"}, want: 2},
		{name: "后缀不匹配不吞", kind: "slash", query: "go", textAfter: "od bye", candidates: []string{"goal"}, want: 0},
		{name: "候选末尾空格被忽略", kind: "slash", query: "go", textAfter: "al", candidates: []string{"goal "}, want: 2},
		{name: "路径后缀", kind: "mention", query: "ma", textAfter: "in.go", candidates: []string{"main.go"}, want: 5},
		{name: "mention 尾部遇到空格", kind: "mention", query: "ma", textAfter: " hello", candidates: []string{"main.go"}, want: 0},
		{name: "mention 允许路径斜杠", kind: "mention", query: "pkg", textAfter: "/util.go", candidates: []string{"pkg/util.go"}, want: 8},
		{name: "slash 尾部遇到触发符", kind: "slash", query: "mo", textAfter: "del@x", candidates: []string{"model"}, want: 3},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := composerTokenTailLength(tc.kind, tc.query, tc.textAfter, tc.candidates...); got != tc.want {
				t.Fatalf("tail(%q,%q,%q,%v) = %d, want %d", tc.kind, tc.query, tc.textAfter, tc.candidates, got, tc.want)
			}
		})
	}
}

func TestComposerTextScoreOrdering(t *testing.T) {
	prefix, ok := composerTextScore("settings", "set")
	if !ok {
		t.Fatal("prefix match should succeed")
	}
	substring, ok := composerTextScore("reset", "set")
	if !ok {
		t.Fatal("substring match should succeed")
	}
	subsequence, ok := composerTextScore("settings", "stg")
	if !ok {
		t.Fatal("subsequence match should succeed")
	}
	if !(prefix < substring && substring < subsequence) {
		t.Fatalf("score order prefix=%d substring=%d subsequence=%d", prefix, substring, subsequence)
	}

	if _, ok := composerTextScore("设置模型", "型置"); ok {
		t.Fatal("中文 query 不应走子序列匹配")
	}
	if _, ok := composerTextScore("设置模型", "置模"); !ok {
		t.Fatal("中文 query 仍应支持连续子串匹配")
	}
}

// TestReplaceActiveTokenKeepsFollowingText 锁住两个丢字场景：
// 在已有文字前敲 / 或 @，选中候选后不能把后面的正文一起删掉。
func TestReplaceActiveTokenKeepsFollowingText(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)

	app.Input = "/hello"
	app.composerCaret = 1
	app.refreshComposerMenus()
	if !app.SlashMenuOpen {
		t.Fatal("slash menu should open for leading /")
	}
	app.replaceActiveToken("slash", "/new ", "new")
	if app.Input != "/new hello" {
		t.Fatalf("slash replacement = %q, want %q", app.Input, "/new hello")
	}

	app.Input = "@world"
	app.composerCaret = 1
	app.refreshComposerMenus()
	if !app.MentionMenuOpen {
		t.Fatal("mention menu should open for leading @")
	}
	app.replaceActiveToken("mention", "@main.go ", "main.go")
	if app.Input != "@main.go world" {
		t.Fatalf("mention replacement = %q, want %q", app.Input, "@main.go world")
	}
}

// TestReplaceActiveTokenConsumesOnlyMatchingSuffix 覆盖光标停在 token 中间的写回：
// 只有候选值尚未输入的后缀能和对上的那一小段会被删除。
func TestReplaceActiveTokenConsumesOnlyMatchingSuffix(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)

	app.Input = "/goal"
	app.composerCaret = 3 // /go|al
	app.refreshComposerMenus()
	app.replaceActiveToken("slash", "/goal ", "goal")
	if app.Input != "/goal " {
		t.Fatalf("matching suffix replacement = %q, want %q", app.Input, "/goal ")
	}

	app.Input = "/good bye"
	app.composerCaret = 3 // /go|od bye
	app.refreshComposerMenus()
	app.replaceActiveToken("slash", "/goal ", "goal")
	if app.Input != "/goal od bye" {
		t.Fatalf("non-matching suffix replacement = %q, want %q", app.Input, "/goal od bye")
	}
}

// TestComposerMenuIndexResetsToBest 验证查询变化后选中项回到最佳匹配，
// 而不是沿用用户上一次的方向键位置。
func TestComposerMenuIndexResetsToBest(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)

	app.Input = "/"
	app.composerCaret = 1
	app.refreshComposerMenus()
	app.SlashMenuIndex = 3 // 模拟用户先按了方向键

	app.Input = "/s"
	app.composerCaret = 2
	app.refreshComposerMenus()
	cands := app.slashCandidates()
	if len(cands) == 0 {
		t.Fatal("expected candidates for /s")
	}
	if app.SlashMenuIndex < 0 || app.SlashMenuIndex >= len(cands) {
		t.Fatalf("index %d out of range (%d candidates)", app.SlashMenuIndex, len(cands))
	}
	if got := cands[app.SlashMenuIndex].Name; got != "stop" {
		t.Fatalf("best index points to %q, want stop (candidates: %v)", got, slashCandidateNames(cands))
	}
}

func slashCandidateNames(cands []slashCandidate) []string {
	out := make([]string, len(cands))
	for i, c := range cands {
		out[i] = c.Name
	}
	return out
}

// TestComposerArrowKeysWithoutCandidates 验证零候选时方向键交还编辑器，
// 不被打开着但没有结果的面板吞掉。
func TestComposerArrowKeysWithoutCandidates(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)

	app.Input = "@zzzzzz"
	app.composerCaret = 7
	app.refreshComposerMenus()
	if !app.MentionMenuOpen {
		t.Fatal("mention menu should stay open with no candidates")
	}
	if app.handleComposerKey(ui.TextKey{Key: ui.KeyDown}) {
		t.Fatal("ArrowDown should not be swallowed when there are no candidates")
	}
	if app.handleComposerKey(ui.TextKey{Key: ui.KeyUp}) {
		t.Fatal("ArrowUp should not be swallowed when there are no candidates")
	}
}

// TestComposerEscapeDismissesBySignature 验证 Esc 关闭状态按 trigger:query 记录：
// 同一个 token 内移动光标保持关闭，换到另一个 token 则重新打开。
func TestComposerEscapeDismissesBySignature(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)

	app.Input = "@a @b"
	app.composerCaret = 5
	app.refreshComposerMenus()
	if !app.MentionMenuOpen {
		t.Fatal("mention menu should open for @b")
	}
	if !app.handleComposerKey(ui.TextKey{Key: ui.KeyEscape}) {
		t.Fatal("Escape should be consumed by the open menu")
	}
	if app.MentionMenuOpen {
		t.Fatal("menu should close after Escape")
	}

	// 光标仍在 @b 内：签名不变，保持关闭。
	app.composerCaret = 4
	app.refreshComposerMenus()
	if app.MentionMenuOpen {
		t.Fatal("menu should stay dismissed while the same token is active")
	}

	// 光标移到 @a：签名变化，重新打开。
	app.composerCaret = 2
	app.refreshComposerMenus()
	if !app.MentionMenuOpen {
		t.Fatal("menu should reopen for a different token after Escape")
	}
}

// TestComposerSnapshotKeepsQueryWhenCaretMoves 验证光标在 token 内移动时不重算 query。
func TestComposerSnapshotKeepsQueryWhenCaretMoves(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)

	app.Input = "@main"
	app.composerCaret = 5
	app.refreshComposerMenus()
	if app.MentionMenuQuery != "main" {
		t.Fatalf("query = %q, want main", app.MentionMenuQuery)
	}

	app.composerCaret = 3 // @ma|in，文本没变
	app.refreshComposerMenus()
	if app.MentionMenuQuery != "main" {
		t.Fatalf("query after caret move = %q, want main", app.MentionMenuQuery)
	}

	app.composerCaret = 0 // 移到触发符之前，面板应关闭
	app.refreshComposerMenus()
	if app.MentionMenuOpen {
		t.Fatal("menu should close when caret leaves the token")
	}
}

// TestComposerTokenAtUsesPathsWithSlash 确保文件路径里的 / 不会被误判为 slash 命令。
func TestComposerTokenAtUsesPathsWithSlash(t *testing.T) {
	got, ok := composerTokenAt("look @pkg/util.go", len([]rune("look @pkg/util.go")))
	if !ok || got.Kind != "mention" || got.Query != "pkg/util.go" {
		t.Fatalf("token = %+v ok=%v, want mention pkg/util.go", got, ok)
	}
	got, ok = composerTokenAt("path/to/x.go", len([]rune("path/to/x.go")))
	if ok {
		t.Fatalf("path without trigger should not open a menu, got %+v", got)
	}
}
