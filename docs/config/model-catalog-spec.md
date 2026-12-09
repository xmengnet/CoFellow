# 模型能力目录（思考档位自动补全）

> 状态：**阶段 1–2 已实施，阶段 3（运行时刷新）未做**（2026-12-09 复核）
> 关联：[settings-spec.md](settings-spec.md)（config.json schema）、
> [../kernel/runtime-flow-spec.md](../kernel/runtime-flow-spec.md)（请求体构造）
> 适用范围：`pkg/modelcatalog`、`internal/model`、`internal/config`、`internal/ui`、`internal/webapi`、`web/src`

## 0. 结论先行

**`/models` 目录接口不提供思考能力，这不是 CoFellow 的解析漏项。**

| 供应商 | `/models` 实际返回 | 有思考信息 |
| --- | --- | --- |
| OpenAI 官方 | `id` / `created` / `owned_by` | 无 |
| Anthropic 官方 | `id` / `display_name` / `created_at` | 无 |
| 标准 OneAPI / NewAPI | `id` | 无 |
| 增强型中转（NewAPI 新版、OpenRouter） | 额外 `context_length`、`context_window`、`supported_parameters`，少数给 `reasoning_levels` | 部分 |

OpenAI 规范里没有「思考档位」字段。改造前 CoFellow 只能靠两种兜底：
内置预设写死的 `reasoningLMH` 三档（只覆盖 2025 年的十几个型号）、设置页手填 chip。
于是「获取模型列表」拿到的自定义供应商模型基本都是空档位，UI 显示
「当前模型不支持推理强度」（`internal/ui/composer.go` 的 `renderEffortSelector`）。

改造后：**内置一份 models.dev 快照 + 家族规则兜底 + 能力形态三态**，
让「没有元数据的模型」也能得到正确档位，同时不伪造能力。

三条硬约束（来自 [[cofellow-reasoning-level-implementation]] 的历史修正）：

1. **不伪造**：目录没声明、规则也不认识时，保持空档位并显示「不支持」，不编造 `low/medium/high`。
2. **不覆盖手填**：任何自动补全只填空字段，用户在设置页改过的值永远是权威。
3. **不发无效字段**：`enabled` 这类「开关值」绝不能落进 `reasoning_effort`，严格上游会直接 400。

---

## 1. 为什么用内嵌快照而不是运行时拉取

调研了五个同类 agent（`~/VSCode/pi`、OpenCode、hermes-agent、catwalk/crush、MendCode），
共识是**自带知识库**，没有一家依赖 `/models` 拿档位：

| Agent | 知识库 | 能力建模 | 缺失时 |
| --- | --- | --- | --- |
| pi | 构建期生成并提交 models.dev v2 快照 + `families/` 家族规则 | `thinkingLevelMap` 七档，`null` = 不支持 | 家族规则；`clampThinkingLevel` 向上取最近档 |
| OpenCode | 运行时拉 models.dev + 缓存 | `capabilities.reasoning` + variants | 不给变体 |
| hermes-agent | 运行时拉取：内存 4h TTL → 陈旧内存先返回并后台刷新 → 磁盘缓存 → 单飞；ETag/304 + 5 分钟退避 | `ModelCapabilities` | 内置元数据 → 插件 → 用户 override 三级 |
| catwalk/crush | 自建嵌入式库 | `Thinking ∈ {always, never, toggleable}` + `EffortLevels` | 报错，不静默 |
| 原版 ZCode | 纯本地正则规则库（`config/provider/zcode-builtin.json`） | `reasoningLevel.values` + CEL `map` | 顶层 `.*` 兜底 `["disabled","enabled"] + map:{}` |

选内嵌快照的理由：单二进制分发、零 CGO、离线可用、构建可复现。运行时刷新作为
阶段 3 的增量，不阻塞主流程。

### 1.1 数据规模（2026-11-27 实测）

