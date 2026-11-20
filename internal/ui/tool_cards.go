package ui

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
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

	case name == "edit" || name == "write" || isDiffOutput(tool.Output, tool.ToolName):
		app.renderEditDiffCard(c, tk, tool)
		return true

	case name == "read" || name == "webfetch" || name == "readsessioncontext":
		app.renderReadCard(c, tk, tool)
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
	summary := ui.ButtonBase(c).Row().Gap(8).AlignItems(ui.Center).Padding(4, 6).
		Cursor(ui.CursorPointer).Label(toggleLabel)

	summary.Children(func() {
		display.Icon(c, lucide.ListTodo(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextTertiary)
		display.Text(c, "待办", display.TextProps{FontSize: FontBody, Strong: true})
		display.Text(c, inProgressItem, display.TextProps{Type: display.TextSecondary, FontSize: FontBody, Rows: 1})
		display.Text(c, fmt.Sprintf("%d/%d", completedCount, len(todos)), display.TextProps{
			Type:     display.TextSecondary,
			FontSize: FontSmall,
		}).TextColor(tk.TextTertiary)
		ui.Spacer(c)
		chevron := display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: 12})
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

	toggleLabel := "Expand"
	if tool.Expanded {
		toggleLabel = "Collapse"
	}

	// 摘要行：✎ 编辑 -GO chat.go apps/zcode-go/internal/ui/ +3 -3 ⌵
	summary := ui.ButtonBase(c).Row().Gap(8).AlignItems(ui.Center).Padding(4, 6).
		Cursor(ui.CursorPointer).Label(toggleLabel)

	summary.Children(func() {
		display.Icon(c, lucide.Pencil(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextTertiary)
		display.Text(c, "编辑", display.TextProps{FontSize: FontBody, Strong: true})

		// 语言小药丸
		display.Tag(c, extBadge, display.TagProps{Size: theme.Small, Color: display.TagProcessing})

		// 文件名与路径
		display.Text(c, fileName, display.TextProps{FontSize: FontBody, Strong: true})
		if dirPath != "" {
			display.Text(c, dirPath, display.TextProps{Type: display.TextSecondary, FontSize: FontSmall, Rows: 1}).
				TextColor(tk.TextTertiary)
		}

		// +N -M 统计徽标
		if add > 0 || del > 0 {
			ui.Row(c).Gap(4).Children(func() {
				if add > 0 {
					display.Text(c, fmt.Sprintf("+%d", add), display.TextProps{FontSize: FontSmall, Strong: true}).
						TextColor(tk.Success)
				}
				if del > 0 {
					display.Text(c, fmt.Sprintf("-%d", del), display.TextProps{FontSize: FontSmall, Strong: true}).
						TextColor(tk.Error)
				}
			})
		}

		ui.Spacer(c)
		chevron := display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: 12})
		if tool.Expanded {
			chevron.Rotate(90)
		}
	})

	if summary.Clicked() {
		tool.Expanded = !tool.Expanded
	}

	// 展开 Diff 视图体
	if tool.Expanded && strings.TrimSpace(tool.Output) != "" {
		ui.Column(c).Padding(2, 4, 6, 4).Children(func() {
			ui.Scroll(c).Vertical().MaxHeight(360).Radius(10).
				Background(tk.FillQuaternary).Border(1, tk.BorderSecondary).Children(func() {
				components.DiffView(c, tool.Output)
			})
		})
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
		display.Icon(c, lucide.FileText(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextTertiary)
		display.Text(c, "查阅", display.TextProps{FontSize: FontBody, Strong: true})
		if extBadge != "" {
			display.Tag(c, extBadge, display.TagProps{Size: theme.Small, Color: display.TagGray})
		}
		display.Text(c, fileName, display.TextProps{FontSize: FontBody, Strong: true})
		if dirPath != "" {
			display.Text(c, dirPath, display.TextProps{Type: display.TextSecondary, FontSize: FontSmall, Rows: 1}).
				TextColor(tk.TextTertiary)
		}

		ui.Spacer(c)
		display.Text(c, "在侧栏预览", display.TextProps{Type: display.TextSecondary, FontSize: FontCaption}).
			TextColor(tk.TextQuaternary)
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
		display.Icon(c, lucide.Search(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextTertiary)
		display.Text(c, title, display.TextProps{FontSize: FontBody, Strong: true})
		display.Text(c, query, display.TextProps{Type: display.TextSecondary, FontSize: FontBody, Rows: 1, Code: true})
		ui.Spacer(c)
		display.Tag(c, "完成", display.TagProps{Size: theme.Small, Color: display.TagSuccess})
	})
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

	summary := ui.ButtonBase(c).Row().Gap(8).AlignItems(ui.Center).Padding(4, 6).
		Cursor(ui.CursorPointer).Label(toggleLabel)

	summary.Children(func() {
		display.Icon(c, lucide.Terminal(), display.IconProps{Size: display.IconSmall}).
			TextColor(tk.TextTertiary)
		display.Text(c, "终端", display.TextProps{FontSize: FontBody, Strong: true})
		display.Text(c, "$ "+cmd, display.TextProps{Type: display.TextSecondary, FontSize: FontSmall, Rows: 1, Code: true})

		ui.Spacer(c)
		chevron := display.Icon(c, lucide.ChevronRight(), display.IconProps{Size: 12})
		if tool.Expanded {
			chevron.Rotate(90)
		}
	})

	if summary.Clicked() {
		tool.Expanded = !tool.Expanded
	}

	// 拟真终端纯黑背景输出体 (RGB 15, 17, 23)
	if tool.Expanded && strings.TrimSpace(tool.Output) != "" {
		ui.Column(c).Padding(2, 4, 6, 4).Children(func() {
			ui.Column(c).MaxHeight(320).Radius(10).
				Background(ui.RGB(15, 17, 23)).Border(1, tk.BorderSecondary).Padding(12, 14).Children(func() {
				// 终端第一行显示命令行
				ui.Row(c).AlignItems(ui.Center).Gap(6).Padding(0, 0, 8, 0).Children(func() {
					ui.Text(c, "$").FontSize(FontSmall).TextColor(tk.Primary).FontWeight(700)
					ui.Text(c, cmd).FontSize(FontSmall).TextColor(ui.RGB(220, 230, 245)).Selectable()
				})

				// 终端输出正文
				ui.ScrollBoth(c).Fill().Children(func() {
					lines := strings.Split(tool.Output, "\n")
					for _, l := range lines {
						lineText := l
						lineColor := ui.RGB(190, 200, 215)
						if strings.HasPrefix(lineText, "Exit code") || strings.Contains(lineText, "error") || strings.Contains(lineText, "FAIL") {
							lineColor = ui.RGB(245, 100, 100)
						} else if strings.HasPrefix(lineText, "=== RUN") || strings.HasPrefix(lineText, "--- PASS") {
							lineColor = ui.RGB(100, 210, 140)
						}
						ui.Text(c, lineText).FontSize(FontSmall).TextColor(lineColor).Selectable()
					}
				})
			})
		})
	}
}
