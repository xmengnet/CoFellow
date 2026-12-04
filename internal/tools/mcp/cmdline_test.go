package mcp

import "testing"

// TestBuildCmdExeLine_PreservesSpacesAndQuotes 钉住 cmd.exe 命令行的拼装口径。
//
// 背景（CVE-2024-24576 同类问题）：Go 的 exec.Command 按 CommandLineToArgvW 规则
// 加引号，而 cmd.exe 的解析规则不同；直接把参数交给 exec.Command("cmd.exe","/c",...)
// 会在参数含空格/引号时拼坏命令。这里改为自行拼命令行，必须验证：
//   - 参数整体加引号，内部 cmd 元字符（含空格）前置 `^`；
//   - 脚本路径作为命令本身不加引号，只转义元字符，空格以 `^ ` 保护；
//   - 引号与结尾反斜杠按 Windows 规则转义。
func TestBuildCmdExeLine_PreservesSpacesAndQuotes(t *testing.T) {
	cases := []struct {
		name   string
		script string
		args   []string
		want   string
	}{
		{
			name:   "simple",
			script: `C:\nodejs\npx.cmd`,
			args:   []string{"-y", "@modelcontextprotocol/server-filesystem"},
			want:   `/d /s /c "C:\nodejs\npx.cmd ^"-y^" ^"@modelcontextprotocol/server-filesystem^""`,
		},
		{
			name:   "space in script path and arg",
			script: `C:\Program Files\nodejs\npx.cmd`,
			args:   []string{`C:\My Projects\repo`},
			want:   `/d /s /c "C:\Program^ Files\nodejs\npx.cmd ^"C:\My^ Projects\repo^""`,
		},
		{
			name:   "quote inside arg",
			script: `npx.cmd`,
			args:   []string{`say "hi"`},
			want:   `/d /s /c "npx.cmd ^"say^ \^"hi\^"^""`,
		},
		{
			name:   "trailing backslash doubled",
			script: `npx.cmd`,
			args:   []string{`C:\dir\`},
			want:   `/d /s /c "npx.cmd ^"C:\dir\\^""`,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := buildCmdExeLine(c.script, c.args); got != c.want {
				t.Errorf("buildCmdExeLine() =\n  %q\nwant\n  %q", got, c.want)
			}
		})
	}
}
