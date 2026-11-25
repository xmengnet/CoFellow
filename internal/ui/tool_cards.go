package ui

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"zcode-go/internal/core/types"
	"zcode-go/internal/ui/components"
)

// TodoItemParsed 待办任务解析项
type TodoItemParsed struct {
	Content  string `json:"content"`
	Status   string `json:"status"` // "pending", "in_progress", "completed"
	Priority string `json:"priority"`
}

// parseTodoInput 从 TodoWrite/TodoRead 的 Input 中解析出待办项列表
func parseTodoInput(raw string) []TodoItemParsed {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	// 支持两种格式：直接数组 [{"content":"..."}, ...] 或包裹在 {"todos":[...]}
	var wrapper struct {
		Todos []TodoItemParsed `json:"todos"`
	}
	if err := json.Unmarshal([]byte(raw), &wrapper); err == nil && len(wrapper.Todos) > 0 {
		return wrapper.Todos
	}

	var list []TodoItemParsed
	if err := json.Unmarshal([]byte(raw), &list); err == nil {
		return list
	}
	return nil
}

// parseFilePath 从工具输入中提取文件路径
func parseFilePath(toolName, rawInput, output string) string {
	var obj map[string]any
	if err := json.Unmarshal([]byte(rawInput), &obj); err == nil {
		if fp, ok := obj["file_path"].(string); ok && fp != "" {
			return fp
		}
		if p, ok := obj["path"].(string); ok && p != "" {
			return p
		}
	}
	// 兜底尝试从第一行分析
	lines := strings.Split(output, "\n")
	if len(lines) > 0 && strings.HasPrefix(lines[0], "--- ") {
		return strings.TrimPrefix(lines[0], "--- ")
	}
	return toolName
}

// isWriteTool 判断是否为新建或全量写入工具
func isWriteTool(name, output string) bool {
	lower := strings.ToLower(name)
	if lower == "write" || lower == "write_to_file" || lower == "create_file" {
		return true
	}
	if strings.Contains(output, "File successfully written") || strings.Contains(output, "successfully created") {
		return true
	}
	return false
}

// isFileModificationTool 判断是否为文件创建、修改或差异类工具
func isFileModificationTool(name string) bool {
	switch strings.ToLower(name) {
	case "write", "edit", "diff", "write_to_file", "create_file", "apply_patch", "patch":
		return true
	default:
		return false
	}
}

// isUnifiedDiff 判断文本是否符合 Unified Diff 格式
func isUnifiedDiff(text string) bool {
	lines := strings.Split(text, "\n")
	hasHeader := false
	hasChunk := false
	for _, l := range lines {
		trimmed := strings.TrimSpace(l)
		if strings.HasPrefix(trimmed, "--- ") || strings.HasPrefix(trimmed, "+++ ") {
			hasHeader = true
		}
		if strings.HasPrefix(trimmed, "@@") && strings.Contains(trimmed, "@@") {
			hasChunk = true
		}
		if hasHeader || hasChunk {
			return true
		}
	}
	return false
}

// buildNewFileDiff 把全量文件内容构造成 unified diff 格式（全为新增行）
func buildNewFileDiff(path, content string) string {
	lines := strings.Split(content, "\n")
	var sb strings.Builder
	sb.WriteString("--- /dev/null\n")
	sb.WriteString("+++ " + path + "\n")
	sb.WriteString(fmt.Sprintf("@@ -0,0 +1,%d @@\n", len(lines)))
	for _, l := range lines {
		sb.WriteString("+" + l + "\n")
	}
	return sb.String()
}

// extractFileContent 从工具输入 JSON 中解析文本内容
func extractFileContent(rawInput string) string {
	var obj map[string]any
	if err := json.Unmarshal([]byte(rawInput), &obj); err == nil {
		if c, ok := obj["content"].(string); ok {
			return c
		}
		if c, ok := obj["text"].(string); ok {
			return c
		}
		if c, ok := obj["new_string"].(string); ok {
			return c
		}
	}
	return ""
}

// parseBashCommand 从 Bash 工具输入中提取命令
func parseBashCommand(rawInput string) string {
	var obj map[string]any
	if err := json.Unmarshal([]byte(rawInput), &obj); err == nil {
		if cmd, ok := obj["command"].(string); ok && cmd != "" {
			return cmd
		}
	}
	trimmed := strings.TrimSpace(rawInput)
	if strings.HasPrefix(trimmed, "$ ") {
		return strings.TrimPrefix(trimmed, "$ ")
	}
	return trimmed
}

// parseSearchQuery 从搜索/目录类工具输入中提取查询或模式
func parseSearchQuery(toolName, rawInput string) string {
	var obj map[string]any
	if err := json.Unmarshal([]byte(rawInput), &obj); err == nil {
		for _, key := range []string{"query", "pattern", "path", "search_query", "searchQuery", "url", "prompt"} {
			if v, ok := obj[key].(string); ok && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		}
	}
	trimmed := strings.TrimSpace(rawInput)
	if len(trimmed) > 60 {
		return trimmed[:57] + "..."
	}
	return trimmed
}

