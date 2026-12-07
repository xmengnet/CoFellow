# 02 - Agent 执行循环与 Turn 状态机规格

## 1. 核心数据结构对照（TS ↔ Go）

在 ZCode 协议体系中，会话状态由清晰的不可变消息模型构成。Go 重构版必须保持 JSON 序列化字段百分之百一致：

### 1.1 `ModelToolCall`
```go
package types

import "encoding/json"

// ModelToolCall 描述模型返回的单次工具调用意图
type ModelToolCall struct {
	ID               string          `json:"id"`
	Name             string          `json:"name"`
	Input            json.RawMessage `json:"input"`                      // 保持原始 JSON 负载，按需解码
	ProviderExecuted *bool           `json:"providerExecuted,omitempty"` // 部分 Provider 原生执行标记
	BlockIndex       *int            `json:"blockIndex,omitempty"`       // 与 text/reasoning 的全局顺序
}
```

### 1.2 `ModelMessageContent`（支持思考/推理流）
```go
package types

import (
	"bytes"
	"encoding/json"
)

type ContentBlockType string

const (
	BlockText      ContentBlockType = "text"
	BlockReasoning ContentBlockType = "reasoning" // 深度思考内容 (DeepSeek R1 / Claude 3.7)
	BlockImage     ContentBlockType = "image"
	BlockFile      ContentBlockType = "file"
)

type ContentBlock struct {
	Type       ContentBlockType `json:"type"`
	Text       string           `json:"text,omitempty"`
	BlockIndex *int             `json:"blockIndex,omitempty"`
	MediaType  string           `json:"mediaType,omitempty"`
	DataURL    string           `json:"dataUrl,omitempty"`
}

// ModelMessageContent 支持纯字符串或多模态/推理块数组的联合类型
type ModelMessageContent struct {
	IsText bool
	Text   string
	Blocks []ContentBlock
}

func (c *ModelMessageContent) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) > 0 && data[0] == '"' {
		c.IsText = true
		return json.Unmarshal(data, &c.Text)
	}
	c.IsText = false
	return json.Unmarshal(data, &c.Blocks)
}

func (c ModelMessageContent) MarshalJSON() ([]byte, error) {
	if c.IsText {
		return json.Marshal(c.Text)
	}
	return json.Marshal(c.Blocks)
}
```

### 1.3 `ToolPart`（工具执行生命周期挂载块）
```go
package types

import "time"

type ToolState string

const (
	ToolStatePending   ToolState = "pending"   // 准备执行或等待权限
	ToolStateRunning   ToolState = "running"   // 正在执行
	ToolStateCompleted ToolState = "completed" // 执行成功
	ToolStateError     ToolState = "error"     // 执行失败或超时
)

type ToolPart struct {
	ID         string                 `json:"id"`
	Type       string                 `json:"type"` // 固定为 "tool"
	ToolCallID string                 `json:"toolCallId"`
	ToolName   string                 `json:"toolName"`
	State      ToolState              `json:"state"`
	Input      map[string]interface{} `json:"input,omitempty"`
	Output     string                 `json:"output,omitempty"`
	Error      string                 `json:"error,omitempty"`
	DurationMs int64                  `json:"durationMs,omitempty"`
	CreatedAt  time.Time              `json:"createdAt"`
}
```

---

## 2. Turn 状态机（TurnMachine）

### 2.1 状态转移矩阵
Turn 内部经历以下生命周期阶段（`TurnPhase`）：

| 起始状态 | 触发动作 | 目标状态 | 说明 |
|---|---|---|---|
| `Idle` | 用户提交输入 / 任务触发 | `ProcessingInput` | 解析输入，装配上下文与记忆 |
| `ProcessingInput` | 请求组装完毕 | `AwaitingModelResponse`| 建立流式 HTTP/SSE 连接 |
| `AwaitingModelResponse` | 收到首包 Token | `Streaming` | 实时流式通知前端 |
| `Streaming` | 模型输出包含 ToolCalls | `SchedulingTools` | 结束文本流，进入工具依赖编排 |
| `Streaming` | 模型未调工具，文本输出结束 | `Completing` | 轮次顺利终结 |
| `SchedulingTools` | 命中危险命令或 Plan 模式 | `AwaitingPermission` | 挂起等待 UI 授权确认 |
| `SchedulingTools` | 白名单工具或权限已放行 | `ExecutingTools` | 并发/串行调度执行 |
| `AwaitingPermission` | 用户确认允许 / 拒绝 | `ExecutingTools` | 恢复执行或生成拒绝结果 |
| `ExecutingTools` | 所有工具执行完成 | `AggregatingResults` | 收集结果，执行 tool-result settlement |
| `AggregatingResults` | 工具结果注入历史 | `ProcessingInput` | 带着工具结果开启下一次模型调用 (Step++) |
| 任意状态 | 遭遇不可恢复异常或主动取消 | `Error` | 标记错误，保留部分快照 |

