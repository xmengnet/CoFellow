package loop

import (
	"fmt"
	"sort"
	"strings"

	"liyp.cc/cofellow/internal/core/types"
	"liyp.cc/cofellow/internal/tools"
)

// 本文件承载「按需加载工具面」的全部纯函数：每步选出发给模型的工具定义、
// 生成一次性的名称公告、解析 ToolSearch 结果里的提升标记。
//
// 为什么单独成文件：TurnLoop 主循环已经很密（状态机、压缩、权限、调度都在里面），
// 工具面裁剪是可独立测试的纯逻辑，抽出来后可以只靠元数据驱动用例，
// 不需要构造完整轮次。

// toolSelection 是一次请求的工具面结果。
type toolSelection struct {
	// defs 是真正发给模型的工具定义。
	defs []tools.ToolMetadata
	// deferred 是本次因按需加载被剔除的工具名（已排序，便于稳定比对与公告）。
	deferred []string
}

// selectTurnToolDefs 按加载策略裁剪工具面。
//
// 常驻集合 = Registry 全量 − Deferrable −（本轮 disallowed 已由调用方过滤）。
// 按需集合里已经提升过的工具会重新进入 defs：模型上一次 ToolSearch 取回过
// schema，本轮直接调用不需要再搜一次。
//
// 检索入口只在「确实有东西被延迟」时加入：没有 MCP/插件工具时多给模型一个
// ToolSearch 只会浪费 schema 与一次可能的无效调用。
func selectTurnToolDefs(metas []tools.ToolMetadata, mode ToolLoadingMode, promoted map[string]bool) toolSelection {
	if mode != ToolLoadingDefer {
		return toolSelection{defs: metas}
	}

	selection := toolSelection{defs: make([]tools.ToolMetadata, 0, len(metas))}
	hasSearchTool := false
	for _, meta := range metas {
		if meta.Name == toolSearchToolName {
			hasSearchTool = true
			continue
		}
		if meta.Deferrable && !promoted[meta.Name] {
			selection.deferred = append(selection.deferred, meta.Name)
			continue
		}
		selection.defs = append(selection.defs, meta)
	}

	if len(selection.deferred) > 0 {
		sort.Strings(selection.deferred)
		if search, ok := findToolMeta(metas, toolSearchToolName); ok {
			selection.defs = append(selection.defs, search)
		} else if hasSearchTool {
			// 只有名字而没有元数据时不该出现（Registry.List 是同一来源），
			// 但不加入就不会给模型任何取回 schema 的通道，宁可保持沉默。
			_ = hasSearchTool
		}
	}
	return selection
}

// findToolMeta 在元数据切片里按名字查找（切片已按名字升序，直接线性扫即可）。
func findToolMeta(metas []tools.ToolMetadata, name string) (tools.ToolMetadata, bool) {
	for _, meta := range metas {
		if meta.Name == name {
			return meta, true
		}
	}
	return tools.ToolMetadata{}, false
}

// deferredAnnouncement 生成「新出现的按需工具」公告文本；没有新增时返回空串。
//
// 公告只列名字，且明确说明「schema 未加载、直接调用会失败」——这是模型唯一
// 能知道这些工具存在的途径。已经在会话里公告过（announced）的不再重复；
// 本批已提升的不再公告（它们下一步就能直接调用）。
func deferredAnnouncement(deferred []string, promoted, announced map[string]bool) (string, []string) {
	var fresh []string
	for _, name := range deferred {
		if announced[name] || promoted[name] {
			continue
		}
		fresh = append(fresh, name)
	}
	if len(fresh) == 0 {
		return "", nil
	}

	var sb strings.Builder
	sb.WriteString("[System Note: 以下工具可按需加载，当前只公告名称、没有加载参数定义，直接调用会失败。")
	sb.WriteString("需要时先用 ToolSearch 取回（query 写 \"select:<name>\"，多个用逗号分隔）：\n")
	sb.WriteString(strings.Join(fresh, "\n"))
	sb.WriteString("]")
	return sb.String(), fresh
}

