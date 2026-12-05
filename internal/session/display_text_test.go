package session

import (
	"fmt"
	"testing"

	"liyp.cc/cofellow/internal/core/types"
)

// legacySkillContent 生成旧版 resolveSlashPrompt 的技能展开模板。
func legacySkillContent(name, path, args, body string) string {
	return fmt.Sprintf("Load and execute skill %q (path: %s).\nArguments: %s\n\nInstructions:\n%s",
		name, path, args, body)
}

func TestBackfillDisplayText(t *testing.T) {
	quotedName := `weird "quoted" \ name`

	tests := []struct {
		name    string
		message types.ModelMessage
		want    string
	}{
		{
			name: "skill with args",
			message: types.ModelMessage{
				Role:    types.RoleUser,
				Content: types.NewTextContent(legacySkillContent("review", "/skills/review/SKILL.md", "check auth", "do review")),
			},
			want: "/review check auth",
		},
		{
			name: "skill without args",
			message: types.ModelMessage{
				Role:    types.RoleUser,
				Content: types.NewTextContent(legacySkillContent("review", "/skills/review/SKILL.md", "", "do review")),
			},
			want: "/review",
		},
		{
			name: "skill name with quotes and backslashes",
			message: types.ModelMessage{
				Role:    types.RoleUser,
				Content: types.NewTextContent(legacySkillContent(quotedName, "/skills/x/SKILL.md", "a b", "body")),
			},
			want: "/" + quotedName + " a b",
		},
		{
			name: "plain prompt stays untouched",
			message: types.ModelMessage{
				Role:    types.RoleUser,
				Content: types.NewTextContent("帮我看看 main.go"),
			},
			want: "",
		},
		{
			name: "already set display text is kept",
			message: types.ModelMessage{
				Role:        types.RoleUser,
				Content:     types.NewTextContent(legacySkillContent("review", "/p", "x", "body")),
				DisplayText: "/custom",
			},
			want: "/custom",
		},
		{
			name: "block content uses the leading text block",
			message: types.ModelMessage{
				Role: types.RoleUser,
				Content: types.ModelMessageContent{IsText: false, Blocks: []types.ContentBlock{
					{Type: types.BlockText, Text: legacySkillContent("review", "/p", "x", "body")},
					{Type: types.BlockFile, Name: "a.txt", Text: "file body"},
				}},
			},
			want: "/review x",
		},
		{
			name: "prefix lookalike without the template tail is untouched",
			message: types.ModelMessage{
				Role:    types.RoleUser,
				Content: types.NewTextContent(`Load and execute skill "review" please`),
			},
			want: "",
		},
		{
			name: "assistant messages are not rewritten",
			message: types.ModelMessage{
				Role:    types.RoleAssistant,
				Content: types.NewTextContent(legacySkillContent("review", "/p", "x", "body")),
			},
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			messages := []types.ModelMessage{tt.message}
			BackfillDisplayText(messages)
			if got := messages[0].DisplayText; got != tt.want {
				t.Fatalf("DisplayText = %q, want %q", got, tt.want)
			}
			if messages[0].Content.PlainText() != tt.message.Content.PlainText() {
				t.Fatal("backfill must not touch Content")
			}
		})
	}
}
