package buddy

import "testing"

func TestAvatarPresetsAreValid(t *testing.T) {
	presets := AvatarPresets()
	if len(presets) != AgentAvatarShapeMax-AgentAvatarShapeMin+1 {
		t.Fatalf("presets = %d, want one per shape", len(presets))
	}
	if presets[0].Token != DefaultAvatar {
		t.Fatalf("first preset = %q, want default %q", presets[0].Token, DefaultAvatar)
	}
	seen := map[string]bool{}
	for _, p := range presets {
		if seen[p.Token] {
			t.Fatalf("duplicate preset %q", p.Token)
		}
		seen[p.Token] = true
		shape, color, ok := ParseAgentAvatar(p.Token)
		if !ok || shape != p.Shape || color != p.Color {
			t.Fatalf("preset %q parsed as (%d,%d,%v)", p.Token, shape, color, ok)
		}
	}
}

func TestParseAgentAvatar(t *testing.T) {
	cases := []struct {
		token string
		ok    bool
		shape int
		color int
	}{
		{"agent:12:1", true, 12, 1},
		{" agent:1:7 ", true, 1, 7},
		{"agent:0:1", false, 0, 0},
		{"agent:13:1", false, 0, 0},
		{"agent:1:0", false, 0, 0},
		{"agent:1:8", false, 0, 0},
		{"agent:x:1", false, 0, 0},
		{"agent:1", false, 0, 0},
		{"🤖", false, 0, 0},
		{"", false, 0, 0},
	}
	for _, tc := range cases {
		shape, color, ok := ParseAgentAvatar(tc.token)
		if ok != tc.ok || (ok && (shape != tc.shape || color != tc.color)) {
			t.Fatalf("ParseAgentAvatar(%q) = (%d,%d,%v), want (%d,%d,%v)",
				tc.token, shape, color, ok, tc.shape, tc.color, tc.ok)
		}
	}
}

func TestNormalizeAvatar(t *testing.T) {
	if got := NormalizeAvatar(""); got != DefaultAvatar {
		t.Fatalf("empty avatar = %q, want %q", got, DefaultAvatar)
	}
	if got := NormalizeAvatar("🤖"); got != "🤖" {
		t.Fatalf("emoji avatar changed to %q", got)
	}
}
