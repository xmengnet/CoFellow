package mcp

import (
	"regexp"
	"strings"
)

// 本文件负责把「脚本 + 参数」拼成 cmd.exe 能正确执行的命令行。
//
// 为什么不能直接 exec.Command("cmd.exe", "/c", script, args...)：
// cmd.exe 的引号语义与 CommandLineToArgvW 不同。Go 按后者给参数加引号，
// 而 cmd.exe 在 /c 后会剥掉最外层的一对引号，参数里只要有空格或引号就会被
// 拼坏（CVE-2024-24576 即此类问题的根源）。因此这里按 cross-spawn 的成熟
// 做法自行拼命令行，经 SysProcAttr.CmdLine 传下去。
//
// 只用于启动 PATH 上的 .cmd/.bat 包装脚本（npx、uvx 等），运行期仅在 Windows 生效。

// cmdMetaChars 是 cmd.exe 会解释的元字符（含空格、逗号），必须前置 `^`。
var cmdMetaChars = regexp.MustCompile("([()\\][%!^\"`<>&|;, *?])")

// backslashesBeforeQuote 匹配「若干反斜杠 + 引号」：反斜杠翻倍、引号转义。
var backslashesBeforeQuote = regexp.MustCompile(`(\\*)"`)

// trailingBackslashes 匹配结尾的反斜杠：需要翻倍，否则会转义收尾引号。
var trailingBackslashes = regexp.MustCompile(`(\\*)$`)

// escapeCmdCommand 转义作为命令本身的脚本路径（不额外加引号）：
// 路径里的空格以 `^ ` 形式保护，由 /s 统一剥掉外层引号后仍是一个 token。
func escapeCmdCommand(command string) string {
	return cmdMetaChars.ReplaceAllString(command, "^$1")
}

// escapeCmdArg 把一个参数转义成 cmd.exe 可直接解析的形式：
// 先按 Windows 规则处理反斜杠与引号，再整体加引号，最后转义 cmd 元字符。
func escapeCmdArg(arg string) string {
	arg = backslashesBeforeQuote.ReplaceAllString(arg, `$1$1\"`)
	arg = trailingBackslashes.ReplaceAllString(arg, `$1$1`)
	arg = `"` + arg + `"`
	return cmdMetaChars.ReplaceAllString(arg, "^$1")
}

// buildCmdExeLine 拼出 cmd.exe 的完整命令行（填入 SysProcAttr.CmdLine）。
//
// 形如 `/d /s /c "^C:\path\npx.cmd^ -y ^"pkg^""`：
//   - /d 关闭 AutoRun 脚本，避免用户注册表里的命令干扰；
//   - /s 让 /c 之后整段只剥一层引号，是命令行可预测解析的前提。
func buildCmdExeLine(script string, args []string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, escapeCmdCommand(script))
	for _, a := range args {
		parts = append(parts, escapeCmdArg(a))
	}
	return `/d /s /c "` + strings.Join(parts, " ") + `"`
}