| 指标 | v1 `api.json` | v2 `experimental/v2.0/api.json` |
| --- | --- | --- |
| provider | 326 | 330 |
| 条目 | 10072 | 9565 chat |
| 原始体积 | 6.6 MB | 13 MB |
| `reasoning_options` 分布 | effort 5725 / toggle 1679 / budget 612 / `[]` 1143 / 缺失 2000 | `capabilities.reasoning.{effort,toggle,budget}` |
| 精简后（本项目所需字段） | — | 1.5 MB 原始 / **约 134 KB gzip** |

采用 **v2**：能力结构天然三态，不用再把 `reasoning_options` 数组反推语义。

### 1.2 provider id 别名

models.dev 的 id 与 CoFellow 内置预设不总是一致：

| CoFellow 预设 | models.dev | 说明 |
| --- | --- | --- |
| `zai` / `deepseek` / `minimax` / `alibaba` / `volcengine` / `stepfun` / `openrouter` / `openai` / `anthropic` / `xai` | 同名 | 精确命中 |
| `zhipu` | `zhipuai` | 别名 |
| `kimi` | `moonshotai` | 别名 |
| `xiaomimimo` | `xiaomi` | 别名 |
| `tencentcloud` | `tencent-tokenhub` | 别名 |
| `ollama` | 无（只有 `ollama-cloud`） | 走家族规则，本地模型不做目录查询 |
| `custom-*` / `magpie` / `new-api` | 无 | 走归一化 id 全局索引 + 家族规则 |

---

## 2. 查找链（唯一事实源）

补全某模型的能力时，按下列顺序取**第一个非空结论**，后续来源不再覆盖：

| 优先级 | 来源 | 说明 |
| --- | --- | --- |
| 1 | 用户手填 / 磁盘已有值 | 设置页 chip、`reasoningMap` 选择、显式 `reasoningMode` 均为权威 |
| 2 | `/models` 显式声明 | `reasoning_levels` > `supported_reasoning_levels[].effort`；`supported_parameters` 含 `reasoning_effort`/`reasoning`/`include_reasoning` 只作为「可思考」证据 |
| 3 | 目录精确命中 | `providerAlias(providerID)` + `modelID`，含 `canonical_model_id` |
| 4 | 归一化 id 全局索引 | 剥前缀 `auto/`、`new-api/`、`codex/`、`openai/`、`anthropic/` 等与 `:batch`、`:free`、`-20250929` 类后缀，dots/dashes 归一后在全库唯一命中 |
| 5 | 家族规则 | 移植原版 ZCode `modelRules` 的正则子集（见 §3.2） |
| 6 | 未知 | 保持空档位、`ReasoningMode=""`，UI 显示不支持，请求层不发字段 |

「全局唯一命中」是安全阀：归一化后同一 id 命中多条不同结论时直接放弃，
避免 `auto/gpt-6-luna` 被误判成 `openai/gpt-6-luna` 之外的别的家族。

---

## 3. 数据模型

### 3.1 `config.ModelSpec` 新增两个字段

```go
// ReasoningMode 是能力形态，决定 UI 控件与下发方式。
//   ""        未知（历史配置默认，按老逻辑：有 levels 即视为可调档）
//   "none"    不可思考
//   "toggle"  仅开关（无强度）
//   "levels"  可调档
//   "budget"  仅预算（Anthropic 旧模型、Qwen）
//   "always"  始终思考、不可关闭也不可调
ReasoningMode   string `json:"reasoningMode,omitempty"`
// ReasoningSource 是结论来源，用于设置页徽标与排障。
//   "provider" / "catalog" / "rule" / "manual"
ReasoningSource string `json:"reasoningSource,omitempty"`
```

两个字段都有 `omitempty`，旧配置读入后为空，行为与改造前完全一致。

**`ReasoningLevels` 语义不变**：仍存供应商真实声明的档位值。`toggle` 模式约定存
`["none","enabled"]`，`"enabled"` 表示开启（不是强度值）。

`internal/config/config_json.go` 的 `modelJSON` / `modelJSONIn` 必须同步这两个字段，
否则保存会静默丢字段（由 `TestAppConfigWireCoversAllFields` 反射兜底）。

### 3.2 家族规则（移植范围）

只移植「能确定」的规则；宁可留空也不猜。初始集合：

