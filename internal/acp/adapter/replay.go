package adapter

import (
	"liyp.cc/cofellow/internal/acp"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
)

// replayHistory 把会话历史回放成 session/update 序列。
//
// 规范要求 session/load 的响应必须在全部回放之后发出（MUST），
// 所以这里是同步的：调用方在返回响应前必须等它跑完。
//
// 不回放的内容：
//   - Synthetic 用户消息（宿主注入的图片/通知，不是用户输入）；
//   - system 消息（系统提示词与压缩摘要，客户端不需要）；
//   - notice（规范明确 SHOULD NOT 回放）。
func (a *Agent) replayHistory(st *sessionState, sess *session.Session) {
	if sess == nil {
		return
	}
	// 压缩边界在它覆盖的第一条消息之前回放：客户端据此在时间线上画出
	// 「这里压缩过」。只在客户端声明 session.compaction 时发。
	boundary := sess.CompactBoundary
	boundarySent := boundary == nil || !a.supportsCompaction()

	for _, msg := range sess.Messages {
		if !boundarySent && msg.ID == boundary.CoverFromID {
			a.sendCompaction(st, boundary.ID, acp.CompactionCompleted)
			boundarySent = true
		}
		switch msg.Role {
		case types.RoleUser:
			if msg.Synthetic {
				continue
			}
			a.replayUserMessage(st, msg)
		case types.RoleAssistant:
			a.replayAssistantMessage(st, msg)
		case types.RoleTool:
			a.replayToolResult(st, msg)
		}
	}
}

func (a *Agent) replayUserMessage(st *sessionState, msg types.ModelMessage) {
	msgID := replayMessageID("user", msg.ID)
	if msg.Content.IsText {
		if msg.Content.Text == "" {
			return
		}
		a.sendUpdate(st, acp.NewMessageChunk(acp.UpdateUserMessageChunk, msgID, acp.TextBlock(msg.Content.Text)))
		return
	}
	for _, block := range msg.Content.Blocks {
		switch block.Type {
		case types.BlockText:
			if block.Text == "" {
				continue
			}
			a.sendUpdate(st, acp.NewMessageChunk(acp.UpdateUserMessageChunk, msgID, acp.TextBlock(block.Text)))
		case types.BlockImage:
			img := imageBlock(block)
			if img.Data == "" {
				// 没有数据（旧数据/被裁剪）：发一个空图片块只会让客户端显示破图。
				continue
			}
			a.sendUpdate(st, acp.NewMessageChunk(acp.UpdateUserMessageChunk, msgID, img))
		case types.BlockResourceLink:
			a.sendUpdate(st, acp.NewMessageChunk(acp.UpdateUserMessageChunk, msgID, acp.ContentBlock{
				Type: acp.ContentResourceLink,
				URI:  block.URI,
				Name: block.Name,
			}))
		}
	}
}

func (a *Agent) replayAssistantMessage(st *sessionState, msg types.ModelMessage) {
	msgID := replayMessageID("agent", msg.ID)
	thoughtID := replayMessageID("thought", msg.ID)

	if msg.Content.IsText {
		if msg.Content.Text != "" {
			a.sendUpdate(st, acp.NewMessageChunk(acp.UpdateAgentMessageChunk, msgID, acp.TextBlock(msg.Content.Text)))
		}
	} else {
		for _, block := range msg.Content.Blocks {
			switch block.Type {
			case types.BlockText:
				if block.Text == "" {
					continue
				}
				a.sendUpdate(st, acp.NewMessageChunk(acp.UpdateAgentMessageChunk, msgID, acp.TextBlock(block.Text)))
			case types.BlockReasoning:
				if block.Text == "" {
					continue
				}
				a.sendUpdate(st, acp.NewMessageChunk(acp.UpdateAgentThoughtChunk, thoughtID, acp.TextBlock(block.Text)))
			}
		}
	}

	// 工具调用在建卡时就标 completed：历史里的调用早已结束，
	// 让客户端显示「进行中」会误导用户。
	for _, call := range msg.ToolCalls {
		spec := specFor(call.Name)
		input := parseInput(string(call.Input))
		card := acp.NewToolCall(call.ID, spec.title(input), call.Name, spec.kind, acp.ToolStatusCompleted)
		if spec.locs != nil {
			card.Locations = spec.locs(input)
		}
		card.RawInput = rawOrNil(string(call.Input))
		st.markCard(call.ID)
		a.sendUpdate(st, card)
	}
}

func (a *Agent) replayToolResult(st *sessionState, msg types.ModelMessage) {
	if msg.ToolCallID == "" {
		return
	}
	if !st.hasCard(msg.ToolCallID) {
		// 历史里只有结果没有调用（旧数据/被裁剪）：补一张卡，
		// 否则客户端会丢弃这条孤儿更新。
		a.sendToolCall(st, types.ToolStartPayload{CallID: msg.ToolCallID, Name: "tool"})
	}
	// 历史里的工具结果没有结构化错误位（失败信息在正文里），
	// 一律按 completed 回放：显示「失败」会让用户以为历史轮次出过错。
	up := acp.NewToolCallUpdate(msg.ToolCallID, acp.ToolStatusCompleted)
	if text := msg.Content.PlainText(); text != "" {
		up.Content = []acp.ToolCallContent{acp.TextToolContent(truncateBytes(text, maxToolContentBytes))}
	}
	a.sendUpdate(st, up)
}

// replayMessageID 生成回放用的稳定消息 ID。
//
// 用内部消息 ID 而不是轮次 ID：同一会话多次 load 时客户端能据此去重，
// 不会把同一条历史消息画两遍。
func replayMessageID(kind, id string) string {
	if id == "" {
		return "msg_" + kind
	}
	return "msg_" + kind + "_" + id
}

// imageBlock 把内核图片块转成 ACP 图片块。
func imageBlock(block types.ContentBlock) acp.ContentBlock {
	data, mime := splitDataURL(block.DataURL)
	if mime == "" {
		mime = block.MediaType
	}
	return acp.ContentBlock{Type: acp.ContentImage, Data: data, MIMEType: mime}
}

// splitDataURL 拆出 base64 数据与 MIME 类型。
func splitDataURL(dataURL string) (data, mime string) {
	const prefix = "data:"
	if len(dataURL) < len(prefix) || dataURL[:len(prefix)] != prefix {
		return dataURL, ""
	}
	rest := dataURL[len(prefix):]
	semi := indexByte(rest, ';')
	if semi < 0 {
		return "", ""
	}
	mime = rest[:semi]
	rest = rest[semi+1:]
	const b64 = "base64,"
	if len(rest) >= len(b64) && rest[:len(b64)] == b64 {
		return rest[len(b64):], mime
	}
	return rest, mime
}

func indexByte(s string, b byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == b {
			return i
		}
	}
	return -1
}