// formatExtBadge 根据文件扩展名返回原版风格的语言小药丸（如 -GO, -TS, -MD）
func formatExtBadge(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".go":
		return "-GO"
	case ".ts", ".tsx":
		return "-TS"
	case ".js", ".jsx":
		return "-JS"
	case ".json":
		return "-JSON"
	case ".md":
		return "-MD"
	case ".css":
		return "-CSS"
	case ".html":
		return "-HTML"
	case ".sh", ".bash", ".zsh":
		return "-SH"
	default:
		if len(ext) > 1 {
			return "-" + strings.ToUpper(ext[1:])
		}
		return "-FILE"
	}
}

// renderCustomToolCard 针对待办、代码编辑、文件查阅、终端执行等核心工具的高保真渲染
func (app *ChatApp) renderCustomToolCard(c *ui.Context, tool *ToolDisplayItem) bool {
	tk := theme.TokensOf(c)
	name := strings.ToLower(tool.ToolName)

	switch {
	case name == "agent" || (name == "task" && tool.Subagent != nil):
		return app.renderSubagentCard(c, tk, tool)

	case name == "todowrite" || name == "todoread" || strings.Contains(name, "todo"):
		app.renderTodoCard(c, tk, tool)
		return true

	case isFileModificationTool(name) || isDiffOutput(tool.Output, tool.ToolName):
		app.renderEditDiffCard(c, tk, tool)
		return true

	case name == "read" || name == "readsessioncontext":
		app.renderReadCard(c, tk, tool)
		return true

	case isWebSearchTool(name):
		app.renderWebSearchResultsCard(c, tk, tool)
		return true

	case isWebFetchTool(name):
		app.renderWebFetchCard(c, tk, tool)
		return true

	case name == "search" || name == "grep" || name == "glob" || name == "list_files" || name == "listfiles":
		app.renderSearchCard(c, tk, tool)
		return true

	case name == "bash" || strings.HasPrefix(strings.TrimSpace(tool.Output), "$") || name == "terminal":
		app.renderTerminalCard(c, tk, tool)
		return true

	default:
		return false // 回退到通用工具卡
	}
}

// isWebSearchTool / isWebFetchTool 统一工具名大小写与下划线别名。
// 内核注册名是 WebSearch 与 web_fetch；MCP/历史消息可能给出 web_search/webfetch/fetch。
func isWebSearchTool(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "websearch", "web_search":
		return true
	default:
		return false
	}
}

func isWebFetchTool(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "web_fetch", "webfetch", "fetch":
		return true
	default:
		return false
	}
}

// ==========================================
// 1. 待办任务卡片 (Todo Card)
// ==========================================
func (app *ChatApp) renderTodoCard(c *ui.Context, tk *theme.Tokens, tool *ToolDisplayItem) {
	todos := parseTodoInput(tool.Input)
	if len(todos) == 0 {
		// 尝试从 Output 解析
		todos = parseTodoInput(tool.Output)
	}

	completedCount := 0
	inProgressItem := ""
	for _, item := range todos {
		if item.Status == "completed" {
			completedCount++
		} else if item.Status == "in_progress" && inProgressItem == "" {
			inProgressItem = item.Content
		}
	}
	if inProgressItem == "" && len(todos) > 0 {
		inProgressItem = todos[0].Content
	}
	if inProgressItem == "" {
		inProgressItem = "待办事项更新"
	}

	toggleLabel := "Expand"
	if tool.Expanded {
		toggleLabel = "Collapse"
	}

	// 摘要行：📋 待办 <进行中内容> 0/4 ⌵
	summary := ui.ButtonBase(c).Row().FillWidth().Gap(8).AlignItems(ui.Center).Padding(4, 6).
		Cursor(ui.CursorPointer).Label(toggleLabel)

	summary.Children(func() {
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(6).Children(func() {
			display.Icon(c, lucide.ListTodo(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.TextTertiary)
			display.Text(c, "待办", display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
		})
		ui.Row(c).Grow(1).MinWidth(0).Clip().Children(func() {
			display.Text(c, inProgressItem, display.TextProps{Type: display.TextSecondary, FontSize: FontBody, Rows: 1})
		})
		display.Text(c, fmt.Sprintf("%d/%d", completedCount, len(todos)), display.TextProps{
			Type:     display.TextSecondary,
			FontSize: FontSmall,
			Rows:     1,
		}).TextColor(tk.TextTertiary).Shrink(0)
		chevron := display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: 12}).Shrink(0)
		if tool.Expanded {
			chevron.Rotate(90)
		}
	})

	if summary.Clicked() {
		tool.Expanded = !tool.Expanded
	}

	// 展开列表详情体
	if tool.Expanded && len(todos) > 0 {
		ui.Column(c).Padding(2, 4, 6, 4).Children(func() {
			ui.Column(c).Padding(12, 16).Radius(12).
				Background(tk.FillQuaternary).Border(1, tk.BorderSecondary).Gap(10).Children(func() {
				for _, item := range todos {
					app.renderTodoListItem(c, tk, item)
				}
			})
		})
	}
}

