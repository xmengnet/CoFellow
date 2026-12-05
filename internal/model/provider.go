package model

import (
	"context"
	"fmt"
	"strings"

	"liyp.cc/cofellow/internal/config"
	"liyp.cc/cofellow/internal/core/loop"
	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
	"liyp.cc/cofellow/pkg/modelcatalog"
)

// HelperClient 当用户未配置有效 APIKey 时，提供友好的本地辅助指引响应
type HelperClient struct {
	handler *StreamHandler
}

// NewHelperClient 创建本地辅助引导模型
func NewHelperClient(handler *StreamHandler) *HelperClient {
	return &HelperClient{handler: handler}
}

func (h *HelperClient) Chat(ctx context.Context, messages []types.ModelMessage, toolDefs []tools.ToolMetadata) (*loop.ModelStepResponse, error) {
	if len(messages) == 0 {
		return &loop.ModelStepResponse{Text: "CoFellow Agent is ready."}, nil
	}

	lastMsg := messages[len(messages)-1]
	userText := strings.TrimSpace(lastMsg.Content.Text)

	// 如果上一条是工具执行结果，做总结反馈
	if lastMsg.Role == types.RoleTool {
		resText := fmt.Sprintf("### 🎯 Tool Executed\n\n```text\n%s\n```\n\nTool execution completed in pure Go runtime.", lastMsg.Content.Text)
		h.handler.emitText(ctx, resText)
		return &loop.ModelStepResponse{
			Reasoning: "Tool results received, presenting summary to user.",
			Text:      resText,
		}, nil
	}

	// 引导说明与环境配置提示
	var sb strings.Builder
	sb.WriteString("### ⚡ CoFellow AI Agent (Pure Go Native)\n\n")
	sb.WriteString("欢迎使用 **CoFellow**！基于 Mygo 框架构建，保持 `CGO_ENABLED=0` 纯 Go 自绘与毫秒级冷启动。\n\n")
	sb.WriteString("#### 🔑 配置真实大模型连接：\n")
	sb.WriteString("您可通过以下任意一种方式接入 DeepSeek / OpenAI / Claude / 本地 Ollama：\n\n")
	sb.WriteString("1. **环境变量**（即开即用）：\n")
	sb.WriteString("   ```bash\n")
	sb.WriteString("   export DEEPSEEK_API_KEY=\"sk-your-key\"\n")
	sb.WriteString("   # 或 OPENAI_API_KEY / ANTHROPIC_API_KEY\n")
	sb.WriteString("   ```\n\n")
	sb.WriteString("2. **配置文件**（持久化生效）：\n")
	sb.WriteString("   编辑 `~/.cofellow/config.json`：\n")
	sb.WriteString("   ```json\n")
	sb.WriteString("   {\n")
	sb.WriteString("     \"model\": {\n")
	sb.WriteString("       \"baseUrl\": \"https://api.deepseek.com/v1\",\n")
	sb.WriteString("       \"apiKey\": \"sk-your-key\",\n")
	sb.WriteString("       \"modelName\": \"deepseek-chat\"\n")
	sb.WriteString("     }\n")
	sb.WriteString("   }\n")
	sb.WriteString("   ```\n\n")
	sb.WriteString(fmt.Sprintf("- 当前已就绪工具：%d 个（含只读并发、Myers Diff 审查、AST Bash 审计、子 Agent 与定时调度）\n", len(toolDefs)))
	sb.WriteString(fmt.Sprintf("- 收到您的问题：%s", userText))

	fullText := sb.String()
	h.handler.emitText(ctx, fullText)

	return &loop.ModelStepResponse{
		Reasoning: "Detected unconfigured API Key. Providing helpful onboarding guide and tool status.",
		Text:      fullText,
	}, nil
}

// NewProvider 统一大模型连接器工厂：根据配置自动适配 DeepSeek, OpenAI, Claude, Ollama 或本地引导
func NewProvider(cfg config.ModelConfig, handler *StreamHandler) loop.ModelClient {
	apiKey := strings.TrimSpace(cfg.APIKey)
	baseURL := strings.TrimSpace(cfg.BaseURL)
	modelName := strings.TrimSpace(cfg.ModelName)

	// 如果完全没有配置 APIKey 且不是本地 Ollama / LMStudio
	isLocalServer := strings.Contains(baseURL, "localhost") || strings.Contains(baseURL, "127.0.0.1")
	if apiKey == "" && !isLocalServer {
		return NewHelperClient(handler)
	}

	modelCfg := Config{
		BaseURL:     baseURL,
		APIKey:      apiKey,
		Model:       modelName,
		ProviderID:  cfg.ProviderID,
		Temperature: cfg.Temperature,
		MaxTokens:   cfg.MaxTokens,
		// 思考档位必须随配置进客户端：此前这里只传四类基础参数，
		// 导致 Composer 胶囊上的「高/中/低」纯属装饰，请求体里没有任何思考字段。
		ReasoningLevel:      cfg.ReasoningLevel,
		ReasoningLevels:     append([]string(nil), cfg.ReasoningLevels...),
		ReasoningMode:       cfg.ReasoningMode,
		ReasoningMap:        cfg.ReasoningMap,
		ReasoningReplay:     cfg.ReasoningReplay,
		SupportsImageOutput: cfg.SupportsImageOutput,
		// 用户级请求覆盖：原样透传，空值不影响任何既有行为。
		CustomHeaders: cfg.CustomHeaders,
		CustomBody:    cfg.CustomBody,
		BuiltinTools:  cfg.BuiltinTools,
		// 方言随配置进客户端：请求体组装时要按它决定 tools[].type 的名字。
		BuiltinToolDialect: cfg.BuiltinToolDialect,
	}
	// 已有配置里的模型可能是在能力字段上线前保存的；按内嵌模型目录补一次。
	// 与 loop 的视觉兜底同一口径：目录不认识就不加，绝不凭模型名瞎猜。
	if !modelCfg.SupportsImageOutput && modelcatalog.ImageOutputSupported(cfg.ProviderID, modelName) {
		modelCfg.SupportsImageOutput = true
	}

	// 纯图片模型（gpt-image-1 / DALL·E 等）没有对话接口，改走独立图片端点。
	// 优先信任用户显式配置，其次按家族规则识别；两者都不命中仍走普通对话客户端。
	if cfg.ImageGeneration || modelcatalog.ImageGenerationSupported(cfg.ProviderID, modelName) {
		return NewImageClient(modelCfg)
	}

	// 协议判定统一走 config.EffectiveProtocol：
	//   - 显式 protocol 优先，未知值收敛成 Chat Completions；
	//   - protocol 为空时保留按 URL / 模型名识别 Anthropic 的历史行为
	//     （Claude 中转常配 xxx/anthropic 或 claude-* 模型名，但没写 protocol）。
	protocol := config.EffectiveProtocol(cfg.Protocol, baseURL, modelName)
	modelCfg.Protocol = protocol

	switch protocol {
	case config.ProtocolAnthropic:
		return NewAnthropicClient(modelCfg, handler)
	case config.ProtocolResponses:
		return NewResponsesClient(modelCfg, handler)
	}

	// 默认使用 OpenAI / DeepSeek / Ollama 兼容协议（Chat Completions）
	return NewClient(modelCfg, handler)
}
