import { useCallback, useEffect, useState } from 'react';
import { Archive, Loader2, RotateCcw, Trash2 } from 'lucide-react';
import { api } from '../../services/api';
import type { SessionMeta } from '../../types';
import { formatRelativeTime } from '../../lib/format';
import { ConfirmDialog, toast } from '../../ui/primitives';

/**
 * ArchivesView 是归档会话管理：列表、恢复、永久删除。
 *
 * 归档只把会话移出列表，不删数据；永久删除不可恢复，走二次确认对话框。
 * 与手机端（mobile/app/settings/archives.tsx）读同一份数据
 * （`/api/sessions?archived=true`），也调同一个恢复接口。
 *
 * 为什么单独一页而不是塞进设置：归档列表会随使用增长，混在设置的表单里
 * 会让那一页越来越长；而它本质上是「另一个会话列表」，独立成页更符合直觉。
 */
export function ArchivesView() {
  const [sessions, setSessions] = useState<SessionMeta[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState<string | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<SessionMeta | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      setSessions(await api.listArchivedSessions());
    } catch (err: any) {
      setError(err.message || '读取归档会话失败');
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const restore = async (session: SessionMeta) => {
    setBusy(`${session.id}:restore`);
    try {
      await api.updateSession(session.id, { archived: false });
      // 从列表移除而不是整表重拉：重拉会让用户丢失滚动位置。
      setSessions((prev) => prev.filter((item) => item.id !== session.id));
      toast('已恢复到任务列表');
    } catch (err: any) {
      toast(err.message || '恢复失败', 'error');
    } finally {
      setBusy(null);
    }
  };

  const confirmDelete = async () => {
    if (!deleteTarget) return;
    try {
      await api.deleteSession(deleteTarget.id);
      setSessions((prev) => prev.filter((item) => item.id !== deleteTarget.id));
      toast('任务已永久删除');
    } catch (err: any) {
      toast(err.message || '删除失败', 'error');
      throw err;
    }
  };

  return (
    <div style={{ flex: 1, height: '100%', overflowY: 'auto' }}>
      <div
        style={{
          padding: '20px 24px 16px',
          borderBottom: '1px solid var(--color-border-secondary)',
          display: 'flex',
          alignItems: 'center',
          gap: 10,
        }}
      >
        <div
          style={{
            width: 32,
            height: 32,
            borderRadius: 'var(--radius-sm)',
            backgroundColor: 'var(--color-fill-tertiary)',
            color: 'var(--color-text-secondary)',
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center',
          }}
        >
          <Archive size={17} />
        </div>
        <div style={{ flex: 1 }}>
          <div style={{ fontSize: 20, fontWeight: 600 }}>归档任务</div>
          <div style={{ fontSize: 12, color: 'var(--color-text-tertiary)' }}>
            归档只是移出列表，数据仍在。永久删除不可恢复。
          </div>
        </div>
      </div>

      <div style={{ maxWidth: 900, margin: '0 auto', padding: '20px 24px 48px' }}>
        {loading && sessions.length === 0 && (
          <div style={{ display: 'flex', justifyContent: 'center', padding: 40 }}>
            <Loader2 className="ui-spin" size={18} />
          </div>
        )}

        {!loading && error && (
          <div
            style={{
              padding: 16,
              borderRadius: 'var(--radius-md)',
              border: '1px solid var(--color-error-bg)',
              background: 'var(--color-error-bg)',
              color: 'var(--color-error)',
              fontSize: 13,
            }}
          >
            {error}
          </div>
        )}

        {!loading && !error && sessions.length === 0 && (
          <div
            style={{
              padding: '48px 24px',
              textAlign: 'center',
              color: 'var(--color-text-tertiary)',
              fontSize: 13,
            }}
          >
            没有归档的任务
          </div>
        )}

        {sessions.map((session) => (
          <div
            key={session.id}
            style={{
              display: 'flex',
              alignItems: 'center',
              gap: 12,
              padding: '10px 12px',
              borderRadius: 'var(--radius-md)',
              border: '1px solid var(--color-border-secondary)',
              marginBottom: 8,
            }}
          >
            <div style={{ flex: 1, minWidth: 0 }}>
              <div
                style={{
                  fontSize: 13,
                  fontWeight: 500,
                  overflow: 'hidden',
                  textOverflow: 'ellipsis',
                  whiteSpace: 'nowrap',
                }}
              >
                {session.title || '未命名任务'}
              </div>
              <div style={{ fontSize: 11, color: 'var(--color-text-tertiary)', marginTop: 2 }}>
                {formatRelativeTime(session.updatedAt)}
                {session.workspacePath ? ` · ${session.workspacePath}` : ''}
              </div>
            </div>

            <button
              className="ui-button ui-button--ghost ui-button--sm"
              disabled={busy === `${session.id}:restore`}
              onClick={() => void restore(session)}
              title="恢复到任务列表"
              type="button"
            >
              {busy === `${session.id}:restore` ? (
                <Loader2 className="ui-spin" size={13} />
              ) : (
                <RotateCcw size={13} />
              )}
              <span style={{ marginLeft: 5 }}>恢复</span>
            </button>
            <button
              className="ui-button ui-button--ghost ui-button--sm"
              onClick={() => setDeleteTarget(session)}
              style={{ color: 'var(--color-error)' }}
              title="永久删除（不可恢复）"
              type="button"
            >
              <Trash2 size={13} />
            </button>
          </div>
        ))}
      </div>

      <ConfirmDialog
        danger
        confirmLabel="永久删除"
        description={
          deleteTarget
            ? `「${deleteTarget.title || '未命名任务'}」及其全部消息会被永久删除，无法恢复。`
            : undefined
        }
        open={deleteTarget !== null}
        title="永久删除任务"
        onConfirm={confirmDelete}
        onOpenChange={(next) => {
          if (!next) setDeleteTarget(null);
        }}
      />
    </div>
  );
}
