package ui

import (
	"os"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
)

// SidePaneTabKind 右侧面板 Tab 类型枚举（参考 docs/ui-reference/05-side-pane.md §6）
type SidePaneTabKind string

const (
	SidePaneTabChanges  SidePaneTabKind = "changes"  // 全局变更审查与 Git diff 列表 (Review)
	SidePaneTabDiff     SidePaneTabKind = "diff"     // 单文件 Myers Diff 详细对比
	SidePaneTabFile     SidePaneTabKind = "file"     // 代码/文件查看器 (Code/File Viewer)
	SidePaneTabTerminal SidePaneTabKind = "terminal" // 终端命令执行与任务输出 (Terminal/Bash)
	SidePaneTabPlan     SidePaneTabKind = "plan"     // 计划模式步骤与详情 (Plan Detail)
	// SidePaneTabSubagent 子智能体详情（parity spec §10.4）。
	// 不复用 Terminal Tab：终端卡渲染器按 `$` 前缀给行文本着色，
	// 子代理报告会被误判成命令。
	SidePaneTabSubagent SidePaneTabKind = "subagent"
)

// ChangesTabData 审查变更标签页的数据载荷（记录各文件折叠展开态）
type ChangesTabData struct {
	ExpandedFiles map[string]bool
}

// DiffTabData Diff 标签页的数据载荷
type DiffTabData struct {
	Path     string
	DiffText string
	AddCount int
	DelCount int
}

// FileTabData 文件/代码预览标签页的数据载荷
type FileTabData struct {
	Path      string
	Content   string
	LineCount int
}

// TerminalTabData 终端/命令输出标签页的数据载荷
type TerminalTabData struct {
	Command  string
	Output   string
	ExitCode int
	Status   string // "Running", "Success", "Failed"
}

// PlanTabData 计划模式标签页的数据载荷
type PlanTabData struct {
	Plan           string
	AllowedPrompts []string
	Status         string
}

// SubagentTabData 子智能体标签页的数据载荷。
// 保存渲染所需的全部事实（类型/描述/状态/步数/最近活动/报告），
// 不持有 Runtime 的实例指针——侧栏与实例生命周期解耦，关闭标签页不取消子代理。
type SubagentTabData struct {
	AgentID      string
	SubagentType string
	Description  string
	Status       string
	Steps        int
	Prompt       string
	RecentTools  []string
	RecentText   string
	Report       string
	Error        string
}

// SidePaneTab 右侧面板的单个标签页定义
type SidePaneTab struct {
	ID       string          // 唯一标识符，相同资源复用已有 tab
	Kind     SidePaneTabKind // 标签页类型
	Title    string          // 标签标题（如文件名、终端命令等）
	Subtitle string          // 次级路径或描述
	Closable bool            // 是否可关闭（默认为 true）
	Data     any             // 具体载荷数据
}

// TabIcon 获取该类型对应的 Lucide 图标
func (t *SidePaneTab) TabIcon() *ui.SVG {
	switch t.Kind {
	case SidePaneTabChanges:
		return lucide.GitCompare()
	case SidePaneTabDiff:
		return lucide.GitCommit()
	case SidePaneTabFile:
		return lucide.FileCode()
	case SidePaneTabTerminal:
		return lucide.Terminal()
	case SidePaneTabPlan:
		return lucide.ListTodo()
	case SidePaneTabSubagent:
		return lucide.Bot()
	default:
		return lucide.FileText()
	}
}

// ToggleSidePane 切换右侧面板展开/收起
func (app *ChatApp) ToggleSidePane() {
	app.mu.Lock()
	defer app.mu.Unlock()
	app.SidePaneOpen = !app.SidePaneOpen
	if app.SidePaneOpen {
		app.restoreSidePaneWidthLocked()
	}
}

// OpenSidePane 显式展开右侧面板
func (app *ChatApp) OpenSidePane() {
	app.mu.Lock()
	defer app.mu.Unlock()
	app.SidePaneOpen = true
	app.restoreSidePaneWidthLocked()
}

// restoreSidePaneWidthLocked 在展开面板时补回默认宽度偏好。
// 这里只处理「偏好值为空/过小」这一种情况；窗口上限由渲染期的
// sidePaneWidth(c) 收敛，因此不需要（也不应该）在这里拿窗口宽度改写偏好。
func (app *ChatApp) restoreSidePaneWidthLocked() {
	if app.SidePaneWidth < SidePaneMinWidth {
		app.SidePaneWidth = SidePaneDefaultWidth
	}
}

// CloseSidePane 显式收起右侧面板
func (app *ChatApp) CloseSidePane() {
	app.mu.Lock()
	defer app.mu.Unlock()
	app.SidePaneOpen = false
}

// OpenSidePaneTab 打开或聚焦指定的标签页。
// 若已存在相同 ID 的 Tab，则激活该 Tab 并更新其数据；否则在末尾新建并激活。
// 同时会自动确保 SidePaneOpen 为 true。
func (app *ChatApp) OpenSidePaneTab(tab *SidePaneTab) {
	app.mu.Lock()
	defer app.mu.Unlock()

	app.SidePaneOpen = true
	app.restoreSidePaneWidthLocked()

	// 查找是否已存在相同 ID 的 Tab
	for _, existing := range app.SidePaneTabs {
		if existing.ID == tab.ID {
			if tab.Data != nil {
				existing.Data = tab.Data
			}
			if tab.Title != "" {
				existing.Title = tab.Title
			}
			if tab.Subtitle != "" {
				existing.Subtitle = tab.Subtitle
			}
			app.ActiveSidePaneTabID = tab.ID
			return
		}
	}

	// 不存在则追加
	tab.Closable = true
	app.SidePaneTabs = append(app.SidePaneTabs, tab)
	app.ActiveSidePaneTabID = tab.ID
}

