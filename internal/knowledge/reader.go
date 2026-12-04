package knowledge

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const maxTextFileSize = 32 << 20 // 32MB

// textExtensions 是 P0 支持的纯文本类扩展名。
// DOCX/PDF 等二进制格式在 P2 通过独立的 DocumentProcessor 接入。
var textExtensions = map[string]struct{}{
	".md": {}, ".mdx": {}, ".markdown": {}, ".txt": {}, ".text": {},
	".go": {}, ".ts": {}, ".tsx": {}, ".js": {}, ".jsx": {}, ".py": {},
	".rs": {}, ".java": {}, ".c": {}, ".h": {}, ".cc": {}, ".cpp": {},
	".sql": {}, ".sh": {}, ".bash": {}, ".zsh": {}, ".json": {},
	".yaml": {}, ".yml": {}, ".toml": {}, ".ini": {}, ".csv": {},
	".html": {}, ".htm": {}, ".xml": {},
}

// IsTextPath 判断路径是否可被知识库导入。
//
// 名字沿用 P0 的「文本类」，但现在也包含 DOCX：它由纯 Go 的
// document.xml 提取处理，不依赖 CGO 或外部进程。
func IsTextPath(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	if _, ok := textExtensions[ext]; ok {
		return true
	}
	return ext == ".docx" || ext == ".pdf"
}

// IsDocxPath 判断是否为 DOCX。
func IsDocxPath(path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".docx")
}

// ReadDocument 读取一个可导入文件，返回纯文本。
//   - 文本类：直接读盘并规范化（去 BOM、CRLF→LF）；
//   - DOCX：解压 word/document.xml，按段落提取文本。
func ReadDocument(path string) (string, error) {
	if IsDocxPath(path) {
		return readDocxText(path)
	}
	if IsPDFPath(path) {
		return ReadPDFText(path)
	}
	return ReadTextFile(path)
}

// readDocxText 从 DOCX 的 word/document.xml 提取正文。
//
// DOCX 是 zip 包；正文在 word/document.xml，`<w:t>` 是文本节点，
// `<w:p>` 是段落。这里只认这两个结构——样式、表格、图片一律忽略，
// 目标是把文字喂给分块器，而不是还原版式。
// 安全性：只按名字取条目，不落盘、不跟随任何外部引用。
func readDocxText(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("stat %q: %w", path, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%q is a symlink; knowledge import requires a regular file", path)
	}
	if info.IsDir() {
		return "", fmt.Errorf("%q is a directory, not a file", path)
	}
	if info.Size() > maxTextFileSize {
		return "", fmt.Errorf("%q is too large (%d bytes, limit %d)", path, info.Size(), maxTextFileSize)
	}

	zr, err := zip.OpenReader(path)
	if err != nil {
		return "", fmt.Errorf("%q is not a valid DOCX (zip): %w", path, err)
	}
	defer zr.Close()

	var doc *zip.File
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			doc = f
			break
		}
	}
	if doc == nil {
		return "", fmt.Errorf("%q has no word/document.xml; is it a DOCX?", path)
	}
	rc, err := doc.Open()
	if err != nil {
		return "", fmt.Errorf("open document.xml: %w", err)
	}
	defer rc.Close()

	// 解压后可能远大于原文件：设一个上限，避免 zip bomb 把内存吃光。
	raw, err := io.ReadAll(io.LimitReader(rc, maxTextFileSize*4))
	if err != nil {
		return "", fmt.Errorf("read document.xml: %w", err)
	}

	text, err := extractDocxParagraphs(raw)
	if err != nil {
		return "", err
	}
	text = strings.ReplaceAll(strings.TrimPrefix(text, "\uFEFF"), "\r\n", "\n")
	if strings.TrimSpace(text) == "" {
		return "", fmt.Errorf("%q 没有可提取的文字（可能是扫描件或纯图片文档）", path)
	}
	return text, nil
}

// extractDocxParagraphs 解析 word/document.xml，按段落输出文本。
//
// 段落之间空一行：分块器的结构断点认识 `\n\n`，这样标题与正文能自然切开。
// `<w:tab/>` 与 `<w:br/>` 分别还原成制表符与换行。
func extractDocxParagraphs(raw []byte) (string, error) {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	var b strings.Builder
	var inText bool
	paragraphHasText := false

	flushParagraph := func() {
		if paragraphHasText {
			// 段落之间留空行：分块器的结构断点按 `\n\n` 识别段落，
			// 只写一个换行会把整篇拼成一块，标题也无法单独成块。
			b.WriteString("\n\n")
		}
		paragraphHasText = false
	}

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("parse document.xml: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "p":
				flushParagraph()
			case "t":
				inText = true
			case "tab":
				if paragraphHasText {
					b.WriteByte('\t')
				}
			case "br", "cr":
				if paragraphHasText {
					b.WriteByte('\n')
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inText = false
			case "p":
				flushParagraph()
			}
		case xml.CharData:
			if inText {
				if s := string(t); s != "" {
					b.WriteString(s)
					paragraphHasText = true
				}
			}
		}
	}
	return strings.TrimSpace(b.String()), nil
}

// ReadTextFile 读取一个文本文件并做最小规范化（去 BOM、CRLF→LF）。
// 拒绝目录、符号链接与超过 32MB 的文件。
func ReadTextFile(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("stat %q: %w", path, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%q is a symlink; knowledge import requires a regular file", path)
	}
	if info.IsDir() {
		return "", fmt.Errorf("%q is a directory, not a file", path)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%q is not a regular file", path)
	}
	if info.Size() > maxTextFileSize {
		return "", fmt.Errorf("%q is too large (%d bytes, limit %d)", path, info.Size(), maxTextFileSize)
	}

	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open %q: %w", path, err)
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxTextFileSize+1))
	if err != nil {
		return "", fmt.Errorf("read %q: %w", path, err)
	}
	if len(data) > maxTextFileSize {
		return "", fmt.Errorf("%q exceeds %d bytes", path, maxTextFileSize)
	}
	if !utf8.Valid(data) {
		return "", fmt.Errorf("%q is not valid UTF-8 text", path)
	}

	content := strings.TrimPrefix(string(data), "\uFEFF")
	content = strings.ReplaceAll(content, "\r\n", "\n")
	return content, nil
}

// ImportFile 读取文本文件并导入知识库。
func (s *Service) ImportFile(ctx context.Context, kbID, path string) (*Item, error) {
	if !IsTextPath(path) {
		return nil, fmt.Errorf("unsupported knowledge file type %q", filepath.Ext(path))
	}
	content, err := ReadDocument(path)
	if err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	return s.importContent(ctx, kbID, filepath.Base(path), ItemTypeFile, abs, filepath.Base(path), content)
}
