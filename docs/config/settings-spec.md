# 设置持久化与外观规范

> 日期：2026-11-18 ｜ 范围：`apps/zcode-go` ｜ 关联：[runtime-flow-spec.md](../kernel/runtime-flow-spec.md)

## 0. config.json 磁盘 schema（2026-11-26 起）

**唯一事实源**：`internal/config/config_json.go`。改 schema 先改这里，再改实现与测试。

`~/.cofellow/config.json` 的供应商与模型都按 **id 命名**（与 ZCode / OpenCode 的
provider 对象同构），不再使用数组：

```json
{
  "model": {
    "baseUrl": "http://127.0.0.1:3425/v1",
    "apiKey": "…",
    "modelName": "deepseek/deepseek-chat",
    "providerId": "magpie",
    "protocol": "openai"
  },
  "provider": {
    "deepseek": {
      "name": "DeepSeek",
      "logo": "deepseek",
      "protocol": "openai",
      "baseUrl": "https://api.deepseek.com/v1",
      "apiKey": "…",
      "enabled": true,
      "builtin": true,
      "models": {
        "deepseek-chat": {
          "name": "DeepSeek Chat",
          "contextWindow": 128000,
          "maxOutputTokens": 8192,
          "supportsVision": false,
          "supportsTools": true,
          "reasoningLevels": ["low", "medium", "high"],
          "reasoningMap": "thinking.adaptive",
          "enabled": true
        }
      }
    },
    "magpie": {
      "name": "magpie",
      "protocol": "openai",
      "baseUrl": "http://127.0.0.1:3425/v1",
      "apiKey": "…",
      "enabled": true,
      "models": {
        "deepseek/deepseek-chat": { "name": "DeepSeek Chat", "enabled": true }
      }
    }
  },
  "selection": { "providerId": "magpie", "modelId": "deepseek/deepseek-chat" }
}
```

规则：

1. **provider id 是外层 key，model id 是 `models` 的 key**；对象内部不再写 `id`。
2. **`enabled` 取代 `disabled`**：缺省视为 `true`，只有显式 `false` 才关闭。
3. **顺序**：磁盘对象按 UI 顺序写；`UnmarshalJSON` 用 token 流按序读取，
   不依赖 Go map 的随机顺序。内存仍是 `[]ProviderConfig`，UI/运行时零改动。
4. **读旧写新**：只**写**新格式；读到旧顶层 `providers` 数组时在内存里迁移成
   `provider` 结构，下一次保存自动写成新格式。不能「读到旧格式就报错」——实测
   会让 `LoadConfig` 失败、`NewRuntime` 回落 `DefaultConfig`，升级用户的
   Model/BaseURL 变成空串，应用能启动却不会说话。空 id / 重复 id 的条目在迁移
   时丢弃（保留第一条），与 `EnsureProviders` 的去重口径一致。
5. **`model` 段是派生字段**：正常保存时由 `selection` 解析而来；热重载时
   `ApplyConfig` 也按 `selection` 重新解析。外部工具若要冷启动也生效，需同时写
   `model` 段（见下）。
6. **`protocol` 取值**：`"openai"`（Chat Completions）/ `"responses"`（OpenAI Responses）/
   `"anthropic"`（Messages）。见 §1.7；未知值按 `openai` 处理，不会报错。
7. **`reasoningMap` 可缺省**：缺省等于「按协议取默认形态」，老配置无需迁移。取值见 §1.7 表格。

### 0.1 外部工具（Magpie agent 插件）写入契约

插件必须**只增删自己的一条**，不得整体替换 `provider`：

1. 写入 `provider.magpie`：一个完整 provider 对象，`models` 里放 Magpie 的模型清单；
2. 写入 `selection`：指向 `{ "providerId": "magpie", "modelId": "<provider>/<model>" }`；
3. 写入 `model` 段：`baseUrl` / `apiKey` / `providerId` / `modelName` / `protocol`
   与模型元数据（`contextWindow` / `maxOutputTokens` / `supportsVision` /
   `supportsTools` / `reasoningLevels` / `reasoningLevel`），保证冷启动直接可用；
4. 卸载：删除 `provider.magpie`，把 `selection` 与 `model` 恢复为写入前的值
   （Magpie 的 agent 插件会自动 stash/restore 这两个键）。

`provider` 是 map，所以 Magpie 的 `edit.SetJSON(path, "provider.magpie", …)` 是
一次合法的单键写入；用户已有的 `provider.deepseek` 等条目不被打扰。

切回 CoFellow 自有模型时，Magpie 只写 `model.modelName`（`selection` 已恢复）。
CoFellow 的判定：只有当 `model` 与 `selection` 指向同一 provider、`model.baseUrl`
与该 provider 一致、且 `model.modelName` 是该 provider 的有效模型时，才采用
`model` 这次写入；否则仍以 `selection` 为准，避免旧 `model` 段复活。
`selection` 与 `providers` 的变化都在热重载意图哈希里，写完 800ms（可配置）内生效。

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

### 1.4 模型默认启用状态：按可用性派生

**规则**：`EnsureProviders`（每次 `LoadConfig` 与 `SaveConfig` 都跑）按供应商可用性收敛模型开关：

| 供应商状态 | 模型开关 |
| --- | --- |
| 可用（有 API Key，或 BaseURL 指向 localhost / 127.0.0.1） | 保持用户设置；若一个都没开，开启第一个 |
| 不可用（云端地址但没有 Key） | 全部标记 `disabled`，模型菜单不列出 |

- 当前 `selection` 指向的模型必须可用：若被收敛关掉则优先恢复它，避免出现
  「selection 指向 reasoner、reasoner 却是关闭的」这种自相矛盾状态。
- 选择为空或不可解析时，回落到第一个可用供应商的第一个可用模型；没有任何可用
  供应商时选择为空、模型菜单为空，由用户到设置页填 Key 后开启。
- `DefaultConfig` **不预设任何模型选择**（旧版本写死 `deepseek/deepseek-chat`），
  否则界面会显示一个没有 Key、选中即连接失败的模型。

**根因记录**：旧实现把内置目录 14 个供应商的所有模型都算作「启用」，设置页与
模型菜单因此列出几十个实际连不上的条目。反向的坑是只在「首次运行」收敛：用户
填好 Key 后模型仍是关的、菜单依旧空白——所以收敛必须按当前可用性每次重算。

### 1.5 验收（默认启用状态）

- `internal/config/providers_default_state_test.go::TestEnsureProvidersDisablesUnreadyModels`
- `internal/config/providers_default_state_test.go::TestEnsureProvidersKeepsLocalModelsEnabled`
- `internal/config/providers_default_state_test.go::TestEnsureProvidersDoesNotRewriteUserState`

### 1.6 思考档位：按模型真实声明，不收敛成三档

**状态所有者**：`config.ModelSpec.ReasoningLevels` 保存供应商 `/v1/models` 声明的完整档位；
`config.Selection.ReasoningLevel` 只保存用户当前选择。UI 与请求层都不得自行改写档位集合。

规则：

1. **原值保留**：`reasoning_levels` / `supported_reasoning_levels` 里的
   `none`、`minimal`、`low`、`medium`、`high`、`xhigh`、`max`、`ultra` 全部保留。
   不得把 `max`/`xhigh` 折叠成 `high`，也不得丢弃 `none`。
2. **按强度排序**：排序用显式权重（`config.ReasoningLevelRank`），不用字符串排序；
   `low/high/max` 必须显示为「低 / 高 / 最高」。
3. **刷新以远端为准**：重新获取模型列表时，远端声明了档位就覆盖本地旧集合
   （合并后仍保持完整集合），避免历史版本折叠过的两档数据一直残留；用户原先选择
   若已不在新集合中，回落到该模型的最高档。
4. **请求原值透传**：下发的字段形态由 `ModelSpec.ReasoningMap` 决定（见 §1.7）。
   默认映射下：OpenAI 兼容端点把当前档位原样写入 `reasoning_effort`（仅当该值在模型
   声明列表内）；Anthropic 旧模型把档位换算成 `budget_tokens`，自适应型号改发
   `thinking.adaptive + output_config.effort`。
   **不再有「400 提到 reasoning 就降档重试」**：档位是用户明确选择，静默换档会让人
   以为设置生效了却实际没生效（见 `internal/model/openai.go` 的注释）。
5. **设置页可以编辑档位，但不做第二份「本轮档位选择器」**：模型弹窗里编辑的是
   「这个模型声称支持哪些档位」（能力声明），对话页模型面板选的是「本轮用哪一档」
   （会话意图）。两者不同源，设置页不出现「当前档位」选择器。
6. `Reasoning: true` 但没有档位列表时**不兜底造 `low/medium/high`**。
   空列表表示「会思考但档位不可调」，请求层因此不发任何思考字段——
   凭空造档位等于宣称模型可调强度，随后真的下发 `reasoning_effort` 会让严格校验的
   上游直接 400（`internal/model/remote_models.go` 与 `CommitModelDialog` 一致如此）。

验收：

- `internal/config/reasoning_levels_test.go::TestMergeReasoningLevelsKeepsProviderVariants`
- `internal/model/remote_models_test.go::TestListRemoteModelsKeepsWideReasoningLevels`
- `internal/model/reasoning_test.go::TestOpenAIReasoningEffortPassesThroughExtendedLevels`
- `internal/model/reasoning_test.go::TestAnthropicThinkingBudgetExtendedLevels`
- `internal/model/reasoningmap_test.go`（映射预设、自适应判定、关闭档语义）
- `internal/ui/settings_model_reasoning_test.go`（chip 编辑、保存不清空档位）
- `internal/ui/model_meta_test.go::TestFillMissingModelMeta`（含刷新补回 `max`）

### 1.7 协议矩阵与推理参数映射

**协议取值**（`config.ProtocolOpenAI` / `ProtocolResponses` / `ProtocolAnthropic`）与
原版 ZCode 的 `providerApiType` 一一对应，无 Gemini、无 System One：

