package gitgraph

// 本文件移植原版 ZCode 的 Git Graph 泳道布局算法
// （packages/ui/src/git-graph/layoutAlgorithm.ts），保持同样的分支着色、
// 合并线走向与「parent 在分页窗口外就截断」的语义。
//
// 算法输出的是逻辑坐标（lane 列号 + row 行号），像素换算在 layout.go。

// Point 是布局中的一个逻辑坐标：第几行、第几条泳道。
type Point struct {
	// Lane 是泳道列号；Row 与提交顺序一一对应。
	Lane int
	Row  int
}

// Line 是连接两个提交的一段分支线。
type Line struct {
	From Point
	To   Point
	// Lane 是这段线所属分支的配色槽位。
	Lane int
	// SourceHash/TargetHash 是线的两端提交；同一提交的自连线（分支持续）
	// 两端相同，用于悬停高亮时判断「这条线是否与某提交相关」。
	SourceHash string
	TargetHash string
	// LockedFirst 决定像素化时曲线朝哪一侧弯曲（原版同名语义）：
	// false 表示线从起点先垂下去再拐向终点，true 表示先拐过去再垂下。
	LockedFirst bool
}

// LayoutResult 是一次布局的全部产物。
type LayoutResult struct {
	// Rows 与输入提交等长：第 i 项是 commits[i] 的泳道列号。
	Rows []int
	// Lines 是所有分支线段。
	Lines []Line
	// LaneCount 是实际用到的泳道数（至少 1）。
	LaneCount int
}

// missingParentID 表示 parent 不在本次分页窗口内的哨兵顶点。
const missingParentID = -1

// layoutBranch 是一条正在延伸的分支（原版 LayoutBranch）。
type layoutBranch struct {
	colour    int
	lines     []Line
	endRowIdx int
}

func (b *layoutBranch) addLine(from, to Point, sourceHash, targetHash string, lockedFirst bool) {
	b.lines = append(b.lines, Line{
		From:        from,
		To:          to,
		Lane:        b.colour,
		SourceHash:  sourceHash,
		TargetHash:  targetHash,
		LockedFirst: lockedFirst,
	})
}

// laneConnection 是某一行给某个分支预留的列。
type laneConnection struct {
	target *layoutVertex
	branch *layoutBranch
}

// layoutVertex 是一个提交在算法里的节点（原版 LayoutVertex）。
type layoutVertex struct {
	id      int
	hash    string
	parents []*layoutVertex

	nextParentIndex int
	lane            int
	onBranch        bool

	branch      *layoutBranch
	nextLane    int
	connections []*laneConnection
}

func newLayoutVertex(id int, hash string) *layoutVertex {
	return &layoutVertex{id: id, hash: hash, lane: 0, connections: make([]*laneConnection, 0, 2)}
}

func (v *layoutVertex) addParent(parent *layoutVertex) {
	v.parents = append(v.parents, parent)
}

func (v *layoutVertex) nextParent() *layoutVertex {
	if v.nextParentIndex < len(v.parents) {
		return v.parents[v.nextParentIndex]
	}
	return nil
}

func (v *layoutVertex) registerParentProcessed() { v.nextParentIndex++ }

func (v *layoutVertex) isMerge() bool { return len(v.parents) > 1 }

func (v *layoutVertex) isNotOnBranch() bool { return v.branch == nil }

// addToBranch 只在尚未加入分支时生效，保证一个提交只归属最早的那条线。
func (v *layoutVertex) addToBranch(b *layoutBranch, lane int) {
	if v.branch == nil {
		v.branch = b
		v.lane = lane
		v.onBranch = true
	}
}

func (v *layoutVertex) point() Point { return Point{Lane: v.lane, Row: v.id} }

func (v *layoutVertex) nextPoint() Point { return Point{Lane: v.nextLane, Row: v.id} }

func (v *layoutVertex) widthLaneIndex() int { return v.nextLane }

func (v *layoutVertex) pointConnectingTo(target *layoutVertex, b *layoutBranch) (Point, bool) {
	for i, conn := range v.connections {
		if conn != nil && conn.target == target && conn.branch == b {
			return Point{Lane: i, Row: v.id}, true
		}
	}
	return Point{}, false
}

func (v *layoutVertex) reservePoint(lane int, target *layoutVertex, b *layoutBranch) {
	if lane != v.nextLane {
		return
	}
	for len(v.connections) <= lane {
		v.connections = append(v.connections, nil)
	}
	v.connections[lane] = &laneConnection{target: target, branch: b}
	v.nextLane = lane + 1
}

// createVertices 建立提交顶点与父子关系。
func createVertices(commits []Commit) (missing *layoutVertex, vertices []*layoutVertex, byHash map[string]*layoutVertex) {
	missing = newLayoutVertex(missingParentID, "__cofellow_missing_parent__")
	vertices = make([]*layoutVertex, len(commits))
	byHash = make(map[string]*layoutVertex, len(commits))
	for i, commit := range commits {
		v := newLayoutVertex(i, commit.Hash)
		vertices[i] = v
		byHash[commit.Hash] = v
	}
	for i, commit := range commits {
		for _, parentHash := range commit.Parents {
			parent, ok := byHash[parentHash]
			if !ok {
				parent = missing
			}
			vertices[i].addParent(parent)
		}
	}
	return missing, vertices, byHash
}

