package ui

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 进入模型的附件在加载时就要压到预算内：2500px 宽的图缩到最长边 2000。
// 附件 DataURL 会持久化进会话 JSON，压缩必须发生在落盘之前。
func TestLoadAttachmentForModel_CompressesOversizedImage(t *testing.T) {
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

	att, err := loadAttachmentForModel(path)
	if err != nil {
		t.Fatalf("loadAttachmentForModel: %v", err)
	}
	if att.Kind != AttachmentImage {
		t.Fatalf("kind = %v, want image", att.Kind)
	}
	comma := strings.Index(att.DataURL, ",")
	if comma < 0 {
		t.Fatalf("attachment has no data URL: %q", att.DataURL)
	}
	raw, err := base64.StdEncoding.DecodeString(att.DataURL[comma+1:])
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
	if att.Size != int64(out.Len()) {
		t.Fatalf("attachment size = %d, want original file size %d", att.Size, out.Len())
	}
}

// 预算内的小图必须原样透传，不能因为走了一遍压缩阶梯就重编码。
func TestLoadAttachmentForModel_KeepsSmallImageBytes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "small.png")
	img := image.NewRGBA(image.Rect(0, 0, 64, 48))
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatalf("png encode: %v", err)
	}
	if err := os.WriteFile(path, out.Bytes(), 0o644); err != nil {
		t.Fatalf("write png: %v", err)
	}

	att, err := loadAttachmentForModel(path)
	if err != nil {
		t.Fatalf("loadAttachmentForModel: %v", err)
	}
	comma := strings.Index(att.DataURL, ",")
	raw, err := base64.StdEncoding.DecodeString(att.DataURL[comma+1:])
	if err != nil {
		t.Fatalf("decode data URL: %v", err)
	}
	if !bytes.Equal(raw, out.Bytes()) {
		t.Error("小图必须原样透传，不应重编码")
	}
}

// 预览路径（侧栏/文件管理器）必须走快速加载：原图原样内联，不做压缩。
// 否则打开一张 4K 图预览要等几百毫秒，而且看到的是压缩后的版本。
func TestLoadAttachment_PreviewKeepsOriginalBytes(t *testing.T) {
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

	att, err := loadAttachment(path)
	if err != nil {
		t.Fatalf("loadAttachment: %v", err)
	}
	comma := strings.Index(att.DataURL, ",")
	raw, err := base64.StdEncoding.DecodeString(att.DataURL[comma+1:])
	if err != nil {
		t.Fatalf("decode data URL: %v", err)
	}
	if !bytes.Equal(raw, out.Bytes()) {
		t.Error("预览路径必须原样内联，不应压缩")
	}
}
