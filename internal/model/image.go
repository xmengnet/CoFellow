package model

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// 本文件实现「独立图片端点」客户端，供纯图片模型（gpt-image-1 / DALL·E 等）使用。
//
// 背景：这类模型没有 Chat Completions / Responses 接口，只能调用
// `POST {baseURL}/images/generations`。它不参与工具循环，一轮只产出一批图片。
// 「回复里附带图片」的模型（gemini-*-image 等）仍走 Chat 客户端，不在这里。

// 单次请求的图片数量上限，避免一次生图烧掉过多额度；与 UI 的展示上限一致。
const maxImagesPerGeneration = 4

// maxImageResponseBytes 限制响应体读取上限，避免异常网关返回超大内容拖垮内存。
const maxImageResponseBytes = 64 << 20

// imageGenerationRequest 是 /images/generations 的请求体。
//
// 字段刻意保持最小：只发所有 OpenAI 兼容端点都认识的 model/prompt/n/
// response_format。size/quality 等参数各家中转支持不一，留待后续按模型配置扩展。
type imageGenerationRequest struct {
	Model          string `json:"model"`
	Prompt         string `json:"prompt"`
	N              int    `json:"n,omitempty"`
	ResponseFormat string `json:"response_format,omitempty"`
}

// imageGenerationResponse 是 /images/generations 的响应体。
// data[].b64_json 是主路径；url 形式本轮不下载（避免 SSRF，见工具产物的同类取舍）。
type imageGenerationResponse struct {
	Data []struct {
		B64JSON       string `json:"b64_json"`
		URL           string `json:"url"`
		RevisedPrompt string `json:"revised_prompt"`
	} `json:"data"`
}

// ImageClient 是纯图片模型客户端：实现 loop.ModelClient（Chat 明确报错）与
// loop.ImageGenerator（GenerateImages 走独立端点）。TurnLoop 依据后者识别并路由。
type ImageClient struct {
	cfg        Config
	httpClient *http.Client
}

var (
	_ loop.ModelClient    = (*ImageClient)(nil)
	_ loop.ImageGenerator = (*ImageClient)(nil)
)

// NewImageClient 创建纯图片模型客户端。
func NewImageClient(cfg Config) *ImageClient {
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://api.openai.com/v1"
	}
	return &ImageClient{
		cfg:        cfg,
		httpClient: newStreamHTTPClient(cfg.Timeout),
	}
}

// Chat 实现 loop.ModelClient：纯图片模型没有对话接口，调用即视为配置错误。
// 正常情况下 TurnLoop 会先命中 ImageGenerator 分支，不会走到这里。
func (c *ImageClient) Chat(ctx context.Context, messages []types.ModelMessage, toolDefs []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	return nil, fmt.Errorf("模型 %s 是纯图片生成模型，不能用于对话；请改用对话模型或走图片生成", c.cfg.Model)
}

// GenerateImages 调用独立图片端点，返回可直接落盘的图片内容块。
func (c *ImageClient) GenerateImages(ctx context.Context, prompt string) ([]types.ContentBlock, error) {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return nil, fmt.Errorf("图片提示词不能为空")
	}

	reqBody := imageGenerationRequest{
		Model:  c.cfg.Model,
		Prompt: prompt,
		N:      1,
	}
	// gpt-image 系列不接受 response_format（始终返回 b64_json），
	// 传了会被判为未知参数；DALL·E 系列默认 url，必须显式要 b64。
	if !isGPTImageModel(c.cfg.Model) {
		reqBody.ResponseFormat = "b64_json"
	}
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("构造图片请求体: %w", err)
	}

	url := c.cfg.BaseURL + "/images/generations"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("构造图片请求: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("User-Agent", config.UserAgent())
	if key := strings.TrimSpace(c.cfg.APIKey); key != "" {
		httpReq.Header.Set("Authorization", "Bearer "+key)
	}

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("请求图片端点: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxImageResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("读取图片响应: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, newAPIError("image", resp.StatusCode, string(raw), parseRetryAfter(resp.Header.Get("Retry-After")))
	}

	var parsed imageGenerationResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("解析图片响应: %w", err)
	}
	if len(parsed.Data) == 0 {
		return nil, fmt.Errorf("图片端点未返回任何图片")
	}

	blocks := make([]types.ContentBlock, 0, len(parsed.Data))
	for i, item := range parsed.Data {
		if i >= maxImagesPerGeneration {
			break
		}
		b64 := strings.TrimSpace(item.B64JSON)
		if b64 == "" {
			// 只给了远程 URL：MVP 不下载，跳过（与工具产物的 SSRF 取舍一致）。
			continue
		}
		dataURL, mediaType := imageDataURLFromBase64(b64)
		if dataURL == "" {
			continue
		}
		blocks = append(blocks, types.ContentBlock{
			Type:      types.BlockImage,
			MediaType: mediaType,
			DataURL:   dataURL,
			Name:      fmt.Sprintf("generated-%s-%d", time.Now().Format("20060102-150405.000"), i+1),
		})
	}
	if len(blocks) == 0 {
		return nil, fmt.Errorf("图片端点只返回了 URL，暂不支持下载远程图片")
	}
	return blocks, nil
}

// isGPTImageModel 判断是否为 gpt-image / chatgpt-image 系列（不接受 response_format）。
func isGPTImageModel(modelID string) bool {
	id := strings.ToLower(strings.TrimSpace(modelID))
	return strings.Contains(id, "gpt-image") || strings.Contains(id, "chatgpt-image")
}

// imageDataURLFromBase64 把裸 base64 图片转成 data URL，并按魔数嗅探 MIME。
// 嗅探失败时按 PNG 兜底：OpenAI 图片端点默认输出 PNG。
func imageDataURLFromBase64(b64 string) (dataURL, mediaType string) {
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(raw) == 0 {
		return "", ""
	}
	mediaType = http.DetectContentType(raw)
	if !strings.HasPrefix(mediaType, "image/") {
		mediaType = "image/png"
	}
	return "data:" + mediaType + ";base64," + b64, mediaType
}
