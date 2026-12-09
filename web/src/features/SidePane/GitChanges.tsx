import { useCallback, useEffect, useMemo, useState } from 'react';
import { GitBranch, Loader2, RefreshCw } from 'lucide-react';
import clsx from 'clsx';
import { api } from '../../services/api';
import type { GitFileStatus, GitStatusResponse } from '../../types';
import { diffStats } from '@shared/diff';
import { IconButton } from '../../ui/primitives';
import { DiffView } from '../../components/DiffView';
import './git-changes.css';

const STATUS_LABEL: Record<GitFileStatus['status'], string> = {
  modified: 'M',
  added: 'A',
  deleted: 'D',
  untracked: 'U',
  renamed: 'R',
};

/**
 * 代码变更审查：左侧文件列表 + 右侧/下方 diff。
 *
 * 数据分两步：/api/git/status 拿文件清单（顺带告诉我们是不是 git 仓库），
 * 点单个文件再 /api/git/diff?path=… 取该文件差异。全量 diff 在仓库大时
 * 可能几 MB，所以默认不预取，只在用户点「全部变更」时才拉。
 */
export function GitChanges({ workspaceDir }: { workspaceDir?: string }) {
  const [status, setStatus] = useState<GitStatusResponse | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [selected, setSelected] = useState<string | null>(null);
  const [diff, setDiff] = useState<string>('');
  const [diffLoading, setDiffLoading] = useState(false);

  const loadStatus = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const res = await api.getGitStatus(workspaceDir || undefined);
      setStatus(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : '读取 Git 状态失败');
    } finally {
      setLoading(false);
    }
  }, [workspaceDir]);

  useEffect(() => {
    setSelected(null);
    setDiff('');
    setStatus(null);
    void loadStatus();
  }, [loadStatus]);

  const loadDiff = useCallback(
    async (path: string | null) => {
      setSelected(path);
      setDiffLoading(true);
      setError(null);
      try {
        const res = await api.getGitDiff({
          path: path ?? undefined,
          workspace: workspaceDir || undefined,
        });
        setDiff(res.diff || '');
      } catch (err) {
        setError(err instanceof Error ? err.message : '读取 Diff 失败');
        setDiff('');
      } finally {
        setDiffLoading(false);
      }
    },
    [workspaceDir]
  );

  const total = useMemo(() => {
    const stats = diffStats(diff);
    return stats;
  }, [diff]);

  if (loading && !status) {
    return (
      <div className="git-changes__hint">
        <Loader2 className="git-changes__spin" size={14} /> 正在读取 Git 状态…
      </div>
    );
  }

  if (error && !status) {
    return <div className="git-changes__error">{error}</div>;
  }

  if (status && !status.isRepo) {
    return (
      <div className="git-changes__empty">
        当前工作区不是 Git 仓库，没有可审查的变更
      </div>
    );
  }

  const files = status?.files ?? [];

  return (
    <div className="git-changes">
      <div className="git-changes__bar">
        <GitBranch size={13} />
        <span className="git-changes__branch" title={status?.branch || '未命名分支'}>
          {status?.branch || '—'}
        </span>
        <span className="git-changes__count">
          {status?.files?.length
            ? `${status.files.length} 个文件有改动`
            : '工作区干净'}
        </span>
        <IconButton disabled={loading} label="刷新 Git 状态" onClick={() => void loadStatus()}>
          {loading ? <Loader2 className="git-changes__spin" size={14} /> : <RefreshCw size={14} />}
        </IconButton>
      </div>

      <div className="git-changes__body">
        <div className="git-changes__list">
          <button
            className={clsx('git-changes__file', selected === null && 'is-active')}
            onClick={() => void loadDiff(null)}
            type="button"
          >
            <span className="git-changes__badge" data-status="all">
              全部
            </span>
            <span className="git-changes__path">所有改动（未暂存）</span>
          </button>
          {files.map((file) => (
            <button
              className={clsx(
                'git-changes__file',
                selected === file.path && 'is-active'
              )}
              key={`${file.path}:${file.staged ? 's' : 'w'}`}
              onClick={() => void loadDiff(file.path)}
              title={file.path}
              type="button"
            >
              <span className="git-changes__badge" data-status={file.status}>
                {STATUS_LABEL[file.status] ?? '?'}
              </span>
              <span className="git-changes__path">{file.path}</span>
              {file.staged && <span className="git-changes__staged">已暂存</span>}
            </button>
          ))}
        </div>

        <div className="git-changes__diff">
          {selected === null && !diff && (
            <div className="git-changes__hint">选择左侧文件查看差异，或点「所有改动」看整体 diff</div>
          )}
          {diffLoading && (
            <div className="git-changes__hint">
              <Loader2 className="git-changes__spin" size={13} /> 正在读取 Diff…
            </div>
          )}
          {!diffLoading && diff && (
            <DiffView diff={diff} />
          )}
          {!diffLoading && !diff && selected !== null && (
            <div className="git-changes__hint">该文件没有未暂存的改动</div>
          )}
        </div>
      </div>

      {total && (
        <div className="git-changes__foot">
          共 +{total.added} / -{total.removed} 行
        </div>
      )}
    </div>
  );
}
