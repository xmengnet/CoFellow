package components

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// BadgeVariant 徽章变体
type BadgeVariant int

const (
	BadgeSuccess BadgeVariant = iota
	BadgeWarning
	BadgeDanger
	BadgeInfo
	BadgeMuted
	BadgeNeutral = BadgeMuted
	BadgePrimary
)

// Badge 状态徽章：统一走 Lobe Tag。
// 这里原先用一套自写的 GitHub 深色常量（半透明固定底 + 固定前景），浅色主题下
// 会变成深色孤岛；改用 Tag 后底色与前景都来自当前主题令牌，深浅主题一致。
func Badge(c *ui.Context, text string, variant BadgeVariant) {
	var color display.TagColor
	switch variant {
	case BadgeSuccess:
		color = display.TagSuccess
	case BadgeWarning:
		color = display.TagWarning
	case BadgeDanger:
		color = display.TagError
	case BadgeInfo:
		color = display.TagInfo
	case BadgePrimary:
		color = display.TagBlue
	default: // BadgeMuted
		color = display.TagGray
	}
	display.Tag(c, text, display.TagProps{Size: theme.Small, Color: color})
}
