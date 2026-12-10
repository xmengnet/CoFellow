// Package themepalette 把「一小组具名色 + 语义角色」编译成 lobe-mygo 的
// theme.Tokens，是界面换肤的唯一实现点。
//
// # 为什么需要这一层
//
// lobe-mygo 的 Tokens 有 188 个颜色字段：13 个预设色族各带 4~8 个变体，
// 6 个语义色族（Primary/Success/Warning/Error/Info/Link）各带 18 个变体
// （Hover/Active/Text/Bg/Border/Fill…）。第三方调色板（Catppuccin 每个
// flavor 只有 26 色）不可能逐字段手写，所以主题文件只写三层：
//
//  1. palette —— 具名色，作者真正关心的十几个到二十几个值；
//  2. roles   —— 语义槽到 palette 的映射（bgLayout/text/primary/…）；
//  3. tokens  —— 任意 token 字段直给，留给精修与特殊场景。
//
// 编译是「Lobe 明/暗基底 → 角色 → 色族派生 → tokens 覆盖」四级流水线：
// 没写到的字段沿用基底，尺寸令牌（圆角/字号）永远沿用基底。
//
// # 主题文件
//
//	{
//	  "id": "catppuccin-mocha",
//	  "name": "Catppuccin Mocha",
//	  "appearance": "dark",
//	  "order": 1,
//	  "palette": { "base": "#1e1e2e", "text": "#cdd6f4", "mauve": "#cba6f7" },
//	  "roles":   { "bgLayout": "base", "text": "text", "primary": "mauve" },
//	  "tokens":  { "TextLightSolid": "#11111b" }
//	}
//
// 键与取值的约定：
//   - palette 的值是颜色字面量（#rgb/#rgba/#rrggbb/#rrggbbaa/rgb()/rgba()/transparent）；
//   - roles 的值是 palette 的键，或直接写颜色字面量；
//   - tokens 的键必须是 lobe-mygo Tokens 的字段名，值是颜色字面量。
//
// 未知字段、未知 role、未知 token 一律报错：主题文件是手写的，静默忽略
// 拼错的键只会得到「看起来没生效」的哑谜。
package themepalette

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// 外观取值。
const (
	AppearanceLight = "light"
	AppearanceDark  = "dark"
)

// Theme 是一份界面主题声明。字段注释就是主题文件的文档。
type Theme struct {
	// ID 是主题的唯一标识，也是主题文件名（~/.cofellow/themes/<id>.json）。
	ID string `json:"id"`
	// Name 是设置页上显示的名字。
	Name string `json:"name"`
	// Appearance 决定这份主题属于「浅色主题」还是「深色主题」分组。
	Appearance string `json:"appearance"`
	// Order 在同组内的排序权重，越小越靠前；缺省 0。
	Order int `json:"order,omitempty"`
	// Palette 是具名色表，值必须能解析成颜色。
	Palette map[string]string `json:"palette,omitempty"`
	// Roles 把语义槽映射到 palette 键（或直接写颜色）。
	Roles map[string]string `json:"roles,omitempty"`
	// Tokens 直接覆盖 lobe-mygo 的 token 字段，是精修用的逃生口。
	Tokens map[string]string `json:"tokens,omitempty"`
}

// Dark 报告这份主题是深色还是浅色。
func (t *Theme) Dark() bool { return t.Appearance == AppearanceDark }

var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// roleNames 是 roles 支持的语义槽。
//
// 前三组是中性色，第四组是语义色族（色族会派生整套 Hover/Active/Text/Bg/
// Fill/Border 变体），最后一组是预设色族锚点（Tag、泳道、图谱等仍在用）。
var roleNames = []string{
	// 背景
	"bgLayout", "bgBase", "bgContainer", "bgContainerSecondary", "bgElevated", "bgSpotlight",
	// 文字
	"text", "textSecondary", "textTertiary", "textQuaternary",
	// 描边
	"border", "borderSecondary", "borderDisabled",
	// 中性填充
	"fill", "fillSecondary", "fillTertiary", "fillQuaternary",
	// 语义色族
	"primary", "primaryForeground", "success", "warning", "error", "info", "link",
	// 预设色族锚点
	"blue", "purple", "cyan", "green", "orange", "gold", "yellow", "lime",
	"red", "magenta", "geekblue", "volcano", "gray",
}

