package hostnotify

import (
	"testing"

	"github.com/egoist/mygo/audio"

	"liyp.cc/cofellow/internal/notify"
)

// TestNotificationSoundDecodes 锁住内置音效可被 audio 包解码。
//
// 这条断言的价值在「嵌入路径与格式」：embed 写错文件名、换成 audio 包
// 不认的编码，都要在测试里暴露，而不是等到用户第一次收到通知时静默无声。
func TestNotificationSoundDecodes(t *testing.T) {
	if len(notificationSoundWAV) == 0 {
		t.Fatal("notification sound was not embedded")
	}
	// WAV 魔数：嵌错文件（比如嵌成 mp3 却没引入解码器）能立刻发现。
	if got := string(notificationSoundWAV[:4]); got != "RIFF" {
		t.Fatalf("embedded sound is not RIFF/WAV, first bytes %q", got)
	}
	if s := notificationSound(); s == nil {
		t.Fatal("notification sound failed to decode")
	}
}

// TestPlayNotificationSoundWithoutOutput 验证没有音频设备时不 panic。
//
// 无声卡、CI、远程会话是常态：提示音必须失败静默。这条用例在真有输出
// 设备时同样通过（只是真的响一声），所以不依赖环境。
func TestPlayNotificationSoundWithoutOutput(t *testing.T) {
	if notificationSound() == nil {
		t.Skip("no decodable sound")
	}
	// Play 没有返回值，输出打不开只记在 audio.Err()：这里只要求不 panic。
	PlayNotificationSound()
	if err := audio.Err(); err != nil {
		t.Logf("audio output unavailable (expected on headless machines): %v", err)
	}
}

// TestShouldPlaySound 锁住开关语义：用户关掉提示音（Silent）后不能再响。
//
// 这条比「能播放」更重要：判断错了用户会觉得设置无效——正是本次要修的问题。
// 只测纯函数，不碰 Sender.Show：后者会调用 mygo 的平台通知能力，
// 在没有窗口与事件循环的测试进程里会阻塞。
func TestShouldPlaySound(t *testing.T) {
	if !shouldPlaySound(notify.Message{Silent: false}) {
		t.Fatal("a loud notification should play the sound")
	}
	if shouldPlaySound(notify.Message{Silent: true}) {
		t.Fatal("a silent notification must not play the sound")
	}
}
