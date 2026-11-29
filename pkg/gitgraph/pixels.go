package gitgraph

// 本文件把逻辑坐标换算成绘制所需的像素点与曲线控制点，
// 对应原版 packages/ui/src/git-graph/layout.ts 的 buildEdgePath / pointToPixels。

// GraphStyle 是绘制参数（单位：DIP）。零值用默认值填充。
type GraphStyle struct {
	RowHeight   float32
	LaneGap     float32
	LanePadding float32
	TopPadding  float32
}

// DefaultGraphStyle 与原版一致的默认尺寸：行高 42、泳道间距 18、左右内边距 16、顶部 20。
func DefaultGraphStyle() GraphStyle {
	return GraphStyle{RowHeight: 42, LaneGap: 18, LanePadding: 16, TopPadding: 20}
}

func (s GraphStyle) normalized() GraphStyle {
	def := DefaultGraphStyle()
	if s.RowHeight <= 0 {
		s.RowHeight = def.RowHeight
	}
	if s.LaneGap <= 0 {
		s.LaneGap = def.LaneGap
	}
	if s.LanePadding <= 0 {
		s.LanePadding = def.LanePadding
	}
	if s.TopPadding <= 0 {
		s.TopPadding = def.TopPadding
	}
	return s
}

// X 返回某泳道列号的横坐标。
func (s GraphStyle) X(lane int) float32 {
	return s.LanePadding + float32(lane)*s.LaneGap
}

// Y 返回第 row 行的纵坐标（节点圆心的 y）。
func (s GraphStyle) Y(row int) float32 {
	return s.TopPadding + float32(row)*s.RowHeight
}

// Width 返回 laneCount 条泳道所需的绘制宽度。
func (s GraphStyle) Width(laneCount int) float32 {
	if laneCount < 1 {
		laneCount = 1
	}
	return s.LanePadding*2 + float32(laneCount-1)*s.LaneGap
}

// Height 返回 rows 行提交所需的内容高度。
func (s GraphStyle) Height(rows int) float32 {
	if rows <= 0 {
		return s.TopPadding + s.RowHeight
	}
	return s.TopPadding + float32(rows-1)*s.RowHeight + s.RowHeight/2
}

// PixelLine 是一条已换算到像素的线。
type PixelLine struct {
	// X1/Y1 是起点，X2/Y2 是终点。
	X1, Y1, X2, Y2 float32
	// CX1, CY1, CX2, CY2 是三次贝塞尔的两个控制点。
	// 同列（垂直段）时为一条直线，控制点与端点重合即可。
	CX1, CY1, CX2, CY2 float32
	// Lane 是配色槽位。
	Lane int
	// Related 是与这条线相关的提交哈希（自连线只有一个）。
	Related []string
}

// curveOffsetMin 是拐弯处控制点的最小纵向偏移，原版取 max(14, 跨度*0.38)。
const curveOffsetMin float32 = 14

// buildPixelLine 把一段逻辑线换算成像素线与控制点。
func buildPixelLine(line Line, style GraphStyle) PixelLine {
	x1, y1 := style.X(line.From.Lane), style.Y(line.From.Row)
	x2, y2 := style.X(line.To.Lane), style.Y(line.To.Row)

	px := PixelLine{
		X1: x1, Y1: y1, X2: x2, Y2: y2,
		Lane: line.Lane,
	}
	if line.SourceHash == line.TargetHash {
		px.Related = []string{line.SourceHash}
	} else {
		px.Related = []string{line.SourceHash, line.TargetHash}
	}

	if x1 == x2 {
		// 同列：直线，控制点退化为端点。
		px.CX1, px.CY1 = x1, y1
		px.CX2, px.CY2 = x2, y2
		return px
	}

	offset := curveOffsetMin
	if span := y2 - y1; span > 0 && span*0.38 > offset {
		offset = span * 0.38
	}

	if !line.LockedFirst {
		// 先垂直下探再拐向目标列。
		px.CX1, px.CY1 = x1, y2-offset
		px.CX2, px.CY2 = x2, y2-offset
		return px
	}
	// 先拐向目标列再垂直落下。
	px.CX1, px.CY1 = x1, y1+offset
	px.CX2, px.CY2 = x2, y1+offset
	return px
}

// Graph 是布局 + 像素换算的最终结果，表现层直接照着画。
type Graph struct {
	Style GraphStyle
	// Rows 与提交等长：每行的泳道列号。
	Rows []int
	// Lines 是全部线段（含像素坐标与控制点）。
	Lines []PixelLine
	// LaneCount 是泳道数，Width 据此算绘制宽度。
	LaneCount int
	// Width/Height 是绘制区域尺寸。
	Width, Height float32
}

// Build 计算布局并换算像素，一次给表现层全部所需数据。
func Build(commits []Commit) Graph {
	return BuildWithStyle(commits, DefaultGraphStyle())
}

// BuildWithStyle 用指定尺寸构建图谱。
func BuildWithStyle(commits []Commit, style GraphStyle) Graph {
	style = style.normalized()
	layout := Layout(commits)
	lines := make([]PixelLine, 0, len(layout.Lines))
	for _, line := range layout.Lines {
		lines = append(lines, buildPixelLine(line, style))
	}
	return Graph{
		Style:     style,
		Rows:      layout.Rows,
		Lines:     lines,
		LaneCount: layout.LaneCount,
		Width:     style.Width(layout.LaneCount),
		Height:    style.Height(len(commits)),
	}
}
