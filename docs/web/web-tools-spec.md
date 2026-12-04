# WebSearch 与 WebFetch 行为规格

本规格约束 CoFellow 内置联网工具的行为、配置与聊天卡片。`WebSearch` 与
`web_fetch` 是两个独立工具：搜索配置归 `config.WebSearch`，抓取来源归
`config.WebFetch`；运行时分别通过 `Runtime.WebSearchConfig()` 与
`Runtime.WebFetchConfig()` 读取热更新快照。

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
2. 检查 15 分钟内存缓存（缓存保存**全文**，分页在渲染输出时应用）。
3. 按 `webFetch.source` 选择抓取路径：`auto` 先发起带 SSRF 防护的直连
   HTTP 请求，`provider` 直接进入第三方来源链，`direct` 永不调用第三方。
4. 按 `Content-Type` 与声明的字符集解码正文，转换为 Markdown。
5. 直连失败时，按 `webFetch.providers` 顺序调用已启用的第三方来源
   （DeepSeek Fetch / Tavily Extract）。
6. 成功结果写入缓存，并返回 URL、状态、内容类型、字符区间与正文窗口。

### 2.1.1 字符集

响应体先经 `golang.org/x/net/html/charset` 按 `Content-Type` 的 `charset` 参数与
HTML `<meta charset>` 转为 UTF-8，再交给 HTML 解析器。中文站点常见的 GBK/GB18030、
Big5 不再解析成乱码；无声明时按 UTF-8 处理，解码失败则原样透传，宁可乱码也不丢内容。

### 2.1.2 正文分页

单次返回的正文窗口默认 80000 字符，可由 `max_chars` 调整（1000–200000）。超长正文
**不再截断丢弃尾部**，而是返回可续读的窗口：

| 输入 | 含义 |
| --- | --- |
| `offset_chars` | 分页起点（字符下标，从 0 开始），默认 0 |
| `max_chars` | 本次窗口字符数，默认 80000，上限 200000 |

- 输出头 `Chars: <start>-<end> / <total>` 给出本次区间与正文总长。
- 截断点优先回退到最近的段落空行或行尾，最多回退 2000 字符，避免切断代码块与表格。
- 正文尾部附分页提示 `[WebFetch 分页：…… 继续读取请用同一 URL 传 offset_chars=N 读下一段。]`。
- 续读请求命中缓存全文，不重复抓取网络；Tavily Extract 兜底结果同样支持分页。
- `max_bytes` 只约束从网络读取的响应体字节数，与输出窗口无关。
- 缓存改为保存全文后受两层约束：条数上限 100 条与总字节预算 24MB，
  超限时淘汰过期与最接近过期的条目；单个页面大到放不进预算时不缓存，不挤掉其他条目。

### 2.1.3 抓取来源配置

`config.WebFetch` 与 `config.WebSearch` 分开，关闭 WebSearch 不影响 `web_fetch`。
第三方来源复用 `config.WebSearch.providers` 中同 ID 来源的 API Key，不重复保存
第二份凭证。

| 字段 | 值 | 默认 |
| --- | --- | --- |
| `webFetch.source` | `auto` / `direct` / `provider` | `auto` |
| `webFetch.providers[].id` | `deepseek` / `tavily` | 顺序即回退优先级 |
| `webFetch.providers[].enabled` | 是否加入抓取链 | DeepSeek 关闭，Tavily 开启 |

- 旧配置没有 `webFetch` 段时继承默认值：仍保留旧版的 Tavily Extract 兜底行为。
- 显式写了 `providers` 的用户保留自己的开关；归一化补入的缺失来源默认关闭。
- 设置页「CoFellow 联网搜索」弹窗按「搜索来源 / 网页抓取」双页签组织；
  「网页抓取」页可切换三种模式、逐项启停并拖动调整回退顺序；
  Key 仍在「搜索来源」页对应来源行填写。

### 2.2 DNS 与 fake-IP

Clash/Mihomo 的 fake-IP 模式会把公网域名解析到 `198.18.0.0/15`（RFC 2544 保留段），
真实流量由 TUN/透明代理接管。此段不是可路由的内网地址，因此：

