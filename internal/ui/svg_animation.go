package ui

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// MyGo 的 SVG 引擎只绘制静态文档：SMIL 动画元素会被忽略，CSS transform /
// @keyframes 也不参与绘制。本文件在内存 DOM 上按时间采样动画，再把采样后的
// <svg> 交给 MyGo 原生矢量引擎。它不执行脚本、不创建 WebView，也不依赖
// 系统浏览器。
//
// 支持范围是 SVG 文件预览最常用的子集：
//   - SMIL：animate、animateTransform、animateColor、set；
//   - CSS：@keyframes，以及 animation / animation-name 等长属性；
//   - 可插值属性：transform、opacity、fill、stroke、stroke-width、颜色与数值。
//
// 不支持的动画（如 animateMotion、路径 d 变形、filter 动画）保持首帧，
// 不会破坏文档的静态显示。

const (
	svgAnimFPS              = float32(60)
	svgAnimCacheEntries     = 48
	svgAnimDefaultDuration  = time.Second
	svgAnimMaxElementDepth  = 128
	svgAnimMaxElementCount  = 40000
	svgAnimMaxInlineContent = 4 << 20
)

type svgAnimNode struct {
	XMLName  xml.Name
	Attrs    []xml.Attr    `xml:",any,attr"`
	Children []svgAnimNode `xml:",any"`
	Text     string        `xml:",chardata"`

	sml []svgSMILAnimation `xml:"-"`
}

type svgAnimPlan struct {
	root      svgAnimNode
	viewBox   svgAnimRect
	cssRules  []svgCSSRule
	keyframes map[string][]svgCSSKeyframe
	// forever 表示至少有一条无限动画，预览需要持续请求帧。
	forever bool
	// hasAnimations 表示已成功解析到至少一个 SMIL 动画。
	hasAnimations bool
	// end 是所有有限动画的最晚结束点。
	end time.Duration
}

type svgAnimRect struct {
	x, y, w, h float64
}

type svgSMILAnimation struct {
	kind     string
	attr     string
	animType string // animateTransform 的 type
	from     string
	to       string
	by       string
	values   []string
	begin    time.Duration
	dur      time.Duration
	repeat   float64 // -1 = indefinite
	fill     string
	calcMode string
}

type svgCSSRule struct {
	selector svgCSSSelector
	anim     svgCSSAnimation
	steps    []svgCSSKeyframe
	// inlinePath 按元素在树中的路径绑定自身 style 上的 animation；
	// inline 为 true 时忽略 selector。
	inline     bool
	inlinePath []int
}

type svgCSSSelector struct {
	tag     string
	id      string
	classes []string
}

type svgCSSAnimation struct {
	name      string
	duration  time.Duration
	delay     time.Duration
	iteration float64 // -1 = infinite
	direction string
	fill      string
	easing    string
	origin    string
}

type svgCSSKeyframe struct {
	offset float64
	props  map[string]string
}

var (
	svgAnimCacheMu sync.Mutex
	svgAnimCache   = make(map[string]*svgAnimPlan)
	// svgStaticCache 记录「确认没有动画」的文档，避免静态 SVG 每次重绘都
	// 重新解析整棵 XML。只保存判断结果，大小远小于原文档。
	svgStaticCache = make(map[string]struct{})

	svgClockRE     = regexp.MustCompile(`([+-]?(?:\d+(?:\.\d*)?|\.\d+))([a-zA-Z]+)?`)
	svgNumberRE    = regexp.MustCompile(`-?\d*\.?\d+`)
	svgHexColorRE  = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)
	svgTransformRE = regexp.MustCompile(`([a-zA-Z]+)\s*\(([^)]*)\)`)
)

// prepareSVGAnimation 解析文档并返回动画计划；没有可播放动画时返回 nil。
// 结果按原始文本缓存，打开同一文件不会反复解析 XML。
func prepareSVGAnimation(content string) *svgAnimPlan {
	if len(content) > svgAnimMaxInlineContent {
		return nil
	}
	key := sha256.Sum256([]byte(content))
	cacheKey := hex.EncodeToString(key[:])
	svgAnimCacheMu.Lock()
	if plan, ok := svgAnimCache[cacheKey]; ok {
		svgAnimCacheMu.Unlock()
		return plan
	}
	if _, ok := svgStaticCache[cacheKey]; ok {
		svgAnimCacheMu.Unlock()
		return nil
	}
	svgAnimCacheMu.Unlock()

	dec := xml.NewDecoder(strings.NewReader(content))
	dec.Strict = false
	var root svgAnimNode
	if err := dec.Decode(&root); err != nil {
		return nil
	}
	if root.XMLName.Local != "svg" {
		return nil
	}

	plan := &svgAnimPlan{root: root, viewBox: svgAnimViewBox(root)}
	plan.root.sml = nil
	plan.collectSMIL(&plan.root, 0, new(int))
	plan.cssRules, plan.keyframes = parseSVGCSS(&plan.root)
	plan.collectInlineCSS()
	for _, r := range plan.cssRules {
		if r.anim.iteration < 0 {
			plan.forever = true
			continue
		}
		end := r.anim.delay + r.anim.duration*time.Duration(max(float64(0), r.anim.iteration))
		if end > plan.end {
			plan.end = end
		}
	}
	if !plan.hasAnimations && len(plan.cssRules) == 0 {
		svgAnimCacheMu.Lock()
		if len(svgStaticCache) >= svgAnimCacheEntries {
			for k := range svgStaticCache {
				delete(svgStaticCache, k)
				break
			}
		}
		svgStaticCache[cacheKey] = struct{}{}
		svgAnimCacheMu.Unlock()
		return nil
	}

	svgAnimCacheMu.Lock()
	if len(svgAnimCache) >= svgAnimCacheEntries {
		for k := range svgAnimCache {
			delete(svgAnimCache, k)
			break
		}
	}
	svgAnimCache[cacheKey] = plan
	svgAnimCacheMu.Unlock()
	return plan
}

