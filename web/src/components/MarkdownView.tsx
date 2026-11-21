import React, { useMemo } from 'react';
import { marked } from 'marked';

interface MarkdownViewProps {
  content: string;
  className?: string;
}

export const MarkdownView: React.FC<MarkdownViewProps> = ({ content, className = '' }) => {
  const html = useMemo(() => {
    try {
      return marked.parse(content || '', {
        gfm: true,
        breaks: true,
      }) as string;
    } catch (e) {
      console.error('Markdown parse error', e);
      return content || '';
    }
  }, [content]);

  return (
    <div
      className={`markdown-body ${className}`}
      style={{
        lineHeight: 1.6,
        fontSize: '14.5px',
        wordBreak: 'break-word',
      }}
      dangerouslySetInnerHTML={{ __html: html }}
    />
  );
};
