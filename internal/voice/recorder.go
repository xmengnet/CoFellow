package voice

import (
	"context"
	"errors"
	"math"
	"sync"
	"sync/atomic"
	"time"

	koloaudio "github.com/ciranda-dev/kolo-audio"
)

// 麦克风采集。
//
// 设备访问交给 kolo-audio（纯 Go、无 CGO）：Linux 走 PulseAudio 协议
// （PipeWire 同样服务）或 ALSA 内核接口，Windows 走 WASAPI，macOS 走
// CoreAudio，amd64/arm64 全覆盖；其余平台返回 ErrUnsupported。
// kolo-audio 目前是 v0.1.0 实验版，API 可能变化——所以它只在这里被引用，
// 对外仍是下面的 Recorder 形状，将来换库或换回上游 mygo 只改这一个文件。
//
//	rec := voice.NewRecorder(16000, 1)
//	if err := rec.Start(); err != nil { ... }
//	...
//	pcm, rate, channels, err := rec.Stop()
//
// 所有方法都可从任意协程调用；Stop 至多等一次 20ms 的设备读。

// captureStopGrace 是 Stop 等待读循环结束的上限：若干次采集延迟，
// 让繁忙的机器不至于把一次会自愈的卡顿报告成设备挂死。
const captureStopGrace = 2 * time.Second

// errStopTimeout 表示设备一直没有从读调用返回，已被强制关闭；
// 已经读到的帧仍然随错误一起返回。
var errStopTimeout = errors.New("voice: the microphone stopped responding")

// 设备层的错误直接沿用 kolo-audio 的类型，errors.Is 可以穿透它的包装：
//
//   - ErrUnsupported：当前平台没有采集后端；
//   - ErrNoDevice：没有可用的音频输入设备；
//   - ErrPermission：系统拒绝了麦克风权限（macOS）。
var (
	ErrUnsupported = koloaudio.ErrUnsupported
	ErrNoDevice    = koloaudio.ErrNoDevice
	ErrPermission  = koloaudio.ErrPermission
)

// captureDevice 从麦克风读取交错的 float32 帧。
type captureDevice interface {
	// read 把 samples 填满，设备没有帧时阻塞等待（ctx 取消即返回）；
	// 设备无法继续读取时返回错误。samples 是 len(samples)/channels 帧。
	read(ctx context.Context, samples []float32) error
	close()
}

// openCapture 打开输入设备；测试会替换它。
var openCapture = openCaptureDevice

// openCaptureDevice 打开指定麦克风，deviceID 为空表示系统默认。
//
// macOS 首次使用需要系统弹窗授权，所以先 RequestAccess：用户没作答时
// 这个调用会一直等（弹窗不会自己消失），用 60 秒兜底，超时后用户可以
// 再点一次麦克风按钮重试。Linux/Windows 上它立即返回 nil。
func openCaptureDevice(rate, ch int, deviceID string) (captureDevice, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := koloaudio.RequestAccess(ctx); err != nil {
		return nil, err
	}
	in, err := koloaudio.OpenInput(koloaudio.Config{
		DeviceID: deviceID,
		Format:   koloaudio.Format{SampleRate: rate, Channels: ch},
	})
	if err != nil {
		return nil, err
	}
	return &koloCapture{in: in}, nil
}

// koloCapture 把 kolo-audio 的 int16 流适配成 captureDevice。
type koloCapture struct {
	in  *koloaudio.Input
	buf []int16
}

// read 按 captureDevice 的契约填满 samples。
//
// kolo-audio 的 Read 一次可能只给几帧（至少一帧），所以循环到填满为止；
// 中途出错就把错误交回去，已经读到的帧保留。
func (c *koloCapture) read(ctx context.Context, samples []float32) error {
	if cap(c.buf) < len(samples) {
		c.buf = make([]int16, len(samples))
	}
	c.buf = c.buf[:len(samples)]
	filled := 0
	for filled < len(samples) {
		n, err := c.in.Read(ctx, c.buf[:len(samples)-filled])
		// int16 → float32：转写链路（EncodeWAV）按 [-1,1] 的浮点帧工作。
		for i := 0; i < n; i++ {
			samples[filled+i] = float32(c.buf[i]) / 32768
		}
		filled += n
		if err != nil {
			return err
		}
	}
	return nil
}

func (c *koloCapture) close() { _ = c.in.Close() }

// Recorder 以固定采样率与声道数从默认麦克风采集，Stop 之前一直持有
// 读到的每一帧。
//
// 一个 Recorder 只能 Start 一次：Stop 之后不能再启动，重新建一个。
type Recorder struct {
	rate     int
	channels int
	// deviceID 是选中的输入设备；空表示跟随系统默认。
	deviceID string

	mu      sync.Mutex
	dev     captureDevice
	cancel  context.CancelFunc
	stop    chan struct{} // Stop 关闭它：读循环在当前这次读之后结束
	done    chan struct{} // 读循环结束时关闭
	samples []float32
	err     error // 采集中断的原因，正常停止期间为 nil
	started bool
	stopped bool
	// peak 是最近一次 20ms 块的峰值幅度（0..1），供实时听写波形与 VAD 使用。
	// 用原子量而不是 r.mu：UI 每帧读，不想跟录音缓冲的 append 抢锁。
	peak atomic.Uint64
}

// NewRecorder 返回一个按 rate 帧/秒、1 或 2 声道采集的 Recorder。
// Start 之前不会打开麦克风。
func NewRecorder(rate, channels int) *Recorder {
	return NewRecorderOn(rate, channels, "")
}

