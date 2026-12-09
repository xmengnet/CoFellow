import { useState } from 'react';
import { Check, ChevronRight, Copy, Pencil } from 'lucide-react';
import { MarkdownView } from '../../components/MarkdownView';
import { IconButton } from '../../ui/primitives';
import { ProductAvatar } from '../../ui/ProductAvatar';
import { ReasoningBlock } from './ReasoningBlock';
import { ToolCallRow } from './ToolCallRow';
import { WorkingStatusRow } from './WorkingStatusRow';
import { generatedImageSources, rowParts, toolStepOf, userImages, workDurationText } from './model';
import type { HistoryRow } from './model';
import { originHint, originLabel } from '@shared/history';

interface MessageItemProps {
  row: HistoryRow;
  sessionId?: string;
  isGenerating: boolean;
  onEditResend: (messageIndex: number, newText: string) => Promise<void>;
}

function formatClock(value?: string): string {
  if (!value) return '';
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return '';
  return date.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
}

export function MessageItem({ row, sessionId, isGenerating, onEditResend }: MessageItemProps) {
  if (row.kind === 'user') {
    return <UserMessage isGenerating={isGenerating} onEditResend={onEditResend} row={row} />;
  }
  return <AssistantMessage row={row} sessionId={sessionId} />;
}

function UserMessage({
  row,
  isGenerating,
  onEditResend,
}: {
  row: HistoryRow;
  isGenerating: boolean;
  onEditResend: (messageIndex: number, newText: string) => Promise<void>;
}) {
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState(row.text);
  const [copied, setCopied] = useState(false);
  // 跨会话消息不是用户敲的：不提供「编辑并重发」（替别人重写请求没有意义）。
  const fromElsewhere = Boolean(row.origin);
  const messageIndex = row.sourceIndex;
  const canEdit = typeof messageIndex === 'number' && !isGenerating && !fromElsewhere;
  const images = userImages(row.images);

  const copy = () => {
    if (!row.text) return;
    void navigator.clipboard.writeText(row.text);
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1500);
  };

  const submit = async () => {
    const text = draft.trim();
    if (!text || messageIndex === undefined) return;
    setEditing(false);
    await onEditResend(messageIndex, text);
  };

  // 带来源的消息左对齐并加一行头部标签：右对齐气泡等于宣称「这是我说的话」。
  // 这里是最小降级形态（不新建组件），与桌面来源卡同一语义。
  return (
    <div className={fromElsewhere ? 'chat-user chat-user--origin' : 'chat-user'}>
      <div className="chat-user__content">
        {fromElsewhere && (
          <div className="chat-origin-head">
            <span className="chat-origin-head__name">{originLabel(row.origin)}</span>
            <span className="chat-origin-head__hint">{originHint(row.origin)}</span>
          </div>
        )}
        {images.length > 0 && (
          <div className="chat-user__images">
            {images.map((src, index) => (
              <img
                alt={`附件 ${index + 1}`}
                className="chat-user__image"
                key={`${src.slice(0, 32)}_${index}`}
                src={src}
              />
            ))}
          </div>
        )}

        {editing ? (
          <div className="chat-edit">
            <textarea
              autoFocus
              className="chat-edit__textarea"
              rows={Math.min(Math.max(draft.split('\n').length, 2), 10)}
              value={draft}
              onChange={(event) => setDraft(event.target.value)}
              onKeyDown={(event) => {
                if (event.key === 'Enter' && !event.shiftKey) {
                  event.preventDefault();
                  void submit();
                }
                if (event.key === 'Escape') {
                  setDraft(row.text);
                  setEditing(false);
                }
              }}
            />
            <div className="chat-edit__footer">
              <span className="chat-edit__hint">保存后将截断此条之后的历史并重新发送</span>
              <div style={{ display: 'flex', gap: 6 }}>
                <button
                  className="ui-button ui-button--ghost ui-button--sm"
                  type="button"
                  onClick={() => {
                    setDraft(row.text);
                    setEditing(false);
                  }}
                >
                  取消
                </button>
                <button
                  className="ui-button ui-button--primary ui-button--sm"
                  disabled={!draft.trim()}
                  type="button"
                  onClick={() => void submit()}
                >
                  截断并重发
                </button>
              </div>
            </div>
          </div>
        ) : (
          row.text && <div className="chat-user__bubble">{row.text}</div>
        )}

        {!editing && (canEdit || row.text) && (
          <div className="chat-message__actions">
            {canEdit && (
              <IconButton
                label="编辑并重发"
                onClick={() => {
                  setDraft(row.text);
                  setEditing(true);
                }}
              >
                <Pencil size={14} />
              </IconButton>
            )}
            {row.text && (
              <IconButton label={copied ? '已复制' : '复制'} onClick={copy}>
                {copied ? <Check size={14} /> : <Copy size={14} />}
              </IconButton>
            )}
          </div>
        )}
      </div>
    </div>
  );
}

