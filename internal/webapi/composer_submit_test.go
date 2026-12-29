package webapi

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/session"
	"liyp.cc/cofellow/internal/skills"
)

// TestComposerPromptExpansion 覆盖成功路径的展开与内容块组装。
//
// 不走 HTTP submit：成功提交会启动后台轮次，测试环境没有 buddy DB 会 panic；
// handler 只是在同一组 helper 外面加错误映射，拒绝路径由下面的 HTTP 用例覆盖。
func TestComposerPromptExpansion(t *testing.T) {
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatalf("write main.go: %v", err)
	}

	skillList := []*skills.Skill{{
		Name:    "review",
		Path:    filepath.Join(ws, "skills", "review", "SKILL.md"),
		Content: "CHECK AUTH",
		Enabled: true,
	}}
	prompt := "/review check @main.go"
	expanded, err := expandComposerPrompt(prompt, skillList, nil)
	if err != nil {
		t.Fatalf("expand: %v", err)
	}
	if !strings.Contains(expanded, `Load and execute skill "review"`) || !strings.Contains(expanded, "CHECK AUTH") {
		t.Fatalf("expanded text missing skill template: %q", expanded)
	}
	if !strings.Contains(expanded, "@main.go") {
		t.Fatalf("expanded text should keep the original mention: %q", expanded)
	}

	mentions := resolveComposerMentions(ws, expanded)
	if len(mentions) != 1 || mentions[0].Name != "main.go" {
		t.Fatalf("mentions = %+v, want main.go", mentions)
	}
	if mentions[0].Text != "package main\n" {
		t.Fatalf("mention text = %q, want file body", mentions[0].Text)
	}

	content := buildComposerContent(expanded, nil, mentions)
	if content.IsText {
		t.Fatalf("content should be multimodal blocks, got text: %q", content.Text)
	}
	var textBlock, fileBlock *types.ContentBlock
	for i := range content.Blocks {
		switch content.Blocks[i].Type {
		case types.BlockText:
			textBlock = &content.Blocks[i]
		case types.BlockFile:
			fileBlock = &content.Blocks[i]
		}
	}
	if textBlock == nil || !strings.Contains(textBlock.Text, "CHECK AUTH") {
		t.Fatalf("text block missing expanded prompt: %+v", content.Blocks)
	}
	if fileBlock == nil || fileBlock.Name != "main.go" || fileBlock.Text != "package main\n" {
		t.Fatalf("file block = %+v, want main.go with body", fileBlock)
	}
}

// TestComposerPromptRejectsLocalCommand 覆盖本地 app 命令与停用技能的业务拒绝。
func TestComposerPromptRejectsLocalCommand(t *testing.T) {
	if _, err := expandComposerPrompt("/new", nil, nil); err == nil || !strings.Contains(err.Error(), "app command") {
		t.Fatalf("/new err = %v, want app command error", err)
	}

	disabled := []*skills.Skill{{Name: "paused", Content: "x", Enabled: false}}
	if _, err := expandComposerPrompt("$paused", disabled, nil); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("$paused err = %v, want disabled error", err)
	}

	// 未知技能保留原文，按普通文本发送。
	got, err := expandComposerPrompt("$unknown", nil, nil)
	if err != nil || got != "$unknown" {
		t.Fatalf("$unknown = %q, %v; want unchanged", got, err)
	}
}

func TestWebServer_SubmitRejectsAppCommand(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ts := httptest.NewServer(server.mux)
	defer ts.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	createResp, err := client.Post(ts.URL+"/api/sessions", "application/json", strings.NewReader(`{"title":"composer"}`))
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	var sess session.Session
	if err := json.NewDecoder(createResp.Body).Decode(&sess); err != nil {
		t.Fatalf("decode session: %v", err)
	}
	createResp.Body.Close()

	body, _ := json.Marshal(map[string]any{"text": "/new"})
	resp, err := client.Do(mustRequest(t, http.MethodPost, ts.URL+"/api/sessions/"+sess.ID+"/submit", body))
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("/new status = %d, want 400", resp.StatusCode)
	}
}

