package scheduler

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// TestCapToolOutput_ShortPassthrough 验证未超限的输出原样返回。
// 绝大多数工具输出都在 8KB 以内，这条路径不能被裁剪逻辑改动一个字节。
func TestCapToolOutput_ShortPassthrough(t *testing.T) {
	in := "hello\nworld"
	if got := capToolOutput(in); got != in {
		t.Fatalf("短输出被改动: %q", got)
	}
	if got := capToolOutput(""); got != "" {
		t.Fatalf("空输出应原样返回, got %q", got)
	}
}

// TestCapToolOutput_TruncatesWithMarker 验证超限时保留头尾并插入说明。
//
// 头尾都要留是硬要求：构建日志的 ERROR 几乎总在最后几行，
// 只保留开头会把最关键的失败信息裁掉。
func TestCapToolOutput_TruncatesWithMarker(t *testing.T) {
	var b strings.Builder
	b.WriteString("HEAD-MARKER\n")
	for i := 0; i < 4000; i++ {
		b.WriteString("填充行 filler line for padding\n")
	}
	b.WriteString("TAIL-MARKER-ERROR\n")
	in := b.String()

	out := capToolOutput(in)
	if len(out) > toolOutputCapBytes+600 { // 说明文字本身占一部分
		t.Fatalf("裁剪后仍过大: %d 字节", len(out))
	}
	if !strings.Contains(out, "HEAD-MARKER") {
		t.Fatal("未保留开头")
	}
	if !strings.Contains(out, "TAIL-MARKER-ERROR") {
		t.Fatal("未保留结尾（报错通常在末尾）")
	}
	if !strings.Contains(out, "输出已截断") {
		t.Fatal("缺少截断说明，模型会误以为输出就这么短")
	}
	// 说明里要带原始规模，模型据此判断是否该换更精确的调用方式。
	if !strings.Contains(out, "KB") {
		t.Fatalf("截断说明缺少原始大小: %q", out[len(out)/2:])
	}
}

// TestCapToolOutput_RuneBoundary 验证多字节字符不会被切坏。
//
// 按字节硬切会把中文切出半个字符，UI 与模型都会看到乱码；
// 必须回退到 rune 边界。
func TestCapToolOutput_RuneBoundary(t *testing.T) {
	// 全中文，每个 3 字节，8KB 边界必然落在字符中间。
	in := strings.Repeat("中文测试内容", 2000)
	out := capToolOutput(in)
	if !utf8.ValidString(out) {
		t.Fatal("裁剪结果包含非法 UTF-8（切坏了多字节字符）")
	}
	for _, r := range out {
		if r == utf8.RuneError {
			t.Fatal("裁剪结果出现替换字符")
		}
	}
}

// TestCapToolOutput_KeepsProportion 验证保留量接近上限而非过度裁剪。
func TestCapToolOutput_KeepsProportion(t *testing.T) {
	in := strings.Repeat("x", toolOutputCapBytes*4)
	out := capToolOutput(in)
	if len(out) < toolOutputCapBytes {
		t.Fatalf("裁剪过度: 保留 %d 字节，上限 %d", len(out), toolOutputCapBytes)
	}
}
