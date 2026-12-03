package bash

import (
	"strings"
	"sync"
)

// 前台运行中的有界输出预览。
//
// 命令的 stdout/stderr 从启动起就直写 canonical output 文件，UI 因此不必
// 等命令结束：按工具调用 ID 读取文件尾部 4 KiB，折成「最近 5 行 / 最近
// 100 行」两段文本。折叠态只显示摘要与状态，展开态渲染长预览；终态由
// 工具结果接管，预览随之注销。
const (
	previewTailBytes  = 4096
	previewShortLines = 5
	previewFullLines  = 100
)

// ForegroundPreview 是一次有界尾读折出的预览状态。
//
// Text 是最近至多 100 行，ShortText 是最近至多 5 行；TotalLines 在只读到
// 文件尾部时按「总字节 / 已读字节 × 已读行数」估算，并保证同一调用内
// 估算值不回退（日志追加时行数只会增加）。
type ForegroundPreview struct {
	Text           string
	ShortText      string
	TotalLines     int
	TotalBytes     int64
	LinesEstimated bool
}

type previewEntry struct {
	mu    sync.Mutex
	path  string
	size  int64
	state ForegroundPreview
	// hasState 表示至少成功读过一次；读失败时继续返回上一次结果，
	// 避免文件短暂不可读让展开的卡片闪空。
	hasState bool
}

// foregroundPreviews 以工具调用 ID 为键保存运行中前台命令的输出文件。
// 只登记带调用 ID 的前台执行：其它调用方（无头测试）不需要预览。
var foregroundPreviews sync.Map

// registerForegroundPreview 登记一次前台执行，返回注销函数。
// callID 为空（不在调度器分发路径上）时什么都不做。
func registerForegroundPreview(callID, path string) func() {
	if callID == "" || path == "" {
		return func() {}
	}
	entry := &previewEntry{path: path, size: -1}
	foregroundPreviews.Store(callID, entry)
	return func() { foregroundPreviews.Delete(callID) }
}

// RunningOutputPreview 返回运行中前台命令的有界输出预览。
//
// 文件大小没变时直接返回缓存：UI 每帧都会调用，不能让 60fps 的渲染
// 变成每秒 60 次磁盘读。命令结束（文件被删除或调用注销）后返回 false。
func RunningOutputPreview(callID string) (ForegroundPreview, bool) {
	if callID == "" {
		return ForegroundPreview{}, false
	}
	value, ok := foregroundPreviews.Load(callID)
	if !ok {
		return ForegroundPreview{}, false
	}
	entry := value.(*previewEntry)
	entry.mu.Lock()
	defer entry.mu.Unlock()

	text, size, _, err := ReadOutputTail(entry.path, previewTailBytes)
	if err != nil {
		return entry.state, entry.hasState
	}
	if entry.hasState && size == entry.size {
		return entry.state, true
	}

	entry.size = size
	short, full, lines, estimated := buildOutputPreview(text, int64(len(text)), size, entry.state.TotalLines)
	entry.state = ForegroundPreview{
		Text:           full,
		ShortText:      short,
		TotalLines:     lines,
		TotalBytes:     size,
		LinesEstimated: estimated,
	}
	entry.hasState = true
	return entry.state, true
}

// buildOutputPreview 从一次有界尾读折出短/长预览与总行数。
//
// 算法与原版 ZCode 的 buildBashOutputPreview 一致：从尾部反向数换行，
// 第 5 / 100 个换行之后就是对应预览的起点；尾窗没有覆盖整个文件时，
// 总行数按字节比例估算并取历史最大值，保证单调不回退。
func buildOutputPreview(text string, bytesRead, totalBytes int64, previousLines int) (short, full string, totalLines int, estimated bool) {
	lines := 0
	shortStart, fullStart := 0, 0
	cursor := len(text)
	for cursor > 0 {
		idx := strings.LastIndexByte(text[:cursor], '\n')
		cursor = idx
		lines++
		if lines == previewShortLines {
			// 对齐原版：换行正好落在下标 0 时预览从 0 开始（保留该换行）。
			if cursor > 0 {
				shortStart = cursor + 1
			}
		}
		if lines == previewFullLines {
			if cursor > 0 {
				fullStart = cursor + 1
			}
		}
	}

	estimated = bytesRead > 0 && bytesRead < totalBytes
	switch {
	case bytesRead == 0:
		totalLines = previousLines
	case estimated:
		totalLines = int(float64(totalBytes) / float64(bytesRead) * float64(lines))
		if totalLines < previousLines {
			totalLines = previousLines
		}
	default:
		totalLines = lines
	}
	return text[shortStart:], text[fullStart:], totalLines, estimated
}
