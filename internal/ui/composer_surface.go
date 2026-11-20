package ui

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// composerSurface 定义输入区卡片的唯一外观。
// 底部 Composer 与用户消息的内联编辑共用它，避免两处圆角、底色、
// 边框、内距和阴影各自漂移。
func composerSurface(card ui.Element, tk *theme.Tokens) ui.Element {
	return card.Radius(composerRadius).Background(tk.BgElevated).
		Border(1, tk.BorderSecondary).Padding(12, 14, 8, 14).Gap(8).
		Shadow(0, 8, 24, 0, ui.RGBA(0, 0, 0, 0.12))
}
