package subagent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync"
	"time"
	"zcode-go/internal/core/loop"
	"zcode-go/internal/core/types"
	"zcode-go/internal/tools"
)

// Manager 管理子智能体的定义、创建、生命周期与消息派发
type Manager struct {
	mu           sync.RWMutex
	specs        map[SubagentType]SubagentSpec
	instances    map[string]*SubagentInstance
	baseRegistry *tools.Registry
	modelClient  loop.ModelClient
}

// NewManager 创建子智能体管理器并注册默认规格
func NewManager(baseReg *tools.Registry, modelClient loop.ModelClient) *Manager {
	m := &Manager{
		specs:        make(map[SubagentType]SubagentSpec),
		instances:    make(map[string]*SubagentInstance),
		baseRegistry: baseReg,
		modelClient:  modelClient,
	}

	// 注册默认子智能体规格
	m.RegisterSpec(SubagentSpec{
		Type:        TypeGeneralPurpose,
		Description: "通用子智能体，具备多步推理与代码编写能力",
		SystemPrompt: "You are a specialized subagent working on a delegated task. Focus strictly on the assigned task and provide a concise, factual final report.",
		MaxSteps:    15,
	})

	m.RegisterSpec(SubagentSpec{
		Type:        TypeExplore,
		Description: "代码与文件探索只读子智能体，仅具备只读工具权限，杜绝副作用污染",
		SystemPrompt: "You are an exploration subagent. Search and inspect the files or code thoroughly, synthesize your findings, and provide a clear structured summary without modifying any files.",
		AllowedTools: []string{"read", "diff"},
		MaxSteps:     10,
	})

	m.RegisterSpec(SubagentSpec{
		Type:        TypeCodeSearch,
		Description: "代码符号与结构搜索子智能体",
		SystemPrompt: "You are a code search subagent. Locate the target symbols, definitions, and references, and report exact file paths and line numbers.",
		AllowedTools: []string{"read", "diff"},
		MaxSteps:     8,
	})

	return m
}

// RegisterSpec 注册或覆盖子智能体规格定义
func (m *Manager) RegisterSpec(spec SubagentSpec) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.specs[spec.Type] = spec
}

// GetSpec 获取指定类型的规格定义
func (m *Manager) GetSpec(t SubagentType) (SubagentSpec, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	spec, ok := m.specs[t]
	return spec, ok
}

// ListSpecs 列出所有可用的子智能体规格
func (m *Manager) ListSpecs() []SubagentSpec {
	m.mu.RLock()
	defer m.mu.RUnlock()
	list := make([]SubagentSpec, 0, len(m.specs))
	for _, spec := range m.specs {
		list = append(list, spec)
	}
	return list
}

// Spawn 启动子智能体实例 (支持同步等待交付或后台异步运行)
func (m *Manager) Spawn(ctx context.Context, opts SpawnOptions) (*SubagentInstance, error) {
	subType := opts.SubagentType
	if subType == "" {
		subType = TypeGeneralPurpose
	}

	spec, exists := m.GetSpec(subType)
	if !exists {
		// 默认回退为通用类型
		spec, _ = m.GetSpec(TypeGeneralPurpose)
	}

	agentID := generateAgentID()

	// 构建子智能体隔离的工具注册中心 (防止嵌套无限递归 Spawn，并遵循白名单)
	childReg := m.buildScopedRegistry(spec.AllowedTools)

	maxSteps := spec.MaxSteps
	if maxSteps <= 0 {
		maxSteps = 15
	}

	childLoop := loop.NewTurnLoop(childReg, m.modelClient, loop.TurnLoopOptions{
		MaxSteps: maxSteps,
	})

	inst := &SubagentInstance{
		ID:          agentID,
		Type:        spec.Type,
		Description: opts.Description,
		Status:      StatusPending,
		Prompt:      opts.Prompt,
		CreatedAt:   time.Now(),
		doneChan:    make(chan struct{}),
	}

	// 初始系统消息注入
	if spec.SystemPrompt != "" {
		inst.History = append(inst.History, types.ModelMessage{
			Role: types.RoleSystem,
			Content: types.ModelMessageContent{
				IsText: true,
				Text:   spec.SystemPrompt,
			},
		})
	}

	m.mu.Lock()
	m.instances[agentID] = inst
	m.mu.Unlock()

	if opts.RunInBackground {
		// 后台异步执行
		go m.runInstance(context.Background(), inst, opts.Prompt, childLoop)
		return inst, nil
	}

	// 同步执行
	m.runInstance(ctx, inst, opts.Prompt, childLoop)
	return inst, nil
}

