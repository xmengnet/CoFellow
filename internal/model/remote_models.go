package model

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/pkg/modelcatalog"
)

// ListRemoteModels 向供应商拉取可用模型列表。
//   - OpenAI 兼容 / Responses：GET {base}/models，Authorization: Bearer <key>
//   - Anthropic 原生：GET {base}/v1/models，x-api-key + anthropic-version
//
// Responses 与 Chat Completions 共用同一份模型目录接口：协议差别只在生成端点，
// 目录端点都是 /models（原版 ZCode 的 provider 配置也这么分：baseURL + paths）。
//
// 返回的 RemoteModel 带供应商能提供的元数据（上下文窗口、输出上限、模态、
// 思考档位、工具能力）。不同实现的字段名并不统一：
//   - 标准 OpenAI：只有 id / owned_by，没有能力信息；
//   - NewAPI / OneAPI / OpenRouter：额外给 context_length、max_output_tokens、
//     modalities、supported_parameters、reasoning_levels；
//   - Anthropic：display_name、max_input_tokens。
//
// 缺失字段一律留零值/空，由上层（设置页导入）决定兜底，不在这里编造事实。
func ListRemoteModels(ctx context.Context, cfg config.ModelConfig) ([]config.ModelSpec, error) {
	baseURL := strings.TrimSpace(cfg.BaseURL)
	if baseURL == "" {
		return nil, fmt.Errorf("接口地址为空")
	}
	baseURL = strings.TrimRight(baseURL, "/")

	// 显式协议优先；为空时按地址/模型名推断，与请求层同一套判定，
	// 否则会出现「列表走 Anthropic、请求走 Chat」的错配。
	protocol := config.EffectiveProtocol(cfg.Protocol, baseURL, cfg.ModelName)
	url := modelsURL(protocol, baseURL, false)

	body, statusErr := fetchModelsBody(ctx, url, cfg)
	// 回退一次：kind=all 是网关（Magpie）的扩展参数，标准 OpenAI 兼容
	// 端点会忽略它，但个别严格实现会以 400 拒绝未知 query。去掉参数
	// 重试，保证「拉取模型列表」在这些端点上不会整个失败。
	if statusErr != nil && strings.Contains(url, "?kind=all") {
		body, statusErr = fetchModelsBody(ctx, strings.TrimSuffix(url, "?kind=all"), cfg)
	}
	if statusErr != nil {
		return nil, statusErr
	}

	// 多数实现返回 {"data":[{"id": "..."}], ...}；部分简化实现返回 {"models":["..."]}。
	var payload struct {
		Data   []remoteModelEntry `json:"data"`
		Models []string           `json:"models"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("解析模型列表失败: %w", err)
	}

	models := make([]config.ModelSpec, 0, len(payload.Data)+len(payload.Models))
	seen := make(map[string]bool, len(payload.Data)+len(payload.Models))
	add := func(spec config.ModelSpec) {
		if spec.ID == "" || seen[spec.ID] {
			return
		}
		seen[spec.ID] = true
		models = append(models, spec)
	}
	for _, item := range payload.Data {
		// 纯视频模型（kind=video）没有对应的 ModelSpec 能力位，
		// 纳入列表会让它在聊天菜单里变成一个点了必失败的对话模型。
		if item.isVideoOnly() {
			continue
		}
		add(item.spec())
	}
	for _, id := range payload.Models {
		add(config.ModelSpec{ID: strings.TrimSpace(id)})
	}

	// 网关（Magpie / New-API）的 /models 默认只返回对话模型，嵌入模型需要
	// ?kind=embedding 再取一次。这里做一次可选探测：端点不认这个参数时
	// 会忽略它并返回同一批数据，按 ID 去重后不会产生副作用。
	//
	// 通用性优先：不按供应商 ID 特判，任何 OpenAI 兼容端点都走这条路径。
	embeddingURL := modelsURL(protocol, baseURL, true)
	if embeddingURL != url {
		if extra, err := fetchModelList(ctx, embeddingURL, cfg); err == nil {
			for _, item := range extra {
				add(item.spec())
			}
		}
	}

	if len(models) == 0 {
		return nil, fmt.Errorf("返回内容里没有模型条目")
	}

	// 保留供应商返回的顺序：设置页「获取模型列表」按远端顺序对齐，
	// 这里再按 ID 排序会让用户看到的顺序与上游不一致。
	return models, nil
}

// fetchModelsBody 请求模型列表地址并返回响应体，供解析与回退重试共用。
func fetchModelsBody(ctx context.Context, url string, cfg config.ModelConfig) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	protocol := config.EffectiveProtocol(cfg.Protocol, cfg.BaseURL, cfg.ModelName)
	if protocol == config.ProtocolAnthropic {
		req.Header.Set("x-api-key", cfg.APIKey)
		req.Header.Set("anthropic-version", "2023-06-01")
	} else if cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	}
	req.Header.Set("Accept", "application/json")
	// 显式设 UA：否则 net/http 会发 Go-http-client/1.1（见 config.UserAgent）。
	req.Header.Set("User-Agent", config.UserAgent())

	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求失败: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("读取响应失败: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, brief(string(body)))
	}
	return body, nil
}

// modelsURL 拼接模型列表地址。embeddingOnly 时附加通用的 kind=embedding 过滤。
//
// Anthropic 原生协议的 /models 不支持用途过滤，返回原地址（调用方会跳过）。
func modelsURL(protocol, baseURL string, embeddingOnly bool) string {
	url := baseURL + "/models"
	if protocol == config.ProtocolAnthropic {
		if !strings.HasSuffix(baseURL, "/v1") {
			url = baseURL + "/v1/models"
		}
		if embeddingOnly {
			return url // 不支持按用途过滤
		}
		return url
	}
	if embeddingOnly {
		return url + "?kind=embedding"
	}
	// Magpie 等网关的 /models 默认只返回对话模型，image/video/embedding/
	// rerank 需要用 kind 显式声明。kind=all 一次取全，标准 OpenAI 兼容
	// 端点会忽略未知 query，行为不变。
	return url + "?kind=all"
}

// fetchModelList 请求一个模型列表地址并解析；失败返回错误由调用方决定是否忽略。
func fetchModelList(ctx context.Context, url string, cfg config.ModelConfig) ([]remoteModelEntry, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", config.UserAgent())

	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	var payload struct {
		Data []remoteModelEntry `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	return payload.Data, nil
}

// remoteModelEntry 是 /models 返回的单条模型。字段按各家常见命名收集，
// 缺失的保持零值——「没给」与「不支持」是两件事，留给上层判断。
type remoteModelEntry struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`

	// 上下文窗口：OpenAI 兼容实现常用 context_length；Anthropic 用 max_input_tokens。
	ContextLength  int `json:"context_length"`
	ContextWindow  int `json:"context_window"`
	MaxInputTokens int `json:"max_input_tokens"`

	MaxOutputTokens int `json:"max_output_tokens"`
	MaxTokens       int `json:"max_tokens"` // 少数实现沿用 OpenAI 请求体字段名

	// Modalities 形如 {"input":["text","image"],"output":["text"]}。
	// input 含 image = 能看图；output 含 image = 能在回复里直接出图。
	// 两者必须分开判断：能看图的模型不一定能出图。
	Modalities struct {
		Input  []string `json:"input"`
		Output []string `json:"output"`
	} `json:"modalities"`
	// Architecture 是 OpenRouter 的等价声明：input_modalities / output_modalities。
	// 两家字段名不同，必须都读；否则 OpenRouter 的图片模型永远识别不出来。
	Architecture struct {
		InputModalities  []string `json:"input_modalities"`
		OutputModalities []string `json:"output_modalities"`
	} `json:"architecture"`

	// 工具能力：显式 tool_call=true，或在 supported_parameters 里列了 tools。
	ToolCall            bool     `json:"tool_call"`
	SupportsTools       bool     `json:"supports_tools"`
	SupportedParameters []string `json:"supported_parameters"`

	// Type / Object 声明条目类型：embedding 表示嵌入模型。
	Type   string `json:"type"`
	Object string `json:"object"`
	// Kind 是部分网关（Magpie / New-API）给模型打的用途标签，值 "embedding"。
	Kind string `json:"kind"`

	// 思考档位：reasoning=true 但没有档位列表时按 low/medium/high 处理。
	Reasoning               bool     `json:"reasoning"`
	ReasoningLevels         []string `json:"reasoning_levels"`
	SupportsReasoningLevels []struct {
		Effort string `json:"effort"`
	} `json:"supported_reasoning_levels"`
}

// spec 把一条远端记录换算成本地 ModelSpec。
func (e remoteModelEntry) spec() config.ModelSpec {
	id := strings.TrimSpace(e.ID)
	if id == "" {
		id = strings.TrimSpace(e.Name)
	}
	if id == "" {
		return config.ModelSpec{}
	}
	displayName := strings.TrimSpace(e.DisplayName)

	contextWindow := firstPositive(e.ContextLength, e.ContextWindow, e.MaxInputTokens)
	maxOutput := firstPositive(e.MaxOutputTokens, e.MaxTokens)

	spec := config.ModelSpec{
		ID:                  id,
		Name:                displayName,
		ContextWindow:       contextWindow,
		MaxOutputTokens:     maxOutput,
		SupportsVision:      e.supportsVision(),
		SupportsImageOutput: e.supportsImageOutput(),
		// 远端 /models 不区分「对话里出图」与「纯图片端点」，按家族规则补一次：
		// gpt-image / DALL·E 等没有 chat 接口，必须走独立图片端点。
		ImageGeneration: modelcatalog.ImageGenerationSupported("", id),
		SupportsTools:   e.supportsTools(),
		ReasoningLevels: e.reasoningLevels(),
	}
	// 远端很少声明模型用途；按命名族与「没有对话能力元数据」兜底归类。
	// 归类错误的代价是模型从聊天菜单消失，因此只在明确信号下判定。
	if e.declaresEmbedding() || config.LooksLikeEmbeddingModel(id) {
		spec.Kind = config.ModelKindEmbedding
	} else if e.declaresTranscription() {
		spec.Kind = config.ModelKindTranscription
	}
	// 网关用 kind=image 声明的纯图片模型（例如 codex/gpt-image-2）只能走
	// /images/generations，不能当对话模型；家族规则未必覆盖所有名字，
	// 这里以远端声明为准。
	if strings.EqualFold(strings.TrimSpace(e.Kind), "image") {
		spec.ImageGeneration = true
	}
	// 展示名与 ID 相同时不重复存，省掉一份冗余数据。
	if spec.Name == spec.ID {
		spec.Name = ""
	}
	return spec
}

func (e remoteModelEntry) supportsVision() bool {
	return hasImageModality(e.Modalities.Input) || hasImageModality(e.Architecture.InputModalities)
}

// supportsImageOutput 判断输出模态是否含 image。
// 只认 output，不拿 input 推导：看图与出图是两条独立能力。
func (e remoteModelEntry) supportsImageOutput() bool {
	return hasImageModality(e.Modalities.Output) || hasImageModality(e.Architecture.OutputModalities)
}

func hasImageModality(list []string) bool {
	for _, m := range list {
		if strings.EqualFold(strings.TrimSpace(m), "image") {
			return true
		}
	}
	return false
}

func (e remoteModelEntry) supportsTools() bool {
	if e.ToolCall || e.SupportsTools {
		return true
	}
	for _, p := range e.SupportedParameters {
		switch strings.ToLower(strings.TrimSpace(p)) {
		case "tools", "tool_choice", "function_call", "functions":
			return true
		}
	}
	return false
}

// reasoningLevels 返回思考档位：优先用显式列表，其次 supported_reasoning_levels，
// 两者都没有时返回 nil——「声明了 reasoning=true」不等于「有档位可选」。
//
// 显式列表必须原值保留：远端会返回 low/high/max、low/medium/high/xhigh/max、
// none/low/high/max 等不同组合；此前把 max/xhigh 折叠成 high、丢弃 none，
// 导致四档模型刷新后只剩两档，甚至被误认为“只能开关”。
//
// 也不能在「只有 reasoning=true」时按 low/medium/high 兜底：那会把一个不可调档的
// 模型伪装成三档，随后请求层照常下发 reasoning_effort，严格校验的上游直接 400。
// 原版 ZCode 对这类模型的规则是 `disabled/enabled` 两档 + 空 map（UI 可点但请求体
// 不加任何字段）；CoFellow 没有 option map 机制，因此这里如实返回空——上层显示
// 「不支持推理强度」，请求层因档位列表为空而不发该字段，两者一致且不会编造能力。
func (e remoteModelEntry) reasoningLevels() []string {
	levels := config.MergeReasoningLevels(e.ReasoningLevels)
	if len(levels) > 0 {
		return levels
	}
	var fromSupported []string
	for _, item := range e.SupportsReasoningLevels {
		fromSupported = append(fromSupported, item.Effort)
	}
	if levels := config.MergeReasoningLevels(fromSupported); len(levels) > 0 {
		return levels
	}
	return nil
}

// firstPositive 返回第一个正数；用于同一语义在不同实现下的多个字段名。
func firstPositive(values ...int) int {
	for _, v := range values {
		if v > 0 {
			return v
		}
	}
	return 0
}

// brief 截断错误响应正文，避免把整页 HTML 塞进 UI。
func brief(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 160 {
		return truncateUTF8Prefix(s, 160) + "…"
	}
	if s == "" {
		return "(空响应)"
	}
	return s
}

// truncateUTF8Prefix 按字节上限截断字符串，但不切断 UTF-8 多字节字符（中文等）。
func truncateUTF8Prefix(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}

// declaresEmbedding 判断远端条目是否声明了自己是嵌入模型。
// 兼容 OpenAI 的 object=model + type、网关的 kind 标签、OpenRouter 的
// architecture，以及部分实现直接给的 embedding 字段。
func (e remoteModelEntry) declaresEmbedding() bool {
	return e.declaresKind("embedding")
}

// declaresTranscription 报告远端是否显式声明这是语音转写模型。
//
// 只认 kind/type/object 这类用途字段，**不看 modalities**：
// 输入含 audio 的多模态对话模型（例如 MiMo-V2.6）也是「能听音频」，
// 但它们走 chat/completions，标成转写模型会让它们从聊天菜单消失。
func (e remoteModelEntry) declaresTranscription() bool {
	for _, k := range []string{"transcription", "transcribe", "stt", "speech-to-text"} {
		if e.declaresKind(k) {
			return true
		}
	}
	return false
}

// isVideoOnly 报告远端条目是否是纯视频模型。
//
// 视频生成既不是对话也不是图片，ModelSpec 没有能表达它的字段；
// 与其让它以「对话模型」的身份混进聊天菜单，不如在列表里略过。
func (e remoteModelEntry) isVideoOnly() bool {
	return strings.EqualFold(strings.TrimSpace(e.Kind), "video")
}

// declaresKind 在 kind/type/object 三个字段里找同一个用途值。
func (e remoteModelEntry) declaresKind(kind string) bool {
	for _, v := range []string{e.Kind, e.Type, e.Object} {
		if strings.EqualFold(strings.TrimSpace(v), kind) {
			return true
		}
	}
	return false
}
