package tools

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"fmt"
	"image"
	_ "image/gif"  // 注册尺寸解析
	_ "image/jpeg" // 注册尺寸解析
	_ "image/png"  // 注册尺寸解析
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/types"
)

// 本文件是「工具产物侧通道」的采集端。
//
// 设计取舍：Tool.Execute 仍然只返回 string。工具把截图/文件登记到本次调用的
// ArtifactSink，调度器收集后随 ExecutionResult 交给执行循环，最终落到
// ToolPart 与 tool.end 事件上。这样：
//   - 模型协议完全不变（图片不进 tool_result，避免 OpenAI-compatible 端点 400）；
//   - UI/Web/手机会话里都能拿到产物元数据；
//   - 工具实现不需要关心展示。

// ArtifactSink 收集单次工具调用的产物。并发安全：同一批只读工具会并行执行，
// 但每个调用有独立的 sink，不存在共享。
type ArtifactSink struct {
	mu    sync.Mutex
	seq   int
	items []types.ToolArtifact
}

// NewArtifactSink 创建一个空的产物收集器。
func NewArtifactSink() *ArtifactSink {
	return &ArtifactSink{}
}

// Add 登记一个产物并补齐 ID/Kind。返回最终写入的副本。
func (s *ArtifactSink) Add(a types.ToolArtifact) types.ToolArtifact {
	if s == nil {
		return a
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	if strings.TrimSpace(a.ID) == "" {
		a.ID = fmt.Sprintf("a%d", s.seq)
	}
	if strings.TrimSpace(a.Kind) == "" {
		a.Kind = ArtifactKindForMIME(a.MIME)
	}
	if a.Name == "" && a.Path != "" {
		a.Name = filepath.Base(a.Path)
	}
	s.items = append(s.items, a)
	return a
}

// Items 返回已登记产物的副本。
func (s *ArtifactSink) Items() []types.ToolArtifact {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]types.ToolArtifact(nil), s.items...)
}

type artifactSinkKey struct{}

// WithArtifactSink 把本次调用的收集器放进 ctx（调度器分发任务时调用）。
func WithArtifactSink(ctx context.Context, sink *ArtifactSink) context.Context {
	if ctx == nil || sink == nil {
		return ctx
	}
	return context.WithValue(ctx, artifactSinkKey{}, sink)
}

// ArtifactSinkFromContext 读取当前调用的产物收集器；不在调度器路径上时返回 nil。
func ArtifactSinkFromContext(ctx context.Context) *ArtifactSink {
	if ctx == nil {
		return nil
	}
	if sink, ok := ctx.Value(artifactSinkKey{}).(*ArtifactSink); ok {
		return sink
	}
	return nil
}

// AddArtifact 供工具实现调用：登记产物；没有 sink（单测/直接调用）时静默忽略。
func AddArtifact(ctx context.Context, a types.ToolArtifact) bool {
	sink := ArtifactSinkFromContext(ctx)
	if sink == nil {
		return false
	}
	sink.Add(a)
	return true
}

// NewFileArtifact 从落盘文件构造产物元数据（MIME、大小、图片尺寸）。
// 文件不存在或不是普通文件时返回错误；调用方决定是否忽略。
func NewFileArtifact(path, label string) (types.ToolArtifact, error) {
	stat, err := os.Stat(path)
	if err != nil {
		return types.ToolArtifact{}, err
	}
	if stat.IsDir() {
		return types.ToolArtifact{}, fmt.Errorf("%s is a directory", path)
	}

	ext := strings.ToLower(filepath.Ext(path))
	mimeType := mime.TypeByExtension(ext)
	if mimeType == "" {
		if f, err := os.Open(path); err == nil {
			var head [512]byte
			n, _ := f.Read(head[:])
			_ = f.Close()
			if n > 0 {
				mimeType = http.DetectContentType(head[:n])
			}
		}
	}
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}

	artifact := types.ToolArtifact{
		Kind:  ArtifactKindForMIME(mimeType),
		Path:  path,
		Name:  filepath.Base(path),
		MIME:  mimeType,
		Bytes: stat.Size(),
		Label: strings.TrimSpace(label),
	}
	if artifact.Kind == "image" {
		if f, err := os.Open(path); err == nil {
			if cfg, _, err := image.DecodeConfig(f); err == nil {
				artifact.Width = cfg.Width
				artifact.Height = cfg.Height
			}
			_ = f.Close()
		}
	}
	return artifact, nil
}

// maxGeneratedImageBytes 限制单张模型生成图片的落盘大小。
// 与工具图片回灌上限分开：这里先落盘，超大文件直接丢弃比写满磁盘更安全。
const maxGeneratedImageBytes = 20 << 20