func (app *ChatApp) renderTodoListItem(c *ui.Context, tk *theme.Tokens, item TodoItemParsed) {
	ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
		switch item.Status {
		case "in_progress":
			// 正在进行中：高亮粗体 + 右箭头
			display.Icon(c, lucide.ArrowRight(), display.IconProps{Size: 12}).TextColor(tk.Primary)
			display.Text(c, item.Content, display.TextProps{FontSize: FontBody, Strong: true})
		case "completed":
			// 已完成：对勾 + 淡色
			display.Icon(c, lucide.Check(), display.IconProps{Size: 12}).TextColor(tk.Success)
			display.Text(c, item.Content, display.TextProps{Type: display.TextSecondary, FontSize: FontBody})
		default:
			// 未开始待办：圆圈 + 常规
			display.Icon(c, lucide.Circle(), display.IconProps{Size: 10}).TextColor(tk.TextTertiary)
			display.Text(c, item.Content, display.TextProps{Type: display.TextSecondary, FontSize: FontBody})
		}
	})
}

// ==========================================
// 2. 编辑文件 Diff 卡片 (Edit Diff Card)
// ==========================================
func (app *ChatApp) renderEditDiffCard(c *ui.Context, tk *theme.Tokens, tool *ToolDisplayItem) {
	fullPath := parseFilePath(tool.ToolName, tool.Input, tool.Output)
	fileName := filepath.Base(fullPath)
	dirPath := filepath.Dir(fullPath)
	if dirPath == "." {
		dirPath = ""
	} else if !strings.HasSuffix(dirPath, "/") {
		dirPath += "/"
	}
	extBadge := formatExtBadge(fullPath)
	add, del := calcDiffStats(tool.Output)
	isWrite := isWriteTool(tool.ToolName, tool.Output)

	// 若为新建文件/全量写入工具，且 tool.Output 仅为状态说明，提取内容统计实际新增行数
	var fileContent string
	if isWrite || (add == 0 && del == 0) {
		fileContent = extractFileContent(tool.Input)
		resolvedPath := fullPath
		ws := app.resolveCurrentWorkspaceRoot()
		if !filepath.IsAbs(resolvedPath) && ws != "" {
			resolvedPath = filepath.Join(ws, resolvedPath)
		}
		if fileContent == "" && fullPath != "" {
			if data, err := os.ReadFile(resolvedPath); err == nil {
				fileContent = string(data)
			} else if data, err := os.ReadFile(fullPath); err == nil {
				fileContent = string(data)
			}
		}
		if fileContent != "" && add == 0 && del == 0 {
			add = len(strings.Split(fileContent, "\n"))
		}
	}

	toggleLabel := "Expand"
	if tool.Expanded {
		toggleLabel = "Collapse"
	}

	var openInSidePane bool

	// 摘要行：✎ 编辑/新建 -GO chat.go apps/zcode-go/internal/ui/ +3 -3 ⌵  [在侧栏预览]
	ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
		summary := ui.ButtonBase(c).Row().Grow(1).MinWidth(0).Gap(8).AlignItems(ui.Center).Padding(4, 6).
			Cursor(ui.CursorPointer).Label(toggleLabel)

		summary.Children(func() {
			ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(6).Children(func() {
				icon := lucide.Pencil()
				badgeText := "编辑"
				if isWrite {
					icon = lucide.FilePlus()
					badgeText = "新建"
				}
				display.Icon(c, icon, display.IconProps{Size: display.IconSmall}).
					TextColor(tk.TextTertiary)
				display.Text(c, badgeText, display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
				if extBadge != "" {
					display.Tag(c, extBadge, display.TagProps{Size: theme.Small, Color: display.TagProcessing})
				}
			})

			ui.Row(c).Grow(1).MinWidth(0).Clip().AlignItems(ui.Center).Gap(6).Children(func() {
				display.Text(c, fileName, display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
				if dirPath != "" {
					display.Text(c, dirPath, display.TextProps{Type: display.TextSecondary, FontSize: FontSmall, Rows: 1}).
						TextColor(tk.TextTertiary)
				}
			})

			// +N -M 统计徽标
			if add > 0 || del > 0 {
				ui.Row(c).Shrink(0).Gap(4).Children(func() {
					if add > 0 {
						display.Text(c, fmt.Sprintf("+%d", add), display.TextProps{FontSize: FontSmall, Strong: true, Rows: 1}).
							TextColor(tk.Success)
					}
					if del > 0 {
						display.Text(c, fmt.Sprintf("-%d", del), display.TextProps{FontSize: FontSmall, Strong: true, Rows: 1}).
							TextColor(tk.Error)
					}
				})
			}

			chevron := display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: 12}).Shrink(0)
			if tool.Expanded {
				chevron.Rotate(90)
			}
		})

		if summary.Clicked() {
			tool.Expanded = !tool.Expanded
		}

		// 右侧快捷按钮：在侧栏打开/预览
		sideBtn := ui.ButtonBase(c).Height(24).PaddingX(6).Radius(tk.BorderRadiusSM).
			Background(tk.FillQuaternary).Cursor(ui.CursorPointer).Label("在侧栏打开 " + fileName)
		sideBtn.Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
				display.Icon(c, lucide.PanelRightOpen(), display.IconProps{Size: 12}).TextColor(tk.TextSecondary)
				display.Text(c, "在侧栏预览", display.TextProps{Type: display.TextSecondary, FontSize: FontCaption, Rows: 1})
			})
		})
		if sideBtn.Clicked() {
			openInSidePane = true
		}
	})

	if openInSidePane {
		app.openToolFileInSidePane(fullPath, tool)
	}

	// 展开 Diff 视图体
	if tool.Expanded && strings.TrimSpace(tool.Output) != "" {
		diffBody := tool.Output
		if !isUnifiedDiff(diffBody) {
			if fileContent == "" {
				fileContent = extractFileContent(tool.Input)
			}
			if fileContent == "" && fullPath != "" {
				resolvedPath := fullPath
				ws := app.resolveCurrentWorkspaceRoot()
				if !filepath.IsAbs(resolvedPath) && ws != "" {
					resolvedPath = filepath.Join(ws, resolvedPath)
				}
				if data, err := os.ReadFile(resolvedPath); err == nil {
					fileContent = string(data)
				} else if data, err := os.ReadFile(fullPath); err == nil {
					fileContent = string(data)
				}
			}
			if fileContent != "" {
				diffBody = buildNewFileDiff(fullPath, fileContent)
			}
		}
		ui.Column(c).Padding(2, 4, 6, 4).Children(func() {
			ui.Scroll(c).Vertical().MaxHeight(360).Radius(10).
				Background(tk.FillQuaternary).Border(1, tk.BorderSecondary).Children(func() {
				components.DiffView(c, diffBody)
			})
		})
	}
}

