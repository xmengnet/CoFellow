---
name: diagnosing-plugins
description: 当 CoFellow 的插件没有出现在列表、安装失败、市场源拉取失败、安装后能力缺失、启停无效、内置插件不可卸载、本地目录市场/相对 source 不可用，或插件投影报告诊断时使用。给出插件清单位置、市场源、启用态存储与逐步定位/修复流程。
---

# 诊断插件

目标：确认插件是否已安装、是否启用、清单是否可识别、市场源与插件 source 是否可解析，以及投影是否真的产出了技能/命令/MCP。

## 1. 插件怎么组织

- 插件是**安装与启停单位**；技能、命令、子智能体、Hooks、MCP 都是插件的能力组件。
- 清单：**首选 `.cofellow-plugin/plugin.json`**；同时兼容 `.zcode-plugin/plugin.json`、`.claude-plugin/plugin.json`、`.codex-plugin/plugin.json` 与根级 `plugin.json`（导入其他生态的插件时用）。最小字段只有 `name`；常用：`version`、`description`、`skills`、`commands`、`agents`、`hooks`、`mcpServers`。
- 状态目录：`~/.cofellow/plugins/`
  - `known_marketplaces.json`：接入的市场源
  - `installed_plugins.json`：安装记录
  - `enabled_plugins.json`：启用态（CoFellow 自有；不写原版 `~/.zcode`）
  - `cache/`：安装产物
  - `marketplaces/`：市场目录快照
- 原版 `~/.zcode/cli/plugins/` 只作**只读**共享来源；CoFellow 的开关不会改原版配置。

## 2. 市场源

- 类型：官方 CDN、GitHub 仓库、URL、**本地目录**、单个 `marketplace.json`。
- 添加入口：**插件市场 → 添加 → 添加插件市场**。支持 `https://...`、`owner/repo`、`file:///abs/path`、绝对目录。
- 本地目录市场读 `<dir>/.cofellow-plugin/marketplace.json`、`<dir>/.claude-plugin/marketplace.json` 或 `<dir>/marketplace.json`。
- 条目 `source: "./plugin-dir"` 是相对市场根；本地市场会复制该目录安装，`../` 越界会被拒绝。GitHub 市场则按仓库子目录拉取。
- 添加市场时会先拉一次目录；拉不到会回滚，不会留下一行空白市场。

## 3. 常见原因与修复

1. **插件没出现在市场**：先刷新市场源；确认市场目录里有该条目，且 `name` 非空。
2. **本地市场添加失败**：确认路径是**目录**或 `marketplace.json` 文件；目录市场必须在根下能找到 `marketplace.json`；条目 `source` 必须指向市场根内的插件目录。
3. **安装失败**：检查插件 source：`cachePath` 内置、zip URL、本地 directory、GitHub 子目录。安装产物必须包含可识别的 `plugin.json`，否则会清理半成品。
4. **安装后技能/MCP 不出现**：
   - 设置 → 插件里是否已启用；
   - 是否命中 ZCode 强耦合或已由内置能力取代的门控（browser-use、image-search、zcode-site、computer-use、node-repl-host、zcode-guide、plugin-creator、skill-creator 会跳过投影）；
   - 插件是否声明了 `ui.surfaces`：CoFellow 没有面板宿主，被 surface 绑定的 MCP 与对应 `*-viewer` 技能会跳过，制作类技能保留（Office 四件套就是这样）；
   - 看「运行诊断」里的投影错误（缺必填配置、MCP 启动失败、manifest 解析失败）。
5. **启停无效**：启用态写入 `enabled_plugins.json`；停用会差分移除该插件的工具并重建技能注册表。若界面仍显示旧状态，刷新插件列表。
6. **内置插件不能卸载**：内置插件随应用分发，只能停用；`Builtin` 行不显示卸载。
7. **插件技能没有单独开关**：这是设计使然；插件技能随插件启停。
8. **插件 MCP 工具名**：带插件命名空间（`<plugin>__<tool>`），与用户 MCP 的 `mcp__<server>__<tool>` 不同。
9. **插件命令不出现**：检查 manifest 的 `commands` 路径/数组是否指向存在的 `*.md`；命令名是 `<plugin>:<command>`。
10. **本地开发插件（plugin-creator）流程**：让它把源码写到 `<workspace>/plugins/<slug>/`，生成 `<workspace>/plugins/marketplace.json`，然后在插件市场添加该本地目录并安装；更新时改源码、升 `version`，再刷新/更新插件。

## 4. 定位流程

1. 打开 **设置 → 插件**，确认插件在「已安装」还是「内置」，开关状态如何。
2. 不在列表 → 打开插件市场确认市场源与条目；本地市场重新添加一次。
3. 在列表但能力缺失 → 启用插件，然后看该页/市场详情页的「运行诊断」。
4. 有诊断 → 按错误修 manifest 字段、skill 路径、MCP command/url、必填 userConfig。
5. 仍不生效 → 刷新插件列表；必要时重启应用（安装记录/缓存被外部改动时）。
