package knowledge

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImportFile_NormalizesAndIndexes(t *testing.T) {
	svc := newTestService(t)
	ctx := context.Background()
	base, err := svc.CreateBase(ctx, "文件导入", "")
	if err != nil {
		t.Fatalf("CreateBase() error = %v", err)
	}

	path := filepath.Join(t.TempDir(), "手册.md")
	content := "\uFEFF# 值班制度\r\n\r\n夜间值班补贴为每晚 200 元。\r\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	item, err := svc.ImportFile(ctx, base.ID, path)
	if err != nil {
		t.Fatalf("ImportFile() error = %v", err)
	}
	if item.ItemType != ItemTypeFile {
		t.Errorf("item type = %q, want %q", item.ItemType, ItemTypeFile)
	}
	if strings.Contains(item.Content, "\r") {
		t.Error("content should have CRLF normalized to LF")
	}
	if strings.HasPrefix(item.Content, "\uFEFF") {
		t.Error("content should have the BOM stripped")
	}

	hits, err := svc.Search(ctx, "夜间值班补贴", SearchOptions{BaseIDs: []string{base.ID}, TopK: 5})
	if err != nil {
		t.Fatalf("Search() error = %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("expected imported file to be searchable")
	}
}

func TestReadTextFile_RejectsUnsupported(t *testing.T) {
	if IsTextPath("a.exe") {
		t.Fatal("executables must stay unsupported")
	}
	if !IsTextPath("a.MD") {
		t.Fatal("extension matching should be case-insensitive")
	}
	if _, err := ReadTextFile("/definitely/not/exists.md"); err == nil {
		t.Fatal("expected an error for a missing file")
	}
}

// buildDocx 生成一个最小 DOCX（zip 里只有 word/document.xml）用于测试。
func buildDocx(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "doc.docx")
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create docx: %v", err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("word/document.xml")
	if err != nil {
		t.Fatalf("create entry: %v", err)
	}
	xmlBody := `<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:body>` + body + `</w:body></w:document>`
	if _, err := w.Write([]byte(xmlBody)); err != nil {
		t.Fatalf("write xml: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	_ = f.Close()
	return path
}

// DOCX 由纯 Go 解压 document.xml 提取：段落空行分隔，可被分块器识别。
func TestImportDocx_ExtractsParagraphs(t *testing.T) {
	path := buildDocx(t, `<w:p><w:r><w:t># 差旅制度</w:t></w:r></w:p>
<w:p><w:r><w:t>住宿费标准为每晚 600 元。</w:t></w:r></w:p>
<w:p><w:r><w:t>需提前在 OA 提交申请。</w:t></w:r></w:p>`)

	content, err := ReadDocument(path)
	if err != nil {
		t.Fatalf("ReadDocument: %v", err)
	}
	if !strings.Contains(content, "差旅制度") || !strings.Contains(content, "600 元") {
		t.Fatalf("DOCX text not extracted: %q", content)
	}
	// 段落之间留空行，供结构分块识别。
	if !strings.Contains(content, "\n\n") {
		t.Errorf("paragraphs should be separated by a blank line: %q", content)
	}

	svc := newTestService(t)
	base, _ := svc.CreateBase(context.Background(), "docx", "")
	item, err := svc.ImportFile(context.Background(), base.ID, path)
	if err != nil {
		t.Fatalf("ImportFile(docx): %v", err)
	}
	if !strings.Contains(item.Content, "住宿费") {
		t.Errorf("imported content = %q", item.Content)
	}
	hits, err := svc.Search(context.Background(), "住宿费", SearchOptions{BaseIDs: []string{base.ID}, TopK: 3})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("DOCX content should be searchable after import")
	}
}

// 不是 zip 的 .docx 要给出明确错误，而不是「不是 UTF-8」这种误导。
func TestImportDocx_RejectsCorruptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.docx")
	if err := os.WriteFile(path, []byte("not a zip"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadDocument(path); err == nil {
		t.Fatal("expected an error for a corrupt DOCX")
	}
}

// IsTextPath 现在也接受 DOCX —— 文件选择器与导入校验共用它。
func TestIsTextPath_AcceptsDocx(t *testing.T) {
	if !IsTextPath("A.DOCX") {
		t.Error("DOCX should be importable")
	}
	if !IsTextPath("a.pdf") {
		t.Error("PDF should be importable")
	}
	if IsTextPath("a.exe") {
		t.Error("executables must stay unsupported")
	}
}
