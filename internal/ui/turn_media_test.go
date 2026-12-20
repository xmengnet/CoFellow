package ui

import (
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// 轮末图片只汇总 browser 截图；read 等普通工具读到的图片留在工具卡，
// 避免同一张图在工具卡、预览卡片、轮末 gallery 里重复出现。
func TestTurnImageArtifactsOnlyBrowser(t *testing.T) {
	m := &ChatMessageItem{Parts: []MessagePart{
		{Kind: PartTool, Tool: &ToolDisplayItem{
			ToolName: "read",
			Artifacts: []types.ToolArtifact{{
				Kind: "image", Path: "/tmp/read.png",
			}},
		}},
		{Kind: PartTool, Tool: &ToolDisplayItem{
			ToolName: "browser",
			Artifacts: []types.ToolArtifact{{
				Kind: "image", Path: "/tmp/browser.png",
			}},
		}},
	}}
	got := turnImageArtifacts(m)
	if len(got) != 1 || got[0].Path != "/tmp/browser.png" {
		t.Fatalf("turn media = %#v, want only browser screenshot", got)
	}
}
