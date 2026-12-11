// Package diag 收集不参与业务逻辑的运行时计数，供诊断接口读取。
//
// 存在的理由：排查「空闲时 CPU/GPU 偏高」需要先回答「到底是谁在出帧」。
// 表现层每渲染一帧调用 Frame()，HTTP 侧的 /api/system 给出累计帧数与
// 最近一段时间内的帧率；二者结合即可区分「有东西在持续请求重绘」和
// 「只是单帧很贵」。
//
// 包内只有原子计数，不认识 UI，也不认识 HTTP，内核/传输/表现三层都能引用。
package diag

import (
	"sync"
	"sync/atomic"
	"time"
)

// enabled 表示诊断计数已打开（与 COFELLOW_PPROF 同一个开关）。
//
// 默认关闭：帧计数只为排障服务，发布版不应该为了让诊断接口多一个字段
// 而在每帧热路径上多一次原子写。
var enabled atomic.Bool

// Enable 打开帧计数。只在 pprof 端点成功启动时调用。
func Enable() { enabled.Store(true) }

// Enabled 报告帧计数是否已打开。
func Enabled() bool { return enabled.Load() }

// frames 是进程启动以来的累计渲染帧数。
var frames atomic.Uint64

// Frame 由表现层在每一帧的入口调用一次；未开启诊断时是纯读取+分支，可忽略。
func Frame() {
	if !enabled.Load() {
		return
	}
	frames.Add(1)
}

// Frames 返回累计帧数。
func Frames() uint64 {
	return frames.Load()
}

var (
	sampleMu         sync.Mutex
	sampleFrames     uint64
	sampleAt         time.Time
	sampleSinceStart time.Time
)

// FPS 返回「距上次调用」之间的平均帧率。
//
// 首次调用（或距上次调用不足 200ms）返回进程启动以来的平均帧率，
// 避免把一次瞬时抖动放大成噪声。
func FPS() float64 {
	now := time.Now()
	sampleMu.Lock()
	defer sampleMu.Unlock()
	cur := frames.Load()
	if sampleSinceStart.IsZero() {
		sampleSinceStart = now
	}
	if sampleAt.IsZero() {
		sampleAt, sampleFrames = now, cur
		return averageFPS(cur, sampleSinceStart, now)
	}
	elapsed := now.Sub(sampleAt)
	if elapsed < 200*time.Millisecond {
		return averageFPS(cur, sampleSinceStart, now)
	}
	fps := float64(cur-sampleFrames) / elapsed.Seconds()
	sampleAt, sampleFrames = now, cur
	return fps
}

func averageFPS(cur uint64, since, now time.Time) float64 {
	secs := now.Sub(since).Seconds()
	if secs <= 0 {
		return 0
	}
	return float64(cur) / secs
}
