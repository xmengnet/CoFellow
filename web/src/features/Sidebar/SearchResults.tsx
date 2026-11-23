import type { SessionSearchHit } from '../../types';
import { cleanSessionTitle, formatRelativeTime } from '../../lib/format';
import { NavRow, SkeletonRows } from '../../ui/primitives';

interface SearchResultsProps {
  query: string;
  hits: SessionSearchHit[];
  loading: boolean;
  error: string | null;
  projectNames: Map<string, string>;
  onSelect: (id: string) => void;
  onRetry: () => void;
}

export function SearchResults({
  query,
  hits,
  loading,
  error,
  projectNames,
  onSelect,
  onRetry,
}: SearchResultsProps) {
  if (!query.trim()) {
    return (
      <div className="ui-empty-state">
        <span className="ui-empty-state__title">搜索任务</span>
        <span className="ui-empty-state__hint">输入标题或正文关键词。</span>
      </div>
    );
  }

  if (loading) return <SkeletonRows rows={4} />;

  if (error) {
    return (
      <div className="ui-empty-state">
        <span className="ui-empty-state__title">搜索失败</span>
        <span className="ui-empty-state__hint">{error}</span>
        <button className="ui-button ui-button--ghost" type="button" onClick={onRetry}>
          重试
        </button>
      </div>
    );
  }

  if (hits.length === 0) {
    return (
      <div className="ui-empty-state">
        <span className="ui-empty-state__title">没有匹配「{query.trim()}」的任务</span>
        <span className="ui-empty-state__hint">试试标题关键词，或换一个更短的词。</span>
      </div>
    );
  }

  return (
    <div className="ui-group-children ui-group-children--flat">
      {hits.map((hit) => {
        const projectName = hit.projectId ? projectNames.get(hit.projectId) || '项目已移除' : '任务';
        const rawSnippet = (hit.snippet || '').replace(/\s+/g, ' ').trim();
        const snippet = rawSnippet ? cleanSessionTitle(rawSnippet, projectName) : '';
        const description = snippet || projectName;
        return (
          <NavRow
            key={hit.id}
            description={description}
            meta={<span>{formatRelativeTime(hit.updatedAt)}</span>}
            title={cleanSessionTitle(hit.title, projectName)}
            twoLine
            onClick={() => onSelect(hit.id)}
          />
        );
      })}
    </div>
  );
}
