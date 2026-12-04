package ui

// 知识库页面的度量常量。
//
// 之前这些数字散落在各处（Padding(8, 10)、Height(44)、Width(112)…），
// 调间距时只能靠眼睛对齐。集中成一组语义名后，改一处就能整页统一。
//
// 取值依据 lobe 的 4px 栅格：行高 44 与设置页表单行一致，
// 列宽按内容最长项估算，不追求自适应（表格在 1000px 内容列内足够）。
const (
	// knowledgePagePaddingX / Y 是内容列的内边距，与插件市场同轴。
	knowledgePagePaddingX float32 = 24
	knowledgePagePaddingY float32 = 24

	// knowledgeRowHeight 表格行高；与 form.Field 的 PaddingY(16) 视觉一致。
	knowledgeRowHeight float32 = 44

	// knowledgeRowPaddingX / Y 表格单元格内边距。
	knowledgeRowPaddingX float32 = 10
	knowledgeRowPaddingY float32 = 8

	// knowledgeColIcon 行首图标占位（勾选框未用时保留，保证列对齐）。
	knowledgeColIcon float32 = 36
	// knowledgeColKind 类型列、"文件/笔记/文本"最长三项。
	knowledgeColKind float32 = 64
	// knowledgeColStatus 状态列，容纳「嵌入中 100%」与状态徽标。
	knowledgeColStatus float32 = 112
	// knowledgeColTime 更新时间列，"01-02 15:04" 的最长宽度。
	knowledgeColTime float32 = 96
	// knowledgeColMenu 行尾「⋯」按钮占位。
	knowledgeColMenu float32 = 28

	// knowledgeChipHeight 输入框上方已启用知识库胶囊的高度。
	knowledgeChipHeight float32 = 24
	// knowledgeChipPaddingX 胶囊左右内边距。
	knowledgeChipPaddingX float32 = 8

	// knowledgeItemsPageSize 是资料表格每页行数。
	// 一页 20 行在 800px 高的窗口里正好一屏多一点，翻页成本低；
	// 同时把每帧构建的行节点数限制在 20 个以内。
	knowledgeItemsPageSize = 20
)
