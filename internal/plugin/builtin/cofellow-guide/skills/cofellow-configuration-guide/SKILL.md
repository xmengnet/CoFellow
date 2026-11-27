---
name: cofellow-configuration-guide
description: 当用户询问 CoFellow 如何配置插件、技能、MCP 服务器、斜杠命令、Hooks 或 AGENTS.md，或问某个配置写在哪里、为什么不生效、作用域与优先级如何时使用。给出用户级/项目级文件位置、发现顺序、覆盖规则与界面入口；需要排错时路由到 diagnosing-* 技能。
---

# CoFellow 配置指南

CoFellow 的扩展模型与原版 ZCode 一致：**插件是安装与启停单位**，一个插件可以贡献技能、斜杠命令、子智能体、Hooks 与 MCP 服务器；**用户/项目技能**也可以不经插件直接放在技能目录里。

配置有两种使用方式：

- **人**：通过设置界面操作——**设置 → 插件 / MCP 服务器 / 技能 / 钩子 / 个性化**，以及输入框的 `/` 菜单。
- **Agent**：直接用文件工具读写下面的文件。优先改文件，再让用户点「刷新」或等待热更新。

## 作用域与主文件

- **用户级**：`~/.cofellow/`（可用环境变量 `COFELLOW_HOME` 覆盖）。
- **项目级**：仓库内的 `.cofellow/` 或 `.agents/` 目录，只对当前项目生效。
- **主配置**：`~/.cofellow/config.json`。包含模型、MCP 服务器、权限、记忆、联网搜索、外观、快捷键与技能启停覆盖。
- **用户指令**：`~/.cofellow/AGENTS.md`。
- **项目指令**：`<workspace>/AGENTS.md`（项目/执行目录根下）。
- **插件状态**：`~/.cofellow/plugins/` 下的 `known_marketplaces.json`、`installed_plugins.json`、`enabled_plugins.json` 与 `cache/`。原版 `~/.zcode/cli/plugins/` 只作为**只读**共享来源，CoFellow 不写回。

## 资源一览

| 资源 | 形态 | 用户级 | 项目级 | 冲突规则 |
|---|---|---|---|---|
| 技能 | 目录 + `SKILL.md` | `~/.cofellow/skills/`、`~/.agents/skills/` | `<workspace>/.cofellow/skills/`、`.agents/skills/` | 同名按来源优先级，用户级高于项目级；插件技能优先级更低 |
| 插件 | 目录 + `plugin.json` | 从市场安装；启停状态在 `enabled_plugins.json` | — | 插件贡献技能、命令、子智能体、Hooks 与 MCP |
| MCP | JSON 对象 | `config.json` → `mcpServers` | 同左（`scope`/`projectPath` 绑定项目） | 用户级全局；workspace 级只在绑定项目挂载 |
| 命令 | 内置或插件 `commands/*.md` | 插件提供 | 插件提供 | 插件命令名形如 `<plugin>:<command>` |
| Hooks | JSON | `~/.cofellow/hooks.json` | — | 用户 Hooks 与插件 Hooks 合并，用户优先 |
| 指令 | `AGENTS.md` | `~/.cofellow/AGENTS.md` | `<workspace>/AGENTS.md` | 用户默认先注入，项目规则后注入，可覆盖宽泛默认 |

> CoFellow **不扫描任何 `.zcode` 技能目录**。原版 ZCode 的 `~/.zcode/skills`、`<repo>/.zcode/skills` 不参与发现；请使用 `.cofellow/` 或跨工具通用的 `.agents/`。

## 技能发现顺序与启停

技能根按以下顺序扫描（越靠前优先级越高，与原版 ZCode 一致：用户级先于项目级）：

1. `~/.cofellow/skills`
2. `~/.agents/skills`
3. 执行目录 `.cofellow/skills`
4. 执行目录 `.agents/skills`
5. 项目主目录 `.cofellow/skills`
6. 项目主目录 `.agents/skills`
7. 已启用插件提供的技能
8. 内置插件提供的技能

规则：

- 同名技能按来源优先级裁决，不再「谁最后扫到谁生效」；同优先级先扫到者胜出（所以 worktree 里的版本优先于源仓库版本）。
- 技能身份是 `SKILL.md` 的**绝对路径**。设置页的开关把关闭项写到 `config.json` 的 `skillOverrides`，形如 `{"/abs/path/SKILL.md": {"enable": false}}`；开启时删除该键。
- **插件技能没有单独开关**：它们随插件启停。设置页会显示「随插件启停」。
- 技能页的来源标签：用户/项目 · `.cofellow` / `.agents`、插件、内置。
- **删除**：非插件技能可删除整个技能目录（有二次确认）；插件技能只能随插件停用/卸载。删除只允许命中当前受控技能根，解析祖先软链后做越界校验。
- 新增或修改技能文件后约 2 秒内自动重扫，`/` 菜单与下一轮系统提示词自动更新；也可点技能页右上角 ⟳ 立即重扫。技能开关保存后立即生效。

## 插件：清单、市场与启停

