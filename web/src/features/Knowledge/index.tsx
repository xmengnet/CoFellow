import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  BookOpen,
  Check,
  FileText,
  Loader2,
  Plus,
  RefreshCw,
  Search,
  Trash2,
  Upload,
  X,
} from 'lucide-react';
import { api } from '../../services/api';
import type {
  KnowledgeBase,
  KnowledgeBaseEntry,
  KnowledgeHit,
  KnowledgeItem,
} from '../../types';
import { ConfirmDialog, toast } from '../../ui/primitives';
import { MarkdownView } from '../../components/MarkdownView';

/** knowledgeSubtitle 把统计折成一句话：「12 条 · 2 索引中」。 */
function knowledgeSubtitle(base: { stats?: KnowledgeBaseEntry['stats'] }): string {
  const st = base.stats;
  if (!st || st.total === 0) return '空库';
  const parts = [`${st.total} 条`];
  if (st.indexing > 0) parts.push(`${st.indexing} 索引中`);
  if (st.failed > 0) parts.push(`${st.failed} 失败`);
  return parts.join(' · ');
}

/** formatBytes 把字节数折成人读体积。 */
function formatBytes(n: number): string {
  if (!n || n <= 0) return '0 B';
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

/** itemSubtitle 是条目行的副标题：类型 · 体积 · 状态。 */
function itemSubtitle(item: KnowledgeItem): string {
  const parts = [item.item_type === 'file' ? '文件' : '笔记', formatBytes(item.size_bytes)];
  if (item.status === 'failed') parts.push('索引失败');
  else if (item.status === 'indexing') parts.push(`${item.progress}%`);
  else if (item.embedding_error) parts.push('仅 BM25');
  return parts.join(' · ');
}

/**
 * KnowledgeView 是知识库管理页（Web 端）。
 *
 * 与手机端同一批接口（internal/webapi/handlers_knowledge.go），
 * 功能面对齐：建库 / 看条目 / 导入（文件与手写笔记）/ 召回测试 / 重建索引 / 删除。
 *
 * 布局是「左列表 + 右详情」两栏，而手机是两级页面：Web 有横向空间，
 * 来回跳转会丢掉「现在在哪个库」的上下文。
 */
export function KnowledgeView() {
  const [bases, setBases] = useState<KnowledgeBaseEntry[]>([]);
  const [activeId, setActiveId] = useState<string | null>(null);
  const [basesLoading, setBasesLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [creating, setCreating] = useState(false);
  const [newName, setNewName] = useState('');
  const [createBusy, setCreateBusy] = useState(false);

  const loadBases = useCallback(async () => {
    setError(null);
    try {
      const list = await api.listKnowledgeBases();
      setBases(list);
      // 首次加载自动选中第一个库：进来就看到内容，比一块空面板有用。
      setActiveId((current) => current ?? list[0]?.id ?? null);
    } catch (err: any) {
      setError(err.message || '读取知识库失败');
    } finally {
      setBasesLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadBases();
  }, [loadBases]);

  const submitCreate = async () => {
    const name = newName.trim();
    if (!name) return;
    setCreateBusy(true);
    try {
      const created = await api.createKnowledgeBase(name);
      setNewName('');
      setCreating(false);
      await loadBases();
      setActiveId(created.id);
    } catch (err: any) {
      toast(err.message || '新建知识库失败', 'error');
    } finally {
      setCreateBusy(false);
    }
  };

  // 删除走二次确认对话框而不是 window.confirm：后者是浏览器原生弹窗，
  // 与整套自绘 UI 不同源（主题、暗色、键盘焦点全都不一致）。
  const [deleteTarget, setDeleteTarget] = useState<KnowledgeBaseEntry | null>(null);

  const confirmDeleteBase = async () => {
    if (!deleteTarget) return;
    try {
      await api.deleteKnowledgeBase(deleteTarget.id);
      if (activeId === deleteTarget.id) setActiveId(null);
      await loadBases();
      toast('知识库已删除');
    } catch (err: any) {
      toast(err.message || '删除失败', 'error');
      throw err;
    }
  };

  const active = bases.find((item) => item.id === activeId) ?? null;

  return (
    <div style={{ flex: 1, height: '100%', display: 'flex', minHeight: 0 }}>
      {/* 左：库列表 */}
      <aside
        style={{
          width: 268,
          flexShrink: 0,
          borderRight: '1px solid var(--color-border-secondary)',
          display: 'flex',
          flexDirection: 'column',
          minHeight: 0,
        }}
      >
        <div
          style={{
            padding: '16px 16px 12px',
            display: 'flex',
            alignItems: 'center',
            gap: 8,
            borderBottom: '1px solid var(--color-border-secondary)',
          }}
        >
          <BookOpen size={16} style={{ color: 'var(--color-primary)' }} />
          <span style={{ fontSize: 14, fontWeight: 600, flex: 1 }}>知识库</span>
          <button
            aria-label="刷新"
            onClick={() => {
              setBasesLoading(true);
              void loadBases();
            }}
            style={iconBtnStyle}
            title="刷新"
            type="button"
          >
            <RefreshCw className={basesLoading ? 'ui-spin' : undefined} size={13} />
          </button>
          <button
            aria-label="新建知识库"
            onClick={() => setCreating(true)}
            style={iconBtnStyle}
            title="新建知识库"
            type="button"
          >
            <Plus size={14} />
          </button>
        </div>

        {creating && (
          <div
            style={{
              padding: 12,
              borderBottom: '1px solid var(--color-border-secondary)',
              display: 'flex',
              flexDirection: 'column',
              gap: 8,
            }}
          >
            <input
              autoFocus
              onChange={(event) => setNewName(event.target.value)}
              onKeyDown={(event) => {
                if (event.key === 'Enter') void submitCreate();
                if (event.key === 'Escape') {
                  setCreating(false);
                  setNewName('');
                }
              }}
              placeholder="知识库名称"
              style={inputStyle}
              value={newName}
            />
            <div style={{ display: 'flex', gap: 8, justifyContent: 'flex-end' }}>
              <button
                className="ui-button ui-button--ghost ui-button--sm"
                onClick={() => {
                  setCreating(false);
                  setNewName('');
                }}
                type="button"
              >
                取消
              </button>
              <button
                className="ui-button ui-button--primary ui-button--sm"
                disabled={createBusy || !newName.trim()}
                onClick={() => void submitCreate()}
                type="button"
              >
                {createBusy ? '创建中…' : '创建'}
              </button>
            </div>
          </div>
        )}

        <div style={{ flex: 1, overflowY: 'auto', padding: 8 }}>
          {basesLoading && bases.length === 0 && (
            <div style={centeredHintStyle}>
              <Loader2 className="ui-spin" size={16} />
            </div>
          )}
          {!basesLoading && error && (
            <div style={centeredHintStyle}>
              <span style={{ color: 'var(--color-error)', fontSize: 12, textAlign: 'center' }}>
                {error}
              </span>
            </div>
          )}
          {!basesLoading && !error && bases.length === 0 && (
            <div style={centeredHintStyle}>
              <BookOpen size={24} style={{ color: 'var(--color-text-quaternary)' }} />
              <span style={{ fontSize: 12, color: 'var(--color-text-tertiary)', marginTop: 8 }}>
                还没有知识库
              </span>
              <span style={{ fontSize: 11, color: 'var(--color-text-quaternary)', marginTop: 2 }}>
                新建一个，再往里导入笔记或文件
              </span>
            </div>
          )}
          {bases.map((base) => (
            <div
              key={base.id}
              onClick={() => setActiveId(base.id)}
              role="button"
              style={{
                padding: '8px 10px',
                borderRadius: 'var(--radius-sm)',
                marginBottom: 2,
                cursor: 'pointer',
                background:
                  base.id === activeId ? 'var(--color-fill-tertiary)' : 'transparent',
              }}
            >
              <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                <span
                  style={{
                    fontSize: 13,
                    fontWeight: base.id === activeId ? 600 : 500,
                    flex: 1,
                    overflow: 'hidden',
                    textOverflow: 'ellipsis',
                    whiteSpace: 'nowrap',
                  }}
                >
                  {base.name}
                </span>
                <button
                  aria-label="删除知识库"
                  onClick={(event) => {
                    event.stopPropagation();
                    setDeleteTarget(base);
                  }}
                  style={{ ...iconBtnStyle, width: 22, height: 22, border: 'none' }}
                  title="删除知识库"
                  type="button"
                >
                  <Trash2 size={12} />
                </button>
              </div>
              <div style={{ fontSize: 11, color: 'var(--color-text-tertiary)', marginTop: 2 }}>
                {knowledgeSubtitle(base)}
              </div>
            </div>
          ))}
        </div>
      </aside>

      {/* 右：详情 */}
      <div style={{ flex: 1, minWidth: 0, overflowY: 'auto' }}>
        {active ? (
          // key 用库 id：切库时组件重建，查询/命中/输入框自然重置，
          // 不用在每个 state 上手写一遍清理逻辑。
          <KnowledgeDetail base={active} key={active.id} onChanged={loadBases} />
        ) : (
          <div style={{ ...centeredHintStyle, height: '100%' }}>
            <span style={{ fontSize: 12, color: 'var(--color-text-tertiary)' }}>
              从左侧选择一个知识库
            </span>
          </div>
        )}
      </div>

      <ConfirmDialog
        danger
        confirmLabel="删除知识库"
        description={
          deleteTarget
            ? `库内 ${deleteTarget.stats.total} 条资料与索引会一并删除，不可恢复。`
            : undefined
        }
        open={deleteTarget !== null}
        title={deleteTarget ? `删除「${deleteTarget.name}」` : '删除知识库'}
        onConfirm={confirmDeleteBase}
        onOpenChange={(next) => {
          if (!next) setDeleteTarget(null);
        }}
      />
    </div>
  );
}

/**
 * KnowledgeDetail 是单个库的详情：导入 / 条目 / 召回测试 / 重建索引。
 *
 * 每次切换库都是一个新实例（外层用它自己的 id 做 key），
 * 这样状态（查询、命中、输入框）自然重置，不用手写清理逻辑。
 */
function KnowledgeDetail({ base, onChanged }: { base: KnowledgeBase; onChanged: () => Promise<void> }) {
  const [items, setItems] = useState<KnowledgeItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [importing, setImporting] = useState(false);
  const [reindexing, setReindexing] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);

  // 召回测试
  const [query, setQuery] = useState('');
  const [lexical, setLexical] = useState(false);
  const [searching, setSearching] = useState(false);
  const [hits, setHits] = useState<KnowledgeHit[] | null>(null);

  // 手写笔记
  const [noteOpen, setNoteOpen] = useState(false);
  const [noteTitle, setNoteTitle] = useState('');
  const [noteContent, setNoteContent] = useState('');
  const [noteBusy, setNoteBusy] = useState(false);

  // 条目全文预览
  const [preview, setPreview] = useState<KnowledgeItem | null>(null);

  const loadItems = useCallback(async () => {
    setLoading(true);
    try {
      setItems(await api.listKnowledgeItems(base.id));
    } catch (err: any) {
      toast(err.message || '读取条目失败', 'error');
    } finally {
      setLoading(false);
    }
  }, [base.id]);

  useEffect(() => {
    void loadItems();
  }, [loadItems]);

  const importFile = async (file: File) => {
    setImporting(true);
    setNotice(null);
    try {
      const result = await api.importKnowledgeFile(base.id, file);
      const failed = result.failed?.length ?? 0;
      setNotice(
        failed > 0
          ? `已导入 ${result.added} 条，${failed} 条失败：${result.failed?.[0] ?? ''}`
          : `已导入 ${result.added} 条`
      );
      await loadItems();
      await onChanged();
    } catch (err: any) {
      toast(err.message || '导入失败', 'error');
    } finally {
      setImporting(false);
    }
  };

  const submitNote = async () => {
    const title = noteTitle.trim();
    if (!title || !noteContent.trim()) return;
    setNoteBusy(true);
    try {
      await api.importKnowledgeText(base.id, title, noteContent);
      setNoteOpen(false);
      setNoteTitle('');
      setNoteContent('');
      await loadItems();
      await onChanged();
    } catch (err: any) {
      toast(err.message || '保存笔记失败', 'error');
    } finally {
      setNoteBusy(false);
    }
  };

  const runSearch = async () => {
    const text = query.trim();
    if (!text) return;
    setSearching(true);
    try {
      setHits(await api.searchKnowledgeBase(base.id, text, { lexical }));
    } catch (err: any) {
      toast(err.message || '检索失败', 'error');
    } finally {
      setSearching(false);
    }
  };

  const reindex = async () => {
    setReindexing(true);
    setNotice(null);
    try {
      const result = await api.reindexKnowledgeBase(base.id);
      setNotice(
        result.skipped
          ? result.message || '未配置嵌入模型，已跳过向量重建（FTS 检索仍可用）'
          : '向量索引已重建'
      );
      await loadItems();
      await onChanged();
    } catch (err: any) {
      toast(err.message || '重建索引失败', 'error');
    } finally {
      setReindexing(false);
    }
  };

  const [deleteItemTarget, setDeleteItemTarget] = useState<KnowledgeItem | null>(null);

  const confirmDeleteItem = async () => {
    if (!deleteItemTarget) return;
    try {
      await api.deleteKnowledgeItem(deleteItemTarget.id);
      if (preview?.id === deleteItemTarget.id) setPreview(null);
      await loadItems();
      await onChanged();
      toast('资料已删除');
    } catch (err: any) {
      toast(err.message || '删除失败', 'error');
      throw err;
    }
  };

  const openPreview = async (item: KnowledgeItem) => {
    try {
      setPreview(await api.getKnowledgeItem(item.id));
    } catch (err: any) {
      toast(err.message || '读取全文失败', 'error');
    }
  };

  const embeddingReady = useMemo(() => Boolean(base.embedding_model), [base.embedding_model]);

  return (
    <div style={{ padding: '20px 24px 48px', maxWidth: 900 }}>
      <div style={{ display: 'flex', alignItems: 'baseline', gap: 10, marginBottom: 4 }}>
        <h2 style={{ fontSize: 17, fontWeight: 600, margin: 0 }}>{base.name}</h2>
        <span style={{ fontSize: 11, color: 'var(--color-text-tertiary)' }}>
          {base.description || '未填写描述'}
        </span>
      </div>
      <p style={{ fontSize: 11, color: 'var(--color-text-quaternary)', margin: '0 0 16px' }}>
        分块 {base.chunk_size}/{base.chunk_overlap} · TopK {base.top_k} · 阈值{' '}
        {base.threshold.toFixed(2)} ·{' '}
        {embeddingReady ? `嵌入 ${base.embedding_model}` : '未配置嵌入模型（仅 BM25）'}
      </p>

      <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap', marginBottom: 16 }}>
        <input
          accept=".txt,.md,.markdown,.pdf,.docx,.csv,.json,.html"
          hidden
          onChange={(event) => {
            const file = event.target.files?.[0];
            if (file) void importFile(file);
            event.target.value = '';
          }}
          ref={fileInputRef}
          type="file"
        />
        <button
          className="ui-button ui-button--primary ui-button--sm"
          disabled={importing}
          onClick={() => fileInputRef.current?.click()}
          type="button"
        >
          {importing ? <Loader2 className="ui-spin" size={13} /> : <Upload size={13} />}
          <span style={{ marginLeft: 5 }}>导入文件</span>
        </button>
        <button
          className="ui-button ui-button--ghost ui-button--sm"
          onClick={() => setNoteOpen(true)}
          type="button"
        >
          <FileText size={13} />
          <span style={{ marginLeft: 5 }}>手写笔记</span>
        </button>
        <button
          className="ui-button ui-button--ghost ui-button--sm"
          disabled={reindexing || !embeddingReady}
          onClick={() => void reindex()}
          title={embeddingReady ? '重建向量索引' : '未配置嵌入模型'}
          type="button"
        >
          {reindexing ? <Loader2 className="ui-spin" size={13} /> : <RefreshCw size={13} />}
          <span style={{ marginLeft: 5 }}>重建索引</span>
        </button>
      </div>

      {notice && (
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: 8,
            padding: '8px 10px',
            marginBottom: 16,
            borderRadius: 'var(--radius-sm)',
            background: 'var(--color-fill-quaternary)',
            fontSize: 12,
            color: 'var(--color-text-secondary)',
          }}
        >
          <Check size={12} style={{ color: 'var(--color-success)' }} />
          <span style={{ flex: 1 }}>{notice}</span>
          <button
            aria-label="关闭提示"
            onClick={() => setNotice(null)}
            style={{ ...iconBtnStyle, width: 20, height: 20, border: 'none' }}
            type="button"
          >
            <X size={11} />
          </button>
        </div>
      )}

      {noteOpen && (
        <div
          style={{
            border: '1px solid var(--color-border-secondary)',
            borderRadius: 'var(--radius-md)',
            padding: 14,
            marginBottom: 16,
            display: 'flex',
            flexDirection: 'column',
            gap: 10,
          }}
        >
          <input
            autoFocus
            onChange={(event) => setNoteTitle(event.target.value)}
            placeholder="标题"
            style={inputStyle}
            value={noteTitle}
          />
          <textarea
            onChange={(event) => setNoteContent(event.target.value)}
            placeholder="正文（支持 Markdown）"
            rows={8}
            style={{ ...inputStyle, resize: 'vertical', fontFamily: 'inherit' }}
            value={noteContent}
          />
          <div style={{ display: 'flex', gap: 8, justifyContent: 'flex-end' }}>
            <button
              className="ui-button ui-button--ghost ui-button--sm"
              onClick={() => setNoteOpen(false)}
              type="button"
            >
              取消
            </button>
            <button
              className="ui-button ui-button--primary ui-button--sm"
              disabled={noteBusy || !noteTitle.trim() || !noteContent.trim()}
              onClick={() => void submitNote()}
              type="button"
            >
              {noteBusy ? '保存中…' : '保存'}
            </button>
          </div>
        </div>
      )}

      {/* 召回测试 */}
      <div
        style={{
          border: '1px solid var(--color-border-secondary)',
          borderRadius: 'var(--radius-md)',
          padding: 14,
          marginBottom: 16,
        }}
      >
        <div style={{ display: 'flex', alignItems: 'center', gap: 8, marginBottom: 10 }}>
          <Search size={13} style={{ color: 'var(--color-text-tertiary)' }} />
          <span style={{ fontSize: 13, fontWeight: 600, flex: 1 }}>召回测试</span>
          <label style={{ display: 'inline-flex', alignItems: 'center', gap: 5, fontSize: 11 }}>
            <input
              checked={lexical}
              onChange={(event) => setLexical(event.target.checked)}
              type="checkbox"
            />
            仅 BM25（对照）
          </label>
        </div>
        <div style={{ display: 'flex', gap: 8 }}>
          <input
            onChange={(event) => setQuery(event.target.value)}
            onKeyDown={(event) => {
              if (event.key === 'Enter') void runSearch();
            }}
            placeholder="输入一段话，看会召回哪些片段"
            style={{ ...inputStyle, flex: 1 }}
            value={query}
          />
          <button
            className="ui-button ui-button--primary ui-button--sm"
            disabled={searching || !query.trim()}
            onClick={() => void runSearch()}
            type="button"
          >
            {searching ? '检索中…' : '检索'}
          </button>
        </div>

        {hits !== null && (
          <div style={{ marginTop: 12 }}>
            {hits.length === 0 ? (
              <span style={{ fontSize: 12, color: 'var(--color-text-tertiary)' }}>
                没有命中。可能是阈值太高，或这批资料与查询确实无关。
              </span>
            ) : (
              hits.map((hit) => (
                <div
                  key={hit.chunk_id}
                  style={{
                    padding: '8px 10px',
                    borderRadius: 'var(--radius-sm)',
                    background: 'var(--color-fill-quaternary)',
                    marginBottom: 6,
                  }}
                >
                  <div
                    style={{
                      display: 'flex',
                      alignItems: 'center',
                      gap: 6,
                      fontSize: 11,
                      color: 'var(--color-text-tertiary)',
                      marginBottom: 4,
                    }}
                  >
                    <span style={{ fontWeight: 600, color: 'var(--color-text-secondary)' }}>
                      {hit.title}
                    </span>
                    <span>#{hit.index}</span>
                    <span style={{ flex: 1 }} />
                    {hit.source && <span>{hit.source}</span>}
                    {hit.reranked && <span>重排</span>}
                    <span>{hit.score.toFixed(3)}</span>
                  </div>
                  <div
                    style={{
                      fontSize: 12,
                      lineHeight: 1.6,
                      color: 'var(--color-text-secondary)',
                      whiteSpace: 'pre-wrap',
                      wordBreak: 'break-word',
                    }}
                  >
                    {hit.text}
                  </div>
                </div>
              ))
            )}
          </div>
        )}
      </div>

      {/* 条目列表 */}
      <div style={{ fontSize: 13, fontWeight: 600, marginBottom: 8 }}>
        资料 {items.length > 0 && `(${items.length})`}
      </div>
      {loading && items.length === 0 ? (
        <div style={centeredHintStyle}>
          <Loader2 className="ui-spin" size={16} />
        </div>
      ) : items.length === 0 ? (
        <div style={centeredHintStyle}>
          <span style={{ fontSize: 12, color: 'var(--color-text-tertiary)' }}>
            还没有资料。导入文件或手写一条笔记。
          </span>
        </div>
      ) : (
        items.map((item) => (
          <div
            key={item.id}
            style={{
              display: 'flex',
              alignItems: 'center',
              gap: 10,
              padding: '9px 10px',
              borderRadius: 'var(--radius-sm)',
              border: '1px solid var(--color-border-secondary)',
              marginBottom: 6,
            }}
          >
            <FileText size={13} style={{ color: 'var(--color-text-tertiary)', flexShrink: 0 }} />
            <div
              onClick={() => void openPreview(item)}
              role="button"
              style={{ flex: 1, minWidth: 0, cursor: 'pointer' }}
            >
              <div
                style={{
                  fontSize: 13,
                  overflow: 'hidden',
                  textOverflow: 'ellipsis',
                  whiteSpace: 'nowrap',
                }}
              >
                {item.title}
              </div>
              <div style={{ fontSize: 11, color: 'var(--color-text-tertiary)', marginTop: 1 }}>
                {itemSubtitle(item)}
                {item.error && ` · ${item.error}`}
              </div>
            </div>
            <button
              aria-label="删除资料"
              onClick={() => setDeleteItemTarget(item)}
              style={{ ...iconBtnStyle, width: 24, height: 24, border: 'none' }}
              title="删除"
              type="button"
            >
              <Trash2 size={12} />
            </button>
          </div>
        ))
      )}

      <ConfirmDialog
        danger
        confirmLabel="删除资料"
        description={
          deleteItemTarget
            ? `「${deleteItemTarget.title}」的分块与向量会一并删除。`
            : undefined
        }
        open={deleteItemTarget !== null}
        title="删除资料"
        onConfirm={confirmDeleteItem}
        onOpenChange={(next) => {
          if (!next) setDeleteItemTarget(null);
        }}
      />

      {preview && (
        <div
          style={{
            position: 'fixed',
            inset: 0,
            background: 'rgba(0,0,0,0.4)',
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center',
            zIndex: 100,
          }}
        >
          <div
            style={{
              width: 'min(860px, 90vw)',
              maxHeight: '82vh',
              display: 'flex',
              flexDirection: 'column',
              background: 'var(--color-bg-elevated)',
              borderRadius: 'var(--radius-lg)',
              overflow: 'hidden',
            }}
          >
            <div
              style={{
                display: 'flex',
                alignItems: 'center',
                gap: 8,
                padding: '12px 16px',
                borderBottom: '1px solid var(--color-border-secondary)',
              }}
            >
              <span style={{ fontSize: 14, fontWeight: 600, flex: 1, minWidth: 0 }}>
                {preview.title}
              </span>
              <button
                aria-label="关闭"
                onClick={() => setPreview(null)}
                style={iconBtnStyle}
                type="button"
              >
                <X size={14} />
              </button>
            </div>
            <div style={{ padding: 16, overflowY: 'auto', flex: 1 }}>
              <MarkdownView content={preview.content || '（没有正文）'} />
            </div>
          </div>
        </div>
      )}
    </div>
  );
}

const inputStyle: React.CSSProperties = {
  padding: '7px 10px',
  borderRadius: 'var(--radius-sm)',
  border: '1px solid var(--color-border-secondary)',
  background: 'var(--color-fill-quaternary)',
  color: 'var(--color-text)',
  fontSize: 13,
  outline: 'none',
};

const iconBtnStyle: React.CSSProperties = {
  width: 26,
  height: 26,
  borderRadius: 'var(--radius-sm)',
  border: '1px solid var(--color-border-secondary)',
  color: 'var(--color-text-secondary)',
  background: 'transparent',
  display: 'inline-flex',
  alignItems: 'center',
  justifyContent: 'center',
  cursor: 'pointer',
};

const centeredHintStyle: React.CSSProperties = {
  display: 'flex',
  flexDirection: 'column',
  alignItems: 'center',
  justifyContent: 'center',
  padding: '32px 16px',
  gap: 4,
};
