// Package voice 把一段麦克风采集的 PCM 转成文本。
//
// 它做四件事：把交错 float32 帧封装成 WAV、按 OpenAI 兼容的
// `POST {base}/audio/transcriptions` 上传、把错误收敛成可读的中文，
// 以及（recorder.go）从默认麦克风采集（设备访问交给 kolo-audio）。
// UI 状态机不在这里，属于表现层（internal/ui 的 composer 语音按钮）。
//
// 为什么不做成本地模型：CoFellow 的目标是单二进制分发，whisper.cpp 的
// 模型与运行时要额外分发几十到几百 MB；远程端点能复用用户已经配好的
// 供应商 BaseURL/APIKey，与知识库嵌入模型的做法一致。
package voice

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/config"
)

// Config 是一次转写请求的连接参数，来自用户选中的语音模型供应商。
type Config struct {
	BaseURL string
	APIKey  string
	// Model 是端点上的模型名，例如 whisper-1 / FunAudioLLM/SenseVoiceSmall。
	Model string
	// Language 是 ISO-639-1 语言提示；空表示让端点自动识别。
	Language string
	// Prompt 是可选的上文提示：带上专有名词与标点风格能提升准确率。
	Prompt string
	// InputDeviceID 是录音使用的麦克风；空表示跟随系统默认。
	InputDeviceID string
}

// Resolve 把配置里的语音选择解析成一次调用需要的连接参数。
//
// ok=false 表示用户没有选择语音模型：调用方据此隐藏录音入口，
// 与 Cherry Studio 的 `feature.voice.recognition.model_id` 语义一致。
func Resolve(cfg *config.AppConfig) (Config, bool) {
	if cfg == nil {
		return Config{}, false
	}
	baseURL, apiKey, model, ok := cfg.ResolveVoice()
	if !ok {
		return Config{}, false
	}
	return Config{
		BaseURL:  baseURL,
		APIKey:   apiKey,
		Model:    model,
		Language: strings.TrimSpace(cfg.Voice.Language),
		// 设备选择与转写端点无关，但录音入口只有一处取配置的地方，
		// 放在一起免得调用方再读一次盘。
		InputDeviceID: strings.TrimSpace(cfg.Voice.InputDeviceID),
	}, true
}

// Transcriber 把录音转写成文本。接口单独存在是为了让 UI 能替换成假实现，
// 也让以后加本地模型时不必改调用方。
type Transcriber interface {
	Transcribe(ctx context.Context, audio []byte, format string) (string, error)
}

// Client 是 OpenAI 兼容的语音转写客户端。
type Client struct {
	cfg        Config
	httpClient *http.Client
}

// NewClient 构造转写客户端。BaseURL 为空时退回 OpenAI 官方端点。
func NewClient(cfg Config) *Client {
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://api.openai.com/v1"
	}
	return &Client{
		cfg: cfg,
		// 转写是同步长请求：一分钟音频在慢端点上可能跑十几秒。
		httpClient: &http.Client{Timeout: 120 * time.Second},
	}
}

// ModelID 返回端点上的模型名，用于设置页展示与测试结果。
func (c *Client) ModelID() string { return c.cfg.Model }

// TranscriptionURL 返回转写端点地址。
//
// 与知识库嵌入一致：用户填的 BaseURL 已经带 /v1（与供应商 BaseURL 同口径），
// 因此这里只补 /audio/transcriptions。也兼容用户把 /v1 漏掉的写法——
// 那种情况下多数中转仍会 404，错误信息里会带上实际请求地址，便于排查。
func TranscriptionURL(baseURL string) string {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = "https://api.openai.com/v1"
	}
	return baseURL + "/audio/transcriptions"
}

type transcriptionResponse struct {
	Text string `json:"text"`
	// 部分端点（如 SiliconFlow）返回 error 字段而不是 HTTP 错误码。
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    any    `json:"code"`
	} `json:"error"`
}

