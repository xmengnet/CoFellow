import React, { useEffect, useMemo, useState } from 'react';
import {
  BookOpen,
  Brain,
  Loader2,
  RefreshCw,
  Search,
  Tag,
  Trash2,
  X,
} from 'lucide-react';
import { api } from '../../services/api';
import { MemoryDetail, MemoryFileInfo, MemoryType } from '../../types';
import { MarkdownView } from '../../components/MarkdownView';

const TYPE_META: Record<MemoryType, { label: string; color: string; bg: string }> = {
  feedback: { label: '行为规范', color: 'var(--color-warning)', bg: 'var(--color-warning-bg)' },
  project: { label: '项目背景', color: 'var(--color-primary)', bg: 'var(--color-primary-bg)' },
  reference: { label: '外部引用', color: 'var(--color-success)', bg: 'var(--color-success-bg)' },
};

export const MemoryView: React.FC = () => {
  const [items, setItems] = useState<MemoryFileInfo[]>([]);
  const [query, setQuery] = useState<string>('');
  const [loading, setLoading] = useState<boolean>(true);
  const [error, setError] = useState<string | null>(null);

  const [selected, setSelected] = useState<MemoryFileInfo | null>(null);
  const [detail, setDetail] = useState<MemoryDetail | null>(null);
  const [detailLoading, setDetailLoading] = useState<boolean>(false);
  const [deleting, setDeleting] = useState<boolean>(false);

  const load = async (q?: string) => {
    setLoading(true);
    setError(null);
    try {
      const list = await api.getMemories(q);
      setItems(list);
    } catch (err: any) {
      setError(err.message || '加载记忆列表失败');
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    load();
  }, []);

  const openDetail = async (item: MemoryFileInfo) => {
    setSelected(item);
    setDetail(null);
    setDetailLoading(true);
    try {
      const data = await api.getMemoryDetail(item.name || item.filename);
      setDetail(data);
    } catch (err: any) {
      setError(err.message || '读取记忆详情失败');
    } finally {
      setDetailLoading(false);
    }
  };

  const handleDelete = async (item: MemoryFileInfo) => {
    if (!confirm(`确定遗忘记忆「${item.title || item.name}」吗？该操作会同时清理 MEMORY.md 索引。`)) {
      return;
    }
    setDeleting(true);
    try {
      await api.deleteMemory(item.name || item.filename);
      setItems((prev) => prev.filter((m) => m.name !== item.name));
      setSelected(null);
      setDetail(null);
    } catch (err: any) {
      setError(err.message || '删除记忆失败');
    } finally {
      setDeleting(false);
    }
  };

  const counts = useMemo(() => {
    const acc: Record<string, number> = { feedback: 0, project: 0, reference: 0 };
    items.forEach((m) => {
      acc[m.type] = (acc[m.type] || 0) + 1;
    });
    return acc;
  }, [items]);

  return (
    <div
      style={{
        flex: 1,
        height: '100%',
        overflowY: 'auto',
        backgroundColor: 'transparent',
        position: 'relative',
      }}
    >
      <div
        style={{
          padding: '20px 24px 16px 24px',
          borderBottom: '1px solid var(--color-border-secondary)',
          backgroundColor: 'transparent',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          gap: 12,
          flexWrap: 'wrap',
        }}
      >
        <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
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
            <Brain size={17} />
          </div>
          <div>
            <div style={{ fontSize: 20, fontWeight: 600 }}>长期记忆</div>
            <div style={{ fontSize: 12, color: 'var(--color-text-tertiary)' }}>
              {items.length} 条记忆 · 规范 {counts.feedback} · 项目 {counts.project} · 引用{' '}
              {counts.reference}
            </div>
          </div>
        </div>

        <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
          <div
            style={{
              display: 'flex',
              alignItems: 'center',
              gap: 6,
              padding: '5px 9px',
              borderRadius: 'var(--radius-sm)',
              backgroundColor: 'var(--color-bg-container-secondary)',
              border: '1px solid var(--color-border-secondary)',
              width: 240,
            }}
          >
            <Search size={13} color="var(--color-text-tertiary)" />
            <input
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') load(query);
              }}
              placeholder="搜索标题、描述或分类（回车）"
              style={{ width: '100%', fontSize: 12 }}
            />
            {query && (
              <button
                onClick={() => {
                  setQuery('');
                  load('');
                }}
                style={{ color: 'var(--color-text-tertiary)', display: 'flex' }}
                title="清空搜索"
              >
                <X size={12} />
              </button>
            )}
          </div>

          <button
            onClick={() => load(query)}
            disabled={loading}
            title="刷新"
            style={{
              width: 28,
              height: 28,
              borderRadius: 'var(--radius-sm)',
              border: '1px solid var(--color-border-secondary)',
              color: 'var(--color-text-secondary)',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
            }}
          >
            <RefreshCw size={13} className={loading ? 'animate-spin' : ''} />
          </button>
        </div>
      </div>

      <div style={{ maxWidth: 1000, margin: '0 auto', padding: '22px 28px 48px 28px' }}>
        {error && (
          <div
            style={{
              padding: '10px 14px',
              marginBottom: 14,
              borderRadius: 'var(--radius-md)',
              backgroundColor: 'var(--color-error-bg)',
              color: 'var(--color-error)',
              fontSize: 12,
            }}
          >
            {error}
          </div>
        )}

        {loading && items.length === 0 && (
          <div style={{ padding: '48px 0', textAlign: 'center', color: 'var(--color-text-tertiary)', fontSize: 14 }}>
            正在读取记忆索引...
          </div>
        )}

        {!loading && items.length === 0 && (
          <div
            style={{
              padding: '56px 24px',
              textAlign: 'center',
              borderRadius: 'var(--radius-md)',
              backgroundColor: 'var(--color-bg-container)',
              border: '1px dashed var(--color-border)',
            }}
          >
            <div
              style={{
                width: 46,
                height: 46,
                borderRadius: 'var(--radius-md)',
                backgroundColor: 'var(--color-primary-bg)',
                color: 'var(--color-primary)',
                display: 'inline-flex',
                alignItems: 'center',
                justifyContent: 'center',
                marginBottom: 12,
              }}
            >
              <BookOpen size={22} />
            </div>
            <div style={{ fontSize: 14, fontWeight: 600, marginBottom: 6 }}>
              {query ? '没有匹配的记忆' : '还没有沉淀记忆'}
            </div>
            <div style={{ fontSize: 12, color: 'var(--color-text-secondary)' }}>
              {query
                ? '换个关键字试试，或清空搜索查看全部。'
                : 'Agent 会在轮次结束后自动提炼值得长期保留的经验与项目背景。'}
            </div>
          </div>
        )}

        <div
          style={{
            display: 'grid',
            gridTemplateColumns: 'repeat(auto-fill, minmax(280px, 1fr))',
            gap: 12,
          }}
        >
          {items.map((item) => {
            const meta = TYPE_META[item.type] || TYPE_META.project;
            return (
              <div
                key={item.filename || item.name}
                onClick={() => openDetail(item)}
                style={{
                  padding: '14px 16px',
                  borderRadius: 'var(--radius-md)',
                  backgroundColor: 'var(--color-bg-container)',
                  border: '1px solid var(--color-border-secondary)',
                  boxShadow: 'none',
                  cursor: 'pointer',
                  display: 'flex',
                  flexDirection: 'column',
                  gap: 6,
                  transition: 'all 0.15s ease',
                }}
              >
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
                  <span
                    style={{
                      fontSize: 11,
                      fontWeight: 600,
                      padding: '1px 7px',
                      borderRadius: 'var(--radius-full)',
                      color: meta.color,
                      backgroundColor: meta.bg,
                    }}
                  >
                    {meta.label}
                  </span>
                  <span
                    style={{
                      fontSize: 11,
                      color: 'var(--color-text-tertiary)',
                      fontFamily: 'var(--font-mono)',
                      whiteSpace: 'nowrap',
                      overflow: 'hidden',
                      textOverflow: 'ellipsis',
                    }}
                  >
                    {item.name}
                  </span>
                </div>

                <div style={{ fontSize: 14, fontWeight: 600, lineHeight: 1.4 }}>{item.title}</div>

                <div
                  style={{
                    fontSize: 12,
                    color: 'var(--color-text-secondary)',
                    lineHeight: 1.55,
                    display: '-webkit-box',
                    WebkitLineClamp: 3,
                    WebkitBoxOrient: 'vertical',
                    overflow: 'hidden',
                  }}
                >
                  {item.description}
                </div>

                <div
                  style={{
                    marginTop: 'auto',
                    paddingTop: 8,
                    display: 'flex',
                    alignItems: 'center',
                    gap: 5,
                    fontSize: 11,
                    color: 'var(--color-text-tertiary)',
                  }}
                >
                  <Tag size={10} />
                  {item.type}
                </div>
              </div>
            );
          })}
        </div>
      </div>

      {/* 记忆详情抽屉 */}
      {selected && (
        <div
          onClick={() => {
            setSelected(null);
            setDetail(null);
          }}
          style={{
            position: 'fixed',
            inset: 0,
            backgroundColor: 'rgba(2, 6, 23, 0.45)',
            zIndex: 150,
            display: 'flex',
            justifyContent: 'flex-end',
          }}
        >
          <div
            onClick={(e) => e.stopPropagation()}
            style={{
              width: 'min(560px, 100%)',
              height: '100%',
              backgroundColor: 'var(--color-bg-container)',
              borderLeft: '1px solid var(--color-border-secondary)',
              boxShadow: 'var(--shadow-lg)',
              display: 'flex',
              flexDirection: 'column',
            }}
          >
            <div
              style={{
                padding: '16px 18px',
                borderBottom: '1px solid var(--color-border-secondary)',
                display: 'flex',
                alignItems: 'flex-start',
                justifyContent: 'space-between',
                gap: 12,
              }}
            >
              <div style={{ minWidth: 0 }}>
                <div style={{ fontSize: 14, fontWeight: 600, marginBottom: 4 }}>
                  {detail?.Title || selected.title}
                </div>
                <div
                  style={{
                    fontSize: 11,
                    color: 'var(--color-text-tertiary)',
                    fontFamily: 'var(--font-mono)',
                  }}
                >
                  {selected.filename || `${selected.name}.md`}
                </div>
              </div>

              <div style={{ display: 'flex', alignItems: 'center', gap: 4, flexShrink: 0 }}>
                <button
                  onClick={() => handleDelete(selected)}
                  disabled={deleting}
                  title="遗忘该记忆"
                  style={{
                    width: 28,
                    height: 28,
                    borderRadius: 'var(--radius-sm)',
                    border: '1px solid var(--color-border-secondary)',
                    color: 'var(--color-error)',
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'center',
                  }}
                >
                  {deleting ? <Loader2 size={13} className="animate-spin" /> : <Trash2 size={13} />}
                </button>
                <button
                  onClick={() => {
                    setSelected(null);
                    setDetail(null);
                  }}
                  title="关闭"
                  style={{
                    width: 28,
                    height: 28,
                    borderRadius: 'var(--radius-sm)',
                    border: '1px solid var(--color-border-secondary)',
                    color: 'var(--color-text-secondary)',
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'center',
                  }}
                >
                  <X size={14} />
                </button>
              </div>
            </div>

            <div style={{ flex: 1, overflowY: 'auto', padding: '16px 18px 32px 18px' }}>
              <div
                style={{
                  fontSize: 12,
                  color: 'var(--color-text-secondary)',
                  padding: '10px 12px',
                  borderRadius: 'var(--radius-sm)',
                  backgroundColor: 'var(--color-bg-container-secondary)',
                  marginBottom: 14,
                  lineHeight: 1.55,
                }}
              >
                {detail?.Description || selected.description}
              </div>

              {detailLoading && (
                <div style={{ padding: '24px 0', textAlign: 'center', color: 'var(--color-text-tertiary)', fontSize: 12 }}>
                  <Loader2 size={16} className="animate-spin" style={{ marginBottom: 6 }} />
                  <div>正在加载正文...</div>
                </div>
              )}

              {detail && !detailLoading && <MarkdownView content={detail.Content || ''} />}
            </div>
          </div>
        </div>
      )}
    </div>
  );
};