// runInstance 执行子智能体循环
func (m *Manager) runInstance(ctx context.Context, inst *SubagentInstance, prompt string, childLoop *loop.TurnLoop) {
	inst.mu.Lock()
	inst.Status = StatusRunning
	inst.mu.Unlock()

	defer func() {
		inst.mu.Lock()
		now := time.Now()
		inst.FinishedAt = &now
		close(inst.doneChan)
		inst.mu.Unlock()
	}()

	history, err := childLoop.ExecuteTurn(ctx, prompt, inst.History)

	inst.mu.Lock()
	defer inst.mu.Unlock()

	inst.History = history
	if err != nil {
		inst.Status = StatusFailed
		inst.Error = err.Error()
		return
	}

	inst.Status = StatusCompleted
	// 提取最终助手回复作为简报 (不把海量工具调用过程原样回传父上下文)
	for i := len(history) - 1; i >= 0; i-- {
		msg := history[i]
		if msg.Role == types.RoleAssistant && msg.Content.Text != "" {
			inst.FinalReport = msg.Content.Text
			break
		}
	}
	if inst.FinalReport == "" {
		inst.FinalReport = "Task executed successfully (no text output returned)."
	}
}

// SendMessage 向已存在的子智能体发送消息进行追加交互或恢复执行
func (m *Manager) SendMessage(ctx context.Context, agentID string, message string) (string, error) {
	m.mu.RLock()
	inst, exists := m.instances[agentID]
	m.mu.RUnlock()

	if !exists {
		return "", fmt.Errorf("subagent %q not found", agentID)
	}

	inst.mu.Lock()
	if inst.Status == StatusRunning {
		inst.mu.Unlock()
		return "", fmt.Errorf("subagent %q is currently busy running", agentID)
	}
	inst.Status = StatusRunning
	inst.doneChan = make(chan struct{})
	inst.mu.Unlock()

	spec, _ := m.GetSpec(inst.Type)
	childReg := m.buildScopedRegistry(spec.AllowedTools)
	childLoop := loop.NewTurnLoop(childReg, m.modelClient, loop.TurnLoopOptions{
		MaxSteps: spec.MaxSteps,
	})

	m.runInstance(ctx, inst, message, childLoop)

	inst.mu.RLock()
	defer inst.mu.RUnlock()
	if inst.Status == StatusFailed {
		return "", fmt.Errorf("subagent execution failed: %s", inst.Error)
	}
	return inst.FinalReport, nil
}

// Get 获取子智能体实例
func (m *Manager) Get(agentID string) (*SubagentInstance, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	inst, ok := m.instances[agentID]
	return inst, ok
}

// List 列出所有子智能体实例
func (m *Manager) List() []*SubagentInstance {
	m.mu.RLock()
	defer m.mu.RUnlock()
	list := make([]*SubagentInstance, 0, len(m.instances))
	for _, inst := range m.instances {
		list = append(list, inst)
	}
	return list
}

// buildScopedRegistry 根据白名单构建安全的子级工具集，默认剔除 Agent 工具避免无底深渊递归
func (m *Manager) buildScopedRegistry(allowed []string) *tools.Registry {
	childReg := tools.NewRegistry()
	if m.baseRegistry == nil {
		return childReg
	}

	allowedMap := make(map[string]bool)
	for _, a := range allowed {
		allowedMap[a] = true
	}

	for _, meta := range m.baseRegistry.List() {
		// 严防子 Agent 自我递归调用 Agent 工具导致资源耗尽
		if meta.Name == "Agent" {
			continue
		}
		// 若指定白名单，仅放行名单内的工具
		if len(allowed) > 0 && !allowedMap[meta.Name] {
			continue
		}
		if t, ok := m.baseRegistry.Get(meta.Name); ok {
			_ = childReg.Register(t)
		}
	}
	return childReg
}

// generateAgentID 生成类似 agent_a1b2c3d4e5f67890 的唯一标识符
func generateAgentID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("agent_%d", time.Now().UnixNano())
	}
	return fmt.Sprintf("agent_%s", hex.EncodeToString(b))
}
