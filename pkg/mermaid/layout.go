package mermaid

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode"
)

// Point 二维几何点
type Point struct {
	X float64
	Y float64
}

// LayoutNode 布局后的节点几何信息
type LayoutNode struct {
	Node      *Node
	X         float64 // 中心点 X
	Y         float64 // 中心点 Y
	Width     float64
	Height    float64
	Layer     int
	IsDummy   bool // 跨层长边的虚节点
	DummyEdge *LayoutEdge
}

// LayoutEdge 布局后的连线几何信息
type LayoutEdge struct {
	Edge        *Edge
	Points      []Point // 路径控制点序列
	LabelPoint  Point   // 连线文本中心点
	LabelWidth  float64
	LabelHeight float64
	IsReversed  bool // 是否是环路回退边
	DummyNodes  []*LayoutNode
}

// SubgraphLayout 布局后的子图几何信息
type SubgraphLayout struct {
	Subgraph *Subgraph
	X        float64 // 左上角 X
	Y        float64 // 左上角 Y
	Width    float64
	Height   float64
}

// LayoutResult 完整图的排版结果
type LayoutResult struct {
	Direction Direction
	Title     string
	Nodes     []*LayoutNode
	Edges     []*LayoutEdge
	Subgraphs []*SubgraphLayout
	Classes   map[string]*ClassDef
	MinX      float64
	MinY      float64
	Width     float64 // 图总宽
	Height    float64 // 图总高
}

// LayoutConfig 排版参数配置
type LayoutConfig struct {
	NodePaddingX float64
	NodePaddingY float64
	NodeSpacing  float64 // 同层节点间距
	LayerSpacing float64 // 层间距
	FontSize     float64
	Title        string // 图表标题（来自 Frontmatter 或 title 指令）
}

func DefaultLayoutConfig() LayoutConfig {
	return LayoutConfig{
		NodePaddingX: 14,
		NodePaddingY: 8,
		NodeSpacing:  26,
		LayerSpacing: 38,
		FontSize:     13,
	}
}

