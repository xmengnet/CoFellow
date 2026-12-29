package model

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/logging"
)

// DefaultRequestMediaBudgetBytes 是单次请求里所有媒体（图片/视频/文件 data URL）
// 的合计上限，对齐原版 DEFAULT_MODEL_REQUEST_MEDIA_BUDGET_BYTES = 40MiB。
//
// 为什么需要它：token 压缩管不住 base64 体积。一张 2000px 截图可能只有几千
// token，但 base64 后是 1MB+；长会话里几十张图叠起来，请求体先撞上 provider /
// 网关的字节上限，而不是上下文窗口。40MiB 为正文、工具定义与 JSON 包装留空间。
const DefaultRequestMediaBudgetBytes = 40 << 20

// ErrCurrentAttachmentsTooLarge 表示当前轮（最新真实用户消息）的媒体本身
// 就超过请求预算，无法通过丢弃历史媒体解决。
var ErrCurrentAttachmentsTooLarge = errors.New("current attachments are too large to send")

// mediaBlockRef 是请求里一个媒体块的定位与体积。
type mediaBlockRef struct {
	messageIndex int
	blockIndex   int
	requestBytes int
	protected    bool
}

// projectMediaBudget 按请求级媒体预算裁剪历史媒体。
//
// 规则对齐原版 projectMessagesForMediaBudget：
//   - 最新真实用户消息里的媒体是「当前轮输入」，永远保留；
//   - 历史媒体按新近程度保留，放不下的替换成文本占位符；
//   - 当前轮媒体自己就超预算时返回 ErrCurrentAttachmentsTooLarge，不静默丢图。
//
// 只改请求副本，不改会话持久化内容：UI 与历史回看仍能看到原图。
func projectMediaBudget(messages []types.ModelMessage, maxBytes int) ([]types.ModelMessage, error) {
	if maxBytes <= 0 || len(messages) == 0 {
		return messages, nil
	}
	latestUser := lastRealUserIndex(messages)
	refs := collectMediaBlocks(messages, latestUser)
	total := 0
	for _, ref := range refs {
		total += ref.requestBytes
	}
	if total <= maxBytes {
		return messages, nil
	}

	protectedBytes := 0
	for _, ref := range refs {
		if ref.protected {
			protectedBytes += ref.requestBytes
		}
	}
	if protectedBytes > maxBytes {
		return nil, fmt.Errorf("%w: %d bytes of media in the latest message exceeds the %d byte request budget",
			ErrCurrentAttachmentsTooLarge, protectedBytes, maxBytes)
	}

	retained := make(map[[2]int]bool, len(refs))
	remaining := maxBytes - protectedBytes
	historical := make([]mediaBlockRef, 0, len(refs))
	for _, ref := range refs {
		if ref.protected {
			retained[[2]int{ref.messageIndex, ref.blockIndex}] = true
			continue
		}
		historical = append(historical, ref)
	}
	// 历史媒体按新近程度（消息下标、块下标都从大到小）贪心保留。
	sort.SliceStable(historical, func(i, j int) bool {
		if historical[i].messageIndex != historical[j].messageIndex {
			return historical[i].messageIndex > historical[j].messageIndex
		}
		return historical[i].blockIndex > historical[j].blockIndex
	})
	for _, ref := range historical {
		if ref.requestBytes > remaining {
			continue
		}
		retained[[2]int{ref.messageIndex, ref.blockIndex}] = true
		remaining -= ref.requestBytes
	}

	// 省略事件必须可观测：这次改动就是为了排查「上传量异常」，
	// 静默丢图会让下次排查又回到猜。
	if omitted := len(refs) - len(retained); omitted > 0 {
		modelLog.Log(logging.LevelDebug, "model.media_budget.omitted",
			"Omitted historical media to fit the request media budget", nil, logging.Fields{
				Context: map[string]any{
					"budgetBytes":   maxBytes,
					"totalBytes":    total,
					"retainedCount": len(retained),
					"omittedCount":  omitted,
				},
			})
	}

	out := make([]types.ModelMessage, len(messages))
	copy(out, messages)
	for i, m := range out {
		if m.Content.IsText || len(m.Content.Blocks) == 0 {
			continue
		}
		changed := false
		blocks := make([]types.ContentBlock, len(m.Content.Blocks))
		copy(blocks, m.Content.Blocks)
		for j, b := range blocks {
			if mediaRequestBytes(b) == 0 {
				continue
			}
			if retained[[2]int{i, j}] {
				continue
			}
			blocks[j] = mediaOmittedBlock(b)
			changed = true
		}
		if changed {
			out[i].Content = types.ModelMessageContent{Blocks: blocks}
		}
	}
	return out, nil
}

// collectMediaBlocks 收集所有带 data URL 的媒体块；latestUserIndex 那条消息
// 里的块标记为 protected（当前轮输入）。
func collectMediaBlocks(messages []types.ModelMessage, latestUserIndex int) []mediaBlockRef {
	var refs []mediaBlockRef
	for i, m := range messages {
		if m.Content.IsText {
			continue
		}
		for j, b := range m.Content.Blocks {
			size := mediaRequestBytes(b)
			if size == 0 {
				continue
			}
			refs = append(refs, mediaBlockRef{
				messageIndex: i,
				blockIndex:   j,
				requestBytes: size,
				protected:    i == latestUserIndex,
			})
		}
	}
	return refs
}

// mediaRequestBytes 返回该块在请求体里占的字节数；非媒体块返回 0。
//
// 只统计 data URL：已经投影成文本的附件（URI 引用）不占媒体预算，
// 与原版 mediaRequestBytes 的口径一致。
func mediaRequestBytes(b types.ContentBlock) int {
	switch b.Type {
	case types.BlockImage, types.BlockVideo:
		return len(b.DataURL)
	case types.BlockFile:
		if b.DataURL != "" && strings.TrimSpace(b.Text) == "" {
			return len(b.DataURL)
		}
	}
	return 0
}

// mediaOmittedBlock 把被预算裁掉的媒体块替换成稳定的文本占位符。
func mediaOmittedBlock(b types.ContentBlock) types.ContentBlock {
	return types.ContentBlock{
		Type: types.BlockText,
		Text: mediaPlaceholderText(b) + "\n[Media omitted from provider request to keep the request body under the configured media budget.]",
	}
}

func mediaPlaceholderText(b types.ContentBlock) string {
	name := strings.TrimSpace(b.Name)
	if name == "" {
		name = "media"
	}
	mediaType := strings.TrimSpace(b.MediaType)
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}
	return fmt.Sprintf("[Attached %s: %s]", mediaType, name)
}