// openToolFileInSidePane 提取文件真实路径与内容，并在侧栏面板以只读文件或 Diff 标签页打开
func (app *ChatApp) openToolFileInSidePane(fullPath string, tool *ToolDisplayItem) {
	if fullPath == "" {
		return
	}
	resolvedPath := fullPath
	ws := app.resolveCurrentWorkspaceRoot()
	if !filepath.IsAbs(resolvedPath) && ws != "" {
		resolvedPath = filepath.Join(ws, resolvedPath)
	}

	var content string
	if data, err := os.ReadFile(resolvedPath); err == nil {
		content = string(data)
	} else if data, err := os.ReadFile(fullPath); err == nil {
		content = string(data)
	} else {
		content = extractFileContent(tool.Input)
	}

	isDiff := isUnifiedDiff(tool.Output)
	if !isDiff || isWriteTool(tool.ToolName, tool.Output) {
		if content == "" {
			content = tool.Output
		}
		app.OpenFileTab(resolvedPath, content)
	} else {
		app.OpenDiffTab(resolvedPath, tool.Output)
	}
}

// ==========================================
// 3. 查阅文件卡片 (Read Card) - 单行紧凑，点击右侧打开预览
// ==========================================
func (app *ChatApp) renderReadCard(c *ui.Context, tk *theme.Tokens, tool *ToolDisplayItem) {
	fullPath := parseFilePath(tool.ToolName, tool.Input, tool.Output)
	fileName := filepath.Base(fullPath)
	dirPath := filepath.Dir(fullPath)
	if dirPath == "." {
		dirPath = ""
	} else if !strings.HasSuffix(dirPath, "/") {
		dirPath += "/"
	}
	extBadge := formatExtBadge(fullPath)

	// 对齐原版：只读文件不展开海量代码，保持单行紧凑。
	// 点击整行可在右侧 Side Pane 优雅打开文件只读预览。
	row := ui.ButtonBase(c).Row().FillWidth().Gap(8).AlignItems(ui.Center).Padding(4, 6).
		Cursor(ui.CursorPointer).Label("在侧栏打开 " + fileName)

	row.Children(func() {
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(6).Children(func() {
			display.Icon(c, lucide.FileText(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.TextTertiary)
			display.Text(c, "查阅", display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
			if extBadge != "" {
				display.Tag(c, extBadge, display.TagProps{Size: theme.Small, Color: display.TagGray})
			}
		})

		ui.Row(c).Grow(1).MinWidth(0).Clip().AlignItems(ui.Center).Gap(6).Children(func() {
			display.Text(c, fileName, display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
			if dirPath != "" {
				display.Text(c, dirPath, display.TextProps{Type: display.TextSecondary, FontSize: FontSmall, Rows: 1}).
					TextColor(tk.TextTertiary)
			}
		})

		display.Text(c, "在侧栏预览", display.TextProps{Type: display.TextSecondary, FontSize: FontCaption, Rows: 1}).
			TextColor(tk.TextQuaternary).Shrink(0)
	})

	if row.Clicked() {
		content := tool.Output
		if content == "" {
			content = "// 文件内容为空"
		}
		app.OpenFileTab(fullPath, content)
	}
}

// ==========================================
// 3.1 搜索/目录检索卡片 (Search Card) - 单行紧凑，屏蔽输出
// ==========================================
func (app *ChatApp) renderSearchCard(c *ui.Context, tk *theme.Tokens, tool *ToolDisplayItem) {
	name := strings.ToLower(tool.ToolName)
	query := parseSearchQuery(name, tool.Input)
	if query == "" {
		query = "检索内容"
	}

	title := "搜索"
	switch name {
	case "glob":
		title = "文件匹配"
	case "grep":
		title = "正则搜索"
	case "list_files", "listfiles":
		title = "列出目录"
	}

	ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Padding(4, 6).Children(func() {
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(6).Children(func() {
			display.Icon(c, lucide.Search(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.TextTertiary)
			display.Text(c, title, display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
		})

		ui.Row(c).Grow(1).MinWidth(0).Clip().Children(func() {
			display.Text(c, query, display.TextProps{Type: display.TextSecondary, FontSize: FontBody, Rows: 1, Code: true})
		})

		display.Tag(c, "完成", display.TagProps{Size: theme.Small, Color: display.TagSuccess}).Shrink(0)
	})
}

// ==========================================
// 3.2 联网搜索结果卡 (Web Search Results Card)
// ==========================================

// webSearchCandidate 是从工具输出解析出的一条候选结果。
type webSearchCandidate struct {
	Title   string
	URL     string
	Snippet string
}

// webSearchParsed 是搜索工具输出的摘要视图。
// 只用于渲染，不写回工具输出，避免再引入第二份搜索状态。
type webSearchParsed struct {
	Query      string
	Source     string
	Candidates []webSearchCandidate
	Notice     string
	Status     string
}

var (
	webSearchHeaderPattern = regexp.MustCompile(`(?m)^Web search results for query:\s*"([^"]*)"(?:\s*\(via\s+([^)]+)\))?`)
	webSearchLinkPattern   = regexp.MustCompile(`^-\s+\[([^\]]+)\]\(([^)]+)\)(?:\s+-\s+(.*))?$`)
)

// parseWebSearchOutput 解析 formatSearchResults 的文本契约以及 MCP 工具常见的 markdown 链接列表。
func parseWebSearchOutput(query, output string) webSearchParsed {
	parsed := webSearchParsed{Query: strings.TrimSpace(query)}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if match := webSearchHeaderPattern.FindStringSubmatch(line); match != nil {
			if parsed.Query == "" {
				parsed.Query = strings.TrimSpace(match[1])
			}
			parsed.Source = strings.TrimSpace(match[2])
			continue
		}
		if strings.HasPrefix(line, "Status:") {
			parsed.Status = strings.TrimSpace(strings.TrimPrefix(line, "Status:"))
			continue
		}
		if strings.HasPrefix(line, "Notice:") {
			parsed.Notice = strings.TrimSpace(strings.TrimPrefix(line, "Notice:"))
			continue
		}
		if match := webSearchLinkPattern.FindStringSubmatch(line); match != nil {
			parsed.Candidates = append(parsed.Candidates, webSearchCandidate{
				Title:   strings.TrimSpace(match[1]),
				URL:     strings.TrimSpace(match[2]),
				Snippet: strings.TrimSpace(match[3]),
			})
			continue
		}
		// MCP 搜索工具经常直接返回 markdown 链接，不套 ZCode 头部契约。
		if match := webSearchInlineLinkPattern.FindStringSubmatch(line); match != nil {
			parsed.Candidates = append(parsed.Candidates, webSearchCandidate{
				Title:   strings.TrimSpace(match[1]),
				URL:     strings.TrimSpace(match[2]),
				Snippet: strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(match[3]), "-")),
			})
		}
	}
	return parsed
}

// webSearchInlineLinkPattern 匹配列表行里的 markdown 链接，允许标题本身带方括号嵌套。
var webSearchInlineLinkPattern = regexp.MustCompile(`\[([^\]]+)\]\((https?://[^\s)]+)\)\s*(?:[-–—]\s*)?(.*)`)

// renderWebSearchResultsCard 渲染搜索摘要 + 候选卡片。
// 摘要行只表达「查询/来源/数量/状态」，候选列表才是用户真正会点开的内容。
func (app *ChatApp) renderWebSearchResultsCard(c *ui.Context, tk *theme.Tokens, tool *ToolDisplayItem) {
	query := strings.TrimSpace(parseSearchQuery("websearch", tool.Input))
	parsed := parseWebSearchOutput(query, tool.Output)
	if parsed.Query == "" {
		parsed.Query = query
	}
	if parsed.Query == "" {
		parsed.Query = "联网搜索"
	}
	// 硬失败（参数错误、工具异常）没有 Notice 行；摘要至少给出首行原因，
	// 避免卡片只剩一个「失败」标签却看不到发生了什么。
	if parsed.Notice == "" && tool.State == types.ToolStateError {
		parsed.Notice = firstNonEmptyLine(tool.Output)
	}

	statusLabel, statusColor := "完成", display.TagSuccess
	switch tool.State {
	case types.ToolStateRunning:
		statusLabel, statusColor = "搜索中", display.TagProcessing
	case types.ToolStateError:
		statusLabel, statusColor = "失败", display.TagError
	case types.ToolStatePending:
		statusLabel, statusColor = "等待中", display.TagGray
	}
	if parsed.Notice != "" && tool.State != types.ToolStateError {
		statusLabel, statusColor = "未返回结果", display.TagGray
	}

	ui.Column(c).FillWidth().AlignItems(ui.Start).Gap(4).Padding(2, 0).Children(func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Padding(4, 6).Children(func() {
			display.Icon(c, lucide.Search(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.TextTertiary)
			display.Text(c, "联网搜索", display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
			ui.Row(c).Grow(1).MinWidth(0).Clip().Children(func() {
				display.Text(c, parsed.Query, display.TextProps{
					Type: display.TextSecondary, FontSize: FontBody, Rows: 1, Code: true,
				})
			})
			if parsed.Source != "" {
				display.Tag(c, parsed.Source, display.TagProps{Size: theme.Small, Color: display.TagBlue}).Shrink(0)
			}
			if len(parsed.Candidates) > 0 {
				display.Text(c, fmt.Sprintf("%d 条", len(parsed.Candidates)), display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
				}).Shrink(0)
			}
			display.Tag(c, statusLabel, display.TagProps{Size: theme.Small, Color: statusColor}).Shrink(0)
		})

		if parsed.Notice != "" && len(parsed.Candidates) == 0 {
			ui.Row(c).FillWidth().Padding(0, 8).Children(func() {
				display.Text(c, parsed.Notice, display.TextProps{
					FontSize: FontCaption, Type: display.TextSecondary, Rows: 3,
				})
			})
		}

		if len(parsed.Candidates) > 0 {
			ui.Column(c).FillWidth().AlignItems(ui.Stretch).Padding(0, 6, 4, 6).Gap(2).Children(func() {
				for index, candidate := range parsed.Candidates {
					app.renderWebSearchCandidate(c, tk, index+1, candidate)
				}
			})
		}
	})
}

// firstNonEmptyLine 返回文本的第一条非空行，并限制长度，供错误摘要使用。
func firstNonEmptyLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			runes := []rune(trimmed)
			if len(runes) > 180 {
				return string(runes[:180]) + "…"
			}
			return trimmed
		}
	}
	return ""
}

