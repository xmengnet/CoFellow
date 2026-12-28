package main

import (
	"io"
	"os"
	"strings"
)

// 颜色的运行时开关与终端判定。
//
// 颜色常量是编译期字符串（colorReset 等），直接改常量做不到运行时关闭。
// 这里提供一个 stripANSI 的薄层：需要关色时把输出路径换成剥掉
// ANSI 序列的 writer，既有的 fmt.Printf 调用不用逐一改。

// ansiEnd 是 SGR（颜色/样式）序列的结束字节。
const (
	ansiStart = "\x1b["
	ansiEnd   = 'm'
)

// stripANSI 去掉 SGR 序列，只保留可见文本。
//
// 只处理以 'm' 结尾的 CSI（颜色/样式），不动光标定位等其它序列——
// CLI 目前只用得到 SGR，过度解析反而容易误伤正文里的方括号。
func stripANSI(s string) string {
	if !strings.Contains(s, ansiStart) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && s[j] != ansiEnd {
				j++
			}
			if j < len(s) {
				i = j // 跳过整个序列（循环末尾再 +1）
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// noColorWriter 在写入时剥掉 ANSI 序列。
type noColorWriter struct{ out io.Writer }

func (w noColorWriter) Write(p []byte) (int, error) {
	if _, err := w.out.Write([]byte(stripANSI(string(p)))); err != nil {
		return 0, err
	}
	// 报告原始长度：调用方按 len(p) 判断是否写全，
	// 返回清理后的长度会被当成短写。
	return len(p), nil
}

// stdout 是 CLI 的统一标准输出。默认为 os.Stdout；
// disableColor 会把它包一层剥色 writer。
//
// 注意：这是包级捕获，init 时就抓住了当时的 os.Stdout。ACP 子命令会把
// os.Stdout 指向 stderr（协议独占），必须调 rebindStdout 重新绑定，
// 否则任何走 stdout 的输出都会污染协议帧。
var stdout io.Writer = os.Stdout

// rebindStdout 在 os.Stdout 被重定向后重新绑定 CLI 的输出。
//
// 只给 ACP 子命令用：它把真 stdout 让给协议，人类可读输出全走 stderr。
func rebindStdout() {
	stdout = os.Stdout
}

// disableColor 让后续所有标准输出不带颜色。
func disableColor() {
	if _, already := stdout.(noColorWriter); already {
		return
	}
	stdout = noColorWriter{out: os.Stdout}
}

// stdoutIsTerminal 判断标准输出是否连接到终端。
//
// 重定向到文件或管道时返回 false：此时应关闭颜色与交互式提问。
func stdoutIsTerminal() bool {
	if stdoutIsTerminalFn != nil {
		return stdoutIsTerminalFn()
	}
	st, err := os.Stdout.Stat()
	if err != nil {
		return false
	}
	return st.Mode()&os.ModeCharDevice != 0
}

// stdoutIsTerminalFn 允许测试覆盖终端判定。
var stdoutIsTerminalFn func() bool