// ActivateSidePaneTab 激活指定 ID 的标签页
func (app *ChatApp) ActivateSidePaneTab(id string) {
	app.mu.Lock()
	defer app.mu.Unlock()
	app.ActiveSidePaneTabID = id
}

// CloseSidePaneTab 关闭指定 ID 的标签页。
// 若关闭的是当前激活的 Tab，则平滑激活最近的有效 Tab；若全部关闭，可选择保持空态或收起。
func (app *ChatApp) CloseSidePaneTab(id string) {
	app.mu.Lock()
	defer app.mu.Unlock()

	idx := -1
	for i, t := range app.SidePaneTabs {
		if t.ID == id {
			idx = i
			break
		}
	}
	if idx == -1 {
		return
	}

	app.SidePaneTabs = append(app.SidePaneTabs[:idx], app.SidePaneTabs[idx+1:]...)

	// 如果关闭的是当前选中的 Tab，重新选定相邻 Tab
	if app.ActiveSidePaneTabID == id {
		if len(app.SidePaneTabs) > 0 {
			newIdx := idx
			if newIdx >= len(app.SidePaneTabs) {
				newIdx = len(app.SidePaneTabs) - 1
			}
			app.ActiveSidePaneTabID = app.SidePaneTabs[newIdx].ID
		} else {
			app.ActiveSidePaneTabID = ""
		}
	}
}

// OpenChangesTab 打开或聚焦会话全量代码变更视图 (Review)
func (app *ChatApp) OpenChangesTab() {
	app.OpenSidePaneTab(&SidePaneTab{
		ID:       "sidepane:changes",
		Kind:     SidePaneTabChanges,
		Title:    "审查变更",
		Subtitle: "本会话修改的文件",
		Closable: true,
	})
}

// OpenDiffTab 打开或聚焦单文件 Myers Diff 详情
func (app *ChatApp) OpenDiffTab(path, diffText string) {
	add, del := calcDiffStats(diffText)
	title := path
	if idx := strings.LastIndex(path, "/"); idx >= 0 && idx < len(path)-1 {
		title = path[idx+1:]
	}
	app.OpenSidePaneTab(&SidePaneTab{
		ID:       "diff:" + path,
		Kind:     SidePaneTabDiff,
		Title:    title,
		Subtitle: path,
		Closable: true,
		Data: &DiffTabData{
			Path:     path,
			DiffText: diffText,
			AddCount: add,
			DelCount: del,
		},
	})
}

// OpenFileTab 打开或聚焦代码文件只读预览
func (app *ChatApp) OpenFileTab(path, content string) {
	title := path
	if idx := strings.LastIndex(path, "/"); idx >= 0 && idx < len(path)-1 {
		title = path[idx+1:]
	}
	if content == "" && path != "" {
		if data, err := os.ReadFile(path); err == nil {
			content = string(data)
		}
	}
	if content == "" {
		content = "// 文件内容为空"
	}
	lines := len(strings.Split(content, "\n"))
	app.OpenSidePaneTab(&SidePaneTab{
		ID:       "file:" + path,
		Kind:     SidePaneTabFile,
		Title:    title,
		Subtitle: path,
		Closable: true,
		Data: &FileTabData{
			Path:      path,
			Content:   content,
			LineCount: lines,
		},
	})
}

// OpenTerminalTab 打开或聚焦终端执行输出
func (app *ChatApp) OpenTerminalTab(id, cmd, output, status string, exitCode int) {
	title := cmd
	if len(title) > 20 {
		title = title[:18] + "..."
	}
	if title == "" {
		title = "终端"
	}
	app.OpenSidePaneTab(&SidePaneTab{
		ID:       "terminal:" + id,
		Kind:     SidePaneTabTerminal,
		Title:    title,
		Subtitle: cmd,
		Closable: true,
		Data: &TerminalTabData{
			Command:  cmd,
			Output:   output,
			ExitCode: exitCode,
			Status:   status,
		},
	})
}

// OpenPlanTab 打开或聚焦当前计划模式详情
func (app *ChatApp) OpenPlanTab(planText, status string) {
	app.OpenSidePaneTab(&SidePaneTab{
		ID:       "sidepane:plan",
		Kind:     SidePaneTabPlan,
		Title:    "计划详情",
		Subtitle: "结构化任务步骤",
		Closable: true,
		Data: &PlanTabData{
			Plan:   planText,
			Status: status,
		},
	})
}

// GetChangesCount 统计本会话产生的代码变更文件数
func (app *ChatApp) GetChangesCount() int {
	app.mu.Lock()
	defer app.mu.Unlock()
	count := 0
	for _, a := range app.Artifacts {
		if a.Type == "diff" || a.Type == "file" || a.Type == "markdown" {
			count++
		}
	}
	return count
}

// calcDiffStats 统计统一 diff 文本的新增与删除行数
func calcDiffStats(diffText string) (add, del int) {
	lines := strings.Split(diffText, "\n")
	for _, l := range lines {
		if strings.HasPrefix(l, "+") && !strings.HasPrefix(l, "+++") {
			add++
		} else if strings.HasPrefix(l, "-") && !strings.HasPrefix(l, "---") {
			del++
		}
	}
	return
}