// Layout 执行流程图布局排版
func Layout(g *Graph, cfg LayoutConfig) *LayoutResult {
	if len(g.Nodes) == 0 {
		return &LayoutResult{Direction: g.Direction}
	}

	// 1. 初始化几何节点并计算大小
	layoutNodes := make(map[string]*LayoutNode)
	for _, id := range g.NodeOrder {
		n := g.Nodes[id]
		w, h := measureNodeSize(n, cfg)
		layoutNodes[id] = &LayoutNode{
			Node:   n,
			Width:  w,
			Height: h,
		}
	}

	// 2. 拓扑去环（标记回环边）
	adj := make(map[string][]string)
	for _, e := range g.Edges {
		adj[e.From] = append(adj[e.From], e.To)
	}
	reversedEdges := detectCycles(g.NodeOrder, adj)

	// 3. 分层（Ranking / Layer Assignment）复用 layoutNodes 实例，保留几何尺寸
	layers := assignLayers(g, layoutNodes, reversedEdges)
	for layerIdx, layerNodes := range layers {
		for _, n := range layerNodes {
			n.Layer = layerIdx
		}
	}

	// 4. 为跨层长边插入虚拟通道节点（Dummy Nodes），防止跨层连线挤压或穿越邻近列
	var layoutEdges []*LayoutEdge
	virtualAdj := make(map[string][]string)
	virtualRevAdj := make(map[string][]string)
	for _, e := range g.Edges {
		if reversedEdges[edgeKey(e.From, e.To)] {
			continue
		}
		virtualAdj[e.From] = append(virtualAdj[e.From], e.To)
		virtualRevAdj[e.To] = append(virtualRevAdj[e.To], e.From)
	}

	dummyCount := 0
	for _, e := range g.Edges {
		isRev := reversedEdges[edgeKey(e.From, e.To)]
		u := layoutNodes[e.From]
		v := layoutNodes[e.To]
		if u == nil || v == nil {
			continue
		}

		le := &LayoutEdge{
			Edge:       e,
			IsReversed: isRev,
		}
		if e.Label != "" {
			le.LabelWidth = estimateTextWidth(e.Label, cfg.FontSize*0.85) + 12
			le.LabelHeight = cfg.FontSize + 6
		}

		span := v.Layer - u.Layer
		if !isRev && span > 1 {
			// 在中间每层插入虚拟通道节点，宽度继承起始节点
			prevID := u.Node.ID
			for l := u.Layer + 1; l < v.Layer; l++ {
				dummyCount++
				dummyID := fmt.Sprintf("__dummy_%s_%s_%d", e.From, e.To, l)
				dummyLN := &LayoutNode{
					Node:      &Node{ID: dummyID},
					Layer:     l,
					Width:     u.Width,
					Height:    10,
					IsDummy:   true,
					DummyEdge: le,
				}
				layers[l] = append(layers[l], dummyLN)
				layoutNodes[dummyID] = dummyLN
				le.DummyNodes = append(le.DummyNodes, dummyLN)

				virtualAdj[prevID] = append(virtualAdj[prevID], dummyID)
				virtualRevAdj[dummyID] = append(virtualRevAdj[dummyID], prevID)
				prevID = dummyID
			}
			virtualAdj[prevID] = append(virtualAdj[prevID], v.Node.ID)
			virtualRevAdj[v.Node.ID] = append(virtualRevAdj[v.Node.ID], prevID)
		}

		layoutEdges = append(layoutEdges, le)
	}

	// 5. 重心启发式层内排序（Crossing Reduction，使用包含虚拟通道的拓扑）
	orderLayersWithVirtual(layers, virtualAdj, virtualRevAdj)

	// 5.1 同一子图（复合状态/分组）的节点在层内聚拢，避免外部节点落进容器范围
	orderLayersByCluster(layers, g.Subgraphs)

	// 6. 坐标分配（Coordinate Assignment）
	dir := g.Direction
	if dir == "" {
		dir = DirectionTD
	}
	assignCoordinates(layers, dir, g.Subgraphs, layoutNodes, cfg)

	// 6.1 虚拟通道节点强制列对齐（消除跨层连线锯齿折线，拉直长通道）
	alignDummyChains(layoutEdges, layoutNodes, layers, cfg, dir)

	// 7. 连线几何点生成（Edge Routing）
	for _, le := range layoutEdges {
		routeEdge(le, layoutNodes, dir)
	}
	// 7.1 同一侧的多条连线分散锚点，避免箭头/基数记号重叠
	spreadEdgeEndpoints(layoutEdges, layoutNodes, dir)

	// 8. 计算子图几何范围 (Subgraphs)
	var subgraphLayouts []*SubgraphLayout
	for _, sg := range g.Subgraphs {
		minX, minY := math.MaxFloat64, math.MaxFloat64
		maxX, maxY := -math.MaxFloat64, -math.MaxFloat64
		count := 0
		for _, nid := range sg.NodeIDs {
			ln := layoutNodes[nid]
			if ln == nil || ln.IsDummy {
				continue
			}
			count++
			left := ln.X - ln.Width/2
			right := ln.X + ln.Width/2
			top := ln.Y - ln.Height/2
			bottom := ln.Y + ln.Height/2
			if left < minX {
				minX = left
			}
			if right > maxX {
				maxX = right
			}
			if top < minY {
				minY = top
			}
			if bottom > maxY {
				maxY = bottom
			}
		}

		if count > 0 {
			padX := 14.0
			padTop := 22.0
			if sg.Label != "" {
				padTop = 32.0 // 给容器标题留出更多空间，避免压住首层节点
			}
			padBottom := 12.0
			subgraphLayouts = append(subgraphLayouts, &SubgraphLayout{
				Subgraph: sg,
				X:        minX - padX,
				Y:        minY - padTop,
				Width:    (maxX - minX) + padX*2,
				Height:   (maxY - minY) + padTop + padBottom,
			})
		}
	}

	// 9. 计算图的全局边界（包含节点、连线、连线文字背景、子图容器）
	minX, minY := math.MaxFloat64, math.MaxFloat64
	maxX, maxY := -math.MaxFloat64, -math.MaxFloat64

	var nodeList []*LayoutNode
	for _, l := range layers {
		for _, n := range l {
			if !n.IsDummy {
				nodeList = append(nodeList, n)
			}
			left := n.X - n.Width/2
			right := n.X + n.Width/2
			top := n.Y - n.Height/2
			bottom := n.Y + n.Height/2
			if left < minX {
				minX = left
			}
			if right > maxX {
				maxX = right
			}
			if top < minY {
				minY = top
			}
			if bottom > maxY {
				maxY = bottom
			}
		}
	}

	for _, le := range layoutEdges {
		for _, pt := range le.Points {
			if pt.X < minX {
				minX = pt.X
			}
			if pt.X > maxX {
				maxX = pt.X
			}
			if pt.Y < minY {
				minY = pt.Y
			}
			if pt.Y > maxY {
				maxY = pt.Y
			}
		}
		if le.Edge.Label != "" && le.LabelWidth > 0 {
			left := le.LabelPoint.X - le.LabelWidth/2
			right := le.LabelPoint.X + le.LabelWidth/2
			top := le.LabelPoint.Y - le.LabelHeight/2
			bottom := le.LabelPoint.Y + le.LabelHeight/2
			if left < minX {
				minX = left
			}
			if right > maxX {
				maxX = right
			}
			if top < minY {
				minY = top
			}
			if bottom > maxY {
				maxY = bottom
			}
		}
	}

	for _, sgl := range subgraphLayouts {
		if sgl.X < minX {
			minX = sgl.X
		}
		if sgl.X+sgl.Width > maxX {
			maxX = sgl.X + sgl.Width
		}
		if sgl.Y < minY {
			minY = sgl.Y
		}
		if sgl.Y+sgl.Height > maxY {
			maxY = sgl.Y + sgl.Height
		}
	}

	// 增加四周外边距；有标题时在顶部再预留一行
	pad := 20.0
	minX -= pad
	minY -= pad
	maxX += pad
	maxY += pad
	if strings.TrimSpace(cfg.Title) != "" {
		minY -= cfg.FontSize*1.1 + 14
	}

	totalW := math.Max(100, maxX-minX)
	totalH := math.Max(50, maxY-minY)
	if strings.TrimSpace(cfg.Title) != "" {
		titleW := estimateTextWidth(cfg.Title, cfg.FontSize*1.1) + 40
		if titleW > totalW {
			totalW = titleW
		}
	}

	return &LayoutResult{
		Direction: dir,
		Title:     cfg.Title,
		Nodes:     nodeList,
		Edges:     layoutEdges,
		Subgraphs: subgraphLayouts,
		Classes:   g.Classes,
		MinX:      minX,
		MinY:      minY,
		Width:     totalW,
		Height:    totalH,
	}
}

