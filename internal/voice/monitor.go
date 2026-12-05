package voice

import (
	"context"
	"errors"
	"math"
	"sync/atomic"
	"time"
)

// Monitor 实时测量麦克风的输入电平，**不保存任何录音**。
//
// 用途是设置页的「测试麦克风」：用户对着说话，界面上的音量条跟着动，
// 以确认设备选对了、系统权限开了、麦克风没被静音。
// 与 Recorder 分开是因为语义不同：Recorder 累积帧用于转写，
// 长时间测试会把整段录音留在内存里，而测试只需要最近一小段。
//
//	m, err := voice.StartMonitor(deviceID)
//	if err != nil { ... }
//	defer m.Close()
//	... m.Level() 每帧读一次 ...
type Monitor struct {
	dev    captureDevice
	cancel context.CancelFunc
	done   chan struct{}
	// rms 是最近一次读到的均方根幅度（0..1）。
	// 用原子量而不是加锁：UI 每帧读、读协程每 20ms 写。
	rms atomic.Uint64
}

// errMonitorStopped 报告测试麦克风的设备已经失效（被拔掉、被独占）。
var errMonitorStopped = errors.New("voice: the microphone stopped")

// monitorSampleRate 是测试用的采样率。与录音保持一致，
// 用户听到的「有没有声音」与真正录音时的输入是同一路信号。
const monitorSampleRate = 16000

// StartMonitor 打开指定设备（空字符串表示系统默认）开始测电平。
func StartMonitor(deviceID string) (*Monitor, error) {
	dev, err := openCapture(monitorSampleRate, 1, deviceID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	m := &Monitor{dev: dev, cancel: cancel, done: make(chan struct{})}
	go m.run(ctx)
	return m, nil
}

// run 持续读 20ms 帧并更新电平，不保留音频。
func (m *Monitor) run(ctx context.Context) {
	defer close(m.done)
	buf := make([]float32, monitorSampleRate/50)
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		if err := m.dev.read(ctx, buf); err != nil {
			// 设备被拔掉或后端失效：把电平归零，界面看到的是「安静」，
			// 而不是继续显示最后一刻的值误导用户。
			m.rms.Store(0)
			return
		}
		var sum float64
		for _, s := range buf {
			sum += float64(s) * float64(s)
		}
		m.rms.Store(math.Float64bits(math.Sqrt(sum / float64(len(buf)))))
	}
}

// Level 返回 0..1 的输入电平，供界面画音量条。
//
// 映射与 Cherry Studio 的测试麦克风一致（rms * 400 截到 100），
// 换算成 0..1 就是 rms * 4：正常说话大约落在 0.2~0.6，
// 安静时接近 0，靠近吹气会顶满——这正是用户判断「有没有收到声音」
// 所需要的分辨率。
func (m *Monitor) Level() float64 {
	if m == nil {
		return 0
	}
	return math.Min(1, math.Float64frombits(m.rms.Load())*4)
}

// Err 报告设备是否已自行失效（拔掉、被别的应用独占）。
// 返回 nil 表示仍在正常采集。
func (m *Monitor) Err() error {
	if m == nil {
		return nil
	}
	select {
	case <-m.done:
		return errMonitorStopped
	default:
		return nil
	}
}

// Close 停止测量并释放设备。可重复调用。
//
// 与 Recorder.Stop 一样留一段宽限：读循环通常瞬间结束（ctx 取消会叫醒
// 设备读），后端挂死时直接关设备把它逼出来，而不是让设置页关不掉。
func (m *Monitor) Close() {
	if m == nil {
		return
	}
	m.cancel()
	select {
	case <-m.done:
	case <-time.After(captureStopGrace):
	}
	m.dev.close()
}