| 配置值 | 展示名 | 生成端点 | 目录端点 | 输出上限字段 |
| --- | --- | --- | --- | --- |
| `openai` | OpenAI 兼容 | `{base}/chat/completions` | `{base}/models` | `max_tokens` |
| `responses` | OpenAI Responses | `{base}/responses` | `{base}/models` | `max_output_tokens` |
| `anthropic` | Anthropic 原生 | `{base}/v1/messages` | `{base}/v1/models` | `max_tokens` |

Responses 与 Chat Completions 的三处硬差别（`internal/model/responses.go`）：

1. 工具定义是扁平结构 `{type,name,description,parameters}`，**没有** `function` 嵌套层；
2. 工具结果是独立的 input 项 `{type:"function_call_output", call_id, output}`，
   不是 user 消息里的 content 块；历史工具调用回放成 `{type:"function_call"}` 项；
3. system 消息就是 `input` 数组的第一条，没有独立的 `system` 字段。

**规范化的两条规则**（`config.NormalizeProtocol` / `config.EffectiveProtocol`）：

1. 非空的 `protocol` 一律按 `NormalizeProtocol` 收敛，未知值回落到 `openai`；
   一旦显式写了协议，**不再**按 URL 里的 "anthropic" 改道——用户显式选择被地址字符串
   推翻是最难排查的一类问题。
2. 空的 `protocol` 保留历史行为：URL 含 `anthropic` / `/api/anthropic` 或模型名以
   `claude-` 开头时按 Anthropic 处理，否则 Chat Completions。Claude 中转常配
   `xxx/anthropic` 却漏填 protocol，这条兜底不能删。

**推理参数映射**（`ModelSpec.ReasoningMap`，空值 = 按协议取默认）：

| 预设 | 生成字段 | 用于 |
| --- | --- | --- |
| `""`（跟随协议默认） | 按上表取 `reasoning_effort` / `reasoning.effort` / `thinking.budget` | 绝大多数情况 |
| `reasoning_effort` | `{"reasoning_effort": level}` | Chat Completions |
| `reasoning.effort` | `{"reasoning": {"effort": level}}` | Responses |
| `thinking.budget` | `{"thinking": {"type":"enabled","budget_tokens": N}}` | Anthropic 旧模型 |
| `thinking.adaptive` | `{"thinking":{"type":"adaptive"},"output_config":{"effort":level}}` | Claude 4.8+/5 系列 |
| `thinking.toggle` | `{"thinking": {"type": "enabled" 或 "disabled"}}` | 只认开关的端点 |
| `enable_thinking` | `{"enable_thinking": true 或 false}` | Qwen 系中转 |
| `none` | 不下发任何字段 | 排查 400、声明「可点但不下发」 |

规则：

1. 映射只在模型**声明了档位**时生效；空档位列表一律不发字段（见 §1.6 规则 6）。
2. 显式映射优先于模型名判定：`thinking.adaptive` 与 `thinking.budget` 各自直接给出结果。
   早期实现让 budget 分支 fallthrough 到型号判定，导致「自适应型号 + 显式选 budget」
   仍发 adaptive，用户的选择被静默吞掉。
3. **Anthropic 自适应型号**（`claude-opus-4.8` / `claude-opus-5` / Sonnet 5 /
   `claude-fable-5*` / `claude-mythos-5*`，判定见 `anthropicAdaptiveModel`）默认走
   adaptive：`thinking:{type:"adaptive",display:"summarized"}` + `output_config:{effort}`；
   档位为 `none` 时发 `thinking:{type:"disabled"}`（不能只是省略 effort，否则模型仍按
   默认强度思考）。
4. 映射参与 `ModelFingerprint`：改映射必须触发客户端重建，否则请求体形态不会变。

**协议探测**（`internal/model/protocol_probe.go`）：

按 `openai → responses → anthropic` 串行探测，取第一个命中的：

- 2xx → 命中；
- **400 / 422 → 也算命中**（路径对了，只是探测请求体的模型名/参数不被接受）；
- 404 / 405 / 501 → 端点不存在，换下一个；
- 401 / 403 → 端点存在但 Key 不对：**不算命中**，但原因里必须点名「鉴权失败」，
  否则用户看到「三种协议都不通」会以为地址错了。

命中后**不自动改写** `protocol`：界面给出「检测到 X，是否切换？」的确认条，用户点
「切换」才改。探测是启发式的（400 也算命中），自动改写会在错判时破坏原本可用的配置。

### 1.8 逐模型连接测试

测试入口在每个模型行的闪电图标上，底栏**没有**「测试连接」。

| 状态 | 图标 | 含义 |
| --- | --- | --- |
| 未测 | `Zap`（灰） | 还没点过 |
| 测中 | `LoaderCircle` | 正在请求 |
| 成功 | `CheckCircle`（绿） | `title` 带耗时与回复片段 |
| 失败 | `XCircle`（红） | `title` 带耗时与错误原因 |

- 状态按 `providerID + "/" + modelID` 存进 `SettingsDraft.TestingModels` /
  `ModelTestResults`（map 而非单布尔：多行可同时测，单布尔会让「A 测完」把
  「B 还在测」一起清掉）。
- 失败**不弹 toast**：一行一个按钮时失败会很频繁，toast 会刷屏；原因只进 tooltip。
- 无 API Key 且非本地地址时直接拒绝测试——`NewProvider` 此时会退回本地引导实现
  （不发网络请求），测下去会假成功。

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
| `codeThemeLight` / `codeThemeDark` | `lobe` / `github-light` / `github-dark` | `lobe` |
| `themeLight` / `themeDark` | 主题 id（`lobe` 或主题文件名） | `lobe` |

`Normalize()` 在 `LoadConfig` 与 `SaveConfig` 各执行一次：空值回落默认、越界收敛、
未知枚举回落到安全值。

### 3.2 版式（对齐原版 ZCode）

```
外观（24px 粗体）
说明（13px 次要色）
界面设置（15px 粗体）
说明（13px 次要色）
┌ 圆角卡片（10px / 1px 边框 / BgElevated）──────────────────┐
│ 界面主题      选择浅色、深色或跟随系统主题。         [下拉 180px] │
│ ──────────────────────────────────────────────────── │
│ 界面缩放      按比例缩放整个应用。                    [− 100% +] │
└──────────────────────────────────────────────────────┘
浅色主题 → 卡片（网格缩略图：Lobe 浅色 / Catppuccin Latte / 用户主题）
            + 新建主题 / 打开主题文件夹 / 重新加载 + 主题目录路径
深色主题 → 同上（Lobe 深色 / Catppuccin Mocha / Macchiato / Frappé / 用户主题）
代码设置 → 卡片（浅/深代码主题 / 代码字号）
文字 → 卡片（会话正文字号）
代码预览 → 并排两张卡片：卡头（标题 + 主题名 + 状态标签）+ 代码面板
```

- 字号层级：页面标题 24/粗体，分组标题 15/粗体，卡片条目 13/常规，说明 12/次要色；
- 行高 58px、行内边距 12/16，标题与说明左对齐、控件右对齐；
- 行间分隔线用 `FillSecondary`（`BorderSecondary` 在深色下几乎不可见）；
- 组间距 18px；预览卡代码面板 1px 边框 + 8px 圆角，去掉语言头与复制按钮；
- 卡片条目 13px 常规字重，粗体只留给页面标题和分组标题；
- 不提供「显示行号」：会话 Markdown 与右侧面板渲染器目前都没有 gutter。
- 不提供「长行换行」设置：代码统一横向滚动，避免换行破坏缩进与列对齐。

### 3.3 生效时机（即时生效与自动持久化）

- 主题、缩放、字号、代码主题在用户点击控件后下一帧立即生效；
- 变更通过 `SaveAppearance` 自动原子写盘（`~/.cofellow/config.json` → `appearance`）并同步至 `app.Appearance`；
- 用户点击「返回工作区」或按 Esc 关闭设置面板，修改后的外观直接保留，无需跳转至模型设置页手动保存。

### 3.4 生效范围（只做真实生效的开关）

| 设置 | 生效位置 |
| --- | --- |
| 主题模式 | 每帧 `ChatApp.applyTheme` → `c.SetTheme`（system 时 `theme.Apply`） |
| 界面缩放 | 每帧 `c.SetZoom(uiScale)`：整窗内容（文字、图标、间距、布局）一起缩放，覆盖所有页面 |
| 会话正文字号 | 会话 Markdown `mmd.Theme.FontSize` |
| 代码字号 | `mmd.Theme.CodeSize = codeFontSize / chatFontSize`；右侧面板 `code.HighlighterProps.FontSize` |
| 长行换行 | 固定关闭：会话 `mmd.Options.WrapCode=false`；右侧面板 `code.HighlighterProps.Wrap=false` |
| 代码主题 | 会话 `mmd.Theme.CodeColors`：`github-light`/`github-dark` 用 `editor.DefaultTheme`，`lobe` 用 `code.Theme(tokens)` |
| 界面主题 | 每帧 `applyTheme` 取 `themeLight`/`themeDark` 对应主题的 `theme.Tokens`，交给 `c.SetTheme`；分享出图（`internal/share`）复用同一份 `ui.Theme` |
| 显示行号 | **不提供，也不保留配置字段**：MyGo 的默认代码块没有 gutter；未来要做需同时改会话与右侧面板渲染器 |

### 3.4.1 底栏与反馈

- 底栏固定布局：右对齐「取消 / 保存并生效」；按钮位置不随提示变化。
- 保存结果统一走 Toast（`ui/toast.go` → `feedback.ToastHost`，顶部居中），
  不再在按钮左侧插入文字。
- 逐模型测试结果**不进 Toast**：失败频繁时会把屏幕刷满，结果只在该行 tooltip（§1.8）。
- 未配置 API Key 时点测试直接提示，不再落到本地引导实现造成「假成功」。

### 3.4.2 设置页反馈层级

设置页不再各写一套提示皮肤，统一按以下四类选择：

