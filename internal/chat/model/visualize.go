package model

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// 本文件是「助手正文里的 ::visualize 指令 → 交互视图卡片」的纯逻辑层，
// 对齐原版 ZCode 的 gen-ui/domain/references.ts。
//
// 三种写法：
//  1. ::visualize{"path":"/abs/chart.html","title":"Chart","mode":"wide"}（新标准）
//  2. ::visualize{path="/abs/chart.html" title="Chart"}（历史兼容）
//  3. \uE200visualize\uE202{...}\uE201（更早的 Unicode 私用分隔符）
//
// 规则：
//   - 围栏代码块与行内代码里的示例不生效；
//   - 流式未完成时，完整指令也先显示 pending，未闭合前缀把尾部藏起来；
//   - 完成后解析失败显示 invalid，不把原文当正文；
//   - 路径必须是绝对路径、无 ..、最后一段是小写连字符 .html。
//
// 完全纯函数：不做 IO、不碰 UI，手机/Web 端可复用。

// VisualizePartKind 是正文拆分后的片段类型。
type VisualizePartKind int

const (
	// VisualizeText 是普通正文。
	VisualizeText VisualizePartKind = iota
	// VisualizeUI 是一个完整、合法的交互视图引用。
	VisualizeUI
	// VisualizePending 是流式中尚未完成的引用。
	VisualizePending
	// VisualizeInvalid 是完成后解析失败的引用。
	VisualizeInvalid
)

// VisualizeRef 是一个合法的 ::visualize 引用。
type VisualizeRef struct {
	Path  string
	Title string
	// Mode 目前只允许 "wide"；空串表示普通宽度。
	Mode string
	// Offset 是指令在正文里的字节起点，用于稳定 key。
	Offset int
}

// VisualizePart 是正文拆分后的一个片段。
type VisualizePart struct {
	Kind VisualizePartKind
	Text string
	Ref  VisualizeRef
}

const (
	visualizeName     = "visualize"
	visualizeStart    = '\uE200'
	visualizeSep      = '\uE202'
	visualizeEnd      = '\uE201'
	visualizeMaxPath  = 4096
	visualizeMaxTitle = 250
)

