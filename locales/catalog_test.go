package locales

import "testing"

// 中英两套 catalog 必须都能按语言取到消息；复数按各自语言的规则展开。
func TestCatalogLanguages(t *testing.T) {
	if got := In("en").SettingsGeneral(); got != "General" {
		t.Fatalf("en SettingsGeneral = %q, want General", got)
	}
	if got := In("zh-Hans").SettingsGeneral(); got != "常规" {
		t.Fatalf("zh-Hans SettingsGeneral = %q, want 常规", got)
	}
	if got := In("en").CommonFiles(3); got != "3 files" {
		t.Fatalf("en CommonFiles(3) = %q, want 3 files", got)
	}
	if got := In("zh-Hans").CommonFiles(3); got != "3 个文件" {
		t.Fatalf("zh-Hans CommonFiles(3) = %q, want 3 个文件", got)
	}
	if got := In("en").CommonFiles(1); got != "1 file" {
		t.Fatalf("en CommonFiles(1) = %q, want 1 file", got)
	}
}
