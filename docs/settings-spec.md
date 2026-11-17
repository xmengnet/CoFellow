# 设置持久化与外观规范

> 日期：2026-11-18 ｜ 范围：`apps/zcode-go` ｜ 关联：[runtime-flow-spec.md](runtime-flow-spec.md)

## 1. 模型设置"保存不生效"的根因与规则

### 1.1 根因（已修复）

保存顺序原本是：

```
ChatApp.SaveSettings
  1. config.SaveConfig(cfg)            // 新供应商 / API Key / Selection 写盘
  2. OnModelConfigUpdated(cfg.Model)
       → agent.Runtime.UpdateModelConfig
  3. Runtime 把**启动时读到**的 AppConfig 整体写回磁盘
       → SaveConfig 用旧 Providers/Selection 重新解析
       → 刚保存的 Key 与选择被覆盖
```

表现：设置页显示保存成功，重新打开配置又变回旧值。

### 1.2 规则

- `Runtime.UpdateModelConfig` 必须**先读盘上的最新配置**，只覆盖 `model` 段，然后写回；
  禁止用内存里的旧 `AppConfig` 整体覆盖磁盘。
- `SaveConfig` 是唯一写盘入口；它负责把 `Selection` 解析成 `Model` 并 `Normalize` 外观值。
- 保存顺序固定为：UI 写盘 → 通知 Runtime 热更新 → Runtime 再读盘合并。

### 1.3 验收

- `internal/agent/config_persist_test.go::TestUpdateModelConfigDoesNotRevertProviderEdits`
  （模拟"UI 先保存 Key/选择，再热更新"，断言 Key 与选择存活）。

## 2. API Key 的展示与存储

| 项 | 规则 |
| --- | --- |
| 输入控件 | `field.InputPassword`：默认掩码，点眼睛才显示明文 |
| 落盘位置 | `~/.cofellow/config.json`（`provider.apiKey`），**明文** |
| 文件权限 | `0600`：`SaveConfig` 对临时文件显式 `chmod`，再 `rename` 原子替换 |
| 传输 | 仅随模型请求发往用户配置的 BaseURL；不写日志 |
| 光标/截图 | 默认掩码，避免投屏与截图泄漏 |
| 环境变量 | `COFELLOW_API_KEY` / `DEEPSEEK_API_KEY` / `OPENAI_API_KEY` 可覆盖，适合不想落盘的用户 |

### 2.1 后续可选（尚未实现）

接入系统钥匙串（Secret Service / KWallet，Linux 走 D-Bus；macOS Keychain；Windows Credential
Manager），把 Key 从 JSON 移到钥匙串，配置文件只存引用。需要新增依赖
（`github.com/zalando/go-keyring`）并处理"无钥匙串时的降级"，属于独立决策。

### 2.2 验收

- `internal/config/appearance_test.go::TestConfigFileIsOwnerOnly`（写盘后权限必须是 `0600`）。

## 3. 外观设置

### 3.1 数据模型

`config.AppConfig.Appearance`（与模型配置同一份 JSON、同一次原子写盘）：

| 字段 | 取值 | 默认 |
| --- | --- | --- |
| `themeMode` | `system` / `light` / `dark` | `system` |
| `uiScale` | 80–150（百分比，整窗缩放） | 100 |
| `chatFontSize` | 11–22 px | 14 |
| `codeFontSize` | 10–20 px | 12 |
| `wrapCodeLines` | bool | false |
| `codeThemeLight` / `codeThemeDark` | `lobe` / `github-light` / `github-dark` | GitHub 亮/暗 |
| `showLineNumbers` | bool（预留，当前无渲染方） | false |

`Normalize()` 在 `LoadConfig` 与 `SaveConfig` 各执行一次：空值回落默认、越界收敛、
未知枚举回落到安全值。

### 3.2 版式（对齐原版 ZCode）

```
外观（18px 粗体）
说明（11px 次要色）
界面设置（13px 粗体）
说明（11px）
┌ 圆角卡片（10px / 1px 边框 / BgElevated）──────────────────┐
│ 界面主题      选择浅色、深色或跟随系统主题。         [下拉 180px] │
│ ──────────────────────────────────────────────────── │
│ 界面缩放      按比例缩放整个应用。                    [− 100% +] │
└──────────────────────────────────────────────────────┘
代码设置 → 卡片（浅/深代码主题 / 显示行号 / 换行 / 代码字号）
文字 → 卡片（会话正文字号）
代码预览 → 并排两张卡片：卡头（标题 + 主题名 + 状态标签）+ 代码面板
```

