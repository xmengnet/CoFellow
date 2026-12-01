package config

import (
	"strings"
	"testing"
)

func TestNormalizeReplyLanguage(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"trim", "  简体中文  ", "简体中文"},
		{"collapse whitespace", "Português \n (Brasil)", "Português (Brasil)"},
		{"drop control chars", "English\x00\x01", "English"},
		{"empty stays empty", "   \n\t ", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := NormalizeReplyLanguage(tc.in); got != tc.want {
				t.Fatalf("NormalizeReplyLanguage(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestNormalizeReplyLanguageTruncates(t *testing.T) {
	in := strings.Repeat("语", ReplyLanguageMaxRunes+20)
	got := NormalizeReplyLanguage(in)
	if n := len([]rune(got)); n != ReplyLanguageMaxRunes {
		t.Fatalf("rune count = %d, want %d", n, ReplyLanguageMaxRunes)
	}
}

func TestBehaviorConfigReplyLanguageDefaultAndNormalize(t *testing.T) {
	var b BehaviorConfig
	if got := b.ReplyLanguageValue(); got != "" {
		t.Fatalf("default reply language = %q, want empty", got)
	}
	b.ReplyLanguage = "  English \n"
	b.Normalize()
	if b.ReplyLanguage != "English" {
		t.Fatalf("Normalize kept %q, want English", b.ReplyLanguage)
	}
}

func TestBehaviorConfigAskAutoContinueDefaultOn(t *testing.T) {
	var b BehaviorConfig
	if !b.IsAskAutoContinue() {
		t.Fatal("missing askAutoContinue should default to true")
	}
	off := false
	b.AskAutoContinue = &off
	if b.IsAskAutoContinue() {
		t.Fatal("explicit false must be kept")
	}
	on := true
	b.AskAutoContinue = &on
	if !b.IsAskAutoContinue() {
		t.Fatal("explicit true must be kept")
	}
}

func TestBehaviorConfigAgentAlwaysBackgroundDefaultOn(t *testing.T) {
	var b BehaviorConfig
	if !b.IsAgentAlwaysBackground() {
		t.Fatal("missing agentAlwaysBackground should default to true")
	}
	off := false
	b.AgentAlwaysBackground = &off
	if b.IsAgentAlwaysBackground() {
		t.Fatal("explicit false must be kept")
	}
}

func TestBehaviorConfigReplyLanguageJSONRoundTrip(t *testing.T) {
	off := false
	cfg := DefaultConfig()
	cfg.Behavior.ReplyLanguage = "简体中文"
	cfg.Behavior.AskAutoContinue = &off

	data, err := cfg.MarshalJSON()
	if err != nil {
		t.Fatalf("MarshalJSON: %v", err)
	}
	var back AppConfig
	if err := back.UnmarshalJSON(data); err != nil {
		t.Fatalf("UnmarshalJSON: %v", err)
	}
	if back.Behavior.ReplyLanguage != "简体中文" {
		t.Fatalf("replyLanguage = %q, want 简体中文", back.Behavior.ReplyLanguage)
	}
	if back.Behavior.IsAskAutoContinue() {
		t.Fatal("askAutoContinue=false did not survive round trip")
	}
}
