package model

import (
	"context"
	"errors"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// testImageMessage 构造一条只含一张图片的用户消息；size 是 data URL 的字节数。
func testImageMessage(role types.RoleType, name string, size int, synthetic bool) types.ModelMessage {
	payload := "data:image/png;base64," + strings.Repeat("A", max(0, size-len("data:image/png;base64,")))
	return types.ModelMessage{
		Role:      role,
		Synthetic: synthetic,
		Content: types.ModelMessageContent{Blocks: []types.ContentBlock{{
			Type:      types.BlockImage,
			MediaType: "image/png",
			Name:      name,
			DataURL:   payload,
		}}},
	}
}

func countImageBlocks(messages []types.ModelMessage) int {
	count := 0
	for _, m := range messages {
		for _, b := range m.Content.Blocks {
			if b.Type == types.BlockImage {
				count++
			}
		}
	}
	return count
}

func countOmittedNotes(messages []types.ModelMessage) int {
	count := 0
	for _, m := range messages {
		for _, b := range m.Content.Blocks {
			if b.Type == types.BlockText && strings.Contains(b.Text, "Media omitted from provider request") {
				count++
			}
		}
	}
	return count
}

// 未超预算时投影必须原样返回，不能因为「有媒体」就动历史。
func TestProjectMediaBudget_UnderBudgetKeepsEverything(t *testing.T) {
	messages := []types.ModelMessage{
		testImageMessage(types.RoleUser, "a.png", 1000, false),
		testHistoryMessage(types.RoleAssistant, "ok"),
		testImageMessage(types.RoleUser, "b.png", 1000, false),
	}
	got, err := projectMediaBudget(messages, 10_000)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if countImageBlocks(got) != 2 || countOmittedNotes(got) != 0 {
		t.Fatalf("under budget should keep both images, got images=%d notes=%d", countImageBlocks(got), countOmittedNotes(got))
	}
}

// 超预算时按新近程度保留：最新的历史图片留下，最老的降级成占位符。
func TestProjectMediaBudget_DropsOldestFirst(t *testing.T) {
	messages := []types.ModelMessage{
		testImageMessage(types.RoleUser, "old.png", 4000, false),
		testHistoryMessage(types.RoleAssistant, "ok"),
		testImageMessage(types.RoleUser, "new.png", 4000, false),
	}
	got, err := projectMediaBudget(messages, 5000)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if countImageBlocks(got) != 1 {
		t.Fatalf("expected exactly one retained image, got %d", countImageBlocks(got))
	}
	if countOmittedNotes(got) != 1 {
		t.Fatalf("expected one omitted note, got %d", countOmittedNotes(got))
	}
	// 保留的必须是新的那张。
	if got[2].Content.Blocks[0].Type != types.BlockImage || got[2].Content.Blocks[0].Name != "new.png" {
		t.Fatalf("newest image should be retained, got %+v", got[2].Content.Blocks[0])
	}
	if got[0].Content.Blocks[0].Type != types.BlockText {
		t.Fatalf("oldest image should be replaced by text, got %+v", got[0].Content.Blocks[0])
	}
}

// 最新真实用户消息是当前轮输入，即使超预算也不能丢。
func TestProjectMediaBudget_ProtectsLatestRealUserMessage(t *testing.T) {
	messages := []types.ModelMessage{
		testImageMessage(types.RoleUser, "old.png", 4000, false),
		testHistoryMessage(types.RoleAssistant, "ok"),
		testImageMessage(types.RoleUser, "current.png", 4000, false),
	}
	got, err := projectMediaBudget(messages, 5000)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got[2].Content.Blocks[0].Type != types.BlockImage {
		t.Fatalf("latest real user image must be protected, got %+v", got[2].Content.Blocks[0])
	}
}

// 合成 user 消息（工具图片回灌）不算当前轮输入，超预算时可以被裁。
func TestProjectMediaBudget_SyntheticUserMediaIsNotProtected(t *testing.T) {
	messages := []types.ModelMessage{
		testImageMessage(types.RoleUser, "tool.png", 4000, true),
		testHistoryMessage(types.RoleAssistant, "ok"),
		testHistoryMessage(types.RoleUser, "继续"),
	}
	got, err := projectMediaBudget(messages, 1000)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if countImageBlocks(got) != 0 || countOmittedNotes(got) != 1 {
		t.Fatalf("synthetic tool image should be omitted, got images=%d notes=%d", countImageBlocks(got), countOmittedNotes(got))
	}
}

// 当前轮媒体自己就超预算时必须报错，不能静默丢图让模型答非所问。
func TestProjectMediaBudget_CurrentAttachmentsTooLarge(t *testing.T) {
	messages := []types.ModelMessage{
		testHistoryMessage(types.RoleAssistant, "ok"),
		testImageMessage(types.RoleUser, "huge.png", 9000, false),
	}
	_, err := projectMediaBudget(messages, 5000)
	if !errors.Is(err, ErrCurrentAttachmentsTooLarge) {
		t.Fatalf("expected ErrCurrentAttachmentsTooLarge, got %v", err)
	}
}

// 文本块与 URI 引用不占媒体预算，投影不能碰它们。
func TestProjectMediaBudget_LeavesTextAndReferencesAlone(t *testing.T) {
	messages := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.ModelMessageContent{Blocks: []types.ContentBlock{
			{Type: types.BlockText, Text: "看这张图"},
			{Type: types.BlockFile, MediaType: "text/plain", Name: "a.txt", URI: "/tmp/a.txt", Text: "hello"},
			{Type: types.BlockImage, MediaType: "image/png", Name: "ref.png", URI: "/tmp/ref.png"},
		}}},
	}
	got, err := projectMediaBudget(messages, 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	blocks := got[0].Content.Blocks
	if blocks[0].Type != types.BlockText || blocks[0].Text != "看这张图" {
		t.Fatalf("text block changed: %+v", blocks[0])
	}
	if blocks[1].Type != types.BlockFile || blocks[1].Text != "hello" {
		t.Fatalf("file block changed: %+v", blocks[1])
	}
	if blocks[2].Type != types.BlockImage {
		t.Fatalf("image without data URL should not be counted as media: %+v", blocks[2])
	}
}