// SaveGeneratedImage 把模型返回的 data URL 图片落到会话产物目录，返回产物元数据。
//
// 只接受 data URL：远程 URL 需要额外下载，且会把「模型输出」变成一次不受控的
// 外网请求（SSRF 面），MVP 不处理。落盘路径与会话绑定，便于逐会话清理。
func SaveGeneratedImage(ctx context.Context, dataURL, name string) (types.ToolArtifact, error) {
	mediaType, payload := splitImageDataURL(dataURL)
	if payload == "" {
		return types.ToolArtifact{}, fmt.Errorf("不支持的图片数据格式")
	}
	raw, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return types.ToolArtifact{}, fmt.Errorf("解码图片 base64: %w", err)
	}
	if len(raw) == 0 {
		return types.ToolArtifact{}, fmt.Errorf("图片内容为空")
	}
	if len(raw) > maxGeneratedImageBytes {
		return types.ToolArtifact{}, fmt.Errorf("图片超过 %d MB 上限", maxGeneratedImageBytes>>20)
	}

	ext := imageExtForMIME(mediaType)
	if ext == "" {
		mediaType = "image/png"
		ext = ".png"
	}
	base := strings.TrimSpace(filepath.Base(filepath.Clean(name)))
	if base == "" || base == "." || base == string(filepath.Separator) {
		base = "generated-" + time.Now().Format("20060102-150405.000")
	}
	if filepath.Ext(base) == "" {
		base += ext
	} else if !strings.HasPrefix(strings.ToLower(base), ".") {
		// 模型给的扩展名可能与实际 MIME 不一致；以 MIME 为准，避免预览解码失败。
		base = strings.TrimSuffix(base, filepath.Ext(base)) + ext
	}

	dir := config.ArtifactsDir(SessionFromContext(ctx))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return types.ToolArtifact{}, fmt.Errorf("创建产物目录: %w", err)
	}
	path := uniqueArtifactPath(dir, base)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		return types.ToolArtifact{}, fmt.Errorf("写入图片: %w", err)
	}
	artifact, err := NewFileArtifact(path, "模型生成图片")
	if err != nil {
		return types.ToolArtifact{}, err
	}
	// 生成图片没有工具调用可挂靠，NewFileArtifact 也不分配 ID；
	// Web/手机端要按 artifactID 取图，用目录内唯一的文件名作 ID。
	artifact.ID = filepath.Base(path)
	return artifact, nil
}

// SaveToolImage 把工具产出的图片字节落到会话产物目录，返回产物元数据。
//
// 与 SaveGeneratedImage 的差别只有「来源」：本函数用于 read / MCP 这类
// **工具结果**里的图片，不解析 data URL，调用方已经拿到原始字节。
// 落盘位置与会话绑定，Web/手机端才有稳定 URL 可取图（桌面端可直接读路径）。
func SaveToolImage(ctx context.Context, raw []byte, mediaType, name string) (types.ToolArtifact, error) {
	if len(raw) == 0 {
		return types.ToolArtifact{}, fmt.Errorf("图片内容为空")
	}
	if len(raw) > maxGeneratedImageBytes {
		return types.ToolArtifact{}, fmt.Errorf("图片超过 %d MB 上限", maxGeneratedImageBytes>>20)
	}

	ext := imageExtForMIME(mediaType)
	if ext == "" {
		mediaType = "image/png"
		ext = ".png"
	}
	base := strings.TrimSpace(filepath.Base(filepath.Clean(name)))
	if base == "" || base == "." || base == string(filepath.Separator) {
		base = "tool-image-" + time.Now().Format("20060102-150405.000")
	}
	if filepath.Ext(base) == "" {
		base += ext
	} else if !strings.HasPrefix(strings.ToLower(base), ".") {
		// 扩展名可能与真实格式不一致；以嗅探/压缩后的 MIME 为准。
		base = strings.TrimSuffix(base, filepath.Ext(base)) + ext
	}

	dir := config.ArtifactsDir(SessionFromContext(ctx))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return types.ToolArtifact{}, fmt.Errorf("创建产物目录: %w", err)
	}
	// 文件名带内容短哈希，且已存在同哈希文件时直接复用：
	// read 同一张图是常态（模型重读、多个子代理各读一次），
	// 每次写一份副本会让产物目录按调用次数膨胀。
	sum := sha1.Sum(raw)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	base = fmt.Sprintf("%s-%x%s", stem, sum[:4], filepath.Ext(base))
	path := filepath.Join(dir, base)
	if _, err := os.Stat(path); err != nil {
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			return types.ToolArtifact{}, fmt.Errorf("写入图片: %w", err)
		}
	}
	artifact, err := NewFileArtifact(path, stem)
	if err != nil {
		return types.ToolArtifact{}, err
	}
	return artifact, nil
}

// uniqueArtifactPath 在目录内为 base 找一个尚未占用的文件名。
//
// 模型给的文件名高度重复（每轮都是 generated-1.png），直接覆盖会让历史消息里
// 更早的产物指向后来的图片。冲突时依次尝试 name-2.png、name-3.png……，
// 后缀插在扩展名之前。
func uniqueArtifactPath(dir, base string) string {
	path := filepath.Join(dir, base)
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return path
	}
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for i := 2; ; i++ {
		candidate := filepath.Join(dir, fmt.Sprintf("%s-%d%s", stem, i, ext))
		if _, err := os.Stat(candidate); os.IsNotExist(err) {
			return candidate
		}
	}
}

// splitImageDataURL 拆分 data URL；只接受 base64 编码。
func splitImageDataURL(dataURL string) (mediaType, payload string) {
	raw := strings.TrimSpace(dataURL)
	if !strings.HasPrefix(raw, "data:") {
		return "", ""
	}
	rest := strings.TrimPrefix(raw, "data:")
	comma := strings.Index(rest, ",")
	if comma < 0 {
		return "", ""
	}
	meta := rest[:comma]
	if !strings.Contains(meta, "base64") {
		return "", ""
	}
	if semi := strings.Index(meta, ";"); semi >= 0 {
		meta = meta[:semi]
	}
	return strings.TrimSpace(meta), strings.TrimSpace(rest[comma+1:])
}

// imageExtForMIME 把常见图片 MIME 映射为扩展名；未知类型返回空。
func imageExtForMIME(mediaType string) string {
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "image/png":
		return ".png"
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "image/bmp":
		return ".bmp"
	}
	return ""
}

// ArtifactKindForMIME 把 MIME 归类为 UI 需要的两种呈现：image / file。
func ArtifactKindForMIME(mimeType string) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(mimeType)), "image/") {
		return "image"
	}
	return "file"
}