- **清单首选 `.cofellow-plugin/plugin.json`**；同时兼容 `.zcode-plugin/plugin.json`、`.claude-plugin/plugin.json`、`.codex-plugin/plugin.json` 与根级 `plugin.json`。同一目录有多份清单时 `.cofellow-plugin` 优先。最小字段只有 `name`；常用字段：`version`、`description`、`skills`、`commands`、`agents`、`hooks`、`mcpServers`。
- 市场源可以是官方 CDN、GitHub 仓库、URL、**本地目录**或单个 `marketplace.json` 文件。入口：**插件市场 → 添加 → 添加插件市场**；添加时会先拉一次目录，失败会回滚。
- 本地目录市场依次读 `<dir>/.cofellow-plugin/marketplace.json`、`<dir>/.claude-plugin/marketplace.json`、`<dir>/marketplace.json`；条目 `source: "./plugin-dir"` 会相对市场根解析并复制安装，`../` 越界会被拒绝。
- 已安装插件在 **设置 → 插件** 管理：启用开关、更新、卸载、运行诊断。内置插件可以停用但不能卸载。
- 停用插件会同时下线它的技能、命令、子智能体、Hooks 与 MCP 工具；插件投影失败的组件会在「运行诊断」里给出原因。
- 强耦合原版 ZCode 宿主或已被 CoFellow 内置能力取代的插件（browser-use、image-search、zcode-site、computer-use、node-repl-host、zcode-guide、plugin-creator、skill-creator）会被跳过投影，避免把注定失败或路径错误的入口交给模型。

## MCP 服务器

- 配置位置：`~/.cofellow/config.json` → `mcpServers`。
- 支持 `stdio`、Streamable HTTP、legacy SSE；字段：`type`、`command`/`args`/`env`，或 `url`/`headers`，以及 `timeoutMs`、`protocolVersion`、`scope`、`projectPath`、`disabled`。
- 用户也可以在 **设置 → MCP 服务器** 里增删改、测试连接、查看工具清单、单 server 重连、导入 JSON。
- 配置保存后约一秒内差分重连，不需要重启；启动时连接在后台进行，不会阻塞窗口。
- 工具名统一为 `mcp__<server>__<tool>`；服务端声明 `readOnlyHint` 等注解时会映射到只读/并发属性。
- `scope: "workspace"` + `projectPath` 的 server 只在绑定的项目会话中挂载；旧配置没有 `projectPath` 时先按用户级兼容，重新保存会补齐路径。

## 联网搜索

- **WebSearch** 是内置工具，由内置插件 **CoFellow 联网搜索** 承载配置。
- 入口：**设置 → 插件 → CoFellow 联网搜索 → 配置**（MCP 服务器页保留「打开配置」的快捷入口）。
- 里面可以：打开/关闭 WebSearch 总开关、选择来源模式（自动 / 仅模型原生 / 仅直连 / 仅 MCP）、勾选并配置直连来源（Tavily、Brave、Exa、Bocha、Google PSE、SearXNG、Search1API、Jina、Firecrawl、Kagi、Anspire）、调整回退顺序、设置结果数/时间范围/域名过滤与 MCP 兜底。
- 插件同时提供 `web-search` 技能，告诉模型何时以及如何调用 `WebSearch`；技能页会显示在「CoFellow 联网搜索」分组下。
- 没有配置任何可用来源时，`WebSearch` 会返回明确的 `Disabled` / `No provider configured` 提示，不会静默失败。

## 斜杠命令

- 内置命令：`/new`、`/model`、`/settings`、`/skills`、`/stop`、`/side`（别名 `/btw`）。
- 技能：输入 `/技能名` 会把该技能正文注入本轮（等价于模型调用 `Skill` 工具）。停用的技能不会出现在 `/` 菜单，直接输入会提示去设置里启用。
- 插件命令：插件 `commands/*.md` 投影为 `<plugin>:<command>`，例如 `/demo:greet bob`；模板里的 `$ARGUMENTS` 会被替换。
- CoFellow 目前**没有**用户自定义命令目录扫描；需要自定义命令时用插件承载。

## Hooks

- 用户 Hooks 文件：`~/.cofellow/hooks.json`；插件也可以在 manifest 的 `hooks` 里声明，运行时合并且用户规则优先。
- 支持事件：`SessionStart`、`UserPromptSubmit`、`PreToolUse`、`PostToolUse`、`PostToolUseFailure`。
- 结构：`{"hooks":{"PreToolUse":[{"event":"PreToolUse","matcher":"bash|write","command":"/abs/check.sh","timeoutSec":10}]}}`。
- Hook 进程从 stdin 读取 JSON 事件，向 stdout 输出 `{"decision":"allow|ask|deny|continue","reason":"...","updatedInput":{...},"additionalContext":"..."}`；`PreToolUse` 的 deny 会阻止工具执行。

## AGENTS.md 与个性化指令

- 用户默认：`~/.cofellow/AGENTS.md`，设置页「个性化」可直接编辑，保存后对之后新建会话生效。
- 项目规则：`<workspace>/AGENTS.md`，切换工作区/会话时重新读取。
- 两者同时存在时，用户默认先注入，项目规则后注入，项目规则可以收窄或覆盖宽泛默认。
- 已存在会话的历史里保留创建时的系统提示词；修改指令后新建会话最可靠。

## 该去哪里改

- 个人、跨项目使用 → 用户级（`~/.cofellow/...` 或 `~/.agents/...`）。
- 团队/项目共享、需要进版本库 → 项目级（`<workspace>/.cofellow/...` 或 `.agents/...`）。
- 想兼容其他编码 Agent → 技能放 `~/.agents/skills/` 或项目 `.agents/skills/`。
- 新增能力打包分发 → 做成插件；只想加一份提示词 → 放技能目录。

## 出问题时

- MCP 连不上、工具缺失、超时、状态失败 → `diagnosing-mcp`
- 技能没被发现、没触发、被同名覆盖、开关不生效 → `diagnosing-skills`
- 插件没列出、装不上、组件缺失、启用无效 → `diagnosing-plugins`
- `/` 命令缺失、参数没替换、插件命令不出现 → `diagnosing-commands`
- Hook 不触发、matcher 不匹配、脚本阻塞/报错 → `diagnosing-hooks`
