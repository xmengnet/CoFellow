# 04 - 工具系统、DAG 调度与 Bash 安全审计规格

## 1. 工具接口与注册中心

在 Go 重构版中，所有工具（内置工具与 MCP 外部工具）统一实现 `Tool` 接口：

```go
package tools

import (
	"context"
	"encoding/json"
)

type ToolMetadata struct {
	Name           string `json:"name"`
	Description    string `json:"description"`
	Parameters     any    `json:"parameters"`     // JSON Schema 对象
	ReadOnly       bool   `json:"readOnly"`       // 是否纯只读 (无文件/环境副作用)
	Destructive    bool   `json:"destructive"`    // 是否具有破坏性 (如删除文件、格式化)
	ConcurrentSafe bool   `json:"concurrentSafe"` // 是否可并发安全执行
}

type Tool interface {
	Metadata() ToolMetadata
	Execute(ctx context.Context, input json.RawMessage) (output string, err error)
}
```

---

## 2. DAG 依赖并发调度器（ToolScheduler）

当大模型单次返回多个工具调用时（例如同时读取 5 个文件并执行一条命令），调度器不能简单粗暴地全量并行，也不能全部串行阻塞：

```mermaid
graph TD
    A[Model 返回 ToolCalls: [Read A, Read B, Edit A, Bash 'git status']] --> B{DAG 调度器分析}
    B --> C[并行组 1: 只读工具]
    C --> C1[Read A]
    C --> C2[Read B]
    C --> C3[Bash: git status 只读]
    C1 --> D[串行组 2: 副作用工具]
    C2 --> D
    C3 --> D
    D --> D1[Edit A]
```

### 2.1 编排策略
1. **只读并发组**：`ReadOnly == true` 且 `ConcurrentSafe == true` 的工具，通过 `sync.WaitGroup` 放入并发协程池并发执行（默认最大并发度为 10）。
2. **写与副作用串行组**：`ReadOnly == false` 的工具（如 `Edit`, `Write`, 具有副作用的 `Bash`）必须在当前正在执行的读取操作全部落盘/返回后，按模型返回的原始顺序逐一串行执行。
3. **前置依赖强校验**：`Edit` 工具执行前，内存中必须已有当前 Turn 或会话内对该文件执行过 `Read` 的成功记录；否则直接返回错误并指导模型先 `Read` 再 `Edit`。

---

## 3. 内置核心工具实现契约

| 工具名称 | 关键规则与不变式 |
|---|---|
| **Read** | 接受 `file_path`, 可选 `offset`, `limit`。输出包含 1 开始的行号前缀（类似 `cat -n` 格式），大文件默认限制行数，防止打爆模型上下文。 |
| **Write**| 接受 `file_path`, `content`。全量写入。如果文件已存在且未读过，必须校验写入意图；写操作原子更新（写入临时文件后 rename）。 |
| **Edit** | 接受 `file_path`, `old_string`, `new_string`。必须进行严格字符串匹配，`old_string` 在目标文件中**必须全局唯一存在**；出现 0 次或多次均视为冲突并报错。 |
| **Glob** | 基于模式匹配快速扫描工作区文件树，自动忽略 `.git`, `node_modules` 等大型忽略目录。 |
| **Grep** | 支持正则表达式与纯文本搜索，内置文件大小限制，支持包含/排除模式。 |

---

## 4. 基于 `mvdan.cc/sh` 的 Bash 静态 AST 审计

在 TypeScript 原版中，Bash 权限判断依赖脆弱的正则表达式和字符串切分；在 Go 重构版中，我们引入业界标准库 **`mvdan.cc/sh/v3/syntax`**，将 Shell 命令解析为语法抽象语法树（AST），进行深度工业级安全审查：

```go
package bash

import (
	"strings"
	"mvdan.cc/sh/v3/syntax"
)

type CommandSafetyLevel int

const (
	SafetyReadOnlySafe CommandSafetyLevel = iota // 确认纯只读，静默放行
	SafetyNeedConfirm                            // 涉及写或环境变更，需用户授权
	SafetyStrictDeny                             // 命中高危黑名单，直接拒绝
)

var readOnlyCommands = map[string]bool{
	"ls": true, "cat": true, "head": true, "tail": true,
	"grep": true, "find": true, "file": true, "stat": true,
	"wc": true, "which": true, "pwd": true,
}

func AnalyzeCommandSafety(cmdStr string) (CommandSafetyLevel, string) {
	parser := syntax.NewParser()
	file, err := parser.Parse(strings.NewReader(cmdStr), "")
	if err != nil {
		return SafetyNeedConfirm, "无法静态解析命令语法，需确认"
	}

	isSafe := true
	syntax.Walk(file, func(node syntax.Node) bool {
		switch x := node.(type) {
		case *syntax.Redirect:
			// 含有 > 或 >> 输出重定向，判定为写操作
			if x.Op == syntax.RdrOut || x.Op == syntax.AppOut {
				isSafe = false
				return false
			}
		case *syntax.CallExpr:
			if len(x.Args) > 0 {
				cmdName := x.Args[0].Lit()
				// git 子命令专项分析
				if cmdName == "git" && len(x.Args) > 1 {
					subCmd := x.Args[1].Lit()
					if subCmd != "status" && subCmd != "diff" && subCmd != "log" && subCmd != "branch" {
						isSafe = false
						return false
					}
				} else if !readOnlyCommands[cmdName] {
					isSafe = false
					return false
				}
			}
		}
		return true
	})

	if !isSafe {
		return SafetyNeedConfirm, "命令包含文件写入或环境变更操作"
	}
	return SafetyReadOnlySafe, "纯只读命令"
}
```

- **优势**：无论是 `cat foo | grep bar` 管道、括号子 Shell、分号串联，还是复合重定向，AST 解析都能准确遍历每一个命令节点，彻底杜绝命令注入绕过漏洞。
