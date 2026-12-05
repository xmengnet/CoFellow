package builtin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"liyp.cc/cofellow/internal/tools"
)

type recordingSink struct {
	images []tools.PreImage
}

func (r *recordingSink) CapturePreImage(_ context.Context, img tools.PreImage) {
	r.images = append(r.images, img)
}

// TestWriteTool_CapturesPreImage 覆盖写前镜像：已存在文件记录原内容，
// 新建文件记录「原本不存在」，撤销据此决定覆盖还是删除。
func TestWriteTool_CapturesPreImage(t *testing.T) {
	dir := t.TempDir()
	sink := &recordingSink{}
	ctx := tools.WithPreImageSink(context.Background(), sink)
	tool := &WriteTool{Root: dir}

	existing := filepath.Join(dir, "a.go")
	if err := os.WriteFile(existing, []byte("package old\n"), 0o600); err != nil {
		t.Fatalf("seed: %v", err)
	}
	input, _ := json.Marshal(WriteInput{FilePath: "a.go", Content: "package new\n"})
	if _, err := tool.Execute(ctx, input); err != nil {
		t.Fatalf("write existing: %v", err)
	}

	if len(sink.images) != 1 {
		t.Fatalf("expected 1 pre-image, got %d", len(sink.images))
	}
	img := sink.images[0]
	if !img.Existed || string(img.Data) != "package old\n" || img.Mode.Perm() != 0o600 {
		t.Fatalf("unexpected pre-image: %+v", img)
	}

	created, _ := json.Marshal(WriteInput{FilePath: "b.go", Content: "package created\n"})
	if _, err := tool.Execute(ctx, created); err != nil {
		t.Fatalf("write created: %v", err)
	}
	if len(sink.images) != 2 || sink.images[1].Existed {
		t.Fatalf("created file should capture Existed=false, got %+v", sink.images)
	}
}

// TestEditTool_CapturesPreEditContent 编辑走的是同一个 WriteTool 落盘，
// 写前镜像必须是编辑前的内容，而不是替换后的新内容。
func TestEditTool_CapturesPreEditContent(t *testing.T) {
	dir := t.TempDir()
	sink := &recordingSink{}
	ctx := tools.WithPreImageSink(context.Background(), sink)

	path := filepath.Join(dir, "a.go")
	if err := os.WriteFile(path, []byte("package a\n"), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}

	tool := &EditTool{Root: dir}
	input, _ := json.Marshal(EditInput{FilePath: "a.go", OldString: "package a", NewString: "package b"})
	if _, err := tool.Execute(ctx, input); err != nil {
		t.Fatalf("edit: %v", err)
	}

	if len(sink.images) != 1 {
		t.Fatalf("expected 1 pre-image, got %d", len(sink.images))
	}
	if string(sink.images[0].Data) != "package a\n" {
		t.Fatalf("pre-image = %q, want pre-edit content", sink.images[0].Data)
	}
}

// TestCapturePreImage_WithoutSinkIsNoop 宿主未配置快照时写入照常执行。
func TestCapturePreImage_WithoutSinkIsNoop(t *testing.T) {
	dir := t.TempDir()
	tool := &WriteTool{Root: dir}
	input, _ := json.Marshal(WriteInput{FilePath: "c.go", Content: "package c\n"})
	if _, err := tool.Execute(context.Background(), input); err != nil {
		t.Fatalf("write without sink: %v", err)
	}
}
