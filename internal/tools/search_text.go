package tools

import (
	"fmt"
	"strings"
)

// WebSearchResult 一条搜索结果的展示字段。
//
// 这个类型与格式化函数放在 tools 根包而不是 builtin：它定义的是「搜索结果的
// 文本契约」——本地 WebSearch 工具与服务端内置搜索（web_search_call）都要
// 产出同一种文本，UI 的搜索卡片才能用同一套解析器渲染两边的结果。
type WebSearchResult struct {
	Title    string
	URL      string
	Snippet  string
	SiteName string
	Date     string
}

// FormatWebSearchResults 按既有契约格式化搜索结果。
//
// 契约（UI 的 parseWebSearchOutput 依赖它，改动需同步）：
//
//	Web search results for query: "<query>" (via <source>)
//
//	Links:
//	- [Title](url) - snippet
//
//	REMINDER: ...
func FormatWebSearchResults(query string, items []WebSearchResult, sourceName string) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Web search results for query: %q", query))
	if sourceName != "" {
		sb.WriteString(fmt.Sprintf(" (via %s)", sourceName))
	}
	sb.WriteString("\n\n")

	if len(items) == 0 {
		sb.WriteString("No relevant web search results found for the given query and domain filters.\n\n")
	} else {
		sb.WriteString("Links:\n")
		for _, item := range items {
			displayTitle := item.Title
			if displayTitle == "" {
				displayTitle = item.URL
			}
			snippet := strings.TrimSpace(item.Snippet)
			if snippet != "" {
				sb.WriteString(fmt.Sprintf("- [%s](%s) - %s\n", displayTitle, item.URL, snippet))
			} else {
				sb.WriteString(fmt.Sprintf("- [%s](%s)\n", displayTitle, item.URL))
			}
		}
		sb.WriteString("\n")
	}

	sb.WriteString("REMINDER: You MUST include the sources above in your response to the user using markdown hyperlinks.\n")
	return strings.TrimSpace(sb.String())
}
