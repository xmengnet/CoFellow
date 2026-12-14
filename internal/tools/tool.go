package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

// ErrStopTurn 表示「工具结果闭合后结束本轮」，不再向模型发起下一步请求。
//
// 对齐原版 tool result 的 turnControl.stopTurnAfterResult：用户显式忽略
// 计划审批时，工具结果仍要写入历史（保证 ToolCall 闭合），但模型不该继续
// 猜着重写方案，本轮直接收尾。
var ErrStopTurn = errors.New("turn stopped after tool result")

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

	// Deferrable 表示该工具在「按需加载」模式下默认只公告名称，不发送 schema。
	//
	// 判定依据是工具面的稳定性与体积，不是危险程度：
	//   - 内置核心工具（read/write/bash/…）几乎每轮都会用到，恒为 false（常驻）；
	//   - MCP 与插件工具数量随插件安装线性增长、单会话通常只用一两个，恒为 true。
	//
	// 默认 false 让零值语义等于「常驻」：未显式声明的工具永远不会因为模式开关
	// 忽然从模型视野里消失。
	Deferrable bool `json:"deferrable,omitempty"`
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

// Remove 删除指定工具（插件禁用/卸载后清理残留用）。
// 返回是否真的删除了某个工具；不存在时返回 false，调用方无需视为错误。
func (r *Registry) Remove(name string) bool {
	if name == "" {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.tools[name]; !ok {
		return false
	}
	delete(r.tools, name)
	return true
}

// Names 返回当前注册的全部工具名快照（按名称排序），便于调用方做集合差分。
func (r *Registry) Names() []string {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.tools))
	for name := range r.tools {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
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

// With 返回在现有快照上追加/覆盖指定工具的新注册表（不影响原注册表）。
//
// 用途：按会话扩展工具面（伙伴的跨会话工具、委派任务的回报工具）。
// 同名工具覆盖——伙伴自带的 Skill 工具必须盖掉全局实例，否则它读到的是
// 全局技能注册表，而不是伙伴自己的技能目录。
func (r *Registry) With(extra ...Tool) *Registry {
	if r == nil || len(extra) == 0 {
		return r
	}

	r.mu.RLock()
	snapshot := make(map[string]Tool, len(r.tools)+len(extra))
	for name, tool := range r.tools {
		snapshot[name] = tool
	}
	r.mu.RUnlock()

	for _, tool := range extra {
		if tool == nil {
			continue
		}
		name := tool.Metadata().Name
		if name == "" {
			continue
		}
		snapshot[name] = tool
	}
	return &Registry{tools: snapshot}
}

// Without 返回移除了指定工具名称的新注册表快照（仅影响当前轮次可见性与执行边界）。
func (r *Registry) Without(names ...string) *Registry {
	if r == nil || len(names) == 0 {
		return r
	}
	denied := make(map[string]bool, len(names))
	for _, name := range names {
		if name != "" {
			denied[name] = true
		}
	}
	if len(denied) == 0 {
		return r
	}

	r.mu.RLock()
	defer r.mu.RUnlock()

	snapshot := make(map[string]Tool, len(r.tools))
	for name, tool := range r.tools {
		if denied[name] {
			continue
		}
		snapshot[name] = tool
	}
	return &Registry{tools: snapshot}
}
