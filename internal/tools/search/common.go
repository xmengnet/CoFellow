package search

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// DefaultIgnoredDirs 默认跳过的常见工程依赖、版本库与缓存目录
var DefaultIgnoredDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"dist":         true,
	"build":        true,
	".cofellow":    true,
	".zcode":       true,
	"vendor":       true,
	".output":      true,
	".cache":       true,
	".next":        true,
	"out":          true,
}

// IsBinaryFile 探测文件是否为二进制文件 (读取前 512 字节检查是否含有 0x00 空字符)
func IsBinaryFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()

	buf := make([]byte, 512)
	n, err := f.Read(buf)
	if err != nil && err != io.EOF {
		return false
	}
	return bytes.Contains(buf[:n], []byte{0x00})
}

// MatchGlob 纯 Go 支持 ** 通配符的 Glob 路径匹配器
func MatchGlob(pattern, relPath string) bool {
	pattern = filepath.ToSlash(pattern)
	relPath = filepath.ToSlash(relPath)

	// 如果模式不包含斜杠，例如 "*.go"，优先匹配文件名基名 (Basename)
	if !strings.Contains(pattern, "/") {
		matched, err := filepath.Match(pattern, filepath.Base(relPath))
		if err == nil && matched {
			return true
		}
	}

	re, err := globToRegex(pattern)
	if err != nil {
		return false
	}
	return re.MatchString(relPath)
}

// globToRegex 将含有 **、*、? 的 Glob 表达式转换为正则表达式
func globToRegex(glob string) (*regexp.Regexp, error) {
	var sb strings.Builder
	sb.WriteString("^")

	chars := []rune(glob)
	length := len(chars)

	for i := 0; i < length; i++ {
		c := chars[i]
		switch c {
		case '*':
			if i+1 < length && chars[i+1] == '*' {
				// ** 匹配任意子路径
				if i+2 < length && chars[i+2] == '/' {
					sb.WriteString("(?:.*/)?")
					i += 2
				} else {
					sb.WriteString(".*")
					i++
				}
			} else {
				// * 匹配单层路径内的非斜杠字符
				sb.WriteString("[^/]*")
			}
		case '?':
			sb.WriteString("[^/]")
		case '.', '+', '(', ')', '[', ']', '{', '}', '^', '$', '|', '\\':
			sb.WriteString("\\")
			sb.WriteRune(c)
		default:
			sb.WriteRune(c)
		}
	}

	sb.WriteString("$")
	return regexp.Compile(sb.String())
}