| 场景 | 组件 | 规则 |
| --- | --- | --- |
| 一次性操作结果（保存、复制、恢复、导入完成） | Toast | 不挤动页面布局；失败用 `ToastError`，成功用 `ToastSuccess`，需要提醒但未失败用 `ToastWarning` |
| 表单校验 / 需要停留的错误（模型、MCP、钩子、导入检测、读取失败） | `feedback.Alert`（Soft） | 语义底色 + 图标 + 可选中详情；禁止再手写 `ErrorFill` / `ErrorBorder` 错误条 |
| 破坏性二次确认（移除项目、永久删除归档、删除 MCP / 钩子） | `appConfirm` | 内部固定使用 `appModal`，统一遮罩、圆角、阴影、间距和危险按钮；禁止直接拼 `ui.DialogBase` |
| 页面读取失败且可重试 | `feedback.Alert` + 重试按钮 | 错误本身留在页面内，重试动作不伪装成 Toast |

`ChatApp.StatusMessage` 只作为内部状态/测试断言，不再作为用户可见提示的唯一出口；
设置页新增反馈必须走上表组件。

### 3.5 验收

- `internal/ui/settings_appearance_test.go`：主题模式覆盖窗口外观、分区渲染出真实控件、
  保存后内存与磁盘一致。
- `internal/config/appearance_test.go`：Normalize 规则与读写往返。
- `internal/ui/settings_theme_test.go`：主题目录分组与回落、选主题即换肤、新建主题落盘可回读、
  外观页与 Mocha 整窗快照。
- `pkg/themepalette/themepalette_test.go`：内置主题编译、角色映射、填充阶梯、坏文件报错。
- `internal/ui/settings_snapshot_test.go`：模型详情 / 添加供应商 / 模型弹窗三张快照人工核对。
- `internal/ui/settings_projects_test.go`、`settings_archives_test.go`：删除确认仍可从统一
  `appConfirm` 完成，取消不改变数据、确认后落盘。

### 3.6 渲染栈

会话正文已从 Lobe Markdown 切换到 MyGo Markdown（`ui/markdown_render.go`）：
`Stream` 负责流式逐字 Reveal，`View` 负责完成态；代码高亮主题与换行由 `Options` 直接控制。
外侧面板的代码预览仍用 Lobe `code.Highlighter`（跟随 Lobe token，不支持自定义主题）。

### 3.7 界面主题与主题文件

界面主题与代码高亮主题同构：**浅色一组、深色一组**，跟随系统时按当前明暗取对应那一份，
点选即生效并自动保存。与代码主题的区别是它换的是整套 `theme.Tokens`（188 个颜色字段），
而不是只换代码块的高亮色。

落点与链路：

| 层 | 实现 |
| --- | --- |
| 声明与编译 | `pkg/themepalette`：`palette`（具名色）→ `roles`（语义槽）→ `tokens`（任意字段覆盖）三级编译，基于 Lobe 明/暗基底派生；尺寸令牌永远沿用基底 |
| 主题目录 | 内置：`pkg/themepalette/themes/*.json`（`go:embed`）；用户：`~/.cofellow/themes/*.json` |
| 目录与缓存 | `internal/ui/settings_theme.go` 的 `themeCatalog`：按主题 id 缓存 `*theme.Config`（lobe-mygo 会把每份 Config 记在全局表里，不能每帧新建）；令牌完全相同的主题复用旧 Config |
| 生效 | `applyTheme` → `c.SetTheme(cfg.Theme(dark))`；`TokensOf(c)` 全窗口跟随，代码高亮（`lobe` 预设）与分享图一起变色 |

内置主题（深色 12 / 浅色 8，外加两套 Lobe 默认）：

| 组 | 主题 id |
| --- | --- |
| 浅色 | `catppuccin-latte`、`dracula-alucard`、`gruvbox-light`、`one-light`、`rose-pine-dawn`、`tokyonight-day`、`everforest-light`、`kanagawa-lotus` |
| 深色 | `catppuccin-mocha` / `-macchiato` / `-frappe`、`dracula`、`nord`、`gruvbox-dark`、`one-dark`、`rose-pine`、`rose-pine-moon`、`tokyonight-night`、`everforest-dark`、`kanagawa-wave` |

调色板取自各上游开源项目（Catppuccin / Dracula / Nord / Gruvbox / One Dark & Light /
Rosé Pine / Tokyo Night / Everforest / Kanagawa），
来源、作者与许可证见 [`pkg/themepalette/themes/NOTICE.md`](../../pkg/themepalette/themes/NOTICE.md)；
新增主题按同一张表补充声明。

**对比度校准**：上游的注释色常常只适合代码块（Nord 的 nord3 在 nord0 上只有 1.7:1），
直接当界面文字会看不清。适配时允许在主题 JSON 的 `tokens` 里换槽或改用推导值，
`pkg/themepalette` 的测试会强制校验：正文对背景 ≥ 4.5:1（WCAG AA），次要/提示文字 ≥ 3:1。

主题文件格式（未知字段 / 未知 role / 未知 token 一律报错）：

```json
{
  "id": "catppuccin-mocha",
  "name": "Catppuccin Mocha",
  "appearance": "dark",
  "order": 1,
  "palette": { "base": "#1e1e2e", "text": "#cdd6f4", "mauve": "#cba6f7" },
  "roles": { "bgLayout": "base", "text": "text", "primary": "mauve" },
  "tokens": { "TextLightSolid": "#11111b" }
}
```

- `roles` 支持的中性槽：`bgLayout / bgBase / bgContainer / bgContainerSecondary / bgElevated /
  bgSpotlight / text / textSecondary / textTertiary / textQuaternary / border / borderSecondary /
  borderDisabled / fill / fillSecondary / fillTertiary / fillQuaternary`；
- 语义色族：`primary / primaryForeground / success / warning / error / info / link`（每族自动派生
  Hover/Active/Text/Bg/Border/Fill 全系列）；预设色族锚点：`blue / purple / cyan / green / orange /
  gold / yellow / lime / red / magenta / geekblue / volcano / gray`；
- 只给 `text` 时次级文字按「越次要越靠近背景」推导，避免残留 Lobe 灰；
- `tokens` 是逃生口，键必须存在（见 `themepalette.ColorTokenNames()`）。

「新建主题」以当前选中的主题为模板，在主题目录生成 `<id>.json`（id 自动去重，名称「我的主题」），
写盘后立即选中并打开目录。主题文件改动后点「重新加载」即可生效，无需重启。

**已知缺口**（换肤不会跟着变，后续补齐）：
Web/手机端仍只有 `shared/theme.ts` 的两套配色；终端 16 色 ANSI 调色板仍是 xterm 常量
（`internal/ui/terminal_view.go`）；暂不支持导入 VS Code 配色主题。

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

### 5.2 初始状态：没有出厂项目种子

**规则**：项目清单只由用户行为产生。首次启动（`projects.json` 不存在）、用户删掉
`~/.cofellow`、以及清单为空，三种情况都必须得到**空列表**，不得回填任何默认项目。

**根因记录**：旧实现 `LoadProjects()` 在文件缺失或 `len(Projects) == 0` 时返回
`DefaultProjects()`，而后者硬编码了开发者本机 9 个绝对路径（该函数与默认值均已删除）。
后果是用户既看不到空白初始状态，也无法把项目清空——删光后重启会被判定为「未初始化」
再次播种。该类路径属于开发者环境，不属于产品默认值。

**损坏文件处理**：`projects.json` 解析失败时同样按空列表处理，但**保留原文件**，
不静默改写为其他内容，交由用户判断。

### 5.3 交互规则

1. **移除语义**：只从侧栏、项目选择器和设置页移除项目；所属会话改为「未归类」并回到任务区；
   不删除会话、记忆、归档数据或磁盘文件。设置页导语必须写明这一点。
2. **选择**：行首复选框与整行点击等价；表头复选框只作用于当前搜索命中的可见项目，支持全选 / 半选 / 取消。
3. **确认**：点击「移除 N 个项目」先弹确认框，列出将被移除的项目名；确认后才写盘。
4. **当前上下文**：被移除项目若是当前草稿或打开会话的归属，内存中的 `DraftProjectID` /
   `CurrentSession.ProjectID` 必须同步清空，防止下一条消息把旧 `ProjectID` 写回会话文件。
5. **不做「疑似不再使用」推荐**：本期不计算 90 天未使用建议，也不提供「复核」入口。

### 5.4 验收

- `internal/ui/settings_projects_test.go::TestProjectManagementSelectionAndRemoval`：
  勾选项目 → 出现选择栏 → 确认移除 → 项目从清单消失、会话退回未归类、磁盘文件仍在。
- `internal/ui/settings_projects_test.go::TestProjectManagementSearchAndStats`：
  搜索按名称/路径过滤；会话数与最近活动来自未归档会话。
- `internal/ui/settings_projects_test.go::TestProjectManagementRendersControls`：
  设置页渲染出搜索框、全选、项目行与移除入口。
- `internal/ui/projects_state_test.go::TestProjectsStartEmptyWithoutSeed`：全新配置项目区为空。
- `internal/ui/projects_state_test.go::TestProjectsStayEmptyAfterRemovingAll`：清空后重启仍为空。
- `internal/ui/projects_state_test.go::TestLoadProjectsIgnoresCorruptFile`：损坏文件不播种、不删除。

### 5.5 项目级执行偏好（模型 + 档位继承）

**规则**：项目实体（`ProjectItem.Execution`）记录该项目的模型与执行档位。在该项目下
新建任务时继承这些值；不同项目互不影响；未归类任务沿用全局 `selection` /
`permission.mode`。

