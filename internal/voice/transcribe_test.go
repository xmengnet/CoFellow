package voice

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"liyp.cc/cofellow/internal/config"
)

// TestEncodeWAVHeader 守 WAV 头的每个字段：端点按头解码，任何一处写错
// 都表现为「转写成功但返回空白」，比直接报错更难排查。
func TestEncodeWAVHeader(t *testing.T) {
	const rate, channels = 16000, 1
	samples := make([]float32, rate) // 1 秒
	samples[0] = 0.5
	wav, err := EncodeWAV(samples, rate, channels)
	if err != nil {
		t.Fatalf("EncodeWAV: %v", err)
	}
	if got := string(wav[0:4]); got != "RIFF" {
		t.Fatalf("RIFF tag = %q", got)
	}
	if got := binary.LittleEndian.Uint32(wav[4:8]); got != uint32(len(wav)-8) {
		t.Fatalf("RIFF size = %d, want %d", got, len(wav)-8)
	}
	if got := string(wav[8:12]); got != "WAVE" {
		t.Fatalf("WAVE tag = %q", got)
	}
	if got := binary.LittleEndian.Uint16(wav[20:22]); got != 1 {
		t.Fatalf("audio format = %d, want 1 (PCM)", got)
	}
	if got := binary.LittleEndian.Uint16(wav[22:24]); got != channels {
		t.Fatalf("channels = %d, want %d", got, channels)
	}
	if got := binary.LittleEndian.Uint32(wav[24:28]); got != rate {
		t.Fatalf("sample rate = %d, want %d", got, rate)
	}
	if got := binary.LittleEndian.Uint16(wav[34:36]); got != 16 {
		t.Fatalf("bits per sample = %d, want 16", got)
	}
	if got := binary.LittleEndian.Uint32(wav[40:44]); got != uint32(len(samples)*2) {
		t.Fatalf("data size = %d, want %d", got, len(samples)*2)
	}
	if got := int16(binary.LittleEndian.Uint16(wav[44:46])); got != 16383 {
		t.Fatalf("first sample = %d, want 16383 (0.5*32767)", got)
	}
}

// TestEncodeWAVClips 守削波：超过 ±1 的样本必须被夹紧，
// 否则 int32 转换溢出会变成刺耳的噪声，识别质量骤降。
func TestEncodeWAVClips(t *testing.T) {
	wav, err := EncodeWAV([]float32{2, -2}, 16000, 1)
	if err != nil {
		t.Fatalf("EncodeWAV: %v", err)
	}
	if got := int16(binary.LittleEndian.Uint16(wav[44:46])); got != 32767 {
		t.Fatalf("clipped high = %d, want 32767", got)
	}
	if got := int16(binary.LittleEndian.Uint16(wav[46:48])); got != -32767 {
		t.Fatalf("clipped low = %d, want -32767", got)
	}
}

// TestEncodeWAVRejectsEmpty 守住「空录音不发请求」：
// 端点对空文件返回 400，不如本地就给出可读错误。
func TestEncodeWAVRejectsEmpty(t *testing.T) {
	if _, err := EncodeWAV(nil, 16000, 1); err == nil {
		t.Fatal("EncodeWAV(nil) returned nil error")
	}
}

// TestClientTranscribePostsMultipart 守住请求形状：
// model/language/file 三个字段与 OpenAI 兼容端点对齐，缺任何一个都会 400。
func TestClientTranscribePostsMultipart(t *testing.T) {
	var gotModel, gotLang, gotFormat, gotFile string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/transcriptions" {
			t.Errorf("path = %q, want /v1/audio/transcriptions", r.URL.Path)
		}
		if auth := r.Header.Get("Authorization"); auth != "Bearer test-key" {
			t.Errorf("Authorization = %q", auth)
		}
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			t.Errorf("ParseMultipartForm: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		gotModel = r.FormValue("model")
		gotLang = r.FormValue("language")
		gotFormat = r.FormValue("response_format")
		file, header, err := r.FormFile("file")
		if err != nil {
			t.Errorf("FormFile: %v", err)
			return
		}
		defer file.Close()
		gotFile = header.Filename
		_ = json.NewEncoder(w).Encode(map[string]string{"text": "你好，世界"})
	}))
	defer srv.Close()

	c := NewClient(Config{BaseURL: srv.URL + "/v1", APIKey: "test-key", Model: "whisper-1", Language: "zh"})
	got, err := c.Transcribe(context.Background(), []byte("RIFFfake"), "wav")
	if err != nil {
		t.Fatalf("Transcribe: %v", err)
	}
	if got != "你好，世界" {
		t.Fatalf("text = %q", got)
	}
	if gotModel != "whisper-1" || gotLang != "zh" || gotFormat != "json" {
		t.Fatalf("fields = model:%q language:%q format:%q", gotModel, gotLang, gotFormat)
	}
	if !strings.HasSuffix(gotFile, ".wav") {
		t.Fatalf("filename = %q, want a .wav suffix", gotFile)
	}
}

