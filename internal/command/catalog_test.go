package command

import (
	"strings"
	"testing"
)

// TestCatalog_NoDuplicateNames 钉住「名字与别名全局唯一」。
//
// 命令名是补全匹配与执行分发的唯一键：重复会让 /help 出现两行同名、
// 执行时落到哪一个取决于目录顺序——这种 bug 在运行时极难发现。
func TestCatalog_NoDuplicateNames(t *testing.T) {
	seen := map[string]string{}
	for _, e := range catalog {
		key := lowerASCII(e.Name)
		if prev, dup := seen[key]; dup {
			t.Fatalf("命令名 %q 重复：%q 与 %q", e.Name, prev, e.Name)
		}
		seen[key] = e.Name
		for _, a := range e.Aliases {
			ak := lowerASCII(a)
			if prev, dup := seen[ak]; dup {
				t.Fatalf("别名 %q（属于 %q）与 %q 冲突", a, e.Name, prev)
			}
			seen[ak] = e.Name
		}
	}
}

// TestCatalog_EveryEntryHasUsageAndSummary 要求每条命令都能被 /help 描述。
//
// /help 直接输出 Usage + Summary；缺任一项会让帮助里出现空白行，
// 用户无从判断这条命令怎么用。
func TestCatalog_EveryEntryHasUsageAndSummary(t *testing.T) {
	for _, e := range catalog {
		if strings.TrimSpace(e.Usage) == "" {
			t.Errorf("命令 %q 缺少 Usage", e.Name)
		}
		if strings.TrimSpace(e.Summary) == "" {
			t.Errorf("命令 %q 缺少 Summary", e.Name)
		}
		if !strings.HasPrefix(strings.TrimSpace(e.Usage), "/"+e.Name) {
			t.Errorf("命令 %q 的 Usage=%q 应以 /%s 开头", e.Name, e.Usage, e.Name)
		}
		if e.Kind == "" {
			t.Errorf("命令 %q 缺少 Kind", e.Name)
		}
	}
}

// TestParse_Cases 覆盖解析的边界：别名折叠、大小写、参数切分、非命令输入。
func TestParse_Cases(t *testing.T) {
	cases := []struct {
		input    string
		wantOK   bool
		wantName string
		wantArgs string
	}{
		{"/new", true, "new", ""},
		{"/NEW", true, "new", ""},
		{"/btw", true, "side", ""},        // 别名折叠到主名
		{"/continue", true, "resume", ""}, // 同上
		{"  /compact  自定义指令  ", true, "compact", "自定义指令"},
		{"/model gpt-4o", true, "model", "gpt-4o"},
		{"hello world", false, "", ""},
		{"/", false, "", ""},
		{"   ", false, "", ""},
		{"/not-a-command", true, "not-a-command", ""}, // 合法形态但不命中目录
	}
	for _, c := range cases {
		inv, ok := Parse(c.input)
		if ok != c.wantOK {
			t.Fatalf("Parse(%q) ok=%v，期望 %v", c.input, ok, c.wantOK)
		}
		if !ok {
			continue
		}
		if inv.Name != c.wantName {
			t.Errorf("Parse(%q).Name=%q，期望 %q", c.input, inv.Name, c.wantName)
		}
		if inv.Args != c.wantArgs {
			t.Errorf("Parse(%q).Args=%q，期望 %q", c.input, inv.Args, c.wantArgs)
		}
	}
}

// TestParse_UnknownNameKeepsRawName 保证未知命令仍保留用户实际输入的名字。
//
// 调用方要据此提示「未找到 /xxx」，如果被归一化成空串就失去了回显能力。
func TestParse_UnknownNameKeepsRawName(t *testing.T) {
	inv, ok := Parse("/Whatever-Command foo")
	if !ok {
		t.Fatal("应解析成功")
	}
	if inv.Known {
		t.Fatal("不应命中目录")
	}
	if inv.Name != "whatever-command" || inv.RawName != "whatever-command" {
		t.Fatalf("Name=%q RawName=%q，期望都是 whatever-command", inv.Name, inv.RawName)
	}
	if inv.Args != "foo" {
		t.Fatalf("Args=%q，期望 foo", inv.Args)
	}
}