| 事实 | 所有者 | 说明 |
| --- | --- | --- |
| 项目执行偏好 | `ProjectItem.Execution` → `projects.json` 的 `execution` 段 | `ProviderID` / `ModelID` / `ReasoningLevel` / `PermissionMode` |
| 写入时机 | `rememberProjectExecutionLocked` | 项目内切模型（`ApplyModelSelection`）或切档位（`selectPermissionMode`）时记录 |
| 读取时机 | `applyProjectExecutionLocked` | `enterDraft` 进入项目草稿时投影到界面与运行时 |
| 全局回落 | `config.selection` / `permission.mode` | 项目没有 `execution` 段或未归类任务时使用 |

**设计取舍**：
- 不挂在会话上：会话是历史记录，档位/模型属于「这个项目怎么干活」的偏好，
  按会话存会让用户每开一个新任务都要重选一遍。
- 不挂在全局配置上：全局一份会让 A 项目的选择污染 B 项目。
- 继承来的模型若已在设置页被关闭或删除，跳过继承、保留当前选择（不写入失效值）。
- 锁内只收集宿主回调、解锁后再派发，避免宿主反向加锁造成死锁。

**验收**：
- `internal/ui/project_execution_test.go::TestNewTaskInProjectInheritsPermissionMode`
- `internal/ui/project_execution_test.go::TestUngroupedTaskKeepsGlobalExecution`
- `internal/ui/project_execution_test.go::TestProjectExecutionPersists`

### 5.6 模型选择的作用域与生效边界

模型选择有三层，优先级从高到低：**会话记忆 > 项目偏好 > 全局默认**。

| 事实 | 所有者 | 写入时机 |
| --- | --- | --- |
| 全局默认模型 | `config.Selection` → `config.json` | 设置页「保存并生效」、草稿态切换模型、Web `POST /api/models` |
| 会话模型 | `Session.ProviderID / ModelID / ReasoningLevel` | 设置页保存时同步当前会话、会话内切换模型、Web `POST /api/sessions/{id}/model` |
| 项目偏好 | `ProjectItem.Execution` | 只在草稿态切换模型/档位时记录，供该项目新建任务继承 |

规则：

1. **设置页保存是全局默认 + 当前会话的显式修改**。保存后当前会话必须记录新的
   `ProviderID / ModelID / ReasoningLevel` 并落盘，否则下一轮
   `prepareRunner` 会按会话旧值把 Runner 切回去（表现为「显示已切换，实际仍用旧模型」）。
2. **设置页保存不批量改写其他会话**。其他会话保留各自的模型记忆；只有从未指定
   模型的旧会话才在下一轮按「项目偏好 → 全局默认」兜底。`Runtime.UpdateModelConfig`
   因此只更新主循环、子代理默认客户端、记忆/摘要客户端，不调用
   `syncSessionRunners` 覆盖会话 Runner。
3. **项目偏好跟随当前上下文的显式选择**。在项目会话中通过设置页保存模型时，
   同时更新该项目偏好，保证项目内新任务继承同一个默认值；未归类任务不写项目偏好。
4. **模型参数变化也要重建客户端**。会话 Runner 的热更新判定不能只看
   `(ProviderID, ModelID)`：同一模型改了 BaseURL / APIKey / Protocol /
   上下文窗口 / 输出上限 / 思考档位时，都必须用新配置重建客户端。
5. **选择边界要自洽**。切换模型或保存模型弹窗后，`ReasoningLevel` 不在新模型
   声明列表内时回落到该模型最高档；点击设置页供应商导航只切换浏览对象，
   不改变当前生效的模型选择。

验收：

- `internal/ui/settings_model_effect_test.go::TestSaveSettingsKeepsCurrentSessionOnNewModel`
- `internal/ui/settings_model_effect_test.go::TestSavedModelSurvivesNextPrepareRunner`
- `internal/ui/settings_model_effect_test.go::TestApplyModelSelectionDoesNotRewriteOtherSessions`
- `internal/ui/settings_model_effect_test.go::TestPrepareRunnerRebuildsOnReasoningOnlyChange`
- `internal/ui/settings_model_effect_test.go::TestSaveSettingsUpdatesProjectExecution`
- `internal/ui/settings_model_effect_test.go::TestModelDialogNumberStepperPersists`
- `internal/ui/settings_model_effect_test.go::TestSettingsRailDoesNotChangeActiveSelection`
- `internal/ui/settings_model_effect_test.go::TestCommitModelDialogClampsReasoningLevel`
- `internal/agent/runner_sync_test.go::TestUpdateModelConfigLeavesSessionRunnersAlone`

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
6. **状态反馈**：恢复/删除后用 Toast（中文）提示结果，列表在下一帧刷新；
   `StatusMessage` 仅保留给内部状态/测试，不再作为用户可见反馈。

### 6.4 验收

- `internal/ui/settings_archives_test.go::TestArchiveManagementRendersGroups`：
  归档页渲染搜索、分组、会话数；折叠时只显示组标题，展开后显示会话行。
- `internal/ui/settings_archives_test.go::TestArchiveManagementRestoreAndDelete`：
  恢复单个会话后 `archived=false`；删除需确认，确认后会话文件消失。
- `internal/ui/settings_archives_test.go::TestArchiveManagementDeleteAll`：
  全部删除会清空归档列表，并保留未归档会话。

### 6.5 Worktrees（设置 → Worktrees）

- 页面只读管理本机受管 worktree（`~/.cofellow/worktrees/<项目哈希>/<bucket>/<repo>`），
  数据来自 `worktree.ScanManaged`；列表与项目右键的 Worktrees… 弹窗共用同一份缓存。
- 归属项目优先级：使用它的任务的 `project_id` → 源仓库与项目路径匹配 → 「未关联项目」。
- 删除允许有任务使用：任务保留但变为只读。目录缺失、删除未完成、源仓库不存在、
  有未提交改动各有独立确认文案；删除是异步的，完成后重新扫描。
- 验收：`internal/worktree/managed_scan_test.go`（设备级扫描、目录缺失、
  源仓库不存在、删除未完成）与 `internal/ui/worktree_view_test.go`
  （分组、任务计数、归属推导、删除文案、设置页首屏）。

## 5. 持久化审计（设置页每个可改项是否落盘）

| 分区 | 可改项 | 是否写盘 | 位置 |
| --- | --- | --- | --- |
| 模型设置 | 供应商（增删/启停/名称/BaseURL/协议/Key）、模型（增删/启停/参数）、选择 | ✅ | `~/.cofellow/config.json` → `providers` / `selection` / `model` |
| 外观 | 主题、界面缩放、会话字号、代码字号、代码主题 | ✅ | `~/.cofellow/config.json` → `appearance` |
| 个性化 | 用户自定义指令（显式保存） | ✅ | `~/.cofellow/AGENTS.md`（0600 原子写入，注入新会话与子智能体） |
| 常规 | 工作区 | —（改为只读展示，跟随任务/项目） | 会话记录 `workspacePath` |
| 常规 | 数据目录/配置文件/会话目录 | 只读展示 | `~/.cofellow/` |
| 执行档位 | 权限模式（Composer 胶囊与设置页共用） | ✅（切换即写盘并回调运行时） | `~/.cofellow/config.json` → `permission.mode` |
| 记忆 | 记忆总开关 | ✅（点击即写盘） | `~/.cofellow/config.json` → `memory.enabled` |
| 记忆 | 项目/文件浏览 | 只读展示 | `~/.cofellow/memories/projects/<hash>/memory/` |
| 技能 / 使用统计 | 只读，无编辑项 | — | 使用统计的数据来源另见 [usage-stats-spec.md](usage-stats-spec.md) |

聊天数据：每轮结束由 `SessionStore.SaveSession` 原子写入
`~/.cofellow/sessions/<session-id>.json`（用户消息、助手回复、工具调用与结果）。
逐轮 token 用量由 `SessionStore.RecordTurnUsage` 追加到同一文件的 `turnUsages`，
统计页的聚合口径与验收见 [usage-stats-spec.md](usage-stats-spec.md)。
启动时 `NewChatApp` 默认进入空页面草稿态（新任务），不自动恢复上次打开的历史会话，用户可通过左侧任务列表按需切换。

供应商与模型在 `EnsureProviders` 中按 ID 去重并合并元数据（历史迁移曾产生重复的
`deepseek-reasoner`）。

## 7. 执行档位（权限模式）与计划模式

> 2026-11-19 修订：**计划模式与执行档位是两个独立事实**。此前把 `plan` 当作四选一档位
> 之一，导致「批准方案后仍不能写文件」——`ApprovePlan` 只改 `plan.Controller` 的状态，
> 而权限服务的 `mode` 仍是 `plan`，`permission.Check` 里的 `mode == ModePlan` 闸门继续
> 拒绝所有非只读工具。拆分后 `plan` 只控制闸门，权限档位独立决定允许/询问/拒绝。

### 7.1 数据与状态所有者

| 事实 | 所有者 | 说明 |
| --- | --- | --- |
| 权限档位 | `config.AppConfig.Permission.Mode`（`permission.mode`） | 唯一事实来源；取值 `build` / `guarded` / `yolo` / `edit`（历史值）。**不含 plan** |
| 计划模式开关 | `config.AppConfig.Permission.PlanEnabled`（`permission.planEnabled`） | 唯一事实来源；布尔值，可与任意权限档位并存 |
| 界面投影（档位） | `ChatApp.PermissionMode` | 启动时 `syncPermissionModeFromConfig` 读盘，切换时由 `selectPermissionMode` 写盘后更新 |
| 界面投影（计划） | `ChatApp.PlanEnabled` | 同上，由 `syncPermissionModeFromConfig` 读盘、`setPlanEnabled` 写盘后更新 |
| 计划模式运行态 | `plan.Controller`（会话级） | `PlanEnabled` 为真时进入；关闭或切会话时退出；批准后退出闸门但保留会话记录 |
| 闲时任务档位 | `ChatApp.NewOffPeakPermissionMode`（弹窗草稿） | 与全局档位分开，弹窗内试选不改当前会话策略 |
| 项目级偏好 | `ProjectItem.Execution`（`projects.json`） | 同时记录 `PermissionMode` 与 `PlanEnabled` |

### 7.2 规则