// measureNodeSize 测量并估算节点大小
func measureNodeSize(n *Node, cfg LayoutConfig) (float64, float64) {
	if n.Width > 0 && n.Height > 0 {
		return n.Width, n.Height
	}
	lines := strings.Split(n.Label, "\n")
	maxLineLen := 0.0
	for _, l := range lines {
		w := estimateTextWidth(l, cfg.FontSize)
		if w > maxLineLen {
			maxLineLen = w
		}
	}
	lineCount := float64(len(lines))
	if lineCount < 1 {
		lineCount = 1
	}

	textH := lineCount * (cfg.FontSize * 1.35)
	w := math.Max(64, maxLineLen+cfg.NodePaddingX*2)
	h := math.Max(36, textH+cfg.NodePaddingY*2)

	switch n.Shape {
	case ShapeDiamond:
		w = math.Max(w*1.15, 60)
		h = math.Max(h*1.15, 40)
	case ShapeCircle:
		dia := math.Sqrt(w*w+h*h) * 0.72
		dia = math.Max(dia, 42)
		w = dia
		h = dia
	case ShapeStadium:
		w += h * 0.25
	case ShapeSubroutine:
		w += 12
	case ShapeCylinder:
		h += 8
	case ShapeDoubleCircle:
		dia := math.Sqrt(w*w+h*h) * 0.78
		dia = math.Max(dia, 46)
		w = dia
		h = dia
	case ShapeParallelogram, ShapeParallelogramAlt, ShapeTrapezoid, ShapeTrapezoidAlt:
		w += 22
	case ShapeAsymmetric:
		w += 20
	}

	return w, h
}

