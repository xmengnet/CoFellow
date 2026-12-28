package tui

import "strings"

// Component 是一个可渲染单元。
//
// 与桌面端 MyGo 的即时模式不同，这里是**保留模式**：每个组件持有自己的
// 状态，渲染器每帧向它要「给定宽度下的行」。这样差量渲染才有的可比较——
// 只要组件没变，它返回的行就是同一份字符串。
//
// 接口只有两个方法，是刻意的：PiG 的组件接口也只有这两个。
// 组件越简单，越容易保证「状态没变 → 输出没变」这个差量渲染的前提。
type Component interface {
	// Render 返回该组件在给定宽度下占用的行。
	Render(width int) []string
	// Invalidate 标记下一帧需要重绘（内容变了）。
	Invalidate()
}

// Text 是一段静态文本，按宽度自动换行。
type Text struct {
	Content string
	// Style 是套在整段文本外面的 SGR 序列（可为空）。
	Style string
	cache []string
	dirty bool
}

// NewText 创建静态文本组件。
func NewText(content string) *Text {
	return &Text{Content: content, dirty: true}
}

// Render 实现 Component。
func (t *Text) Render(width int) []string {
	if !t.dirty && t.cache != nil {
		return t.cache
	}
	lines := Wrap(t.Content, width)
	if t.Style != "" {
		for i, line := range lines {
			lines[i] = MergeStyle(t.Style, line)
		}
	}
	t.cache = lines
	t.dirty = false
	return lines
}

// Invalidate 实现 Component。
func (t *Text) Invalidate() { t.dirty = true }

// Container 把多个组件竖排。
//
// 只做垂直堆叠：终端里横向分栏（sidebar）留到 M3，
// M1 的对话流本来就是单列。
type Container struct {
	children []Component
	cache    []string
	dirty    bool
}

// NewContainer 创建竖排容器。
func NewContainer(children ...Component) *Container {
	return &Container{children: children, dirty: true}
}

// Add 追加一个子组件。
func (c *Container) Add(child Component) {
	c.children = append(c.children, child)
	c.dirty = true
}

// Remove 移除一个子组件。
func (c *Container) Remove(target Component) {
	for i, child := range c.children {
		if child == target {
			c.children = append(c.children[:i], c.children[i+1:]...)
			c.dirty = true
			return
		}
	}
}

// Children 返回子组件（只读快照）。
func (c *Container) Children() []Component {
	out := make([]Component, len(c.children))
	copy(out, c.children)
	return out
}

// Render 实现 Component。
func (c *Container) Render(width int) []string {
	if !c.dirty && c.cache != nil {
		return c.cache
	}
	var lines []string
	for _, child := range c.children {
		childLines := child.Render(width)
		if len(childLines) == 0 {
			continue
		}
		lines = append(lines, childLines...)
	}
	c.cache = lines
	c.dirty = false
	return lines
}

// MarkDirty 只把容器本身标脏，不动子组件。
//
// 用途：子组件自己已经标脏（流式追加、工具卡结算），容器只需要重新拼一次。
// 不能用 Invalidate：那会把所有子组件的缓存都丢掉，长对话里每来一个
// token 就全量重渲染一次。
func (c *Container) MarkDirty() { c.dirty = true }

// Invalidate 实现 Component。
func (c *Container) Invalidate() {
	c.dirty = true
	for _, child := range c.children {
		child.Invalidate()
	}
}

// LockedLines 是可变行的组件基类：内容变化时才标脏。
//
// 流式输出（每来一个 token 追加一段）用它：只有真的追加了才重绘，
// 否则每帧都会触发一次全量 diff。
type StreamingText struct {
	builder strings.Builder
	style   string
	cache   []string
	dirty   bool
}

// NewStreamingText 创建流式文本组件。
func NewStreamingText(style string) *StreamingText {
	return &StreamingText{style: style, dirty: true}
}

// Append 追加一段文本并把组件标脏。
func (s *StreamingText) Append(chunk string) {
	if chunk == "" {
		return
	}
	s.builder.WriteString(chunk)
	s.dirty = true
}

// Text 返回已累积的全部文本。
func (s *StreamingText) Text() string { return s.builder.String() }

// Len 返回已累积的字节数（用于判断是否为空）。
func (s *StreamingText) Len() int { return s.builder.Len() }

// Render 实现 Component。
//
// 流式正文按 Markdown 渲染：助手回复绝大多数是 Markdown，
// 纯文本输出会让代码块与标题糊成一片。
//
// 代价是每来一段增量就要重新解析整段文本。实测长回复（几千行）
// 的解析开销远低于终端写出的开销，不值得为了省这点 CPU 引入
// 「按行增量解析」的复杂度（那样还要处理围栏跨增量闭合）。
func (s *StreamingText) Render(width int) []string {
	if !s.dirty && s.cache != nil {
		return s.cache
	}
	raw := s.builder.String()
	if raw == "" {
		s.cache = nil
		s.dirty = false
		return nil
	}
	lines := RenderMarkdown(raw, width, DefaultMarkdownStyle())
	if s.style != "" {
		for i := range lines {
			lines[i] = MergeStyle(s.style, lines[i])
		}
	}
	s.cache = lines
	s.dirty = false
	return lines
}

// Invalidate 实现 Component。
func (s *StreamingText) Invalidate() { s.dirty = true }
