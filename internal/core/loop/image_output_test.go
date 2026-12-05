package loop

import (
	"context"
	"encoding/base64"
	"os"
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// TestTurnLoop_PersistsGeneratedImages 验证模型直出的图片被落到会话产物目录，
// 并挂在 assistant 消息的 Artifacts 上（不进入正文、不进入 tool_result）。
func TestTurnLoop_PersistsGeneratedImages(t *testing.T) {
	config.SetCustomAppHome(t.TempDir())
	defer config.ResetAppHome()

	payload := base64.StdEncoding.EncodeToString([]byte("generated-png"))
	mock := &mockModelClient{steps: []*ModelStepResponse{{
		Text: "画好了",
		Images: []types.ContentBlock{{
			Type:      types.BlockImage,
			MediaType: "image/png",
			DataURL:   "data:image/png;base64," + payload,
			Name:      "cat.png",
		}},
	}}}

	l := NewTurnLoop(tools.NewRegistry(), mock, TurnLoopOptions{MaxSteps: 3})
	history, err := l.ExecuteTurn(context.Background(), "画只猫", nil)
	if err != nil {
		t.Fatalf("ExecuteTurn: %v", err)
	}

	var assistant *types.ModelMessage
	for i := range history {
		if history[i].Role == types.RoleAssistant {
			assistant = &history[i]
		}
	}
	if assistant == nil {
		t.Fatal("没有 assistant 消息")
	}
	if assistant.Content.Text != "画好了" {
		t.Errorf("正文 = %q，图片不应污染正文", assistant.Content.Text)
	}
	if len(assistant.Artifacts) != 1 {
		t.Fatalf("artifacts = %+v", assistant.Artifacts)
	}
	artifact := assistant.Artifacts[0]
	if artifact.Kind != "image" || artifact.MIME != "image/png" {
		t.Errorf("artifact = %+v", artifact)
	}
	raw, err := os.ReadFile(artifact.Path)
	if err != nil || string(raw) != "generated-png" {
		t.Fatalf("落盘内容 = %q, err=%v", raw, err)
	}
}

// TestTurnLoop_ImageOnlyResponseIsNotEmpty 纯图片回复没有正文/tool call，
// 但它是有效产出，不能被「空响应」守卫判成失败。
func TestTurnLoop_ImageOnlyResponseIsNotEmpty(t *testing.T) {
	config.SetCustomAppHome(t.TempDir())
	defer config.ResetAppHome()

	payload := base64.StdEncoding.EncodeToString([]byte("only-image"))
	mock := &mockModelClient{steps: []*ModelStepResponse{{
		Images: []types.ContentBlock{{
			Type:      types.BlockImage,
			MediaType: "image/png",
			DataURL:   "data:image/png;base64," + payload,
		}},
	}}}

	l := NewTurnLoop(tools.NewRegistry(), mock, TurnLoopOptions{MaxSteps: 3})
	history, err := l.ExecuteTurn(context.Background(), "画只猫", nil)
	if err != nil {
		t.Fatalf("ExecuteTurn: %v", err)
	}
	if len(history) == 0 {
		t.Fatal("历史为空")
	}
	last := history[len(history)-1]
	if last.Role != types.RoleAssistant || len(last.Artifacts) != 1 {
		t.Fatalf("last = %+v", last)
	}
}
