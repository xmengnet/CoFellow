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

// ListRemoteModels 向供应商拉取可用模型 ID 列表。
//   - OpenAI 兼容：GET {base}/models，Authorization: Bearer <key>
//   - Anthropic 原生：GET {base}/v1/models，x-api-key + anthropic-version
//
// 只读取 id 字段；缺元数据的模型由上层补默认值。
func ListRemoteModels(ctx context.Context, cfg config.ModelConfig) ([]string, error) {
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

	// 两种协议都返回 {"data":[{"id": "..."}], ...}
	var payload struct {
		Data []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"data"`
		Models []string `json:"models"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("解析模型列表失败: %w", err)
	}

	ids := make([]string, 0, len(payload.Data)+len(payload.Models))
	for _, item := range payload.Data {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			id = strings.TrimSpace(item.Name)
		}
		if id != "" {
			ids = append(ids, id)
		}
	}
	ids = append(ids, payload.Models...)

	if len(ids) == 0 {
		return nil, fmt.Errorf("返回内容里没有模型条目")
	}

	sort.Strings(ids)
	// 去重
	deduped := ids[:0]
	for i, id := range ids {
		if i > 0 && id == ids[i-1] {
			continue
		}
		deduped = append(deduped, id)
	}
	return deduped, nil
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
