// 联网搜索 / 网页抓取卡的解析：把工具输出文本折成可渲染的结构。
//
// # 为什么解析文本而不是用结构化字段
//
// 桌面端 internal/tools 的 FormatWebSearchResults 定义了「搜索结果文本契约」，
// 本地搜索工具与服务端 web_search_call 都产出同一份文本。解析它就能让两种
// 来源共用一套卡片，也不必为每个客户端单独定义一份协议。
//
// 契约（与桌面 internal/ui/tool_cards.go 的 parseWebSearchOutput 同源）：
//
//	Web search results for query: "<query>" (via <source>)
//
//	Links:
//	- [Title](url) - snippet
//
//	REMINDER: ...
//
// 抓取类工具（web_fetch）输出的是：
//
//	Fetched page: <title>
//	URL: <url>
//
// # 为什么放在 shared
//
// 手机端（mobile/src/chat/search-card.ts）与 Web 端原本各有一份实现，且已经
// 分叉：手机认 Status:/Fetched page:，Web 认得行内的 `[title](url) - snippet`
// 变体。同一段工具输出在两端会解析出不同结果——这正是「一份实现各自演化」的
// 代价。这里合并成**超集**：两种写法都认，两端都用它。
//
// 本文件只管数据。卡片长什么样（圆角、间距、折叠方式）由各端自绘。

/** SearchResultItem 是一条搜索结果。 */
export interface SearchResultItem {
  title: string;
  url: string;
  snippet: string;
}

/** ParsedSearch 是解析结果。 */
export interface ParsedSearch {
  query: string;
  source: string;
  status: string;
  notice: string;
  items: SearchResultItem[];
  /** 抓取类工具的页面标题（web_fetch 专用）。 */
  pageTitle: string;
  /** 抓取类工具的页面地址（web_fetch 专用）。 */
  pageURL: string;
}

/** 标题行：`Web search results for query: "x" (via y)`。 */
const HEADER = /^Web search results for query:\s*"(.*?)"\s*(?:\(via\s+(.+?)\))?\s*$/;
/** 列表项：`- [Title](url) - snippet`。 */
const LINK = /^-\s*\[(.+?)\]\((\S+?)\)(?:\s+-\s+(.*))?$/;
/**
 * 行内链接兜底：某些来源把结果塞在正文里而不是列表项，
 * 形如 `[Title](https://…) - snippet`（没有前导 `-`）。
 * 来自 Web 端原先的实现，合并时保留——删掉会让这类输出退化成纯文本。
 */
const INLINE_LINK = /\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)\s*(?:[-–—]\s*)?(.*)/;

/** parseSearchOutput 解析搜索/抓取输出；无法识别时返回空结构（调用方回落原文）。 */
export function parseSearchOutput(output: string): ParsedSearch {
  const parsed: ParsedSearch = {
    query: '',
    source: '',
    status: '',
    notice: '',
    items: [],
    pageTitle: '',
    pageURL: '',
  };
  if (!output) return parsed;

  for (const raw of output.split('\n')) {
    const line = raw.trim();
    if (!line) continue;

    const header = HEADER.exec(line);
    if (header) {
      if (!parsed.query) parsed.query = (header[1] ?? '').trim();
      parsed.source = (header[2] ?? '').trim();
      continue;
    }
    if (line.startsWith('Status:')) {
      parsed.status = line.slice('Status:'.length).trim();
      continue;
    }
    if (line.startsWith('Notice:')) {
      parsed.notice = line.slice('Notice:'.length).trim();
      continue;
    }
    if (line.startsWith('Fetched page:')) {
      parsed.pageTitle = line.slice('Fetched page:'.length).trim();
      continue;
    }
    if (line.startsWith('URL:')) {
      parsed.pageURL = line.slice('URL:'.length).trim();
      continue;
    }

    const link = LINK.exec(line) ?? INLINE_LINK.exec(line);
    if (link) {
      parsed.items.push({
        title: (link[1] ?? '').trim(),
        url: (link[2] ?? '').trim(),
        // 兜底正则可能把前导破折号也捕获进去，剥掉。
        snippet: (link[3] ?? '').trim().replace(/^[-–—]\s*/, ''),
      });
    }
  }
  return parsed;
}

/**
 * hasSearchCard 判断该输出是否值得画卡片。
 *
 * 有结果、或明确是抓取页面时画；否则调用方回落成普通工具输出，
 * 免得给一句 `Notice: no results` 也画一个大卡片。
 */
export function hasSearchCard(parsed: ParsedSearch): boolean {
  return parsed.items.length > 0 || Boolean(parsed.pageURL);
}

/**
 * hostOf 从 URL 取「来源」用于卡片副标题。
 *
 * 两种口径都保留，因为两端场景不同：
 *   - 手机屏幕窄，完整 URL 会把标题挤成一行省略号，只要主机名；
 *   - Web 有横向空间，域名 + 路径更能说明「是哪个页面」。
 * 用 withPath 参数选择，而不是各写一份。
 */
export function hostOf(url: string, withPath = false): string {
  const match = /^https?:\/\/([^/?#]+)(\/[^?#]*)?/i.exec(url);
  if (!match) return url;
  const host = match[1].replace(/^www\./i, '');
  if (!withPath) return host;
  const path = match[2] && match[2] !== '/' ? match[2] : '';
  return host + path;
}

/** isSearchTool 判断工具名是否属于联网搜索/抓取类（用于卡片分派）。 */
export function isSearchTool(name: string): boolean {
  const key = name.toLowerCase().replace(/[^a-z0-9]/g, '');
  return key === 'websearch' || key === 'webfetch' || key === 'fetch';
}
