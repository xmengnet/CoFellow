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
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools/bash"
	"liyp.cc/cofellow/internal/ui/components"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// TodoItemParsed 待办任务解析项
type TodoItemParsed struct {
	Content  string `json:"content"`
	Status   string `json:"status"` // "pending", "in_progress", "completed"
	Priority string `json:"priority"`
}

// isTodoToolName 判断工具名是否属于待办工具（内置 TodoWrite/TodoRead 或带
// MCP 前缀的变体）。大小写不敏感，与历史实现保持同一判定口径。
func isTodoToolName(name string) bool {
	return strings.Contains(strings.ToLower(name), "todo")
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

// terminalActionLabel 是 Bash 卡片摘要行左侧的动作词：
// 用「已执行 / 执行中 / 执行失败」替代固定的「终端」，让 description 成为主语。
func terminalActionLabel(state types.ToolState) string {
	switch state {
	case types.ToolStatePending, types.ToolStateRunning:
		return locales.ToolCardRunning()
	case types.ToolStateError:
		return locales.ToolCardFailed()
	default:
		return locales.ToolCardDone()
	}
}

// parseBashDescription 从 Bash 工具输入中提取面向用户的动作描述。
// 原版 ZCode 新版本给 Bash 输入加了 description；旧会话/旧模型没有该字段时返回空。
func parseBashDescription(rawInput string) string {
	var obj map[string]any
	if err := json.Unmarshal([]byte(rawInput), &obj); err == nil {
		if desc, ok := obj["description"].(string); ok {
			return strings.TrimSpace(desc)
		}
	}
	return ""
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

// renderCustomToolCard 针对待办、代码编辑、文件查阅、终端执行等核心工具的高保真渲染
func (app *ChatApp) renderCustomToolCard(c *ui.Context, tool *ToolDisplayItem) bool {
	tk := themeutil.Of(c)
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

	case isKBSearchTool(name):
		if app.renderKBCitationCard(c, tk, tool) {
			return true
		}
		return false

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
		inProgressItem = locales.ToolCardTodoUpdate()
	}

	toggleLabel := "Expand"
	if tool.Expanded {
		toggleLabel = "Collapse"
	}

	// 摘要行：📋 待办 <进行中内容> 0/4 ⌵
	summary := workRow(c, tk, toggleLabel, false, func() {
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(6).Children(func() {
			display.Icon(c, lucide.ListTodo(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.TextTertiary)
			app.workActionText(c, tk, locales.ToolCardTodo(), toolRunning(tool))
		})
		ui.Row(c).Grow(1).MinWidth(0).Clip().Children(func() {
			app.workRowTitle(c, tk, inProgressItem, false)
		})
		workTrailing(c, func() {
			display.Text(c, fmt.Sprintf("%d/%d", completedCount, len(todos)), display.TextProps{
				FontSize: app.workMetaFontSize(),
				Rows:     1,
			}).TextColor(tk.TextTertiary)
			workChevron(c, tk, tool.Expanded)
		})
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
			display.Text(c, item.Content, display.TextProps{FontSize: app.workFontSize(), Strong: true})
		case "completed":
			// 已完成：对勾 + 淡色
			display.Icon(c, lucide.Check(), display.IconProps{Size: 12}).TextColor(tk.Success)
			display.Text(c, item.Content, display.TextProps{Type: display.TextSecondary, FontSize: app.workFontSize()})
		default:
			// 未开始待办：圆圈 + 常规
			display.Icon(c, lucide.Circle(), display.IconProps{Size: 10}).TextColor(tk.TextTertiary)
			display.Text(c, item.Content, display.TextProps{Type: display.TextSecondary, FontSize: app.workFontSize()})
		}
	})
}

// ==========================================
// 2. 编辑文件 Diff 卡片 (Edit Diff Card)
// ==========================================
func (app *ChatApp) renderEditDiffCard(c *ui.Context, tk *theme.Tokens, tool *ToolDisplayItem) {
	fullPath := parseFilePath(tool.ToolName, tool.Input, tool.Output)
	fileName := filepath.Base(fullPath)
	dirPath := compactDirPath(filepath.Dir(fullPath))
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

	// 摘要行：✎ 编辑/新建 <类型图标> chat.go apps/zcode-go/internal/ui/ +3 -3 ⌵  [在侧栏预览]
	ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
		summary := ui.ButtonBase(c).Row().Grow(1).MinWidth(0).MinHeight(workRowHeight).
			Gap(8).AlignItems(ui.Center).PaddingX(6).Radius(tk.BorderRadiusSM).
			Cursor(ui.CursorPointer).Label(toggleLabel)
		if summary.Hovered() {
			summary.Background(tk.FillTertiary)
		}

		summary.Children(func() {
			ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(6).Children(func() {
				// 原色的文件类型图标（Material Icon Theme），对齐原版工具卡的 16px。
				renderFileTypeIcon(c, fullPath, fileIconSizeCard)
				badgeText := locales.ToolCardEdit()
				if isWrite {
					badgeText = locales.ToolCardCreate()
				}
				app.workActionText(c, tk, badgeText, toolRunning(tool))
			})

			ui.Row(c).Grow(1).MinWidth(0).Clip().AlignItems(ui.Center).Gap(6).Children(func() {
				display.Text(c, fileName, display.TextProps{FontSize: app.workFontSize(), Strong: true, Rows: 1}).
					TextColor(tk.Text)
				if dirPath != "" {
					display.Text(c, dirPath, display.TextProps{Type: display.TextSecondary, FontSize: app.workMetaFontSize(), Rows: 1}).
						TextColor(tk.TextTertiary)
				}
			})

			// +N -M 统计徽标
			if add > 0 || del > 0 {
				ui.Row(c).Shrink(0).Gap(4).Children(func() {
					if add > 0 {
						display.Text(c, fmt.Sprintf("+%d", add), display.TextProps{FontSize: app.workMetaFontSize(), Strong: true, Rows: 1}).
							TextColor(tk.Success)
					}
					if del > 0 {
						display.Text(c, fmt.Sprintf("-%d", del), display.TextProps{FontSize: app.workMetaFontSize(), Strong: true, Rows: 1}).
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
			Background(tk.FillTertiary).Cursor(ui.CursorPointer).Label(locales.ToolCardOpenInSidePane(fileName))
		sideBtn.Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
				display.Icon(c, lucide.PanelRightOpen(), display.IconProps{Size: 12}).TextColor(tk.TextTertiary)
				display.Text(c, locales.ToolCardPreviewInSidePane(), display.TextProps{FontSize: app.workMetaFontSize(), Rows: 1}).TextColor(tk.TextTertiary)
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
		workBody(c, tk, func() {
			ui.Scroll(c).Vertical().MaxHeight(360).FillWidth().Children(func() {
				// 摘要行已经写明文件名，卡内再画 `--- a/x.go` / `+++ b/x.go`
				// 只是两行噪声；侧栏的全文差异视图仍保留文件头。
				components.DiffViewWith(c, diffBody, components.DiffViewOptions{HideFileHeaders: true})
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
	dirPath := compactDirPath(filepath.Dir(fullPath))
	// 对齐原版：只读文件不展开海量代码，保持单行紧凑。
	// 点击整行可在右侧 Side Pane 优雅打开文件只读预览。
	row := workRow(c, tk, locales.ToolCardOpenInSidePane(fileName), false, func() {
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(6).Children(func() {
			// 原色类型图标：截图/脚本/源码一眼可分。
			renderFileTypeIcon(c, fullPath, fileIconSizeCard)
			app.workActionText(c, tk, locales.ToolCardView(), toolRunning(tool))
		})

		ui.Row(c).Grow(1).MinWidth(0).Clip().AlignItems(ui.Center).Gap(6).Children(func() {
			// 文件名先占位、不参与压缩；目录是次要信息，超宽时由它截断。
			display.Text(c, fileName, display.TextProps{FontSize: app.workFontSize(), Strong: true, Rows: 1}).
				TextColor(tk.Text).Shrink(0)
			if dirPath != "" {
				display.Text(c, dirPath, display.TextProps{Type: display.TextSecondary, FontSize: app.workMetaFontSize(), Rows: 1}).
					TextColor(tk.TextTertiary).Grow(1).Basis(0).MinWidth(0)
			}
		})

		// 「在侧栏预览」原来是一行 11px 的 TextQuaternary 文字，深色下对比度
		// 只有约 3.7:1；改成 12px 的侧栏图标，含义更直接，也不再和标题抢宽度。
		workTrailing(c, func() {
			display.Icon(c, lucide.PanelRight(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.TextTertiary)
		})
	})

	if row.Clicked() {
		content := tool.Output
		if content == "" {
			content = locales.ToolCardEmptyFile()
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
		query = locales.ToolCardSearchQuery()
	}

	title := locales.ToolCardSearch()
	switch name {
	case "glob":
		title = locales.ToolCardFileMatches()
	case "grep":
		title = locales.ToolCardRegexSearch()
	case "list_files", "listfiles":
		title = locales.ToolCardListDirectory()
	}

	ui.Row(c).FillWidth().MinHeight(workRowHeight).Gap(8).PaddingX(6).Radius(tk.BorderRadiusSM).
		AlignItems(ui.Center).Children(func() {
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(6).Children(func() {
			display.Icon(c, lucide.Search(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.TextTertiary)
			app.workActionText(c, tk, title, toolRunning(tool))
		})

		ui.Row(c).Grow(1).MinWidth(0).Clip().Children(func() {
			display.Text(c, query, display.TextProps{Type: display.TextSecondary, FontSize: app.workFontSize(), Rows: 1, Code: true})
		})

		// 状态收进固定右槽：完成是弱色对勾，运行中是旋转 loader，
		// 不再每行挂一个绿色「完成」Tag。
		workTrailing(c, func() {
			workStateIcon(c, tk, tool.State)
		})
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
//
// 候选列表默认收起：一次搜索动辄 5–10 条，全部铺开会把聊天流挤满，
// 而用户多数时候只想看查询和结果数。摘要行整行可点，点击展开/收起；
// 零结果或失败时的 Notice 不参与折叠——那是「为什么没有结果」的唯一说明。
func (app *ChatApp) renderWebSearchResultsCard(c *ui.Context, tk *theme.Tokens, tool *ToolDisplayItem) {
	query := strings.TrimSpace(parseSearchQuery("websearch", tool.Input))
	parsed := parseWebSearchOutput(query, tool.Output)
	if parsed.Query == "" {
		parsed.Query = query
	}
	if parsed.Query == "" {
		parsed.Query = locales.ToolCardWebSearch()
	}
	// 硬失败（参数错误、工具异常）没有 Notice 行；摘要至少给出首行原因，
	// 避免卡片只剩一个「失败」标签却看不到发生了什么。
	if parsed.Notice == "" && tool.State == types.ToolStateError {
		parsed.Notice = firstNonEmptyLine(tool.Output)
	}

	statusLabel, statusColor := locales.ToolCardComplete(), display.TagSuccess
	switch tool.State {
	case types.ToolStateRunning:
		statusLabel, statusColor = locales.ToolCardSearching(), display.TagProcessing
	case types.ToolStateError:
		statusLabel, statusColor = locales.ToolCardFailedShort(), display.TagError
	case types.ToolStatePending:
		statusLabel, statusColor = locales.ToolCardWaiting(), display.TagGray
	}
	if parsed.Notice != "" && tool.State != types.ToolStateError {
		statusLabel, statusColor = locales.ToolCardNoResults(), display.TagGray
	}

	toggleLabel := locales.ToolCardExpandSearchResults()
	if tool.Expanded {
		toggleLabel = locales.ToolCardCollapseSearchResults()
	}

	ui.Column(c).FillWidth().AlignItems(ui.Start).Gap(4).Padding(2, 0).Children(func() {
		summary := ui.ButtonBase(c).Row().FillWidth().Gap(8).AlignItems(ui.Center).
			Padding(4, 6).Cursor(ui.CursorPointer).Label(toggleLabel)
		summary.Children(func() {
			display.Icon(c, lucide.Search(), display.IconProps{Size: display.IconSmall}).
				TextColor(tk.TextTertiary)
			display.Text(c, locales.ToolCardWebSearch(), display.TextProps{FontSize: app.workFontSize(), Strong: true, Rows: 1})
			ui.Row(c).Grow(1).MinWidth(0).Clip().Children(func() {
				display.Text(c, parsed.Query, display.TextProps{
					Type: display.TextSecondary, FontSize: app.workFontSize(), Rows: 1, Code: true,
				})
			})
			if parsed.Source != "" {
				display.Tag(c, parsed.Source, display.TagProps{Size: theme.Small, Color: display.TagBlue}).Shrink(0)
			}
			if len(parsed.Candidates) > 0 {
				display.Text(c, locales.ToolCardResultCount(len(parsed.Candidates)), display.TextProps{
					Type: display.TextSecondary, FontSize: app.workMetaFontSize(), Rows: 1,
				}).Shrink(0)
			}
			display.Tag(c, statusLabel, display.TagProps{Size: theme.Small, Color: statusColor}).Shrink(0)
			chevron := display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: 12}).Shrink(0)
			if tool.Expanded {
				chevron.Rotate(90)
			}
		})
		if summary.Clicked() {
			tool.Expanded = !tool.Expanded
		}

		if parsed.Notice != "" && len(parsed.Candidates) == 0 {
			ui.Row(c).FillWidth().Padding(0, 8).Children(func() {
				display.Text(c, parsed.Notice, display.TextProps{
					FontSize: app.workMetaFontSize(), Type: display.TextSecondary, Rows: 3,
				})
			})
		}

		if tool.Expanded && len(parsed.Candidates) > 0 {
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
				FontSize: app.workMetaFontSize(), Strong: true,
			}).TextColor(tk.TextTertiary).Shrink(0)
			ui.Row(c).Grow(1).MinWidth(0).Clip().Children(func() {
				display.Text(c, title, display.TextProps{FontSize: app.workFontSize(), Strong: true, Rows: 1})
			})
			display.Text(c, host, display.TextProps{
				Type: display.TextSecondary, FontSize: app.workMetaFontSize(), Rows: 1,
			}).TextColor(tk.TextQuaternary).Shrink(0)
			display.Icon(c, lucide.ExternalLink(), display.IconProps{Size: 11}).
				TextColor(tk.TextQuaternary).Shrink(0)
		})
		if candidate.Snippet != "" {
			ui.Row(c).FillWidth().AlignItems(ui.Start).Justify(ui.Start).Padding(0, 0, 0, 16).Children(func() {
				display.Text(c, candidate.Snippet, display.TextProps{
					Type: display.TextSecondary, FontSize: app.workMetaFontSize(), Rows: 2,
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
		displayHost = locales.ToolCardWebContent()
	}

	statusLabel, statusColor := locales.ToolCardRead(), display.TagSuccess
	switch {
	case tool.State == types.ToolStateRunning:
		statusLabel, statusColor = locales.ToolCardReading(), display.TagProcessing
	case tool.State == types.ToolStateError:
		statusLabel, statusColor = locales.ToolCardFailedShort(), display.TagError
	case strings.Contains(tool.Output, "[Cache Hit"):
		statusLabel, statusColor = locales.ToolCardCacheHit(), display.TagBlue
	case strings.Contains(tool.Output, "DeepSeek Fetch fallback"):
		statusLabel, statusColor = locales.ToolCardDeepSeekFallback(), display.TagBlue
	case strings.Contains(tool.Output, "Tavily Extract fallback"):
		statusLabel, statusColor = locales.ToolCardTavilyFallback(), display.TagBlue
	}

	bodyText := webFetchBody(tool.Output)
	toggleLabel := locales.ToolCardExpandWebContent()
	if tool.Expanded {
		toggleLabel = locales.ToolCardCollapseWebContent()
	}

	ui.Column(c).FillWidth().AlignItems(ui.Stretch).Gap(2).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			summary := ui.ButtonBase(c).Row().Grow(1).MinWidth(0).Gap(8).AlignItems(ui.Center).
				Padding(4, 6).Cursor(ui.CursorPointer).Label(toggleLabel)
			summary.Children(func() {
				display.Icon(c, lucide.Globe(), display.IconProps{Size: display.IconSmall}).
					TextColor(tk.TextTertiary)
				display.Text(c, locales.ToolCardReadWebPage(), display.TextProps{FontSize: app.workFontSize(), Strong: true, Rows: 1})
				ui.Row(c).Grow(1).MinWidth(0).Clip().Children(func() {
					display.Text(c, displayHost, display.TextProps{
						Type: display.TextSecondary, FontSize: app.workFontSize(), Rows: 1, Code: true,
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
					Background(tk.FillQuaternary).Cursor(ui.CursorPointer).Label(locales.ToolCardViewFetchedContent())
				openBtn.Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
						display.Icon(c, lucide.PanelRightOpen(), display.IconProps{Size: 12}).
							TextColor(tk.TextSecondary)
						display.Text(c, locales.ToolCardViewContent(), display.TextProps{
							Type: display.TextSecondary, FontSize: app.workMetaFontSize(), Rows: 1,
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
						Type: display.TextSecondary, FontSize: app.workFontSize(),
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
	desc := parseBashDescription(tool.Input)
	running := tool.State == types.ToolStateRunning || tool.State == types.ToolStatePending
	// 运行中按工具调用 ID 读输出文件尾部：命令把 stdout 直写文件，
	// 不必等工具结束。折叠态不渲染正文（只看摘要与状态），展开态显示
	// 最近至多 100 行；终态由工具结果接管，预览随之消失。
	livePreview := bash.ForegroundPreview{}
	liveView := false
	if tool.Expanded && tool.State == types.ToolStateRunning && strings.EqualFold(tool.ToolName, "bash") {
		livePreview, liveView = bash.RunningOutputPreview(tool.ToolCallID)
	}
	output := tool.Output
	if liveView {
		output = livePreview.Text
	}

	toggleLabel := "Expand"
	if tool.Expanded {
		toggleLabel = "Collapse"
	}

	summary := workRow(c, tk, toggleLabel, false, func() {
		// 说明字段存在时用「已执行 + 一句话说明」做主摘要（对齐原版 ZCode）；
		// 旧调用没有 description，保留原来的「终端 + $ 命令」回退。
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(6).Children(func() {
			// 运行中用旋转图标：除了表达「执行中」，Spin 的 Loop 动画也让
			// 立即模式界面持续出帧，展开的实时输出无需额外定时器即可刷新。
			icon := lucide.Terminal()
			if running {
				icon = lucide.LoaderCircle()
			}
			display.Icon(c, icon, display.IconProps{Size: display.IconSmall, Spin: running}).
				TextColor(tk.TextTertiary)
			if desc != "" {
				display.Text(c, terminalActionLabel(tool.State), display.TextProps{
					FontSize: app.workFontSize(), Rows: 1, Shiny: running,
				}).TextColor(tk.TextTertiary)
			} else {
				app.workActionText(c, tk, locales.ToolCardTerminal(), running)
			}
		})

		if desc != "" {
			ui.Row(c).Grow(1).MinWidth(0).Clip().Children(func() {
				app.workRowTitle(c, tk, desc, false)
			})
		} else {
			// 中间动态命令行：Grow(1).MinWidth(0).Clip()，自适应剩余宽度并单行截断
			ui.Row(c).Grow(1).MinWidth(0).Clip().Children(func() {
				display.Text(c, "$ "+cmd, display.TextProps{
					Type:     display.TextSecondary,
					FontSize: app.workFontSize(),
					Rows:     1,
					Code:     true,
				})
			})
		}

		workTrailing(c, func() {
			workChevron(c, tk, tool.Expanded)
		})
	})

	if summary.Clicked() {
		tool.Expanded = !tool.Expanded
	}

	// 终端输出沿用会话代码块的 Lobe 卡片：同一圆角、浅填充与等宽排版，
	// 去掉以前那套写死的 macOS 窗标 + 深色终端皮，深浅主题下都能融进对话。
	outputLabel := locales.ToolCardTerminalOutput()
	if liveView {
		outputLabel = locales.ToolCardLiveOutput()
	}
	if tool.Expanded && strings.TrimSpace(output) != "" {
		workBody(c, tk, func() {
			app.renderTerminalBody(c, tk, tool, cmd, output, outputLabel)
		})
	}
}

// terminalCommandCollapsedLines / terminalCommandExpandedLines 是终端卡片
// 命令回显区的行数上限，对应原版 ZCode ExecuteCommand 的 max-h-[3lh] /
// max-h-[10lh]。
//
// 为什么按视觉行数而不是按字符截断：命令里换行位置本身有语义（heredoc
// 的 <<'EOF' 边界、&& 串联的步骤），只截字符数会在中途断开半个 token；
// 而限高+滚动保留全文，只是先露出前几行。
const (
	terminalCommandCollapsedLines = 3
	terminalCommandExpandedLines  = 10
	// terminalCommandCollapseThreshold 是「多长才值得折叠」的阈值（视觉行）。
	// 与折叠行数相同：超过可见行数的命令都该给用户一个入口，
	// 否则限高会把内容静默截掉，用户以为命令就这么短。
	terminalCommandCollapseThreshold = terminalCommandCollapsedLines
)

// terminalCommandViewState 是命令回显区这一次渲染的布局决策。
type terminalCommandViewState struct {
	// maxLines > 0 时按该行数截断文本（折叠态）；0 表示渲染全文。
	maxLines int
	// scrollable 为真表示限高后由区内滚动承载剩余内容（展开态）。
	scrollable bool
	// maxHeight 是 scrollable 时的可视高度（像素）。
	maxHeight float32
	// overflowing 为真表示命令超出了可见行数，需要「展开命令 / 收起」入口。
	overflowing bool
	// toggleLabel 是折叠触发器的文案。
	toggleLabel string
	// promptInset 是触发器左缩进：与 `$ ` 提示符之后的正文对齐。
	promptInset float32
}

// terminalCommandView 计算命令回显区该折叠还是该滚动。
//
// 判定口径与用户气泡折叠一致：按视觉行数（estimateVisualLines）而不是
// 逻辑行数——一条命令里的超长路径换行后同样占多行版面。排版宽度取当前
// 会话列宽（窄窗口折行更多，更早触发折叠），再扣掉卡片自身的固定占位。
func (app *ChatApp) terminalCommandView(c *ui.Context, cmd string, open bool) terminalCommandViewState {
	width := max(app.conversationWidth(c)-terminalCommandChromeWidth, 120)
	lines := estimateVisualLines(cmd, width)
	state := terminalCommandViewState{
		overflowing: lines > terminalCommandCollapseThreshold,
		toggleLabel: locales.ToolCardExpandCommand(),
		promptInset: terminalCommandPromptWidth,
	}
	if open {
		state.toggleLabel = locales.ToolCardCollapse()
	}
	if !state.overflowing {
		// 短命令：既不截断也不滚动，保持改造前的单块回显。
		return state
	}
	if open {
		// 展开态：全文 + 限高滚动，命令再长也不会撑破卡片。
		state.maxLines = 0
		state.scrollable = true
		state.maxHeight = app.codeFontSize() * terminalCommandExpandedLines * terminalCommandLineHeight
		return state
	}
	// 折叠态：由 MaxLines 在完整行边界上截断并补省略号。
	state.maxLines = terminalCommandCollapsedLines
	return state
}

// terminalCommandText 渲染命令正文。
//
// maxLines > 0 时用 mygo 的 MaxLines 截断（自带省略号，且落在完整行上）；
// 0 表示全文。行高固定 1.6：与折叠行数的像素换算保持同一口径。
//
// PreserveSpaces 对应原版 pre 的 white-space: pre-wrap：heredoc 里
// 脚本的缩进（Go 代码的 tab）是命令的一部分，默认空白处理会把行首
// 缩进吃掉，命令读起来就变形了。
func (app *ChatApp) terminalCommandText(c *ui.Context, tk *theme.Tokens, cmd string, maxLines int) {
	text := display.Text(c, cmd, display.TextProps{FontSize: app.codeFontSize(), Code: true})
	text.TextColor(tk.Text).LineHeight(terminalCommandLineHeight).
		PreserveSpaces().Selectable()
	if maxLines > 0 {
		text.MaxLines(maxLines)
	}
}

// terminalCommandChromeWidth 是命令回显区两侧的全部固定占位：
// 卡片内边距 10+10、`$` 提示符与 gap、滚动条等保守余量。
// 估算折行时宁可窄一点（更早折行 → 更早折叠），也不能让长命令漏判。
const terminalCommandChromeWidth float32 = 72

// terminalCommandPromptWidth 是触发器左缩进：`$ ` 的宽度（12px 等宽字符约 14px）。
const terminalCommandPromptWidth float32 = 14

// terminalCommandLineHeight 是命令回显区的行高倍数。
const terminalCommandLineHeight float32 = 1.6

// terminalOutputColor 决定终端输出整块的颜色。
//
// 只看工具终态，绝不解读输出内容：改造前按 error/warn/FAIL 等关键词
// 逐行猜色，grep 到的源码行、日志里的路径只要含这些字样就被染红，
// 用户无法预判颜色的含义。现在颜色只有一种语义——这次执行是否失败。
func terminalOutputColor(tk *theme.Tokens, state types.ToolState) ui.Color {
	if state == types.ToolStateError {
		return tk.ErrorText
	}
	return tk.TextSecondary
}

// renderTerminalBody 渲染展开后的终端块：顶栏、命令回显、输出三个分区。
//
// 改造前命令与输出挤在同一个滚动区里，颜色还是按 error/warn/FAIL 关键词
// 猜出来的——grep 到的源码行只要含 error 就被染红，用户完全无法预判。
// 现在命令单色回显、输出单色（工具失败时整块用 ErrorText），颜色只表达
// 工具的最终状态，不再对输出内容做语义猜测；命令与输出用两档底色明确分块。
func (app *ChatApp) renderTerminalBody(c *ui.Context, tk *theme.Tokens, tool *ToolDisplayItem, cmd, output, label string) {
	card := ui.Column(c).Clip().Radius(tk.BorderRadiusSM).
		Background(tk.FillQuaternary).Role(ui.RoleGroup).Label(label)

	card.Children(func() {
		// 顶栏：终端标识 + 复制。分隔线用 FillSecondary：深色主题里
		// BorderSecondary 与卡片底色几乎同色，等于没画。
		ui.Row(c).Height(28).FillWidth().Padding(0, 10).AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(tk.FillSecondary).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				display.Icon(c, lucide.Terminal(), display.IconProps{Size: display.IconSmall}).
					TextColor(tk.TextTertiary)
				display.Text(c, label, display.TextProps{
					FontSize: app.workMetaFontSize(),
					Rows:     1,
				}).TextColor(tk.TextTertiary)
			})

			ui.Spacer(c)

			copyBtn := ui.ButtonBase(c).Row().Gap(4).Padding(2, 6).Radius(4).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(locales.ToolCardCopyTerminalOutput())
			if copyBtn.Hovered() {
				copyBtn.Background(tk.FillTertiary)
			}
			copyBtn.Children(func() {
				display.Icon(c, lucide.Copy(), display.IconProps{Size: 11}).TextColor(tk.TextSecondary)
				ui.Text(c, locales.ToolCardCopy()).FontSize(app.workMetaFontSize()).TextColor(tk.TextSecondary)
			})
			if copyBtn.Clicked() {
				c.WriteClipboard(cmd + "\n" + output)
				app.StatusMessage = locales.ToolCardTerminalOutputCopied()
			}
		})

		// 命令回显：独立一档底色，与输出明确分成两块。
		// 不再做 shell 语法高亮：`-A 30`、路径里的 `go`/`source` 会被词法器
		// 染成数字红、关键字蓝，看起来像报错，纯属误导。
		//
		// 长命令必须折叠：heredoc（cat > f <<'EOF' 加整段脚本）会让回显区
		// 无限长，一张卡片就吃掉整屏。对齐原版 ZCode ExecuteCommand：
		// 折叠 3 行、展开后 10 行封顶并在区内滚动，按钮只在真的超行时才出现。
		view := app.terminalCommandView(c, cmd, tool.CommandOpen)
		ui.Column(c).FillWidth().Background(tk.FillTertiary).Children(func() {
			ui.Row(c).FillWidth().Padding(8, 10).Gap(8).AlignItems(ui.Start).Children(func() {
				display.Text(c, "$", display.TextProps{FontSize: app.codeFontSize(), Code: true}).
					TextColor(tk.Success)
				if view.scrollable {
					// 展开态：限高 + 区内滚动，命令再长也不撑破卡片。
					ui.Scroll(c).Vertical().MaxHeight(view.maxHeight).Grow(1).MinWidth(0).Children(func() {
						app.terminalCommandText(c, tk, cmd, 0)
					})
					return
				}
				ui.Row(c).Grow(1).MinWidth(0).Children(func() {
					app.terminalCommandText(c, tk, cmd, view.maxLines)
				})
			})

			if view.overflowing {
				// 触发器与用户气泡的折叠入口同源（FontSmall + TextSecondary，
				// 图标用更弱的 TextTertiary，悬停整体提亮）。
				//
				// 不要退到 FontCaption + TextTertiary：12px 弱色压在
				// FillTertiary 上只有约 3.4:1，实机里几乎看不见——
				// 侧栏那句 11px 文字就因为同样的对比度问题被改过。
				ui.Row(c).Padding(0, 10, 6, 10).Children(func() {
					trigger := ui.ButtonBase(c).Row().Gap(4).Padding(0, 0, 2, view.promptInset).
						AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(view.toggleLabel)
					textColor := tk.TextSecondary
					iconColor := tk.TextTertiary
					if trigger.Hovered() {
						textColor = tk.Text
						iconColor = tk.Text
					}
					trigger.Children(func() {
						chevron := display.Icon(c, lucide.ChevronDown(), display.IconProps{Size: display.IconInherit}).
							FontSize(app.workMetaFontSize()).TextColor(iconColor)
						if tool.CommandOpen {
							chevron.Rotate(180)
						}
						display.Text(c, view.toggleLabel, display.TextProps{FontSize: app.workMetaFontSize()}).
							TextColor(textColor)
					})
					if trigger.Clicked() {
						tool.CommandOpen = !tool.CommandOpen
					}
				})
			}
		})

		// 输出：整块一个 Text，长行交给横向滚动，不再逐行判断关键词上色。
		outputColor := terminalOutputColor(tk, tool.State)
		ui.ScrollBoth(c).MaxHeight(320).FillWidth().Children(func() {
			ui.Column(c).Padding(8, 10).Children(func() {
				display.Text(c, strings.TrimRight(output, "\n"), display.TextProps{
					FontSize: app.codeFontSize(),
					Code:     true,
				}).TextColor(outputColor).LineHeight(1.7).NoWrap().Selectable()
			})
		})
	})
}
