package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/ui/themeutil"
	"liyp.cc/cofellow/internal/voice"
)

// TestVoiceEnabledFollowsModelSelection 守住「选了语音模型才显示按钮」：
// 只有 Model 非空才算启用，BaseURL/APIKey 填了也不算。
func TestVoiceEnabledFollowsModelSelection(t *testing.T) {
	withTempHome(t)
	cfg := config.DefaultConfig()
	cfg.Voice = config.VoiceConfig{
		ProviderID: "", BaseURL: "https://api.example.com/v1", APIKey: "k",
	}
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.refreshVoiceEnabled()
	if app.VoiceEnabled() {
		t.Fatal("voice button would show without a model")
	}

	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	cfg.Voice.Model = "whisper-1"
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	app.refreshVoiceEnabled()
	if !app.VoiceEnabled() {
		t.Fatal("voice button hidden with a configured model")
	}
}

// TestFinishVoiceSuccessInsertsAtCaret 守住转写结果落到输入框：
// 已有内容时用空格连接，且光标停在末尾，用户可以立刻继续编辑或发送。
func TestFinishVoiceSuccessInsertsAtCaret(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Input = "先写一半"

	app.finishVoiceSuccess("  语音转出来的文字 ")

	if app.Input != "先写一半 语音转出来的文字" {
		t.Fatalf("Input = %q", app.Input)
	}
	// pendingCaret 与 SetTextSelection 同为 rune 下标（中文下字节数 ≠ rune 数）。
	if !app.pendingCaretSet || app.pendingCaret != len([]rune(app.Input)) {
		t.Fatalf("caret = %d set=%v, want end of input (%d runes)", app.pendingCaret, app.pendingCaretSet, len([]rune(app.Input)))
	}
	if app.voice.Phase != voiceIdle {
		t.Fatalf("phase = %v, want idle", app.voice.Phase)
	}
}

// TestFinishVoiceSuccessOnEmptyInput 守住空输入框直接写入，不加前导空格。
func TestFinishVoiceSuccessOnEmptyInput(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)

	app.finishVoiceSuccess("你好")

	if app.Input != "你好" {
		t.Fatalf("Input = %q, want %q", app.Input, "你好")
	}
}

// TestCancelVoiceTranscriptionReturnsIdle 守住取消转写：状态回到 idle、
// 不残留错误提示，用户可以直接重新录音。
func TestCancelVoiceTranscriptionReturnsIdle(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.voice.Phase = voiceTranscribing

	app.CancelVoiceTranscription()

	if app.voice.Phase != voiceIdle {
		t.Fatalf("phase = %v, want idle", app.voice.Phase)
	}
	if app.voice.Error != "" {
		t.Fatalf("Error = %q, want empty on cancel", app.voice.Error)
	}
}

// TestVoiceCandidatesOnlyTranscription 守住候选口径：
// 供应商的语音模型下拉只能列出被标记为 transcription 的模型，
// 否则用户会把一个对话模型配成语音端点，每次都 400。
func TestVoiceCandidatesOnlyTranscription(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Providers = []config.ProviderConfig{{
		ID: "p1", Name: "P1", BaseURL: "https://api.example.com/v1",
		Models: []config.ModelSpec{
			{ID: "gpt-5", Kind: config.ModelKindChat},
			{ID: "text-embedding-3-small", Kind: config.ModelKindEmbedding},
			{ID: "whisper-1", Kind: config.ModelKindTranscription},
		},
	}}

	got := voiceCandidates(cfg, "p1")
	if len(got) != 1 || got[0].ID != "whisper-1" {
		t.Fatalf("candidates = %+v, want only whisper-1", got)
	}
}

// TestWithCurrentVoiceModelKeepsSavedEntry 守住「已保存模型必须出现在下拉里」：
// 模型目录里删除条目后，配置仍指向它时下拉要能显示，否则页面看起来像未配置。
func TestWithCurrentVoiceModelKeepsSavedEntry(t *testing.T) {
	got := withCurrentVoiceModel(nil, "whisper-1")
	if len(got) != 1 || got[0].ID != "whisper-1" || got[0].Kind != config.ModelKindTranscription {
		t.Fatalf("current model missing from candidates: %+v", got)
	}
}