1. **默认值**：`config.DefaultPermissionMode = build`（变更前确认），
   `config.DefaultPlanEnabled = true`。组合后的首次体验等价于旧版的「plan」默认值：
   首轮只读、先出计划；但因为两者独立，**批准方案后基础档位 `build` 立即生效，
   写文件走「变更前确认」的 Ask 分支，而不是被闸门直接拒绝**。
2. **回落与迁移**：配置缺字段或非法值 → 档位回落 `build`，`PlanEnabled` 缺字段回落 `true`。
   旧配置里 `permission.mode == "plan"` 的迁移：读盘时把 `Mode` 改成 `build`、
   `PlanEnabled` 置 `true`，保证升级用户语义不变（首轮仍只读、仍先出计划）。
3. **切换顺序固定**：写盘 → 更新界面字段 → 回调宿主。
   - 档位：`OnPermissionModeChanged(mode)`
   - 计划开关：`OnPlanEnabledChanged(enabled)`

   两个回调分离，禁止用档位回调兼职计划开关（旧实现混在一起的根源）。
4. **Plan 闸门只由 `plan.Controller` 的运行态驱动**（`IsInPlanMode()`：制定中或待审中）。
   **不读权限档位，也不读 `permission.planEnabled`**。
   - 不读档位：这是「批准后能写」成立的前提。
   - 不读 `planEnabled`：它是「下一个任务是否从计划开始」的意图。若闸门也读它，
     用户在本会话内批准方案后闸门会重新关上，永远无法继续执行。

   任务开始时（新建任务 / 进入草稿）由 UI 按 `planEnabled` 决定是否 `EnterPlanMode`；
   进入后闸门生效，批准后控制器离开计划态、闸门随之失效。
5. **批准后的行为**：`ApprovePlan` 把方案转成会话级工具授权（`GrantTools`），
   `plan.Controller` 离开制定/待审态，计划闸门随即失效；此后工具按**基础档位**判定
   （`build` → Ask，`guarded` → 危险才 Ask，`yolo` → 直接放行）。
   批准不修改 `permission.mode`，也不修改 `planEnabled`（后者是用户对下一次任务的意图）。
6. **档位与计划都是配置事实，不是会话事实**：切换会话只重置 `plan.Controller` 的会话态，
   不重置 `permission.mode` 与 `permission.planEnabled`。
7. **展示名单一来源**：Composer 模式面板、闲时任务弹窗、设置页统一取自
   `availableModes`（`internal/ui/composer.go`）与 `modeOptionOf`。
   计划项不再出现在权限单选里，改为面板首行的独立勾选项。
8. **闲时任务档位隔离**：弹窗里选择档位只改 `NewOffPeakPermissionMode`，不入库全局档位。
   闲时任务**不继承 `planEnabled`**：无人值守没有审批方，计划闸门会让任务必然失败。
   弹窗里可选择是否带计划模式，默认关闭。

### 7.3 验收

- `internal/config/permission_config_test.go::TestDefaultPermissionMode`：默认档位为 build。
- `internal/config/permission_config_test.go::TestLegacyPlanModeMigrates`：
  `mode=plan` 的旧配置读盘后变成 `build` + `planEnabled=true`。
- `internal/core/permission/permission_test.go::TestPlanGateIgnoresPermissionMode`：
  `PlanEnabled=true` 时写文件被拒绝；关闭后同一调用按基础档位判定。
- `internal/core/plan/controller_test.go::TestApproveOpensGate`：
  进入计划 → 提交方案 → 批准 → 写工具不再被闸门拒绝。
- `internal/ui/plan_mode_test.go::TestPlanEnabledAndModeAreIndependent`：
  切档位不改 `PlanEnabled`；关计划不改档位；两者分别写盘、分别回调。
- `internal/ui/plan_mode_test.go::TestSessionSwitchResetsPlanState`：
  切会话清掉计划运行态，但 `permission.mode` 与 `permission.planEnabled` 保持不变。

## 8. 记忆设置（设置 → 记忆）

### 8.1 数据与状态所有者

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
- **名称映射**：记忆目录名只有哈希、不含路径，所以要自己找映射。四个来源按证据强度
  依次覆盖（`ChatApp.newMemoryWorkspaceResolver`）：
  1. `ChatApp.Projects` 的项目路径 —— 最权威，名称与「在文件管理器中打开」的目标都可信；
  2. 会话工作区路径（`SessionStore.ListSessions()`）—— 覆盖独立任务目录与导入会话；
     内部工作区显示成「独立任务 · YYYY-MM-DD HH:MM」，不摆 `task-20261121-094558`；
  3. ZCode 源记忆目录名 `<slug>-<hash>`（`zcode.ProjectNamesByHash`）—— 只给名称；
  4. `imports/zcode.json` 的导入记录键 `<slug>-<hash>/<文件名>` —— 只给名称。
  四层都匹配不到的目录才显示「未关联项目 · <8 位短哈希>」。
- **排序**：项目按最近更新时间倒序；文件按 mtime 倒序，同一时间按文件名稳定排序。
  `MEMORY.md` 是索引，不计入条目、不在列表出现。
- **浏览控件**：项目选择器、文件名/描述搜索（大小写不敏感）、真实「刷新」
  （重新扫描并更新快照；列表不是每帧读盘）。
- **项目选择器**：用 `ui.PopoverBase` 自建弹层，不用 `field.Select`。后者只给弹层设了
  `MaxHeight` 而没有滚动容器，选项一多就整片溢出面板（36 个项目时 21 个落到窗口外，
  盖住下方「存储位置」）。现弹层：宽度上限 320、滚动区高度上限 260、内置项目搜索框；
  折叠在外的选项靠滚轮可达。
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
  目录扫描映射项目名、搜索过滤、相对时间格式、分区渲染与快照；
  `TestMemoryCatalogResolvesImportedNames` 锁定四层名称解析（源记忆目录名 + 导入记录）；
  `TestMemoryWorkspaceNameFromPath` 锁定独立任务的展示名；
  `TestMemoryWorkspacePickerStaysInsideWindow` 锁定选择弹层不溢出、可滚动、带搜索。

## 9. 个性化（设置 → 个性化）

> 对齐原版 `docs/ui/settings-personalization.md` 的产品规则，落点改为 Go 版数据目录。

### 9.1 单一事实源

| 项 | 值 |
| --- | --- |
| 文件 | `{AppHome}/AGENTS.md`，默认 `~/.cofellow/AGENTS.md`；`COFELLOW_HOME` 或测试用 `SetCustomAppHome` 可重定向 |
| 作用域 | 用户级默认指令：注入之后新建会话的系统提示词，并在子智能体 Spawn 时追加到其系统消息；与项目/工作区无关 |
| 上限 | 100 KiB（UTF-8 字节数），与原版 `USER_INSTRUCTIONS_MAX_BYTES` 及 CLI adapter 的 `DEFAULT_MAX_BYTES` 一致 |
| 权限 | 目录按需创建；文件原子写入，固定 `0600` |

- 不读写 `~/.zcode/AGENTS.md`：Go 版配置、会话与记忆都与 Electron 版隔离，两个应用互不覆盖对方的用户指令。
- 文件缺失或内容为空等价于未配置，不报错。
- 文件被外部工具改成超过 100 KiB 时，读取侧在 100 KiB 处的合法 UTF-8 边界截断，并追加
  `[File truncated: AGENTS.md]`；UI 的保存上限仍会阻止从界面写入超限内容。

### 9.2 状态所有权

| 事实 | 所有者 | 说明 |
| --- | --- | --- |
| 已保存内容 | `{AppHome}/AGENTS.md` | 唯一事实源；`config.LoadUserInstructions` / `config.SaveUserInstructions` 是唯一读写入口 |
| 基线 / 草稿 / 读取失败 / 保存位置 | `ChatApp.Personalization` | UI 临时状态，不写 config.json |
| 进入分区时是否重读 | `ChatApp.personalizationReload` | 打开设置或点击「个性化」导航时置位，渲染完一帧后复位，避免每帧读盘 |

- 草稿归 `ChatApp` 而不是 `SettingsDraft`：切换分区、关闭再打开设置都不丢未保存内容。
- 重新读文件时的冲突规则与原版一致：**草稿有未保存修改且文件内容仍等于基线** → 保留草稿；
  否则文件优先（外部修改覆盖旧草稿）。
- 读取失败不能当成空文件：显示失败文案 + 「重试」，编辑器禁用；基线缺失时任何保存都不可信。
- 保存是 UI 线程上的同步短文件写入；失败时保留草稿并 toast，成功后才更新基线。

### 9.3 交互

- 侧栏「Agent 能力」组第一项，图标 `User`，点击直接进入编辑器（无二级页、无卡片）。
- 版式：说明文字 → 编辑器直接铺在页面背景上 → 左「超限提示 / 空位」右「x KB / 100 KB」→ 保存 / 取消 / 未保存提示。
- 编辑器使用 `ui.TextArea`（多行、可纵向滚动），读取成功前禁用；不用等宽字体。
- 保存按钮：仅 `dirty && !overLimit` 可用，`action.Primary`；取消按钮：仅 `dirty` 可用，丢弃修改恢复基线。
- `Ctrl+S` / `Cmd+S` 与保存按钮等价；不可保存时也吞掉按键，不产生其它副作用。
- 保存成功后 toast「已保存」，并回调 `OnUserInstructionsChanged`，由宿主热更新 TurnLoop 系统提示词
  与子智能体管理器的指令快照；已存在的会话历史里保留旧 system prompt，
  因此生效边界是**后续新建会话**（与原版「新会话生效」一致）。

### 9.4 验收

- `internal/config/user_instructions_test.go`：路径跟随 AppHome；缺失返回空；原子写入后权限 `0600`；
  超限拒绝且不改旧文件；外部超限读取截断。
- `internal/agent/user_instructions_test.go`：构造期注入；`ReloadUserInstructions` 后 TurnLoop 的
  SystemPrompt 立即包含新内容。
