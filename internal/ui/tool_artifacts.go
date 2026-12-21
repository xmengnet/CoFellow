package ui

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/locales"
)

// 工具产物卡片：截图/文件的缩略图与入口。
//
// 产物元数据来自 ToolDisplayItem.Artifacts（tool.end 事件或历史消息）；
// 图片解码按路径+mtime 缓存缩略图，点击复用现有图片预览弹窗，
// 文本/文档类产物仍在右侧面板打开。

const (
	artifactThumbSide = 128      // 缩略图解码边长（展示 64×40，留 HiDPI 余量）
	artifactChipsMax  = 4        // 行内最多直接展示的产物数
	artifactMaxBytes  = 64 << 20 // 预览读取上限，防止误点超大文件卡住 UI
)

type artifactThumbEntry struct {
	modTime int64
	size    int64
	bitmap  *ui.Bitmap
}

var (
	artifactThumbMu    sync.Mutex
	artifactThumbCache = map[string]artifactThumbEntry{}
)

// artifactThumbnail 惰性解码图片产物缩略图；失败不缓存，文件变化后按 mtime 重解。
func artifactThumbnail(a types.ToolArtifact) *ui.Bitmap {
	if a.Kind != "image" || a.Path == "" {
		return nil
	}
	stat, err := os.Stat(a.Path)
	if err != nil || stat.IsDir() {
		return nil
	}

	artifactThumbMu.Lock()
	if entry, ok := artifactThumbCache[a.Path]; ok && entry.modTime == stat.ModTime().UnixNano() && entry.size == stat.Size() {
		artifactThumbMu.Unlock()
		return entry.bitmap
	}
	artifactThumbMu.Unlock()

	raw, err := os.ReadFile(a.Path)
	if err != nil {
		return nil
	}
	bitmap, err := ui.DecodeBitmapScaled(raw, artifactThumbSide)
	if err != nil {
		return nil
	}

	artifactThumbMu.Lock()
	// 简单的容量上限：超过 64 张直接清空，缩略图会按需重建；
	// 会话里同时在屏的产物通常远小于这个量级。
	if len(artifactThumbCache) > 64 {
		artifactThumbCache = map[string]artifactThumbEntry{}
	}
	artifactThumbCache[a.Path] = artifactThumbEntry{
		modTime: stat.ModTime().UnixNano(),
		size:    stat.Size(),
		bitmap:  bitmap,
	}
	artifactThumbMu.Unlock()
	return bitmap
}

// renderToolArtifacts 在工具卡摘要行下方渲染产物缩略图/文件条目。
// 收起态也显示：截图是「这次调用做了什么」最直观的证据。
func (app *ChatApp) renderToolArtifacts(c *ui.Context, tool *ToolDisplayItem) {
	if tool == nil || len(tool.Artifacts) == 0 {
		return
	}
	tk := themeutil.Of(c)
	items := tool.Artifacts
	if len(items) > artifactChipsMax {
		items = items[:artifactChipsMax]
	}

	ui.Row(c).FillWidth().Padding(0, 4, 4, 6).Gap(8).AlignItems(ui.Center).Children(func() {
		for _, artifact := range items {
			app.renderToolArtifactChip(c, tk, tool, artifact)
		}
		if rest := len(tool.Artifacts) - len(items); rest > 0 {
			display.Text(c, fmt.Sprintf("+%d", rest), display.TextProps{
				Type: display.TextSecondary, FontSize: FontCaption,
			})
		}
	})
}

func (app *ChatApp) renderToolArtifactChip(c *ui.Context, tk *theme.Tokens, tool *ToolDisplayItem, artifact types.ToolArtifact) {
	label := artifact.Label
	if label == "" {
		label = artifact.Name
	}
	if label == "" {
		label = filepath.Base(artifact.Path)
	}

	chip := ui.ButtonBase(c).Row().Height(48).Padding(4, 8).Radius(tk.BorderRadiusSM).
		MaxWidth(280).
		Background(tk.FillQuaternary).Border(1, tk.BorderSecondary).
		Cursor(ui.CursorPointer).Label("Open artifact " + label)
	chip.Children(func() {
		if artifact.Kind == "image" {
			if bitmap := artifactThumbnail(artifact); bitmap != nil {
				ui.Image(c, bitmap).Size(64, 40).Radius(4).Fit(ui.Cover)
			} else {
				display.Icon(c, lucide.Image(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextSecondary)
			}
		} else {
			display.Icon(c, lucide.FileText(), display.IconProps{Size: display.IconSmall}).TextColor(tk.TextSecondary)
		}

		ui.Column(c).Gap(1).Children(func() {
			display.Text(c, label, display.TextProps{FontSize: FontCaption, Rows: 1})
			meta := artifact.MIME
			if artifact.Bytes > 0 {
				meta = formatArtifactBytes(artifact.Bytes) + " · " + meta
			}
			if meta != "" {
				display.Text(c, meta, display.TextProps{
					Type: display.TextSecondary, FontSize: FontCaption, Rows: 1,
				})
			}
		})
	})
	if chip.Clicked() {
		app.openToolArtifact(tool, artifact)
	}
}

// openToolArtifact 打开产物：图片走预览弹窗，文本走右侧面板，其余提示保存路径。
func (app *ChatApp) openToolArtifact(tool *ToolDisplayItem, artifact types.ToolArtifact) {
	if artifact.Path == "" {
		return
	}
	if artifact.Kind == "image" {
		app.openArtifactImage(artifact)
		return
	}
	if isTextArtifact(artifact) {
		app.openToolFileInSidePane(artifact.Path, tool)
		return
	}
	app.toast(feedback.ToastInfo, locales.ToolArtifactsSaved(), artifact.Path)
}

// openArtifactImage 读取产物文件并复用图片预览弹窗。
func (app *ChatApp) openArtifactImage(artifact types.ToolArtifact) {
	stat, err := os.Stat(artifact.Path)
	if err != nil || stat.Size() > artifactMaxBytes {
		if err != nil {
			app.toast(feedback.ToastWarning, locales.ToolArtifactsCannotOpenImage(), err.Error())
		} else {
			app.toast(feedback.ToastWarning, locales.ToolArtifactsImageTooLarge(), locales.ToolArtifactsOpenInFileManager())
		}
		return
	}
	raw, err := os.ReadFile(artifact.Path)
	if err != nil {
		app.toast(feedback.ToastWarning, locales.ToolArtifactsCannotReadImage(), err.Error())
		return
	}
	mediaType := artifact.MIME
	if mediaType == "" {
		mediaType = "image/png"
	}
	dataURL := "data:" + mediaType + ";base64," + base64.StdEncoding.EncodeToString(raw)
	app.openImagePreview(&Attachment{
		Path:      artifact.Path,
		Name:      artifact.Name,
		MediaType: mediaType,
		Kind:      AttachmentImage,
		Size:      stat.Size(),
		DataURL:   dataURL,
	})
}

func isTextArtifact(artifact types.ToolArtifact) bool {
	if strings.HasPrefix(artifact.MIME, "text/") {
		return true
	}
	switch strings.ToLower(filepath.Ext(artifact.Path)) {
	case ".md", ".txt", ".json", ".yaml", ".yml", ".toml", ".csv", ".go", ".js", ".ts", ".tsx", ".jsx", ".py", ".rs", ".html", ".css", ".xml", ".svg", ".log":
		return true
	}
	return false
}

func formatArtifactBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGT"[exp])
}
