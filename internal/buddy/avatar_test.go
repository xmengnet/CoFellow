package buddy

import "testing"

func TestAvatarPresetsAreValid(t *testing.T) {
	presets := AvatarPresets()
	want := len(MascotPalettes) + AgentAvatarShapeMax - AgentAvatarShapeMin
	if len(presets) != want {
		t.Fatalf("presets = %d, want %d", len(presets), want)
	}
	if presets[0].Token != DefaultAvatar {
		t.Fatalf("first preset = %q, want default %q", presets[0].Token, DefaultAvatar)
	}
	// 默认项必须是 mascot 的珊瑚配色，否则创建弹窗打开时选中态与默认值不一致。
	if presets[0].Kind != AvatarPresetKindMascot || presets[0].Palette != int(MascotPaletteCoral) {
		t.Fatalf("first preset = %+v, want coral mascot", presets[0])
	}
	seen := map[string]bool{}
	for _, p := range presets {
		if seen[p.Token] {
			t.Fatalf("duplicate preset %q", p.Token)
		}
		seen[p.Token] = true
		switch p.Kind {
		case AvatarPresetKindMascot:
			pal, state, ok := ParseMascot(p.Token)
			if !ok {
				t.Fatalf("mascot preset %q is not parseable", p.Token)
			}
			if int(pal) != p.Palette || string(state) != p.State {
				t.Fatalf("preset %q parsed as (%d,%q), fields say (%d,%q)",
					p.Token, pal, state, p.Palette, p.State)
			}
		case AvatarPresetKindAgent:
			shape, color, ok := ParseAgentAvatar(p.Token)
			if !ok || shape != p.Shape || color != p.Color {
				t.Fatalf("preset %q parsed as (%d,%d,%v)", p.Token, shape, color, ok)
			}
		default:
			t.Fatalf("preset %q has unknown kind %q", p.Token, p.Kind)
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

func TestParseMascot(t *testing.T) {
	cases := []struct {
		token string
		ok    bool
		pal   MascotPalette
		state MascotState
	}{
		{"mascot:1", true, MascotPaletteCoral, MascotIdle},
		{"mascot:5", true, MascotPaletteButter, MascotIdle},
		{" mascot:3:think ", true, MascotPaletteSky, MascotThink},
		{"mascot:2:happy", true, MascotPaletteForest, MascotHappy},
		{"mascot:1:sleep", true, MascotPaletteCoral, MascotSleep},
		{"mascot:1:idle", true, MascotPaletteCoral, MascotIdle},
		// 越界与未知状态一律拒绝，绝不猜测。
		{"mascot:0", false, 0, ""},
		{"mascot:6", false, 0, ""},
		{"mascot:x", false, 0, ""},
		{"mascot:1:angry", false, 0, ""},
		{"mascot:1:2:3", false, 0, ""},
		{"mascot:", false, 0, ""},
		{"agent:12:1", false, 0, ""},
		{"", false, 0, ""},
	}
	for _, tc := range cases {
		pal, state, ok := ParseMascot(tc.token)
		if ok != tc.ok || (ok && (pal != tc.pal || state != tc.state)) {
			t.Fatalf("ParseMascot(%q) = (%d,%q,%v), want (%d,%q,%v)",
				tc.token, pal, state, ok, tc.pal, tc.state, tc.ok)
		}
	}
}

func TestMascotTokenRoundTrip(t *testing.T) {
	for _, p := range MascotPalettes {
		for _, s := range MascotStates {
			token := MascotToken(p, s)
			gotPal, gotState, ok := ParseMascot(token)
			if !ok || gotPal != p || gotState != s {
				t.Fatalf("MascotToken(%d,%q) = %q, parsed back as (%d,%q,%v)",
					p, s, token, gotPal, gotState, ok)
			}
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
	if got := NormalizeAvatar("agent:12:1"); got != "agent:12:1" {
		t.Fatalf("legacy agent avatar changed to %q", got)
	}
}

func TestIsMascotAvatar(t *testing.T) {
	for _, tc := range []struct {
		avatar string
		want   bool
	}{
		{"mascot:1", true},
		{"mascot:5:think", true},
		{"agent:12:1", false},
		{"data:image/png;base64,AAAA", false},
		{"🤖", false},
		{"", false},
	} {
		if got := IsMascotAvatar(tc.avatar); got != tc.want {
			t.Fatalf("IsMascotAvatar(%q) = %v, want %v", tc.avatar, got, tc.want)
		}
	}
}