- `internal/core/subagent/manager_user_instructions_test.go`：子智能体提示词追加用户指令；
  清空后不残留。
- `internal/ui/settings_personalization_test.go`：载入/保存/取消/超限阻断/草稿跨分区保留；
  读取失败禁用编辑；文件外部变化时文件优先；Ctrl+S 落盘；浅色/深色正文快照。

## 10. 设置弹窗几何（自适应）

> 2026-11-20 修订：此前面板尺寸是「窗口 92% × 88%，夹在 720 与 1180 × 820 之间」，
> 于是 1920×1200 上只占中间 920×720、四周大片空背景，900×620 小窗又被 `min 720`
> 顶到只剩贴边。改为按窗口真实可用尺寸推导，并允许用户拖拽调整。

### 10.1 尺寸规则

| 项 | 规则 |
| --- | --- |
| 宽度 | `clamp(窗口宽 × 0.9, 720, 窗口宽 − 64)`；窗口足够宽时再封顶 `1600` |
| 高度 | `clamp(窗口高 × 0.9, 520, 窗口高 − 64)`；封顶 `1080` |
| 下限 | 只在窗口本身放不下时才让步：`min` 同时受 `窗口宽/高 − 64` 限制，永不超过窗口 |
| 位置 | 居中（`DialogBase` 遮罩 `Center`），四周至少留 32px 背景可见 |

**为什么保留可用留白**：设置是模态浮层，四周露出一点背景才能明确「这是浮层不是整页」；
完全铺满（100%）会让用户以为切到了另一个页面，且遮罩点击关闭的可发现性下降。

### 10.2 拖拽调整

| 手势 | 行为 |
| --- | --- |
| 拖右缘 4px 命中区 | 改宽度，夹在 `[720, 窗口宽 − 64]` |
| 拖下缘 4px 命中区 | 改高度，夹在 `[520, 窗口高 − 64]` |
| 双击把手 | 复位到默认尺寸（窗口比例推导值） |

- 拖拽只改内存中的当前尺寸，不写 `config.json`：下次打开按当次窗口重新推导，
  避免用户把 4K 上拖出的 1500px 宽带到小窗口里。
- 内容列（侧栏 208 + 内容）不随面板宽度变化而重排；只有内容列变宽/变窄。

### 10.3 状态所有者

| 事实 | 所有者 | 说明 |
| --- | --- | --- |
| 面板当前宽/高 | `ChatApp.SettingsPanelWidth` / `SettingsPanelHeight` | 0 表示按窗口推导；拖拽写入 |
| 窗口尺寸 | 每帧 `c.Size()` | 唯一来源，不做缓存 |

### 10.4 验收

- `internal/ui/settings_geometry_test.go`：
  - 窗口 900×620、1180×800、1440×900、1920×1200 各渲染一帧，断言面板宽高
    都落在 `[min, 窗口 − 64]` 且随窗口增大而增大（不是固定值）；
  - 断言面板四周与窗口边缘至少有 32px 间距；
  - 拖拽右缘后宽度变化、双击复位回推导值。

## 11. 模型设置页版式（重设计）

> 2026-11-20 修订：旧版是「标题 + 再套一层带描边面板」，详情区用 label 左 / 控件右的
> 表单行，模型行把开关放在最左、编辑删除挤在行尾，添加供应商卡片文字被挤出卡片。
> 新版按原生 ZCode 的 `ModelProviderSection` 结构重排：供应商导航自带分组标题，
> 详情区是「页头 + 分区标题 + 字段」的表单流，模型目录是独立卡片列表。

### 11.1 整体结构

```
模型设置（内容区顶部，不再有第二层面板边框）
说明文字                                    [刷新] [添加供应商]
┌ 供应商导航 224px ┬ 详情区 ────────────────────────────────┐
│ 已添加（组标题）  │ 页头：logo 名称 协议标签        [开关][⋯] │
│  Z.ai            │      状态说明一行                        │
│  Kimi            │ ─────────────────────────────────────── │
│  ...             │ 连接                                │
│                  │  接口地址 [____________________]          │
│ 内置（组标题）     │  接口协议 [下拉____________]  API 密钥 [··]│
│  DeepSeek        │ ─────────────────────────────────────── │
│  ...             │ 模型（3）                    [+ 添加模型]  │
│                  │  ┌ 卡片：开关 · ID · 元标签 · 操作 ──────┐ │
│                  │  │ ┌ 行 1 ─┐ ┌ 行 2 ─┐                  │ │
│                  │  └────────────────────────────────────┘ │
└──────────────────┴─────────────────────────────────────────┘
底栏：测试连接                          [取消] [保存并生效]
```

### 11.2 规则

1. **只有一层容器**：整个分区用 `BgLayout` 作底，导航与详情左右并列、中间一条
   `BorderSecondary` 竖线；不再出现「弹窗面板 + 分区面板」两层描边。
2. **导航分组**：已添加的供应商在上（`已添加`），未添加的内置目录在下（`内置`）；
   组标题 12px 次要色粗体，条目 32px 高、8px 圆角，选中态用 `FillSecondary` + 常规字重。
   每个条目右侧是状态点（就绪 `Success` / 未配置 `Warning` / 停用 `TextQuaternary`）。
3. **页头不重复页面标题**：面包屑已在内容区顶栏显示「设置 › 模型设置」，
   导航与详情之间不再有一条大标题；详情页头只显示当前供应商（logo 24 + 名称 15 粗体
   + 协议标签），右侧是开关与「⋯」菜单（重命名 / 移除）。
4. **字段表单流**：字段标题 12px 次要色在上，控件整行填满在下（不用「label 左 / 控件右」），
   同组字段两列并排（接口地址占满行、接口协议与 API 密钥各半行）；
   理由：窄面板里右对齐定宽控件会把长 URL 挤成一串省略号。
5. **模型目录是卡片列表**：每个模型一行卡片（`BgElevated` + 1px `BorderSecondary` +
   8 圆角 + 8px 内距），行内从左到右：开关（32px）→ ID（等宽 13px 可截断）→
   能力图标（见下）→ **测试闪电** → 操作（编辑铅笔、删除垃圾桶）。
   测试按钮的颜色随状态变化（未测灰 / 测中主色 / 成功绿 / 失败红），见 §1.8。

   **能力用图标不用文字标签**（对齐 Cherry Studio / LobeHub 的模型列表）：
   一行要同时表达上下文、输出、视觉、出图、思考、工具等多项能力，文字标签会把
   模型 ID 挤成省略号。图标 14px、20×20 命中区，悬停出 tooltip 给完整说明；
   颜色取主题色板（`Green` 视觉 / `Blue` 出图 / `Purple` 思考 / `Orange` 工具），
   中性能力（容量、嵌入、无工具）用 `TextTertiary`：

   | 能力 | 图标 | tooltip |
   | --- | --- | --- |
   | 上下文 / 输出 | `Gauge` | `上下文 1M · 输出 232K` |
   | 视觉输入 | `Eye` | `支持视觉输入` |
   | 回复内出图 | `Image` | `回复中可生成图片` |
   | 纯图片模型 | `ImagePlus` | `纯图片模型（独立图片端点）` |
   | 思考能力 | `Brain` | `思考档位：low / medium / high（来源：供应商声明）` |
   | 工具调用 | `Wrench` / `WrenchOff` | `支持工具调用` / `不支持工具调用` |
   | 嵌入模型 | `Database` | `嵌入模型（供知识库向量化）` |

   悬停反馈落在**整张卡片**上（`FillTertiary`），选中态用主色描边 + 前置勾选；
   模型 ID 不再单独用 `action.Text` 按钮——它的 hover 底色只覆盖 ID 一段，
   在整行卡片里看起来像一条内嵌的浅色条。
6. **添加供应商是整页二级视图**，与详情共用同一区域；顶部有「← 返回」，下面是
   两列卡片栅格（每卡 64px 高：logo 32 + 名称 + 协议标签 + 模型摘要），
   卡片文字允许两行截断，不允许溢出卡片。
7. **底栏固定**：模型分区才有底栏（取消 / 保存并生效）；其他分区没有底栏，
   避免出现无意义的「取消 / 保存」（那些分区都是点击即生效或只读）。
   **底栏没有「测试连接」**：测试入口在每张模型卡片上（见 §1.8），一个供应商挂
   十几个模型时底部单按钮只能测「当前选中」那一个。
8. **接口协议下拉右侧带「检测」按钮**：就地探测该地址支持哪种协议，
   命中后出一行「检测到 X，是否切换？」的确认条（不自动改写，见 §1.7）。
9. **模型弹窗的思考档位区**（勾上「支持思考档位」后展开）：

   ```
   推理等级（从低到高）              [常用档位 ▾]
   [low ✕] [medium ✕] [high ✕] [+]
   推理参数映射  [thinking.adaptive ▾]
   请求体：{"thinking":{"type":"adaptive"},"output_config":{"effort":"high"}}
   ```

   - chip 只显示档位值（等宽小字），中文展示名进 tooltip：双段写法会把六档模型
     撑成三行，chip 行失去可扫读性；
   - `+` 与 chip 同高（26）：高度不一致时 `Wrap` 会把按钮单独挤到下一行；
   - 映射下拉只用短名，JSON 结构由下方「请求体」预览行独占整行展示。

### 11.3 字号与间距

| 元素 | 规格 |
| --- | --- |
| 页面说明 | 12px 次要色 |
| 分组/字段标题 | 12px 次要色粗体 |
| 供应商名称 / 模型 ID | 13px 常规（ID 用等宽） |
| 能力图标 | 14px 图标，20×20 命中区，悬停 `FillTertiary` 底 |
| 导航条目 | 高 32、内距 0/8、圆角 6 |
| 字段行距 | 12px；卡片行距 6px；分区之间 16px |

### 11.4 验收