func TestWebServer_WorkspaceFilesAndCommands(t *testing.T) {
	server, cleanup := setupTestServer(t)
	defer cleanup()

	ws := server.cfg.WorkspacePath
	_ = os.MkdirAll(filepath.Join(ws, "src"), 0o755)
	_ = os.MkdirAll(filepath.Join(ws, "node_modules"), 0o755)
	for path, body := range map[string]string{
		"main.go":             "package main",
		"src/util.go":         "package src",
		"node_modules/dep.js": "ignored",
	} {
		full := filepath.Join(ws, filepath.FromSlash(path))
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}

	ts := httptest.NewServer(server.mux)
	defer ts.Close()
	client := &http.Client{Timeout: 5 * time.Second}

	resp, err := client.Get(ts.URL + "/api/workspace/files?query=util")
	if err != nil {
		t.Fatalf("GET files: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("files status = %d", resp.StatusCode)
	}
	var files struct {
		Files []struct {
			Path  string `json:"path"`
			IsDir bool   `json:"isDir"`
		} `json:"files"`
		Count int `json:"count"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&files); err != nil {
		t.Fatalf("decode files: %v", err)
	}
	if files.Count != 1 || files.Files[0].Path != "src/util.go" {
		t.Fatalf("files = %+v, want only src/util.go", files)
	}

	resp, err = client.Get(ts.URL + "/api/workspace/files")
	if err != nil {
		t.Fatalf("GET files all: %v", err)
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(&files); err != nil {
		t.Fatalf("decode all files: %v", err)
	}
	paths := make(map[string]bool)
	for _, f := range files.Files {
		paths[f.Path] = true
	}
	if !paths["main.go"] || !paths["src"] || !paths["src/util.go"] {
		t.Fatalf("flat index missing entries: %+v", files.Files)
	}
	if paths["node_modules"] || paths["node_modules/dep.js"] {
		t.Fatalf("ignored dir leaked into index: %+v", files.Files)
	}

	cmdResp, err := client.Get(ts.URL + "/api/commands")
	if err != nil {
		t.Fatalf("GET commands: %v", err)
	}
	cmdResp.Body.Close()
	if cmdResp.StatusCode != http.StatusOK {
		t.Fatalf("commands status = %d", cmdResp.StatusCode)
	}
}

// 上传图片在拼消息前必须压到模型预算内：2500px 宽的图要缩到最长边 2000。
// 不压的话 base64 会原样落进会话 JSON，之后每一步都重传一次。
func TestBuildComposerContent_CompressesOversizedImage(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "wide.png")
	img := image.NewRGBA(image.Rect(0, 0, 2500, 100))
	buf := make([]byte, 2500*100*4)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("rand: %v", err)
	}
	img.Pix = buf
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatalf("png encode: %v", err)
	}
	if err := os.WriteFile(path, out.Bytes(), 0o644); err != nil {
		t.Fatalf("write png: %v", err)
	}

	content := buildComposerContent("看图", []AttachmentMeta{{
		ID: "a1", Name: "wide.png", MimeType: "image/png", Path: path, Size: int64(out.Len()),
	}}, nil)
	if len(content.Blocks) != 2 || content.Blocks[1].Type != types.BlockImage {
		t.Fatalf("expected text + image blocks, got %+v", content.Blocks)
	}
	dataURL := content.Blocks[1].DataURL
	comma := strings.Index(dataURL, ",")
	if comma < 0 {
		t.Fatalf("image block has no data URL: %q", dataURL)
	}
	raw, err := base64.StdEncoding.DecodeString(dataURL[comma+1:])
	if err != nil {
		t.Fatalf("decode data URL: %v", err)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("decode image: %v", err)
	}
	if cfg.Width > 2000 {
		t.Fatalf("image width = %d, want <= 2000", cfg.Width)
	}
	if len(raw) >= out.Len() {
		t.Fatalf("compressed image should be smaller: %d >= %d", len(raw), out.Len())
	}
}