| 规则 | 结论 |
| --- | --- |
| `.*glm-5\.3.*` / `.*glm-5\.2.*` | `levels` = `low/high/max`（5.2 含 `disabled`） |
| `.*glm-(4\.[5-9]|5).*`（其余 GLM） | `toggle` = `none/enabled` |
| `.*deepseek-v4.*` / `.*deepseek-flash.*` | `levels` = `none/low/high/max` |
| `.*kimi-k3.*` | `levels` = `low/high/max` |
| `.*kimi-k2\.7-code.*` | `always`（可思考但不可控） |
| `.*kimi-k2\.[5-6].*` | `toggle` |
| `.*qwen3\.8-(max|flash).*` | `levels` = `low/medium/xhigh` |
| `.*qwen.*` | `toggle` |
| `.*claude-(opus|sonnet|fable|mythos)-5.*` | `levels` = `low/medium/high/xhigh/max` |
| `.*claude.*`（其余） | `levels` = `low/medium/high` + `budget` |
| `.*gpt-5\.(2|4|5|6).*` / `.*gpt-6.*` | `levels` = `none/low/medium/high/xhigh[/max]` |
| `.*grok-4\.6.*` | `levels` = `low/medium/high/xhigh` |
| `.*mimo-v2.*` | `toggle` |

每条规则的依据都来自原版 `zcode-builtin.json` 的 `modelRules` 或 models.dev 声明，
新增规则必须有其中之一作为出处，写进 `rules.go` 的注释里。

### 3.3 目录快照格式

生成脚本把 models.dev v2 精简成：

```json
{
  "generatedAt": "2026-11-27",
  "source": "https://models.dev/experimental/v2.0/api.json",
  "providers": {
    "openai": {
      "name": "OpenAI",
      "models": {
        "gpt-6-luna": {
          "name": "GPT-6 Luna",
          "context": 1050000,
          "output": 128000,
          "image": true,
          "imageOutput": true,
          "tools": true,
          "reasoning": { "effort": ["none","low","medium","high","xhigh","max"] },
          "canonical": "openai/gpt-6-luna"
        }
      }
    }
  }
}
```

- `reasoning` 缺省 = 不可思考；`{"toggle": true}` = 仅开关；`{"budget": {"min":1024}}` = 仅预算；
  带 `effort` 数组 = 可调档（`toggle` 与 `effort` 并存时两者都记）。
- `image` 来自 `modalities.input`（能看图），`imageOutput` 来自 `modalities.output`
  （能在回复里直接出图）；两者独立，不能互相推导。查找链为
  「供应商精确 → 家族规则 → 全局归一化」，规则覆盖 `gpt-image-*`、`imagen-*`、
  `gemini-*-image`、`flux`、`seedream`、`qwen/glm/mai/kling*-image` 等。
- 只保留 `type == "chat"` 的条目。
- 产物 `pkg/modelcatalog/catalog.json.gz` 提交仓库；`make catalog` 只在需要更新时跑。

---

## 4. 下发层

### 4.1 `enabled` 绝不透传

`internal/model/reasoning.go` 的 `normalizeReasoningLevel` 需要认 `enabled/on/true` → `enabled`；
`reasoningEffortValue` 遇到 `enabled` **返回空**。原因：`reasoning_effort:"enabled"` 不是任何
供应商认可的取值，严格校验的上游会 400。

### 4.2 映射自动选择

`resolvedReasoningMap` 在用户**显式选过**映射时不接管。未选过时按
「协议 + 家族 + 模式」推断：

| 条件 | 映射 | 请求体 |
| --- | --- | --- |
| Anthropic + 自适应型号（`anthropicAdaptiveModel`） | `thinking.adaptive` | `{"thinking":{"type":"adaptive"},"output_config":{"effort":"high"}}` |
| Anthropic + 旧型号 | `thinking.budget` | `{"thinking":{"type":"enabled","budget_tokens":N}}` |
| GLM / DeepSeek / Kimi 兼容端点 | `thinking.toggle` | `{"thinking":{"type":"enabled"}}` 或 `disabled` |
| Qwen 系 | `enable_thinking` | `{"enable_thinking": true}` |
| 未知 | `none` | 不加字段（与原版 `map:{}` 兜底同义） |