// TestVoiceDeviceErrorMentionsPlatform 守住平台不支持、没有麦克风、权限被拒
// 三种失败的区分：用户要做的事完全不同（换平台 / 插设备 / 去授权）。
func TestVoiceDeviceErrorMentionsPlatform(t *testing.T) {
	msg := voiceDeviceError(voice.ErrUnsupported)
	if !strings.Contains(msg, "平台") {
		t.Fatalf("message = %q, want it to mention the platform", msg)
	}
	if msg := voiceDeviceError(voice.ErrNoDevice); !strings.Contains(msg, "麦克风") {
		t.Fatalf("message = %q, want it to mention the microphone", msg)
	}
	if msg := voiceDeviceError(voice.ErrPermission); !strings.Contains(msg, "权限") {
		t.Fatalf("message = %q, want it to mention the permission", msg)
	}
}

// TestComposerVoiceButtonIsFilledCircle 守住与参考图一致的视觉：
// 麦克风是常驻的淡色实心圆（不是幽灵图标），否则空输入框上几乎看不见。
func TestComposerVoiceButtonIsFilledCircle(t *testing.T) {
	withTempHome(t)

	cfg := config.DefaultConfig()
	cfg.Voice = config.VoiceConfig{ProviderID: "p1", Model: "whisper-1"}
	cfg.Providers = []config.ProviderConfig{{
		ID: "p1", Name: "P1", BaseURL: "https://api.example.com/v1", APIKey: "k",
		Models: []config.ModelSpec{{ID: "whisper-1", Kind: config.ModelKindTranscription}},
	}}
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	app := NewChatApp(nil, nil, nil, nil)
	app.Draft = true
	tt := ui.NewTesterWith(app.View, 1180, 800, ui.TesterOptions{Dark: true})
	tt.Frame()
	tt.Frame()

	mic, ok := tt.Find("语音输入")
	if !ok {
		t.Fatal("voice button missing")
	}
	// 圆内左侧取样：避开图标笔画，应是按钮底色而非输入卡底色。
	got := tt.Image().RGBAAt(int(mic.X+5), int(mic.Y+mic.H/2))
	if card := tt.Image().RGBAAt(int(mic.X-8), int(mic.Y+mic.H/2)); got == card {
		t.Fatalf("mic button has no fill: button %v equals card %v", got, card)
	}
}

// TestFormatVoiceDurationUsesSeconds 守住录音计时：
// time.Duration 的单位是纳秒，直接转换会让 7 秒显示成 0s。
func TestFormatVoiceDurationUsesSeconds(t *testing.T) {
	cases := map[int]string{
		0: "0s", 1: "1s", 7: "7s", 59: "59s", 60: "1m0s", 125: "2m5s",
	}
	for seconds, want := range cases {
		if got := formatVoiceDuration(seconds); got != want {
			t.Errorf("formatVoiceDuration(%d) = %q, want %q", seconds, got, want)
		}
	}
}

// TestWriteVoiceRangeInsertsAtAnchor 守住首个识别结果插到录音开始时的光标位置，
// 且区间与光标都落在语音文字末尾。
func TestWriteVoiceRangeInsertsAtAnchor(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Input = "前缀"
	app.voice.Phase = voiceRecording
	app.voice.StartAnchor = len([]rune("前缀"))
	app.voice.AnchorPrefix = "前缀"
	app.voice.LastKnownInput = app.Input

	if !app.writeVoiceRangeLocked("你好", "世界") {
		t.Fatal("writeVoiceRangeLocked returned false")
	}
	if app.Input != "前缀你好世界" {
		t.Fatalf("Input = %q", app.Input)
	}
	if app.voice.Start != 2 || app.voice.End != 6 || app.voice.CommittedLen != 2 {
		t.Fatalf("region = [%d,%d) committed=%d", app.voice.Start, app.voice.End, app.voice.CommittedLen)
	}
	if app.pendingCaret != 6 {
		t.Fatalf("caret = %d, want 6", app.pendingCaret)
	}
}