func svgAnimViewBox(root svgAnimNode) svgAnimRect {
	if v, ok := animAttr(root, "viewBox"); ok {
		if r, ok := parseSVGViewBox(v); ok {
			return r
		}
	}
	w, _ := animFloat(root, "width")
	h, _ := animFloat(root, "height")
	return svgAnimRect{w: max(w, 300), h: max(h, 150)}
}

// collectInlineCSS 把元素 style 属性上的 animation 绑到对应 keyframes。
// 文档级规则由 parseSVGCSS 处理；这里补充常见的 <rect style="animation:...">。
func (p *svgAnimPlan) collectInlineCSS() {
	if len(p.keyframes) == 0 {
		return
	}
	var visit func(n *svgAnimNode, path []int)
	visit = func(n *svgAnimNode, path []int) {
		style, ok := animAttr(*n, "style")
		if !ok {
			goto children
		}
		for _, d := range splitCSSDeclarations(style) {
			k, v, ok := strings.Cut(d, ":")
			if !ok || strings.TrimSpace(k) != "animation" {
				continue
			}
			anim, ok := parseCSSAnimation(map[string]string{"animation": v})
			if !ok {
				continue
			}
			steps, ok := p.keyframes[anim.name]
			if !ok {
				continue
			}
			p.cssRules = append(p.cssRules, svgCSSRule{
				anim:       anim,
				steps:      steps,
				inline:     true,
				inlinePath: append([]int(nil), path...),
			})
			if anim.iteration < 0 {
				p.forever = true
			} else {
				end := anim.delay + anim.duration*time.Duration(max(anim.iteration, 0))
				if end > p.end {
					p.end = end
				}
			}
		}
	children:
		for i := range n.Children {
			visit(&n.Children[i], append(path, i))
		}
	}
	visit(&p.root, nil)
}

func parseSVGViewBox(v string) (svgAnimRect, bool) {
	nums := svgNumberRE.FindAllString(v, -1)
	if len(nums) != 4 {
		return svgAnimRect{}, false
	}
	out := svgAnimRect{}
	vals := []*float64{&out.x, &out.y, &out.w, &out.h}
	for i, n := range nums {
		f, err := strconv.ParseFloat(n, 64)
		if err != nil {
			return svgAnimRect{}, false
		}
		*vals[i] = f
	}
	return out, out.w > 0 && out.h > 0
}

// collectSMIL 解析父节点下的动画子元素，并递归其正常子元素。
// Animation 子节点自己不再作为图形保留。
func (p *svgAnimPlan) collectSMIL(n *svgAnimNode, depth int, count *int) {
	if depth > svgAnimMaxElementDepth || *count > svgAnimMaxElementCount {
		return
	}
	*count = *count + 1
	kids := n.Children[:0]
	for i := range n.Children {
		child := n.Children[i]
		switch child.XMLName.Local {
		case "animate", "animateTransform", "animateColor", "set":
			spec, ok := parseSMILAnimation(child)
			if ok {
				n.sml = append(n.sml, spec)
				p.hasAnimations = true
				if spec.repeat < 0 {
					p.forever = true
				} else {
					end := spec.begin + spec.dur*time.Duration(max(spec.repeat, 1))
					if end > p.end {
						p.end = end
					}
				}
			}
			continue
		case "animateMotion":
			// 路径跟随动画需要 motion 路径求值；保留首帧，不冒充支持。
			continue
		}
		p.collectSMIL(&child, depth+1, count)
		kids = append(kids, child)
	}
	n.Children = kids
}

func parseSMILAnimation(n svgAnimNode) (svgSMILAnimation, bool) {
	attrs := animAttrs(n)
	spec := svgSMILAnimation{
		kind:     n.XMLName.Local,
		attr:     attrs["attributeName"],
		animType: attrs["type"],
		from:     attrs["from"],
		to:       attrs["to"],
		by:       attrs["by"],
		values:   splitSVGValues(attrs["values"]),
		begin:    parseSVGClock(attrs["begin"]),
		dur:      parseSVGClock(attrs["dur"]),
		repeat:   1,
		fill:     strings.ToLower(strings.TrimSpace(attrs["fill"])),
		calcMode: strings.ToLower(strings.TrimSpace(attrs["calcMode"])),
	}
	if spec.kind == "animateTransform" && spec.attr == "" {
		spec.attr = "transform"
	}
	if spec.attr == "" {
		return spec, false
	}
	if spec.dur <= 0 {
		spec.dur = svgAnimDefaultDuration
	}
	if v, ok := attrs["repeatCount"]; ok {
		if strings.EqualFold(strings.TrimSpace(v), "indefinite") {
			spec.repeat = -1
		} else if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
			spec.repeat = f
		}
	}
	if spec.kind == "set" && spec.dur == time.Duration(math.MaxInt64) {
		spec.repeat = -1
	}
	return spec, true
}

