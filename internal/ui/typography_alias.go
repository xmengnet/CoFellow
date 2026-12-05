package ui

import "liyp.cc/cofellow/internal/ui/typography"

// 字号阶梯的包内别名。规范见 internal/ui/typography。
// 这样页面文件直接写 FontBody / FontTitle，既不用逐个文件导入，也只有一个事实来源。
const (
	FontCaption = typography.Caption
	FontSmall   = typography.Small
	FontBody    = typography.Body
	FontInput   = typography.Input
	FontTitle   = typography.Title
	FontPage    = typography.Page
	FontHero    = typography.Hero
)
