package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
	"liyp.cc/cofellow/internal/project"
	"liyp.cc/cofellow/internal/ui/themeutil"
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
	return themeutil.Of(c)
}

// ProjectItem 与 ProjectExecution 直接类型别名引用内核 internal/project。
type ProjectItem = project.ProjectItem
type ProjectExecution = project.ProjectExecution

// 项目清单没有出厂种子：首次启动项目区为空，由用户新建或导入产生。
// 早期版本在此硬编码了开发者本机的 9 个绝对路径，删掉 ~/.cofellow 后会被重新播种，
// 用户也永远无法把项目清空（空清单会被当成「未初始化」再次回填）。
