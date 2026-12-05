package webapi

import (
	"os"
	"path/filepath"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

func TestPathWithinRoot(t *testing.T) {
	root := t.TempDir()
	inside := filepath.Join(root, "shot.png")
	if err := os.WriteFile(inside, []byte("png"), 0o644); err != nil {
		t.Fatalf("write inside: %v", err)
	}
	if !pathWithinRoot(inside, root) {
		t.Fatal("file inside root must be allowed")
	}

	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatalf("write outside: %v", err)
	}
	if pathWithinRoot(outside, root) {
		t.Fatal("file outside root must be rejected")
	}

	// 软链逃逸：链接本身在 root 内，但目标在 root 外。
	link := filepath.Join(root, "link.txt")
	if err := os.Symlink(outside, link); err == nil {
		if pathWithinRoot(link, root) {
			t.Fatal("symlink escaping root must be rejected")
		}
	}

	if pathWithinRoot(filepath.Join(root, "missing.png"), root) {
		t.Fatal("missing file must be rejected")
	}
	if pathWithinRoot(inside, filepath.Join(root, "nope")) {
		t.Fatal("missing root must be rejected")
	}
}

// TestFindSessionArtifactAssistantImages 验证模型直出图片可按约定 callID 找到，
// 且不会与工具产物互相串：Web 端拼 URL 时不会误取工具截图。
func TestFindSessionArtifactAssistantImages(t *testing.T) {
	generated := types.ToolArtifact{ID: "generated-1.png", Kind: "image", Path: "/tmp/generated-1.png"}
	shot := types.ToolArtifact{ID: "shot-1.png", Kind: "image", Path: "/tmp/shot-1.png"}
	history := []types.ModelMessage{
		{Role: types.RoleAssistant, Artifacts: []types.ToolArtifact{generated}},
		{Role: types.RoleTool, ToolCallID: "call_shot", Artifacts: []types.ToolArtifact{shot}},
	}

	got, ok := findSessionArtifact(history, assistantArtifactCallID, "generated-1.png")
	if !ok || got.Path != generated.Path {
		t.Fatalf("assistant artifact = %+v, ok=%v", got, ok)
	}
	if _, ok := findSessionArtifact(history, assistantArtifactCallID, "shot-1.png"); ok {
		t.Fatal("tool artifact must not be reachable through the generated callID")
	}
	if _, ok := findSessionArtifact(history, "call_shot", "generated-1.png"); ok {
		t.Fatal("assistant artifact must not be reachable through a tool callID")
	}
	if _, ok := findSessionArtifact(history, "call_shot", "shot-1.png"); !ok {
		t.Fatal("tool artifact must still resolve through its own callID")
	}
}
