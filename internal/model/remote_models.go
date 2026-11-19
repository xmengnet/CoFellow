package model

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"zcode-go/internal/config"
)

// ListRemoteModels 向供应商拉取可用模型列表。
//   - OpenAI 兼容：GET {base}/models，Authorization: Bearer <key>
//   - Anthropic 原生：GET {base}/v1/models，x-api-key + anthropic-version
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

	protocol := strings.ToLower(strings.TrimSpace(cfg.Protocol))
	url := baseURL + "/models"
	if protocol == "anthropic" {
		if strings.HasSuffix(baseURL, "/v1") {
			url = baseURL + "/models"
		} else {
			url = baseURL + "/v1/models"
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if protocol == "anthropic" {
		req.Header.Set("x-api-key", cfg.APIKey)
		req.Header.Set("anthropic-version", "2023-06-01")
	} else {
		if cfg.APIKey != "" {
			req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
		}
	}
	req.Header.Set("Accept", "application/json")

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
		add(item.spec())
	}
	for _, id := range payload.Models {
		add(config.ModelSpec{ID: strings.TrimSpace(id)})
	}

	if len(models) == 0 {
		return nil, fmt.Errorf("返回内容里没有模型条目")
	}

	sort.SliceStable(models, func(i, j int) bool { return models[i].ID < models[j].ID })
	return models, nil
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
	Modalities struct {
		Input []string `json:"input"`
	} `json:"modalities"`

	// 工具能力：显式 tool_call=true，或在 supported_parameters 里列了 tools。
	ToolCall            bool     `json:"tool_call"`
	SupportsTools       bool     `json:"supports_tools"`
	SupportedParameters []string `json:"supported_parameters"`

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
		ID:              id,
		Name:            displayName,
		ContextWindow:   contextWindow,
		MaxOutputTokens: maxOutput,
		SupportsVision:  e.supportsVision(),
		SupportsTools:   e.supportsTools(),
		ReasoningLevels: e.reasoningLevels(),
	}
	// 展示名与 ID 相同时不重复存，省掉一份冗余数据。
	if spec.Name == spec.ID {
		spec.Name = ""
	}
	return spec
}

func (e remoteModelEntry) supportsVision() bool {
	for _, m := range e.Modalities.Input {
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
// 最后在只声明 reasoning=true 时按三档处理（与内置目录的约定一致）。
func (e remoteModelEntry) reasoningLevels() []string {
	levels := normalizeReasoningLevels(e.ReasoningLevels, func(s string) string { return s })
	if len(levels) > 0 {
		return levels
	}
	var fromSupported []string
	for _, item := range e.SupportsReasoningLevels {
		fromSupported = append(fromSupported, item.Effort)
	}
	if levels := normalizeReasoningLevels(fromSupported, func(s string) string { return s }); len(levels) > 0 {
		return levels
	}
	if e.Reasoning {
		return []string{config.ReasoningLow, config.ReasoningMedium, config.ReasoningHigh}
	}
	return nil
}

// normalizeReasoningLevels 收敛远端返回的档位写法。
// 远端可能给 "low/high/max"，也可能给大写或带前缀的写法；这里只认本地支持的
// low/medium/high 三档，未知值丢弃（宁可不显示档位，也不把无效值写进配置）。
func normalizeReasoningLevels(in []string, _ func(string) string) []string {
	seen := map[string]bool{}
	var out []string
	for _, raw := range in {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case config.ReasoningLow, "minimal", "min":
			if !seen[config.ReasoningLow] {
				seen[config.ReasoningLow] = true
				out = append(out, config.ReasoningLow)
			}
		case config.ReasoningMedium, "mid", "default":
			if !seen[config.ReasoningMedium] {
				seen[config.ReasoningMedium] = true
				out = append(out, config.ReasoningMedium)
			}
		case config.ReasoningHigh, "max", "xhigh":
			if !seen[config.ReasoningHigh] {
				seen[config.ReasoningHigh] = true
				out = append(out, config.ReasoningHigh)
			}
		}
	}
	return config.ReasoningLevelsSorted(out)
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
		return s[:160] + "…"
	}
	if s == "" {
		return "(空响应)"
	}
	return s
}