// renderWebSearchCandidate 渲染单个候选：
// 整行是按钮（mygo 的 Children 挂在按钮上），点击交给宿主 OpenURL 打开系统浏览器。
func (app *ChatApp) renderWebSearchCandidate(c *ui.Context, tk *theme.Tokens, index int, candidate webSearchCandidate) {
	host := candidate.URL
	if parsed, err := url.Parse(candidate.URL); err == nil && parsed.Hostname() != "" {
		host = parsed.Hostname()
	}
	title := candidate.Title
	if title == "" {
		title = candidate.URL
	}

	// ButtonBase 自带 Row().Center()，会把摘要拉到内容盒中线；候选行改用普通 Column，
	// 左对齐标题/摘要，点击交给最外层同一行的 Row 处理。
	row := ui.Column(c).FillWidth().AlignItems(ui.Stretch).Gap(2).Padding(6, 8).
		Cursor(ui.CursorPointer)
	row.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			display.Text(c, fmt.Sprintf("%d", index), display.TextProps{
				FontSize: FontCaption, Strong: true,
			}).TextColor(tk.TextTertiary).Shrink(0)
			ui.Row(c).Grow(1).MinWidth(0).Clip().Children(func() {
				display.Text(c, title, display.TextProps{FontSize: FontSmall, Strong: true, Rows: 1})
			})
			display.Text(c, host, display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
			}).TextColor(tk.TextQuaternary).Shrink(0)
			display.Icon(c, lucide.ExternalLink(), display.IconProps{Size: 11}).
				TextColor(tk.TextQuaternary).Shrink(0)
		})
		if candidate.Snippet != "" {
			ui.Row(c).FillWidth().AlignItems(ui.Start).Justify(ui.Start).Padding(0, 0, 0, 16).Children(func() {
				display.Text(c, candidate.Snippet, display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption, Rows: 2,
				}).Grow(1).TextAlign(ui.Start)
			})
		}
	})
	if row.Clicked() {
		c.OpenURL(candidate.URL)
	}
}

