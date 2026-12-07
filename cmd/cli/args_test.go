package main

import "testing"

// TestParseInvocation 覆盖参数解析的各条分支。
//
// 这里钉住的核心不变量是：**未知选项必须报错，绝不当作提示词**。
// 修复前 `cofellow-cli --help` 会把 --help 发给模型并消耗一次调用。
func TestParseInvocation(t *testing.T) {
	cases := []struct {
		name     string
		args     []string
		wantMode runMode
		wantText string
		wantHelp bool
		wantVer  bool
		wantErr  bool
	}{
		{name: "无参数进交互", args: nil, wantMode: modeREPL},
		{name: "单次执行 -p", args: []string{"-p", "你好"}, wantMode: modePrompt, wantText: "你好"},
		{name: "单次执行 --prompt=", args: []string{"--prompt=你好"}, wantMode: modePrompt, wantText: "你好"},
		{name: "位置参数当提示词", args: []string{"帮我", "看看"}, wantMode: modePrompt, wantText: "帮我 看看"},
		{name: "--help 是本地动作", args: []string{"--help"}, wantHelp: true},
		{name: "-h 是本地动作", args: []string{"-h"}, wantHelp: true},
		{name: "--version 是本地动作", args: []string{"--version"}, wantVer: true},
		{name: "未知选项报错", args: []string{"--nope"}, wantErr: true},
		{name: "-p 缺参数报错", args: []string{"-p"}, wantErr: true},
		{name: "--resume 缺参数报错", args: []string{"--resume"}, wantErr: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			inv, _, err := parseInvocation(c.args)
			if (err != nil) != c.wantErr {
				t.Fatalf("err=%v，期望 wantErr=%v", err, c.wantErr)
			}
			if c.wantErr {
				return
			}
			if inv.Mode != c.wantMode {
				t.Errorf("Mode=%v，期望 %v", inv.Mode, c.wantMode)
			}
			if c.wantText != "" && inv.Prompt != c.wantText {
				t.Errorf("Prompt=%q，期望 %q", inv.Prompt, c.wantText)
			}
			if inv.ShowHelp != c.wantHelp {
				t.Errorf("ShowHelp=%v，期望 %v", inv.ShowHelp, c.wantHelp)
			}
			if inv.ShowVersion != c.wantVer {
				t.Errorf("ShowVersion=%v，期望 %v", inv.ShowVersion, c.wantVer)
			}
		})
	}
}

// TestParseInvocation_Subcommand 子命令识别只认已知名字。
func TestParseInvocation_Subcommand(t *testing.T) {
	for _, name := range []string{"doctor", "skills", "commands", "version"} {
		_, sub, err := parseInvocation([]string{name})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if sub == nil || sub.Name != name {
			t.Fatalf("%q 应识别为子命令，实际 %+v", name, sub)
		}
	}
	// 非子命令的位置参数仍当作提示词。
	inv, sub, err := parseInvocation([]string{"重构一下这个函数"})
	if err != nil || sub != nil {
		t.Fatalf("普通文本不应识别为子命令：sub=%+v err=%v", sub, err)
	}
	if inv.Mode != modePrompt {
		t.Fatalf("应进入单次执行模式，实际 %v", inv.Mode)
	}
}

// TestParseInvocation_Resume 覆盖 -c / --resume。
func TestParseInvocation_Resume(t *testing.T) {
	inv, _, err := parseInvocation([]string{"-c"})
	if err != nil || !inv.Continue {
		t.Fatalf("-c 应设置 Continue：%+v err=%v", inv, err)
	}
	inv, _, err = parseInvocation([]string{"--resume", "sess_123"})
	if err != nil || inv.ResumeID != "sess_123" {
		t.Fatalf("--resume 应记下 ID：%+v err=%v", inv, err)
	}
	inv, _, err = parseInvocation([]string{"--resume=sess_456"})
	if err != nil || inv.ResumeID != "sess_456" {
		t.Fatalf("--resume= 形式：%+v err=%v", inv, err)
	}
}

// TestStripANSI 只剥 SGR，不动正文。
func TestStripANSI(t *testing.T) {
	cases := map[string]string{
		"\x1b[1m粗体\x1b[0m":                "粗体",
		"\x1b[36m青色\x1b[0m文字":             "青色文字",
		"无颜色":                             "无颜色",
		"方括号 [x] 保留":                      "方括号 [x] 保留",
		"\x1b[2m灰\x1b[0m\x1b[32m绿\x1b[0m": "灰绿",
	}
	for in, want := range cases {
		if got := stripANSI(in); got != want {
			t.Errorf("stripANSI(%q)=%q，期望 %q", in, got, want)
		}
	}
}

// TestShouldUseColor 重定向时必须关色。
func TestShouldUseColor(t *testing.T) {
	if shouldUseColor(invocation{}, false) {
		t.Error("非终端应关色")
	}
	if shouldUseColor(invocation{NoColor: true}, true) {
		t.Error("--no-color 即使终端也应关色")
	}
	if !shouldUseColor(invocation{}, true) {
		t.Error("终端且未禁色应保留颜色")
	}
}
