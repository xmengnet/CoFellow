---
name: web-search
description: 当需要联网检索新闻、网页、文档、价格、版本或事实核对时使用。通过内置 WebSearch 工具搜索，支持选择搜索来源/引擎、时间范围、域名过滤与结果条数；搜索来源在「设置 → 插件 → CoFellow 联网搜索」中配置。
---

# 联网搜索

## 什么时候用

- 用户问及时效性信息（新闻、价格、版本、发布日期、赛事、天气等）。
- 需要核对事实、引用外部文档或官方说明。
- 本地文件与代码里没有答案，且用户明确希望联网查。

## 怎么用

使用内置 **`WebSearch`** 工具，不要自己用 `curl` 或发 HTTP 请求。

常用参数：

- `query`：必填，自然语言或关键词。
- `max_results`：1-10，默认 5。
- `time_range`：`anytime` / `day` / `week` / `month` / `year`。
- `allowed_domains` / `blocked_domains`：限定或排除域名。
- `search_engines`：可选，指定搜索引擎（如 `google`、`bing`）。目前由 SearXNG 直接使用；其他来源会自动选择引擎。
- `categories`：`general` / `images` / `news` / `science` / `videos`；不支持的服务会忽略。

搜索后：

- 只引用结果里真实存在的链接与标题，不要编造来源。
- 优先引用官方文档、一手来源；摘要不足以支撑结论时，再用 `WebFetch` 打开链接核对。
- 结果为空或明显不相关时，换关键词/时间范围重试一次，再向用户说明未找到。

## 搜索来源

搜索来源与回退链由「设置 → 插件 → CoFellow 联网搜索」控制：

- **自动（推荐）**：模型原生搜索 → 直连搜索服务 → MCP 兜底。
- **仅模型原生**：只使用当前模型供应商的搜索 API（如 DeepSeek Search）。
- **仅直连搜索**：只使用来源列表中已启用且已配置凭证的服务（Tavily / Brave / Exa / Bocha / Google PSE / SearXNG / Search1API / Jina / Firecrawl / Kagi / Anspire）。
- **仅 MCP**：只使用已注册的 MCP 搜索工具。

直连来源按列表顺序回退；只启用已配置凭证的来源。用户问「为什么搜不了」时，先检查：

1. 插件「CoFellow 联网搜索」的总开关是否打开；
2. 来源列表里是否至少有一个来源已启用且填了 Key/端点；
3. 当前来源模式是否把可用层排除在外（例如选了「仅 MCP」但没有 MCP 搜索工具）。

如果 `WebSearch` 返回 `Status: Disabled`，提示用户到 **设置 → 插件 → CoFellow 联网搜索** 打开总开关并配置来源，不要改用其他网络手段绕过。
