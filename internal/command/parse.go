package command

import (
	"fmt"
	"strings"
	"unicode"
)

// Invocation 是一条斜杠命令的解析结果。
type Invocation struct {
	// Name 是归一化后的命令名（不含斜杠，小写），别名已折叠到主名。
	Name string
	// RawName 是用户实际敲的名字（小写，不含斜杠），用于诊断与回显。
	RawName string
	// Args 是命令名之后的全部参数（已 trim），没有参数时为空串。
	Args string
	// Entry 命中的目录条目；未命中（自定义命令或未知命令）时为零值。
	Entry Entry
	// Known 表示是否命中内置目录。自定义命令由调用方另行判定。
	Known bool
}

// Parse 解析以 `/` 开头的输入。
//
// 与原版 ZCode 的 parseSlashCommand 一致：
//   - 只认首个非空白块的第一个字符为 `/`；
//   - 命令名大小写不敏感，别名折叠到主名；
//   - 参数取命令名之后的全部剩余文本并 trim；
//   - 不以 `/` 开头返回 false（按普通文本发给模型）。
//
// 空命令名（只有 `/` 或 `/  x`）返回 false，避免把孤立的斜杠当成命令。
func Parse(input string) (Invocation, bool) {
	trimmed := strings.TrimSpace(input)
	if !strings.HasPrefix(trimmed, "/") {
		return Invocation{}, false
	}
	body := trimmed[1:]
	// 命令名到第一个空白为止；没有空白表示整段都是命令名。
	name := body
	args := ""
	if i := strings.IndexFunc(body, unicode.IsSpace); i >= 0 {
		name = body[:i]
		args = strings.TrimSpace(body[i:])
	}
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return Invocation{}, false
	}

	inv := Invocation{RawName: name, Args: args, Name: name}
	if entry, ok := Lookup(name); ok {
		inv.Entry = entry
		inv.Name = entry.Name
		inv.Known = true
	}
	return inv, true
}

// Help 渲染 `/help` 或 `/help <command>` 的文本。
//
// 与原版 formatSlashCommandHelp 对齐：总表按目录顺序逐条列出 usage 与 summary，
// 带参数时只输出该命令的 usage、summary、别名与 details。
func Help(args string, g Gate) string {
	target := trimSlash(args[:firstFieldEnd(args)])
	if target != "" {
		return helpEntry(target, g)
	}

	entries := Available(g)
	var b strings.Builder
	b.WriteString("斜杠命令:\n")
	for _, e := range entries {
		fmt.Fprintf(&b, "%s  %s\n", e.Usage, e.Summary)
	}
	b.WriteString("\n用 /help <command> 查看某条命令的详细说明。")
	return b.String()
}

// firstFieldEnd 返回第一个空白之前的字节长度，用于只取第一个参数。
func firstFieldEnd(args string) int {
	for i, r := range args {
		if unicode.IsSpace(r) {
			return i
		}
	}
	return len(args)
}

func helpEntry(name string, g Gate) string {
	entry, ok := Lookup(name)
	if !ok {
		return fmt.Sprintf("未知的斜杠命令: /%s。可用命令: %s",
			name, strings.Join(Names(g), "、"))
	}
	lines := []string{entry.Usage, entry.Summary}
	if len(entry.Aliases) > 0 {
		aliased := make([]string, len(entry.Aliases))
		for i, a := range entry.Aliases {
			aliased[i] = "/" + a
		}
		lines = append(lines, "别名: "+strings.Join(aliased, "、"))
	}
	lines = append(lines, entry.Details...)
	return strings.Join(lines, "\n")
}

// trimSlash 去掉并清理前导斜杠。
func trimSlash(name string) string {
	return strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(name), "/"))
}

// lowerASCII 只对 ASCII 字母做小写折叠。
//
// 命令名都是 ASCII，用它替代 strings.ToLower 可以避免土耳其语 i 之类的
// 语言敏感折叠，也省掉一次 Unicode 表查表（补全每帧都会调用）。
func lowerASCII(s string) string {
	bs := []byte(s)
	for i := 0; i < len(bs); i++ {
		if bs[i] >= 'A' && bs[i] <= 'Z' {
			bs[i] += 'a' - 'A'
		}
	}
	return string(bs)
}

// equalFoldASCII 是命令名比较的统一入口（大小写不敏感）。
func equalFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}
