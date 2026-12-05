package filecheckpoint

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// 编译期保证 Store 能直接作为工具的写前镜像接收器。
var _ tools.PreImageSink = (*Store)(nil)

func captureCtx(sessionID, callID string) context.Context {
	ctx := tools.ContextWithSession(context.Background(), sessionID)
	ctx = tools.ContextWithCallID(ctx, callID)
	return types.ContextWithTurnID(ctx, "turn-1")
}

// TestStore_RestoreEditedFile 写前镜像要能按字节还原内容与权限位。
func TestStore_RestoreEditedFile(t *testing.T) {
	store := NewStore(t.TempDir())
	path := filepath.Join(t.TempDir(), "a.go")
	if err := os.WriteFile(path, []byte("package v1\n"), 0o600); err != nil {
		t.Fatalf("seed file: %v", err)
	}

	store.CapturePreImage(captureCtx("sess", "call-1"), tools.PreImage{
		Path: path, Data: []byte("package v1\n"), Existed: true, Mode: 0o600,
	})
	if err := os.WriteFile(path, []byte("package v2\n"), 0o644); err != nil {
		t.Fatalf("write edited: %v", err)
	}

	available, undone := store.Status("sess", []string{"call-1"})
	if !available || undone {
		t.Fatalf("expected available before restore, got available=%v undone=%v", available, undone)
	}

	results, err := store.Restore("sess", []string{"call-1"})
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if len(results) != 1 || results[0].Err != nil || !results[0].Existed {
		t.Fatalf("unexpected results: %+v", results)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read restored: %v", err)
	}
	if string(data) != "package v1\n" {
		t.Fatalf("content = %q, want pre-image", data)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat restored: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, want 0600", info.Mode().Perm())
	}

	available, undone = store.Status("sess", []string{"call-1"})
	if available || !undone {
		t.Fatalf("expected undone after restore, got available=%v undone=%v", available, undone)
	}
	// 重复撤销不能再次覆盖（此时文件可能已被用户改过）。
	if again, err := store.Restore("sess", []string{"call-1"}); err != nil || len(again) != 0 {
		t.Fatalf("second restore should be a no-op, got %+v err=%v", again, err)
	}
}

// TestStore_RestoreCreatedFileRemovesIt 本轮新建的文件撤销后应被删除。
func TestStore_RestoreCreatedFileRemovesIt(t *testing.T) {
	store := NewStore(t.TempDir())
	path := filepath.Join(t.TempDir(), "new.go")
	store.CapturePreImage(captureCtx("sess", "call-new"), tools.PreImage{Path: path})

	if err := os.WriteFile(path, []byte("package created\n"), 0o644); err != nil {
		t.Fatalf("write created: %v", err)
	}
	if _, err := store.Restore("sess", []string{"call-new"}); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("created file should be removed, stat err=%v", err)
	}
}

// TestStore_RestoreUsesEarliestPreImage 同一文件本轮多次写入时，
// 还原到本轮第一次写入前的状态，而不是最后一次。
func TestStore_RestoreUsesEarliestPreImage(t *testing.T) {
	store := NewStore(t.TempDir())
	path := filepath.Join(t.TempDir(), "multi.go")
	if err := os.WriteFile(path, []byte("v1"), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}

	store.CapturePreImage(captureCtx("sess", "call-1"), tools.PreImage{
		Path: path, Data: []byte("v1"), Existed: true, Mode: 0o644,
	})
	if err := os.WriteFile(path, []byte("v2"), 0o644); err != nil {
		t.Fatalf("write v2: %v", err)
	}
	store.CapturePreImage(captureCtx("sess", "call-2"), tools.PreImage{
		Path: path, Data: []byte("v2"), Existed: true, Mode: 0o644,
	})
	if err := os.WriteFile(path, []byte("v3"), 0o644); err != nil {
		t.Fatalf("write v3: %v", err)
	}

	if _, err := store.Restore("sess", []string{"call-1", "call-2"}); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(data) != "v1" {
		t.Fatalf("content = %q, want earliest pre-image v1", data)
	}
}

// TestStore_IgnoresCallsWithoutIdentity 没有会话/调用 ID 的写入不归档：
// 这类记录永远匹配不上某一轮，存下来只会占空间。
func TestStore_IgnoresCallsWithoutIdentity(t *testing.T) {
	store := NewStore(t.TempDir())
	path := filepath.Join(t.TempDir(), "a.go")
	if err := os.WriteFile(path, []byte("v1"), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}

	store.CapturePreImage(context.Background(), tools.PreImage{Path: path, Data: []byte("v1"), Existed: true})
	if available, _ := store.Status("", []string{"call-1"}); available {
		t.Fatal("capture without identity must not be stored")
	}
}

// TestStore_SessionsAreIsolated 快照按会话隔离，别的会话不能撤销本会话的改动。
func TestStore_SessionsAreIsolated(t *testing.T) {
	store := NewStore(t.TempDir())
	path := filepath.Join(t.TempDir(), "a.go")
	if err := os.WriteFile(path, []byte("v1"), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	store.CapturePreImage(captureCtx("sess-a", "call-1"), tools.PreImage{
		Path: path, Data: []byte("v1"), Existed: true, Mode: 0o644,
	})

	available, undone := store.Status("sess-b", []string{"call-1"})
	if available || undone {
		t.Fatalf("other session must not see snapshots, got %v/%v", available, undone)
	}
	results, err := store.Restore("sess-b", []string{"call-1"})
	if err != nil || len(results) != 0 {
		t.Fatalf("other session restore must be a no-op, got %+v err=%v", results, err)
	}
}
