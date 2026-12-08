package builtin

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/tools"
)

// writeTestPNG 在 dir 下落一张指定尺寸的 PNG，返回路径。
func writeTestPNG(t *testing.T, dir, name string, width, height int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 128, A: 255})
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

// TestReadTool_ImageReturnsArtifact 验证 read 命中图片时登记产物并返回文字摘要。
//
// 这是「模型能主动看图」的入口：内核随后把产物里的图片拼成合成 user 消息，
// 模型才真正看到像素。若这条链路只返回文字、没登记产物，模型就什么也看不见。
func TestReadTool_ImageReturnsArtifact(t *testing.T) {
	config.SetCustomAppHome(t.TempDir())
	defer config.ResetAppHome()

	dir := t.TempDir()
	path := writeTestPNG(t, dir, "shot.png", 320, 200)

	sink := tools.NewArtifactSink()
	ctx := tools.WithArtifactSink(tools.ContextWithSession(context.Background(), "sess-read-image"), sink)

	out, err := (&ReadTool{}).Execute(ctx, mustJSON(t, ReadInput{FilePath: path}))
	if err != nil {
		t.Fatalf("read image: %v", err)
	}
	if !strings.Contains(out, "已读取图片") {
		t.Errorf("摘要缺少标识: %q", out)
	}
	if !strings.Contains(out, "320x200") {
		t.Errorf("摘要应包含尺寸: %q", out)
	}

	items := sink.Items()
	if len(items) != 1 {
		t.Fatalf("artifacts = %d, want 1", len(items))
	}
	artifact := items[0]
	if artifact.Kind != "image" || artifact.MIME != "image/png" {
		t.Fatalf("artifact = %+v", artifact)
	}
	if artifact.Width != 320 || artifact.Height != 200 {
		t.Errorf("artifact 尺寸 = %dx%d, want 320x200", artifact.Width, artifact.Height)
	}
	// 产物必须落在会话产物目录：Web/手机端按 /api/artifacts/{session}/... 取图，
	// 只有落在该目录内才被允许读取。
	root := config.ArtifactsDir("sess-read-image")
	if !strings.HasPrefix(artifact.Path, root) {
		t.Errorf("产物路径 %q 不在会话产物目录 %q 下", artifact.Path, root)
	}
	if _, err := os.Stat(artifact.Path); err != nil {
		t.Errorf("产物文件不存在: %v", err)
	}
}

// TestReadTool_ImageDowngradesOversizedDimension 验证大图会被缩放后再登记产物。
func TestReadTool_ImageDowngradesOversizedDimension(t *testing.T) {
	config.SetCustomAppHome(t.TempDir())
	defer config.ResetAppHome()

	dir := t.TempDir()
	path := writeTestPNG(t, dir, "big.png", 2400, 1200)

	sink := tools.NewArtifactSink()
	ctx := tools.WithArtifactSink(tools.ContextWithSession(context.Background(), "sess-big-image"), sink)

	out, err := (&ReadTool{}).Execute(ctx, mustJSON(t, ReadInput{FilePath: path}))
	if err != nil {
		t.Fatalf("read image: %v", err)
	}
	if !strings.Contains(out, "已按模型预算压缩") {
		t.Errorf("摘要应提示图片被压缩: %q", out)
	}
	items := sink.Items()
	if len(items) != 1 {
		t.Fatalf("artifacts = %d, want 1", len(items))
	}
	if longest := max(items[0].Width, items[0].Height); longest > tools.ReadImageMaxDimension {
		t.Errorf("产物最长边 = %d, 上限 %d", longest, tools.ReadImageMaxDimension)
	}
}

// TestReadTool_RejectsBinaryExtensions 验证二进制后缀在 stat 之前被拒绝。
func TestReadTool_RejectsBinaryExtensions(t *testing.T) {
	dir := t.TempDir()
	for _, ext := range []string{".zip", ".exe", ".so", ".wasm"} {
		path := filepath.Join(dir, "payload"+ext)
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}
		_, err := (&ReadTool{}).Execute(context.Background(), mustJSON(t, ReadInput{FilePath: path}))
		if err == nil {
			t.Errorf("%s 应被拒绝", ext)
			continue
		}
		if !strings.Contains(err.Error(), "binary") {
			t.Errorf("%s 的错误应说明是二进制文件: %v", ext, err)
		}
	}
}

