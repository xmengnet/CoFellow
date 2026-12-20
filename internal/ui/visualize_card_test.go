package ui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/core/types"
)

func TestVisualizeCardRendered(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.Messages = append(app.Messages, &ChatMessageItem{
		ID:   1,
		Role: types.RoleAssistant,
		Text: "before\n::visualize{\"path\":\"/tmp/chart.html\",\"title\":\"Chart\"}\nafter",
		Parts: []MessagePart{{
			Kind: PartText,
			Text: "before\n::visualize{\"path\":\"/tmp/chart.html\",\"title\":\"Chart\"}\nafter",
		}},
		Done: true,
	})
	tt := ui.NewTester(app.View, 800, 600)
	tt.Frame()
	if !tt.HasText("Chart") {
		t.Fatalf("expected visualize card title, texts: %v", tt.Texts())
	}
	if !tt.HasText("before") || !tt.HasText("after") {
		t.Fatalf("expected surrounding text, texts: %v", tt.Texts())
	}
}

func TestVisualizePendingAndInvalid(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.Messages = append(app.Messages,
		&ChatMessageItem{
			ID:   1,
			Role: types.RoleAssistant,
			Text: "::visualize{\"path\":\"/tmp/chart.html\"}",
			Parts: []MessagePart{{
				Kind: PartText,
				Text: "::visualize{\"path\":\"/tmp/chart.html\"}",
			}},
			Done: false,
		},
		&ChatMessageItem{
			ID:   2,
			Role: types.RoleAssistant,
			Text: "::visualize{\"path\":\"relative/chart.html\"}",
			Parts: []MessagePart{{
				Kind: PartText,
				Text: "::visualize{\"path\":\"relative/chart.html\"}",
			}},
			Done: true,
		},
	)
	tt := ui.NewTester(app.View, 800, 600)
	tt.Frame()
	if !tt.HasText("正在生成交互视图") {
		t.Fatalf("expected pending status, texts: %v", tt.Texts())
	}
	if !tt.HasText("交互视图引用无效") {
		t.Fatalf("expected invalid status, texts: %v", tt.Texts())
	}
}

func TestPreviewCardsSkipVisualizeHTML(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "chart.html")
	if err := os.WriteFile(path, []byte("<html><body>chart</body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	app := &ChatApp{}
	m := &ChatMessageItem{
		Done: true,
		Text: "see ::visualize{\"path\":\"" + path + "\"}",
		FileChanges: []*TurnFileChange{
			{Path: path},
		},
	}
	cards := app.previewCardsFor(m)
	if len(cards) != 0 {
		t.Fatalf("visualize HTML must not produce a duplicate preview card: %#v", cards)
	}
}

func TestVisualizeExpandClick(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	app.WebViewAvailable = true
	app.PreviewHTMLBackend = "webview"
	app.Messages = append(app.Messages, &ChatMessageItem{
		ID:   1,
		Role: types.RoleAssistant,
		Text: "::visualize{\"path\":\"/tmp/cofellow-missing-chart.html\"}",
		Parts: []MessagePart{{
			Kind: PartText,
			Text: "::visualize{\"path\":\"/tmp/cofellow-missing-chart.html\"}",
		}},
		Done: true,
	})
	tt := ui.NewTester(app.View, 800, 600)
	tt.Frame()
	if err := tt.Click("展开预览"); err != nil {
		t.Fatalf("click expand: %v", err)
	}
	if app.expandedVisualize == nil {
		t.Fatal("expand click must create the inline state")
	}
	if app.expandedVisualize.Err == "" {
		t.Fatal("without a window/file, expand must record an error")
	}
	app.collapseExpandedVisualize()
}
