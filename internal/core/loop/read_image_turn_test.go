package loop

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/internal/tools/builtin"
)

// newTestPNG 造一张小 PNG 并落盘，返回路径。
func newTestPNG(t *testing.T, dir, name string, width, height int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 100, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png encode: %v", err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write png: %v", err)
	}
	return path
}

// TestTurnLoop_ReadImageReachesModel 是「模型能主动看图」的端到端断言。
//
// 链路：模型调 read(<图片路径>) → read 登记产物 → 内核把产物图片拼成
// Synthetic user 消息塞回历史 → 下一步请求里带上 image block。
// 只要任何一环断掉，模型就永远看不到用户说的那张图。
func TestTurnLoop_ReadImageReachesModel(t *testing.T) {
	config.SetCustomAppHome(t.TempDir())
	defer config.ResetAppHome()

	dir := t.TempDir()
	imagePath := newTestPNG(t, dir, "diagram.png", 120, 90)

	reg := tools.NewRegistry()
	if err := reg.Register(&builtin.ReadTool{}); err != nil {
		t.Fatalf("register read: %v", err)
	}

	mock := &recordingModelClient{mockModelClient: mockModelClient{steps: []*ModelStepResponse{
		{ToolCalls: []types.ModelToolCall{
			{ID: "c1", Name: "read", Input: RawJSON(map[string]any{"file_path": imagePath})},
		}},
		{Text: "图中是一个三层的调用链路。"},
	}}}
	l := NewTurnLoop(reg, mock, TurnLoopOptions{MaxSteps: 3, ToolImages: true})

	history, err := l.ExecuteTurn(context.Background(), "看一下这张图 "+imagePath, nil)
	if err != nil {
		t.Fatalf("ExecuteTurn: %v", err)
	}

	// 1. tool 消息只含文字摘要，不含图片块（兼容矩阵要求）。
	var toolMsg *types.ModelMessage
	for i := range history {
		if history[i].Role == types.RoleTool && history[i].ToolCallID == "c1" {
			toolMsg = &history[i]
		}
	}
	if toolMsg == nil {
		t.Fatal("未找到 read 的 tool 结果")
	}
	if toolMsg.Content.HasBlocks() {
		t.Errorf("tool 结果不应带内容块（会把图片塞进 tool_result）: %+v", toolMsg.Content.Blocks)
	}
	if !strings.Contains(toolMsg.Content.PlainText(), "已读取图片") {
		t.Errorf("tool 摘要缺失: %q", toolMsg.Content.PlainText())
	}
	if len(toolMsg.Artifacts) != 1 || toolMsg.Artifacts[0].Kind != "image" {
		t.Fatalf("tool 产物 = %+v", toolMsg.Artifacts)
	}

	// 2. 历史里必须有一条 synthetic user 消息带真正的 image block。
	var imageMsg *types.ModelMessage
	for i := range history {
		m := &history[i]
		if m.Role != types.RoleUser || !m.Synthetic || !m.Content.HasBlocks() {
			continue
		}
		for _, b := range m.Content.Blocks {
			if b.Type == types.BlockImage {
				imageMsg = m
				break
			}
		}
	}
	if imageMsg == nil {
		t.Fatal("图片未回灌：模型这一轮看不到任何图像")
	}
	var imgBlock types.ContentBlock
	for _, b := range imageMsg.Content.Blocks {
		if b.Type == types.BlockImage {
			imgBlock = b
			break
		}
	}
	if !strings.HasPrefix(imgBlock.DataURL, "data:image/png;base64,") {
		t.Errorf("image block data URL 前缀不对: %.40q", imgBlock.DataURL)
	}
	if imgBlock.MediaType != "image/png" {
		t.Errorf("mediaType = %q, want image/png", imgBlock.MediaType)
	}

	// 3. 第二次模型请求必须真的带上这张图。
	// 回灌发生在 tool 批次结算之后，因此第二次 Chat 能收到带 image 的消息；
	// mock 把这几次请求的历史记下来供断言。
	if len(mock.seen) < 2 {
		t.Fatalf("模型请求数 = %d, want >= 2", len(mock.seen))
	}
	if !historyContainsImageBlock(mock.seen[1]) {
		t.Fatal("第二次请求的历史里没有 image block：回灌没进请求")
	}
}

// TestTurnLoop_ReadImageNonVisionModelSkipsEcho 验证非视觉模型不回灌图片，
// 且在 tool 摘要里如实声明「你看不到这张图」。
func TestTurnLoop_ReadImageNonVisionModelSkipsEcho(t *testing.T) {
	config.SetCustomAppHome(t.TempDir())
	defer config.ResetAppHome()

	dir := t.TempDir()
	imagePath := newTestPNG(t, dir, "chart.png", 40, 40)

	reg := tools.NewRegistry()
	if err := reg.Register(&builtin.ReadTool{}); err != nil {
		t.Fatalf("register read: %v", err)
	}

	mock := &mockModelClient{steps: []*ModelStepResponse{
		{ToolCalls: []types.ModelToolCall{
			{ID: "c1", Name: "read", Input: RawJSON(map[string]any{"file_path": imagePath})},
		}},
		{Text: "我看不到图，但文件存在。"},
	}}
	l := NewTurnLoop(reg, mock, TurnLoopOptions{MaxSteps: 3, ToolImages: false})

	history, err := l.ExecuteTurn(context.Background(), "看看这张图", nil)
	if err != nil {
		t.Fatalf("ExecuteTurn: %v", err)
	}

	for _, m := range history {
		if m.Role == types.RoleUser && m.Synthetic && m.Content.HasBlocks() {
			for _, b := range m.Content.Blocks {
				if b.Type == types.BlockImage {
					t.Fatal("非视觉模型不应收到图片回灌")
				}
			}
		}
	}

	var toolText string
	for i := range history {
		if history[i].Role == types.RoleTool && history[i].ToolCallID == "c1" {
			toolText = history[i].Content.PlainText()
		}
	}
	if !strings.Contains(toolText, "不支持图片输入") {
		t.Errorf("非视觉模型的 tool 摘要必须声明看不到图: %q", toolText)
	}
}

// recordingModelClient 在 mockModelClient 基础上记录每次请求的历史快照。
//
// 为什么需要：回灌的正确性只有「模型真的收到了图」才算验证通过，
// 单看返回的历史不足以证明——请求组装时还可能把图片过滤掉。
type recordingModelClient struct {
	mockModelClient
	seen [][]types.ModelMessage
}

func (m *recordingModelClient) Chat(ctx context.Context, messages []types.ModelMessage, toolDefs []tools.ToolMetadata) (*ModelStepResponse, error) {
	m.seen = append(m.seen, append([]types.ModelMessage(nil), messages...))
	return m.mockModelClient.Chat(ctx, messages, toolDefs)
}

// historyContainsImageBlock 判断一次请求的历史里是否有图片内容块。
func historyContainsImageBlock(history []types.ModelMessage) bool {
	for _, m := range history {
		if !m.Content.HasBlocks() {
			continue
		}
		for _, b := range m.Content.Blocks {
			if b.Type == types.BlockImage {
				return true
			}
		}
	}
	return false
}