- `internal/ui/settings_view_test.go::TestModelSectionLayout`：
  导航同时出现「已添加」「内置」分组标题；详情页头出现供应商名与协议标签；
  模型卡片显示开关、ID 与元标签；添加供应商视图每张卡片文字高不超过两行。
- `internal/ui/settings_snapshot_test.go`：模型详情 / 添加供应商 / 模型弹窗三张快照人工核对。

## 12. 设置导航与「技能与工具」页（2026-11-24）

### 12.1 导航只保留已落地分区

设置左栏不展示“计划中”占位页。以下分区没有产品实现，已从
`SettingsNavGroups` 与 `SettingsSectionID` 中移除：

- 浏览器控制
- 远程设备
- 电脑控制
- 命令
- 数据同步

规则：新增导航项必须对应可操作或明确只读的真实页面；不得用一个
“计划中”页面承诺尚未实现的入口。后续重新引入这些能力时，同时补回
分区、页面、状态所有者与验收场景，不能只恢复导航标题。

当前导航固定为三组共 20 项：

```text
基础设置：常规 / 外观 / 模型设置 / 键盘快捷键 / 远程设备
Agent 能力：个性化 / 行为与工具 / 记忆 / 知识库 / 语音 / 子智能体 / 插件 / MCP 服务器 / 技能 / 钩子
数据与统计：使用统计 / 项目 / Worktrees / 归档管理 / 导入 ZCode 数据
```

### 12.2 页面命名与内容

本版（2026-11-28）对齐原版 ZCode：**技能页只列技能**，运行时工具清单不再出现在这里。

- 页面标题与导航标签都是「技能」。
- 已加载的 `SKILL.md` 分两组：`PluginName` 为空（用户/工作区直装）进「已安装」；
  其余按插件名分组，组标题取市场展示名（缺失时回落插件名）。归属来自
  `skills.Skill.PluginName`，由插件投影器在注册时标注。
- 顶部计数为技能总数（`技能 N`）。
- **不得**把运行时 `ToolMetadata` 渲染成任何列表：过去「内置工具」组把插件 MCP
  工具也算进去，装几个插件就有 80+ 条，既不是技能也不是用户能操作的对象。
  工具的归属与启停在「插件」与「MCP 服务器」两页。

### 12.3 插件页（设置 → 插件）

真实列表，对齐原版 `PluginsSection`：

- 动作行：`插件市场`（跳市场视图）、`从外部 Agent 导入`、`刷新`（重新读盘）。
- Scope 选择器：`本机 · 用户` / `本机 · <项目>`。用户视图写 `enabled_plugins.json`；
  项目视图写 `workspace_plugin_overrides.json`，只覆盖启停，安装/更新/卸载仍是本机级。
  项目覆盖行显示「项目覆盖」与「恢复用户默认」；所选项目不是当前运行绑定时不展示运行诊断。
- 两组：**已安装**（`EffectivePlugins` 中 `Builtin=false`）与**内置**（`Builtin=true`）；
  空组不渲染，避免「内置 0」的噪声区块。
- 每行：图标 + 展示名 + 版本 + 市场 + 描述 + 开关（用户 Scope 走 `TogglePluginEnable`，
  项目 Scope 走 `TogglePluginEnableForScope`）+ 用户插件的「卸载」+ 有新版本时的「更新」。
- 打开页面必须先 `InitPluginStore()`：旧版页面从不初始化 store，导致用户在市场
  里启用插件后回到这里仍是一片空白。
- 底部展示 `PluginDiagnostics()` 的运行诊断（缺依赖、缺必填配置、投影失败）。
  项目 Scope 下仅当选中项目就是当前运行项目时展示。

### 12.4 只读与真实开关边界

| 对象 | UI 能力 | 依据 |
| --- | --- | --- |
| 自定义技能 | 只读；可复制路径，不提供启停或删除 | 当前没有持久化的技能启停模型，也没有安全的宿主删除契约 |
| 插件 | 用户级可启停/卸载（内置只能停用）；项目级只覆盖启停 | `enabled_plugins.json` + `installed_plugins.json` + `workspace_plugin_overrides.json` |
| WebSearch | 可启停（总开关在 MCP 服务器页的「联网搜索来源」头部）且可配置来源 | 唯一已落盘的工具级偏好：`config.WebSearch` |
| WebFetch | 可切换抓取模式并逐项启停第三方来源 | `config.WebFetch`；凭证复用 `config.WebSearch` 同 ID 来源 |
| 工具加载（按需/全量） | 可切换，即时生效 | `config.Behavior.ToolLoading`（见 [tool-search-spec.md](../kernel/tool-search-spec.md)） |

禁止用包级 `map[string]bool` 假装技能或工具开关：它既不持久化，也不影响
Runtime、工具注册表或 `SkillCatalog`，刷新后会与实际能力不一致。

### 12.5 新建技能入口

「+ 新建」只在当前 `SkillCatalog` 已加载 `skill-creator` 时出现（由内置插件
`cofellow-skill-creator` 提供），点击后进入新任务草稿并预填 `/skill-creator `。
技能随插件停用或缺失时，按钮隐藏；直接调用 `OpenSkillCreator` 也必须拒绝并
给出状态提示，不能把普通文本误发给模型。

### 12.6 验收

- `internal/ui/settings_test.go::TestSettings_NavGroupsCoverAllSections`：导航共 16 项且无重复。
- `internal/ui/settings_test.go::TestSettingsNavOmitsUnimplementedSections`：
  四个占位标题不得出现在设置页。
- `internal/ui/settings_test.go::TestSettingsSectionTitleHierarchy`：页面标题「技能」、
  分组标题、条目行三级字号递增。
- `internal/ui/settings_skills_test.go::TestSettingsSkillsRendersSkillGroupsOnly`：
  技能页只有「技能 / 技能扫描目录 / 已安装」，不出现「内置工具」组或任何工具行。
- `internal/ui/settings_skills_test.go::TestSettingsSkillsReadOnlyAndPluginGrouping`：
  技能行没有假开关/删除入口；插件技能按插件名成组。
- `internal/ui/settings_skills_test.go::TestSettingsSkillsHidesNewSkillButtonWithoutCreator`：
  未加载 `skill-creator` 时不显示「+ 新建」。
- `internal/ui/settings_skills_test.go::TestSettingsSkillsOpenSkillCreator`：
  已加载 `skill-creator` 时按钮可进入草稿并预填命令。
- `internal/ui/settings_plugins_test.go`：插件页渲染真实条目、开关写
  `enabled_plugins.json`、内置插件无卸载、空组省略、工具加载两档写盘。
- `internal/ui/settings_web_search_test.go::TestSettingsMCPWebSearchMasterSwitch`：
  MCP 页的 WebSearch 总开关点击落盘；`TestSettingsSkillsHasNoWebSearchCard`：
  技能页不再渲染任何 WebSearch 配置。

### 12.7 WebSearch 来源链

`config.WebSearch` 是唯一所有者，来源模式与优先级如下：

| 模式 | 行为 |
| --- | --- |
| `auto`（默认） | 模型原生搜索 API → 直连搜索服务链 → MCP 搜索工具，任一环节报错或零结果自动继续下一个 |
| `builtin` | 只用模型供应商搜索 API（DeepSeek 官方 `POST /v1/tools/search`），不回退 |
| `provider` | 只用 `providers` 中已配置的直连服务，不调用原生接口或 MCP |
| `mcp` | 只用已注册的 MCP 搜索工具 |

直连服务默认顺序：`deepseek → tavily → brave → exa → bocha → google → searxng →
search1api → jina → firecrawl → kagi → anspire`。`tavily` 及其后与 LobeHub
`SEARCH_PROVIDERS` 一致；`deepseek` 是官方 Search API 来源，排最前因为它复用
已有的 DeepSeek Key、中文与时效性检索质量好。列表顺序即优先级，设置页通过拖动行
调整，首个「已启用且已配置」的来源显示「默认」标记。

**默认关闭**：`WebSearch.Enabled` 与全部直连来源的 `Enabled` 首次生成时均为
`false`。`Normalize` 用 `defaultsRevision` 记录一次性默认值迁移：

- 旧版没有 `providers` 段（总开关默认为开），或过渡版本全部来源全开但没有
  任何凭证：视为“从未配置”，统一收敛为总开关与来源全关，并写入 revision 1；
- 已填写 Key / Endpoint / Engine ID、改过来源模式/结果数/时间范围、配置过 MCP
  兜底或域名过滤的配置，保留用户开关与顺序，只补齐缺失来源（补入项默认关闭）；
- revision 已存在时不再迁移，用户之后主动打开始终有效。

**设置页归属**：

- WebSearch 的全部配置都在「MCP 服务器」页：总开关（`WebSearch.Enabled`）在
  「联网搜索来源」组头部，来源勾选/凭证/顺序与搜索行为在同一页。
- 「MCP 服务器 → 联网搜索来源」是凭证与优先级唯一编辑入口：列表按回退顺序展示
  12 个来源，支持拖动排序、逐项启停与展开编辑 Key / Endpoint / Engine ID。
- 搜索模式、单次最大结果数、时间范围、MCP 兜底工具与域名过滤同样归入 MCP 页的
  「搜索行为」分组。
- 技能页不承载任何 WebSearch 配置（技能页只列技能，见 §12.2）。
- 「联网搜索来源」标题右侧提供「查看 Key 获取方式」入口，打开
  `https://lobehub.com/zh/docs/self-hosting/advanced/online-search`；每个来源的
  展开编辑器也提供同一入口（DeepSeek 来源不在该文档内，端点与 Key 说明直接写在
  来源行里）。

凭证判断规则：

- DeepSeek 只需要 API Key，端点默认 `https://api.deepseek.com/v1/tools/search`；
- Tavily / Brave / Exa / Bocha 需要 API Key；
- Google PSE 需要 API Key 与 Engine ID；
- SearXNG 只需要实例地址，调用时自动补 `/search?format=json`；
- Search1API / Jina / Firecrawl / Kagi / Anspire 只需要 API Key；
- 配置字段优先，环境变量（`TAVILY_API_KEY` 等）兜底；
- `enabled=true` 且具备上述凭证才进入回退链；`enabled=false` 会保留凭证但跳过
  该来源，设置页通过启停开关或技能页勾选框控制。

