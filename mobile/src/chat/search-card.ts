// 搜索结果卡片：把 WebSearch / 服务端联网的输出解析成可点链接列表。
//
// 为什么要解析文本而不是用结构化字段：桌面端 internal/tools 的
// FormatWebSearchResults 定义了「搜索结果文本契约」，本地搜索工具与服务端
// web_search_call 都产出同一份文本。解析它就能让两种来源共用一套卡片，
// 也不必给手机端单独定义一份协议。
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
// 抓取类工具（web_fetch）输出的是 "Fetched page: <title>\n\nURL: <url>"。

export interface SearchResultItem {
  title: string;
  url: string;
  snippet: string;
}

export interface ParsedSearch {
  query: string;
  source: string;
  status: string;
  notice: string;
  items: SearchResultItem[];
  /** 抓取类工具的页面标题（web_fetch 专用）。 */
  pageTitle: string;
  pageURL: string;
}

const HEADER = /^Web search results for query:\s*"(.*?)"\s*(?:\(via\s+(.+?)\))?\s*$/;
const LINK = /^-\s*\[(.+?)\]\((\S+?)\)(?:\s+-\s+(.*))?$/;

/** parseSearchOutput 解析搜索结果文本；无法识别时返回空结构（调用方回落原文）。 */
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

  const lines = output.split('\n');
  for (const raw of lines) {
    const line = raw.trim();
    if (!line) continue;

    const header = HEADER.exec(line);
    if (header) {
      parsed.query = header[1]?.trim() ?? '';
      parsed.source = header[2]?.trim() ?? '';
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
    const link = LINK.exec(line);
    if (link) {
      parsed.items.push({
        title: link[1].trim(),
        url: link[2].trim(),
        snippet: (link[3] ?? '').trim(),
      });
    }
  }
  return parsed;
}

/** hasSearchCard 判断该输出是否值得画卡片（有结果或明确的页面）。 */
export function hasSearchCard(parsed: ParsedSearch): boolean {
  return parsed.items.length > 0 || Boolean(parsed.pageURL);
}

/**
 * hostOf 从 URL 取主机名用于卡片副标题。
 *
 * 手机屏幕窄，完整 URL 会把标题挤成一行省略号；域名更能说明「来源是谁」。
 */
export function hostOf(url: string): string {
  const match = /^https?:\/\/([^/?#]+)/i.exec(url);
  return match ? match[1].replace(/^www\./i, '') : url;
}