// TestLookup_TrimsSlashAndIgnoresCase 覆盖查表的两种常见写法。
func TestLookup_TrimsSlashAndIgnoresCase(t *testing.T) {
	for _, name := range []string{"/new", "new", "NEW", "  /New  "} {
		e, ok := Lookup(name)
		if !ok || e.Name != "new" {
			t.Fatalf("Lookup(%q) = %+v, %v；期望命中 new", name, e, ok)
		}
	}
	if _, ok := Lookup("definitely-not-a-command"); ok {
		t.Fatal("未知名字不应命中")
	}
}

// TestHelp_ListAndDetail 覆盖 /help 的两种输出形态。
func TestHelp_ListAndDetail(t *testing.T) {
	list := Help("", Gate{})
	for _, want := range []string{"/new", "/compact", "/help", "斜杠命令"} {
		if !strings.Contains(list, want) {
			t.Errorf("/help 总表缺少 %q", want)
		}
	}

	detail := Help("compact", Gate{})
	if !strings.Contains(detail, "/compact") || !strings.Contains(detail, "手动压缩") {
		t.Errorf("/help compact 输出不完整：%s", detail)
	}
	if strings.Contains(detail, "斜杠命令:") {
		t.Error("/help <cmd> 不应输出总表")
	}

	// 带斜杠与别名都应能查到详情。
	if alt := Help("/side", Gate{}); !strings.Contains(alt, "/side") {
		t.Errorf("/help /side 输出不完整：%s", alt)
	}
	if alias := Help("btw", Gate{}); !strings.Contains(alias, "/side") {
		t.Errorf("/help btw 应解析到 /side：%s", alias)
	}

	if unknown := Help("nope", Gate{}); !strings.Contains(unknown, "未知") {
		t.Errorf("未知命令应给出提示：%s", unknown)
	}
}

// TestAvailable_BuddyCanonicalHidesNew 钉住伙伴主会话的门控。
//
// /new 会绕开 send_to_session 的任务归属与 ReportToBuddy 回报链，
// 这条规则以前散在 UI 的菜单过滤里，现在收敛到 Gate。
func TestAvailable_BuddyCanonicalHidesNew(t *testing.T) {
	g := Gate{BuddyCanonical: true}
	for _, e := range Available(g) {
		if e.Name == "new" {
			t.Fatal("伙伴主会话不应提供 /new")
		}
	}
	for _, e := range Available(Gate{}) {
		if e.Name == "new" {
			return
		}
	}
	t.Fatal("普通会话应提供 /new")
}

// TestHiddenEntriesAreExecutableButNotListed 覆盖隐藏命令的语义。
func TestHiddenEntriesAreExecutableButNotListed(t *testing.T) {
	for _, e := range catalog {
		if !e.Hidden {
			continue
		}
		if _, ok := Lookup(e.Name); !ok {
			t.Errorf("隐藏命令 %q 仍应可查表", e.Name)
		}
		if strings.Contains(Help("", Gate{}), "/"+e.Name) {
			t.Errorf("隐藏命令 %q 不应出现在 /help 总表", e.Name)
		}
	}
}

// TestNames_MatchesAvailableOrder 保证 Names 与 Available 的顺序一致，
// 避免两处各写一份遍历逻辑后顺序漂移。
func TestNames_MatchesAvailableOrder(t *testing.T) {
	names := Names(Gate{})
	entries := Available(Gate{})
	if len(names) != len(entries) {
		t.Fatalf("Names 长度 %d 与 Available 长度 %d 不一致", len(names), len(entries))
	}
	for i := range names {
		if names[i] != "/"+entries[i].Name {
			t.Fatalf("第 %d 项：Names=%q，Available=%q", i, names[i], entries[i].Name)
		}
	}
}