func animAttrs(n svgAnimNode) map[string]string {
	out := make(map[string]string, len(n.Attrs))
	for _, a := range n.Attrs {
		if a.Name.Space == "xmlns" || a.Name.Local == "xmlns" {
			continue
		}
		out[a.Name.Local] = a.Value
	}
	return out
}

func animAttr(n svgAnimNode, name string) (string, bool) {
	for _, a := range n.Attrs {
		if a.Name.Local == name && (a.Name.Space == "" || a.Name.Space == "http://www.w3.org/2000/svg") {
			return a.Value, true
		}
	}
	return "", false
}

func animFloat(n svgAnimNode, name string) (float64, bool) {
	v, ok := animAttr(n, name)
	if !ok {
		return 0, false
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(v, "px")), 64)
	return f, err == nil
}

func setAnimAttr(n *svgAnimNode, name, value string) {
	if name == "" {
		return
	}
	for i := range n.Attrs {
		a := &n.Attrs[i]
		if a.Name.Local == name && (a.Name.Space == "" || a.Name.Space == "http://www.w3.org/2000/svg") {
			a.Value = value
			return
		}
	}
	n.Attrs = append(n.Attrs, xml.Attr{Name: xml.Name{Local: name}, Value: value})
}

func parseSVGClock(s string) time.Duration {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	m := svgClockRE.FindStringSubmatch(s)
	if len(m) == 0 {
		return 0
	}
	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0
	}
	switch strings.ToLower(m[2]) {
	case "", "s":
		return time.Duration(v * float64(time.Second))
	case "ms":
		return time.Duration(v * float64(time.Millisecond))
	case "min":
		return time.Duration(v * float64(time.Minute))
	case "h":
		return time.Duration(v * float64(time.Hour))
	}
	return 0
}

func splitSVGValues(v string) []string {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	parts := strings.Split(v, ";")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		out = append(out, strings.TrimSpace(p))
	}
	return out
}

// sample 返回 elapsed 时刻的 SVG 文本。
// finished 为 true 表示有限动画已经播完，调用方不必再请求下一帧。
func (p *svgAnimPlan) sample(elapsed time.Duration) (content string, finished bool) {
	if elapsed < 0 {
		elapsed = 0
	}
	if !p.forever && p.end > 0 && elapsed >= p.end {
		elapsed = p.end
		finished = true
	}
	root := cloneSVGAnimNode(p.root)
	walkSVGAnimNodes(&root, func(n *svgAnimNode) {
		applySMIL(n, elapsed)
	})
	applyCSS(&root, p.cssRules, elapsed, p.viewBox)
	data, err := xml.Marshal(root)
	if err != nil {
		return "", true
	}
	return string(data), finished
}

func cloneSVGAnimNode(n svgAnimNode) svgAnimNode {
	out := n
	out.Attrs = append([]xml.Attr(nil), n.Attrs...)
	out.sml = append([]svgSMILAnimation(nil), n.sml...)
	out.Children = make([]svgAnimNode, len(n.Children))
	for i := range n.Children {
		out.Children[i] = cloneSVGAnimNode(n.Children[i])
	}
	return out
}

func walkSVGAnimNodes(n *svgAnimNode, fn func(*svgAnimNode)) {
	fn(n)
	for i := range n.Children {
		walkSVGAnimNodes(&n.Children[i], fn)
	}
}

func applySMIL(n *svgAnimNode, at time.Duration) {
	for _, spec := range n.sml {
		if at < spec.begin {
			continue
		}
		value, ok := sampleSMIL(n, spec, at)
		if !ok {
			continue
		}
		if spec.kind == "animateTransform" {
			value = smilTransform(spec.animType, value)
		}
		setAnimAttr(n, spec.attr, value)
	}
}

func sampleSMIL(n *svgAnimNode, spec svgSMILAnimation, at time.Duration) (string, bool) {
	offset := at - spec.begin
	if spec.repeat < 0 {
		offset %= spec.dur
	} else {
		limit := spec.dur * time.Duration(max(spec.repeat, 0))
		if offset >= limit {
			if spec.fill != "freeze" {
				return "", false
			}
			offset = limit
		}
	}
	t := float64(offset) / float64(spec.dur)
	if t > 1 {
		t = 1
	}
	from, to := spec.from, spec.to
	if len(spec.values) >= 2 {
		seg := t * float64(len(spec.values)-1)
		idx := int(math.Floor(seg))
		if idx >= len(spec.values)-1 {
			idx = len(spec.values) - 2
		}
		local := seg - float64(idx)
		from, to = spec.values[idx], spec.values[idx+1]
		return interpolateAnimProperty(spec.attr, from, to, local, spec.calcMode)
	}
	if from == "" {
		if v, ok := animAttr(*n, spec.attr); ok {
			from = v
		}
	}
	if to == "" && spec.by != "" {
		to = addAnimValue(from, spec.by)
	}
	if from == "" && to != "" && spec.by != "" {
		from = addAnimValue(to, spec.by)
	}
	if from == "" || to == "" {
		return "", false
	}
	return interpolateAnimProperty(spec.attr, from, to, t, spec.calcMode)
}

