package config

import "testing"

func TestDefaultPermissionMode(t *testing.T) {
	cfg := DefaultConfig()
	// 默认档位 build（变更前确认），计划开关默认开启。
	// 二者组合等价于旧版「plan」档位的首轮体验，但批准方案后 build 立即生效。
	if cfg.Permission.Mode != PermissionModeBuild {
		t.Fatalf("default permission mode = %q, want %q", cfg.Permission.Mode, PermissionModeBuild)
	}
	if DefaultPermissionMode != PermissionModeBuild {
		t.Fatalf("DefaultPermissionMode = %q, want %q", DefaultPermissionMode, PermissionModeBuild)
	}
	if !cfg.Permission.PlanModeEnabled() {
		t.Fatal("plan mode should be enabled by default")
	}
}

// TestLegacyPlanModeMigrates 旧配置里的 mode=plan 必须拆成 build + planEnabled=true，
// 否则升级用户的行为会从「首轮只读」变成「首轮就允许改文件」。
func TestLegacyPlanModeMigrates(t *testing.T) {
	cfg := PermissionConfig{Mode: LegacyPermissionModePlan}
	cfg.Normalize()

	if cfg.Mode != DefaultPermissionMode {
		t.Fatalf("legacy plan mode = %q, want %q", cfg.Mode, DefaultPermissionMode)
	}
	if !cfg.PlanModeEnabled() {
		t.Fatal("legacy plan mode should migrate to planEnabled=true")
	}
}

// TestLegacyPlanModeMigrationRespectsExplicitPlanFlag 已经显式写过 planEnabled 的配置，
// 迁移不能把开关改回 true。
func TestLegacyPlanModeMigrationRespectsExplicitPlanFlag(t *testing.T) {
	off := false
	cfg := PermissionConfig{Mode: LegacyPermissionModePlan, PlanEnabled: &off}
	cfg.Normalize()

	if cfg.Mode != DefaultPermissionMode {
		t.Fatalf("legacy plan mode = %q, want %q", cfg.Mode, DefaultPermissionMode)
	}
	if cfg.PlanModeEnabled() {
		t.Fatal("explicit planEnabled=false must survive migration")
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
	} {
		cfg := PermissionConfig{Mode: mode}
		cfg.Normalize()
		if cfg.Mode != mode {
			t.Fatalf("valid mode %q normalized to %q", mode, cfg.Mode)
		}
	}
}
