package tools

import (
	"context"
	"io/fs"
	"os"
)

// preimage.go：写文件工具在执行前的「写前镜像」钩子。
//
// 为什么需要它：轮次末尾的「撤销」必须把文件还原到本轮开始前的状态。
// 会话历史只记录工具入参（edit 的 old_string/new_string、write 的 content），
// 推不出全量前像——apply_patch、多次编辑同一文件、外部进程改动都会让反推失真。
// 因此在真正落盘前读一次原文件，交给宿主配置的 sink 存起来，撤销时按原样还原。
//
// 边界：钩子只是旁路，读失败/文件过大/宿主未配置都静默跳过，绝不影响写入本身。
// 没有快照的文件在撤销时会被跳过并如实报告，而不是假装还原。

// MaxPreImageBytes 是单个文件参与快照的上限。
//
// 8MB 足够覆盖源码与常见配置；再大的文件（日志、二进制）即使快照了，
// 撤销时整份覆盖的代价与风险也高于收益，直接不参与。
const MaxPreImageBytes = 8 << 20

// PreImage 是一次写入前的文件镜像。
type PreImage struct {
	// Path 是解析后的绝对路径。
	Path string
	// Data 是写前内容；Existed 为 false 时为空。
	Data []byte
	// Existed 为 false 表示该文件在本次写入前不存在（撤销时应删除）。
	Existed bool
	// Mode 是写前权限位，撤销时原样恢复。
	Mode fs.FileMode
}

// PreImageSink 接收写前镜像。实现方负责持久化与按会话/轮次归档。
//
// 实现必须并发安全：调度器允许同一批里的写操作并发执行。
type PreImageSink interface {
	CapturePreImage(ctx context.Context, img PreImage)
}

type preImageSinkKey struct{}

// WithPreImageSink 把写前镜像接收器放进工具执行上下文。
func WithPreImageSink(ctx context.Context, sink PreImageSink) context.Context {
	if ctx == nil || sink == nil {
		return ctx
	}
	return context.WithValue(ctx, preImageSinkKey{}, sink)
}

// PreImageSinkFromContext 读取上下文里的接收器；未注入时返回 nil。
func PreImageSinkFromContext(ctx context.Context) PreImageSink {
	if ctx == nil {
		return nil
	}
	sink, _ := ctx.Value(preImageSinkKey{}).(PreImageSink)
	return sink
}

// CapturePreImage 读取 path 当前内容并交给上下文中的接收器。
//
// 文件不存在时上报 Existed=false；其它读取错误（权限、目录、超限）直接跳过——
// 写操作随后会自己给出明确错误，快照层不该抢先失败。
func CapturePreImage(ctx context.Context, path string) {
	sink := PreImageSinkFromContext(ctx)
	if sink == nil || path == "" {
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			sink.CapturePreImage(ctx, PreImage{Path: path})
		}
		return
	}
	if !info.Mode().IsRegular() || info.Size() > MaxPreImageBytes {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	sink.CapturePreImage(ctx, PreImage{Path: path, Data: data, Existed: true, Mode: info.Mode().Perm()})
}
