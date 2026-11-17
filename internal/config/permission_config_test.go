package config

import "testing"

func TestDefaultPermissionMode(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.Permission.Mode != PermissionModeGuarded {
		t.Fatalf("default permission mode = %q, want %q", cfg.Permission.Mode, PermissionModeGuarded)
	}
}

func TestPermissionConfigNormalize(t *testing.T) {
	cfg := PermissionConfig{
		Mode: "unknown",
		Allow: []PermissionRule{
			{Tool: "read", Action: "allow"},
			{Tool: "", Action: "allow"},
			{Tool: "write", Action: "banana"},
		},
		Ask:  []PermissionRule{{Tool: "bash", Pattern: "git push", Action: "ask"}},
		Deny: []PermissionRule{{Tool: "bash", Pattern: "rm -rf", Action: "deny"}},
	}
	cfg.Normalize()

	if cfg.Mode != DefaultPermissionMode {
		t.Fatalf("mode = %q, want %q", cfg.Mode, DefaultPermissionMode)
	}
	if len(cfg.Allow) != 1 || cfg.Allow[0].Tool != "read" {
		t.Fatalf("invalid allow rules were not dropped: %+v", cfg.Allow)
	}
	if len(cfg.Ask) != 1 || cfg.Ask[0].Pattern != "git push" {
		t.Fatalf("ask rules changed unexpectedly: %+v", cfg.Ask)
	}
	if len(cfg.Deny) != 1 || cfg.Deny[0].Action != "deny" {
		t.Fatalf("deny rules changed unexpectedly: %+v", cfg.Deny)
	}
}

func TestPermissionConfigNormalizeKeepsValidMode(t *testing.T) {
	for _, mode := range []string{
		PermissionModeYolo,
		PermissionModeGuarded,
		PermissionModeBuild,
		PermissionModeEdit,
		PermissionModePlan,
	} {
		cfg := PermissionConfig{Mode: mode}
		cfg.Normalize()
		if cfg.Mode != mode {
			t.Fatalf("valid mode %q normalized to %q", mode, cfg.Mode)
		}
	}
}
