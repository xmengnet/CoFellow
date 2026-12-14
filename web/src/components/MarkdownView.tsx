import { Children, isValidElement, memo, useState } from 'react';
import type { ComponentPropsWithoutRef, ReactElement, ReactNode } from 'react';
import ReactMarkdown from 'react-markdown';
import rehypeHighlight from 'rehype-highlight';
import remarkBreaks from 'remark-breaks';
import remarkGfm from 'remark-gfm';
import { Check, Copy } from 'lucide-react';
import { WrapText } from 'lucide-react';
import clsx from 'clsx';
import { IconButton } from '../ui/primitives';
import { applyKnowledgeCitations } from '../lib/knowledge-citations';
import { MermaidBlock } from './MermaidBlock';
import { SvgBlock } from './SvgBlock';
import { DiagramModal } from './DiagramModal';
import './markdown.css';

interface MarkdownViewProps {
  content: string;
  className?: string;
  variant?: 'default' | 'reasoning';
}

function nodeText(node: ReactNode): string {
  if (typeof node === 'string' || typeof node === 'number') return String(node);
  if (Array.isArray(node)) return node.map(nodeText).join('');
  if (isValidElement<{ children?: ReactNode }>(node)) return nodeText(node.props.children);
  return '';
}

const MERMAID_DIAGRAM_PREFIXES = [
  'graph ', 'flowchart ', 'sequencediagram', 'classdiagram',
  'statediagram', 'erdiagram', 'gantt', 'pie', 'gitgraph',
  'mindmap', 'timeline', 'quadrantchart'
];

function isLikelyMermaid(code: string): boolean {
  const firstLine = code.trim().split('\n')[0]?.trim().toLowerCase() || '';
  return MERMAID_DIAGRAM_PREFIXES.some(prefix => firstLine.startsWith(prefix));
}

function isLikelySvg(language: string, code: string): boolean {
  const trimmed = code.trim();
  if (language === 'svg') return true;
  return trimmed.startsWith('<svg') && trimmed.includes('</svg>');
}

function CodeBlock({
  children,
  className,
}: {
  children?: ReactNode;
  className?: string;
}) {
  const [copied, setCopied] = useState(false);
  const [wrapLines, setWrapLines] = useState(false);
  const language = /language-([\w-]+)/.exec(className || '')?.[1] || 'text';
  const text = nodeText(children).replace(/\n$/, '');

  // Mermaid 流程图与架构图渲染分支
  if (language === 'mermaid' || language === 'mmd' || isLikelyMermaid(text)) {
    return <MermaidBlock code={text} className={className} />;
  }

  // SVG 矢量图渲染分支
  if (isLikelySvg(language, text)) {
    return <SvgBlock code={text} className={className} />;
  }

  const copy = () => {
    if (!text) return;
    void navigator.clipboard.writeText(text);
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1500);
  };

  return (
    <div className="md-code">
      <div className="md-code__header">
        <span className="md-code__lang">{language}</span>
        <div className="md-code__actions">
          <IconButton
            label={wrapLines ? '取消自动换行' : '自动换行'}
            onClick={() => setWrapLines(!wrapLines)}
          >
            <WrapText size={13} />
          </IconButton>
          <IconButton label={copied ? '已复制' : '复制代码'} onClick={copy}>
            {copied ? <Check size={13} /> : <Copy size={13} />}
          </IconButton>
        </div>
      </div>
      <pre className="md-code__pre">
        <code className={clsx(className, wrapLines && 'md-code--wrap')}>{children}</code>
      </pre>
    </div>
  );
}

const components = {
  a({ node: _node, ...props }: ComponentPropsWithoutRef<'a'> & { node?: unknown }) {
    return <a {...props} rel="noreferrer" target="_blank" />;
  },
  pre({ node: _node, children }: ComponentPropsWithoutRef<'pre'> & { node?: unknown }) {
    const code = Children.toArray(children).find(isValidElement) as
      | ReactElement<{ className?: string; children?: ReactNode }>
      | undefined;
    return (
      <CodeBlock className={code?.props.className}>
        {code?.props.children ?? children}
      </CodeBlock>
    );
  },
  code({ node: _node, className, children, ...props }: ComponentPropsWithoutRef<'code'> & { node?: unknown }) {
    return (
      <code className={clsx(className, !className && 'md-inline-code')} {...props}>
        {children}
      </code>
    );
  },
  table({ node: _node, children, ...props }: ComponentPropsWithoutRef<'table'> & { node?: unknown }) {
    return (
      <div className="md-table-wrap">
        <table {...props}>{children}</table>
      </div>
    );
  },
};

function MarkdownImage({ alt, src, ...props }: ComponentPropsWithoutRef<'img'>) {
  const [modalOpen, setModalOpen] = useState(false);
  return (
    <>
      <img
        {...props}
        alt={alt || ''}
        src={src}
        className="md-image"
        loading="lazy"
        onClick={() => setModalOpen(true)}
        title="点击查看大图"
      />
      {src && (
        <DiagramModal
          open={modalOpen}
          onOpenChange={setModalOpen}
          title={alt || '图片预览'}
          imageSrc={src}
        />
      )}
    </>
  );
}

export const MarkdownView = memo(function MarkdownView({
  content,
  className = '',
  variant = 'default',
}: MarkdownViewProps) {
  const markdownSource = applyKnowledgeCitations(content || '');
  const markdownComponents = {
    ...components,
    img: ({ node: _node, ...props }: ComponentPropsWithoutRef<'img'> & { node?: unknown }) => (
      <MarkdownImage {...props} />
    ),
  };

  return (
    <div
      className={clsx(
        'markdown-body',
        variant === 'reasoning' && 'markdown-body--reasoning',
        className
      )}
    >
      <ReactMarkdown
        components={markdownComponents}
        rehypePlugins={[[rehypeHighlight, { detect: false, ignoreMissing: true }]]}
        remarkPlugins={[remarkGfm, remarkBreaks]}
        skipHtml
      >
        {markdownSource}
      </ReactMarkdown>
    </div>
  );
});
