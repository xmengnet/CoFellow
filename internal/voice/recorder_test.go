package voice

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

var errFakeDrained = errors.New("voice: fake device drained")

// fakeCapture 每次 read 用预置值填满整个缓冲区；块用完后返回 readErr，
// 没有 readErr 就一直阻塞到 ctx 取消（模拟安静的设备）。
type fakeCapture struct {
	mu      sync.Mutex
	chunks  [][]float32
	readErr error
	closed  bool
}

func (f *fakeCapture) read(ctx context.Context, samples []float32) error {
	for i := range samples {
		samples[i] = 0
	}
	f.mu.Lock()
	if len(f.chunks) > 0 {
		c := f.chunks[0]
		f.chunks = f.chunks[1:]
		f.mu.Unlock()
		copy(samples, c)
		return nil
	}
	err := f.readErr
	f.mu.Unlock()
	if err != nil {
		return err
	}
	<-ctx.Done()
	return ctx.Err()
}

func (f *fakeCapture) close() {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
}

func installFake(t *testing.T, dev captureDevice, err error) {
	t.Helper()
	old := openCapture
	openCapture = func(rate, ch int, deviceID string) (captureDevice, error) {
		if err != nil {
			return nil, err
		}
		return dev, nil
	}
	t.Cleanup(func() { openCapture = old })
}

func waitFor(t *testing.T, cond func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !cond() {
		t.Fatalf("timed out waiting for %s", what)
	}
}

// TestRecorder_StopReturnsEveryFrame 钉住 Stop 的契约：返回读到的全部帧
// （交错），采样率与声道数原样带回。
func TestRecorder_StopReturnsEveryFrame(t *testing.T) {
	dev := &fakeCapture{chunks: [][]float32{{0.1, 0.2, 0.3}}}
	installFake(t, dev, nil)

	rec := NewRecorder(16000, 1)
	if err := rec.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	// 一次读是 rate/50 = 320 帧；等第一块落地再停，避免与读循环抢时序。
	waitFor(t, func() bool { return rec.Seconds() > 0 }, "first chunk")

	samples, rate, channels, err := rec.Stop()
	if err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if rate != 16000 || channels != 1 {
		t.Fatalf("rate/channels = %d/%d, want 16000/1", rate, channels)
	}
	if len(samples) < 320 || len(samples)%320 != 0 {
		t.Fatalf("len(samples) = %d, want a whole number of 320-frame reads", len(samples))
	}
	if samples[0] != 0.1 || samples[1] != 0.2 || samples[2] != 0.3 {
		t.Fatalf("samples[0:3] = %v, want [0.1 0.2 0.3]", samples[:3])
	}
}

// TestRecorder_StartUnsupported 钉住「平台不支持」的判据：openCapture 返回
// ErrUnsupported 时 Start 原样返回，Stop 报告同一原因。
func TestRecorder_StartUnsupported(t *testing.T) {
	installFake(t, nil, ErrUnsupported)

	rec := NewRecorder(16000, 1)
	err := rec.Start()
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("Start err = %v, want ErrUnsupported", err)
	}
	if _, _, _, stopErr := rec.Stop(); !errors.Is(stopErr, ErrUnsupported) {
		t.Fatalf("Stop err = %v, want ErrUnsupported", stopErr)
	}
}

// TestRecorder_StopKeepsFramesAfterDeviceFailure 钉住设备中途消失时的行为：
// 已读到的帧随 Stop 一起返回，设备错误记在 Err() 上。
func TestRecorder_StopKeepsFramesAfterDeviceFailure(t *testing.T) {
	deviceErr := errors.New("voice: microphone unplugged")
	dev := &fakeCapture{chunks: [][]float32{{0.5}}, readErr: deviceErr}
	installFake(t, dev, nil)

	rec := NewRecorder(8000, 1)
	if err := rec.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitFor(t, rec.Stopped, "the read loop to give up")
	if !errors.Is(rec.Err(), deviceErr) {
		t.Fatalf("Err = %v, want %v", rec.Err(), deviceErr)
	}

	samples, _, _, err := rec.Stop()
	if err != nil {
		t.Fatalf("Stop: %v", err)
	}
	// 一次读是 8000/50 = 160 帧，首帧是采集到的 0.5，其余是补零。
	if len(samples) != 160 || samples[0] != 0.5 {
		t.Fatalf("samples = %v..., want 160 frames starting with 0.5", samples[:1])
	}
}

// TestRecorder_StopUnblocksParkedRead 钉住 Stop 不靠超时：设备安静（读一直
// 阻塞）时，取消 ctx 必须让读立即返回，Stop 不能等满 2 秒的兜底。
func TestRecorder_StopUnblocksParkedRead(t *testing.T) {
	installFake(t, &fakeCapture{}, nil)

	rec := NewRecorder(16000, 1)
	if err := rec.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	time.Sleep(20 * time.Millisecond) // 让读循环进入阻塞中的读

	start := time.Now()
	samples, _, _, err := rec.Stop()
	if err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("Stop took %v, want the ctx cancel to unblock the read at once", elapsed)
	}
	if len(samples) != 0 {
		t.Fatalf("len(samples) = %d, want 0", len(samples))
	}
	if rec.Err() != nil {
		t.Fatalf("Err = %v, want nil after a normal stop", rec.Err())
	}
}

// TestMonitor_LevelTracksInput 钉住测试麦克风的电平：
// 读到的帧越大，Level 越高；设备读失败后归零（界面显示安静而不是旧值）。
func TestMonitor_LevelTracksInput(t *testing.T) {
	dev := &fakeCapture{chunks: [][]float32{
		make([]float32, 320), // 一小段静音
	}}
	for i := range dev.chunks[0] {
		dev.chunks[0][i] = 0.5 // 然后持续有声音
	}

	old := openCapture
	openCapture = func(rate, ch int, deviceID string) (captureDevice, error) {
		if deviceID != "mic-1" {
			t.Fatalf("deviceID = %q, want mic-1", deviceID)
		}
		return dev, nil
	}
	t.Cleanup(func() { openCapture = old })

	m, err := StartMonitor("mic-1")
	if err != nil {
		t.Fatalf("StartMonitor: %v", err)
	}
	waitFor(t, func() bool { return m.Level() >= 1 }, "level to reach full scale")
	m.Close()

	if lvl := m.Level(); lvl != 0 {
		t.Fatalf("Level after Close = %v, want 0", lvl)
	}
}

// TestMonitor_ReportsDeviceLoss 钉住设备失效：Err 必须非 nil，
// 设置页据此把「测试中」退回可重试状态。
func TestMonitor_ReportsDeviceLoss(t *testing.T) {
	dev := &fakeCapture{readErr: errors.New("device gone")}
	old := openCapture
	openCapture = func(rate, ch int, deviceID string) (captureDevice, error) { return dev, nil }
	t.Cleanup(func() { openCapture = old })

	m, err := StartMonitor("")
	if err != nil {
		t.Fatalf("StartMonitor: %v", err)
	}
	defer m.Close()

	waitFor(t, func() bool { return m.Err() != nil }, "device loss to be reported")
}
