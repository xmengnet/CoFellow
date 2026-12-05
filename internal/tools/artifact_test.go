package tools

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"liyp.cc/cofellow/internal/config"
)

// TestSaveGeneratedImage 验证模型图片落盘：data URL 解码、命名净化、产物元数据。
func TestSaveGeneratedImage(t *testing.T) {
	config.SetCustomAppHome(t.TempDir())
	defer config.ResetAppHome()

	payload := base64.StdEncoding.EncodeToString([]byte("png-bytes"))
	ctx := ContextWithSession(context.Background(), "sess/../escape")

	artifact, err := SaveGeneratedImage(ctx, "data:image/png;base64,"+payload, "../../evil.png")
	if err != nil {
		t.Fatalf("SaveGeneratedImage: %v", err)
	}
	if artifact.Kind != "image" || artifact.MIME != "image/png" {
		t.Fatalf("artifact = %+v", artifact)
	}
	if artifact.Name != "evil.png" {
		t.Errorf("name = %q，路径片段必须被剥离", artifact.Name)
	}
	// Web/手机端按 /api/artifacts/{session}/{generated}/{id} 取图，ID 不能为空。
	if artifact.ID != "evil.png" {
		t.Errorf("id = %q，应为目录内唯一的文件名", artifact.ID)
	}
	wantDir := config.ArtifactsDir("sess/../escape")
	if filepath.Dir(artifact.Path) != wantDir {
		t.Errorf("path dir = %q, want %q", filepath.Dir(artifact.Path), wantDir)
	}
	raw, err := os.ReadFile(artifact.Path)
	if err != nil || string(raw) != "png-bytes" {
		t.Fatalf("落盘内容 = %q, err=%v", raw, err)
	}
}

// TestSaveGeneratedImageRejectsNonDataURL 验证远程 URL 不被下载。
func TestSaveGeneratedImageRejectsNonDataURL(t *testing.T) {
	config.SetCustomAppHome(t.TempDir())
	defer config.ResetAppHome()

	ctx := ContextWithSession(context.Background(), "s1")
	if _, err := SaveGeneratedImage(ctx, "https://example.com/a.png", "a.png"); err == nil {
		t.Fatal("远程 URL 应被拒绝（MVP 不发起额外外网请求）")
	}
	if _, err := SaveGeneratedImage(ctx, "data:image/png,notbase64", "a.png"); err == nil {
		t.Fatal("非 base64 data URL 应被拒绝")
	}
}

// TestSaveGeneratedImageDoesNotOverwrite 验证同名图片不会覆盖历史产物：
// 模型每轮都会给出 generated-1.png 这类重复名字，覆盖会让旧消息指向新图。
func TestSaveGeneratedImageDoesNotOverwrite(t *testing.T) {
	config.SetCustomAppHome(t.TempDir())
	defer config.ResetAppHome()

	ctx := ContextWithSession(context.Background(), "s1")
	encode := func(s string) string {
		return "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte(s))
	}

	first, err := SaveGeneratedImage(ctx, encode("first"), "generated-1.png")
	if err != nil {
		t.Fatalf("first: %v", err)
	}
	second, err := SaveGeneratedImage(ctx, encode("second"), "generated-1.png")
	if err != nil {
		t.Fatalf("second: %v", err)
	}
	if first.Path == second.Path {
		t.Fatalf("同名图片被覆盖：%s", first.Path)
	}
	if filepath.Base(second.Path) != "generated-1-2.png" {
		t.Errorf("second name = %q, want generated-1-2.png", filepath.Base(second.Path))
	}
	if raw, err := os.ReadFile(first.Path); err != nil || string(raw) != "first" {
		t.Fatalf("first content = %q, err=%v", raw, err)
	}
}