// 占位符必须带上媒体类型与名字，模型才知道这里原本是什么。
func TestProjectMediaBudget_PlaceholderMentionsMedia(t *testing.T) {
	messages := []types.ModelMessage{
		testImageMessage(types.RoleUser, "shot.png", 4000, false),
		testHistoryMessage(types.RoleAssistant, "ok"),
		testHistoryMessage(types.RoleUser, "继续"),
	}
	got, err := projectMediaBudget(messages, 1000)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	text := got[0].Content.Blocks[0].Text
	if !strings.Contains(text, "image/png") || !strings.Contains(text, "shot.png") {
		t.Fatalf("placeholder should mention media type and name, got %q", text)
	}
}

// 集成断言：三个协议的 buildRequestBody 必须真的调用媒体预算。
// 只测 projectMediaBudget 本身挡不住「重构请求组装时把调用删了」。
func TestBuildRequestBody_AppliesMediaBudget(t *testing.T) {
	client := NewClient(Config{BaseURL: "http://example.com", Model: "mock"}, nil)
	huge := "data:image/png;base64," + strings.Repeat("A", DefaultRequestMediaBudgetBytes+1024)
	messages := []types.ModelMessage{
		{Role: types.RoleUser, Content: types.ModelMessageContent{Blocks: []types.ContentBlock{
			{Type: types.BlockImage, MediaType: "image/png", Name: "old.png", DataURL: huge},
		}}},
		{Role: types.RoleAssistant, Content: types.NewTextContent("ok")},
		{Role: types.RoleUser, Content: types.NewTextContent("继续")},
	}
	body, err := client.buildRequestBody(context.Background(), messages, nil, true)
	if err != nil {
		t.Fatalf("build body: %v", err)
	}
	if !strings.Contains(string(body), "Media omitted from provider request") {
		t.Fatal("request body should contain the media-omitted placeholder")
	}
	if strings.Contains(string(body), strings.Repeat("A", 1024)) {
		t.Fatal("oversized historical image should not be sent")
	}
}