var visualizeFileNameRE = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*\.html$`)

// ProjectVisualizeReferences 把正文拆成 text / ui / pending / invalid 片段。
//
// completed 为 false 时（流式中）完整指令也返回 pending，避免半截页面反复挂载；
// 未闭合的指令前缀会把尾部藏起来，不让 `::visu` 之类的半截文本闪出来。
func ProjectVisualizeReferences(text string, completed bool) []VisualizePart {
	ranges := markdownCodeByteRanges(text)
	candidates := findVisualizeCandidates(text, ranges)

	var parts []VisualizePart
	cursor := 0
	for _, c := range candidates {
		if c.start < cursor {
			continue
		}
		if c.start > cursor {
			parts = append(parts, VisualizePart{Kind: VisualizeText, Text: text[cursor:c.start]})
		}
		cursor = c.end
		if !completed {
			parts = append(parts, VisualizePart{Kind: VisualizePending})
			continue
		}
		if c.unclosed {
			parts = append(parts, VisualizePart{Kind: VisualizeInvalid})
			continue
		}
		ref, ok := parseVisualizeRef(c.raw)
		if !ok {
			parts = append(parts, VisualizePart{Kind: VisualizeInvalid})
			continue
		}
		ref.Offset = c.start
		parts = append(parts, VisualizePart{Kind: VisualizeUI, Ref: ref})
	}

	tailEnd := len(text)
	if !completed {
		if start := findVisualizePrefixStart(text, ranges); start >= cursor {
			tailEnd = start
		}
	}
	if tailEnd > cursor {
		parts = append(parts, VisualizePart{Kind: VisualizeText, Text: text[cursor:tailEnd]})
	}
	return parts
}

// CollectVisualizeSourcePaths 返回正文里所有完整、合法的引用路径（去重）。
//
// 用于轮尾文件摘要与 HTML 预览卡片去重：同一个 HTML 已经作为交互视图展示，
// 不再重复出普通文件卡片。
func CollectVisualizeSourcePaths(text string) []string {
	parts := ProjectVisualizeReferences(text, true)
	seen := make(map[string]bool, len(parts))
	var out []string
	for _, p := range parts {
		if p.Kind != VisualizeUI {
			continue
		}
		norm := normalizeVisualizePath(p.Ref.Path)
		if seen[norm] {
			continue
		}
		seen[norm] = true
		out = append(out, p.Ref.Path)
	}
	return out
}

// MatchesVisualizeSourcePath 判断 path 是否命中引用集合（Windows 分隔符归一化）。
func MatchesVisualizeSourcePath(path string, sources []string) bool {
	norm := normalizeVisualizePath(path)
	for _, s := range sources {
		if normalizeVisualizePath(s) == norm {
			return true
		}
	}
	return false
}

func normalizeVisualizePath(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	for strings.Contains(p, "//") {
		p = strings.ReplaceAll(p, "//", "/")
	}
	return p
}

type visualizeCandidate struct {
	start, end int
	raw        string
	unclosed   bool
}

// findVisualizeCandidates 找 ASCII 与 Unicode 两种指令。
func findVisualizeCandidates(text string, ranges [][2]int) []visualizeCandidate {
	var out []visualizeCandidate

	// ASCII：1–3 个冒号 + visualize + 可选空白 + {...}
	for i := 0; i < len(text); i++ {
		if text[i] != ':' {
			continue
		}
		j := i
		for j < len(text) && text[j] == ':' {
			j++
		}
		if colons := j - i; colons < 1 || colons > 3 {
			i = j - 1
			continue
		}
		if !strings.HasPrefix(text[j:], visualizeName) {
			i = j - 1
			continue
		}
		nameEnd := j + len(visualizeName)
		if nameEnd < len(text) && isWordByte(text[nameEnd]) {
			i = nameEnd - 1
			continue
		}
		k := nameEnd
		for k < len(text) && (text[k] == ' ' || text[k] == '\t') {
			k++
		}
		if k >= len(text) {
			// 文本结束：可能是流式中的未完成指令。
			if !inByteRanges(i, ranges) {
				out = append(out, visualizeCandidate{start: i, end: len(text), unclosed: true})
			}
			i = nameEnd - 1
			continue
		}
		if text[k] != '{' {
			// 后面是普通正文（如 "use ::visualize to render"），不是指令。
			i = nameEnd - 1
			continue
		}
		end := findJSONObjectEnd(text, k)
		if end < 0 {
			if !inByteRanges(i, ranges) {
				out = append(out, visualizeCandidate{start: i, end: len(text), unclosed: true})
			}
			i = nameEnd - 1
			continue
		}
		if inByteRanges(i, ranges) {
			i = end
			continue
		}
		out = append(out, visualizeCandidate{start: i, end: end + 1, raw: text[k+1 : end]})
		i = end
	}

	// Unicode：\uE200visualize\uE202{...}\uE201
	prefix := string(visualizeStart) + visualizeName + string(visualizeSep)
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		if r != visualizeStart {
			i += size
			continue
		}
		if !strings.HasPrefix(text[i:], prefix) {
			i += size
			continue
		}
		contentStart := i + len(prefix)
		rel := strings.IndexRune(text[contentStart:], visualizeEnd)
		if rel < 0 {
			if !inByteRanges(i, ranges) {
				out = append(out, visualizeCandidate{start: i, end: len(text), unclosed: true})
			}
			break
		}
		endPos := contentStart + rel
		if !inByteRanges(i, ranges) {
			out = append(out, visualizeCandidate{
				start: i,
				end:   endPos + len(string(visualizeEnd)),
				raw:   text[contentStart:endPos],
			})
		}
		i = endPos + len(string(visualizeEnd))
	}

	sort.Slice(out, func(a, b int) bool { return out[a].start < out[b].start })
	return out
}

// findJSONObjectEnd 从 open（指向 '{'）开始找配对的 '}'，跳过 JSON 字符串。
func findJSONObjectEnd(text string, open int) int {
	depth := 0
	inString := false
	escaped := false
	for i := open; i < len(text); i++ {
		c := text[i]
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
				continue
			}
			if c == '"' {
				inString = false
			}
			continue
		}
		switch c {
		case '"':
			inString = true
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

// findVisualizePrefixStart 找流式中未完成的指令前缀（如 `::visu`、`\uE200vis`）。
func findVisualizePrefixStart(text string, ranges [][2]int) int {
	best := -1
	for i := 0; i < len(text); i++ {
		if text[i] != ':' {
			continue
		}
		j := i
		for j < len(text) && text[j] == ':' {
			j++
		}
		if colons := j - i; colons < 1 || colons > 3 {
			continue
		}
		rest := text[j:]
		if len(rest) > len(visualizeName) {
			rest = rest[:len(visualizeName)]
		}
		if rest != "" && strings.HasPrefix(visualizeName, rest) && !inByteRanges(i, ranges) {
			best = i
		}
	}
	if idx := strings.LastIndex(text, string(visualizeStart)); idx >= 0 && !inByteRanges(idx, ranges) {
		rest := text[idx+len(string(visualizeStart)):]
		if len(rest) <= len(visualizeName) && strings.HasPrefix(visualizeName, rest) {
			best = max(best, idx)
		}
	}
	return best
}

func inByteRanges(pos int, ranges [][2]int) bool {
	for _, r := range ranges {
		if pos >= r[0] && pos < r[1] {
			return true
		}
	}
	return false
}

func isWordByte(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// markdownCodeByteRanges 把 codeRanges 的 rune 区间换算成字节区间。
func markdownCodeByteRanges(text string) [][2]int {
	runes := []rune(text)
	ranges := codeRanges(runes)
	byteAt := make([]int, len(runes)+1)
	off := 0
	for i, r := range runes {
		byteAt[i] = off
		off += len(string(r))
	}
	byteAt[len(runes)] = off
	out := make([][2]int, 0, len(ranges))
	for _, r := range ranges {
		out = append(out, [2]int{byteAt[r[0]], byteAt[r[1]]})
	}
	return out
}

// parseVisualizeRef 解析 {...} 里的内容：JSON 或 key=value。
func parseVisualizeRef(raw string) (VisualizeRef, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return VisualizeRef{}, false
	}
	// Unicode 形式把整个 JSON 对象放在分隔符里；ASCII 形式只取花括号内部。
	// 两种都归一成「花括号内部」再解析。
	if strings.HasPrefix(raw, "{") && strings.HasSuffix(raw, "}") {
		raw = strings.TrimSpace(raw[1 : len(raw)-1])
	}
	if strings.HasPrefix(raw, `"`) {
		var obj struct {
			Path  string `json:"path"`
			Title string `json:"title"`
			Mode  string `json:"mode"`
		}
		dec := json.NewDecoder(strings.NewReader("{" + raw + "}"))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&obj); err != nil {
			return VisualizeRef{}, false
		}
		return validateVisualizeRef(obj.Path, obj.Title, obj.Mode)
	}
	params, ok := parseVisualizeParams(raw)
	if !ok {
		return VisualizeRef{}, false
	}
	return validateVisualizeRef(params["path"], params["title"], params["mode"])
}

