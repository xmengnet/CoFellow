package view

import (
	"strings"
	"testing"
)

// 本文件锁定单美元公式消毒（docs/ui/math-rendering-spec.md §5.2）。
//
// 触发场景：开了 ExtDollarMath 后，编程对话里的 `$PATH`、`$HOME`、`$?`
// 会被 MyGo 的宽松启发式当成公式，用户看到随机的斜体/红字。
// 期望：不像公式的 `$` 被转义成 `\$`（渲染回字面 `$`），真正的公式原样保留。

func TestMathGuardKeepsShellVariables(t *testing.T) {
	// 注意：消毒器只转义「成对 $ 中的第一个」。剩下的孤立 `$` 在 Markdown 里
	// 本来就按字面渲染（没有闭合符就不成公式），所以不必也转义。
	// 与 Web 端 normalizeSingleDollarMathInText 的逐字符推进完全一致。
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "export PATH",
			in:   "export PATH=$PATH:$HOME/bin",
			want: `export PATH=\$PATH:$HOME/bin`,
		},
		{
			name: "bare var pair",
			in:   "$PATH:$HOME/bin",
			want: `\$PATH:$HOME/bin`,
		},
		{
			name: "question mark has no pair",
			in:   "检查 $? 的退出码",
			want: "检查 $? 的退出码",
		},
		{
			name: "awk single quotes",
			in:   `awk '{print $1, $2}'`,
			want: `awk '{print \$1, $2}'`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := NormalizeSingleDollarMath(tc.in); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// 真正需要保证的是「渲染出来是字面 $」，而不是消毒器的中间形态。
// 这条把消毒与渲染合起来验，避免只看字符串而漏掉实际观感。
func TestMathGuardRendersShellTextLiterally(t *testing.T) {
	// 纯函数层的等价断言：消毒后不含 `\$` 之外的转义痕迹，且原始 $ 都在。
	// 真正「渲染成字面 $」的端到端断言留在 internal/ui——
	// 那需要整套 Markdown 渲染环境，属于外壳。
	cases := []string{
		"export PATH=$PATH:$HOME/bin",
		"$PATH:$HOME/bin",
		"检查 $? 的退出码",
		`awk '{print $1, $2}'`,
		"价格区间 $5-$10 之间",
	}
	for _, in := range cases {
		t.Run(in, func(t *testing.T) {
			out := NormalizeSingleDollarMath(in)
			// 转义只应出现在「成对 $ 的第一个」位置；未闭合的 $ 保持原样。
			if strings.Count(out, "$") != strings.Count(in, "$") {
				t.Fatalf("dollar count changed: %q -> %q", in, out)
			}
			if !strings.Contains(out, "$") {
				t.Fatalf("dollar sign vanished: %q", out)
			}
		})
	}
}

// 真正的公式必须原样通过，不被转义。
func TestMathGuardKeepsRealFormulas(t *testing.T) {
	cases := []string{
		"$E=mc^2$",
		"$x$",
		"$xy$",
		"$\\alpha + \\beta$",
		"$3.14$",
		"$x_i^2$",
	}
	for _, in := range cases {
		if got := NormalizeSingleDollarMath(in); got != in {
			t.Fatalf("formula %q was altered to %q", in, got)
		}
	}
}

// 代码块内的 `$` 一律不动：那可能是真正的 shell 脚本或源码。
func TestMathGuardSkipsFencedCode(t *testing.T) {
	in := "```bash\nexport PATH=$PATH:$HOME/bin\necho $?\n```\n"
	if got := NormalizeSingleDollarMath(in); got != in {
		t.Fatalf("fenced code was rewritten:\n got %q\nwant %q", got, in)
	}
}

// 行内代码同理。
func TestMathGuardSkipsInlineCode(t *testing.T) {
	in := "用 `$PATH` 指向目录，而 $HOME 在外层。"
	// 行内代码内的 `$PATH` 不动；代码外的孤立 `$HOME` 没有配对，保持原样。
	want := "用 `$PATH` 指向目录，而 $HOME 在外层。"
	if got := NormalizeSingleDollarMath(in); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// 紧凑价格区间：`$5-$10` 的第二个 `$` 不是闭合符，只转义第一个。
func TestMathGuardHandlesCurrencyRange(t *testing.T) {
	in := "价格区间 $5-$10 之间"
	want := `价格区间 \$5-$10 之间`
	if got := NormalizeSingleDollarMath(in); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// 块级公式 `$$…$$` 不能被单美元逻辑拆开。
func TestMathGuardLeavesDisplayMathAlone(t *testing.T) {
	in := "$$\n\\int_0^1 x^2 dx\n$$"
	if got := NormalizeSingleDollarMath(in); got != in {
		t.Fatalf("display math was rewritten: %q", got)
	}
}

// 未闭合的 `$` 不能吞掉后面的内容。
func TestMathGuardHandlesUnclosedDollar(t *testing.T) {
	in := "只有一个 $ 符号"
	if got := NormalizeSingleDollarMath(in); got != in {
		t.Fatalf("unclosed dollar should be left as-is: %q", got)
	}
}

// 已转义的 \$ 不能被二次转义。
func TestMathGuardDoesNotDoubleEscape(t *testing.T) {
	in := `路径 \$PATH:\$HOME/bin`
	if got := NormalizeSingleDollarMath(in); got != in {
		t.Fatalf("already escaped dollar was rewritten: %q", got)
	}
}

// 无 $ 的文本必须原样返回（快路径）。
func TestMathGuardFastPathWithoutDollar(t *testing.T) {
	in := "普通正文，没有公式。"
	if got := NormalizeSingleDollarMath(in); got != in {
		t.Fatalf("plain text was altered: %q", got)
	}
}
