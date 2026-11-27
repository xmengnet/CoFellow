---
name: diagnosing-hooks
description: 当 CoFellow 的 Hook 不触发、matcher 不匹配、脚本不可执行、Hook 阻塞工具、PreToolUse 没有拦住危险操作、或插件 Hook 与用户 Hook 冲突时使用。给出 hooks.json 结构、事件、stdin/stdout 协议与逐步定位/修复流程。
---

# 诊断 Hooks

目标：确认 Hook 文件位置、事件名、matcher、命令可执行性与决策输出是否正确。

## 1. 配置位置与结构

- 用户 Hooks：`~/.cofellow/hooks.json`。
- 插件 Hooks：插件 manifest 的 `hooks` 字段；运行时与用户 Hooks 合并，**用户规则优先**。
- 设置页：**设置 → 钩子** 可查看与编辑用户 Hooks。

结构：

```json
{
  "hooks": {
    "PreToolUse": [
      {
        "id": "block-rm",
        "event": "PreToolUse",
        "matcher": "bash",
        "command": "/abs/path/check.sh",
        "timeoutSec": 10,
        "disabled": false
      }
    ]
  }
}
```

支持事件：`SessionStart`、`UserPromptSubmit`、`PreToolUse`、`PostToolUse`、`PostToolUseFailure`。

## 2. 协议

- Hook 进程从 **stdin** 读取 JSON：`event`、`sessionId`、`toolName`、`toolInput`、`toolOutput`、`prompt`、`stopReason`、`cwd`。
- 向 **stdout** 输出 JSON 决策：`decision`（`allow` / `ask` / `deny` / `continue`）、`reason`、`updatedInput`、`additionalContext`。
- `PreToolUse` 的 `deny` 会阻止工具执行；`ask` 会转入审批。其他事件的错误按 fail-open 处理并记录 warning（避免一个坏 Hook 让应用不可用）。

## 3. 常见原因与修复

1. **Hook 完全不触发**：事件名拼错（大小写敏感）、`hooks` 外层缺失、文件不是合法 JSON、Hook 被 `disabled: true`。
2. **matcher 不匹配**：matcher 匹配的是工具名（如 `bash`、`write`、`edit`），不是命令内容；多个工具用 `|`。留空表示该事件全部工具。
3. **脚本不执行**：`command` 必须可执行（绝对路径或 PATH 内命令）；脚本没有执行位、shebang 错误、依赖不在 PATH 都会被记 warning。
4. **Hook 阻塞/超时**：默认 10 秒；长任务调大 `timeoutSec`，或改成后台任务。超时会按 fail-open 记录。
5. **PreToolUse 没拦住**：决策必须输出 `{"decision":"deny"}`；输出到 stderr、退出码非 0 或 JSON 不合法都不会被视为 deny。
6. **插件 Hook 与用户 Hook 冲突**：用户 Hook 优先；临时停用用户 Hook 验证插件 Hook 是否生效。
7. **修改后不生效**：Hook 配置在轮次/工具执行时读取；保存后新工具调用即生效，不需要重启。
8. **路径问题**：Hook 进程的 cwd 是当前工作区；用绝对路径最稳。

## 4. 定位流程

1. 打开 `~/.cofellow/hooks.json`（或设置 → 钩子），确认 JSON 合法、事件名正确。
2. 确认 Hook 条目没有被 `disabled`，`matcher` 与目标工具名一致。
3. 在终端手动执行 `command`，确认退出码、stdout 决策 JSON、stderr。
4. 在 Hook 里临时写一行到 `/tmp/hook.log`，确认是否被调用、收到的 payload 是什么。
5. `PreToolUse` 不拦截时，单独测试脚本输出 `{"decision":"deny","reason":"test"}`。
