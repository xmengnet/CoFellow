package loop

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"

	"liyp.cc/cofellow/internal/core/plan"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// 本文件实现「压缩后把已批准方案重新注入上下文」。
//
// 对齐原版 ZCode 的 runtime/helpers/plan-file-continuity.ts：
// 摘要压缩会把 ExitPlanMode 的工具结果（<plan> 正文）折进一段摘要，
// 长任务因此丢掉方案锚点，表现为做着做着偏离已批准的步骤。回注直接
// 把当前会话的 plan-<session>.md 放回压缩后的请求里。
//
// 与「待审快照」的关系：
//   - ExitPlanMode 审批前只写 plan-<session>.pending.md（可追溯）；
//   - 审批通过后才写 plan-<session>.md；
//   - 这里只读已批准文件，因此被驳回的方案不会被误回注。
const (
	// planFileReferenceMaxBytes 对齐原版
	// PLAN_FILE_REFERENCE_MAX_BYTES = PLAN_MODE_MAX_PLAN_CHARS(20_000) * 4 + 1024。
	// 超长文件截断而不是拒绝：方案正文本身有工具入参上限，这里防的是
	// 用户手改出来的超大文件。
	planFileReferenceMaxBytes = 20_000*4 + 1024

	// planFileReferenceMarker 是回注正文的固定开头（与原版逐字一致）。
	planFileReferenceMarker = "A plan file exists from plan mode at: "
)

// postCompactPlanReference 在摘要压缩后把已批准方案插到摘要之后、保留段之前。
//
// 原版 compaction 附件顺序是文件恢复 → 任务状态 → plan 文件；这里保持
// 「先文件补回、再方案引用」的调用顺序，但方案引用固定在摘要之后：
// 它属于压缩后的背景上下文，不能每轮重建时漂到末尾变成追赶指令。
// 同时写入 boundary.PlanFileReference：投影会在冷恢复时从 boundary 重建，
// 只把消息放在本轮 history 里会在重启后丢失方案锚点。
func (l *TurnLoop) postCompactPlanReference(
	ctx context.Context,
	opts TurnLoopOptions,
	history []types.ModelMessage,
	boundary *types.CompactBoundary,
) []types.ModelMessage {
	if boundary == nil || !opts.PlanFileReference {
		return history
	}
	path := planFilePathForLoop(opts, tools.SessionFromContext(ctx))
	if path == "" {
		return history
	}
	content, ok := readPlanFileForReference(path)
	if !ok {
		return history
	}
	note := formatPlanFileReference(path, content)
	boundary.PlanFileReference = note

	// 保留段可能已经带着同一条引用（例如刚压缩过又触发一次），不重复追加。
	for _, m := range history {
		if m.Synthetic && m.Content.Text == note {
			return history
		}
	}
	// 插在摘要之后、保留段之前（原版位置）。不能直接追加到末尾：
	// 冷恢复每轮都会用 summary + 保留段重建投影，追加会让方案引用
	// 永远变成「最后一条消息」，等同于每轮都追着模型要求继续执行。
	entry := types.NewCompactPlanReferenceMessage(note)
	insertAt := -1
	for i, m := range history {
		if m.CompactSummary {
			insertAt = i + 1
		}
	}
	if insertAt < 0 {
		return append(history, entry)
	}
	out := make([]types.ModelMessage, 0, len(history)+1)
	out = append(out, history[:insertAt]...)
	out = append(out, entry)
	out = append(out, history[insertAt:]...)
	return out
}

// planFilePathForLoop 解析当前会话的已批准方案文件。
//
// 与 ExitPlanMode 落盘使用同一套 plan 包路径函数，避免两处命名漂移。
// 项目身份优先；CLI / 无项目身份回退到 Runtime 注入的全局兜底目录。
func planFilePathForLoop(opts TurnLoopOptions, sessionID string) string {
	if sessionID == "" {
		return ""
	}
	if path := plan.PlanFilePath(opts.ProjectRoot, sessionID); path != "" {
		return path
	}
	dir := strings.TrimSpace(opts.PlanFallbackDir)
	if dir == "" {
		return ""
	}
	name := plan.SessionPlanFileName(sessionID)
	if name == "" {
		return ""
	}
	return filepath.Join(dir, name)
}

// readPlanFileForReference 读取方案正文；不存在/为空/不可读时返回 false。
//
// 压缩不能因为一个文件不可读而失败：拿不到方案就静默跳过回注，
// 与原版 readApprovedPlanFileReferenceEntry 的 not_found 降级一致。
func readPlanFileForReference(path string) (string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() || info.Size() == 0 {
		return "", false
	}
	// 限读而不是先整文件读入再截断：用户手改出超大方案时也不该把内存吃掉。
	data, err := io.ReadAll(io.LimitReader(f, planFileReferenceMaxBytes))
	if err != nil {
		return "", false
	}
	// 方案文件理论上都是 Markdown；截断可能切在多字节字符中间，
	// 转成合法 UTF-8 再做空判定，避免把坏字节送进模型请求。
	content := strings.ToValidUTF8(string(data), "")
	if strings.TrimSpace(content) == "" {
		return "", false
	}
	return content, true
}

// formatPlanFileReference 生成与原版逐字一致的引用正文。
func formatPlanFileReference(path, content string) string {
	return planFileReferenceMarker + path +
		"\n\nPlan contents:\n\n" + content +
		"\n\nIf this plan is relevant to the current work and not already complete, continue working on it."
}
