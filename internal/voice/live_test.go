package voice

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestClient_TranscribeStream_SSEEvents(t *testing.T) {
	var gotStream string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseMultipartForm(1 << 20)
		gotStream = r.FormValue("stream")
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "event: transcription.text.delta\ndata: {\"type\":\"transcription.text.delta\",\"text\":\"你好\"}\n\n")
		_, _ = fmt.Fprint(w, "data: {\"type\":\"transcription.text.delta\",\"text\":\"世界\"}\n\n")
		_, _ = fmt.Fprint(w, "data: {\"type\":\"transcription.done\",\"text\":\"你好，世界。\"}\n\n")
	}))
	defer srv.Close()

	c := NewClient(Config{BaseURL: srv.URL, APIKey: "k", Model: "m"})
	var deltas []string
	text, err := c.TranscribeStream(context.Background(), make([]byte, 1024), "wav", func(d string) {
		deltas = append(deltas, d)
	})
	if err != nil {
		t.Fatalf("TranscribeStream: %v", err)
	}
	if gotStream != "true" {
		t.Errorf("stream form field = %q, want true", gotStream)
	}
	if strings.Join(deltas, "|") != "你好|世界" {
		t.Errorf("deltas = %v", deltas)
	}
	if text != "你好，世界。" {
		t.Errorf("final text = %q", text)
	}
}

func TestClient_TranscribeStream_FallbackJSON(t *testing.T) {
	// 端点忽略 stream=true，返回普通 JSON（例如 codex-transcribe）。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"text": "整段文本"})
	}))
	defer srv.Close()

	c := NewClient(Config{BaseURL: srv.URL, Model: "m"})
	called := 0
	text, err := c.TranscribeStream(context.Background(), make([]byte, 1024), "wav", func(d string) { called++ })
	if err != nil || text != "整段文本" || called != 1 {
		t.Fatalf("text=%q err=%v called=%d", text, err, called)
	}
}

func TestJoinVoiceText(t *testing.T) {
	cases := []struct{ a, b, want string }{
		{"你好", "世界", "你好世界"},
		{"hello", "world", "hello world"},
		{"你好", "world", "你好world"},
		{"", "你好", "你好"},
	}
	for _, tc := range cases {
		if got := joinVoiceText(tc.a, tc.b); got != tc.want {
			t.Errorf("joinVoiceText(%q,%q) = %q, want %q", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestLevelToDB(t *testing.T) {
	if levelToDB(0.001) != 0 || levelToDB(0.5) != 1 {
		t.Fatalf("levelToDB bounds wrong: %v %v", levelToDB(0.001), levelToDB(0.5))
	}
	if levelToDB(0.0223) < 0.3 || levelToDB(0.0223) > 0.5 {
		t.Fatalf("levelToDB(-33dB) = %v, want ~0.42", levelToDB(0.0223))
	}
}

func TestLiveSession_CommitAndInterim(t *testing.T) {
	// 通过 fakeCapture 走正常 Start() 采集路径：前 3.2s 有声（0.2），后 2s 静音。
	dev := &fakeCapture{}
	for i := 0; i < 160; i++ {
		c := make([]float32, 320)
		for j := range c {
			c[j] = 0.2
		}
		dev.chunks = append(dev.chunks, c)
	}
	for i := 0; i < 100; i++ {
		dev.chunks = append(dev.chunks, make([]float32, 320))
	}
	installFake(t, dev, nil)
	rec := NewRecorder(16000, 1)
	if err := rec.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}

	var updates atomic.Int32
	fn := func(ctx context.Context, wav []byte, prompt string, onDelta func(string)) (string, error) {
		updates.Add(1)
		if onDelta != nil {
			onDelta("第一段")
		}
		return "第一段", nil
	}

	var cbTexts atomic.Int32
	s := newLiveSession(rec, Config{}, LiveConfig{Interval: 300 * time.Millisecond, CommitSilence: 600 * time.Millisecond}, fn, LiveCallbacks{
		OnText: func(c, i string) { cbTexts.Add(1) },
	})
	defer s.Cancel()

	// 等待至少产生一次结果（实时 tail 或静音定稿）。
	waitFor(t, func() bool { c, i := s.Text(); return c+i != "" }, "first transcript")
	if cbTexts.Load() == 0 {
		t.Fatal("OnText callback not called")
	}
	final := s.Finish()
	if !strings.Contains(final, "第一段") {
		t.Fatalf("final = %q, want contains 第一段", final)
	}
}
