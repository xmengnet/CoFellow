package plugin

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestUnzipAndActivate(t *testing.T) {
	tmpDir := t.TempDir()

	// 1. 构造一个内存 Zip 包
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	// 添加 .claude-plugin/plugin.json
	fManifest, err := zw.Create(".claude-plugin/plugin.json")
	if err != nil {
		t.Fatalf("create zip file entry failed: %v", err)
	}
	_, _ = fManifest.Write([]byte(`{"name":"zip-plugin","version":"1.0.0"}`))

	// 添加 skills/echo/SKILL.md
	fSkill, err := zw.Create("skills/echo/SKILL.md")
	if err != nil {
		t.Fatalf("create zip file entry failed: %v", err)
	}
	_, _ = fSkill.Write([]byte("---\nname: echo\ndescription: test\n---\nHello"))

	if err := zw.Close(); err != nil {
		t.Fatalf("close zip failed: %v", err)
	}

	zipPath := filepath.Join(tmpDir, "plugin.zip")
	if err := os.WriteFile(zipPath, buf.Bytes(), 0644); err != nil {
		t.Fatalf("write zip failed: %v", err)
	}

	// 2. 解包并激活
	targetDir := filepath.Join(tmpDir, "installed", "zip-plugin")
	if err := ExtractZipAndActivate(zipPath, targetDir); err != nil {
		t.Fatalf("ExtractZipAndActivate failed: %v", err)
	}

	// 3. 校验目标目录
	m, err := LoadManifestFromDir(targetDir)
	if err != nil {
		t.Fatalf("LoadManifestFromDir failed: %v", err)
	}
	if m.Name != "zip-plugin" || m.Version != "1.0.0" {
		t.Errorf("unexpected manifest: %+v", m)
	}

	skillPath := filepath.Join(targetDir, "skills", "echo", "SKILL.md")
	if _, err := os.Stat(skillPath); err != nil {
		t.Errorf("expected skill file to exist: %v", err)
	}
}

func TestDownloadWithSHA256(t *testing.T) {
	content := []byte("hello plugin zip content")
	hasher := sha256.New()
	hasher.Write(content)
	expectedHash := hex.EncodeToString(hasher.Sum(nil))

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(content)
	}))
	defer server.Close()

	dl := NewDownloader(5 * time.Second)

	// 正确的 SHA256
	filePath, err := dl.DownloadToTemp(context.Background(), server.URL, expectedHash)
	if err != nil {
		t.Fatalf("DownloadToTemp failed: %v", err)
	}
	defer os.Remove(filePath)

	readBack, _ := os.ReadFile(filePath)
	if string(readBack) != string(content) {
		t.Errorf("download content mismatch")
	}

	// 错误的 SHA256，应该返回错误并清理
	_, err = dl.DownloadToTemp(context.Background(), server.URL, "bad-hash")
	if err == nil {
		t.Errorf("expected sha256 mismatch error, got nil")
	}
}