func addAnimValue(from, by string) string {
	// 目前只为数值属性计算 from/by；颜色和 transform 的 by 语义很窄，
	// 避免输出不可解析的值。
	a, errA := strconv.ParseFloat(strings.TrimSpace(from), 64)
	b, errB := strconv.ParseFloat(strings.TrimSpace(by), 64)
	if errA == nil && errB == nil && !strings.Contains(from, "(") {
		return strconv.FormatFloat(a+b, 'f', -1, 64)
	}
	return by
}

func smilTransform(kind, value string) string {
	kind = strings.TrimSpace(kind)
	if kind == "" {
		return value
	}
	return kind + "(" + strings.TrimSpace(value) + ")"
}

func interpolateAnimProperty(attr, from, to string, t float64, calcMode string) (string, bool) {
	if t <= 0 {
		return from, true
	}
	if t >= 1 {
		return to, true
	}
	if calcMode == "discrete" {
		return from, true
	}
	switch strings.ToLower(attr) {
	case "fill", "stroke", "color", "flood-color", "stop-color":
		if v, ok := interpolateColor(from, to, t); ok {
			return v, true
		}
	case "transform":
		if v, ok := interpolateTransform(from, to, t); ok {
			return v, true
		}
	}
	if v, ok := interpolateNumbers(from, to, t); ok {
		return v, true
	}
	return from, true
}

func interpolateNumbers(from, to string, t float64) (string, bool) {
	ff := strings.Fields(from)
	tf := strings.Fields(to)
	if len(ff) == 1 && len(tf) == 1 {
		a, errA := strconv.ParseFloat(ff[0], 64)
		b, errB := strconv.ParseFloat(tf[0], 64)
		if errA == nil && errB == nil {
			return formatAnimNumber(a + (b-a)*t), true
		}
		return "", false
	}
	if len(ff) != len(tf) {
		return "", false
	}
	out := make([]string, len(ff))
	for i := range ff {
		a, errA := strconv.ParseFloat(ff[i], 64)
		b, errB := strconv.ParseFloat(tf[i], 64)
		if errA != nil || errB != nil {
			return "", false
		}
		out[i] = formatAnimNumber(a + (b-a)*t)
	}
	return strings.Join(out, " "), true
}