var roleSet = func() map[string]bool {
	m := make(map[string]bool, len(roleNames))
	for _, r := range roleNames {
		m[r] = true
	}
	return m
}()

// colorTokens 是 Tokens 里全部颜色字段名（用于校验 tokens 覆盖的键）。
var colorTokens = func() map[string]bool {
	rt := reflect.TypeOf(theme.Tokens{})
	colorType := reflect.TypeOf(ui.Color{})
	m := make(map[string]bool, rt.NumField())
	for i := 0; i < rt.NumField(); i++ {
		f := rt.Field(i)
		if f.Type == colorType && f.PkgPath == "" {
			m[f.Name] = true
		}
	}
	return m
}()

// ColorTokenNames 返回可用作 tokens 覆盖的全部字段名（已排序由调用方处理）。
func ColorTokenNames() []string {
	names := make([]string, 0, len(colorTokens))
	for name := range colorTokens {
		names = append(names, name)
	}
	return names
}

// Parse 解析并校验一份主题 JSON。
func Parse(data []byte) (*Theme, error) {
	var t Theme
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&t); err != nil {
		return nil, fmt.Errorf("解析主题 JSON：%w", err)
	}
	if err := t.validate(); err != nil {
		return nil, err
	}
	return &t, nil
}

// validate 校验主题声明的自洽性：id、外观、颜色字面量、角色与 token 名。
func (t *Theme) validate() error {
	if !idPattern.MatchString(t.ID) {
		return fmt.Errorf("主题 id %q 不合法：只允许小写字母、数字、- 与 _，且以字母数字开头", t.ID)
	}
	if strings.TrimSpace(t.Name) == "" {
		return fmt.Errorf("主题 %q 缺少 name", t.ID)
	}
	if t.Appearance != AppearanceLight && t.Appearance != AppearanceDark {
		return fmt.Errorf("主题 %q 的 appearance 只能是 %q 或 %q", t.ID, AppearanceLight, AppearanceDark)
	}
	for key, value := range t.Palette {
		if _, err := parseColor(value); err != nil {
			return fmt.Errorf("主题 %q 的 palette[%q]：%w", t.ID, key, err)
		}
	}
	for role, value := range t.Roles {
		if !roleSet[role] {
			return fmt.Errorf("主题 %q 的 roles 出现未知角色 %q", t.ID, role)
		}
		if _, ok := t.Palette[value]; ok {
			continue
		}
		if _, err := parseColor(value); err != nil {
			return fmt.Errorf("主题 %q 的 roles[%q] 引用了不存在的 palette 色 %q，也不是合法颜色", t.ID, role, value)
		}
	}
	for name, value := range t.Tokens {
		if !colorTokens[name] {
			return fmt.Errorf("主题 %q 的 tokens 出现未知字段 %q", t.ID, name)
		}
		if _, err := parseColor(value); err != nil {
			return fmt.Errorf("主题 %q 的 tokens[%q]：%w", t.ID, name, err)
		}
	}
	return nil
}

// Build 把主题编译成一份完整的 theme.Tokens。
//
// 返回的令牌可以长期持有：调用方按主题缓存，不要每帧重建
// （lobe-mygo 的 NewConfig 会把每份 Config 记在全局表里）。
func (t *Theme) Build() (*theme.Tokens, error) {
	if err := t.validate(); err != nil {
		return nil, err
	}
	palette := make(map[string]ui.Color, len(t.Palette))
	for key, value := range t.Palette {
		c, err := parseColor(value)
		if err != nil {
			return nil, err
		}
		palette[key] = c
	}

	var tk theme.Tokens
	if t.Dark() {
		tk = *theme.Dark()
	} else {
		tk = *theme.Light()
	}

	b := &builder{tokens: &tk, palette: palette, roles: t.Roles, dark: t.Dark()}
	b.neutrals()
	b.families()
	b.presets()
	b.primaryForeground()
	for name, value := range t.Tokens {
		c, err := parseColor(value)
		if err != nil {
			return nil, err
		}
		setToken(&tk, name, c)
	}
	tk.Dark = t.Dark()
	return &tk, nil
}

// builder 持有一次编译过程中的中间状态。
type builder struct {
	tokens  *theme.Tokens
	palette map[string]ui.Color
	roles   map[string]string
	dark    bool
}

