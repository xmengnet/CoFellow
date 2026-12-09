import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { ChevronDown, ChevronRight, GitBranch, Loader2, RefreshCw } from 'lucide-react';
import { api } from '../../services/api';
import type { GitGraphCommit } from '../../types';
import { buildGraph, laneColor, shortHash, type GraphCommit } from '@shared/git-graph';

/** 行高与手机端一致：两端看同一条历史，节点疏密应当相同。 */
const ROW_HEIGHT = 42;
const PAGE_SIZE = 50;
const LOAD_MORE_THRESHOLD = 120;

/** formatDate 只给月-日：图谱是浏览用的，精确时刻没有意义。 */
function formatDate(ms: number): string {
  if (!ms) return '';
  const date = new Date(ms);
  if (Number.isNaN(date.getTime())) return '';
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
}

/**
 * GitGraphView 是提交图谱：左侧泳道图，右侧提交行。
 *
 * 布局算法来自 shared/git-graph（手机端读同一份），因此分叉/合流的形状
 * 与配色在两端完全一致。服务端只给提交序列，泳道排布按各端行高现算——
 * 这也是为什么它不放进接口响应。
 */
export function GitGraphView({ workspaceDir }: { workspaceDir?: string }) {
  const [commits, setCommits] = useState<GraphCommit[]>([]);
  const [hasMore, setHasMore] = useState(false);
  const [isRepo, setIsRepo] = useState(true);
  const [loading, setLoading] = useState(false);
  const [loaded, setLoaded] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [expanded, setExpanded] = useState<string>('');
  const scrollRef = useRef<HTMLDivElement>(null);

  const load = useCallback(
    async (skip: number, replace: boolean) => {
      setLoading(true);
      setError(null);
      try {
        const res = await api.getGitGraph({ workspace: workspaceDir, skip, max: PAGE_SIZE });
        setIsRepo(res.isRepo);
        setHasMore(res.hasMore);
        setCommits((prev) => (replace ? res.commits : [...prev, ...res.commits]));
      } catch (err: any) {
        setError(err.message || '读取提交历史失败');
      } finally {
        setLoading(false);
        setLoaded(true);
      }
    },
    [workspaceDir]
  );

  useEffect(() => {
    void load(0, true);
  }, [load]);

  // 布局按当前提交序列整体重算：泳道是全局信息，不能增量拼接。
  const graph = useMemo(
    () =>
      buildGraph(commits, {
        rowHeight: ROW_HEIGHT,
        laneGap: 18,
        lanePadding: 16,
        topPadding: ROW_HEIGHT / 2,
      }),
    [commits]
  );

  const graphWidth = Math.max(56, graph.width);

  const onScroll = () => {
    const el = scrollRef.current;
    if (!el || !hasMore || loading) return;
    const remaining = el.scrollHeight - el.scrollTop - el.clientHeight;
    if (remaining <= LOAD_MORE_THRESHOLD) void load(commits.length, false);
  };

  if (loading && !loaded) {
    return (
      <div style={centerStyle}>
        <Loader2 className="ui-spin" size={18} />
      </div>
    );
  }

  if (error) {
    return (
      <div style={centerStyle}>
        <div style={{ color: 'var(--color-text-secondary)', fontSize: 13 }}>{error}</div>
        <button
          className="ui-button ui-button--ghost ui-button--sm"
          onClick={() => void load(0, true)}
          style={{ marginTop: 10 }}
          type="button"
        >
          重试
        </button>
      </div>
    );
  }

  if (!isRepo) {
    return (
      <div style={centerStyle}>
        <GitBranch size={22} style={{ color: 'var(--color-text-quaternary)' }} />
        <div style={{ marginTop: 10, fontSize: 13, color: 'var(--color-text-secondary)' }}>
          当前工作区不是 Git 仓库
        </div>
      </div>
    );
  }

  if (commits.length === 0) {
    return (
      <div style={centerStyle}>
        <div style={{ fontSize: 13, color: 'var(--color-text-secondary)' }}>暂无提交</div>
      </div>
    );
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', height: '100%', minHeight: 0 }}>
      <div
        style={{
          display: 'flex',
          alignItems: 'center',
          gap: 8,
          padding: '10px 16px',
          borderBottom: '1px solid var(--color-border-secondary)',
          flexShrink: 0,
        }}
      >
        <GitBranch size={15} style={{ color: 'var(--color-primary)' }} />
        <span style={{ fontSize: 14, fontWeight: 600, flex: 1 }}>Git 图谱</span>
        <span style={{ fontSize: 11, color: 'var(--color-text-tertiary)' }}>
          {hasMore ? '最近 ' : ''}
          {commits.length} 个提交 · {graph.laneCount} 条泳道
        </span>
        <button
          aria-label="刷新"
          className="ui-button ui-button--ghost ui-button--sm"
          disabled={loading}
          onClick={() => void load(0, true)}
          type="button"
        >
          <RefreshCw className={loading ? 'ui-spin' : undefined} size={13} />
        </button>
      </div>

      <div onScroll={onScroll} ref={scrollRef} style={{ flex: 1, overflowY: 'auto' }}>
        <div style={{ display: 'flex' }}>
          {/* 左：泳道 SVG。宽度按 laneCount 自适应。 */}
          <div style={{ width: graphWidth, flexShrink: 0, position: 'relative' }}>
            <svg height={graph.height} width={graphWidth}>
              {graph.lines.map((line, index) => {
                const d =
                  line.x1 === line.x2
                    ? `M ${line.x1} ${line.y1} L ${line.x2} ${line.y2}`
                    : `M ${line.x1} ${line.y1} C ${line.cx1} ${line.cy1}, ${line.cx2} ${line.cy2}, ${line.x2} ${line.y2}`;
                return (
                  <path
                    d={d}
                    fill="none"
                    key={`line-${index}`}
                    stroke={laneColor(line.lane)}
                    strokeOpacity={0.85}
                    strokeWidth={2}
                  />
                );
              })}
              {graph.rows.map((lane, row) => {
                const { x, y } = graph.nodeAt(row);
                return (
                  <circle
                    cx={x}
                    cy={y}
                    fill={laneColor(lane)}
                    key={`node-${row}`}
                    r={4}
                  />
                );
              })}
            </svg>
          </div>

          {/* 右：提交行。行高必须与 ROW_HEIGHT 一致，否则节点对不上。 */}
          <div style={{ flex: 1, minWidth: 0 }}>
            {commits.map((commit) => (
              <CommitRow
                commit={commit}
                expanded={expanded === commit.hash}
                key={commit.hash}
                onToggle={() =>
                  setExpanded((prev) => (prev === commit.hash ? '' : commit.hash))
                }
              />
            ))}
          </div>
        </div>

        {loading && (
          <div style={{ padding: 12, textAlign: 'center' }}>
            <Loader2 className="ui-spin" size={14} />
          </div>
        )}
      </div>
    </div>
  );
}