- 字号密度与应用其它页面一致（标题 13、说明 11），不再单独放大设置页；
- 行高 58px、行内边距 12/16，标题与说明左对齐、控件右对齐；
- 行间分隔线用 `FillSecondary`（`BorderSecondary` 在深色下几乎不可见）；
- 组间距 18px；预览卡代码面板 1px 边框 + 8px 圆角，去掉语言头与复制按钮；
- 「显示行号」只展示「即将支持」标签，不提供不可用的开关。

### 3.3 生效时机（即时预览）

设置弹窗打开期间，外观分区读取的是 **草稿**（`effectiveAppearance`）：

- 主题、缩放、字号、代码主题、换行在点击的下一帧立即生效；
- 只有点「保存并生效」才写盘（`SaveSettings` → `config.Appearance`）；
- 关闭/取消不写盘，草稿丢弃后界面自动回到已保存值。

### 3.4 生效范围（只做真实生效的开关）

| 设置 | 生效位置 |
| --- | --- |
| 主题模式 | 每帧 `ChatApp.applyTheme` → `c.SetTheme`（system 时 `theme.Apply`） |
| 界面缩放 | 每帧 `c.SetZoom(uiScale)`：整窗内容（文字、图标、间距、布局）一起缩放，覆盖所有页面 |
| 会话正文字号 | 会话 Markdown `mmd.Theme.FontSize` |
| 代码字号 | `mmd.Theme.CodeSize = codeFontSize / chatFontSize`；右侧面板 `code.HighlighterProps.FontSize` |
| 长行换行 | 会话 `mmd.Options.WrapCode`；右侧面板 `code.HighlighterProps.Wrap` |
| 代码主题 | 会话 `mmd.Theme.CodeColors`：`github-light`/`github-dark` 用 `editor.DefaultTheme`，`lobe` 用 `code.Theme(tokens)` |
| 显示行号 | **暂未提供**：MyGo 的默认代码块没有 gutter，需要自定义 `Options.CodeBlock` 逐行渲染 |

### 3.4.1 底栏与反馈

- 底栏固定布局：左侧「测试连接」，右侧「取消 / 保存并生效」；按钮位置不随提示变化。
- 保存结果、连接测试结果统一走 Toast（`ui/toast.go` → `feedback.ToastHost`，顶部居中），
  不再在按钮左侧插入文字。
- 未配置 API Key 时「测试连接」直接提示，不再落到本地引导实现造成"假成功"。

### 3.5 验收

- `internal/ui/settings_appearance_test.go`：主题模式覆盖窗口外观、分区渲染出真实控件、
  保存后内存与磁盘一致。
- `internal/config/appearance_test.go`：Normalize 规则与读写往返。

### 3.6 渲染栈

会话正文已从 Lobe Markdown 切换到 MyGo Markdown（`ui/markdown_render.go`）：
`Stream` 负责流式逐字 Reveal，`View` 负责完成态；代码高亮主题与换行由 `Options` 直接控制。
外侧面板的代码预览仍用 Lobe `code.Highlighter`（跟随 Lobe token，不支持自定义主题）。

## 4. 已知缺口

- 代码块行号：MyGo 默认代码块没有 gutter；要实现需自定义 `Options.CodeBlock`，
  逐行渲染并按 `CodeLineHeight` 对齐，换行开启时的对齐需要单独处理。
- 未配置 API Key 时仍会静默退回本地引导回复，"测试连接"会显示成功（见 runtime-flow-spec §4）。

## 5. 项目管理（设置 → 项目）

### 5.1 数据与状态所有者

| 事实 | 所有者 | 说明 |
| --- | --- | --- |
| 项目实体（`id` / `name` / `path`） | `ChatApp.Projects` + `~/.cofellow/projects.json` | 侧栏、项目选择器、设置页共用同一份清单；`SaveProjects` 是唯一写盘入口 |
| 项目下会话 | `SessionStore` 的 `SessionMeta.ProjectID` | 项目清单不存会话；移除项目只改会话归属 |
| 搜索词 / 勾选草稿 / 移除确认 | `SettingsDraft.ProjectManager` | 纯 UI 临时状态，不写配置；重新打开设置时清空 |
| 最近活动与会话数 | 由 `ListSessions()` 现场聚合 | 不落盘缓存，避免与真实会话事实不一致 |

### 5.2 交互规则

1. **移除语义**：只从侧栏、项目选择器和设置页移除项目；所属会话改为「未归类」并回到任务区；
   不删除会话、记忆、归档数据或磁盘文件。设置页导语必须写明这一点。
2. **选择**：行首复选框与整行点击等价；表头复选框只作用于当前搜索命中的可见项目，支持全选 / 半选 / 取消。
3. **确认**：点击「移除 N 个项目」先弹确认框，列出将被移除的项目名；确认后才写盘。
4. **当前上下文**：被移除项目若是当前草稿或打开会话的归属，内存中的 `DraftProjectID` /
   `CurrentSession.ProjectID` 必须同步清空，防止下一条消息把旧 `ProjectID` 写回会话文件。