// TestClientTranscribeClassifiesHTTPError 守错误分型：401 必须被认成鉴权失败，
// 界面据此提示「检查 API Key」而不是回显一段原始 JSON。
func TestClientTranscribeClassifiesHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]string{"message": "invalid api key"},
		})
	}))
	defer srv.Close()

	c := NewClient(Config{BaseURL: srv.URL + "/v1", APIKey: "bad", Model: "whisper-1"})
	_, err := c.Transcribe(context.Background(), []byte("RIFFfake"), "wav")
	var verr *Error
	if !errors.As(err, &verr) || verr.Kind != ErrorHTTP || verr.Status != http.StatusUnauthorized {
		t.Fatalf("error = %#v, want ErrorHTTP 401", err)
	}
	if !strings.Contains(err.Error(), "API Key") {
		t.Fatalf("message = %q, want it to mention the API Key", err.Error())
	}
}

// TestClientTranscribeEmptyTextIsTypedError 守住静音录音的语义：
// 端点 200 但文本为空不是「成功」，界面要能给出「没识别到语音」而不是插入空串。
func TestClientTranscribeEmptyTextIsTypedError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"text": "   "})
	}))
	defer srv.Close()

	c := NewClient(Config{BaseURL: srv.URL + "/v1", Model: "whisper-1"})
	_, err := c.Transcribe(context.Background(), []byte("RIFFfake"), "wav")
	var verr *Error
	if !errors.As(err, &verr) || verr.Kind != ErrorEmpty {
		t.Fatalf("error = %#v, want ErrorEmpty", err)
	}
}

// TestClientProbeTreatsSilenceAsReachable 守设置页「测试并保存」：
// 端点对静音返回空文本，说明连接与鉴权都通，不能误报成失败。
func TestClientProbeTreatsSilenceAsReachable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"text": ""})
	}))
	defer srv.Close()

	c := NewClient(Config{BaseURL: srv.URL + "/v1", Model: "whisper-1"})
	if err := c.Probe(context.Background()); err != nil {
		t.Fatalf("Probe on a reachable endpoint: %v", err)
	}
}

// TestResolveRequiresModel 守住「选了语音模型才显示按钮」的配置口径：
// Model 为空即未启用，即使 BaseURL/APIKey 都填了。
func TestResolveRequiresModel(t *testing.T) {
	cfg := &config.AppConfig{
		Voice: config.VoiceConfig{BaseURL: "https://api.example.com/v1", APIKey: "k"},
	}
	if _, ok := Resolve(cfg); ok {
		t.Fatal("Resolve returned ok for an empty model")
	}
	cfg.Voice.Model = "whisper-1"
	if _, ok := Resolve(cfg); !ok {
		t.Fatal("Resolve returned false for a configured model")
	}
}

// TestTranscriptionURLKeepsVersionSegment 守地址拼接：
// 供应商 BaseURL 已含 /v1，不能再补一次。
func TestTranscriptionURLKeepsVersionSegment(t *testing.T) {
	cases := map[string]string{
		"https://api.openai.com/v1":    "https://api.openai.com/v1/audio/transcriptions",
		"https://api.openai.com/v1/":   "https://api.openai.com/v1/audio/transcriptions",
		"http://127.0.0.1:8080/v1":     "http://127.0.0.1:8080/v1/audio/transcriptions",
	}
	for in, want := range cases {
		if got := TranscriptionURL(in); got != want {
			t.Errorf("TranscriptionURL(%q) = %q, want %q", in, got, want)
		}
	}
}