function Images({ sources }: { sources: string[] }) {
  if (sources.length === 0) return null;
  return (
    <div className="chat-message__images">
      {sources.map((src, index) => (
        <img
          alt={`图片 ${index + 1}`}
          className="chat-message__image"
          key={`${src.slice(0, 32)}_${index}`}
          src={src}
        />
      ))}
    </div>
  );
}

function AssistantMessage({ row, sessionId }: { row: HistoryRow; sessionId?: string }) {
  const [copied, setCopied] = useState(false);
  const [workExpanded, setWorkExpanded] = useState(false);
  const text = row.text;
  const time = formatClock(row.createdAt);

  const copy = () => {
    if (!text) return;
    void navigator.clipboard.writeText(text);
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1500);
  };

  const parts = rowParts(row);
  const reasoningParts = parts.filter((part) => part.kind === 'reasoning');
  const toolParts = parts.filter((part) => part.kind === 'tool');
  const contentParts = parts.filter((part) => part.kind !== 'reasoning' && part.kind !== 'tool');
  const hasContentOrTools = contentParts.length > 0 || toolParts.length > 0;

  // 工时：优先用行上的本轮工时（来自 assistant 消息 / 流式活动行）。
  // 历史快照没有该字段时退回「各工具耗时之和」，再退回「几秒」。
  const toolDurationSum = toolParts.reduce((sum, part) => sum + (part.tool.durationMs || 0), 0);
  const durationText = workDurationText(row.durationMs || toolDurationSum);
  // 模型直出图片（Web 独有）：快照里只有主机绝对路径，必须换成 HTTP 路由。
  const generated = generatedImageSources(sessionId, row.artifacts);
  const images = [...userImages(row.images), ...generated];

  return (
    <div aria-live={row.streaming ? 'polite' : undefined} className="chat-message">
      <div className="chat-message__header">
        <ProductAvatar size={28} />
        <span className="chat-message__name">CoFellow</span>
        {time && (
          <time className="chat-message__time" title={row.createdAt}>
            {time}
          </time>
        )}
      </div>

      <div className="chat-message__body">
        {row.streaming ? (
          // 流式生成中：按真实到达顺序平铺思考与执行步骤，底部挂实时计时行。
          <>
            {parts.map((part, index) => {
              if (part.kind === 'reasoning') {
                return (
                  <ReasoningBlock
                    hasTextOrTools={hasContentOrTools}
                    key={`r${index}`}
                    streaming
                    text={part.text}
                  />
                );
              }
              if (part.kind === 'text') {
                return <MarkdownView content={part.text} key={`t${index}`} />;
              }
              return <ToolCallRow key={`tool${index}`} tool={toolStepOf(part.tool)} />;
            })}
            <Images sources={images} />
            <WorkingStatusRow startedAt={row.createdAt} />
          </>
        ) : (
          // 回答完毕：思考单独作为显式卡片展示，工具执行折叠为工作过程，最后呈现正文。
          <>
            {reasoningParts.map((part, index) =>
              part.kind === 'reasoning' ? (
                <ReasoningBlock
                  hasTextOrTools={hasContentOrTools}
                  key={`r${index}`}
                  streaming={false}
                  text={part.text}
                />
              ) : null
            )}

            {toolParts.length > 0 && (
              <div className="chat-work-fold">
                <button
                  className="chat-work-fold-toggle"
                  onClick={() => setWorkExpanded((open) => !open)}
                  title="点击展开/收起工具调用过程"
                  type="button"
                >
                  <span>
                    调用了 {toolParts.length} 个工具 ({durationText})
                  </span>
                  <ChevronRight
                    className="chat-work-chevron"
                    data-open={workExpanded || undefined}
                    size={14}
                    strokeWidth={1.8}
                  />
                </button>
                {workExpanded && (
                  <div className="chat-work-fold-content">
                    {toolParts.map((part, index) =>
                      part.kind === 'tool' ? (
                        <ToolCallRow key={`tool${index}`} tool={toolStepOf(part.tool)} />
                      ) : null
                    )}
                  </div>
                )}
              </div>
            )}

            {contentParts.map((part, index) =>
              part.kind === 'text' ? (
                <MarkdownView content={part.text} key={`t${index}`} />
              ) : null
            )}
            <Images sources={images} />
          </>
        )}
      </div>

      {text && (
        <div className="chat-message__actions">
          <IconButton label={copied ? '已复制' : '复制'} onClick={copy}>
            {copied ? <Check size={14} /> : <Copy size={14} />}
          </IconButton>
        </div>
      )}
    </div>
  );
}
