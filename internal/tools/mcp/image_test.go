package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/tools"
)

// pngBase64 造一张 width×height 的纯色 PNG 并返回 base64。
func pngBase64(t *testing.T, width, height int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, color.RGBA{R: 10, G: 200, B: 120, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png encode: %v", err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

// TestAbsorbMCPImage_SavesArtifact 验证 MCP image 内容落成产物并给出路径。
//
// 原版（core/src/mcp/image-normalization.ts）对第三方 MCP 图片不内联、
// 只落 artifact 并把路径写进结果；模型据此知道图在哪里。
func TestAbsorbMCPImage_SavesArtifact(t *testing.T) {
	config.SetCustomAppHome(t.TempDir())
	defer config.ResetAppHome()

	sink := tools.NewArtifactSink()
	ctx := tools.WithArtifactSink(tools.ContextWithSession(context.Background(), "sess-mcp"), sink)

	out := absorbMCPImage(ctx, "mcp__browser__screenshot", pngBase64(t, 120, 80), "image/png")
	if !strings.Contains(out, "MCP 图片已保存为产物") {
		t.Errorf("输出应说明图片已落产物: %q", out)
	}
	if !strings.Contains(out, "120x80") {
		t.Errorf("输出应含尺寸: %q", out)
	}

	items := sink.Items()
	if len(items) != 1 {
		t.Fatalf("artifacts = %d, want 1", len(items))
	}
	if items[0].Kind != "image" || items[0].MIME != "image/png" {
		t.Fatalf("artifact = %+v", items[0])
	}
	if _, err := os.Stat(items[0].Path); err != nil {
		t.Errorf("产物文件不存在: %v", err)
	}
	if !strings.HasPrefix(items[0].Path, config.ArtifactsDir("sess-mcp")) {
		t.Errorf("产物应落在会话产物目录: %q", items[0].Path)
	}
}

// TestAbsorbMCPImage_AcceptsDataURL 验证服务端直接给 data URL 也能处理。
func TestAbsorbMCPImage_AcceptsDataURL(t *testing.T) {
	config.SetCustomAppHome(t.TempDir())
	defer config.ResetAppHome()

	sink := tools.NewArtifactSink()
	ctx := tools.WithArtifactSink(tools.ContextWithSession(context.Background(), "sess-mcp-dataurl"), sink)

	dataURL := "data:image/png;base64," + pngBase64(t, 16, 16)
	out := absorbMCPImage(ctx, "shot", dataURL, "image/png")
	if strings.Contains(out, "omitted") {
		t.Errorf("data URL 应被正常吸收: %q", out)
	}
	if len(sink.Items()) != 1 {
		t.Fatalf("artifacts = %d, want 1", len(sink.Items()))
	}
}

// TestAbsorbMCPImage_DegradesOnBadBase64 验证坏数据降级成说明而不是报错。
//
// MCP 图片拿不到不该让整个工具调用失败：同一次结果里的文本才算主体。
func TestAbsorbMCPImage_DegradesOnBadBase64(t *testing.T) {
	out := absorbMCPImage(context.Background(), "shot", "!!!not-base64!!!", "image/png")
	if !strings.Contains(out, "omitted") {
		t.Errorf("坏 base64 应降级成说明: %q", out)
	}
}

// TestAbsorbMCPImage_PrefersMagicBytes 验证 MIME 标签不可信时按魔数纠正。
func TestAbsorbMCPImage_PrefersMagicBytes(t *testing.T) {
	config.SetCustomAppHome(t.TempDir())
	defer config.ResetAppHome()

	sink := tools.NewArtifactSink()
	ctx := tools.WithArtifactSink(tools.ContextWithSession(context.Background(), "sess-mcp-magic"), sink)

	// 声明成 JPEG，实际是 PNG：扩展名必须跟着真实格式走，否则预览解码失败。
	absorbMCPImage(ctx, "shot", pngBase64(t, 8, 8), "image/jpeg")
	items := sink.Items()
	if len(items) != 1 {
		t.Fatalf("artifacts = %d, want 1", len(items))
	}
	if items[0].MIME != "image/png" {
		t.Errorf("MIME = %q, want image/png", items[0].MIME)
	}
	if !strings.HasSuffix(items[0].Path, ".png") {
		t.Errorf("扩展名应与真实格式一致: %q", items[0].Path)
	}
}

// TestSanitizeMCPToolName 覆盖文件名净化。
func TestSanitizeMCPToolName(t *testing.T) {
	cases := map[string]string{
		"mcp__browser__screenshot": "mcp__browser__screenshot",
		"a/b c":                    "a-b-c",
		"  ":                       "mcp-image",
		"":                         "mcp-image",
	}
	for in, want := range cases {
		if got := sanitizeMCPToolName(in); got != want {
			t.Errorf("sanitizeMCPToolName(%q) = %q, want %q", in, got, want)
		}
	}
}
