package buddy

// persona_model.go：画像蒸馏的模型实现。
//
// 输出形态刻意选 markdown 而不是 JSON：画像是要给人读的文件，写进 USER.md
// 之后用户会直接打开看、甚至手改。JSON 会有转义与换行地狱，且用户改起来
// 也难受。

import (
	"context"
	"fmt"
	"strings"

	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
)

// ModelPersonaWriter 用对话模型把事实压成一段画像 markdown。
type ModelPersonaWriter struct {
	model loop.ModelClient
}

// NewModelPersonaWriter 创建基于 LLM 的画像蒸馏器。
func NewModelPersonaWriter(model loop.ModelClient) *ModelPersonaWriter {
	return &ModelPersonaWriter{model: model}
}

const personaWriterSystemPrompt = `You maintain a concise user profile for a long-lived AI assistant.

The profile is injected into EVERY turn, so it must stay short and dense. It is not a log — it is the baseline understanding of who the user is and how to work with them.

Write in the user's own language (match the language of the facts). Prefer explicit nouns over pronouns. Never invent facts.

Structure it as 2-4 markdown sections with short bullets, for example:
## 沟通偏好
- 使用中文交流
## 工作背景
- 主业是 CoFellow（Go 桌面应用），另有自建监控项目

Rules:
- Only state things that are durable across sessions. Drop task status, in-progress work, and anything that expires in days.
- Merge related points instead of listing near-duplicates.
- Do not repeat anything already present in the existing profile.
- Keep the whole profile under 3000 characters.
- Output ONLY the profile markdown. No preamble, no code fences, no explanation.`

// WritePersona 调用模型生成画像正文。
func (w *ModelPersonaWriter) WritePersona(ctx context.Context, input PersonaInput) (string, error) {
	if w.model == nil {
		return "", ErrNoPersonaWriter
	}

	var sb strings.Builder
	if existing := strings.TrimSpace(input.Existing); existing != "" {
		sb.WriteString("Existing profile (do not repeat it, keep what is still true):\n\n")
		sb.WriteString(existing)
		sb.WriteString("\n\n")
	}
	sb.WriteString("Durable facts extracted from memory:\n\n")
	for _, f := range input.Facts {
		sb.WriteString(f)
		sb.WriteString("\n")
	}

	messages := []types.ModelMessage{
		{
			Role: types.RoleSystem,
			Content: types.ModelMessageContent{
				IsText: true,
				Text:   personaWriterSystemPrompt,
			},
		},
		{
			Role: types.RoleUser,
			Content: types.ModelMessageContent{
				IsText: true,
				Text:   sb.String(),
			},
		},
	}

	// 与提炼器/选择器同口径：剥离 TurnSink，避免后台任务的内部输出
	// 泄漏到用户可见的轮次里。
	resp, err := w.model.Chat(types.WithoutTurnSink(ctx), messages, nil)
	if err != nil {
		return "", fmt.Errorf("persona writer: chat failed: %w", err)
	}
	if resp == nil {
		return "", fmt.Errorf("persona writer: empty response")
	}
	return stripCodeFence(resp.Text), nil
}

// stripCodeFence 去掉模型习惯性包上的 ```markdown 围栏。
//
// 不处理的话围栏会被原样写进 USER.md，然后每轮注入 system prompt，
// 变成上下文里的噪点。
func stripCodeFence(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "```") {
		return s
	}
	// 去掉首行围栏与末尾围栏。
	if idx := strings.Index(s, "\n"); idx >= 0 {
		s = s[idx+1:]
	}
	s = strings.TrimSuffix(strings.TrimSpace(s), "```")
	return strings.TrimSpace(s)
}