/** refKindLabel 把引用类型折成短标签。 */
function refKindLabel(kind: string): string {
  if (kind === 'head') return 'HEAD';
  if (kind === 'tag') return 'tag';
  if (kind === 'remote') return 'remote';
  return 'branch';
}

function CommitRow({
  commit,
  expanded,
  onToggle,
}: {
  commit: GitGraphCommit;
  expanded: boolean;
  onToggle: () => void;
}) {
  return (
    <div style={{ borderBottom: '1px solid var(--color-border-secondary)' }}>
      <button
        aria-expanded={expanded}
        onClick={onToggle}
        style={{
          display: 'flex',
          alignItems: 'center',
          gap: 8,
          width: '100%',
          height: ROW_HEIGHT,
          padding: '0 12px',
          border: 'none',
          background: 'transparent',
          textAlign: 'left',
          cursor: 'pointer',
        }}
        type="button"
      >
        {expanded ? <ChevronDown size={12} /> : <ChevronRight size={12} />}
        <span
          style={{
            fontFamily: 'var(--font-mono)',
            fontSize: 11,
            color: 'var(--color-text-tertiary)',
            flexShrink: 0,
          }}
        >
          {shortHash(commit.hash)}
        </span>

        {commit.refs.map((ref) => (
          <span
            className="ui-tag"
            key={`${ref.kind}:${ref.name}`}
            style={{ fontSize: 10, flexShrink: 0 }}
            title={refKindLabel(ref.kind)}
          >
            {ref.name}
          </span>
        ))}

        <span
          style={{
            flex: 1,
            minWidth: 0,
            fontSize: 12,
            overflow: 'hidden',
            textOverflow: 'ellipsis',
            whiteSpace: 'nowrap',
          }}
        >
          {commit.subject}
        </span>
        <span style={{ fontSize: 10, color: 'var(--color-text-quaternary)', flexShrink: 0 }}>
          {formatDate(commit.authoredAtMs)}
        </span>
      </button>

      {expanded && (
        <div
          style={{
            padding: '8px 12px 10px 32px',
            fontSize: 11,
            lineHeight: 1.6,
            color: 'var(--color-text-secondary)',
            background: 'var(--color-fill-quaternary)',
          }}
        >
          <div>
            提交：<span style={{ fontFamily: 'var(--font-mono)' }}>{commit.hash}</span>
          </div>
          {commit.authorName && <div>作者：{commit.authorName}</div>}
          {commit.parents.length > 0 && (
            <div>
              父提交：
              {commit.parents.map((parent) => shortHash(parent)).join(', ')}
            </div>
          )}
        </div>
      )}
    </div>
  );
}

const centerStyle: React.CSSProperties = {
  display: 'flex',
  flexDirection: 'column',
  alignItems: 'center',
  justifyContent: 'center',
  padding: '48px 24px',
  height: '100%',
};
