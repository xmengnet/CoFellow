package web

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"zcode-go/internal/config"
)

type AttachmentMeta struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	MimeType  string    `json:"mimeType"`
	Path      string    `json:"path"` // 本地安全绝对路径 (供 Agent 工具直接访问)
	URL       string    `json:"url"`  // 前端直连读取 URL
	CreatedAt time.Time `json:"createdAt"`
}

// handleAttachments 接收前端上传的多模态附件 (图片、文档等)
func (s *Server) handleAttachments(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	// 限制上传请求体大小为 32MB
	const maxUploadSize = 32 * 1024 * 1024
	if err := r.ParseMultipartForm(maxUploadSize); err != nil {
		writeError(w, http.StatusBadRequest, "file size exceeds 32MB limit or invalid multipart form")
		return
	}

	files := r.MultipartForm.File["file"]
	if len(files) == 0 {
		// 容错：允许用 files 字段名
		files = r.MultipartForm.File["files"]
	}
	if len(files) == 0 {
		writeError(w, http.StatusBadRequest, "no file provided in form")
		return
	}

	attachmentsDir := filepath.Join(config.AppHome(), "attachments")
	if err := os.MkdirAll(attachmentsDir, 0755); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create attachments directory")
		return
	}

	results := make([]AttachmentMeta, 0, len(files))

	for _, fileHeader := range files {
		file, err := fileHeader.Open()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}

		randBytes := make([]byte, 4)
		_, _ = rand.Read(randBytes)
		ext := filepath.Ext(fileHeader.Filename)
		cleanBase := strings.TrimSuffix(filepath.Base(fileHeader.Filename), ext)
		id := fmt.Sprintf("att_%d_%s", time.Now().Unix(), hex.EncodeToString(randBytes))
		safeFileName := fmt.Sprintf("%s_%s%s", id, cleanBase, ext)
		targetPath := filepath.Join(attachmentsDir, safeFileName)

		outFile, err := os.Create(targetPath)
		if err != nil {
			file.Close()
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}

		written, err := io.Copy(outFile, file)
		file.Close()
		outFile.Close()

		if err != nil {
			_ = os.Remove(targetPath)
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}

		mimeType := fileHeader.Header.Get("Content-Type")
		if mimeType == "" {
			mimeType = mime.TypeByExtension(ext)
		}
		if mimeType == "" {
			mimeType = "application/octet-stream"
		}

		results = append(results, AttachmentMeta{
			ID:        id,
			Name:      fileHeader.Filename,
			Size:      written,
			MimeType:  mimeType,
			Path:      targetPath,
			URL:       fmt.Sprintf("/api/attachments/%s", id),
			CreatedAt: time.Now(),
		})
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"attachments": results,
		"count":       len(results),
	})
}

// handleAttachmentByID 服务上传的附件静态资源（供前端预览展示）
func (s *Server) handleAttachmentByID(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	id := strings.TrimPrefix(r.URL.Path, "/api/attachments/")
	if id == "" {
		writeError(w, http.StatusBadRequest, "attachment id required")
		return
	}

	attachmentsDir := filepath.Join(config.AppHome(), "attachments")
	entries, err := os.ReadDir(attachmentsDir)
	if err != nil {
		writeError(w, http.StatusNotFound, "attachment not found")
		return
	}

	var foundPath string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), id) {
			foundPath = filepath.Join(attachmentsDir, entry.Name())
			break
		}
	}

	if foundPath == "" {
		writeError(w, http.StatusNotFound, "attachment not found")
		return
	}

	http.ServeFile(w, r, foundPath)
}