// parseVisualizeParams 解析 key=value 形式；支持单/双引号与无引号值。
func parseVisualizeParams(raw string) (map[string]string, bool) {
	out := make(map[string]string, 3)
	i := 0
	for i < len(raw) {
		for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\n' || raw[i] == '\r' || raw[i] == ',') {
			i++
		}
		if i >= len(raw) {
			break
		}
		start := i
		for i < len(raw) && raw[i] != '=' && raw[i] != ' ' && raw[i] != '\t' && raw[i] != '\n' && raw[i] != '\r' && raw[i] != ',' {
			i++
		}
		key := strings.TrimSpace(raw[start:i])
		if key == "" {
			return nil, false
		}
		for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t') {
			i++
		}
		if i >= len(raw) || raw[i] != '=' {
			return nil, false
		}
		i++
		for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t') {
			i++
		}
		var value string
		if i < len(raw) && (raw[i] == '"' || raw[i] == '\'') {
			quote := raw[i]
			i++
			var sb strings.Builder
			for i < len(raw) {
				if raw[i] == '\\' && i+1 < len(raw) {
					sb.WriteByte(raw[i+1])
					i += 2
					continue
				}
				if raw[i] == quote {
					i++
					break
				}
				sb.WriteByte(raw[i])
				i++
			}
			value = sb.String()
		} else {
			start := i
			for i < len(raw) && raw[i] != ' ' && raw[i] != '\t' && raw[i] != '\n' && raw[i] != '\r' && raw[i] != ',' {
				i++
			}
			value = raw[start:i]
		}
		switch key {
		case "path", "title", "mode":
			out[key] = value
		default:
			return nil, false
		}
	}
	return out, true
}

func validateVisualizeRef(path, title, mode string) (VisualizeRef, bool) {
	path = strings.TrimSpace(path)
	if !validVisualizePath(path) {
		return VisualizeRef{}, false
	}
	if utf8.RuneCountInString(title) > visualizeMaxTitle {
		return VisualizeRef{}, false
	}
	if mode != "" && mode != "wide" {
		return VisualizeRef{}, false
	}
	return VisualizeRef{Path: path, Title: title, Mode: mode}, true
}

func validVisualizePath(path string) bool {
	if path == "" || len(path) > visualizeMaxPath {
		return false
	}
	if strings.ContainsAny(path, "\x00\r\n") {
		return false
	}
	if strings.HasSuffix(path, "/") || strings.HasSuffix(path, "\\") {
		return false
	}
	if !isAbsoluteVisualizePath(path) {
		return false
	}
	segments := strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' })
	if len(segments) == 0 {
		return false
	}
	for _, seg := range segments {
		if seg == ".." {
			return false
		}
	}
	return visualizeFileNameRE.MatchString(segments[len(segments)-1])
}

func isAbsoluteVisualizePath(path string) bool {
	if strings.HasPrefix(path, "/") || strings.HasPrefix(path, `\\`) {
		return true
	}
	if len(path) >= 3 && isASCIIAlpha(path[0]) && path[1] == ':' && (path[2] == '/' || path[2] == '\\') {
		return true
	}
	return false
}

func isASCIIAlpha(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}