// ==========================================
// 3.3 网页抓取卡 (Web Fetch Card)
// ==========================================
func (app *ChatApp) renderWebFetchCard(c *ui.Context, tk *theme.Tokens, tool *ToolDisplayItem) {
	targetURL := strings.TrimSpace(parseURLFromToolInput(tool.Input))
	displayHost := targetURL
	if parsed, err := url.Parse(targetURL); err == nil && parsed.Hostname() != "" {
		displayHost = parsed.Hostname()
		if parsed.RequestURI() != "" && parsed.RequestURI() != "/" {
			displayHost += parsed.RequestURI()
		}
	}
	if displayHost == "" {
		displayHost = "网页内容"
	}

	statusLabel, statusColor := "已读取", display.TagSuccess
	switch {
	case tool.State == types.ToolStateRunning:
		statusLabel, statusColor = "读取中", display.TagProcessing
	case tool.State == types.ToolStateError:
		statusLabel, statusColor = "失败", display.TagError
	case strings.Contains(tool.Output, "[Cache Hit"):
		statusLabel, statusColor = "缓存命中", display.TagBlue
	case strings.Contains(tool.Output, "Tavily Extract fallback"):
		statusLabel, statusColor = "Tavily 兜底", display.TagBlue
	}

	bodyText := webFetchBody(tool.Output)
	toggleLabel := "展开网页正文"
	if tool.Expanded {
		toggleLabel = "收起网页正文"
	}

	ui.Column(c).FillWidth().AlignItems(ui.Stretch).Gap(2).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			summary := ui.ButtonBase(c).Row().Grow(1).MinWidth(0).Gap(8).AlignItems(ui.Center).
				Padding(4, 6).Cursor(ui.CursorPointer).Label(toggleLabel)
			summary.Children(func() {
				display.Icon(c, lucide.Globe(), display.IconProps{Size: display.IconSmall}).
					TextColor(tk.TextTertiary)
				display.Text(c, "读取网页", display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
				ui.Row(c).Grow(1).MinWidth(0).Clip().Children(func() {
					display.Text(c, displayHost, display.TextProps{
						Type: display.TextSecondary, FontSize: FontSmall, Rows: 1, Code: true,
					})
				})
				display.Tag(c, statusLabel, display.TagProps{Size: theme.Small, Color: statusColor}).Shrink(0)
				chevron := display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: 12}).Shrink(0)
				if tool.Expanded {
					chevron.Rotate(90)
				}
			})
			if summary.Clicked() {
				tool.Expanded = !tool.Expanded
			}
			if bodyText != "" && tool.State != types.ToolStateError {
				openBtn := ui.ButtonBase(c).Height(24).PaddingX(6).Radius(tk.BorderRadiusSM).
					Background(tk.FillQuaternary).Cursor(ui.CursorPointer).Label("在侧栏查看网页全文")
				openBtn.Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
						display.Icon(c, lucide.PanelRightOpen(), display.IconProps{Size: 12}).
							TextColor(tk.TextSecondary)
						display.Text(c, "在侧栏查看", display.TextProps{
							Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
						})
					})
				})
				if openBtn.Clicked() {
					app.OpenFileTab(displayHost+".md", bodyText)
				}
			}
		})

		if tool.Expanded && strings.TrimSpace(tool.Output) != "" {
			ui.Column(c).FillWidth().AlignItems(ui.Stretch).Padding(2, 10, 6, 10).Gap(4).Children(func() {
				ui.Scroll(c).Vertical().MaxHeight(320).FillWidth().Radius(8).
					Background(tk.FillQuaternary).Border(1, tk.BorderSecondary).Padding(8, 10).Children(func() {
					content := tool.Output
					if tool.State == types.ToolStateError {
						content = fmt.Sprintf("[WebFetch] %s\n\nURL: %s", strings.TrimSpace(tool.Output), targetURL)
					}
					display.Text(c, content, display.TextProps{
						Type: display.TextSecondary, FontSize: FontSmall,
					}).Selectable()
				})
			})
		}
	})
}

