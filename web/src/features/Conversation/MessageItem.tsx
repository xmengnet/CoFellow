import { useState } from 'react';
import { Check, ChevronRight, Copy, Pencil } from 'lucide-react';
import { MarkdownView } from '../../components/MarkdownView';
import { IconButton } from '../../ui/primitives';
import { ProductAvatar } from '../../ui/ProductAvatar';
import { ReasoningBlock } from './ReasoningBlock';
import { ToolCallRow } from './ToolCallRow';
import { WorkingStatusRow } from './WorkingStatusRow';
import { formatWorkDuration, turnText } from './model';
import type { AssistantTurn, ChatTurn, UserTurn } from './model';

interface MessageItemProps {
  turn: ChatTurn;
  isGenerating: boolean;
  onEditResend: (messageIndex: number, newText: string) => Promise<void>;
}

function formatClock(value?: string): string {
  if (!value) return '';
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return '';
  return date.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
}

export function MessageItem({ turn, isGenerating, onEditResend }: MessageItemProps) {
  if (turn.role === 'user') {
    return (
      <UserMessage
        isGenerating={isGenerating}
        onEditResend={onEditResend}
        turn={turn}
      />
    );
  }
  return <AssistantMessage turn={turn} />;
}

function UserMessage({
  turn,
  isGenerating,
  onEditResend,
}: {
  turn: UserTurn;
  isGenerating: boolean;
  onEditResend: (messageIndex: number, newText: string) => Promise<void>;
}) {
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState(turn.text);
  const [copied, setCopied] = useState(false);
  const canEdit = typeof turn.messageIndex === 'number' && !isGenerating;

  const copy = () => {
    if (!turn.text) return;
    void navigator.clipboard.writeText(turn.text);
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1500);
  };

  const submit = async () => {
    const text = draft.trim();
    if (!text || turn.messageIndex === undefined) return;
    setEditing(false);
    await onEditResend(turn.messageIndex, text);
  };

  return (
    <div className="chat-user">
      <div className="chat-user__content">
        {turn.images.length > 0 && (
          <div className="chat-user__images">
            {turn.images.map((src, index) => (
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
                  setDraft(turn.text);
                  setEditing(false);
                }
              }}
            />
            <div className="chat-edit__footer">
              <span className="chat-edit__hint">
                保存后将截断此条之后的历史并重新发送
              </span>
              <div style={{ display: 'flex', gap: 6 }}>
                <button
                  className="ui-button ui-button--ghost ui-button--sm"
                  type="button"
                  onClick={() => {
                    setDraft(turn.text);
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
          turn.text && <div className="chat-user__bubble">{turn.text}</div>
        )}

        {!editing && (canEdit || turn.text) && (
          <div className="chat-message__actions">
            {canEdit && (
              <IconButton
                label="编辑并重发"
                onClick={() => {
                  setDraft(turn.text);
                  setEditing(true);
                }}
              >
                <Pencil size={14} />
              </IconButton>
            )}
            {turn.text && (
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

function AssistantMessage({ turn }: { turn: AssistantTurn }) {
  const [copied, setCopied] = useState(false);
  const [workExpanded, setWorkExpanded] = useState(false);
  const text = turnText(turn);
  const time = formatClock(turn.createdAt);

  const copy = () => {
    if (!text) return;
    void navigator.clipboard.writeText(text);
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1500);
  };

  const reasoningBlocks = turn.blocks.filter((b) => b.kind === 'reasoning');
  const toolBlocks = turn.blocks.filter((b) => b.kind === 'tool');
  const contentBlocks = turn.blocks.filter((b) => b.kind === 'text' || b.kind === 'images');
  const hasContentOrTools = contentBlocks.length > 0 || toolBlocks.length > 0;

  const durationMs =
    turn.durationMs ||
    (turn.blocks.reduce(
      (sum, b) => sum + (b.kind === 'tool' ? (b.tool.durationMs || 0) : 0),
      0
    ) || undefined);
  const durationText = formatWorkDuration(durationMs);

  return (
    <div
      aria-live={turn.isStreaming ? 'polite' : undefined}
      className="chat-message"
    >
      <div className="chat-message__header">
        <ProductAvatar size={28} />
        <span className="chat-message__name">CoFellow</span>
        {time && (
          <time className="chat-message__time" title={turn.createdAt}>
            {time}
          </time>
        )}
      </div>

      <div className="chat-message__body">
        {turn.isStreaming ? (
          // 流式生成中：平铺展示思考与执行步骤，底部挂载「工作中 X.X 秒」实时计时行
          <>
            {turn.blocks.map((block) => {
              if (block.kind === 'reasoning') {
                return (
                  <ReasoningBlock
                    hasTextOrTools={hasContentOrTools}
                    key={block.id}
                    streaming={block.streaming}
                    text={block.text}
                  />
                );
              }
              if (block.kind === 'text') {
                return <MarkdownView key={block.id} content={block.text} />;
              }
              if (block.kind === 'images') {
                return (
                  <div className="chat-message__images" key={block.id}>
                    {block.images.map((src, index) => (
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
              return <ToolCallRow key={block.id} tool={block.tool} />;
            })}
            <WorkingStatusRow startedAt={turn.createdAt} />
          </>
        ) : (
          // 回答完毕：思考过程单独作为显式卡片展示，工具执行折叠为工作过程，最后呈现正文回答
          <>
            {reasoningBlocks.map((block) => (
              <ReasoningBlock
                hasTextOrTools={hasContentOrTools}
                key={block.id}
                streaming={false}
                text={block.text}
              />
            ))}

            {toolBlocks.length > 0 && (
              <div className="chat-work-fold">
                <button
                  type="button"
                  className="chat-work-fold-toggle"
                  onClick={() => setWorkExpanded((open) => !open)}
                  title="点击展开/收起工具调用过程"
                >
                  <span>调用了 {toolBlocks.length} 个工具 ({durationText})</span>
                  <ChevronRight
                    className="chat-work-chevron"
                    data-open={workExpanded || undefined}
                    size={14}
                    strokeWidth={1.8}
                  />
                </button>
                {workExpanded && (
                  <div className="chat-work-fold-content">
                    {toolBlocks.map((block) => (
                      <ToolCallRow key={block.id} tool={block.tool} />
                    ))}
                  </div>
                )}
              </div>
            )}

            {contentBlocks.map((block) => {
              if (block.kind === 'text') {
                return <MarkdownView key={block.id} content={block.text} />;
              }
              return (
                <div className="chat-message__images" key={block.id}>
                  {block.images.map((src, index) => (
                    <img
                      alt={`图片 ${index + 1}`}
                      className="chat-message__image"
                      key={`${src.slice(0, 32)}_${index}`}
                      src={src}
                    />
                  ))}
                </div>
              );
            })}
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
