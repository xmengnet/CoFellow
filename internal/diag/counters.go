// Package diag 收集不参与业务逻辑的运行时计数，供诊断接口读取。
//
// 存在的理由：排查「空闲时 CPU/GPU 偏高」需要先回答「到底是谁在出帧」。
// 表现层每次重建视图调用一次 Build()，HTTP 侧的 /api/system 给出累计
// 重建次数与「距上次读取」的重建帧率。
//
// 注意口径：这里数的是**重建**（跑一遍 View），不是**绘制**。mygo 的
// 「只重绘上一帧元素」路径（Painter.AnimationFrame / After）不会回到
// View，所以「空闲时 CPU 高但 builds 不再增长」恰恰说明有元素在持续
// 请求重绘——这种循环用这个计数就要这样解读，不要把它当成总帧率。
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

// builds 是进程启动以来的累计视图重建次数。
var builds atomic.Uint64

// Build 由表现层在每次重建视图的入口调用一次；未开启诊断时只是一次原子读。
func Build() {
	if !enabled.Load() {
		return
	}
	builds.Add(1)
}

// Builds 返回累计重建次数。
func Builds() uint64 {
	return builds.Load()
}

var (
	sampleMu         sync.Mutex
	sampleBuilds     uint64
	sampleAt         time.Time
	sampleSinceStart time.Time
)

// BuildFPS 返回「距上次调用」之间的平均重建帧率。
//
// 首次调用（或距上次调用不足 200ms）返回进程启动以来的平均帧率，
// 避免把一次瞬时抖动放大成噪声。
func BuildFPS() float64 {
	now := time.Now()
	sampleMu.Lock()
	defer sampleMu.Unlock()
	cur := builds.Load()
	if sampleSinceStart.IsZero() {
		sampleSinceStart = now
	}
	if sampleAt.IsZero() {
		sampleAt, sampleBuilds = now, cur
		return averageRate(cur, sampleSinceStart, now)
	}
	elapsed := now.Sub(sampleAt)
	if elapsed < 200*time.Millisecond {
		return averageRate(cur, sampleSinceStart, now)
	}
	fps := float64(cur-sampleBuilds) / elapsed.Seconds()
	sampleAt, sampleBuilds = now, cur
	return fps
}

func averageRate(cur uint64, since, now time.Time) float64 {
	secs := now.Sub(since).Seconds()
	if secs <= 0 {
		return 0
	}
	return float64(cur) / secs
}
