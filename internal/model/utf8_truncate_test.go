package model

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTruncateUTF8Prefix_DoesNotSplitChinese(t *testing.T) {
	s := strings.Repeat("汉", 100) // 300 字节
	got := brief(s)
	if !utf8.ValidString(got) {
		t.Fatalf("brief returned invalid UTF-8: %q", got[len(got)-10:])
	}
	err := (&APIError{Provider: "p", StatusCode: 400, Body: strings.Repeat("字", 200)}).Error()
	if !utf8.ValidString(err) {
		t.Fatal("APIError.Error returned invalid UTF-8")
	}
}
