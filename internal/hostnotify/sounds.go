// sounds.go 让 CoFellow 自己播放提示音，而不是依赖系统通知守护进程。
//
// 为什么必须自播：桌面通知只带一个「不出声」标记（Linux 是 D-Bus 的
// suppress-sound hint），真正发不发声音取决于通知守护进程。KDE 的
// Plasma 通知、dunst、mako 各有各的开关与音量，用户在 CoFellow 设置里
// 打开「通知提示音」却在系统侧被静音，就会表现为「设置没生效、从来没响过」。
// 原版 ZCode 也是自己用 <audio> 播内置音效，不靠系统通知音。
//
// 播放走 mygo 的 audio 包：纯 Go 混音后经 PulseAudio simple API
// （PipeWire 同样兼容）送到系统输出，或者回落到 ALSA。不启动任何外部
// 播放器进程，也不依赖 paplay/mpv 之类工具是否安装。
package hostnotify

import (
	_ "embed"
	"sync"

	"github.com/egoist/mygo/audio"
)

// notificationSoundWAV 是内置提示音（WAV 由 audio 包默认解码，无需额外依赖）。
//
//go:embed assets/task-notification-pop.wav
var notificationSoundWAV []byte

var (
	soundOnce  sync.Once
	sound      *audio.Sound
	soundError error
)

// notificationSound 惰性解码内置提示音。
//
// 只解码一次：Sound 是解码进内存的可复用对象，Play 可以反复触发
// （重叠播放由 audio 包自己混音）。首次调用发生在第一次通知时，
// 不在启动路径上，避免为了一个可能永远不用的音效拖慢冷启动。
func notificationSound() *audio.Sound {
	soundOnce.Do(func() {
		sound, soundError = audio.DecodeSound(notificationSoundWAV)
	})
	return sound
}

// PlayNotificationSound 播放一次提示音。
//
// 语义与调用方约定：
//   - 由 notify.Message.Silent 决定要不要调：Silent 为真（用户关了提示音）
//     时调用方不应调用本函数，这里不做二次判断，避免两处开关打架；
//   - 失败静默：没有音频设备（无声卡、CI、远程会话）、解码失败都不该
//     影响通知主链路——提示音是增强体验。
//   - 并发安全：audio.Sound.Play 可以从任意协程调用。
func PlayNotificationSound() {
	s := notificationSound()
	if s == nil {
		return
	}
	// Sound.Play 返回的是 *Player（可 SetVolume/Stop），不是 error：
	// 播放失败（没有音频设备等）只记在包级的 audio.Err() 里。这里不去查，
	// 提示音是增强体验，失败不该进日志噪声，更不该影响通知主链路。
	s.Play()
}
