package buddy

// avatar.go：伙伴头像的预设与解析。
//
// 对齐 Cindy：头像不是远程 URL，而是「预设标识」或一个字符（emoji）。
// 预设标识复用 LobeHub 的程序化 AgentAvatar（lobe-mygo display.AgentAvatar）：
// 12 种造型 × 7 种颜色，桌面端按 token 直接画，移动端回落到机器人表情。
//
// token 形如 "agent:<shape>:<color>"：
//   - shape: 1..12（display.AgentFace..AgentCat）
//   - color: 1..7（display.AgentPurple..AgentGray）
//
// 空串或其它值（emoji、旧数据）保持原样，由渲染层按字符处理。

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	// AgentAvatarShapeMin/Max 对应 display.AgentShape 的预设范围（0 是 seeded，不作为预设）。
	AgentAvatarShapeMin = 1
	AgentAvatarShapeMax = 12
	// AgentAvatarColorMin/Max 对应 display.AgentColor 的预设范围（0 是 seeded）。
	AgentAvatarColorMin = 1
	AgentAvatarColorMax = 7
	// DefaultAvatar 是默认伙伴的预设头像：AgentCat + AgentPurple。
	DefaultAvatar = "agent:12:1"
)

// AvatarPreset 是一个可点的预设头像。
//
// 带 JSON tag 是因为它经 GET /api/buddies/avatar-presets 直接下发：
// 手机端不复制这份 shape×color 循环（复制一份就必然与桌面漂移），
// 只按 token 让 BuddyAvatar 解析后再画。
type AvatarPreset struct {
	Token string `json:"token"`
	Shape int    `json:"shape"`
	Color int    `json:"color"`
}

// AvatarPresets 返回创建弹窗里的预设头像列表。
//
// 默认头像永远是第一项，保证创建弹窗打开时能看到选中态；其余 11 个造型
// 各一个，颜色循环铺开，相邻两格能看出区别。
func AvatarPresets() []AvatarPreset {
	out := make([]AvatarPreset, 0, AgentAvatarShapeMax-AgentAvatarShapeMin+1)
	out = append(out, AvatarPreset{Token: DefaultAvatar, Shape: AgentAvatarShapeMax, Color: 1})
	for shape := AgentAvatarShapeMin; shape < AgentAvatarShapeMax; shape++ {
		color := (shape-1)%AgentAvatarColorMax + AgentAvatarColorMin
		out = append(out, AvatarPreset{
			Token: AgentAvatarToken(shape, color),
			Shape: shape,
			Color: color,
		})
	}
	return out
}

// AgentAvatarToken 拼出预设头像 token。
func AgentAvatarToken(shape, color int) string {
	return fmt.Sprintf("agent:%d:%d", shape, color)
}

// ParseAgentAvatar 解析预设头像 token；不是该格式或越界时 ok=false。
func ParseAgentAvatar(token string) (shape, color int, ok bool) {
	s := strings.TrimSpace(token)
	if !strings.HasPrefix(s, "agent:") {
		return 0, 0, false
	}
	parts := strings.Split(strings.TrimPrefix(s, "agent:"), ":")
	if len(parts) != 2 {
		return 0, 0, false
	}
	shape, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, 0, false
	}
	color, err = strconv.Atoi(parts[1])
	if err != nil {
		return 0, 0, false
	}
	if shape < AgentAvatarShapeMin || shape > AgentAvatarShapeMax {
		return 0, 0, false
	}
	if color < AgentAvatarColorMin || color > AgentAvatarColorMax {
		return 0, 0, false
	}
	return shape, color, true
}

// NormalizeAvatar 把空头像落成默认预设；其它值原样保留。
func NormalizeAvatar(avatar string) string {
	if strings.TrimSpace(avatar) == "" {
		return DefaultAvatar
	}
	return strings.TrimSpace(avatar)
}