- DNS 解析结果落在 `198.18.0.0/15` 时允许连接。
- 其他私网、环回、链路本地、云元数据地址仍一律拒绝。
- URL 字面量本身是 `198.18.0.0/15` 时仍按私网 IP 拒绝，避免绕过字面量校验。
- 解析结果同时包含 fake-IP 与真实公网 IP 时优先连接真实公网 IP。

### 2.3 第三方抓取来源

#### 2.3.1 Tavily Extract

- `auto` 模式下仅在直连抓取失败（HTTP 错误、TLS/DNS、代理拦截、正文为空）时触发；
  `provider` 模式下直接调用，不先尝试直连。
- 端点默认 `https://api.tavily.com/extract`，鉴权使用 `Bearer <TAVILY_API_KEY>`。
- 请求体：`urls`、`extract_depth`、`include_images=false`。
- `results[].raw_content` 非空视为成功；命中后写入同一份 WebFetch 缓存。
- 兜底失败时保留直连错误作为最终错误，不吞掉根因。
- 未配置 Tavily Key 时不发请求，直接返回直连错误。
- `content-type` 标记为 `text/markdown (Tavily Extract fallback)`；
  `provider` 模式下直连未参与，标记为 `text/markdown (Tavily Extract)`。

#### 2.3.2 DeepSeek Fetch

- 端点默认 `https://api.deepseek.com/v1/tools/fetch`，鉴权使用
  `Bearer <DEEPSEEK_API_KEY>`。
- 请求体：`url`；响应：`title` 与 Markdown `content`。
- 复用设置页里 DeepSeek 搜索来源的 Key；也可以由 `DEEPSEEK_API_KEY` 兜底。
- 默认关闭，需在「网页抓取（web_fetch）」卡片显式启用。
- 失败后继续尝试后续来源；全部失败时保留直连错误作为根因。

### 2.4 聊天卡片

`web_fetch` / `webfetch` / `fetch` 使用专属网页卡：

- 摘要行：网页图标、`读取网页`、域名/路径、成功/缓存命中/失败标签。
- 第三方兜底时摘要标签显示 `DeepSeek 兜底` 或 `Tavily 兜底`。
- 展开区：URL、状态、内容类型与正文摘要（限高）。
- 提供「在侧栏查看正文」入口，把**本次返回的正文窗口**作为只读文本打开，避免在聊天流中刷屏；
  分页后的完整内容按窗口分别查看，续读靠 `offset_chars`。
- 失败时显示可读错误，不展开原始 HTML。

## 3. 验收

- `internal/config/web_search_config_test.go`：深度字段归一化、空值回落 `basic`、
  DeepSeek 来源的凭证判断与环境变量兜底。
- `internal/tools/builtin/web_search_providers_test.go`：DeepSeek `count` 字段与
  `after:` 时间算子、Tavily `search_depth` 透传。
- `internal/tools/builtin/web_fetch_guard_test.go`：fake-IP 放行与真实私网拦截。
- `internal/tools/builtin/web_fetch_test.go`：Tavily Extract 兜底成功与失败保留根因；
  长文 `offset_chars` 分页读完全文且续读命中缓存。
- `internal/config/web_fetch_config_test.go`：默认 Tavily 兜底、来源模式归一化、
  显式来源开关不被补项重新打开、JSON 往返与旧配置继承。
- `internal/tools/builtin/web_fetch_providers_test.go`：DeepSeek Fetch 回退与
  `provider` 模式跳过直连、`direct` 模式不调用第三方、缺 Key 提示。
- `internal/tools/builtin/web_fetch_extract_test.go`：分页窗口、段落边界回退、
  越界偏移，以及 GBK 站点解码为可读 UTF-8。
- `internal/tools/builtin/web_fetch_cache_test.go`：全文缓存的总字节预算与覆盖写不虚增。
- `internal/ui/tool_cards_test.go`：搜索结果卡与网页卡解析、空结果/失败态，
  以及候选列表默认收起→点摘要行展开→再点收起。
- `internal/ui/conversation_tools_snapshot_test.go`：导出两张卡片的视觉快照。