`timeRange`（`anytime/day/week/month/year`）映射到各服务的时间过滤参数；
`categories` 只在服务支持时映射（Tavily topic、Exa news、SearXNG categories）；
`search_engines` 由 SearXNG 直接透传，Search1API 保持自动引擎选择。
`allowedDomains` / `blockedDomains` 在结果映射阶段统一过滤。单个来源零结果时
按 LobeHub 的顺序降参重试：先去掉 `search_engines`，再去掉全部分类/时间参数，仍为空才换下一个
来源；所有来源都成功但为空时返回空结果，只有全部报错才返回失败提示。整体始终
Fail-Open，不抛出致命错误中断轮次。设置页保存后通过 `Runtime.SetWebSearchConfig`
热更新，下一次工具调用立即生效。

### 12.7.1 WebFetch 抓取来源链

`config.WebFetch` 与 `config.WebSearch` 是两个独立配置段，关闭 WebSearch 不影响
`web_fetch`。抓取模式：

| 模式 | 行为 |
| --- | --- |
| `auto`（默认） | 先直连抓取；失败后按 `providers` 顺序回退到第三方 |
| `direct` | 只直连，不向第三方发送 URL |
| `provider` | 跳过直连，直接调用第三方抓取来源 |

第三方来源默认顺序 `deepseek → tavily`：

- `deepseek` 调用官方 `POST https://api.deepseek.com/v1/tools/fetch`，默认关闭；
- `tavily` 调用官方 `POST https://api.tavily.com/extract`，默认开启以保持旧版兜底；
- 两者都复用「联网搜索来源」中同 ID 来源的 API Key；Tavily 的
  `tavilyExtractDepth` 只作用于抓取；
- 设置页「CoFellow 联网搜索」弹窗用「搜索来源 / 网页抓取」双页签隔离两套配置；
  「网页抓取」页负责模式、开关与顺序，Key 仍在搜索来源行填写；
- 保存后通过 `Runtime.SetWebFetchConfig` 热更新，下一次工具调用立即生效。

### 12.8 MCP 传输与请求头

- 用户自建 MCP 支持 `stdio`、Streamable HTTP（`http`）与 legacy SSE（`sse`）；
  历史配置只有 `url` 且没有 `command` 时按 HTTP 处理。设置页表单提供传输类型
  三选一，HTTP/SSE 展开 URL、请求头与协议版本，stdio 展开命令、参数与环境变量。
- `headers` 必须同时进入 HTTP 的 initialize / notification / tools 请求，以及
  SSE 的 GET 长连接与 POST 消息；`timeoutMs` 与 `protocolVersion` 同样透传。
- 插件清单的远程 MCP 也支持 `headers` / `timeoutMs` / `protocolVersion`；
  `headers` 值支持 `${user_config.*}`、`${CLAUDE_PLUGIN_ROOT}` 与 `${ENV}` 展开，
  其中 `${ENV}` 从宿主环境读取，避免 HTTP MCP 因为没有子进程而拿不到环境变量。
- 设置页超时输入与「测试连接」共用 `parseMCPTimeoutMS`，保存与测试不允许出现
  两套超时解析；协议版本可选自动协商或固定版本。
- 设置页「测试连接」与运行时挂载共用 `mcp.TestOptions` / `openMCPClient`，
  不允许出现“测试通过、保存后不生效”的双解析路径。
- 单个 MCP 服务失败只跳过自身，不影响其他服务与内置工具注册。插件懒启动模式
  对显式 `http`/`sse` 类型直接连接，不因为没有 `command` 就漏掉远程工具。

### 12.9 WebSearch / MCP 回归

- `internal/config/web_search_config_test.go`：来源默认顺序（含 DeepSeek）、顺序保持、
  默认关闭、凭证判断与环境变量兜底。
- `internal/tools/builtin/web_search_providers_test.go`：来源回退、鉴权头、
  Brave 时间参数、SearXNG 自动补路径、无配置提示、零结果降参重试、
  全部来源为空与 DeepSeek / Search1API / Jina / Firecrawl / Kagi / Anspire 直连
  （DeepSeek 校验 `count` 字段与 `after:` 时间算子）。
- `internal/tools/mcp/client_test.go::TestHTTPClientCustomHeaders` /
  `TestSSEClientCustomHeaders`：请求头与协议头覆盖所有远程请求。
- `internal/agent/mcp_mount_test.go`：仅 URL/Headers 的 HTTP MCP 能被运行时挂载。
- `internal/plugin/projector_test.go::TestProjectorProjectsHTTPMCPServer`：
  插件 HTTP MCP 的 `headers` 能从 userConfig 与宿主环境展开。
- `internal/ui/settings_mcp_test.go`：传输类型、超时、协议版本与请求头字段渲染，
  保存/测试共用超时解析。
- `internal/ui/settings_web_search_test.go`：MCP 页展示全部来源与帮助入口、
  展开编辑器、真实 `Press/Move/Release` 拖动排序并落盘、总开关点击落盘；
  技能页不含 WebSearch 配置；`TestSettingsWebSearchDocsLink` 校验帮助入口
  打开 LobeHub 文档。
- `internal/ui/settings_snapshot_test.go::TestSettingsSearchVisualSnapshots`：
  用 mygo `Tester` 导出 MCP 页来源列表、展开凭证、搜索行为、技能页插件技能分组
  与常规页「工具加载」两档，作为布局与间距的视觉回归基准。

## 13. 配置文件外部改写热重载（2026-11-26）

### 13.1 需求与边界

外部工具（插件、脚本、手改）直接改写 `~/.cofellow/config.json` 后必须**立即生效**，
不需要重启应用。典型场景是 Magpie 风格的 agent 插件：它原地改写外部工具的
`baseUrl` / `apiKey` / `model`，若要求用户重启，插件就无法工作。

**不写回盘**：热重载只把盘上的配置应用到运行时，绝不 `SaveConfig`。
写回会破坏外部工具的注释、未知字段与写入时序，也违背“原地修改 + 备份原值”的契约。

### 13.2 实现：轮询 + 两级哈希

`internal/config/watch.go` 的 `ConfigWatcher` 按 800ms 轮询（可配置）：

| 层级 | 判定 | 作用 |
| --- | --- | --- |
| 第一级 | 文件字节 SHA256 是否变化 | 未变则连 JSON 解析都跳过 |
| 第二级 | 「运行时意图」哈希是否变化 | 只改了外观/快捷键等无关字段时不触发回调 |

「运行时意图」只取用户可写的源字段：`selection`、`permission`、`memory`、
`plugins`、`budget`、`webSearch`、`webFetch`、`provider`（按 id 命名的对象，含 `baseUrl` /
`apiKey` / `protocol` / `enabled` / 模型清单）。**刻意不含 `cfg.Model`**：它是
`ResolveSelection` 的派生字段，写盘前后形态可能不同（`EnsureProviders` 会补
`MaxOutputTokens` / `ReasoningLevels`），算进去会让每次自写盘都误判成外部修改。

`LoadConfig` 解析失败时**返回错误**（不再静默回落 DefaultConfig）：
外部工具分步写入时读到半截 JSON 是常态，把错误吞掉会让热重载拿一份空配置
覆盖运行中的模型/Key/权限。调用方需要容错时自行显式回落。

### 13.3 自写盘回环防护

进程内热更新路径（设置页保存 → `Runtime.UpdateModelConfig`、`SetPermissionMode`、
`SetPlanEnabled`）写盘后会调用 `Runtime.markConfigApplied` 同步监听器基线。
不这么做会出现「自写 → 监听触发 → ApplyConfig 再重建客户端」的双重热更新：
功能上不算错，但会白丢连接池，也会让子代理的流订阅重建一次。

### 13.4 `Runtime.ApplyConfig` 的 diff 策略

| 配置段 | 变化后动作 |
| --- | --- |
| 模型（指纹：BaseURL/Key/协议/窗口/思考档位） | 重建 `ModelClient`；主 TurnLoop 与「跟随全局」的会话 runner 换客户端；重建记忆召回/提炼客户端与摘要器；刷新预算与步数 |
| `permission.mode` | `Permission.SetMode` |
| `memory.enabled` | `SetMemoryEnabled` |
| `webSearch` | `SetWebSearchConfig` |
| `webFetch` | `SetWebFetchConfig` |

`ApplyConfig` 先按 `selection` 重新 `ResolveSelection`：外部工具通常只改
`providers` 与 `selection`，不碰 `model` 段，直接用 `next.Model` 会拿旧连接参数建客户端。

指纹基线用 `appliedModelFingerprint`（ApplyConfig 自己的上次结果），
不与构造期指纹比：构造期客户端按 `LoadConfig` 原样建（含 `COFELLOW_BASE_URL`
之类环境变量覆盖、不含目录元数据补齐），两者形态天然不同。

### 13.5 接线位置

| 入口 | 是否监听 | UI 投影 |
| --- | --- | --- |
| `main.go` / `cmd/app` | 是 | `chatApp.ApplyExternalConfig`（模型胶囊/外观/快捷键/档位/记忆开关） |
| `cmd/web` | 是 | 无（前端读 `/api/models`、`/api/config` 实时接口） |
| `cmd/cli` | 是 | 终端打印一行「已热加载」提示 |

### 13.6 验收

- `internal/config/watch_test.go`：外部改写触发一次回调、`MarkApplied` 抑制自写、
  只改外观不触发、半截 JSON 不触发且下一次完整写入可恢复。
- `internal/agent/apply_config_test.go`：改 Key 重建客户端、重复应用不重建、
  预算与权限档位跟随。
- `internal/agent/watch_config_e2e_test.go`：真实 `Runtime` + 直接改写文件，
  断言模型切换、`TurnLoop` 身份同步。