// estimateTextWidth 估算文字宽度（考虑中英文混排）
func estimateTextWidth(s string, fontSize float64) float64 {
	var total float64
	for _, r := range s {
		if r > unicode.MaxLatin1 {
			total += fontSize * 1.05 // 宽字符/中文
		} else {
			total += fontSize * 0.58 // 窄字符/英文数字
		}
	}
	return total
}

func edgeKey(u, v string) string {
	return u + "->" + v
}

// detectCycles DFS 检测图中的后向边以消除环路
func detectCycles(nodeOrder []string, adj map[string][]string) map[string]bool {
	visited := make(map[string]bool)
	inStack := make(map[string]bool)
	reversed := make(map[string]bool)

	var dfs func(u string)
	dfs = func(u string) {
		visited[u] = true
		inStack[u] = true

		for _, v := range adj[u] {
			if inStack[v] {
				reversed[edgeKey(u, v)] = true
			} else if !visited[v] {
				dfs(v)
			}
		}

		inStack[u] = false
	}

	for _, id := range nodeOrder {
		if !visited[id] {
			dfs(id)
		}
	}
	return reversed
}

// assignLayers 最长路径算法分配节点层级，直接填充已有的 LayoutNode 实例
func assignLayers(g *Graph, layoutNodes map[string]*LayoutNode, reversed map[string]bool) [][]*LayoutNode {
	nodeLayer := make(map[string]int)
	inDegree := make(map[string]int)
	forwardAdj := make(map[string][]string)

	for _, id := range g.NodeOrder {
		inDegree[id] = 0
	}

	for _, e := range g.Edges {
		if reversed[edgeKey(e.From, e.To)] {
			continue
		}
		forwardAdj[e.From] = append(forwardAdj[e.From], e.To)
		inDegree[e.To]++
	}

	// 拓扑队列
	queue := make([]string, 0)
	for _, id := range g.NodeOrder {
		if inDegree[id] == 0 {
			queue = append(queue, id)
			nodeLayer[id] = 0
		}
	}

	for len(queue) > 0 {
		u := queue[0]
		queue = queue[1:]
		uLayer := nodeLayer[u]

		for _, v := range forwardAdj[u] {
			if uLayer+1 > nodeLayer[v] {
				nodeLayer[v] = uLayer + 1
			}
			inDegree[v]--
			if inDegree[v] == 0 {
				queue = append(queue, v)
			}
		}
	}

	// 容错：若存在未入队列的孤立节点，置为首层
	for _, id := range g.NodeOrder {
		if _, ok := nodeLayer[id]; !ok {
			nodeLayer[id] = 0
		}
	}

	maxLayer := 0
	for _, l := range nodeLayer {
		if l > maxLayer {
			maxLayer = l
		}
	}

	layers := make([][]*LayoutNode, maxLayer+1)
	for _, id := range g.NodeOrder {
		l := nodeLayer[id]
		ln := layoutNodes[id]
		ln.Layer = l
		layers[l] = append(layers[l], ln)
	}

	return layers
}

// orderLayersWithVirtual 使用重心启发式减少连线交叉（含虚拟通道节点）
func orderLayersWithVirtual(layers [][]*LayoutNode, adj map[string][]string, revAdj map[string][]string) {
	if len(layers) <= 1 {
		return
	}

	// 迭代重心扫描
	for iter := 0; iter < 4; iter++ {
		// 从上至下扫描
		for l := 1; l < len(layers); l++ {
			posMap := make(map[string]float64)
			for idx, n := range layers[l-1] {
				if n.Node != nil {
					posMap[n.Node.ID] = float64(idx)
				}
			}

			sort.SliceStable(layers[l], func(i, j int) bool {
				b1 := getBarycenter(layers[l][i], revAdj, posMap)
				b2 := getBarycenter(layers[l][j], revAdj, posMap)
				return b1 < b2
			})
		}

		// 从下至上扫描
		for l := len(layers) - 2; l >= 0; l-- {
			posMap := make(map[string]float64)
			for idx, n := range layers[l+1] {
				if n.Node != nil {
					posMap[n.Node.ID] = float64(idx)
				}
			}

			sort.SliceStable(layers[l], func(i, j int) bool {
				b1 := getBarycenter(layers[l][i], adj, posMap)
				b2 := getBarycenter(layers[l][j], adj, posMap)
				return b1 < b2
			})
		}
	}
}

