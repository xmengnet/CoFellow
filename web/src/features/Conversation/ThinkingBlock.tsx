import React, { useState } from 'react';
import { ChevronDown, ChevronRight, BrainCircuit } from 'lucide-react';

interface ThinkingBlockProps {
  content: string;
  isStreaming?: boolean;
}

export const ThinkingBlock: React.FC<ThinkingBlockProps> = ({
  content,
  isStreaming = false,
}) => {
  const [expanded, setExpanded] = useState<boolean>(true);

  if (!content && !isStreaming) return null;

  return (
    <div
      style={{
        margin: '8px 0 12px 0',
        borderRadius: 'var(--radius-md)',
        backgroundColor: 'var(--color-bg-container-secondary)',
        border: '1px solid var(--color-border)',
        overflow: 'hidden',
      }}
    >
      {/* 头部点击折叠栏 */}
      <div
        onClick={() => setExpanded(!expanded)}
        style={{
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          padding: '8px 12px',
          cursor: 'pointer',
          userSelect: 'none',
          fontSize: 13,
          color: 'var(--color-text-secondary)',
        }}
      >
        <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
          <BrainCircuit
            size={16}
            color={isStreaming ? 'var(--color-primary)' : 'var(--color-text-tertiary)'}
            className={isStreaming ? 'animate-pulse' : ''}
          />
          <span style={{ fontWeight: 500, color: 'var(--color-text)' }}>
            {isStreaming ? '思考中...' : '已完成思考'}
          </span>
          {content && (
            <span style={{ fontSize: 11, color: 'var(--color-text-tertiary)' }}>
              ({content.length} 字符)
            </span>
          )}
        </div>

        <div>
          {expanded ? <ChevronDown size={15} /> : <ChevronRight size={15} />}
        </div>
      </div>

      {/* 展开的思考正文 */}
      {expanded && (
        <div
          style={{
            padding: '10px 14px',
            borderTop: '1px solid var(--color-border-secondary)',
            fontSize: 13,
            lineHeight: 1.6,
            color: 'var(--color-text-secondary)',
            whiteSpace: 'pre-wrap',
            wordBreak: 'break-word',
            fontFamily: 'var(--font-mono)',
            maxHeight: 320,
            overflowY: 'auto',
          }}
        >
          {content || (
            <span style={{ color: 'var(--color-text-tertiary)' }}>
              正在组织上下文并进行逻辑推理...
            </span>
          )}
        </div>
      )}
    </div>
  );
};