// NewRecorderOn 与 NewRecorder 相同，但明确指定输入设备（空=系统默认）。
//
// 分开两个构造函数而不是加参数：绝大多数调用方（测试、转写）只关心
// 采样率，多一个 "" 参数只会让调用点噪音变大。
func NewRecorderOn(rate, channels int, deviceID string) *Recorder {
	if channels != 1 && channels != 2 {
		panic("voice: NewRecorder takes 1 or 2 channels")
	}
	if rate <= 0 {
		panic("voice: NewRecorder takes a positive sample rate")
	}
	return &Recorder{rate: rate, channels: channels, deviceID: deviceID}
}

// Rate 返回采样率（帧/秒）。
func (r *Recorder) Rate() int { return r.rate }

// Channels 返回声道数，1 或 2。
func (r *Recorder) Channels() int { return r.channels }

// Start 打开麦克风并开始读取。没有可用输入（或平台不支持、权限被拒）时
// 返回错误，此时 Stop 会报告同一个错误。
func (r *Recorder) Start() error {
	r.mu.Lock()
	if r.started {
		r.mu.Unlock()
		return errors.New("voice: recorder already started")
	}
	if r.stopped {
		r.mu.Unlock()
		return errors.New("voice: recorder already stopped")
	}
	dev, err := openCapture(r.rate, r.channels, r.deviceID)
	if err != nil {
		// 把失败原因记下来，Stop 原样返回：没有设备、平台不支持、
		// 权限被拒都靠它区分。
		r.err = err
		r.mu.Unlock()
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.dev = dev
	r.cancel = cancel
	r.started = true
	r.stop = make(chan struct{})
	r.done = make(chan struct{})
	rate, channels := r.rate, r.channels
	r.mu.Unlock()

	go r.run(ctx, dev, rate, channels)
	return nil
}

// run 读帧直到设备出错或 Stop 要求结束。
//
// 每次读 20ms，也就是设备一次交付的量，因此 Stop 至多等一次读。设备由
// Stop 在本循环结束后关闭；读一旦阻塞，Stop 会取消 ctx 把它叫醒。
func (r *Recorder) run(ctx context.Context, dev captureDevice, rate, channels int) {
	defer close(r.done)
	frames := rate / 50
	if frames < 1 {
		frames = 1
	}
	buf := make([]float32, frames*channels)
	for {
		select {
		case <-r.stop:
			return
		default:
		}
		if err := dev.read(ctx, buf); err != nil {
			r.mu.Lock()
			if !r.stopped && r.err == nil {
				r.err = err
			}
			r.mu.Unlock()
			return
		}
		var peak float32
		for _, s := range buf {
			if v := float32(math.Abs(float64(s))); v > peak {
				peak = v
			}
		}
		r.peak.Store(math.Float64bits(float64(peak)))
		r.mu.Lock()
		r.samples = append(r.samples, buf...)
		r.mu.Unlock()
	}
}

// Peak 返回最近一次 20ms 音频块的峰值幅度（0..1）。
func (r *Recorder) Peak() float64 {
	return math.Float64frombits(r.peak.Load())
}

// Snapshot 返回截至当前已采集帧的拷贝。录音未开始或已停止时也能读到
// 已采集的部分，供实时转写循环按需切片。
func (r *Recorder) Snapshot() []float32 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.samples) == 0 {
		return nil
	}
	out := make([]float32, len(r.samples))
	copy(out, r.samples)
	return out
}

// Stopped 报告采集是否已自行结束，Err 给出原因。
func (r *Recorder) Stopped() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.done != nil && closed(r.done)
}

// Err 返回采集中断的原因：麦克风被拔掉等情况下非空，正常停止或仍在
// 运行时为 nil。
func (r *Recorder) Err() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done == nil || !closed(r.done) {
		return nil
	}
	return r.err
}

// Stop 结束采集并返回读到的全部帧（交错）、采样率与声道数。即使
// Recorder 已自行结束，读到的帧也会返回，让半截录音仍能转写；
// 正常停止时 err 为 nil。
//
// 取消 ctx 会让阻塞中的设备读立即返回，所以下面的等待通常瞬间结束。
// 万一后端挂死，就关闭设备把它逼出来，而不是让 Stop 无限等待。
func (r *Recorder) Stop() (samples []float32, rate, channels int, err error) {
	r.mu.Lock()
	if !r.started {
		err := r.err
		if err == nil {
			err = errors.New("voice: recorder not started")
		}
		r.mu.Unlock()
		return nil, r.rate, r.channels, err
	}
	if !r.stopped {
		r.stopped = true
		close(r.stop)
		if r.cancel != nil {
			r.cancel()
		}
	}
	done := r.done
	r.mu.Unlock()

	wedge := false
	select {
	case <-done:
	case <-time.After(captureStopGrace):
		wedge = true
	}

	r.mu.Lock()
	dev := r.dev
	r.dev = nil
	out := r.samples
	r.samples = nil
	r.mu.Unlock()

	if dev != nil {
		dev.close()
	}
	if wedge {
		return out, r.rate, r.channels, errStopTimeout
	}
	return out, r.rate, r.channels, nil
}

// Seconds 返回目前已采集的时长，用于录音时的计时显示。
func (r *Recorder) Seconds() float64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return float64(len(r.samples)/r.channels) / float64(r.rate)
}

// closed 报告 ch 是否已关闭（不取走其中的值）。
func closed(ch chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}