5. **不做「疑似不再使用」推荐**：本期不计算 90 天未使用建议，也不提供「复核」入口。

### 5.3 验收

- `internal/ui/settings_projects_test.go::TestProjectManagementSelectionAndRemoval`：
  勾选项目 → 出现选择栏 → 确认移除 → 项目从清单消失、会话退回未归类、磁盘文件仍在。
- `internal/ui/settings_projects_test.go::TestProjectManagementSearchAndStats`：
  搜索按名称/路径过滤；会话数与最近活动来自未归档会话。
- `internal/ui/settings_projects_test.go::TestProjectManagementRendersControls`：
  设置页渲染出搜索框、全选、项目行与移除入口。

## 6. 归档管理（设置 → 归档管理）

### 6.1 范围

- **本期不做自动归档**：不提供「自动归档旧会话」开关与保留天数，避免给出没有扫描逻辑的假开关。
  归档仍由侧栏会话行内操作触发（`SessionStore.SetSessionArchived`，软标记 `archived=true`）。
- 归档管理页只负责已归档会话的查看、恢复与永久删除。

### 6.2 数据与状态所有者

| 事实 | 所有者 | 说明 |
| --- | --- | --- |
| 会话是否归档 | `SessionStore` 会话 JSON 的 `archived` 字段 | `SetSessionArchived` 是唯一写入口 |
| 归档会话列表 | 每帧 `ListSessions()` 过滤 `Archived` | 不做二级缓存；恢复/删除后下一帧自然消失 |
| 搜索词 / 分组折叠 / 删除确认 | `SettingsDraft.ArchiveManager` | 纯 UI 临时状态，重新打开设置时清空 |

### 6.3 交互规则

1. **分组**：按 `ProjectID` 分组，项目名取 `ChatApp.Projects`；`ProjectID` 为空归入「未归类」，
   项目已移除时显示「已移除的项目 · <id>」。组内按更新时间倒序。
2. **展开**：分组默认折叠，行首箭头/整行点击展开；搜索命中时强制展开。
3. **恢复**：恢复单个会话或整组会话，只清 `archived` 标记，不改项目归属、不移动磁盘文件。
4. **删除**：永久删除会话 JSON，不可恢复；单个、整组、全部删除都必须先弹确认框。
   「全部删除」在搜索态下改为删除当前筛选结果（与确认框标题一致）。
5. **当前会话**：若删除的会话正是当前打开会话，优先切到最近的未归档会话；没有则回到草稿态。
   已归档的其他会话不得被自动激活。
6. **状态反馈**：恢复/删除后更新 `StatusMessage`（中文），列表在下一帧刷新。

### 6.4 验收

- `internal/ui/settings_archives_test.go::TestArchiveManagementRendersGroups`：
  归档页渲染搜索、分组、会话数；折叠时只显示组标题，展开后显示会话行。
- `internal/ui/settings_archives_test.go::TestArchiveManagementRestoreAndDelete`：
  恢复单个会话后 `archived=false`；删除需确认，确认后会话文件消失。
- `internal/ui/settings_archives_test.go::TestArchiveManagementDeleteAll`：
  全部删除会清空归档列表，并保留未归档会话。

## 5. 持久化审计（设置页每个可改项是否落盘）

| 分区 | 可改项 | 是否写盘 | 位置 |
| --- | --- | --- | --- |
| 模型设置 | 供应商（增删/启停/名称/BaseURL/协议/Key）、模型（增删/启停/参数）、选择 | ✅ | `~/.cofellow/config.json` → `providers` / `selection` / `model` |
| 外观 | 主题、界面缩放、字号、代码主题、换行 | ✅ | `~/.cofellow/config.json` → `appearance` |
| 常规 | 工作区 | —（改为只读展示，跟随任务/项目） | 会话记录 `workspacePath` |
| 常规 | 数据目录/配置文件/会话目录 | 只读展示 | `~/.cofellow/` |
| 执行档位 | 权限模式 | 由权限内核负责（`config.permission.mode`） | `~/.cofellow/config.json` → `permission` |
| 记忆 | 记忆总开关 | ✅（点击即写盘） | `~/.cofellow/config.json` → `memory.enabled` |
| 记忆 | 项目/文件浏览 | 只读展示 | `~/.cofellow/memories/projects/<hash>/memory/` |
| 技能 / 使用统计 | 只读或暂未提供编辑 | — | — |

聊天数据：每轮结束由 `SessionStore.SaveSession` 原子写入
`~/.cofellow/sessions/<session-id>.json`（用户消息、助手回复、工具调用与结果）。
启动时 `NewChatApp` 读取最近会话恢复界面。

