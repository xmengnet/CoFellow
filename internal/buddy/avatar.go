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
	// DefaultAvatar 是默认伙伴头像：CoFellow 官方吉祥物，珊瑚配色。
	//
	// 换成 mascot 后，新建伙伴开箱即是产品自己的形象；老数据里的
	// agent:* 仍然原样解析（见 ParseAgentAvatar），不会迁移也不会丢。
	DefaultAvatar = "mascot:1"
)

// AvatarPreset 是一个可点的预设头像。
//
// 带 JSON tag 是因为它经 GET /api/buddies/avatar-presets 直接下发：
// 手机端不复制这份 shape×color 循环（复制一份就必然与桌面漂移），
// 只按 token 让 BuddyAvatar 解析后再画。
//
// Kind 区分两套互不相干的预设：
//   - "mascot"：官方吉祥物，用 Palette（1..5）+ State 描述；
//   - "agent"：LobeHub 程序化头像，用 Shape（1..12）+ Color（1..7）描述。
//
// 客户端应当以 Token 为准（它是两端唯一真源），Kind/Shape/Color/Palette/State
// 只是把它拆开方便调用方按需取用。
type AvatarPreset struct {
	Token string `json:"token"`
	Kind  string `json:"kind"`
	// agent 专用。
	Shape int `json:"shape,omitempty"`
	Color int `json:"color,omitempty"`
	// mascot 专用。
	Palette int    `json:"palette,omitempty"`
	State   string `json:"state,omitempty"`
}

// AvatarPresetKindMascot / AvatarPresetKindAgent 是 AvatarPreset.Kind 的取值。
const (
	AvatarPresetKindMascot = "mascot"
	AvatarPresetKindAgent  = "agent"
)

// AvatarPresets 返回创建弹窗里的预设头像列表。
//
// 默认头像永远是第一项，保证创建弹窗打开时能看到选中态。之后：
//  1. 5 个 mascot 配色（官方形象，每个配色一种状态，让素材的 6 个表情
//     都能被看见——只放 idle 的话前几格几乎一样，用户会以为「都是同一个」）；
//  2. 11 个 AgentAvatar 造型，颜色循环铺开。
func AvatarPresets() []AvatarPreset {
	out := make([]AvatarPreset, 0, len(MascotPalettes)+AgentAvatarShapeMax-AgentAvatarShapeMin+1)
	// 配色 × 表情配对：5 个配色正好配 5 个不同表情，一格一个表情，
	// 用户可以直观看到 mascot 支持哪些造型。
	mascotPairs := []struct {
		palette MascotPalette
		state   MascotState
	}{
		{MascotPaletteCoral, MascotIdle},
		{MascotPaletteForest, MascotHappy},
		{MascotPaletteSky, MascotThink},
		{MascotPaletteLilac, MascotWow},
		{MascotPaletteButter, MascotSleep},
	}
	for _, pair := range mascotPairs {
		out = append(out, AvatarPreset{
			Token:   MascotToken(pair.palette, pair.state),
			Kind:    AvatarPresetKindMascot,
			Palette: int(pair.palette),
			State:   string(pair.state),
		})
	}
	for shape := AgentAvatarShapeMin; shape < AgentAvatarShapeMax; shape++ {
		color := (shape-1)%AgentAvatarColorMax + AgentAvatarColorMin
		out = append(out, AvatarPreset{
			Token: AgentAvatarToken(shape, color),
			Kind:  AvatarPresetKindAgent,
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