// orderLayersByCluster 让同一子图内的节点在每层相邻排列。
func orderLayersByCluster(layers [][]*LayoutNode, subgraphs []*Subgraph) {
	if len(subgraphs) == 0 {
		return
	}
	clusterOf := make(map[string]string)
	depthOf := make(map[string]int)
	for _, sg := range subgraphs {
		for _, id := range sg.NodeIDs {
			if sg.Depth >= depthOf[id] {
				clusterOf[id] = sg.ID
				depthOf[id] = sg.Depth
			}
		}
	}

	sum := make(map[string]float64)
	count := make(map[string]int)
	for _, layer := range layers {
		for idx, n := range layer {
			if n.Node == nil {
				continue
			}
			c := clusterOf[n.Node.ID]
			sum[c] += float64(idx)
			count[c]++
		}
	}
	rank := make(map[string]float64, len(sum))
	for c, v := range sum {
		rank[c] = v / float64(count[c])
	}

	for _, layer := range layers {
		sort.SliceStable(layer, func(i, j int) bool {
			if layer[i].Node == nil || layer[j].Node == nil {
				return false
			}
			ci := clusterOf[layer[i].Node.ID]
			cj := clusterOf[layer[j].Node.ID]
			if ci == cj {
				return false
			}
			return rank[ci] < rank[cj]
		})
	}
}

func getBarycenter(n *LayoutNode, neighbors map[string][]string, posMap map[string]float64) float64 {
	if n.Node == nil {
		return 0
	}
	nb := neighbors[n.Node.ID]
	if len(nb) == 0 {
		return 0
	}
	sum := 0.0
	count := 0
	for _, id := range nb {
		if pos, ok := posMap[id]; ok {
			sum += pos
			count++
		}
	}
	if count == 0 {
		return 0
	}
	return sum / float64(count)
}

// assignCoordinates 计算物理坐标与图的几何分布
func assignCoordinates(layers [][]*LayoutNode, dir Direction, subgraphs []*Subgraph, layoutNodes map[string]*LayoutNode, cfg LayoutConfig) {
	isHoriz := dir == DirectionLR || dir == DirectionRL
	startOffset := 24.0

	// 查找是否有子图在某一层首次出现，给予适度额外纵向间隙，错开分支连线标签与子图标题
	subgraphEntryLayers := make(map[int]bool)
	for _, sg := range subgraphs {
		minL := 999
		for _, nid := range sg.NodeIDs {
			if ln := layoutNodes[nid]; ln != nil && ln.Layer < minL {
				minL = ln.Layer
			}
		}
		if minL > 0 && minL < 999 {
			subgraphEntryLayers[minL] = true
		}
	}

	// 计算每层的厚度与交叉轴宽度
	type layerDim struct {
		thickness float64
		breadth   float64
	}
	dims := make([]layerDim, len(layers))
	maxBreadth := 0.0

	for lIdx, l := range layers {
		maxThick := 0.0
		totalBreadth := 0.0
		for _, n := range l {
			if isHoriz {
				if n.Width > maxThick {
					maxThick = n.Width
				}
				totalBreadth += n.Height
			} else {
				if n.Height > maxThick {
					maxThick = n.Height
				}
				totalBreadth += n.Width
			}
		}
		if len(l) > 1 {
			totalBreadth += float64(len(l)-1) * cfg.NodeSpacing
		}
		dims[lIdx] = layerDim{thickness: maxThick, breadth: totalBreadth}
		if totalBreadth > maxBreadth {
			maxBreadth = totalBreadth
		}
	}

	currentMain := startOffset
	for lIdx, l := range layers {
		if subgraphEntryLayers[lIdx] {
			currentMain += 14.0 // 子图入口增加适度间隙，错开分支连线标签与子图标题
		}
		thick := dims[lIdx].thickness
		breadth := dims[lIdx].breadth
		// 居中对齐
		crossStart := startOffset + (maxBreadth-breadth)/2
		currentCross := crossStart

		for _, n := range l {
			if isHoriz {
				n.X = currentMain + n.Width/2
				n.Y = currentCross + n.Height/2
				currentCross += n.Height + cfg.NodeSpacing
			} else {
				n.X = currentCross + n.Width/2
				n.Y = currentMain + n.Height/2
				currentCross += n.Width + cfg.NodeSpacing
			}
		}
		currentMain += thick + cfg.LayerSpacing
	}
}

