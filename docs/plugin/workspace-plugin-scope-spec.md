# 项目级插件启停（Workspace Plugin Scope）

> 状态：2026-11-30 实现 Phase 1。插件安装/缓存/更新/卸载仍是**本机用户级**；
> 项目只覆盖 `enabled`。这是原版 ZCode 实际代码的模型
> （`docs/plugins/workspace-level-plugin-architecture.md`），不是「每个项目独立装一套插件」。

## 1. 为什么不是每项目独立安装

原版 `installed_plugins.json`、插件缓存、`data/` 都是 Host-User 全局清单；
Workspace 只在 `<workspace>/.zcode/config.json` 覆盖 `enabledPlugins`。
`docs/plugin-capabilities-settings.md` 里「Workspace 安装插件」的表述与其代码不一致，
本实现以实际代码/架构文档为准。

CoFellow 对齐这个模型：

```text
~/.cofellow/plugins/installed_plugins.json   全局包清单
~/.cofellow/plugins/enabled_plugins.json     用户级默认启停
~/.cofellow/plugins/workspace_plugin_overrides.json  项目级启停覆盖（新增）
```

## 2. 覆盖文件

```json
{
  "version": 1,
  "workspaces": {
    "/abs/path/to/project": {
      "pdf@zcode-plugins-official": false,
      "skill-creator@zcode-plugins-official": true
    }
  }
}
```

- 键是**项目主目录绝对路径**（`plugin.NormalizeWorkspaceKey`：Abs + Clean）。
  worktree 会话传源仓库路径，因此同一项目的所有 worktree 共用一份覆盖。
- 选择用户私有文件而不是项目内 `.cofellow/config.json`：不往用户仓库写文件；
  换机器/远端暂不共享（后续可加项目配置文件作为共享层）。
- 写盘走原子替换；文件缺失或损坏按「无覆盖」处理。
- 卸载插件不自动清理覆盖：缺失包会被 `EffectivePlugins` 忽略，配置与包生命周期独立。

## 3. 运行时语义

- `plugin.Store.EffectivePluginsForWorkspace(key)`：
  `用户/默认 Enabled` → 命中覆盖则替换 `Enabled`，并标 `EnabledSource="workspace"`；
  用户视图 `EnabledSource="user"`。
- `Projector.WorkspaceKey` 参与 `ProjectAll`；skills / commands / agents / hooks 的
  `LoadPlugin*ForWorkspace` 变体都走同一份 effective 列表。
- `Runtime.pluginWorkspaceKey`：
  - `NewRuntime` 用 `WorkspacePath` 初始化；
  - `SetWorkspaceFor(executionDir, projectRoot)` 用 `projectRoot`（worktree 为源仓库）更新；
  - `ReprojectPlugins`、`PluginCommands`、`reloadSkillsNow`、`syncPluginAgentDirs`、
    hooks 合并都使用它。
- 切项目时 `SetWorkspaceFor` 会重新投影，项目 A 关闭的插件在 A 会话里消失，
  切到项目 B 后按 B 的覆盖/用户默认恢复。
- **已知限制**：运行时仍是一个全局 projector，遵循「最后绑定的工作区胜出」，
  与现有 MCP 项目作用域相同。两个不同项目的会话同时跑时，插件能力按当前绑定
  工作区；桌面端在轮次运行中本来就会跳过 `SetWorkspaceFor`。本阶段不做
  per-session projector。

## 4. 设置页

设置 → 插件顶部新增 Scope 选择器：

- `本机 · 用户`：用户视图，开关写 `enabled_plugins.json`。
- `本机 · <项目>`：项目视图，开关写 `workspace_plugin_overrides.json`；
  有显式覆盖的行显示「项目覆盖」，并提供「恢复用户默认」。
- 安装、更新、卸载仍是本机级动作；项目页只控制启停，页面会给出说明。
- 项目 Scope 且所选项目不是当前运行绑定的项目时，不展示运行诊断（可能过期），
  改为提示切到该项目后再查看。
- 顶部 `插件 N` 计数跟随当前 Scope 与搜索/过滤结果。

## 5. WebAPI

- `GET /api/plugins/installed` 默认用户视图。
  支持 `?scope=workspace&projectId=...` / `&sessionId=...` / `&workspacePath=...`；
  返回 `scope`、`workspaceKey` 与叠加覆盖后的 `plugins`（含 `enabledSource`）。
- `POST /api/plugins/{id}/toggle` body 可带
  `{"enabled":bool,"scope":"user|workspace","projectId|sessionId|workspacePath":...}`。
  workspace 写项目覆盖，user 写全局。
- `POST /api/plugins/{id}/reset` body 带 `{"scope":"workspace",...}` 删除项目覆盖，
  恢复用户默认；仅 workspace scope 支持。
- 市场目录、安装、卸载、更新仍用户级，没有 Scope 参数。

## 6. 迁移与兼容

- 新文件缺失时行为与旧版完全一致。
- `installed_plugins.json` 的 `Scope` 字段仍视为历史元数据，不参与隔离；
  现有记录都是 user。
- `enabled_plugins.json` 继续是用户默认开关。
- 项目覆盖文件位于插件存储目录，`COFELLOW_PLUGIN_DIR` 隔离的测试/环境同样生效。

## 7. 后续

- 项目级 `userConfig`/敏感选项覆盖（原版有；需要接入 `plugin-secrets` 类似的私有层）。
- 项目 `plugins.dirs` 候选目录与 workspace trust（原版有；风险更高）。
- 项目覆盖随仓库/远端同步（可选的项目内配置文件方案）。
- per-session 插件投影（解决并发多项目会话的全局运行时限制）。
- 移动端设置页的 Scope UI 与 toggle API 接入。

## 8. 测试

- `internal/plugin/workspace_scope_test.go`：覆盖读写/清除/损坏回退、
  `EffectivePluginsForWorkspace`、四类 loader 的项目过滤。
- `internal/agent/reproject_test.go`：`SetWorkspaceFor` 切项目后技能随覆盖变化。
- `internal/ui/settings_plugins_test.go`：Scope 菜单、项目开关落盘、恢复默认、
  诊断隐藏、Snapshot。
- `internal/webapi/handlers_v16_test.go`：installed/toggle 的 workspace scope。
