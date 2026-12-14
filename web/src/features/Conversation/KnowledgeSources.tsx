import { useEffect, useState } from 'react';
import { Dialog } from '@base-ui/react/dialog';
import { X } from 'lucide-react';

import { collectKnowledgeCitations, referencedKnowledgeCitations } from '@shared/knowledge-citations';

import { api } from '../../services/api';
import type { KnowledgeChunk } from '../../types';
import type { RowPart } from './model';

/**
 * KnowledgeSources 在回答正文下方渲染「引用来源」列表，点击来源打开片段原文弹层。
 *
 * 与桌面 renderKnowledgeSources 同语义：只列正文真正引用到、且有 kb_search 工具结果
 * 支撑的片段（编号 + 标题）。解析逻辑在 @shared/knowledge-citations，两端复用；
 * 片段原文走后端 `GET /api/knowledge/chunks/{id}`（与桌面 OpenKnowledgeCitation 同源）。
 */
export function KnowledgeSources({ parts }: { parts: RowPart[] }) {
  const [active, setActive] = useState<{ id: string; title: string } | null>(null);
  const tools = parts
    .filter((p): p is Extract<RowPart, { kind: 'tool' }> => p.kind === 'tool')
    .map((p) => ({ toolName: p.tool.name, output: p.tool.output }));
  const refs = collectKnowledgeCitations(tools);
  const texts = parts
    .filter((p): p is Extract<RowPart, { kind: 'text' }> => p.kind === 'text')
    .map((p) => p.text);
  const cites = referencedKnowledgeCitations(texts, refs);
  if (cites.length === 0) return null;

  return (
    <>
      <div className="chat-knowledge-sources">
        <div className="chat-knowledge-sources__label">引用来源</div>
        <div className="chat-knowledge-sources__chips">
          {cites.map((cite) => (
            <button
              type="button"
              className="chat-knowledge-sources__chip"
              key={cite.id}
              onClick={() => setActive({ id: cite.id, title: cite.title })}
            >
              {cite.title ? `${cite.num}. ${cite.title}` : String(cite.num)}
            </button>
          ))}
        </div>
      </div>
      <KnowledgeChunkDialog active={active} onClose={() => setActive(null)} />
    </>
  );
}

function KnowledgeChunkDialog({
  active,
  onClose,
}: {
  active: { id: string; title: string } | null;
  onClose: () => void;
}) {
  const [chunk, setChunk] = useState<KnowledgeChunk | null>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!active) return;
    let cancelled = false;
    setChunk(null);
    setError(null);
    api
      .getKnowledgeChunk(active.id)
      .then((value) => {
        if (!cancelled) setChunk(value);
      })
      .catch(() => {
        if (!cancelled) setError('片段已不存在（资料可能被删除或重建过索引）');
      });
    return () => {
      cancelled = true;
    };
  }, [active]);

  return (
    <Dialog.Root open={active != null} onOpenChange={(open) => (!open ? onClose() : undefined)}>
      <Dialog.Portal>
        <Dialog.Backdrop className="ui-dialog-backdrop md-diagram-backdrop" />
        <Dialog.Popup className="chat-kb-chunk-popup">
          <div className="chat-kb-chunk-popup__header">
            <Dialog.Title className="chat-kb-chunk-popup__title">
              {active?.title || '知识库片段'}
            </Dialog.Title>
            <button
              type="button"
              className="chat-kb-chunk-popup__close"
              onClick={onClose}
              aria-label="关闭"
            >
              <X size={16} />
            </button>
          </div>
          {chunk ? (
            <div className="chat-kb-chunk-popup__meta">
              片段 #{chunk.index} · 字节 {chunk.char_start}-{chunk.char_end}
            </div>
          ) : null}
          <div className="chat-kb-chunk-popup__body">
            {error ? (
              <div className="chat-kb-chunk-popup__error">{error}</div>
            ) : chunk ? (
              <pre className="chat-kb-chunk-popup__text">{chunk.text}</pre>
            ) : (
              <div className="chat-kb-chunk-popup__loading">加载中…</div>
            )}
          </div>
        </Dialog.Popup>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
