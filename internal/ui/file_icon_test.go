package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestResolveFileIconName 钉住选图语义：与原版 resolveIconName 同序
// （文件名别名 → 多段 stem 回退 → 扩展名别名 → 扩展名直通 → document）。
func TestResolveFileIconName(t *testing.T) {
	cases := []struct {
		path string
		want string
	}{
		// 完整文件名别名
		{"Dockerfile", "docker"},
		{"dockerfile", "docker"},
		{"Makefile", "makefile"},
		{".gitignore", "git"},
		{".gitattributes", "git"},
		{".editorconfig", "editorconfig"},
		{".npmrc", "npm"},
		{".nvmrc", "nodejs_alt"},
		{".prettierrc", "prettier"},
		{".yarnrc", "yarn"},
		{"Cargo.lock", "lock"},
		{"package-lock.json", "lock"},
		{"pnpm-lock.yaml", "lock"},
		{"bun.lockb", "lock"},
		{"eslint.config.js", "eslint"},
		{"jest.config.ts", "jest"},
		{"babel.config.js", "babel"},
		{"Gemfile", "gemfile"},
		{"README.md", "readme"},

		// 多段 stem 逐级回退（原版专门为这类配置文件补的规则）
		{"vitest.config.ts", "vitest"},
		{"tsconfig.base.json", "tsconfig"},
		{".env.local", "settings"},
		{".env.production.local", "settings"},

		// 扩展名别名
		{"Component.tsx", "react_ts"},
		{"App.jsx", "react"},
		{"script.sh", "console"},
		{"deploy.zsh", "console"},
		{"run.bash", "console"},
		{"report.xlsx", "table"},
		{"spec.docx", "word"},
		{"old.doc", "word"},
		{"shot.jpg", "image"},
		{"shot.jpeg", "image"},
		{"shot.png", "image"},
		{"notes.md", "markdown"},
		{"schema.sql", "database"},
		{"pkg.toml", "toml"},
		{"ci.yaml", "yaml"},
		{"ci.yml", "yaml"},
		{"main.go", "go"},
		{"main.py", "python"},
		{"main.rs", "rust"},
		{"main.java", "java"},
		{"index.html", "html"},
		{"style.css", "css"},
		{"data.json", "json"},
		{"events.jsonl", "json"},
		{"spec.pdf", "pdf"},
		{"deck.pptx", "powerpoint"},
		{"module.ts", "typescript"},
		{"module.mts", "typescript"},
		{"module.cts", "typescript"},
		{"module.cjs", "javascript"},
		{"module.mjs", "javascript"},
		{"logo.svg", "svg"},
		{"bundle.zip", "zip"},

		// 扩展名直通（素材里有同名文件）
		{"main.c", "c"},
		{"main.cpp", "cpp"},
		{"main.swift", "swift"},
		{"main.scala", "scala"},

		// 无扩展名 → document；README 这类先命中文件名别名
		{"LICENSE", "document"},
		{"README", "readme"},
		{"weird.unknownext", "unknownext"},
	}

	for _, tc := range cases {
		if got := resolveFileIconName(tc.path); got != tc.want {
			t.Errorf("resolveFileIconName(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}

// TestResolveFileIconName_NestedAndWindowsPaths 保证只按叶子名判定，
// 目录里的点号不会干扰（原版先取 lastSlash 之后的 leaf）。
func TestResolveFileIconName_NestedAndWindowsPaths(t *testing.T) {
	cases := []struct{ path, want string }{
		{"/home/u/proj/docker-compose/Dockerfile", "docker"},
		{"/home/u/proj/vitest.config.ts", "vitest"},
		{`C:\Users\u\proj\main.go`, "go"},
		{`C:\Users\u\proj\Makefile`, "makefile"},
		{"internal/ui/file_icon.go", "go"},
		{"./docs/README.md", "readme"},
	}
	for _, tc := range cases {
		if got := resolveFileIconName(tc.path); got != tc.want {
			t.Errorf("resolveFileIconName(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}

// TestFileIconAliasesResolveToEmbeddedAssets 保证两张别名表的每个 value
// 都能在嵌入素材里解析：别名指向不存在的图标就会在界面上退化成 document，
// 属于「表改了一半」的典型事故。
func TestFileIconAliasesResolveToEmbeddedAssets(t *testing.T) {
	for name, icon := range fileNameIconAliases {
		if !hasMaterialIcon(icon) {
			t.Errorf("fileNameIconAliases[%q] = %q, embedded icon missing", name, icon)
		}
	}
	for ext, icon := range extensionIconAliases {
		if !hasMaterialIcon(icon) {
			t.Errorf("extensionIconAliases[%q] = %q, embedded icon missing", ext, icon)
		}
	}
	if !hasMaterialIcon(fallbackIconName) {
		t.Fatalf("fallback icon %q missing from embedded assets", fallbackIconName)
	}
}

// hasMaterialIcon 报告素材表里是否真有这个图标名（不经过 document 兜底）。
func hasMaterialIcon(name string) bool {
	_, ok := lookupMaterialIcon(name)
	return ok
}

// TestMaterialIcons_AllEmbeddedAssetsParse 校验嵌入的每个 SVG 都能被 mygo 解析。
// loadMaterialIcons 对解析失败会静默跳过，若没有这条断言，坏素材只会在界面上
// 退化成 document 图标而没人知道。
func TestMaterialIcons_AllEmbeddedAssetsParse(t *testing.T) {
	entries, err := materialIconsFS.ReadDir(materialIconDir)
	if err != nil {
		t.Fatalf("read embed dir: %v", err)
	}
	want := 0
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), materialIconExt) {
			want++
		}
	}
	if want == 0 {
		t.Fatal("no embedded icon assets found")
	}
	materialIconOnce.Do(loadMaterialIcons)
	if len(materialIcons) != want {
		t.Fatalf("parsed %d icons, want %d (some assets failed to parse)", len(materialIcons), want)
	}
	// 每个图标都应有非零尺寸，否则 ui.Image 画不出东西。
	for name, svg := range materialIcons {
		if w, h := ui.ImageSize(svg); w <= 0 || h <= 0 {
			t.Errorf("icon %q has size %vx%v", name, w, h)
		}
	}
}

// TestFileTypeIcon_FallsBackToDocument 未知图标名必须回退而非返回 nil。
func TestFileTypeIcon_FallsBackToDocument(t *testing.T) {
	if got := fileIconNameFor("archive.unknownext"); got != fallbackIconName {
		t.Errorf("fileIconNameFor(unknown ext) = %q, want %q", got, fallbackIconName)
	}
	if got := fileIconNameFor("Makefile"); got != "makefile" {
		t.Errorf("fileIconNameFor(Makefile) = %q", got)
	}
	if fileTypeIcon("LICENSE") == nil {
		t.Error("fileTypeIcon must never return nil")
	}
}

// TestFileTypeIcon_DistinctPerType 同一批常见类型必须真的走不同的图标，
// 防止别名表被误改成全部指向 document。
func TestFileTypeIcon_DistinctPerType(t *testing.T) {
	seen := map[string]string{}
	for _, path := range []string{"main.go", "app.tsx", "index.js", "style.css", "data.json", "schema.sql", "run.sh"} {
		name := fileIconNameFor(path)
		if prev, ok := seen[name]; ok {
			t.Errorf("%q and %q both resolve to %q", prev, path, name)
		}
		seen[name] = path
	}
}

// TestSidePaneImageFileViewPreviewsImage 图片文件在侧栏走图片预览：
// 不再把二进制当源码塞进 Content。
// 回归背景：模型看过图片后点「在侧栏预览」打开的是二进制乱码。
func TestSidePaneImageFileViewPreviewsImage(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	path := filepath.Join(t.TempDir(), "shot.png")
	if err := os.WriteFile(path, testPNG(t), 0o600); err != nil {
		t.Fatalf("write image: %v", err)
	}

	app.OpenFileTab(path, "")

	app.mu.Lock()
	var tab *SidePaneTab
	for _, candidate := range app.SidePaneTabs {
		if candidate.ID == "file:"+path {
			tab = candidate
		}
	}
	app.mu.Unlock()
	if tab == nil {
		t.Fatalf("image file tab not opened, tabs=%+v", app.SidePaneTabs)
	}
	data, ok := tab.Data.(*FileTabData)
	if !ok || data == nil {
		t.Fatalf("unexpected tab data: %+v", tab.Data)
	}
	if data.Image == nil {
		t.Fatalf("expected image payload, got ImageError=%q", data.ImageError)
	}
	if data.Image.Kind != AttachmentImage {
		t.Errorf("attachment kind = %q, want image", data.Image.Kind)
	}
	if data.Content != "" {
		t.Errorf("binary must not be loaded as text, got %d bytes", len(data.Content))
	}

	tt := ui.NewTester(app.View, 1000, 700)
	tt.Frame()
	if !tt.HasText("shot.png") {
		t.Error("image file view should show the file name")
	}
}

// 读不到的图片明确提示原因，而不是退回二进制源码。
func TestSidePaneMissingImageShowsNotice(t *testing.T) {
	app := NewChatApp(nil, nil, nil, nil)
	path := filepath.Join(t.TempDir(), "gone.png")

	app.OpenFileTab(path, "")

	app.mu.Lock()
	var tab *SidePaneTab
	for _, candidate := range app.SidePaneTabs {
		if candidate.ID == "file:"+path {
			tab = candidate
		}
	}
	app.mu.Unlock()
	if tab == nil {
		t.Fatal("missing image tab should still open with a notice")
	}
	data, ok := tab.Data.(*FileTabData)
	if !ok || data == nil {
		t.Fatalf("unexpected tab data: %+v", tab.Data)
	}
	if data.Image != nil {
		t.Fatal("missing file must not produce an image payload")
	}
	if data.ImageError == "" {
		t.Fatal("missing file should record an error reason")
	}

	tt := ui.NewTester(app.View, 1000, 700)
	tt.Frame()
	if !tt.HasText("无法预览图片") {
		t.Error("missing image should render a notice")
	}
}

// TestRenderFileTypeIcon_DrawsOriginalColors 确认图标是按素材原色画出来的，
// 而不是像旧版那样被主题色统一染色。
//
// 取 Go 图标的品牌色 #00acc1 做锚点：渲染 16px 的 main.go 图标，画面里必须
// 出现足够接近该色相、且饱和度不低的像素。旧版的 lucide 线条图标走
// display.Icon + TextColor，永远画不出这个青色。
func TestRenderFileTypeIcon_DrawsOriginalColors(t *testing.T) {
	img := ui.Render(func(c *ui.Context) {
		ui.Row(c).Padding(4).Gap(6).Children(func() {
			renderFileTypeIcon(c, "main.go", fileIconSizeCard)
		})
	}, 40, 32, 2)

	const (
		wantR, wantG, wantB = 0x00, 0xac, 0xc1
		tolerance           = 40
	)
	bounds := img.Bounds()
	hits := 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, a := img.At(x, y).RGBA()
			if a == 0 {
				continue
			}
			dr, dg, db := int(r>>8)-wantR, int(g>>8)-wantG, int(b>>8)-wantB
			if dr < 0 {
				dr = -dr
			}
			if dg < 0 {
				dg = -dg
			}
			if db < 0 {
				db = -db
			}
			if dr <= tolerance && dg <= tolerance && db <= tolerance {
				hits++
			}
		}
	}
	if hits < 20 {
		t.Fatalf("go icon brand color pixels = %d, want >= 20 (icon likely tinted or missing)", hits)
	}
}
