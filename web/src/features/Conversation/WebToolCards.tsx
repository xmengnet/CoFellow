import { useState } from 'react';
import { ChevronRight, ExternalLink, Globe, Search } from 'lucide-react';
import type { ToolStepItem } from '../../types';

export interface WebSearchCandidate {
  title: string;
  url: string;
  snippet: string;
}

export interface ParsedWebSearch {
  query: string;
  source: string;
  candidates: WebSearchCandidate[];
  notice: string;
}

const HEADER_RE = /^Web search results for query:\s*"([^"]*)"(?:\s*\(via\s+([^)]+)\))?/;
const LINK_RE = /^-\s+\[([^\]]+)\]\((\S+)\)(?:\s+-\s+(.*))?$/;
const INLINE_LINK_RE = /\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)\s*(?:[-–—]\s*)?(.*)/;

export function parseWebSearchOutput(query: string, output: string): ParsedWebSearch {
  const parsed: ParsedWebSearch = {
    query: query.trim(),
    source: '',
    candidates: [],
    notice: '',
  };
  for (const rawLine of output.split('\n')) {
    const line = rawLine.trim();
    if (!line) continue;
    const header = HEADER_RE.exec(line);
    if (header) {
      if (!parsed.query) parsed.query = header[1].trim();
      parsed.source = (header[2] ?? '').trim();
      continue;
    }
    if (line.startsWith('Notice:')) {
      parsed.notice = line.slice('Notice:'.length).trim();
      continue;
    }
    const item = LINK_RE.exec(line) ?? INLINE_LINK_RE.exec(line);
    if (item) {
      parsed.candidates.push({
        title: item[1].trim(),
        url: item[2].trim(),
        snippet: (item[3] ?? '').trim().replace(/^[-–—]\s*/, ''),
      });
    }
  }
  return parsed;
}

function hostOf(url: string): string {
  try {
    const parsed = new URL(url);
    return parsed.hostname + (parsed.pathname === '/' ? '' : parsed.pathname);
  } catch {
    return url;
  }
}

export function WebSearchCard({ tool }: { tool: ToolStepItem }) {
  const [expanded, setExpanded] = useState(false);
  const input = (tool.input ?? {}) as Record<string, unknown>;
  const query = typeof input.query === 'string' ? input.query : '';
  const parsed = parseWebSearchOutput(query, tool.err || tool.output || '');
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
  const hasCandidates = parsed.candidates.length > 0;

  return (
    <div className="chat-web-card">
      <div className="chat-web-card__summary">
        <Search className="chat-web-card__icon" size={14} />
        <span className="chat-web-card__title">联网搜索</span>
        <span className="chat-web-card__target">{parsed.query || '联网搜索'}</span>
        {parsed.source && <span className="chat-web-card__tag">{parsed.source}</span>}
        {hasCandidates && (
          <span className="chat-web-card__meta">{parsed.candidates.length} 条</span>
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
          {parsed.candidates.map((candidate, index) => (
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