// Transcribe 上传一段音频并返回转写文本。
//
// format 是封装格式（"wav"），作为文件名后缀与 Content-Type 的依据：
// OpenAI 的端点按扩展名解码，format 传错会得到「Could not decode」。
func (c *Client) Transcribe(ctx context.Context, audio []byte, format string) (string, error) {
	req, url, err := c.buildRequest(ctx, audio, format, false)
	if err != nil {
		return "", err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", &Error{Kind: ErrorNetwork, URL: url, Err: err}
	}
	defer resp.Body.Close()

	// 转写响应是纯文本 JSON，几百 KB 上限足够容纳任何正常回复。
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", fmt.Errorf("读取转写响应：%w", err)
	}
	parsed, perr := parseTranscriptionJSON(raw, resp.StatusCode, url)
	if perr != nil {
		return "", perr
	}
	text := strings.TrimSpace(parsed)
	if text == "" {
		return "", &Error{Kind: ErrorEmpty, URL: url}
	}
	return text, nil
}

// TranscribeStream 请求服务端以 SSE 流式返回增量文字，并在每个增量到达时
// 调用 onDelta(delta)。返回值是完整文本（优先取 transcription.done 的全量
// 快照，未给快照时用所有 delta 拼接）。
//
// 兼容非流式端点：如果服务端忽略 stream=true、直接返回 application/json，
// 就在收到完整响应后回调一次完整文本——调用方因此不需要探测模型是否支持 SSE。
func (c *Client) TranscribeStream(ctx context.Context, audio []byte, format string, onDelta func(string)) (string, error) {
	req, url, err := c.buildRequest(ctx, audio, format, true)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "text/event-stream, application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", &Error{Kind: ErrorNetwork, URL: url, Err: err}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		_, perr := parseTranscriptionJSON(raw, resp.StatusCode, url)
		return "", perr
	}
	if !strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		if err != nil {
			return "", fmt.Errorf("读取转写响应：%w", err)
		}
		text, perr := parseTranscriptionJSON(raw, resp.StatusCode, url)
		if perr != nil {
			return "", perr
		}
		if t := strings.TrimSpace(text); t != "" && onDelta != nil {
			onDelta(text)
		}
		if strings.TrimSpace(text) == "" {
			return "", &Error{Kind: ErrorEmpty, URL: url}
		}
		return strings.TrimSpace(text), nil
	}

	var sb strings.Builder
	finalText := ""
	reader := bufio.NewReaderSize(resp.Body, 32*1024)
	for {
		line, rerr := reader.ReadString('\n')
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "data:") {
			payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if payload == "[DONE]" {
				break
			}
			var ev struct {
				Type  string `json:"type"`
				Text  string `json:"text"`
				Delta string `json:"delta"`
				Error *struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if json.Unmarshal([]byte(payload), &ev) == nil {
				switch {
				case ev.Error != nil && ev.Error.Message != "":
					return "", &Error{Kind: ErrorHTTP, Status: http.StatusOK, URL: url, Message: ev.Error.Message}
				case strings.Contains(ev.Type, "delta"):
					d := ev.Text
					if d == "" {
						d = ev.Delta
					}
					if d != "" {
						sb.WriteString(d)
						if onDelta != nil {
							onDelta(d)
						}
					}
				case strings.Contains(ev.Type, "done") || ev.Type == "":
					if ev.Text != "" {
						finalText = ev.Text
					}
				}
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			return "", &Error{Kind: ErrorNetwork, URL: url, Err: rerr}
		}
	}
	text := strings.TrimSpace(finalText)
	if text == "" {
		text = strings.TrimSpace(sb.String())
	}
	if text == "" {
		return "", &Error{Kind: ErrorEmpty, URL: url}
	}
	return text, nil
}

