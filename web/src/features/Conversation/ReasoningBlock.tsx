import { useEffect, useState, useMemo } from 'react';
import { BrainCircuit, ChevronDown, ChevronRight } from 'lucide-react';
import { MarkdownView } from '../../components/MarkdownView';

interface ReasoningBlockProps {
  text: string;
  streaming: boolean;
  hasTextOrTools?: boolean;
}

export function ReasoningBlock({ text, streaming, hasTextOrTools }: ReasoningBlockProps) {
  // 流式且正文/工具未开始时默认展开；一旦正文出来或生成完毕，默认收起
  const [expanded, setExpanded] = useState<boolean>(() => streaming && !hasTextOrTools);

  useEffect(() => {
    if (streaming && !hasTextOrTools) {
      setExpanded(true);
    } else if (hasTextOrTools) {
      setExpanded(false);
    }
  }, [streaming, hasTextOrTools]);

  if (!text) return null;

  const summary = useMemo(() => {
    if (streaming) return '正在思考…';
    const charCount = text.length;
    if (charCount > 1000) {
      return `深度思考 (${(charCount / 1000).toFixed(1)}k 字)`;
    }
    return `深度思考 (${charCount} 字)`;
  }, [streaming, text]);

  return (
    <div className="chat-reasoning" data-streaming={streaming || undefined}>
      <button
        aria-expanded={expanded}
        className="chat-reasoning__toggle"
        onClick={() => setExpanded((open) => !open)}
        title={expanded ? '收起思考过程' : '展开查看完整思考过程'}
        type="button"
      >
        <BrainCircuit
          className={streaming ? 'animate-pulse' : ''}
          size={14}
          style={{ color: streaming ? 'var(--color-primary)' : 'var(--color-text-tertiary)' }}
        />
        <span className="chat-reasoning__label">{summary}</span>
        <span className="chat-reasoning__chevron">
          {expanded ? <ChevronDown size={13} /> : <ChevronRight size={13} />}
        </span>
      </button>
      {expanded && (
        <div className="chat-reasoning__content">
          <div className="chat-reasoning__scroll">
            <MarkdownView content={text} variant="reasoning" />
          </div>
        </div>
      )}
    </div>
  );
}
