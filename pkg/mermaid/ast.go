package mermaid

// Direction 图的布局方向
type Direction string

const (
	DirectionTD Direction = "TD" // 从上到下 (Top to Down)
	DirectionTB Direction = "TB" // 从上到下 (同 TD)
	DirectionLR Direction = "LR" // 从左到右 (Left to Right)
	DirectionBT Direction = "BT" // 从下到上 (Bottom to Top)
	DirectionRL Direction = "RL" // 从右到左 (Right to Left)
)

// NodeShape 节点形状
type NodeShape string

const (
	ShapeRect       NodeShape = "rect"       // [矩形]
	ShapeRounded    NodeShape = "rounded"    // (圆角矩形)
	ShapeStadium    NodeShape = "stadium"    // ([胶囊/体育场])
	ShapeSubroutine NodeShape = "subroutine" // [[子程序/双竖线矩形]]
	ShapeDiamond    NodeShape = "diamond"    // {菱形/判断}
	ShapeHexagon    NodeShape = "hexagon"    // {{六角形}}
	ShapeCylinder   NodeShape = "cylinder"   // [(圆柱/数据库)]
	ShapeCircle     NodeShape = "circle"     // ((圆形))
)

// EdgeStyle 连线样式
type EdgeStyle string

const (
	EdgeSolid  EdgeStyle = "solid"  // --- 或 -->
	EdgeDotted EdgeStyle = "dotted" // -.- 或 -.->
	EdgeThick  EdgeStyle = "thick"  // === 或 ==>
)

// Node 节点定义
type Node struct {
	ID    string    // 节点唯一标识
	Label string    // 节点展示文本（默认为 ID）
	Shape NodeShape // 形状
	Class string    // 关联的样式类名（来自 classDef / class）
}

// Edge 连线定义
type Edge struct {
	From  string    // 起点节点 ID
	To    string    // 终点节点 ID
	Label string    // 连线上的说明文本
	Style EdgeStyle // 实线/虚线/粗线
	Arrow bool      // 是否带箭头 (true: -->, false: ---)
}

// ClassDef 样式类定义
type ClassDef struct {
	Name        string
	Fill        string
	Stroke      string
	StrokeWidth string
	Color       string
}

// Subgraph 子图分组定义
type Subgraph struct {
	ID      string
	Label   string
	NodeIDs []string
}

// Graph 流程图 AST
type Graph struct {
	Direction Direction
	Nodes     map[string]*Node
	NodeOrder []string // 保持节点声明顺序
	Edges     []*Edge
	Classes   map[string]*ClassDef
	Subgraphs []*Subgraph
}

// NewGraph 创建新的图对象
func NewGraph() *Graph {
	return &Graph{
		Direction: DirectionTD,
		Nodes:     make(map[string]*Node),
		NodeOrder: make([]string, 0),
		Edges:     make([]*Edge, 0),
		Classes:   make(map[string]*ClassDef),
		Subgraphs: make([]*Subgraph, 0),
	}
}

// AddOrGetNode 获取或创建节点
func (g *Graph) AddOrGetNode(id string) *Node {
	if n, ok := g.Nodes[id]; ok {
		return n
	}
	n := &Node{
		ID:    id,
		Label: id,
		Shape: ShapeRect,
	}
	g.Nodes[id] = n
	g.NodeOrder = append(g.NodeOrder, id)
	return n
}

// AddEdge 添加一条边
func (g *Graph) AddEdge(e *Edge) {
	g.Edges = append(g.Edges, e)
}
