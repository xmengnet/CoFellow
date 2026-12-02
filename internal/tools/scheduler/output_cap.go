package scheduler

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// toolOutputCapBytes 是单条工具结果进入上下文的上限。
//
// 对齐 cindy 的 TOOL_RESULT_PERSIST_CONTENT_LIMIT = 8 * 1024
// （apps/desktop/src/shared/toolResultPersistCap.ts:22）。
//
// 为什么必须有：一次 `read` 大文件、一次 `grep` 命中几百行、一次 `bash` 打印
// 整个构建日志，动辄几千上万 token。这些内容在对话里的二次利用率极低——
// 模型看完就需要它做判断，判断完这段正文再也不会被引用，却会跟着历史
// 一路重发到每一轮请求里，把上下文挤爆并持续推高成本。
//
// 8KB ≈ 2000~2700 个中文字 / 8000 个 ASCII 字符，足以容纳「一个文件的
// 相关片段」「一次命令的关键输出」，而把「整个文件」「整份日志」挡在外面。
const toolOutputCapBytes = 8 * 1024

// headKeepRatio 决定截断后保留头部与尾部的比例。
//
// 头尾都要留：头是「结果从哪开始」（文件开头、命令第一行输出），
// 尾是「怎么结束的」（报错在末尾、测试结论在末尾）。只留头会丢掉最关键的
// 失败信息——构建日志的 ERROR 几乎总在最后几行。
const headKeepRatio = 6 // 以 10 为分母：0.6 的整数表达，避免浮点常量转换问题

// capToolOutput 把超限的工具输出截成「头 + 省略说明 + 尾」。
//
// 截断必须落在 rune 边界：按字节切会切坏多字节字符，UI 与模型都会看到乱码。
// 返回的省略说明里带上总字节数与行数，让模型知道「这里还有更多」而不是
// 误以为输出就这么短——它能据此决定是否用更精确的检索再取一次。
func capToolOutput(output string) string {
	if output == "" {
		return output
	}
	if len(output) <= toolOutputCapBytes {
		return output
	}

	totalBytes := len(output)
	totalLines := strings.Count(output, "\n") + 1
	headBudget := toolOutputCapBytes * headKeepRatio / 10
	tailBudget := toolOutputCapBytes - headBudget

	head := cutAtRuneBoundary(output, headBudget, false)
	tail := cutAtRuneBoundary(output, tailBudget, true)

	omittedLines := totalLines - (strings.Count(head, "\n") + strings.Count(tail, "\n") + 1)
	if omittedLines < 0 {
		omittedLines = 0
	}
	marker := fmt.Sprintf(
		"\n\n… [输出已截断：原始 %s，共 %d 行；以上为开头 %s 与结尾 %s，"+
			"中间约 %d 行未显示。需要完整内容请用更精确的参数重新调用（如 grep 定位、read 带行范围、bash 重定向到文件后再查）。] …\n\n",
		humanBytes(totalBytes), totalLines, humanBytes(len(head)), humanBytes(len(tail)), omittedLines,
	)
	return head + marker + tail
}

// cutAtRuneBoundary 取前 n 字节或后 n 字节，并保证不切断多字节字符。
//
// fromTail 为真时取尾部。两端都做回退而不是前进：宁可少几个字节，
// 也不要切出半个字符。
func cutAtRuneBoundary(s string, n int, fromTail bool) string {
	if n <= 0 {
		return ""
	}
	if len(s) <= n {
		return s
	}
	if fromTail {
		start := len(s) - n
		for start < len(s) && !utf8.RuneStart(s[start]) {
			start++
		}
		return s[start:]
	}
	end := n
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}

// humanBytes 把字节数转成可读单位，供省略说明使用。
func humanBytes(n int) string {
	const k = 1024
	switch {
	case n >= k*k:
		return fmt.Sprintf("%.1fMB", float64(n)/(k*k))
	case n >= k:
		return fmt.Sprintf("%.1fKB", float64(n)/k)
	default:
		return fmt.Sprintf("%dB", n)
	}
}