// promoteFromToolResults 从本轮工具结果里提取 ToolSearch 的提升信息。
//
// 只看名为 ToolSearch 且执行成功的调用：失败的结果里没有标记，解析会返回 nil，
// 此时不能把工具名记成「已提升」，否则下一步会给模型一个没有 schema 的名字。
func promoteFromToolResults(results []toolCallOutcome, promoted, announced map[string]bool) {
	for _, result := range results {
		if result.toolName != toolSearchToolName || result.failed {
			continue
		}
		for _, name := range ParsePromotedToolNames(result.output) {
			promoted[name] = true
			delete(announced, name)
		}
	}
}

// pruneRetiredTools 清掉已经不在注册表里的工具记录。
//
// 插件停用/卸载会把工具从 Registry 移除；若记录不清理，重新启用后会因为
// 「已提升/已公告」而不再下发 schema，模型拿到的是一个它以为能调用、
// 实际参数未知的名字。
func pruneRetiredTools(metas []tools.ToolMetadata, promoted, announced map[string]bool) {
	alive := make(map[string]bool, len(metas))
	for _, meta := range metas {
		alive[meta.Name] = true
	}
	for name := range promoted {
		if !alive[name] {
			delete(promoted, name)
		}
	}
	for name := range announced {
		if !alive[name] {
			delete(announced, name)
		}
	}
}

// deferredCallRejection 判断一次工具调用是否属于「按需加载但尚未提升」。
// 命中时返回给模型的失败原因。
//
// 为什么必须拦截：模型能看到名字（公告里列了），但请求里没有该工具的 schema。
// 真实上游对「没有 schema 的函数」会直接报参数校验错误（我们甚至没发定义），
// 模型会把它理解成工具坏了并反复重试。显式拒绝并把下一步指令写清楚，
// 模型一次就能自我纠正。
func deferredCallRejection(toolName string, deferrable, promoted map[string]bool) (string, bool) {
	if toolName == "" || !deferrable[toolName] || promoted[toolName] {
		return "", false
	}
	return fmt.Sprintf(
		"工具 %q 处于按需加载状态：参数定义尚未加载，不能直接调用。"+
			"请先调用 ToolSearch，query 写 \"select:%s\"，取回定义后再调用。",
		toolName, toolName,
	), true
}

// deferrableSet 把元数据里的 Deferrable 标记压成按名字查询的集合。
func deferrableSet(metas []tools.ToolMetadata) map[string]bool {
	out := make(map[string]bool, len(metas))
	for _, meta := range metas {
		if meta.Deferrable {
			out[meta.Name] = true
		}
	}
	return out
}

// ParsePromotedToolNames 解析 ToolSearch 输出末尾的提升标记。
//
// 标记是 HTML 注释形式（<!--cofellow:promoted a,b-->），缺失时返回 nil。
// 解析逻辑与 builtin 侧的写出一一对应，两边改动必须同步。
func ParsePromotedToolNames(output string) []string {
	const prefix = "<!--cofellow:promoted "
	const suffix = "-->"
	start := strings.LastIndex(output, prefix)
	if start < 0 {
		return nil
	}
	rest := output[start+len(prefix):]
	end := strings.Index(rest, suffix)
	if end < 0 {
		return nil
	}
	var names []string
	for _, raw := range strings.Split(rest[:end], ",") {
		if name := strings.TrimSpace(raw); name != "" {
			names = append(names, name)
		}
	}
	return names
}

// toolCallOutcome 是「某次工具调用」的最小结算视图，只承载提升解析需要的字段。
// 不直接用 scheduler.ExecutionResult：那个结构体属于调度层，执行循环只在
// 落 ToolResult 时把它压成这里的三个字段，避免把调度层内部结构写进规则函数。
type toolCallOutcome struct {
	toolName string
	output   string
	failed   bool
}

// toolNamesOfDefs 返回工具定义的名字列表（ErrLockTurnTools 锁定工具面时使用）。
func toolNamesOfDefs(defs []tools.ToolMetadata) []string {
	names := make([]string, 0, len(defs))
	for _, def := range defs {
		names = append(names, def.Name)
	}
	return names
}

// 编译期断言：ContextBreakdown 的别名与 types 包保持同一类型（refactor 防线）。
var _ types.ContextBreakdown = ContextBreakdown{}