// color 解析 role 对应的颜色；未声明该角色时返回 false。
func (b *builder) color(role string) (ui.Color, bool) {
	value, ok := b.roles[role]
	if !ok {
		return ui.Color{}, false
	}
	if c, ok := b.palette[value]; ok {
		return c, true
	}
	c, err := parseColor(value)
	if err != nil { // validate 已经挡住了，这里只是兜底
		return ui.Color{}, false
	}
	return c, true
}

// neutrals 处理背景 / 文字 / 描边 / 中性填充。
func (b *builder) neutrals() {
	tk := b.tokens

	bgLayout, hasLayout := b.color("bgLayout")
	if hasLayout {
		tk.BgLayout = bgLayout
	}
	if c, ok := b.color("bgBase"); ok {
		tk.BgBase = c
	} else if hasLayout {
		tk.BgBase = bgLayout
	}
	if c, ok := b.color("bgContainer"); ok {
		tk.BgContainer = c
	}
	if c, ok := b.color("bgContainerSecondary"); ok {
		tk.BgContainerSecondary = c
	}
	if c, ok := b.color("bgElevated"); ok {
		tk.BgElevated = c
	}
	if c, ok := b.color("bgSpotlight"); ok {
		tk.BgSpotlight = c
	}

	text, hasText := b.color("text")
	if hasText {
		tk.Text = text
		tk.TextHeading = text
		// 只给了 text 时按「越次要越靠近背景」推导整套文字层级，
		// 否则次级文字会残留基底灰，深浅主题混搭得很难看。
		blend := func(ratio float32) ui.Color {
			if hasLayout {
				return theme.Mix(text, bgLayout, ratio)
			}
			return theme.Mix(text, tk.BgLayout, ratio)
		}
		tk.TextSecondary = blend(0.22)
		tk.TextTertiary = blend(0.40)
		tk.TextQuaternary = blend(0.58)
		tk.TextDescription = blend(0.34)
		tk.TextLabel = tk.TextSecondary
		tk.TextPlaceholder = blend(0.52)
		tk.TextDisabled = blend(0.58)
	}
	// 显式声明的文字角色优先于推导值。
	if c, ok := b.color("textSecondary"); ok {
		tk.TextSecondary = c
		tk.TextLabel = c
	}
	if c, ok := b.color("textTertiary"); ok {
		tk.TextTertiary = c
		tk.TextDescription = c
	}
	if c, ok := b.color("textQuaternary"); ok {
		tk.TextQuaternary = c
	}

	// 中性填充保留基底的透明度阶梯，只换色相。
	rebase := func(c ui.Color) ui.Color {
		if c.A == 255 {
			return theme.Mix(c, tk.Text, 0.15)
		}
		return tk.Text.Alpha(float32(c.A) / 255)
	}
	tk.Fill = rebase(tk.Fill)
	tk.FillSecondary = rebase(tk.FillSecondary)
	tk.FillTertiary = rebase(tk.FillTertiary)
	tk.FillQuaternary = rebase(tk.FillQuaternary)
	tk.FillAlter = tk.FillQuaternary
	tk.FillContent = tk.FillSecondary
	tk.FillContentHover = tk.Fill
	tk.BgTextHover = tk.FillSecondary
	tk.BgTextActive = tk.Fill
	tk.BgContainerDisabled = tk.FillQuaternary

	if c, ok := b.color("fill"); ok {
		tk.Fill = c
	}
	if c, ok := b.color("fillSecondary"); ok {
		tk.FillSecondary = c
		tk.FillContent = c
		tk.BgTextHover = c
	}
	if c, ok := b.color("fillTertiary"); ok {
		tk.FillTertiary = c
	}
	if c, ok := b.color("fillQuaternary"); ok {
		tk.FillQuaternary = c
		tk.FillAlter = c
	}

	border, hasBorder := b.color("border")
	if hasBorder {
		tk.Border = border
	}
	if c, ok := b.color("borderSecondary"); ok {
		tk.BorderSecondary = c
		tk.Split = c.Alpha(0.35)
	} else if hasBorder {
		tk.BorderSecondary = theme.Mix(border, tk.BgContainer, 0.5)
		tk.Split = tk.BorderSecondary.Alpha(0.35)
	}
	if c, ok := b.color("borderDisabled"); ok {
		tk.BorderDisabled = c
	}
}