### 2.2 Go 状态机实现模板
```go
package machine

import (
	"errors"
	"sync"
)

type TurnPhase string

const (
	PhaseIdle                  TurnPhase = "idle"
	PhaseProcessingInput       TurnPhase = "processing_input"
	PhaseAwaitingModelResponse TurnPhase = "awaiting_model_response"
	PhaseStreaming             TurnPhase = "streaming"
	PhaseSchedulingTools       TurnPhase = "scheduling_tools"
	PhaseAwaitingPermission     TurnPhase = "awaiting_permission"
	PhaseExecutingTools        TurnPhase = "executing_tools"
	PhaseAggregatingResults    TurnPhase = "aggregating_results"
	PhaseCompleting            TurnPhase = "completing"
	PhaseError                 TurnPhase = "error"
)

type TurnMachine struct {
	mu    sync.Mutex
	phase TurnPhase
}

func (m *TurnMachine) Transition(target TurnPhase) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	valid := false
	switch m.phase {
	case PhaseIdle:
		valid = (target == PhaseProcessingInput)
	case PhaseProcessingInput:
		valid = (target == PhaseAwaitingModelResponse)
	case PhaseAwaitingModelResponse:
		valid = (target == PhaseStreaming || target == PhaseError)
	case PhaseStreaming:
		valid = (target == PhaseSchedulingTools || target == PhaseCompleting || target == PhaseError)
	case PhaseSchedulingTools:
		valid = (target == PhaseAwaitingPermission || target == PhaseExecutingTools || target == PhaseError)
	case PhaseAwaitingPermission:
		valid = (target == PhaseExecutingTools || target == PhaseError)
	case PhaseExecutingTools:
		valid = (target == PhaseAggregatingResults || target == PhaseError)
	case PhaseAggregatingResults:
		valid = (target == PhaseProcessingInput || target == PhaseCompleting || target == PhaseError)
	}

	if !valid {
		return errors.New("invalid transition from " + string(m.phase) + " to " + string(target))
	}
	m.phase = target
	return nil
}
```

---

## 3. Turn Loop 执行主循环核心机制

Turn Loop 是 Agent 自主解决问题的核心引擎。必须保证以下控制流：

### 3.1 循环控制流（The Loop Step）
```text
for {
    1. 检查 context.Context 是否已取消 (支持用户随时点击 Stop 打断)
    2. 刷新动态系统提示 (System Reminders、当前工作目录、当前时间)
    3. 调用 LLM 发起流式推理 (Stream Model Step)
       - 提取思考块 (Reasoning) 与正文块 (Text)
       - 提取 ToolCall 列表
    4. 判断是否产生工具调用：
       - 若无 ToolCall:
           * 提交最终 Assistant 消息
           * 退出循环，转入 Completing 阶段 (后台触发 Memory Extraction)
       - 若有 ToolCall:
           * DAG 调度器执行工具 (并行只读，串行写)
           * 结算工具结果 (toolBatchModelEntries)
           * 同步闭合历史：确保每个 ToolCall 都有匹配的 ToolResult (严禁悬空)
           * 检查循环保护 (Rapid Refill)：若连续工具调用产生相同错误或空输出达 3 次，强制熔断并警告
           * 检查 Token 预算与触发 Microcompact
           * 进入下一轮迭代 (Step++)
}
```

### 3.2 Microcompact（微压缩）不变量
当会话历史由于大量工具输出（例如 `Read` 大文件或 `Grep` 海量结果）导致上下文接近模型上限时，执行微压缩：
1. **仅替换已完成工具的纯文本结果**（将其替换为 `"[Old tool result content cleared]"`）。
2. **严禁修改原始 `toolCallId`、`toolName`、状态及参数**，以确保模型的语义拓扑结构不被破坏。
3. 插入 `MicrocompactBoundary` 事件供 UI 和重放系统识别。