供应商与模型在 `EnsureProviders` 中按 ID 去重并合并元数据（历史迁移曾产生重复的
`deepseek-reasoner`）。

## 7. 记忆设置（设置 → 记忆）

### 7.1 数据与状态所有者

| 事实 | 所有者 | 说明 |
| --- | --- | --- |
| 记忆开关 | `config.AppConfig.Memory`（`memory.enabled`） | `Enabled *bool`：缺失 / nil = 开启（保留旧行为），显式 `false` = 关闭 |
| 运行时生效状态 | `Runtime.memoryEnabled` → `TurnLoop` opts | 关闭时 `Retriever` / `Extractor` 置空并从 TurnLoop 摘除 |
| UI 事实 | `ChatApp.MemoryEnabled` | 启动时由 `rt.MemoryEnabled()` 注入；切换成功后同步 |
| 浏览快照 | `SettingsDraft.MemoryManager` | 纯 UI 临时状态（`Loaded` / `Catalog` / 选中项 / 搜索词），不写配置 |

`MemoryConfig.Normalize()` 在 `LoadConfig` 与 `SaveConfig` 各执行一次：缺失字段回落开启，
保证「旧配置升级后记忆不会突然失效」，同时显式关闭又能稳定往返。

### 7.2 开关语义（点击即生效，不是草稿）

1. 点击开关 → `ChatApp.SetMemoryEnabled(enabled)`：
   - 先 `LoadConfig()` 读盘上最新配置，只覆盖 `memory.enabled`，再 `SaveConfig`；
   - 写盘成功后才更新 `app.MemoryEnabled` 并调用 `OnMemoryEnabledChanged`；
   - 宿主回调 `Runtime.SetMemoryEnabled`：开启时按当前 `MemStore` / `ModelClient` 重建
     `Retriever` 与 `Extractor` 并接入 TurnLoop；关闭时 `SetMemory(nil, nil)`。
2. **失败回滚**：`SaveConfig` 失败时不翻转 UI、不通知运行时，分区内显示错误并在 toast 提示；
   不允许出现「界面已关闭、运行时仍在召回」的分裂状态。
3. 生效边界：关闭后**下一轮**停止召回与异步沉淀；已保存的记忆文件保留。
   与 Electron 版的「新会话生效」不同，Go 版单运行时按热切换处理，无需重启。
4. 切换时 `MemoryManager.Loaded=false`，浏览区按新状态重扫（关闭时隐藏）。

### 7.3 浏览语义（只读）

- **目录发现**：扫描 `~/.cofellow/memories/projects/*/memory/`，只收录含记忆文件的项目；
  不依赖会话或项目是否仍被打开。
- **名称映射**：用 `store.ComputeProjectHash(project.Path)` 把 `ChatApp.Projects` 的路径哈希
  映射回项目名与路径；未匹配的目录显示「未关联项目 · <8 位短哈希>」。
- **排序**：项目按最近更新时间倒序；文件按 mtime 倒序，同一时间按文件名稳定排序。
  `MEMORY.md` 是索引，不计入条目、不在列表出现。
- **浏览控件**：项目下拉（`field.Select`）、文件名/描述搜索（大小写不敏感）、真实「刷新」
  （重新扫描并更新快照；列表不是每帧读盘）。
- **行操作**：只有「打开」（`openFileInDefaultApp` 用系统默认程序打开 `.md`）与
  「目录」（`openInFileManager` 定位所在目录）；不提供删除、编辑、新建。
- **时间展示**：与原版一致 —— 刚刚 / N 分钟前 / 今天 HH:mm / 昨天 HH:mm /
  周X HH:mm / M 月 D 日 HH:mm / Y 年 M 月 D 日 HH:mm。

### 7.4 验收

- `internal/config/memory_config_test.go::TestMemoryEnabledDefaultAndRoundTrip`：
  缺失字段默认开启、显式 false/true 往返。
- `internal/memory/store/store_test.go::TestMemoryStore_ListFiles`：
  浏览摘要含标题/分类/mtime/绝对路径，排除 `MEMORY.md`，按更新时间倒序。
- `internal/agent/memory_toggle_test.go::TestRuntimeMemoryToggleGatesRecallAndExtraction`：
  配置关闭时构造期不接线；热开启/关闭切换 `Retriever`/`Extractor`；
  关闭态换工作区只更新 `MemStore`，不偷偷恢复召回。
- `internal/ui/settings_memory_test.go`：开关点击即写盘 + 通知运行时；写盘失败不翻转；
  目录扫描映射项目名、搜索过滤、相对时间格式、分区渲染与快照。
