package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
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

	// --- 动态发现与呈现扩展字段 ---
	Category     string `json:"category,omitempty"`     // 业务分类（如："代码操作"、"网络检索"、"终端执行"等）
	DisplayTitle string `json:"displayTitle,omitempty"` // 可选展示名（默认回退到 Name）
	Icon         string `json:"icon,omitempty"`         // 图标标识（如："file-text", "globe", "terminal"）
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
	sort.SliceStable(list, func(i, j int) bool {
		return list[i].Name < list[j].Name
	})
	return list
}

// For 产出一个绑定指定工作区根的**只读快照**（kernel-ui-decoupling-spec.md §5 方案 A）。
//
// 为什么需要它：文件/检索/命令工具的根是可写字段，靠 SetWorkspaceRoot 在进程内切换。
// 多会话并行且分属不同工作区时，两个会话共享同一工具实例必然互相踩——
// A 会话绑定根之后，B 会话的读写就会落到 A 的目录。
//
// 做法：复制一份 map，对实现了 WorkspaceCloner 的工具换成绑定该根的副本；
// 其余工具（diff、todo、MCP、Agent…）无根可变状态或自带连接，直接共享。
// 代价是每轮一次 map 浅拷贝（20 余项，可忽略）。
//
// 不用 SetWorkspaceRoot 的原因：它会改共享实例，只适用于「确实只有单会话」
// 的路径（CLI、测试）。
func (r *Registry) For(workspaceRoot string) *Registry {
	r.mu.RLock()
	defer r.mu.RUnlock()

	snapshot := make(map[string]Tool, len(r.tools))
	for name, tool := range r.tools {
		if cloner, ok := tool.(WorkspaceCloner); ok {
			if clone, ok := cloner.CloneWithRoot(workspaceRoot).(Tool); ok && clone != nil {
				snapshot[name] = clone
				continue
			}
		}
		snapshot[name] = tool
	}
	return &Registry{tools: snapshot}
}
