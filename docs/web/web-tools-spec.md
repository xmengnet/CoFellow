# WebSearch 与 WebFetch 行为规格

本规格约束 `apps/zcode-go` 内置联网工具的行为、配置与聊天卡片。配置字段的唯一所有者是
`config.WebSearch`，运行时通过 `Runtime.WebSearchConfig()` 读取热更新快照。

## 1. WebSearch

### 1.1 来源链

- `auto`：模型原生搜索 → 直连来源链 → MCP 搜索工具，任一环节报错或零结果继续下一层。
- `builtin`：只调用模型供应商搜索 API，当前即 DeepSeek 官方
  `POST https://api.deepseek.com/v1/tools/search`，不回退。
- `provider`：只调用 `providers` 中已启用且已配置的来源。
- `mcp`：只调用已注册的 MCP 搜索工具。
- 直连来源顺序即优先级；单个来源报错或零结果时继续下一个。
- 整体 fail-open：无可用来源时返回可读说明，不抛出致命错误中断轮次。

### 1.1.1 DeepSeek 来源

`deepseek` 既是直连来源链的首项，也是 `builtin` 模式的实现，两者共用同一段请求代码。

| 项 | 值 |
| --- | --- |
| 端点 | `https://api.deepseek.com/v1/tools/search`（来源行的 `endpoint` 可覆盖） |
| 鉴权 | `Authorization: Bearer <DEEPSEEK_API_KEY>` |
| 请求体 | `query`（1–128 字符）、`count`（1–50）、`need_content=false` |
| 响应字段 | `results[].title/url/snippet/summary/site_name/date` |
| 环境变量 | `DEEPSEEK_API_KEY` |

- 请求字段是 `count`，不是 `max_results`；写错字段会被上游忽略并静默按 10 条返回。
- 时间范围不走独立字段，翻译成检索语法的 `after:YYYY-MM-DD` 追加到 query；
  站点与语言过滤同样属于 query 算子，域名过滤仍由统一的 `matchesDomainFilter` 完成。
- `builtin` 模式的 Key 依次取 `webSearch.apiKey` → DeepSeek 来源行的 Key →
  模型供应商 Key → `DEEPSEEK_API_KEY`；端点为显式 `webSearch.endpoint` →
  模型 BaseURL 的 origin + `/v1/tools/search` → 官方默认值。
- 计费口径（2026-11 官方定价）：Search API 按成功请求计费（$0.75 / 千次，
  失败与空结果不计费），`count` 不影响单价；模型侧 server-side web tools
  （`deepseek_web_search`）不单独计搜索费，只计 token。本工具走的是 Search API。


### 1.2 结果契约

每次搜索最多返回 `max_results`（默认 5，上限 10）条候选。模型可见的文本结果保持：

```text
Web search results for query: "<query>" (via <source>)

Links:
- [<title>](<url>) - <snippet>
```

来源名由实际命中的来源决定（Tavily、Brave Search、MCP 等）。域名白/黑名单在来源结果
映射后统一过滤，过滤后不足 `max_results` 时保留实际数量，不补造结果。

### 1.3 Tavily 深度

Tavily 请求支持两个深度参数：

| 配置 | 请求字段 | 允许值 | 默认 |
| --- | --- | --- | --- |
| `webSearch.tavilySearchDepth` | `search_depth` | `basic`、`advanced` | `basic` |
| `webSearch.tavilyExtractDepth` | `extract_depth` | `basic`、`advanced` | `basic` |

- GUI 只使用配置字段；空值或非法值统一回落到 `basic`，不读取 `TAVILY_*` 环境变量。
- 设置页只提供 `basic` / `advanced` 两个明确档位。
- `search_depth` 只影响 Tavily 搜索；`extract_depth` 只影响 Tavily Extract（WebFetch 兜底）。
- 非 Tavily 来源忽略这两个参数。

### 1.4 聊天卡片

`WebSearch` 不再落入通用等宽文本卡，使用专属搜索结果卡：

