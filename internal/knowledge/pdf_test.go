package knowledge

import (
	"bytes"
	"compress/zlib"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// buildPDF 生成一个最小可解析的 PDF（单页、Helvetica、若干文本行）。
// 测试不依赖外部 fixture，CI 与本地都能跑。
func buildPDF(t *testing.T, lines []string) string {
	t.Helper()
	var content bytes.Buffer
	content.WriteString("BT /F1 12 Tf 72 720 Td 14 TL\n")
	for _, line := range lines {
		esc := strings.NewReplacer(`\`, `\\`, "(", `\(`, ")", `\)`).Replace(line)
		fmt.Fprintf(&content, "(%s) Tj T*\n", esc)
	}
	content.WriteString("ET")

	var compressed bytes.Buffer
	zw := zlib.NewWriter(&compressed)
	if _, err := zw.Write(content.Bytes()); err != nil {
		t.Fatalf("compress: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zlib: %v", err)
	}

	objs := [][]byte{
		[]byte("<< /Type /Catalog /Pages 2 0 R >>"),
		[]byte("<< /Type /Pages /Kids [3 0 R] /Count 1 >>"),
		[]byte("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>"),
		[]byte("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"),
		append([]byte(fmt.Sprintf("<< /Length %d /Filter /FlateDecode >>\nstream\n", compressed.Len())), append(compressed.Bytes(), []byte("\nendstream")...)...),
	}

	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objs))
	for i, obj := range objs {
		offsets[i] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n", i+1)
		out.Write(obj)
		out.WriteString("\nendobj\n")
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n", len(objs)+1)
	out.WriteString("0000000000 65535 f \n")
	for _, off := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)

	path := filepath.Join(t.TempDir(), "doc.pdf")
	if err := os.WriteFile(path, out.Bytes(), 0o644); err != nil {
		t.Fatalf("write pdf: %v", err)
	}
	return path
}

func TestReadPDFText_ExtractsWithSpaces(t *testing.T) {
	path := buildPDF(t, []string{
		"Travel Policy",
		"Hotel limit is 600 CNY per night.",
	})
	text, err := ReadPDFText(path)
	if err != nil {
		t.Fatalf("ReadPDFText: %v", err)
	}
	// 空格必须保留：rsc.io/pdf 会在解析时丢弃空格，这里锁定不会回退。
	if !strings.Contains(text, "Travel Policy") {
		t.Errorf("word spacing lost: %q", text)
	}
	if !strings.Contains(text, "600 CNY") {
		t.Errorf("numbers lost: %q", text)
	}
	if !strings.Contains(text, "第 1 页") {
		t.Errorf("page marker missing: %q", text)
	}
}

func TestReadPDFText_RejectsNonPDF(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.pdf")
	if err := os.WriteFile(path, []byte("not a pdf"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadPDFText(path); err == nil {
		t.Fatal("expected an error for a non-PDF file")
	}
}

func TestImportPDF_IndexedAndSearchable(t *testing.T) {
	path := buildPDF(t, []string{"Reimbursement Policy", "Submit invoices within 10 days."})
	svc := newTestService(t)
	ctx := context.Background()
	base, _ := svc.CreateBase(ctx, "pdf", "")
	item, err := svc.ImportFile(ctx, base.ID, path)
	if err != nil {
		t.Fatalf("ImportFile(pdf): %v", err)
	}
	if !strings.Contains(item.Content, "invoices") {
		t.Errorf("imported content = %q", item.Content)
	}
	hits, err := svc.Search(ctx, "invoices", SearchOptions{BaseIDs: []string{base.ID}, TopK: 3})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("PDF content should be searchable")
	}
}

func TestIsTextPath_AcceptsPDF(t *testing.T) {
	if !IsTextPath("A.PDF") {
		t.Error("PDF should be importable now")
	}
}

// TestReadPDFText_RecoversFromPanic 损坏的 PDF 不能把整个应用带崩。
//
// 导入在后台协程执行，解析库 panic 会直接终止进程；
// ReadPDFText 必须兜底转成普通错误。
func TestReadPDFText_RecoversFromPanic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "broken.pdf")
	// 合法 PDF 头 + 垃圾内容：足以让解析器进入异常路径。
	if err := os.WriteFile(path, []byte("%PDF-1.7\n\x00\x01\x02garbage"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 不断言具体错误：只要不 panic、返回 error 即可。
	if _, err := ReadPDFText(path); err == nil {
		t.Error("broken PDF should return an error")
	}
}