// parseURLFromToolInput 从工具入参 JSON 中取 url 字段。
func parseURLFromToolInput(raw string) string {
	var obj map[string]any
	if json.Unmarshal([]byte(raw), &obj) != nil {
		return ""
	}
	value, _ := obj["url"].(string)
	return value
}

// webFetchBody 去掉 WebFetch 的元信息头（URL/Status/Content-Type/Prompt），
// 让「侧栏全文」与展开正文只包含页面内容。
func webFetchBody(output string) string {
	lines := strings.Split(output, "\n")
	for i, line := range lines {
		if strings.TrimSpace(line) == "" {
			return strings.TrimSpace(strings.Join(lines[i+1:], "\n"))
		}
	}
	return strings.TrimSpace(output)
}

// ==========================================
// 4. 终端执行卡片 (Terminal/Bash Card)
// ==========================================
func (app *ChatApp) renderTerminalCard(c *ui.Context, tk *theme.Tokens, tool *ToolDisplayItem) {
	cmd := parseBashCommand(tool.Input)
	if cmd == "" {
		cmd = "bash"
	}

	toggleLabel := "Expand"
	if tool.Expanded {
		toggleLabel = "Collapse"
	}

	summary := ui.ButtonBase(c).Row().FillWidth().Gap(8).AlignItems(ui.Center).Padding(4, 6).
		Cursor(ui.CursorPointer).Label(toggleLabel)

	summary.Children(func() {
		// 左侧固定徽标：图标 + 标题，保持 Shrink(0)，绝不折行竖排
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(6).Children(func() {
			display.Icon(c, lucide.Terminal(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.TextTertiary)
			display.Text(c, "终端", display.TextProps{FontSize: FontBody, Strong: true, Rows: 1})
		})

		// 中间动态命令行：Grow(1).MinWidth(0).Clip()，自适应剩余宽度并单行截断
		ui.Row(c).Grow(1).MinWidth(0).Clip().Children(func() {
			display.Text(c, "$ "+cmd, display.TextProps{
				Type:     display.TextSecondary,
				FontSize: FontSmall,
				Rows:     1,
				Code:     true,
			})
		})

		chevron := display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: 12}).Shrink(0)
		if tool.Expanded {
			chevron.Rotate(90)
		}
	})

	if summary.Clicked() {
		tool.Expanded = !tool.Expanded
	}

	// 现代精致终端卡片 (深邃炭黑、macOS 窗标顶栏、一键复制、等宽字体与状态高亮)
	if tool.Expanded && strings.TrimSpace(tool.Output) != "" {
		ui.Column(c).Padding(2, 4, 6, 4).Children(func() {
			card := ui.Column(c).Clip().Radius(8).
				Background(ui.RGB(18, 20, 24)).Border(1, ui.RGB(40, 44, 52))

			card.Children(func() {
				// 终端窗口顶栏：macOS 三色圆点 + 复制操作
				ui.Row(c).Height(26).FillWidth().Padding(0, 10).AlignItems(ui.Center).
					Background(ui.RGB(25, 27, 32)).BorderWidth(0, 0, 1, 0).BorderColor(ui.RGB(38, 41, 48)).Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Box(c).Size(7, 7).Radius(4).Background(ui.RGB(239, 68, 68))
						ui.Box(c).Size(7, 7).Radius(4).Background(ui.RGB(234, 179, 8))
						ui.Box(c).Size(7, 7).Radius(4).Background(ui.RGB(34, 197, 94))
					})

					ui.Spacer(c)

					copyBtn := ui.ButtonBase(c).Row().Gap(4).Padding(2, 6).Radius(4).
						AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("复制终端输出")
					if copyBtn.Hovered() {
						copyBtn.Background(ui.RGB(45, 48, 56))
					}
					copyBtn.Children(func() {
						display.Icon(c, lucide.Copy(), display.IconProps{Size: 11}).TextColor(ui.RGB(148, 163, 184))
						ui.Text(c, "复制").FontSize(FontCaption).TextColor(ui.RGB(148, 163, 184))
					})
					if copyBtn.Clicked() {
						c.WriteClipboard(cmd + "\n" + tool.Output)
						app.StatusMessage = "已复制终端输出"
					}
				})

				// 终端内容区 (命令行与等宽输出)
				ui.Column(c).Padding(10, 12).Gap(6).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Text(c, "$").Font("monospace").FontSize(12).TextColor(ui.RGB(74, 222, 128)).Bold()
						ui.Text(c, cmd).Font("monospace").FontSize(12).TextColor(ui.RGB(240, 246, 252)).Selectable()
					})

					ui.ScrollBoth(c).MaxHeight(320).FillWidth().Children(func() {
						lines := strings.Split(tool.Output, "\n")
						for _, l := range lines {
							lineText := l
							lineColor := ui.RGB(201, 209, 217)
							switch {
							case strings.HasPrefix(lineText, "Exit code") || strings.Contains(lineText, "error") || strings.Contains(lineText, "FAIL") || strings.Contains(lineText, "fatal:"):
								lineColor = ui.RGB(248, 113, 113)
							case strings.HasPrefix(lineText, "=== RUN") || strings.Contains(lineText, "warn"):
								lineColor = ui.RGB(250, 204, 21)
							case strings.HasPrefix(lineText, "--- PASS") || strings.HasPrefix(lineText, "ok  \t") || strings.Contains(lineText, "Success"):
								lineColor = ui.RGB(74, 222, 128)
							case strings.HasPrefix(strings.TrimSpace(lineText), "#") || strings.HasPrefix(strings.TrimSpace(lineText), "//"):
								lineColor = ui.RGB(139, 148, 158)
							}
							ui.Text(c, lineText).Font("monospace").FontSize(12).LineHeight(1.45).TextColor(lineColor).Selectable()
						}
					})
				})
			})
		})
	}
}
