import { useState } from 'react';
import { ChevronRight, ExternalLink, Globe, Search } from 'lucide-react';
import type { ToolStepItem } from '../../types';
import {
  hostOf as sharedHostOf,
  parseSearchOutput,
  type ParsedSearch,
  type SearchResultItem,
} from '@shared/tool-search-card';

// 解析逻辑来自 shared/tool-search-card.ts（手机端用同一份）。
//
// 此前两端各有一份且已分叉：手机认 Status:/Fetched page:，Web 认得行内
// `[title](url) - snippet` 变体。现在两端共用超集，同一段输出解析结果一致。

/**
 * 兼容别名：卡片内部按 candidates 命名（一条候选 = 一条搜索结果）。
 * 直接用 shared 的 ParsedSearch，字段名以它为准。
 */
export type ParsedWebSearch = ParsedSearch;
export type WebSearchCandidate = SearchResultItem;

/** hostOf 在 Web 端带路径：有横向空间，域名 + 路径更能说明是哪个页面。 */
function hostOf(url: string): string {
  return sharedHostOf(url, true);
}

export function WebSearchCard({ tool }: { tool: ToolStepItem }) {
  const [expanded, setExpanded] = useState(false);
  const input = (tool.input ?? {}) as Record<string, unknown>;
  const query = typeof input.query === 'string' ? input.query : '';
  const parsed = parseSearchOutput(tool.err || tool.output || '');
  // 工具输入里的 query 比解析出的更权威（解析失败时它是唯一来源）。
  const effectiveQuery = query || parsed.query;
  const status =
    tool.status === 'running'
      ? '搜索中'
      : tool.status === 'error'
        ? '失败'
        : parsed.notice
          ? '未返回结果'
          : '完成';
  // 候选列表默认收起：一次搜索常有 5–10 条，全铺开会把聊天流挤满。
  // 零结果的 notice 不参与折叠——那是用户唯一能看到的失败原因。
  // 候选列表默认收起；零结果的 notice 仍然展示（那是用户唯一能看到的失败原因）。
  const hasCandidates = parsed.items.length > 0;

  return (
    <div className="chat-web-card">
      <div className="chat-web-card__summary">
        <Search className="chat-web-card__icon" size={14} />
        <span className="chat-web-card__title">联网搜索</span>
        <span className="chat-web-card__target">{effectiveQuery || '联网搜索'}</span>
        {parsed.source && <span className="chat-web-card__tag">{parsed.source}</span>}
        {hasCandidates && (
          <span className="chat-web-card__meta">{parsed.items.length} 条</span>
        )}
        <span className="chat-web-card__tag" data-status={tool.status}>
          {status}
        </span>
        {hasCandidates && (
          <button
            aria-expanded={expanded}
            className="chat-web-card__toggle"
            type="button"
            onClick={() => setExpanded((open) => !open)}
          >
            {expanded ? '收起' : '展开'}
            <ChevronRight className="chat-web-card__chevron" data-open={expanded} size={12} />
          </button>
        )}
      </div>
      {parsed.notice && !hasCandidates && (
        <p className="chat-web-card__notice">{parsed.notice}</p>
      )}
      {expanded && hasCandidates && (
        <ol className="chat-web-card__results">
          {parsed.items.map((candidate, index) => (
            <li key={`${candidate.url}-${index}`}>
              <a
                className="chat-web-card__result"
                href={candidate.url}
                rel="noreferrer noopener"
                target="_blank"
              >
                <span className="chat-web-card__index">{index + 1}</span>
                <span className="chat-web-card__result-main">
                  <span className="chat-web-card__result-title">{candidate.title}</span>
                  {candidate.snippet && (
                    <span className="chat-web-card__snippet">{candidate.snippet}</span>
                  )}
                </span>
                <span className="chat-web-card__host">{hostOf(candidate.url)}</span>
                <ExternalLink className="chat-web-card__icon" size={12} />
              </a>
            </li>
          ))}
        </ol>
      )}
    </div>
  );
}

export function WebFetchCard({ tool }: { tool: ToolStepItem }) {
  const [expanded, setExpanded] = useState(false);
  const input = (tool.input ?? {}) as Record<string, unknown>;
  const url = typeof input.url === 'string' ? input.url : '';
  const output = tool.err || tool.output || '';
  const headerEnd = output.indexOf('\n\n');
  const body = headerEnd >= 0 ? output.slice(headerEnd + 2) : output;
  const status =
    tool.status === 'running'
      ? '读取中'
      : tool.status === 'error'
        ? '失败'
        : output.includes('[Cache Hit')
          ? '缓存命中'
          : output.includes('DeepSeek Fetch fallback')
            ? 'DeepSeek 兜底'
            : output.includes('Tavily Extract fallback')
              ? 'Tavily 兜底'
              : '已读取';

  return (
    <div className="chat-web-card">
      <div className="chat-web-card__summary">
        <Globe className="chat-web-card__icon" size={14} />
        <span className="chat-web-card__title">读取网页</span>
        <span className="chat-web-card__target">{hostOf(url)}</span>
        <span className="chat-web-card__tag" data-status={tool.status}>
          {status}
        </span>
        {body && (
          <button
            aria-expanded={expanded}
            className="chat-web-card__toggle"
            type="button"
            onClick={() => setExpanded((open) => !open)}
          >
            {expanded ? '收起' : '展开'}
            <ChevronRight className="chat-web-card__chevron" data-open={expanded} size={12} />
          </button>
        )}
      </div>
      {expanded && body && <pre className="chat-web-card__pre">{body}</pre>}
    </div>
  );
}