// availableColour 取一个可复用的配色槽位：某槽位负责的分支已经结束（endAt 在
// 当前行之前）就能复用，否则新开一个槽位。available 按指针传入，新槽位要写回调用方。
func availableColour(startAt int, available *[]int) int {
	for i, endAt := range *available {
		if startAt > endAt {
			return i
		}
	}
	*available = append(*available, 0)
	return len(*available) - 1
}

// determineMergePath 画一段「从 merge 提交通向已存在分支」的线。
func determineMergePath(startAt int, vertices []*layoutVertex, v, parent *layoutVertex) {
	parentBranch := parent.branch
	lastPoint := v.point()
	for row := startAt + 1; row < len(vertices); row++ {
		current := vertices[row]
		existing, found := current.pointConnectingTo(parent, parentBranch)
		currentPoint := existing
		if !found {
			currentPoint = current.nextPoint()
		}
		parentBranch.addLine(
			lastPoint, currentPoint,
			v.hash, parent.hash,
			!(!found && current != parent) || lastPoint.Lane < currentPoint.Lane,
		)
		current.reservePoint(currentPoint.Lane, parent, parentBranch)
		lastPoint = currentPoint
		if found {
			v.registerParentProcessed()
			return
		}
	}
}

// determineNormalPath 沿第一条父链一路向下画。
func determineNormalPath(startAt int, vertices []*layoutVertex, branches *[]*layoutBranch, available *[]int, missing *layoutVertex) {
	row := startAt
	v := vertices[row]
	parent := v.nextParent()
	lastPoint := v.nextPoint()
	if v.onBranch {
		lastPoint = v.point()
	}
	branch := &layoutBranch{colour: availableColour(startAt, available)}
	v.addToBranch(branch, lastPoint.Lane)
	v.reservePoint(lastPoint.Lane, v, branch)

	for row = startAt + 1; row < len(vertices); row++ {
		if parent == nil || parent == missing {
			break
		}
		current := vertices[row]
		currentPoint := current.nextPoint()
		if parent == current && parent.onBranch {
			currentPoint = parent.point()
		}
		branch.addLine(
			lastPoint, currentPoint,
			v.hash, parent.hash,
			lastPoint.Lane < currentPoint.Lane,
		)
		current.reservePoint(currentPoint.Lane, parent, branch)
		lastPoint = currentPoint
		if parent == current {
			v.registerParentProcessed()
			parentWasOnBranch := parent.onBranch
			parent.addToBranch(branch, currentPoint.Lane)
			v = parent
			parent = v.nextParent()
			if parent == missing {
				// 分页窗口外的 parent 没有可见节点，不能把线画到窗口底部。
				v.registerParentProcessed()
				break
			}
			if parent == nil || parentWasOnBranch {
				break
			}
		}
	}

	branch.endRowIdx = row
	*branches = append(*branches, branch)
	for len(*available) <= branch.colour {
		*available = append(*available, 0)
	}
	(*available)[branch.colour] = row
}

// determinePath 处理单个起点：parent 缺失就跳过，merge 走向已存在分支走
// determineMergePath，其余走 determineNormalPath。
func determinePath(startAt int, vertices []*layoutVertex, branches *[]*layoutBranch, available *[]int, missing *layoutVertex) {
	v := vertices[startAt]
	parent := v.nextParent()
	if parent == missing {
		v.registerParentProcessed()
		return
	}
	if parent != nil && v.isMerge() && v.onBranch && parent.onBranch {
		determineMergePath(startAt, vertices, v, parent)
		return
	}
	determineNormalPath(startAt, vertices, branches, available, missing)
}

// Layout 计算提交列表的泳道布局。
//
// 输入必须与 Load 返回的顺序一致（git log 的 topo/date 顺序）；
// 同一份输入永远产出同一份布局，便于测试与滚动分页时的一致性。
func Layout(commits []Commit) LayoutResult {
	if len(commits) == 0 {
		return LayoutResult{LaneCount: 1}
	}

	missing, vertices, _ := createVertices(commits)
	branches := make([]*layoutBranch, 0, len(commits))
	available := make([]int, 0, 4)

	for index := 0; index < len(vertices); {
		v := vertices[index]
		if v.nextParent() != nil || v.isNotOnBranch() {
			determinePath(index, vertices, &branches, &available, missing)
			continue
		}
		index++
	}

	rows := make([]int, len(vertices))
	maxLane := 0
	for i, v := range vertices {
		rows[i] = v.lane
		if v.lane > maxLane {
			maxLane = v.lane
		}
	}

	lines := make([]Line, 0, len(commits))
	for _, branch := range branches {
		lines = append(lines, branch.lines...)
	}
	maxLineLane := 0
	for _, line := range lines {
		if line.From.Lane > maxLineLane {
			maxLineLane = line.From.Lane
		}
		if line.To.Lane > maxLineLane {
			maxLineLane = line.To.Lane
		}
	}
	for _, v := range vertices {
		if v.widthLaneIndex()-1 > maxLineLane {
			maxLineLane = v.widthLaneIndex() - 1
		}
	}

	laneCount := maxLane + 1
	if maxLineLane+1 > laneCount {
		laneCount = maxLineLane + 1
	}
	if laneCount < 1 {
		laneCount = 1
	}

	return LayoutResult{Rows: rows, Lines: lines, LaneCount: laneCount}
}
