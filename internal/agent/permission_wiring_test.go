package agent

import (
	"encoding/json"
	"testing"

	"liyp.cc/cofellow/internal/core/permission"
)

func TestToolRiskLevel(t *testing.T) {
	cases := []struct {
		name  string
		tool  string
		input string
		want  permission.Risk
	}{
		{"non-bash tools default normal", "read", `{"file_path":"a.go"}`, permission.RiskNormal},
		{"readonly bash", "bash", `{"command":"ls -la"}`, permission.RiskNormal},
		{"side-effect bash", "bash", `{"command":"npm install"}`, permission.RiskDangerous},
		{"destructive bash", "bash", `{"command":"rm -rf /"}`, permission.RiskDestructive},
		{"invalid input is dangerous", "bash", `{`, permission.RiskDangerous},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := toolRiskLevel(tc.tool, json.RawMessage(tc.input)); got != tc.want {
				t.Fatalf("toolRiskLevel(%s, %s) = %v, want %v", tc.tool, tc.input, got, tc.want)
			}
		})
	}
}