func (c *Client) buildRequest(ctx context.Context, audio []byte, format string, stream bool) (*http.Request, string, error) {
	if len(audio) == 0 {
		return nil, "", fmt.Errorf("录音为空")
	}
	if strings.TrimSpace(c.cfg.Model) == "" {
		return nil, "", fmt.Errorf("未配置语音模型")
	}
	format = strings.ToLower(strings.TrimSpace(format))
	if format == "" {
		format = "wav"
	}

	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	if err := w.WriteField("model", c.cfg.Model); err != nil {
		return nil, "", fmt.Errorf("构造转写请求：%w", err)
	}
	if lang := strings.TrimSpace(c.cfg.Language); lang != "" {
		if err := w.WriteField("language", lang); err != nil {
			return nil, "", fmt.Errorf("构造转写请求：%w", err)
		}
	}
	if prompt := strings.TrimSpace(c.cfg.Prompt); prompt != "" {
		if err := w.WriteField("prompt", prompt); err != nil {
			return nil, "", fmt.Errorf("构造转写请求：%w", err)
		}
	}
	// response_format=json 是默认值，但中转实现未必；显式传出让解析口径稳定。
	if err := w.WriteField("response_format", "json"); err != nil {
		return nil, "", fmt.Errorf("构造转写请求：%w", err)
	}
	if stream {
		if err := w.WriteField("stream", "true"); err != nil {
			return nil, "", fmt.Errorf("构造转写请求：%w", err)
		}
	}
	part, err := w.CreateFormFile("file", "speech."+format)
	if err != nil {
		return nil, "", fmt.Errorf("构造转写请求：%w", err)
	}
	if _, err := part.Write(audio); err != nil {
		return nil, "", fmt.Errorf("构造转写请求：%w", err)
	}
	if err := w.Close(); err != nil {
		return nil, "", fmt.Errorf("构造转写请求：%w", err)
	}

	url := TranscriptionURL(c.cfg.BaseURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, &body)
	if err != nil {
		return nil, "", fmt.Errorf("转写请求无效：%w", err)
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", config.UserAgent())
	if c.cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	}
	return req, url, nil
}

func parseTranscriptionJSON(raw []byte, status int, url string) (string, error) {
	var parsed transcriptionResponse
	jsonErr := json.Unmarshal(raw, &parsed)
	if status != http.StatusOK {
		msg := strings.TrimSpace(string(raw))
		if jsonErr == nil && parsed.Error != nil && parsed.Error.Message != "" {
			msg = parsed.Error.Message
		}
		return "", &Error{Kind: ErrorHTTP, Status: status, URL: url, Message: truncate(msg, 400)}
	}
	if jsonErr != nil {
		return "", &Error{Kind: ErrorDecode, URL: url, Message: truncate(string(raw), 200)}
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return "", &Error{Kind: ErrorHTTP, Status: status, URL: url, Message: parsed.Error.Message}
	}
	return parsed.Text, nil
}

// ErrorKind 是转写失败的分型：界面据此给出「改配置」「重试」「换个网络」
// 三种不同的下一步，而不是把所有失败都显示成同一句话。
type ErrorKind int

const (
	// ErrorNetwork 表示请求没发出去或连接中断（断网、证书、超时）。
	ErrorNetwork ErrorKind = iota + 1
	// ErrorHTTP 表示端点返回了非 200（401 没 Key、404 端点不对、429 限流）。
	ErrorHTTP
	// ErrorDecode 表示 200 但响应不是预期的 JSON。
	ErrorDecode
	// ErrorEmpty 表示 200 但文本为空（静音录音、模型判为无语音）。
	ErrorEmpty
)

// Error 是带分型的转写错误，Error() 给出可直接展示的中文说明。
type Error struct {
	Kind    ErrorKind
	Status  int
	URL     string
	Message string
	Err     error
}