// families 处理六个语义色族。
func (b *builder) families() {
	families := []struct{ role, prefix string }{
		{"primary", "Primary"},
		{"success", "Success"},
		{"warning", "Warning"},
		{"error", "Error"},
		{"info", "Info"},
		{"link", "Link"},
	}
	for _, f := range families {
		if c, ok := b.color(f.role); ok {
			b.family(f.prefix, c)
		}
	}
}

// family 从一个实色派生出整套变体。
//
// 变体的透明度阶梯照抄 Lobe 基底（Fill .40 / .30 / .20 / .10，Border .30，
// Bg .12），这样换掉色相后组件的层次关系与原设计保持一致。
func (b *builder) family(prefix string, solid ui.Color) {
	lift := func(ratio float32) ui.Color {
		if b.dark {
			return theme.Mix(solid, white, ratio)
		}
		return theme.Mix(solid, black, ratio)
	}
	text := lift(0.16)
	if !b.dark {
		text = lift(0.20)
	}
	set := func(suffix string, c ui.Color) { setToken(b.tokens, prefix+suffix, c) }

	set("", solid)
	set("Hover", lift(0.12))
	set("Active", lift(0.24))
	set("Affix", solid)
	set("Outline", solid.Alpha(0.17))
	set("Text", text)
	set("TextHover", theme.Mix(text, solid, 0.20))
	set("TextActive", theme.Mix(text, solid, 0.35))
	set("Bg", solid.Alpha(0.12))
	set("BgHover", solid.Alpha(0.18))
	set("BgActive", solid.Alpha(0.24))
	set("BgFilledHover", solid.Alpha(0.16))
	set("Border", solid.Alpha(0.30))
	set("BorderHover", solid.Alpha(0.45))
	set("Fill", solid.Alpha(0.40))
	set("FillSecondary", solid.Alpha(0.30))
	set("FillTertiary", solid.Alpha(0.20))
	set("FillQuaternary", solid.Alpha(0.10))
}

// presets 处理 Tag、泳道、Git 图谱等仍在使用的预设色族锚点。
func (b *builder) presets() {
	presets := []struct{ role, prefix string }{
		{"blue", "Blue"},
		{"purple", "Purple"},
		{"cyan", "Cyan"},
		{"green", "Green"},
		{"orange", "Orange"},
		{"gold", "Gold"},
		{"yellow", "Yellow"},
		{"lime", "Lime"},
		{"red", "Red"},
		{"magenta", "Magenta"},
		{"geekblue", "Geekblue"},
		{"volcano", "Volcano"},
		{"gray", "Gray"},
	}
	for _, p := range presets {
		solid, ok := b.color(p.role)
		if !ok {
			continue
		}
		// step7/8 在浅色下更浅、深色下更深；step10/11 反过来（照 Lobe 的色阶方向）。
		shade := func(ratio float32, lighter bool) ui.Color {
			switch {
			case b.dark && lighter:
				return theme.Mix(solid, white, ratio)
			case b.dark:
				return theme.Mix(solid, black, ratio)
			case lighter:
				return theme.Mix(solid, white, ratio)
			default:
				return theme.Mix(solid, black, ratio)
			}
		}
		setToken(b.tokens, p.prefix, solid)
		setToken(b.tokens, p.prefix+"Active", shade(0.25, false))
		setToken(b.tokens, p.prefix+"FillTertiary", solid.Alpha(0.20))
		setToken(b.tokens, p.prefix+"FillQuaternary", solid.Alpha(0.10))
		for _, step := range []struct {
			suffix  string
			ratio   float32
			lighter bool
		}{
			{"7", 0.10, true},
			{"8", 0.18, true},
			{"9", 0, true},
			{"10", 0.22, false},
			{"11", 0.40, false},
		} {
			c := solid
			if step.ratio > 0 {
				c = shade(step.ratio, step.lighter)
			}
			setToken(b.tokens, p.prefix+step.suffix, c)
		}
	}
}

// primaryForeground 决定主色上的文字色：没写明就按主色亮度自动选深浅。
func (b *builder) primaryForeground() {
	if c, ok := b.color("primaryForeground"); ok {
		b.tokens.PrimaryForeground = c
		return
	}
	b.tokens.PrimaryForeground = contrastText(b.tokens.Primary)
}

var (
	white = ui.RGB(255, 255, 255)
	black = ui.RGB(0, 0, 0)
)

