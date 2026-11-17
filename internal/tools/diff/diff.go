package diff

import (
	"fmt"
	"strings"
)

// OpType 差异操作类型
type OpType int

const (
	OpEqual OpType = iota
	OpDelete
	OpInsert
)

// EditOp 单行编辑操作
type EditOp struct {
	Type OpType
	Line string
}

// Hunk 统一差异块
type Hunk struct {
	OldStart int
	OldCount int
	NewStart int
	NewCount int
	Lines    []string // 以 ' ', '-', '+' 开头
}

// UnifiedDiff 统一差异汇总对象
type UnifiedDiff struct {
	OldPath string
	NewPath string
	Hunks   []Hunk
	Added   int
	Deleted int
}

// ComputeUnified 计算两个文本之间的统一差异 (Unified Diff)
func ComputeUnified(oldPath, newPath, oldText, newText string, contextLines int) (string, *UnifiedDiff) {
	if contextLines < 0 {
		contextLines = 3
	}

	oldLines := splitLines(oldText)
	newLines := splitLines(newText)

	// 计算行级编辑操作序列
	ops := computeLCSDiff(oldLines, newLines)

	// 汇总新增与删除行数
	added := 0
	deleted := 0
	for _, op := range ops {
		switch op.Type {
		case OpInsert:
			added++
		case OpDelete:
			deleted++
		}
	}

	if added == 0 && deleted == 0 {
		return "Files are identical; no differences found.", &UnifiedDiff{
			OldPath: oldPath,
			NewPath: newPath,
			Added:   0,
			Deleted: 0,
		}
	}

	// 将操作序列按上下文折叠为一个个 Hunk
	hunks := buildHunks(ops, contextLines)

	res := &UnifiedDiff{
		OldPath: oldPath,
		NewPath: newPath,
		Hunks:   hunks,
		Added:   added,
		Deleted: deleted,
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("--- %s\n", oldPath))
	sb.WriteString(fmt.Sprintf("+++ %s\n", newPath))

	for _, h := range hunks {
		sb.WriteString(fmt.Sprintf("@@ -%d,%d +%d,%d @@\n", h.OldStart, h.OldCount, h.NewStart, h.NewCount))
		for _, line := range h.Lines {
			sb.WriteString(line)
			sb.WriteString("\n")
		}
	}

	return strings.TrimRight(sb.String(), "\n"), res
}

// splitLines 按换行符切分为行，保持空文本为切片空
func splitLines(text string) []string {
	if text == "" {
		return []string{}
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return strings.Split(text, "\n")
}

// computeLCSDiff 使用最长公共子序列 (LCS) 动态规划算法计算行级差异
func computeLCSDiff(a, b []string) []EditOp {
	m := len(a)
	n := len(b)

	// dp[i][j] 记录 a[0..i) 与 b[0..j) 的 LCS 长度
	dp := make([][]int, m+1)
	for i := 0; i <= m; i++ {
		dp[i] = make([]int, n+1)
	}

	for i := 1; i <= m; i++ {
		for j := 1; j <= n; j++ {
			if a[i-1] == b[j-1] {
				dp[i][j] = dp[i-1][j-1] + 1
			} else {
				if dp[i-1][j] >= dp[i][j-1] {
					dp[i][j] = dp[i-1][j]
				} else {
					dp[i][j] = dp[i][j-1]
				}
			}
		}
	}

	// 回溯还原编辑路径
	var ops []EditOp
	i, j := m, n
	for i > 0 || j > 0 {
		if i > 0 && j > 0 && a[i-1] == b[j-1] {
			ops = append(ops, EditOp{Type: OpEqual, Line: a[i-1]})
			i--
			j--
		} else if j > 0 && (i == 0 || dp[i][j-1] >= dp[i-1][j]) {
			ops = append(ops, EditOp{Type: OpInsert, Line: b[j-1]})
			j--
		} else if i > 0 && (j == 0 || dp[i][j-1] < dp[i-1][j]) {
			ops = append(ops, EditOp{Type: OpDelete, Line: a[i-1]})
			i--
		}
	}

	// 翻转回溯结果
	for l, r := 0, len(ops)-1; l < r; l, r = l+1, r-1 {
		ops[l], ops[r] = ops[r], ops[l]
	}

	return ops
}

// buildHunks 将连续变更和上下文聚合为 Hunk 集合
func buildHunks(ops []EditOp, contextLines int) []Hunk {
	type annotatedOp struct {
		op      EditOp
		oldLine int
		newLine int
	}

	var annotated []annotatedOp
	curOld, curNew := 1, 1

	for _, op := range ops {
		switch op.Type {
		case OpEqual:
			annotated = append(annotated, annotatedOp{op: op, oldLine: curOld, newLine: curNew})
			curOld++
			curNew++
		case OpDelete:
			annotated = append(annotated, annotatedOp{op: op, oldLine: curOld, newLine: curNew})
			curOld++
		case OpInsert:
			annotated = append(annotated, annotatedOp{op: op, oldLine: curOld, newLine: curNew})
			curNew++
		}
	}

	// 找出所有发生变更 (Delete/Insert) 的索引
	var changeIndices []int
	for idx, a := range annotated {
		if a.op.Type != OpEqual {
			changeIndices = append(changeIndices, idx)
		}
	}

	if len(changeIndices) == 0 {
		return nil
	}

	// 将相距 <= 2*contextLines 的变更分组
	type hunkRange struct {
		start int
		end   int
	}
	var ranges []hunkRange

	rStart := max(0, changeIndices[0]-contextLines)
	rEnd := min(len(annotated)-1, changeIndices[0]+contextLines)

	for _, chgIdx := range changeIndices[1:] {
		nextStart := max(0, chgIdx-contextLines)
		nextEnd := min(len(annotated)-1, chgIdx+contextLines)

		if nextStart <= rEnd+1 {
			// 距离足够近，合并入同一个 Hunk
			if nextEnd > rEnd {
				rEnd = nextEnd
			}
		} else {
			ranges = append(ranges, hunkRange{start: rStart, end: rEnd})
			rStart = nextStart
			rEnd = nextEnd
		}
	}
	ranges = append(ranges, hunkRange{start: rStart, end: rEnd})

	// 为每个 range 组装 Hunk
	var hunks []Hunk
	for _, rg := range ranges {
		h := Hunk{
			OldStart: annotated[rg.start].oldLine,
			NewStart: annotated[rg.start].newLine,
		}

		oldCount := 0
		newCount := 0

		for idx := rg.start; idx <= rg.end; idx++ {
			a := annotated[idx]
			switch a.op.Type {
			case OpEqual:
				h.Lines = append(h.Lines, " "+a.op.Line)
				oldCount++
				newCount++
			case OpDelete:
				h.Lines = append(h.Lines, "-"+a.op.Line)
				oldCount++
			case OpInsert:
				h.Lines = append(h.Lines, "+"+a.op.Line)
				newCount++
			}
		}

		h.OldCount = oldCount
		h.NewCount = newCount
		hunks = append(hunks, h)
	}

	return hunks
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