// TestReadTool_RejectsDeviceFiles 验证设备文件被拒绝（读 /dev/zero 会读爆内存）。
func TestReadTool_RejectsDeviceFiles(t *testing.T) {
	_, err := (&ReadTool{}).Execute(context.Background(), mustJSON(t, ReadInput{FilePath: "/dev/zero"}))
	if err == nil {
		t.Fatal("/dev/zero 应被拒绝")
	}
	if !strings.Contains(err.Error(), "device") {
		t.Errorf("错误应说明是设备文件: %v", err)
	}
}

// TestReadTool_RejectsBinaryContentWithoutExtension 验证无后缀的二进制文件按内容拒绝。
func TestReadTool_RejectsBinaryContentWithoutExtension(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "blob")
	if err := os.WriteFile(path, []byte("text\x00binary\x00data"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	_, err := (&ReadTool{}).Execute(context.Background(), mustJSON(t, ReadInput{FilePath: path}))
	if err == nil {
		t.Fatal("含 NUL 的文件应被拒绝")
	}
	if !strings.Contains(err.Error(), "NUL") {
		t.Errorf("错误应说明含 NUL 字节: %v", err)
	}
}

// TestReadTool_TextUnaffected 确保文本读取路径没被新分支破坏。
func TestReadTool_TextUnaffected(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hello.txt")
	if err := os.WriteFile(path, []byte("line one\nline two\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	out, err := (&ReadTool{}).Execute(context.Background(), mustJSON(t, ReadInput{FilePath: path}))
	if err != nil {
		t.Fatalf("read text: %v", err)
	}
	if !strings.Contains(out, "line one") {
		t.Errorf("文本内容缺失: %q", out)
	}
	// 文本路径不应产生任何产物。
	sink := tools.NewArtifactSink()
	ctx := tools.WithArtifactSink(context.Background(), sink)
	if _, err := (&ReadTool{}).Execute(ctx, mustJSON(t, ReadInput{FilePath: path})); err != nil {
		t.Fatalf("read text again: %v", err)
	}
	if items := sink.Items(); len(items) != 0 {
		t.Errorf("文本读取不应产生产物，得到 %d 个", len(items))
	}
}

// TestReadTool_ImageCorruptStillErrors 验证损坏的图片文件给出明确错误而不是乱码正文。
func TestReadTool_ImageCorruptStillErrors(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "broken.png")
	if err := os.WriteFile(path, []byte("not really a png"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	_, err := (&ReadTool{}).Execute(context.Background(), mustJSON(t, ReadInput{FilePath: path}))
	if err == nil {
		t.Fatal("损坏的图片应报错")
	}
	if !strings.Contains(err.Error(), "image") {
		t.Errorf("错误应提及图片: %v", err)
	}
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return raw
}

// TestReadTool_NonVisionModelAdmitsBlindness 验证非视觉模型会被告知「你看不到这张图」。
//
// 这是最重要的一条正确性断言：回灌只对视觉模型生效，若工具仍只说
// 「已读取图片」，模型会基于尺寸信息编造画面内容——比报错危险得多。
func TestReadTool_NonVisionModelAdmitsBlindness(t *testing.T) {
	config.SetCustomAppHome(t.TempDir())
	defer config.ResetAppHome()

	dir := t.TempDir()
	path := writeTestPNG(t, dir, "shot.png", 64, 64)

	ctx := tools.ContextWithVision(context.Background(), false)
	out, err := (&ReadTool{}).Execute(ctx, mustJSON(t, ReadInput{FilePath: path}))
	if err != nil {
		t.Fatalf("read image: %v", err)
	}
	if !strings.Contains(out, "不支持图片输入") {
		t.Errorf("非视觉模型必须被告知看不到图: %q", out)
	}

	// 视觉模型则不出现这句（避免无谓噪声）。
	ctx = tools.ContextWithVision(context.Background(), true)
	out, err = (&ReadTool{}).Execute(ctx, mustJSON(t, ReadInput{FilePath: path}))
	if err != nil {
		t.Fatalf("read image: %v", err)
	}
	if strings.Contains(out, "不支持图片输入") {
		t.Errorf("视觉模型不应出现「看不到」提示: %q", out)
	}

	// 未知（未注入）时不臆断。
	out, err = (&ReadTool{}).Execute(context.Background(), mustJSON(t, ReadInput{FilePath: path}))
	if err != nil {
		t.Fatalf("read image: %v", err)
	}
	if strings.Contains(out, "不支持图片输入") {
		t.Errorf("未注入视觉能力时不应臆断: %q", out)
	}
}
