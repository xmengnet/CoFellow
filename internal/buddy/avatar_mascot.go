package buddy

// avatar_mascot.go：CoFellow 官方吉祥物头像（mascot）的预设与解析。
//
// 与 agent:<shape>:<color> 那套「单色剪影 + 引擎画眼睛」不同，mascot 是
// 多色分层插画（底板 / 身体 / 腮红 / 眼睛），每个状态一张 SVG，由各端按
// 尺寸缩放后直接渲染。因此 mascot 单独占一个 token 前缀，互不干扰：
//
//	mascot:<palette>          静态默认状态（idle）
//	mascot:<palette>:<state>  指定状态
//
//   - palette: 1..5（Coral/Forest/Sky/Lilac/Butter，对应素材 colors/）
//   - state:   idle/work/think/wow/happy/sleep，省略即 idle
//
// 老数据（agent:* / emoji / data URL）一律不受影响。

import (
	"strconv"
	"strings"
)

// MascotPalette 是 mascot 的配色序号（1..5）。
type MascotPalette int

const (
	// MascotPaletteCoral 珊瑚（官方主色）。
	MascotPaletteCoral MascotPalette = 1
	// MascotPaletteForest 森林绿。
	MascotPaletteForest MascotPalette = 2
	// MascotPaletteSky 天空蓝。
	MascotPaletteSky MascotPalette = 3
	// MascotPaletteLilac 丁香紫。
	MascotPaletteLilac MascotPalette = 4
	// MascotPaletteButter 奶油黄（墨色身体 + 黄色眼睛的反色版）。
	MascotPaletteButter MascotPalette = 5

	MascotPaletteMin = MascotPaletteCoral
	MascotPaletteMax = MascotPaletteButter
)

// MascotState 是 mascot 的表情/姿态。
type MascotState string

const (
	// MascotIdle 默认：竖直眼睛，平静。
	MascotIdle MascotState = "idle"
	// MascotWork 专注：眼睛压扁、位置下移，像在盯屏幕。
	MascotWork MascotState = "work"
	// MascotThink 思考：眼睛上移变细，右上角三颗气泡。
	MascotThink MascotState = "think"
	// MascotWow 惊讶：眼睛拉长，嘴巴张成小圈。
	MascotWow MascotState = "wow"
	// MascotHappy 开心：弯月眼（^ ^）。
	MascotHappy MascotState = "happy"
	// MascotSleep 睡着：眯成横线，右上角 Z。
	MascotSleep MascotState = "sleep"
)

// MascotStates 是全部可用状态，按「从静到动」排列（预设列表用）。
var MascotStates = []MascotState{
	MascotIdle, MascotWork, MascotThink, MascotWow, MascotHappy, MascotSleep,
}

// MascotPalettes 是全部配色，按色相环顺序排列。
var MascotPalettes = []MascotPalette{
	MascotPaletteCoral, MascotPaletteForest, MascotPaletteSky,
	MascotPaletteLilac, MascotPaletteButter,
}

// IsMascotState 报告 state 是否是合法状态；空串按 idle 处理并返回 false。
func IsMascotState(state string) bool {
	s := strings.TrimSpace(state)
	if s == "" {
		return false
	}
	for _, v := range MascotStates {
		if string(v) == s {
			return true
		}
	}
	return false
}

// MascotToken 拼出 mascot 头像 token；state 为空或 idle 时省略状态段。
func MascotToken(p MascotPalette, state MascotState) string {
	if state == "" || state == MascotIdle {
		return "mascot:" + strconv.Itoa(int(p))
	}
	return "mascot:" + strconv.Itoa(int(p)) + ":" + string(state)
}

// ParseMascot 解析 mascot token，返回配色与状态（省略时为 idle）。
// 不是 mascot 前缀、配色越界或状态未知时 ok=false。
func ParseMascot(token string) (p MascotPalette, state MascotState, ok bool) {
	s := strings.TrimSpace(token)
	if !strings.HasPrefix(s, "mascot:") {
		return 0, "", false
	}
	parts := strings.Split(strings.TrimPrefix(s, "mascot:"), ":")
	if len(parts) < 1 || len(parts) > 2 {
		return 0, "", false
	}
	n, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, "", false
	}
	if n < int(MascotPaletteMin) || n > int(MascotPaletteMax) {
		return 0, "", false
	}
	p = MascotPalette(n)
	if len(parts) == 1 || strings.TrimSpace(parts[1]) == "" {
		return p, MascotIdle, true
	}
	st := MascotState(strings.TrimSpace(parts[1]))
	if !IsMascotState(string(st)) {
		return 0, "", false
	}
	return p, st, true
}

// IsMascotAvatar 报告头像字段是否是 mascot 预设。
func IsMascotAvatar(avatar string) bool {
	_, _, ok := ParseMascot(avatar)
	return ok
}
