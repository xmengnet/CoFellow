package model

import (
	"path/filepath"
	"testing"
)

// 正文路径反推成预览卡片：对齐原版 ZCode 的 assistantFileReferences /
// conversation-preview-artifacts。核心目的是让「模型在 bash 里写到 /tmp 的文件」
// 也能在会话里看见，而不是只有主动登记过 artifact 的浏览器截图才可见。

func previewPaths(refs []PreviewFileReference) []string {
	out := make([]string, 0, len(refs))
	for _, r := range refs {
		out = append(out, r.Path)
	}
	return out
}

func TestExtractPreviewReferences_BareAndQuotedPaths(t *testing.T) {
	ws := "/home/me/proj"
	content := "截图已保存到 /tmp/cofellow/shot.png，日志见 `/tmp/build.log`，" +
		"报告在 \"reports/out.csv\"。"
	refs := ExtractPreviewReferences(content, ws, nil, "")

	got := previewPaths(refs)
	want := []string{
		"/tmp/cofellow/shot.png",
		filepath.Join(ws, "reports/out.csv"),
		"/tmp/build.log",
	}
	if len(got) != len(want) {
		t.Fatalf("refs = %#v, want %d entries", got, len(want))
	}
	// 按正文出现顺序（不是按类型或长度）。
	ordered := []string{"/tmp/cofellow/shot.png", "/tmp/build.log", filepath.Join(ws, "reports/out.csv")}
	for i := range ordered {
		if got[i] != ordered[i] {
			t.Fatalf("order = %#v, want %#v", got, ordered)
		}
	}
}

// 白名单之外的文件不产生卡片：源码在工具卡里已经能打开，
// 正文里随口提到的 main.go 不该再长一张卡。
func TestExtractPreviewReferences_IgnoresNonPreviewExtensions(t *testing.T) {
	refs := ExtractPreviewReferences(
		"改了 internal/ui/chat.go 和 main.go:12，还看了 /etc/hosts。",
		"/home/me/proj", nil, "")
	if len(refs) != 0 {
		t.Fatalf("source files must not become preview cards: %#v", previewPaths(refs))
	}
}

// md/html 必须属于本轮改动文件（原版同一规则）：引用仓库里任意 README.md
// 不该出卡片，但本轮写过的报告页应该出。
func TestExtractPreviewReferences_MarkdownNeedsTurnChange(t *testing.T) {
	ws := "/home/me/proj"
	content := "详见 `docs/README.md`，报告页 `/tmp/report.html` 已生成。"

	noChange := ExtractPreviewReferences(content, ws, nil, "")
	if len(noChange) != 0 {
		t.Fatalf("md/html without a turn change must be skipped: %#v", previewPaths(noChange))
	}

	changed := []string{"docs/README.md", "/tmp/report.html"}
	refs := ExtractPreviewReferences(content, ws, changed, "")
	if len(refs) != 2 {
		t.Fatalf("changed md/html must become cards, got %#v", previewPaths(refs))
	}
	if refs[0].Kind != PreviewMarkdown || refs[1].Kind != PreviewHTML {
		t.Fatalf("kinds = %s,%s", refs[0].Kind, refs[1].Kind)
	}
}

// 图片不需要「本轮改动」这一条：模型在 bash 里截图后就该能看见。
func TestExtractPreviewReferences_ImagesNeedNoTurnChange(t *testing.T) {
	refs := ExtractPreviewReferences("图在 /tmp/shot.png", "/home/me/proj", nil, "")
	if len(refs) != 1 || refs[0].Kind != PreviewImage {
		t.Fatalf("image refs = %#v", previewPaths(refs))
	}
}

// 围栏代码块里的路径是脚本内容，不产生卡片；行内代码是推荐写法，必须保留。
func TestExtractPreviewReferences_SkipsFencedCodeOnly(t *testing.T) {
	content := "```bash\nrm -f /tmp/old.png\n```\n结果见 `/tmp/new.png`"
	refs := ExtractPreviewReferences(content, "/home/me/proj", nil, "")
	if len(refs) != 1 || refs[0].Path != "/tmp/new.png" {
		t.Fatalf("only the inline-code path should survive, got %#v", previewPaths(refs))
	}
}

// Markdown 链接与 file:// URL 都要能解析；同一路径只保留一次。
func TestExtractPreviewReferences_LinksAndFileURLAndDedupe(t *testing.T) {
	content := "看 [报告](file:///tmp/report.pdf)，再看 [同一个](/tmp/report.pdf)，还有 `/tmp/report.pdf`。"
	refs := ExtractPreviewReferences(content, "/home/me/proj", nil, "")
	if len(refs) != 1 {
		t.Fatalf("same path must be deduped, got %#v", previewPaths(refs))
	}
	if refs[0].Kind != PreviewPDF {
		t.Fatalf("kind = %s, want pdf", refs[0].Kind)
	}
}

// ~/... 默认拒绝（原版：shell 展示路径不是稳定引用）；宿主显式给 home 才解析。
func TestExtractPreviewReferences_HomeRelative(t *testing.T) {
	content := "文件在 ~/shots/a.png"

	if refs := ExtractPreviewReferences(content, "/home/me/proj", nil, ""); len(refs) != 0 {
		t.Fatalf("home-relative must be rejected without homeDir: %#v", previewPaths(refs))
	}
	refs := ExtractPreviewReferences(content, "/home/me/proj", nil, "/home/me")
	if len(refs) != 1 || refs[0].Path != "/home/me/shots/a.png" {
		t.Fatalf("homeDir should resolve ~/, got %#v", previewPaths(refs))
	}
}

// http(s) 链接不是本地文件，不能被裸路径正则误吞。
func TestExtractPreviewReferences_IgnoresWebURLs(t *testing.T) {
	content := "见 https://example.com/a.png 和 http://x/y.pdf"
	if refs := ExtractPreviewReferences(content, "/home/me/proj", nil, ""); len(refs) != 0 {
		t.Fatalf("web URLs must not become file cards: %#v", previewPaths(refs))
	}
}

// 行号后缀不能当成文件名的一部分。
func TestExtractPreviewReferences_StripsLineSuffix(t *testing.T) {
	refs := ExtractPreviewReferences("见 `/tmp/a.png:12`", "/home/me/proj", nil, "")
	if len(refs) != 1 || refs[0].Path != "/tmp/a.png" {
		t.Fatalf("line suffix must be stripped, got %#v", previewPaths(refs))
	}
}

// 候选上限 15 条，防止模型在正文里贴一整屏文件列表把对话撑爆。
func TestExtractPreviewReferences_RespectsCandidateLimit(t *testing.T) {
	content := ""
	for i := 0; i < 40; i++ {
		content += "/tmp/f" + string(rune('a'+i%26)) + string(rune('0'+i/26)) + ".png\n"
	}
	refs := ExtractPreviewReferences(content, "/home/me/proj", nil, "")
	if len(refs) > maxPreviewReferences {
		t.Fatalf("candidates = %d, want <= %d", len(refs), maxPreviewReferences)
	}
	if PreviewVisibleLimit() != maxPreviewVisible {
		t.Fatalf("visible limit = %d", PreviewVisibleLimit())
	}
}
