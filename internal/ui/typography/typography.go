// Package typography 定义整个 GUI 共用的字号阶梯。
//
// 页面只允许使用这些语义角色，不再写裸数字。新增版式先在这里补角色，再到使用处引用；
// 会话正文（chatFontSize）与代码字号（codeFontSize）由外观设置单独控制，不在本表内。
package typography

const (
	// Caption 徽标、计数、极弱辅助说明。
	Caption float32 = 11
	// Small 次级正文、表格元数据、紧凑控件。
	Small float32 = 12
	// Body 默认正文、标签、按钮、列表项。
	Body float32 = 13
	// Input 输入区正文（与 Lobe 输入控件 14px 对齐）。
	Input float32 = 14
	// Title 区块标题、卡片标题、弹窗标题。
	Title float32 = 15
	// Page 独立页面的主标题；比区块标题高一级。
	Page float32 = 24
	// Hero 空态问候语等整页视觉焦点。
	Hero float32 = 26
)