// spreadEdgeEndpoints 将同一节点同一侧的多条连线在节点边缘上均匀分散。
func spreadEdgeEndpoints(edges []*LayoutEdge, nodes map[string]*LayoutNode, dir Direction) {
	isHoriz := dir == DirectionLR || dir == DirectionRL
	type groupKey struct {
		node string
		side int // 0 = 起点，1 = 终点
	}
	type entry struct {
		le    *LayoutEdge
		other float64
	}
	groups := make(map[groupKey][]entry)
	for _, le := range edges {
		if le.IsReversed || len(le.DummyNodes) > 0 || len(le.Points) != 4 {
			continue
		}
		from := nodes[le.Edge.From]
		to := nodes[le.Edge.To]
		if from == nil || to == nil {
			continue
		}
		if isHoriz {
			groups[groupKey{le.Edge.From, 0}] = append(groups[groupKey{le.Edge.From, 0}], entry{le, to.Y})
			groups[groupKey{le.Edge.To, 1}] = append(groups[groupKey{le.Edge.To, 1}], entry{le, from.Y})
		} else {
			groups[groupKey{le.Edge.From, 0}] = append(groups[groupKey{le.Edge.From, 0}], entry{le, to.X})
			groups[groupKey{le.Edge.To, 1}] = append(groups[groupKey{le.Edge.To, 1}], entry{le, from.X})
		}
	}

	for key, list := range groups {
		if len(list) < 2 {
			continue
		}
		n := nodes[key.node]
		if n == nil {
			continue
		}
		sort.SliceStable(list, func(i, j int) bool { return list[i].other < list[j].other })

		span := math.Min(n.Width*0.55, 64)
		if isHoriz {
			span = math.Min(n.Height*0.55, 64)
		}
		step := span / float64(len(list)-1)
		base := -span / 2
		for i, e := range list {
			offset := base + float64(i)*step
			p := e.le.Points
			if isHoriz {
				if key.side == 0 {
					p[0].Y += offset
					p[1].Y = p[0].Y
				} else {
					last := len(p) - 1
					p[last].Y += offset
					p[last-1].Y = p[last].Y
				}
			} else {
				if key.side == 0 {
					p[0].X += offset
					p[1].X = p[0].X
				} else {
					last := len(p) - 1
					p[last].X += offset
					p[last-1].X = p[last].X
				}
			}
		}
	}
}

// alignDummyChains 将跨层长边的所有虚节点强制对齐到同一列/行，使长连线垂直拉直，杜绝阶梯锯齿
func alignDummyChains(edges []*LayoutEdge, nodes map[string]*LayoutNode, layers [][]*LayoutNode, cfg LayoutConfig, dir Direction) {
	isHoriz := dir == DirectionLR || dir == DirectionRL

	for _, le := range edges {
		if len(le.DummyNodes) == 0 {
			continue
		}
		u := nodes[le.Edge.From]
		v := nodes[le.Edge.To]
		if u == nil || v == nil {
			continue
		}

		// 首选通道坐标：TD 时为 X，优先对齐 source 节点中心
		preferredCross := u.X
		if isHoriz {
			preferredCross = u.Y
		}

		// 检验是否可以在通道经由的所有层安全地使用 preferredCross
		canUsePreferred := true
		for _, dn := range le.DummyNodes {
			layerNodes := layers[dn.Layer]
			dnIdx := -1
			for idx, ln := range layerNodes {
				if ln == dn {
					dnIdx = idx
					break
				}
			}
			if dnIdx == -1 {
				continue
			}

			// 虚节点是一根连线通道，只需与邻近真实节点边缘保持至少 12px 的安全间隙
			wireMargin := 12.0
			if dnIdx > 0 {
				left := layerNodes[dnIdx-1]
				var minAllowed float64
				if isHoriz {
					minAllowed = left.Y + left.Height/2 + wireMargin
				} else {
					minAllowed = left.X + left.Width/2 + wireMargin
				}
				if preferredCross < minAllowed {
					canUsePreferred = false
					break
				}
			}
			if dnIdx < len(layerNodes)-1 {
				right := layerNodes[dnIdx+1]
				var maxAllowed float64
				if isHoriz {
					maxAllowed = right.Y - right.Height/2 - wireMargin
				} else {
					maxAllowed = right.X - right.Width/2 - wireMargin
				}
				if preferredCross > maxAllowed {
					canUsePreferred = false
					break
				}
			}
		}

		targetCross := preferredCross
		if !canUsePreferred {
			// 若无法使用 preferredCross，取当前虚节点坐标中值，保证整条虚节点链自身笔直
			targetCross = le.DummyNodes[0].X
			if isHoriz {
				targetCross = le.DummyNodes[0].Y
			}
		}

		for _, dn := range le.DummyNodes {
			if isHoriz {
				dn.Y = targetCross
			} else {
				dn.X = targetCross
			}
		}
	}
}

