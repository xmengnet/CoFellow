---
name: diagnosing-mcp
description: 当 CoFellow 的 MCP 服务器连不上、状态显示连接失败/不在当前项目/已停用、工具不出现、调用超时、命令找不到、请求头不生效，或修改 mcpServers 后没有热更新时使用。给出配置位置、状态含义、常见原因与逐步定位/修复流程。
---

# 诊断 MCP 服务器

目标：把问题收敛到 `~/.cofellow/config.json` 里的一个具体 server 字段，或设置页里的一个操作。

## 1. 配置位置

- 文件：`~/.cofellow/config.json` → `mcpServers`（键是 server 名）。
- 设置页：**设置 → MCP 服务器**。这里显示真实连接状态、工具数、失败原因，并支持新增/编辑/测试连接/重连/删除/导入 JSON。
- 插件提供的 MCP 不在 `mcpServers` 里：它们在插件 manifest 的 `mcpServers` 字段，由插件投影管理；工具名会带插件命名空间。

字段：

- stdio：`type: "stdio"`（可省略）、`command`、`args`、`env`、`timeoutMs`、`disabled`。
- HTTP：`type: "http"`、`url`、`headers`、`timeoutMs`、`disabled`。
- SSE：`type: "sse"`、`url`、`headers`、`timeoutMs`、`disabled`。
- 作用域：`scope: "workspace"` + `projectPath` 只在绑定项目挂载；`scope: "user"`（或空）全局。

## 2. 状态怎么读

设置页每个 server 的标签：

- **已连接 · N 个工具**：握手与 `tools/list` 都成功。
- **连接中…**：后台正在建链；启动/保存后短暂出现是正常的。
- **连接失败**：悬停/下方会给出真实错误（`command not found`、`initialize: ...`、`tools/list: ...`、超时等）。
- **不在当前项目**：该 server 是 workspace 作用域，但当前会话的项目路径不等于 `projectPath`。
- **已停用**：配置里 `disabled: true`，或开关被关掉。

工具注册名是 `mcp__<server>__<tool>`。模型侧按需加载时，先用 `ToolSearch` 取回 schema 再调用；设置页「工具」按钮能看到实际注册名。

## 3. 常见原因与修复

1. **`command not found` / `spawn npx ENOENT`**：`command` 不在 PATH，或用了相对路径。改成绝对路径；Windows 指向 `.cmd`/`.exe`。
2. **`initialize: ...` / `tools/list: ...` 超时**：服务启动慢或网络慢。把 `timeoutMs` 调到 60000，再重连。
3. **状态一直是连接失败且没有细节**：用同样的 `command`/`args`/`env` 在终端手动跑一次，看 stderr；stdio server 的 stderr 不一定会出现在设置页。
4. **HTTP/SSE 401/403**：检查 `headers` 是否包含正确的 `Authorization` 或 API Key；请求头值不会回传给 Web 端。
5. **工具数为 0**：握手成功但服务没有声明工具；确认服务端 `tools/list` 返回非空。
6. **保存后没变化**：配置文件监听器约 1 秒后差分重连；仍不变就点该行的「重连」。如果用的是 workspace 作用域，确认当前会话的项目路径与 `projectPath` 一致。
7. **旧配置没有 `projectPath`**：CoFellow 会先按用户级挂载（兼容升级前行为）；在设置页重新保存一次即可补齐路径并真正按项目隔离。
8. **同名 server 覆盖**：`mcpServers` 是 map，同名只有一个；插件 server 与用户 server 工具名有不同命名空间。
9. **JSON 语法错误**：配置解析失败时可能整体回落到默认配置；先校验 JSON。
10. **server 被停用**：开关或 `disabled: true`。打开开关后等约 1 秒。

## 4. 定位流程

1. 打开 **设置 → MCP 服务器**，读目标 server 的状态标签与错误文本。
2. 状态是「不在当前项目」→ 检查 `scope`/`projectPath` 与当前会话项目。
3. 状态是「已停用」→ 打开开关，等热重连。
4. 状态是「连接失败」→ 按错误文本分派：ENOENT → 命令/路径；timeout → 调大超时；401/403 → headers；其余 → 终端手动跑命令看 stderr。
5. 已连接但工具不可用 → 点「工具」看注册名，确认模型用 `ToolSearch` 取回的是同一个 `mcp__...` 名字。
6. 修改后仍不生效 → 点「重连」；再不行检查 `~/.cofellow/config.json` 是否被写回旧值（外部工具可能覆盖）。
