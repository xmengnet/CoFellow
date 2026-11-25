# WebSearch 与 WebFetch 行为规格

本规格约束 `apps/zcode-go` 内置联网工具的行为、配置与聊天卡片。配置字段的唯一所有者是
`config.WebSearch`，运行时通过 `Runtime.WebSearchConfig()` 读取热更新快照。

## 1. WebSearch

### 1.1 来源链

- `auto`：模型原生搜索 → 直连来源链 → MCP 搜索工具，任一环节报错或零结果继续下一层。
- `builtin`：只调用模型供应商搜索 API（当前为 DeepSeek 兼容端点）。
- `provider`：只调用 `providers` 中已启用且已配置的来源。
- `mcp`：只调用已注册的 MCP 搜索工具。
- 直连来源顺序即优先级；单个来源报错或零结果时继续下一个。
- 整体 fail-open：无可用来源时返回可读说明，不抛出致命错误中断轮次。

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

- 摘要行：搜索图标、`联网搜索`、查询词、来源标签、候选数量、运行/完成/失败状态。
- 候选列表：每条显示序号、标题、域名、摘要（最多两行）；整行可点击，用系统浏览器打开 URL。
- 失败、禁用、零结果时显示 `Status` / `Notice` 的可读摘要，不倾倒整段原始文本。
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

- `internal/config/web_search_config_test.go`：深度字段归一化、空值回落 `basic`。
- `internal/tools/builtin/web_search_providers_test.go`：Tavily `search_depth` 透传。
- `internal/tools/builtin/web_fetch_guard_test.go`：fake-IP 放行与真实私网拦截。
- `internal/tools/builtin/web_fetch_test.go`：Tavily Extract 兜底成功与失败保留根因。
- `internal/ui/tool_cards_test.go`：搜索结果卡与网页卡解析、空结果/失败态。
- `internal/ui/conversation_tools_snapshot_test.go`：导出两张卡片的视觉快照。
