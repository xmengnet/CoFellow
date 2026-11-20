package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAppHome_IsolationAndCustomEnv(t *testing.T) {
	ResetAppHome()
	defer ResetAppHome()

	tmpDir, err := os.MkdirTemp("", "cofellow-env-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	// 1. 测试设置自定义路径
	SetCustomAppHome(tmpDir)
	if AppHome() != tmpDir {
		t.Fatalf("expected AppHome to be %s, got %s", tmpDir, AppHome())
	}

	// 2. 检查子目录计算是否完全属于专属目录，绝不包含 .zcode
	sessions := SessionsDir()
	if !strings.HasPrefix(sessions, tmpDir) || strings.Contains(sessions, ".zcode") {
		t.Fatalf("sessions dir contaminated: %s", sessions)
	}

	memories := MemoriesDir()
	if !strings.HasPrefix(memories, tmpDir) || strings.Contains(memories, ".zcode") {
		t.Fatalf("memories dir contaminated: %s", memories)
	}

	ws := DefaultWorkspaceDir()
	if !strings.HasPrefix(ws, tmpDir) || strings.Contains(ws, ".zcode") {
		t.Fatalf("default workspace dir contaminated: %s", ws)
	}

	// 3. 测试 EnsureDirectories 能正确建立文件结构
	if err := EnsureDirectories(); err != nil {
		t.Fatalf("EnsureDirectories failed: %v", err)
	}

	// 会话已全面迁移至 db.sqlite，不再创建 sessions/ 目录
	if _, err := os.Stat(filepath.Join(tmpDir, "memories")); os.IsNotExist(err) {
		t.Fatalf("memories dir was not created")
	}
	if _, err := os.Stat(filepath.Join(tmpDir, "workspace")); os.IsNotExist(err) {
		t.Fatalf("workspace dir was not created")
	}
}

func TestNewTaskWorkspaceDir(t *testing.T) {
	ResetAppHome()
	defer ResetAppHome()

	tmpDir := t.TempDir()
	SetCustomAppHome(tmpDir)

	taskDir1 := NewTaskWorkspaceDir()
	if !strings.HasPrefix(taskDir1, filepath.Join(tmpDir, "workspace")) {
		t.Fatalf("expected task dir inside workspace, got %s", taskDir1)
	}
	if _, err := os.Stat(taskDir1); os.IsNotExist(err) {
		t.Fatalf("task directory not created: %s", taskDir1)
	}
}