func formatAnimNumber(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func interpolateColor(from, to string, t float64) (string, bool) {
	a, okA := parseAnimHex(from)
	b, okB := parseAnimHex(to)
	if !okA || !okB {
		return "", false
	}
	mix := func(x, y uint8) int {
		return int(math.Round(float64(x) + (float64(y)-float64(x))*t))
	}
	return fmt.Sprintf("#%02x%02x%02x", mix(a.r, b.r), mix(a.g, b.g), mix(a.b, b.b)), true
}

type animRGB struct{ r, g, b uint8 }

func parseAnimHex(s string) (animRGB, bool) {
	s = strings.TrimSpace(strings.ToLower(s))
	if !svgHexColorRE.MatchString(s) {
		return animRGB{}, false
	}
	if len(s) == 4 {
		s = "#" + strings.Repeat(s[1:2], 2) + strings.Repeat(s[2:3], 2) + strings.Repeat(s[3:4], 2)
	}
	r, errR := strconv.ParseUint(s[1:3], 16, 8)
	g, errG := strconv.ParseUint(s[3:5], 16, 8)
	b, errB := strconv.ParseUint(s[5:7], 16, 8)
	if errR != nil || errG != nil || errB != nil {
		return animRGB{}, false
	}
	return animRGB{uint8(r), uint8(g), uint8(b)}, true
}

type animTransformFn struct {
	name string
	args []float64
	unit string
}

func parseAnimTransform(s string) []animTransformFn {
	var out []animTransformFn
	for _, m := range svgTransformRE.FindAllStringSubmatch(s, -1) {
		name := m[1]
		argsText := m[2]
		nums := svgNumberRE.FindAllString(argsText, -1)
		args := make([]float64, 0, len(nums))
		ok := true
		for _, n := range nums {
			v, err := strconv.ParseFloat(n, 64)
			if err != nil {
				ok = false
				break
			}
			args = append(args, v)
		}
		if !ok {
			continue
		}
		unit := ""
		if strings.Contains(argsText, "deg") {
			unit = "deg"
		}
		out = append(out, animTransformFn{name: name, args: args, unit: unit})
	}
	return out
}

func interpolateTransform(from, to string, t float64) (string, bool) {
	ff, tf := parseAnimTransform(from), parseAnimTransform(to)
	if len(ff) == 0 || len(ff) != len(tf) {
		return "", false
	}
	out := make([]string, len(ff))
	for i := range ff {
		if !strings.EqualFold(ff[i].name, tf[i].name) || len(ff[i].args) != len(tf[i].args) {
			return "", false
		}
		args := make([]string, len(ff[i].args))
		for j := range ff[i].args {
			args[j] = formatAnimNumber(ff[i].args[j] + (tf[i].args[j]-ff[i].args[j])*t)
		}
		out[i] = ff[i].name + "(" + strings.Join(args, ",") + ")"
	}
	return strings.Join(out, " "), true
}

// ---- CSS ----

func parseSVGCSS(root *svgAnimNode) ([]svgCSSRule, map[string][]svgCSSKeyframe) {
	var css strings.Builder
	walkSVGAnimNodes(root, func(n *svgAnimNode) {
		if n.XMLName.Local == "style" && strings.TrimSpace(n.Text) != "" {
			css.WriteString(n.Text)
			css.WriteString("\n")
		}
	})
	text := stripCSSComments(css.String())
	if !strings.Contains(text, "@keyframes") {
		return nil, nil
	}
	keyframes := parseCSSKeyframes(text)
	if len(keyframes) == 0 {
		return nil, nil
	}
	rules := parseCSSAnimationRules(text)
	var out []svgCSSRule
	for _, r := range rules {
		steps, ok := keyframes[r.anim.name]
		if !ok || len(steps) < 1 {
			continue
		}
		out = append(out, svgCSSRule{
			selector: r.selector,
			anim:     r.anim,
			steps:    steps,
		})
	}
	return out, keyframes
}

func stripCSSComments(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if i+1 < len(s) && s[i] == '/' && s[i+1] == '*' {
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				break
			}
			i += end + 3
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func cssBlockEnd(s string, open int) int {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func parseCSSKeyframes(text string) map[string][]svgCSSKeyframe {
	out := map[string][]svgCSSKeyframe{}
	for {
		i := strings.Index(text, "@keyframes")
		if i < 0 {
			break
		}
		rest := text[i+len("@keyframes"):]
		open := strings.IndexByte(rest, '{')
		if open < 0 {
			break
		}
		name := strings.TrimSpace(rest[:open])
		if j := strings.IndexAny(name, " \t\r\n"); j >= 0 {
			name = name[:j]
		}
		end := cssBlockEnd(rest, open)
		if end < 0 {
			break
		}
		body := rest[open+1 : end]
		out[name] = parseCSSKeyframeBody(body)
		text = rest[end+1:]
	}
	return out
}

func parseCSSKeyframeBody(body string) []svgCSSKeyframe {
	var out []svgCSSKeyframe
	for len(body) > 0 {
		open := strings.IndexByte(body, '{')
		if open < 0 {
			break
		}
		end := cssBlockEnd(body, open)
		if end < 0 {
			break
		}
		sel := strings.TrimSpace(body[:open])
		off := parseCSSOffsets(sel)
		props := parseCSSDeclarations(body[open+1 : end])
		for _, o := range off {
			out = append(out, svgCSSKeyframe{offset: o, props: props})
		}
		body = body[end+1:]
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].offset < out[j].offset })
	return out
}

func parseCSSOffsets(s string) []float64 {
	parts := strings.Split(s, ",")
	out := make([]float64, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(strings.ToLower(p))
		switch p {
		case "from":
			out = append(out, 0)
		case "to":
			out = append(out, 1)
		default:
			percent := strings.HasSuffix(p, "%")
			nums := svgNumberRE.FindAllString(p, -1)
			if len(nums) == 0 {
				continue
			}
			v, err := strconv.ParseFloat(nums[0], 64)
			if err != nil {
				continue
			}
			if percent {
				v /= 100
			}
			out = append(out, v)
		}
	}
	return out
}

func parseCSSDeclarations(body string) map[string]string {
	out := map[string]string{}
	for _, d := range splitCSSDeclarations(body) {
		k, v, ok := strings.Cut(d, ":")
		if !ok {
			continue
		}
		out[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return out
}

func splitCSSDeclarations(s string) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case ';':
			if depth == 0 {
				out = append(out, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	if tail := strings.TrimSpace(s[start:]); tail != "" {
		out = append(out, tail)
	}
	return out
}

func parseCSSAnimationRules(text string) []svgCSSRule {
	var out []svgCSSRule
	for len(text) > 0 {
		text = strings.TrimSpace(text)
		if text == "" {
			break
		}
		if strings.HasPrefix(text, "@") {
			open := strings.IndexByte(text, '{')
			if open < 0 {
				break
			}
			end := cssBlockEnd(text, open)
			if end < 0 {
				break
			}
			text = text[end+1:]
			continue
		}
		open := strings.IndexByte(text, '{')
		if open < 0 {
			break
		}
		selectorText := strings.TrimSpace(text[:open])
		end := cssBlockEnd(text, open)
		if end < 0 {
			break
		}
		decls := parseCSSDeclarations(text[open+1 : end])
		anim, ok := parseCSSAnimation(decls)
		if ok {
			for _, sel := range strings.Split(selectorText, ",") {
				if s, ok := parseCSSSelector(sel); ok {
					out = append(out, svgCSSRule{selector: s, anim: anim})
				}
			}
		}
		text = text[end+1:]
	}
	return out
}

func parseCSSSelector(s string) (svgCSSSelector, bool) {
	s = strings.TrimSpace(s)
	if s == "" || strings.ContainsAny(s, " \t\r\n>+~:[") {
		return svgCSSSelector{}, false
	}
	out := svgCSSSelector{}
	for len(s) > 0 {
		switch s[0] {
		case '.':
			s = s[1:]
			end := strings.IndexAny(s, ".#")
			if end < 0 {
				end = len(s)
			}
			if end == 0 {
				return svgCSSSelector{}, false
			}
			out.classes = append(out.classes, s[:end])
			s = s[end:]
		case '#':
			s = s[1:]
			end := strings.IndexAny(s, ".#")
			if end < 0 {
				end = len(s)
			}
			if end == 0 {
				return svgCSSSelector{}, false
			}
			out.id = s[:end]
			s = s[end:]
		default:
			end := strings.IndexAny(s, ".#")
			if end < 0 {
				end = len(s)
			}
			if end == 0 {
				return svgCSSSelector{}, false
			}
			if out.tag != "" || out.id != "" || len(out.classes) > 0 {
				// `rect.50` 之类不是合法选择器，直接拒绝。
				return svgCSSSelector{}, false
			}
			out.tag = s[:end]
			s = s[end:]
		}
	}
	if out.tag == "" && out.id == "" && len(out.classes) == 0 {
		return svgCSSSelector{}, false
	}
	return out, true
}

func parseCSSAnimation(decls map[string]string) (svgCSSAnimation, bool) {
	out := svgCSSAnimation{iteration: 1, direction: "normal", fill: "none"}
	if v := decls["animation"]; strings.TrimSpace(v) != "" {
		parseCSSAnimationShorthand(v, &out)
	} else {
		out.name = strings.TrimSpace(decls["animation-name"])
		out.duration = parseSVGClock(decls["animation-duration"])
		out.delay = parseSVGClock(decls["animation-delay"])
		if v := strings.TrimSpace(decls["animation-iteration-count"]); v != "" {
			if strings.EqualFold(v, "infinite") {
				out.iteration = -1
			} else if f, err := strconv.ParseFloat(v, 64); err == nil {
				out.iteration = f
			}
		}
		out.direction = strings.TrimSpace(decls["animation-direction"])
		out.fill = strings.TrimSpace(decls["animation-fill-mode"])
		out.easing = strings.TrimSpace(decls["animation-timing-function"])
	}
	out.origin = strings.TrimSpace(decls["transform-origin"])
	if out.name == "" || out.duration <= 0 {
		return out, false
	}
	if out.direction == "" {
		out.direction = "normal"
	}
	if out.fill == "" {
		out.fill = "none"
	}
	return out, true
}

func parseCSSAnimationShorthand(v string, out *svgCSSAnimation) {
	times := 0
	for _, p := range strings.Fields(v) {
		switch {
		case strings.HasSuffix(p, "s") || strings.HasSuffix(p, "ms"):
			times++
			if times == 1 {
				out.duration = parseSVGClock(p)
			} else {
				out.delay = parseSVGClock(p)
			}
		case strings.EqualFold(p, "infinite"):
			out.iteration = -1
		case p == "normal" || p == "reverse" || p == "alternate" || p == "alternate-reverse":
			out.direction = p
		case p == "none" || p == "forwards" || p == "backwards" || p == "both":
			out.fill = p
		case strings.HasPrefix(p, "linear") || strings.HasPrefix(p, "ease") || strings.HasPrefix(p, "cubic-bezier"):
			out.easing = p
		default:
			if out.name == "" {
				out.name = p
			}
		}
	}
}

func applyCSS(root *svgAnimNode, rules []svgCSSRule, at time.Duration, view svgAnimRect) {
	for _, rule := range rules {
		apply := func(n *svgAnimNode) {
			t, active := cssAnimationTime(rule.anim, at)
			if !active {
				return
			}
			applyCSSKeyframes(n, rule, t, view)
		}
		if rule.inline {
			if n := svgNodeAtPath(root, rule.inlinePath); n != nil {
				apply(n)
			}
			continue
		}
		walkSVGAnimNodes(root, func(n *svgAnimNode) {
			if matchCSSSelector(n, rule.selector) {
				apply(n)
			}
		})
	}
}

func svgNodeAtPath(root *svgAnimNode, path []int) *svgAnimNode {
	n := root
	for _, i := range path {
		if i < 0 || i >= len(n.Children) {
			return nil
		}
		n = &n.Children[i]
	}
	return n
}

func cssAnimationTime(anim svgCSSAnimation, at time.Duration) (float64, bool) {
	if at < anim.delay {
		return 0, false
	}
	offset := at - anim.delay
	if anim.iteration < 0 {
		offset %= anim.duration
	} else {
		end := anim.duration * time.Duration(max(anim.iteration, 0))
		if offset >= end {
			if anim.fill != "forwards" && anim.fill != "both" {
				return 0, false
			}
			offset = end
		}
	}
	t := float64(offset) / float64(anim.duration)
	if t > 1 {
		t = 1
	}
	if anim.direction == "reverse" || anim.direction == "alternate-reverse" {
		t = 1 - t
	}
	return applyCSSEasing(anim.easing, t), true
}

func applyCSSEasing(easing string, t float64) float64 {
	switch strings.ToLower(strings.TrimSpace(easing)) {
	case "linear":
		return t
	case "ease-in":
		return t * t * t
	case "ease-out":
		return 1 - math.Pow(1-t, 3)
	case "ease-in-out":
		if t < 0.5 {
			return 4 * t * t * t
		}
		return 1 - math.Pow(-2*t+2, 3)/2
	}
	// CSS 默认 ease：三次贝塞尔近似。
	return t * t * (3 - 2*t)
}

func matchCSSSelector(n *svgAnimNode, sel svgCSSSelector) bool {
	if sel.tag != "" && !strings.EqualFold(n.XMLName.Local, sel.tag) {
		return false
	}
	if sel.id != "" {
		v, ok := animAttr(*n, "id")
		if !ok || v != sel.id {
			return false
		}
	}
	if len(sel.classes) > 0 {
		v, _ := animAttr(*n, "class")
		classes := strings.Fields(v)
		for _, want := range sel.classes {
			found := false
			for _, c := range classes {
				if c == want {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
	}
	return true
}

func applyCSSKeyframes(n *svgAnimNode, rule svgCSSRule, t float64, view svgAnimRect) {
	props := cssKeyframeProps(rule.steps)
	originX, originY := cssOrigin(n, rule.anim.origin, view)
	for prop, frames := range props {
		value, ok := sampleCSSProperty(frames, t)
		if !ok {
			continue
		}
		switch prop {
		case "transform":
			if ts, ok := cssTransformToSVG(value, originX, originY); ok {
				setAnimAttr(n, "transform", ts)
			}
		case "transform-origin":
			// 只作为本次采样的上下文，不写回文档。
		default:
			setAnimProperty(n, prop, value)
		}
	}
}

func cssKeyframeProps(steps []svgCSSKeyframe) map[string][]svgCSSKeyframe {
	names := map[string]bool{}
	for _, s := range steps {
		for k := range s.props {
			if k == "animation" || strings.HasPrefix(k, "animation-") {
				continue
			}
			names[k] = true
		}
	}
	out := map[string][]svgCSSKeyframe{}
	for name := range names {
		var frames []svgCSSKeyframe
		for _, s := range steps {
			if v, ok := s.props[name]; ok {
				frames = append(frames, svgCSSKeyframe{offset: s.offset, props: map[string]string{name: v}})
			}
		}
		if len(frames) == 0 {
			continue
		}
		if frames[0].offset > 0 {
			first := frames[0]
			first.offset = 0
			frames = append([]svgCSSKeyframe{first}, frames...)
		}
		if frames[len(frames)-1].offset < 1 {
			last := frames[len(frames)-1]
			last.offset = 1
			frames = append(frames, last)
		}
		out[name] = frames
	}
	return out
}

func sampleCSSProperty(frames []svgCSSKeyframe, t float64) (string, bool) {
	if len(frames) == 0 {
		return "", false
	}
	from, to := frames[0], frames[len(frames)-1]
	for i := 0; i < len(frames)-1; i++ {
		if t >= frames[i].offset && t <= frames[i+1].offset {
			from, to = frames[i], frames[i+1]
			break
		}
	}
	name := ""
	for k := range from.props {
		name = k
		break
	}
	va := from.props[name]
	vb := to.props[name]
	local := 0.0
	if to.offset > from.offset {
		local = (t - from.offset) / (to.offset - from.offset)
	}
	value, _ := interpolateAnimProperty(name, va, vb, local, "")
	return value, true
}

func cssOrigin(n *svgAnimNode, origin string, view svgAnimRect) (float64, float64) {
	b := svgNodeBounds(n)
	if b.w <= 0 || b.h <= 0 {
		b = svgAnimRect{w: view.w, h: view.h}
	}
	ox, oy := b.x+b.w/2, b.y+b.h/2
	parts := strings.Fields(origin)
	if len(parts) < 1 {
		return ox, oy
	}
	parse := func(s string, base, start float64) float64 {
		if s == "" {
			return base
		}
		if strings.HasSuffix(s, "%") {
			v, err := strconv.ParseFloat(strings.TrimSuffix(s, "%"), 64)
			if err == nil {
				return start + base*v/100
			}
		}
		v, err := strconv.ParseFloat(strings.TrimSuffix(s, "px"), 64)
		if err == nil {
			return v
		}
		return base
	}
	ox = parse(parts[0], b.w, b.x)
	if len(parts) > 1 {
		oy = parse(parts[1], b.h, b.y)
	}
	return ox, oy
}

func svgNodeBounds(n *svgAnimNode) svgAnimRect {
	x, _ := animFloat(*n, "x")
	y, _ := animFloat(*n, "y")
	w, _ := animFloat(*n, "width")
	h, _ := animFloat(*n, "height")
	switch n.XMLName.Local {
	case "rect":
		return svgAnimRect{x, y, w, h}
	case "circle":
		cx, _ := animFloat(*n, "cx")
		cy, _ := animFloat(*n, "cy")
		r, _ := animFloat(*n, "r")
		return svgAnimRect{cx - r, cy - r, 2 * r, 2 * r}
	case "ellipse":
		cx, _ := animFloat(*n, "cx")
		cy, _ := animFloat(*n, "cy")
		rx, _ := animFloat(*n, "rx")
		ry, _ := animFloat(*n, "ry")
		return svgAnimRect{cx - rx, cy - ry, 2 * rx, 2 * ry}
	case "line", "polyline", "polygon", "path", "g", "svg":
		// 下面统一按子元素或点集求包围盒。
	}
	if n.XMLName.Local == "line" || n.XMLName.Local == "polyline" || n.XMLName.Local == "polygon" {
		var pts []float64
		if v, ok := animAttr(*n, "points"); ok {
			pts = animNumbers(v)
		} else {
			for _, name := range []string{"x1", "y1", "x2", "y2"} {
				if v, ok := animFloat(*n, name); ok {
					pts = append(pts, v)
				}
			}
		}
		if len(pts) >= 2 {
			minX, maxX, minY, maxY := pts[0], pts[0], pts[1], pts[1]
			for i := 2; i+1 < len(pts); i += 2 {
				minX, maxX = min(minX, pts[i]), max(maxX, pts[i])
				minY, maxY = min(minY, pts[i+1]), max(maxY, pts[i+1])
			}
			return svgAnimRect{minX, minY, maxX - minX, maxY - minY}
		}
	}
	var out svgAnimRect
	first := true
	for i := range n.Children {
		b := svgNodeBounds(&n.Children[i])
		if b.w <= 0 || b.h <= 0 {
			continue
		}
		if first {
			out, first = b, false
			continue
		}
		minX, minY := min(out.x, b.x), min(out.y, b.y)
		maxX, maxY := max(out.x+out.w, b.x+b.w), max(out.y+out.h, b.y+b.h)
		out = svgAnimRect{minX, minY, maxX - minX, maxY - minY}
	}
	return out
}

func animNumbers(s string) []float64 {
	parts := svgNumberRE.FindAllString(s, -1)
	out := make([]float64, 0, len(parts))
	for _, p := range parts {
		v, err := strconv.ParseFloat(p, 64)
		if err == nil {
			out = append(out, v)
		}
	}
	return out
}

func cssTransformToSVG(value string, ox, oy float64) (string, bool) {
	fns := parseAnimTransform(value)
	if len(fns) == 0 {
		return "", false
	}
	parts := make([]string, 0, len(fns))
	for _, f := range fns {
		switch strings.ToLower(f.name) {
		case "rotate":
			angle := f.args[0]
			if len(f.args) >= 3 {
				parts = append(parts, fmt.Sprintf("rotate(%s,%s,%s)", formatAnimNumber(angle), formatAnimNumber(f.args[1]), formatAnimNumber(f.args[2])))
			} else {
				parts = append(parts, fmt.Sprintf("rotate(%s,%s,%s)", formatAnimNumber(angle), formatAnimNumber(ox), formatAnimNumber(oy)))
			}
		case "scale":
			sx := f.args[0]
			sy := sx
			if len(f.args) > 1 {
				sy = f.args[1]
			}
			parts = append(parts, fmt.Sprintf("translate(%s,%s) scale(%s,%s) translate(%s,%s)",
				formatAnimNumber(ox), formatAnimNumber(oy),
				formatAnimNumber(sx), formatAnimNumber(sy),
				formatAnimNumber(-ox), formatAnimNumber(-oy)))
		case "translate":
			tx := f.args[0]
			ty := 0.0
			if len(f.args) > 1 {
				ty = f.args[1]
			}
			parts = append(parts, fmt.Sprintf("translate(%s,%s)", formatAnimNumber(tx), formatAnimNumber(ty)))
		case "skewx", "skewy":
			parts = append(parts, fmt.Sprintf("%s(%s)", f.name, formatAnimNumber(f.args[0])))
		case "matrix":
			parts = append(parts, "matrix("+strings.Join(numStrings(f.args), ",")+")")
		}
	}
	if len(parts) == 0 {
		return "", false
	}
	return strings.Join(parts, " "), true
}

func numStrings(v []float64) []string {
	out := make([]string, len(v))
	for i := range v {
		out[i] = formatAnimNumber(v[i])
	}
	return out
}

func setAnimProperty(n *svgAnimNode, name, value string) {
	switch name {
	case "transform":
		setAnimAttr(n, name, value)
		return
	}
	setAnimAttr(n, name, value)
	if style, ok := animAttr(*n, "style"); ok {
		decls := splitCSSDeclarations(style)
		var out []string
		replaced := false
		for _, d := range decls {
			k, _, ok := strings.Cut(d, ":")
			if ok && strings.TrimSpace(k) == name {
				out = append(out, name+":"+value)
				replaced = true
			} else {
				out = append(out, d)
			}
		}
		if !replaced {
			out = append(out, name+":"+value)
		}
		setAnimAttr(n, "style", strings.Join(out, ";"))
	}
}
