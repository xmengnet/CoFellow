package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/composer"
)

// activeComposerToken 返回当前活动 token，并在文本未变、光标仍在 token 内时复用快照。
//
// 快照的意义与 ZCode 的 activePromptInputToken 一致：方向键只移动光标，
// 不该让候选面板按光标前缀反复重过滤；光标离开 token 才关闭。
func (app *ChatApp) activeComposerToken() (composerTokenInfo, bool) {
	if snap := app.composerTokenSnap; snap != nil && snap.Input == app.Input {
		if app.composerCaret > snap.Start && app.composerCaret <= snap.Caret {
			return composerTokenInfo{
				Kind:  snap.Kind,
				Query: snap.Query,
				Start: snap.Start,
				Caret: snap.Caret,
			}, true
		}
	}

	tok, ok := composerTokenAt(app.Input, app.composerCaret)
	if !ok {
		app.composerTokenSnap = nil
		return composerTokenInfo{}, false
	}
	app.composerTokenSnap = &composerTokenState{
		Input: app.Input,
		Kind:  tok.Kind,
		Query: tok.Query,
		Start: tok.Start,
		Caret: tok.Caret,
	}
	return tok, true
}

// composerTokens 扫描整段输入，找出所有 @提及 与 /技能 片段。
//
// 边界规则来自 internal/composer，与 activeComposerToken、发送侧
// mentionPaths 共用同一套语义。返回的区间是 rune 下标。
func composerTokens(input string) []composerSpan {
	spans := composer.Spans(input)
	if len(spans) == 0 {
		return nil
	}
	out := make([]composerSpan, 0, len(spans))
	for _, s := range spans {
		out = append(out, composerSpan{Kind: string(s.Kind), Start: s.Start, End: s.End})
	}
	return out
}

// composerSpan 是输入框里一段需要上色的片段（rune 区间）。
type composerSpan struct {
	Kind  string // "mention" 文件提及 / "slash" 命令技能
	Start int
	End   int
}

// composerHighlightRanges 把扫描结果转成 mygo 的 TextRange 列表。
//
// 配色对齐原版 ZCode 的语义分组：文件用链接蓝，命令/技能用紫。
// Weight 600 让它们在一段普通文字里立刻跳出来（图一的效果）。
func composerHighlightRanges(input string, tk *theme.Tokens) []ui.TextRange {
	spans := composerTokens(input)
	if len(spans) == 0 {
		return nil
	}
	ranges := make([]ui.TextRange, 0, len(spans))
	for _, s := range spans {
		ranges = append(ranges, ui.TextRange{
			Start:  s.Start,
			End:    s.End,
			Color:  composerSpanColor(s.Kind, tk),
			Weight: 600,
		})
	}
	return ranges
}

// composerSpanColor 是输入框与消息气泡共用的 token 配色：
// 文件蓝、命令/技能紫、会话青。
func composerSpanColor(kind string, tk *theme.Tokens) ui.Color {
	switch kind {
	case "slash", "skill":
		return tk.Purple
	case "session":
		return tk.Cyan
	default:
		return tk.Blue
	}
}

// composerRichSpans 与 composerHighlightRanges 同源同色，供不支持 TextRange 的
// 文本元素使用（例如用户消息气泡的 ui.RichText）：`@文件` 蓝、`/命令` 与
// `$技能` 紫、`#会话` 青，其余文字不设样式，继承调用方的正文颜色与字号。
func composerRichSpans(input string, tk *theme.Tokens) []ui.Span {
	spans := composerTokens(input)
	if len(spans) == 0 {
		return []ui.Span{{Text: input}}
	}
	runes := []rune(input)
	out := make([]ui.Span, 0, len(spans)+1)
	cursor := 0
	for _, s := range spans {
		if s.Start > cursor {
			out = append(out, ui.Span{Text: string(runes[cursor:s.Start])})
		}
		out = append(out, ui.Span{
			Text:   string(runes[s.Start:s.End]),
			Color:  composerSpanColor(s.Kind, tk),
			Weight: 600,
		})
		cursor = s.End
	}
	if cursor < len(runes) {
		out = append(out, ui.Span{Text: string(runes[cursor:])})
	}
	return out
}
