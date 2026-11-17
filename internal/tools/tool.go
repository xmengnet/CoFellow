package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
)

// ToolMetadata 工具元数据
type ToolMetadata struct {
	Name           string `json:"name"`
	Description    string `json:"description"`
	Parameters     any    `json:"parameters"`     // JSON Schema 对象
	ReadOnly       bool   `json:"readOnly"`       // 是否纯只读 (无写与外部副作用)
	Destructive    bool   `json:"destructive"`    // 是否具有破坏性 (如删除/清空)
	ConcurrentSafe bool   `json:"concurrentSafe"` // 是否可并发安全执行
	// RequiresUserInteraction 表示工具本身必须由用户确认（如提交方案、越权操作）。
	// 权限层会强制转成 Ask，任何模式都不能静默放行。
	RequiresUserInteraction bool `json:"requiresUserInteraction,omitempty"`
}

// Tool 所有内置与扩展工具实现的通用接口
type Tool interface {
	Metadata() ToolMetadata
	Execute(ctx context.Context, input json.RawMessage) (output string, err error)
}

// Registry 工具注册中心
type Registry struct {
	mu    sync.RWMutex
	tools map[string]Tool
}

// NewRegistry 创建工具注册中心
func NewRegistry() *Registry {
	return &Registry{
		tools: make(map[string]Tool),
	}
}

// Register 注册工具
func (r *Registry) Register(tool Tool) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	name := tool.Metadata().Name
	if name == "" {
		return fmt.Errorf("tool name cannot be empty")
	}
	if _, exists := r.tools[name]; exists {
		return fmt.Errorf("tool %q already registered", name)
	}
	r.tools[name] = tool
	return nil
}

// Replace 注册工具；同名时用新实现覆盖旧实现。
// 插件重投影必须走这里：旧 MCP 子进程已关闭，继续保留旧 adapter 会调起死管道。
func (r *Registry) Replace(tool Tool) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	name := tool.Metadata().Name
	if name == "" {
		return fmt.Errorf("tool name cannot be empty")
	}
	r.tools[name] = tool
	return nil
}

// Get 根据名称获取工具
func (r *Registry) Get(name string) (Tool, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	tool, ok := r.tools[name]
	return tool, ok
}

// List 列出所有已注册工具的元数据
func (r *Registry) List() []ToolMetadata {
	r.mu.RLock()
	defer r.mu.RUnlock()

	list := make([]ToolMetadata, 0, len(r.tools))
	for _, tool := range r.tools {
		list = append(list, tool.Metadata())
	}
	return list
}