`ReasoningMode == "levels"` 且协议为 OpenAI/Responses 时保持现状（`reasoning_effort` / `reasoning.effort`）。

---

## 5. UI

### 5.1 Composer 推理强度面板

| 模式 | 控件 | 文案 |
| — | — | — |
| `levels` | 现有宽滑杆（N 档） | 显示当前档位中文名 |
| `toggle` | 两档开关：关闭 / 开启 | 不画滑杆 |
| `budget` | 三档滑杆（低/中/高） | 预算由 `anthropicThinkingBudget` 按位次换算 |
| `always` | 只读 | 「始终思考（不可调）」 |
| `none` / `""` | 只读 | 「当前模型不支持推理强度」 |

滑杆交互不变；`toggle` 的开关复用同一个 `effortPalette` 配色，避免出现第二套视觉语言。

### 5.2 设置页

- 模型行元数据摘要（`modelMetaText`）：`levels`/`budget` 显示「思考档位」，
  `toggle` 显示「思考开关」，`always` 显示「始终思考」。
- 模型编辑弹窗新增**来源徽标**：`来自 models.dev` / `按型号规则推断` / `供应商返回` / `手动`。
  徽标不是装饰：它决定了用户该不该相信这组档位，也是排障时的第一手信息。
- 「支持思考档位」勾选框在 `toggle` 模式下默认勾选且针对 `toggle` 语义生成 `none/enabled` 两个 chip。

### 5.3 Web 端

- `GET /api/models` 删除全局硬编码七档（`internal/webapi/handlers_models.go`），
  改为返回每个模型自己的 `reasoningLevels` + `reasoningMode`。
- `web/src/types/index.ts` 的 `ModelInfo` 增加 `reasoningMode?`，`ModelsResponse` 的
  `reasoningLevels` 标记为 deprecated（保留一版兼容旧前端）。
- `web/src/features/ChatInput/index.tsx` 的 `availableLevels` 已只认当前模型声明；
  补 `toggle` 渲染（按钮式开关而非滑杆）。

---

## 6. 验收标准

1. **补全生效**：在 magpie / new-api 这类不返回 `reasoning_levels` 的中转上
   「获取模型列表」后，`glm-5.3-flash`、`deepseek-v4-flash`、`gpt-6-luna`、`kimi-k3`
   都能拿到与 models.dev 一致的档位，且 `reasoningSource = "catalog"`。
2. **手填不被覆盖**：设置页给某模型手工填 `low/high` 后重新获取模型列表，档位仍为 `low/high`。
3. **不伪造**：目录与规则都不认识的模型，`ReasoningLevels` 保持为空，
   `ReasoningMode = ""`，Composer 显示「不支持推理强度」。
4. **toggle 不发 effort**：`toggle` 模式选中「开启」时，请求体里没有
   `reasoning_effort`，只有协议对应的开关字段（单测断言）。
5. **离线可用**：断网状态启动，档位补全结果与联网一致（快照是内嵌的）。
6. **旧配置零回归**：没有 `reasoningMode` 字段的历史配置，行为与改造前逐项一致。
7. **Web 端不再硬编码**：`/api/models` 响应里没有全局固定的七档列表，
   每个模型的档位与桌面端同源。

---

## 7. 分期与边界

| 阶段 | 内容 | 不在范围内 |
| --- | --- | --- |
| 1（本次） | 目录包 + 快照 + 加载/刷新补全 + 来源字段 | 在线刷新 |
| 2（本次） | 能力形态渲染 + toggle 下发 + Web 端暴露 | 单模型强制覆盖 UI |
| 3（后续） | 运行时刷新（内存 TTL + 磁盘缓存 + ETag/304 + 退避）、设置页「更新模型目录」 | — |

**依赖**：models.dev v2 的 schema 标注为 experimental。生成脚本与运行时解析都必须
对缺失字段容错；快照生成失败或格式变化时，退回「上一份已提交的快照」而不是空目录。

**体积**：约 134 KB gzip，随二进制分发，不做运行时下载。