// TestWriteVoiceRangeReplacesInterim 守住后续结果整体替换临时尾部，不追加。
func TestWriteVoiceRangeReplacesInterim(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.voice.Phase = voiceRecording
	app.voice.StartAnchor = 0
	app.voice.AnchorPrefix = ""
	app.voice.LastKnownInput = ""

	app.writeVoiceRangeLocked("你好", "世")
	app.writeVoiceRangeLocked("你好", "世界。")
	if app.Input != "你好世界。" {
		t.Fatalf("Input = %q, want 你好世界。", app.Input)
	}
	if app.voice.CommittedLen != 2 {
		t.Fatalf("CommittedLen = %d, want 2", app.voice.CommittedLen)
	}
}

// TestVoiceInterimRangeColorsTail 守住临时尾部（committed 之后）被标为浅色区间。
func TestVoiceInterimRangeColorsTail(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.voice.Phase = voiceRecording
	app.voice.StartAnchor = 0
	app.voice.AnchorPrefix = ""
	app.voice.LastKnownInput = ""
	app.writeVoiceRangeLocked("你好", "世界")

	r, ok := app.voiceInterimRange(themeutil.Of(nil))
	if !ok {
		t.Fatal("interim range missing")
	}
	if r.Start != 2 || r.End != 4 {
		t.Fatalf("interim range = [%d,%d), want [2,4)", r.Start, r.End)
	}
}

// TestVoiceUserEditStopsWriting 守住用户改到语音文字本身后不再覆盖（保留用户版本）。
func TestVoiceUserEditStopsWriting(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.voice.Phase = voiceRecording
	app.voice.StartAnchor = 0
	app.voice.AnchorPrefix = ""
	app.voice.LastKnownInput = ""
	app.writeVoiceRangeLocked("你好", "")

	// 用户把「你好」改成「您好」。
	app.Input = "您好"
	if app.writeVoiceRangeLocked("你好世界", "") {
		t.Fatal("should refuse to overwrite after user edit")
	}
	if app.Input != "您好" {
		t.Fatalf("Input = %q, want user version 您好", app.Input)
	}
	if !app.voice.UserTookOver {
		t.Fatal("UserTookOver should be set")
	}
}

// TestClearVoiceRangeRemovesText 守住取消时删除已写入的语音文字。
func TestClearVoiceRangeRemovesText(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	app.Input = "保留"
	app.voice.Phase = voiceRecording
	app.voice.StartAnchor = len([]rune("保留"))
	app.voice.AnchorPrefix = "保留"
	app.voice.LastKnownInput = app.Input
	app.writeVoiceRangeLocked("语音", "")

	app.clearVoiceRangeLocked()
	if app.Input != "保留" {
		t.Fatalf("Input = %q, want 保留", app.Input)
	}
	if app.voice.Active {
		t.Fatal("voice region should be inactive after clear")
	}
}

// TestVoiceWritesToSideChatTarget 守住语音写入目标参数化：Target 非 nil 时写进
// 该 tab 的 Input 与 VoiceCaret，主输入框保持不变。
func TestVoiceWritesToSideChatTarget(t *testing.T) {
	withTempHome(t)
	app := NewChatApp(nil, nil, nil, nil)
	data := &SideChatTabData{SessionID: "sess_v"}
	app.voice.Target = data
	app.voice.Phase = voiceRecording
	app.voice.StartAnchor = 0
	app.voice.AnchorPrefix = ""
	app.voice.LastKnownInput = ""

	if !app.writeVoiceRangeLocked("你好", "世界") {
		t.Fatal("writeVoiceRangeLocked returned false")
	}
	if data.Input != "你好世界" {
		t.Fatalf("data.Input = %q, want 你好世界", data.Input)
	}
	if app.Input != "" {
		t.Fatalf("main Input should stay empty, got %q", app.Input)
	}
	if !data.VoiceCaretSet || data.VoiceCaret != 4 {
		t.Fatalf("VoiceCaret = %d set=%v, want 4", data.VoiceCaret, data.VoiceCaretSet)
	}
}
