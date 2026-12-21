package ui

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/chat/model"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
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
			display.Text(c, locales.KnowledgeCiteSearch(), display.TextProps{FontSize: FontCaption, Strong: true})
			ui.Spacer(c)
			display.Text(c, locales.KnowledgeCiteCount(len(citations)), display.TextProps{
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
						Cursor(ui.CursorPointer).Label(locales.KnowledgeCiteOpen(id))
					btn.Children(func() {
						display.Text(c, locales.KnowledgeCiteIndex(i+1), display.TextProps{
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

// renderKnowledgeSources 在回答下方渲染本消息引用到的知识库来源列表。
//
// 正文里的角标已可点开片段全文（renderTextPart + openMarkdownLink 路由），
// 这里再给一份「引用来源」清单便于整体回看。只列正文真正引用到、且有工具结果
// 支撑的片段：工具卡里检索到但正文没引用的不列，避免误导「这些都用了」。
func (app *ChatApp) renderKnowledgeSources(c *ui.Context, m *ChatMessageItem) {
	if m == nil {
		return
	}
	refs := model.CollectKnowledgeCitations(m.Parts)
	if len(refs) == 0 {
		return
	}
	texts := make([]string, 0, len(m.Parts))
	for _, p := range m.Parts {
		if p.Kind == PartText && strings.TrimSpace(p.Text) != "" {
			texts = append(texts, p.Text)
		}
	}
	cites := model.ReferencedKnowledgeCitations(texts, refs)
	if len(cites) == 0 {
		return
	}
	tk := themeutil.Of(c)
	ui.Column(c).FillWidth().Gap(4).Padding(2, 0, 2, 8).Children(func() {
		display.Text(c, locales.KnowledgeCiteSources(), display.TextProps{
			FontSize: FontCaption, Type: display.TextSecondary, Strong: true,
		})
		ui.Row(c).FillWidth().Wrap().Gap(6).Children(func() {
			for _, cite := range cites {
				id := cite.ChunkID
				label := strconv.Itoa(cite.Num)
				if cite.Title != "" {
					label = fmt.Sprintf("%d. %s", cite.Num, cite.Title)
				}
				btn := ui.ButtonBase(c).Height(22).Padding(0, 8).Radius(11).
					Background(tk.FillSecondary).Border(1, tk.BorderSecondary).
					Cursor(ui.CursorPointer).Label(label)
				btn.Children(func() {
					display.Text(c, label, display.TextProps{
						FontSize: FontCaption, Type: display.TextSecondary,
					})
				})
				if btn.Clicked() {
					app.OpenKnowledgeCitation(id)
				}
			}
		})
	})
}