- 摘要行：搜索图标、`联网搜索`、查询词、来源标签、候选数量、运行/完成/失败状态、
  展开箭头；整行可点，切换候选列表的展开/收起。桌面端与 Web 端一致。
- 候选列表默认收起：一次搜索常有 5–10 条，全铺开会挤满聊天流；摘要行已给出
  查询、来源与条数，多数时候无需展开。
- 候选列表：每条显示序号、标题、域名、摘要（最多两行）；整行可点击，用系统浏览器打开 URL。
- 失败、禁用、零结果时显示 `Status` / `Notice` 的可读摘要，不倾倒整段原始文本；
  Notice 不参与折叠——那是「为什么没有结果」的唯一说明。
- 卡片只解析工具输出，不新增第二份结果状态；历史消息与实时消息渲染路径一致。

## 2. WebFetch

### 2.1 抓取流程

1. 校验 URL 协议与字面量主机：只允许 `http`/`https`，拒绝 `localhost`、单段主机名与私网 IP 字面量。
2. 检查 15 分钟内存缓存。
3. 发起带 SSRF 防护的 HTTP 请求，限制响应大小与超时。
4. 按 `Content-Type` 提取正文并转换为 Markdown。
5. 直连失败时，若已配置 Tavily Key，调用 Tavily Extract 兜底。
6. 成功结果写入缓存，并返回 URL、状态、内容类型与正文。

### 2.2 DNS 与 fake-IP

Clash/Mihomo 的 fake-IP 模式会把公网域名解析到 `198.18.0.0/15`（RFC 2544 保留段），
真实流量由 TUN/透明代理接管。此段不是可路由的内网地址，因此：

- DNS 解析结果落在 `198.18.0.0/15` 时允许连接。
- 其他私网、环回、链路本地、云元数据地址仍一律拒绝。
- URL 字面量本身是 `198.18.0.0/15` 时仍按私网 IP 拒绝，避免绕过字面量校验。
- 解析结果同时包含 fake-IP 与真实公网 IP 时优先连接真实公网 IP。

### 2.3 Tavily Extract 兜底

- 仅在直连抓取失败（HTTP 错误、TLS/DNS、代理拦截、正文为空）时触发。
- 端点默认 `https://api.tavily.com/extract`，鉴权使用 `Bearer <TAVILY_API_KEY>`。
- 请求体：`urls`、`extract_depth`、`include_images=false`。
- `results[].raw_content` 非空视为成功；命中后写入同一份 WebFetch 缓存。
- 兜底失败时保留直连错误作为最终错误，不吞掉根因。
- 未配置 Tavily Key 时不发请求，直接返回直连错误。

### 2.4 聊天卡片

`web_fetch` / `webfetch` / `fetch` 使用专属网页卡：

- 摘要行：网页图标、`读取网页`、域名/路径、成功/缓存命中/失败标签。
- 展开区：URL、状态、内容类型与正文摘要（限高）。
- 提供「在侧栏查看全文」入口，把已抓取正文作为只读文本打开，避免在聊天流中刷屏。
- 失败时显示可读错误，不展开原始 HTML。

## 3. 验收

- `internal/config/web_search_config_test.go`：深度字段归一化、空值回落 `basic`、
  DeepSeek 来源的凭证判断与环境变量兜底。
- `internal/tools/builtin/web_search_providers_test.go`：DeepSeek `count` 字段与
  `after:` 时间算子、Tavily `search_depth` 透传。
- `internal/tools/builtin/web_fetch_guard_test.go`：fake-IP 放行与真实私网拦截。
- `internal/tools/builtin/web_fetch_test.go`：Tavily Extract 兜底成功与失败保留根因。
- `internal/ui/tool_cards_test.go`：搜索结果卡与网页卡解析、空结果/失败态，
  以及候选列表默认收起→点摘要行展开→再点收起。
- `internal/ui/conversation_tools_snapshot_test.go`：导出两张卡片的视觉快照。
