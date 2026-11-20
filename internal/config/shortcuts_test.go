package config

import (
	"testing"
)

func TestDefaultShortcutCommands(t *testing.T) {
	cmds := DefaultShortcutCommands()
	if len(cmds) == 0 {
		t.Fatal("DefaultShortcutCommands should not be empty")
	}

	seen := make(map[string]bool)
	for _, cmd := range cmds {
		if cmd.ID == "" {
			t.Errorf("command has empty ID: %+v", cmd)
		}
		if cmd.Title == "" {
			t.Errorf("command %s has empty title", cmd.ID)
		}
		if cmd.Default == "" {
			t.Errorf("command %s has empty default shortcut", cmd.ID)
		}
		if seen[cmd.ID] {
			t.Errorf("duplicate command ID: %s", cmd.ID)
		}
		seen[cmd.ID] = true
	}
}

func TestNormalizeShortcuts(t *testing.T) {
	// 1. nil 回落默认
	res := NormalizeShortcuts(nil)
	if len(res) == 0 {
		t.Fatal("NormalizeShortcuts(nil) should return defaults")
	}
	if res[ShortcutToggleTerminal] != "mod+j" {
		t.Errorf("expected mod+j, got %s", res[ShortcutToggleTerminal])
	}

	// 2. 部分自定义覆盖
	custom := map[string]string{
		ShortcutToggleTerminal: "ctrl+shift+t",
	}
	normalized := NormalizeShortcuts(custom)
	if normalized[ShortcutToggleTerminal] != "ctrl+shift+t" {
		t.Errorf("custom binding not preserved: %s", normalized[ShortcutToggleTerminal])
	}
	if normalized[ShortcutNewTask] != "mod+n" {
		t.Errorf("unconfigured command did not fall back to default: %s", normalized[ShortcutNewTask])
	}
}
