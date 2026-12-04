package ui

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// kbCitationPattern 匹配 kb_search 输出里的引用标记 `[cite:kc_...]`。
//
// 工具结果里每个片段形如：
//
//  1. [cite:kc_abc] 《员工手册》 片段#0 字节 0-120 相关度 0.016（hybrid）
//
// 这里只负责把标记抽出来，是否可点由界面决定（条目可能已被删除）。
var kbCitationPattern = regexp.MustCompile(`\[cite:([A-Za-z0-9_\-]+)\]`)

// kbCitation 是一条引用：片段 ID 与它在输出里的出现位置。
type kbCitation struct {
	ChunkID string
	Start   int
	End     int
}

// extractKBCitations 按出现顺序提取工具输出里的引用。
func extractKBCitations(output string) []kbCitation {
	matches := kbCitationPattern.FindAllStringSubmatchIndex(output, -1)
	if len(matches) == 0 {
		return nil
	}
	out := make([]kbCitation, 0, len(matches))
	for _, m := range matches {
		out = append(out, kbCitation{
			ChunkID: output[m[2]:m[3]],
			Start:   m[0],
			End:     m[1],
		})
	}
	return out
}

// stripKBCitations 去掉输出里的引用标记，得到给用户看的纯文本。
func stripKBCitations(output string) string {
	return strings.TrimSpace(kbCitationPattern.ReplaceAllString(output, ""))
}

// isKBSearchTool 判断工具名是否为知识库检索（含大小写与别名）。
func isKBSearchTool(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "kb_search", "kbsearch":
		return true
	default:
		return false
	}
}

// renderKBCitationCard 知识库检索结果卡片：每条命中一行，引用 ID 可点。
//
// 与通用工具卡的差别：这里把 `[cite:...]` 从正文里拿掉，改成行尾的「查看」
// 按钮——直接展示原始标记对用户没有意义，但保留可追溯的跳转入口。
func (app *ChatApp) renderKBCitationCard(c *ui.Context, tk *theme.Tokens, tool *ToolDisplayItem) bool {
	if !isKBSearchTool(tool.ToolName) {
		return false
	}
	body := stripKBCitations(tool.Output)
	if strings.TrimSpace(body) == "" {
		return false
	}
	citations := extractKBCitations(tool.Output)

	ui.Column(c).FillWidth().Gap(6).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			display.Icon(c, lucide.BookOpen(), display.IconProps{Size: 13}).TextColor(tk.Primary)
			display.Text(c, "知识库检索", display.TextProps{FontSize: FontCaption, Strong: true})
			ui.Spacer(c)
			display.Text(c, fmt.Sprintf("%d 条引用", len(citations)), display.TextProps{
				FontSize: FontCaption, Type: display.TextSecondary,
			})
		})
		display.Text(c, truncateRunes(body, 1200), display.TextProps{
			FontSize: FontSmall, Type: display.TextSecondary, Rows: 12,
		})
		if len(citations) > 0 {
			ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
				for i, cite := range citations {
					id := cite.ChunkID
					btn := ui.ButtonBase(c).Height(22).Padding(0, 8).Radius(11).
						Background(tk.FillSecondary).Border(1, tk.BorderSecondary).
						Cursor(ui.CursorPointer).Label("打开引用 " + id)
					btn.Children(func() {
						display.Text(c, fmt.Sprintf("引用 %d", i+1), display.TextProps{
							FontSize: FontCaption, Type: display.TextSecondary,
						})
					})
					if btn.Clicked() {
						app.OpenKnowledgeCitation(id)
					}
				}
			})
		}
	})
	return true
}
