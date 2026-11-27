package tools

import (
	"context"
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

	"zcode-go/internal/core/types"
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

// ArtifactKindForMIME 把 MIME 归类为 UI 需要的两种呈现：image / file。
func ArtifactKindForMIME(mimeType string) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(mimeType)), "image/") {
		return "image"
	}
	return "file"
}