// routeEdge 计算两节点间的连线几何拐点和控制点
func routeEdge(le *LayoutEdge, nodes map[string]*LayoutNode, dir Direction) {
	u := nodes[le.Edge.From]
	v := nodes[le.Edge.To]
	if u == nil || v == nil {
		return
	}

	isHoriz := dir == DirectionLR || dir == DirectionRL

	var start, end Point
	if isHoriz {
		start = Point{X: u.X + u.Width/2, Y: u.Y}
		end = Point{X: v.X - v.Width/2, Y: v.Y}
	} else {
		start = Point{X: u.X, Y: u.Y + u.Height/2}
		end = Point{X: v.X, Y: v.Y - v.Height/2}
	}

	if le.IsReversed {
		// 回退边：从侧面引出并折线绕回
		offset := math.Max(u.Width, v.Width)/2 + 35
		var p1, p2, p3, p4 Point
		if isHoriz {
			p1 = Point{X: u.X, Y: u.Y + u.Height/2}
			p2 = Point{X: u.X, Y: u.Y + u.Height/2 + offset}
			p3 = Point{X: v.X, Y: v.Y + v.Height/2 + offset}
			p4 = Point{X: v.X, Y: v.Y + v.Height/2}
		} else {
			p1 = Point{X: u.X + u.Width/2, Y: u.Y}
			p2 = Point{X: u.X + u.Width/2 + offset, Y: u.Y}
			p3 = Point{X: v.X + v.Width/2 + offset, Y: v.Y}
			p4 = Point{X: v.X + v.Width/2, Y: v.Y}
		}
		le.Points = []Point{p1, p2, p3, p4}
		// 回退边三次贝塞尔曲线顶点在 t=0.5 处的坐标为 p1 + 0.75 * offset
		le.LabelPoint = Point{
			X: p1.X + offset*0.75,
			Y: (p1.Y + p4.Y) / 2,
		}
		return
	}

	// 若存在跨层虚拟节点通道：沿通道直线向下规划，避免跨列穿插
	if len(le.DummyNodes) > 0 {
		var pts []Point
		pts = append(pts, start)
		for _, dn := range le.DummyNodes {
			pts = append(pts, Point{X: dn.X, Y: dn.Y})
		}
		pts = append(pts, end)
		le.Points = pts
		midIdx := len(pts) / 2
		le.LabelPoint = pts[midIdx]
		return
	}

	// 直线或平滑 S 折线
	mid := Point{X: (start.X + end.X) / 2, Y: (start.Y + end.Y) / 2}
	if isHoriz {
		c1 := Point{X: mid.X, Y: start.Y}
		c2 := Point{X: mid.X, Y: end.Y}
		le.Points = []Point{start, c1, c2, end}
	} else {
		c1 := Point{X: start.X, Y: mid.Y}
		c2 := Point{X: end.X, Y: mid.Y}
		le.Points = []Point{start, c1, c2, end}
	}
	// 分支连线文字定位：稍微偏向起点上方，避开子图与下方节点顶部
	if math.Abs(start.X-end.X) > 20 {
		le.LabelPoint = Point{
			X: start.X + (end.X-start.X)*0.45,
			Y: start.Y + (end.Y-start.Y)*0.38,
		}
	} else {
		le.LabelPoint = mid
	}
}
