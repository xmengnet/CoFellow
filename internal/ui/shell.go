package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// 原版 ZCode（packages/ui）的工作区几何：侧栏默认=最小 264px，可拖到容器 50%；
// 顶部 Header 48px；会话列最小 360px。这些尺寸不随 Lobe token 缩放，单独成常量，
// 避免布局值散落在各个 view 函数里（参照 docs/ui-reference/01-app-shell.md §3）。
const (
	// SidebarDefaultWidth 侧栏默认宽度，同时也是最小值（原版 WORKSPACE_SIDEBAR_DEFAULT_WIDTH_PX）。
	SidebarDefaultWidth float32 = 264
	// SidebarMaxWidth 侧栏最大宽度，原版为容器宽 50%，这里取固定上限以免窗口极宽时吞掉会话区。
	SidebarMaxWidth float32 = 480
	// SidebarCollapsedWidth 侧栏收起后的占位宽度：原版完全隐藏，这里保留 0。
	SidebarCollapsedWidth float32 = 0
	// HeaderHeight 会话区顶部 Header 高度（原版 WorkspaceHeader h-12）。
	HeaderHeight float32 = 48
	// ConversationMinWidth 会话列最小宽度（原版 conversation-column min 360px）。
	ConversationMinWidth float32 = 360

	// 无边框一体化之后，系统标题栏已去掉：原 38px TitleBar 与 48px Header
	// 合并成一条 48px 通栏顶栏（topBar），因此不再保留 TitleBarHeight 常量。

	// SidePaneMinWidth 右侧面板最小拖拽宽度（原版 docs/ui-reference/05-side-pane.md §1.2 minSize 240px）。
	SidePaneMinWidth float32 = 240
	// SidePaneDefaultWidth 右侧面板默认展开宽度（按标准 1180px 窗口下约占 40%~45%）。
	SidePaneDefaultWidth float32 = 420
	// SidePaneTabHeight 右侧面板顶部 Tab 条高度（原版 TabsList h-12 = 48px，与 HeaderHeight 等高）。
	SidePaneTabHeight float32 = 48
	// ConversationAutoCollapseThreshold 会话列触发自动收起右侧面板的宽度阈值（原版 480px）。
	ConversationAutoCollapseThreshold float32 = 480
)

// ApplyTheme 在每帧 view 顶部调用，让整棵组件树使用 Lobe UI 的明暗 token。
// 采用 Lobe 默认视觉是 2026-11-17 的决策（docs/ui-reference/11-ui-library.md §0），
// 原版 Zai 色板只作为布局与状态色参考，不再逐项映射。
func ApplyTheme(c *ui.Context) {
	theme.Apply(c)
}

// Tokens 返回当前帧的 Lobe 设计令牌，供自绘组件取色/圆角/字号。
func Tokens(c *ui.Context) *theme.Tokens {
	return theme.TokensOf(c)
}

// ProjectItem 描述一个项目实体（具有明确绑定的物理工作区根目录）
type ProjectItem struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Path   string `json:"path"` // 项目创建时选定的物理工作区绝对路径
	Pinned bool   `json:"pinned,omitempty"`
	// Execution 是该项目的执行偏好快照（模型与档位）。在同一项目下新建任务时
	// 继承这里的值；为空表示从没在该项目里聊过，回落到全局配置。
	Execution *ProjectExecution `json:"execution,omitempty"`
}

// ProjectExecution 项目级执行偏好：用户在这个项目里最后一次选定的
// 模型与执行档位。存在的理由是「同一个项目往往用同一套模型/档位」，
// 每次新建任务都要重新选一遍是多余操作。
//
// 归属约定：
//   - 这是项目实体上的偏好，不是会话事实，也不是全局配置；
//   - 会话本身不保存档位，切会话不会改动它（见 plan_mode.go 的档位规则）；
//   - 未归类任务（不属于任何项目）沿用全局 config.selection / permission.mode。
type ProjectExecution struct {
	ProviderID     string `json:"providerId,omitempty"`
	ModelID        string `json:"modelId,omitempty"`
	ReasoningLevel string `json:"reasoningLevel,omitempty"`
	PermissionMode string `json:"permissionMode,omitempty"`
	// PlanEnabled 与 PermissionMode 是两个独立事实，分别记录。
	// 指针用于区分「项目从未配置过计划开关」与「显式关闭」。
	PlanEnabled *bool `json:"planEnabled,omitempty"`
}

// 项目清单没有出厂种子：首次启动项目区为空，由用户新建或导入产生。
// 早期版本在此硬编码了开发者本机的 9 个绝对路径，删掉 ~/.cofellow 后会被重新播种，
// 用户也永远无法把项目清空（空清单会被当成「未初始化」再次回填）。
