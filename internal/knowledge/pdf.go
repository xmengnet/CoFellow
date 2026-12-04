package knowledge

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ledongthuc/pdf"
)

// ReadPDFText 提取文本型 PDF 的正文。
//
// 只做文字提取，不还原版式：按页拼接 GetPlainText 的结果，页之间留空行并
// 加一个页标记（便于定位来源）。扫描件（整页图片）会得到空文本，此时返回
// 明确错误提示需要 OCR，而不是导入一个空条目。
//
// 为什么用 github.com/ledongthuc/pdf 而不是 rsc.io/pdf：后者的实现会在解析
// 时**丢弃空格字形**（page.go 里 `if ch != ' '` 直接跳过），英文 PDF 提取出来
// 是 "TravelPolicy" 这种粘连文本，检索会失效。前者保留空格与换行。
// 两者都是纯 Go 实现，不引入 CGO。
//
// 解析第三方 PDF 库遇到损坏/恶意文件可能 panic；导入在后台协程执行，
// panic 会直接终止整个应用，所以这里兜底转成普通错误。
func ReadPDFText(path string) (text string, err error) {
	defer func() {
		if r := recover(); r != nil {
			text = ""
			err = fmt.Errorf("%q 解析失败（PDF 可能已损坏）: %v", path, r)
		}
	}()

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
	if info.Size() == 0 {
		return "", fmt.Errorf("%q is empty", path)
	}

	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open %q: %w", path, err)
	}
	defer f.Close()

	// NewReader 需要文件大小：传 0 会让它拒绝读取。
	r, err := pdf.NewReader(f, info.Size())
	if err != nil {
		return "", fmt.Errorf("%q is not a readable PDF: %w", path, err)
	}

	var b strings.Builder
	pagesWithText := 0
	for i := 1; i <= r.NumPage(); i++ {
		p := r.Page(i)
		if p.V.IsNull() {
			continue
		}
		text, err := p.GetPlainText(nil)
		if err != nil {
			// 单页解析失败不应让整份文档失败：跳过并在末尾说明。
			continue
		}
		if strings.TrimSpace(text) == "" {
			continue
		}
		if pagesWithText > 0 {
			b.WriteString("\n\n")
		}
		fmt.Fprintf(&b, "<!-- 第 %d 页 -->\n", i)
		b.WriteString(sanitizePDFText(text))
		pagesWithText++
	}
	if pagesWithText == 0 {
		return "", fmt.Errorf("%q 没有可提取的文字（可能是扫描件，需要 OCR）", path)
	}
	return strings.TrimSpace(b.String()), nil
}

// IsPDFPath 判断是否为 PDF。
func IsPDFPath(path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".pdf")
}

// sanitizePDFText 清理提取结果的常见噪声：
// 连续空行折叠、行尾空格去掉、去掉控制字符。
func sanitizePDFText(text string) string {
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	blank := 0
	for _, line := range lines {
		line = strings.TrimRight(line, " \t\r")
		if strings.TrimSpace(line) == "" {
			blank++
			if blank > 1 {
				continue
			}
			out = append(out, "")
			continue
		}
		blank = 0
		out = append(out, strings.Map(func(r rune) rune {
			if r < 0x20 && r != '\t' {
				return -1
			}
			return r
		}, line))
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}