// contrastText 按相对亮度选黑或白：亮底配深字，暗底配亮字。
func contrastText(c ui.Color) ui.Color {
	luma := (0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)) / 255
	if luma > 0.62 {
		return ui.RGB(17, 17, 19)
	}
	return white
}

// setToken 按字段名写入一个颜色令牌；字段不存在时静默跳过（色族变体在
// 不同色族间并不完全一致，例如 Link 只有三个变体）。
func setToken(tk *theme.Tokens, name string, c ui.Color) bool {
	if !colorTokens[name] {
		return false
	}
	field := reflect.ValueOf(tk).Elem().FieldByName(name)
	if !field.IsValid() || !field.CanSet() {
		return false
	}
	field.Set(reflect.ValueOf(c))
	return true
}

// parseColor 解析主题文件里的颜色字面量。
func parseColor(s string) (ui.Color, error) {
	v := strings.TrimSpace(strings.ToLower(s))
	switch {
	case v == "":
		return ui.Color{}, fmt.Errorf("颜色为空")
	case v == "transparent":
		return ui.Transparent, nil
	case strings.HasPrefix(v, "#"):
		return parseHex(v)
	case strings.HasPrefix(v, "rgb("), strings.HasPrefix(v, "rgba("):
		return parseRGB(v)
	}
	return ui.Color{}, fmt.Errorf("无法识别的颜色 %q（支持 #rgb/#rrggbb/#rrggbbaa 与 rgb()/rgba()）", s)
}

func parseHex(s string) (ui.Color, error) {
	h := strings.TrimPrefix(s, "#")
	parse := func(part string) (uint8, error) {
		n, err := strconv.ParseUint(part, 16, 8)
		return uint8(n), err
	}
	switch len(h) {
	case 3, 4:
		var v [4]uint8
		for i := range h {
			n, err := strconv.ParseUint(string(h[i])+string(h[i]), 16, 8)
			if err != nil {
				return ui.Color{}, fmt.Errorf("无法识别的颜色 %q", s)
			}
			v[i] = uint8(n)
		}
		a := v[3]
		if len(h) == 3 {
			a = 255
		}
		return ui.Color{R: v[0], G: v[1], B: v[2], A: a}, nil
	case 6, 8:
		var v [4]uint8
		for i := 0; i < len(h)/2; i++ {
			n, err := parse(h[i*2 : i*2+2])
			if err != nil {
				return ui.Color{}, fmt.Errorf("无法识别的颜色 %q", s)
			}
			v[i] = n
		}
		a := v[3]
		if len(h) == 6 {
			a = 255
		}
		return ui.Color{R: v[0], G: v[1], B: v[2], A: a}, nil
	}
	return ui.Color{}, fmt.Errorf("无法识别的颜色 %q（# 后应为 3、4、6 或 8 位十六进制）", s)
}

func parseRGB(s string) (ui.Color, error) {
	open := strings.IndexByte(s, '(')
	close := strings.LastIndexByte(s, ')')
	if open < 0 || close <= open {
		return ui.Color{}, fmt.Errorf("无法识别的颜色 %q", s)
	}
	parts := strings.FieldsFunc(s[open+1:close], func(r rune) bool {
		return r == ',' || r == ' ' || r == '/'
	})
	if len(parts) < 3 {
		return ui.Color{}, fmt.Errorf("无法识别的颜色 %q", s)
	}
	channel := func(part string) (uint8, error) {
		n, err := strconv.ParseFloat(strings.TrimSuffix(part, "%"), 64)
		if err != nil || n < 0 || n > 255 {
			return 0, fmt.Errorf("无法识别的颜色 %q", s)
		}
		return uint8(n + 0.5), nil
	}
	r, err := channel(parts[0])
	if err != nil {
		return ui.Color{}, err
	}
	g, err := channel(parts[1])
	if err != nil {
		return ui.Color{}, err
	}
	b, err := channel(parts[2])
	if err != nil {
		return ui.Color{}, err
	}
	a := uint8(255)
	if len(parts) >= 4 {
		alpha, err := strconv.ParseFloat(parts[3], 64)
		if err != nil || alpha < 0 || alpha > 1 {
			return ui.Color{}, fmt.Errorf("无法识别的颜色 %q", s)
		}
		a = uint8(alpha*255 + 0.5)
	}
	return ui.Color{R: r, G: g, B: b, A: a}, nil
}