func (e *Error) Error() string {
	switch e.Kind {
	case ErrorNetwork:
		return fmt.Sprintf("无法连接语音服务（%s）：%v", e.URL, e.Err)
	case ErrorHTTP:
		switch e.Status {
		case http.StatusUnauthorized, http.StatusForbidden:
			return fmt.Sprintf("语音服务鉴权失败（HTTP %d），请检查 API Key", e.Status)
		case http.StatusNotFound:
			return fmt.Sprintf("语音服务没有该端点（HTTP 404）：%s；请确认 BaseURL 是否以 /v1 结尾、模型名是否正确", e.URL)
		case http.StatusTooManyRequests:
			return "语音服务限流（HTTP 429），请稍后重试"
		}
		return fmt.Sprintf("语音服务返回 HTTP %d：%s", e.Status, e.Message)
	case ErrorDecode:
		return fmt.Sprintf("无法解析语音服务响应：%s", e.Message)
	case ErrorEmpty:
		return "没有识别到语音内容"
	default:
		return "语音转写失败"
	}
}

func (e *Error) Unwrap() error { return e.Err }

// truncate 截断长错误消息，避免把整页 HTML 塞进 toast。
func truncate(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}

// EncodeWAV 把交错 float32 帧封装成 16-bit PCM 的 WAV。
//
// 为什么转成 16 位而不是直接写 float WAV：Whisper 端点对 32 位浮点
// WAV 的支持并不统一（部分中转按 16 位解码），16 位是各家的共同分母；
// 语音识别用 16 位精度完全够用，体积也只有一半。
func EncodeWAV(samples []float32, rate, channels int) ([]byte, error) {
	if rate <= 0 {
		return nil, fmt.Errorf("WAV 采样率无效：%d", rate)
	}
	if channels != 1 && channels != 2 {
		return nil, fmt.Errorf("WAV 声道数无效：%d", channels)
	}
	frames := len(samples) / channels
	if frames == 0 {
		return nil, fmt.Errorf("录音为空")
	}
	pcm := make([]byte, frames*channels*2)
	for i := 0; i < frames*channels; i++ {
		v := samples[i]
		if v > 1 {
			v = 1
		} else if v < -1 {
			v = -1
		}
		// 对称量化：-1 → -32767，1 → 32767，避免 -32768 的取反溢出。
		binary.LittleEndian.PutUint16(pcm[i*2:], uint16(int32(v*32767)))
	}

	const headerSize = 44
	out := make([]byte, headerSize+len(pcm))
	byteRate := rate * channels * 2
	blockAlign := channels * 2
	copy(out[0:4], "RIFF")
	binary.LittleEndian.PutUint32(out[4:8], uint32(36+len(pcm)))
	copy(out[8:12], "WAVE")
	copy(out[12:16], "fmt ")
	binary.LittleEndian.PutUint32(out[16:20], 16) // fmt 块长度
	binary.LittleEndian.PutUint16(out[20:22], 1)  // PCM
	binary.LittleEndian.PutUint16(out[22:24], uint16(channels))
	binary.LittleEndian.PutUint32(out[24:28], uint32(rate))
	binary.LittleEndian.PutUint32(out[28:32], uint32(byteRate))
	binary.LittleEndian.PutUint16(out[32:34], uint16(blockAlign))
	binary.LittleEndian.PutUint16(out[34:36], 16) // 位深
	copy(out[36:40], "data")
	binary.LittleEndian.PutUint32(out[40:44], uint32(len(pcm)))
	copy(out[headerSize:], pcm)
	return out, nil
}

// Probe 用一段极短静音验证端点的连通性与鉴权，供设置页「测试并保存」使用。
//
// 用静音而不是真实录音：设置页不该打开麦克风，而大多数端点对静音返回
// 空文本（ErrorEmpty）而不是报错——那正说明「连接与鉴权都没问题」。
func (c *Client) Probe(ctx context.Context) error {
	const rate = 16000
	silence := make([]float32, rate/2) // 0.5 秒
	wav, err := EncodeWAV(silence, rate, 1)
	if err != nil {
		return err
	}
	_, err = c.Transcribe(ctx, wav, "wav")
	var verr *Error
	if errors.As(err, &verr) && verr.Kind == ErrorEmpty {
		return nil
	}
	return err
}
