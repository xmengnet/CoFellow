import { useMemo, useState } from 'react';
import { Check, Code2, Copy, Eye, Maximize2 } from 'lucide-react';
import clsx from 'clsx';
import { IconButton } from '../ui/primitives';
import { DiagramModal } from './DiagramModal';

interface SvgBlockProps {
  code: string;
  className?: string;
}

/** 简易安全过滤：移除 script 标签及行内 on* 事件处理器 */
function sanitizeSvg(raw: string): string {
  return raw
    .replace(/<script\b[^<]*(?:(?!<\/script>)<[^<]*)*<\/script>/gi, '')
    .replace(/on[a-z]+\s*=\s*(['"]).*?\1/gi, '')
    .replace(/href\s*=\s*(['"])javascript:.*?\1/gi, '');
}

export function SvgBlock({ code, className }: SvgBlockProps) {
  const [mode, setMode] = useState<'preview' | 'code'>('preview');
  const [modalOpen, setModalOpen] = useState(false);
  const [copied, setCopied] = useState(false);

  const trimmedCode = code.trim();
  const sanitizedSvg = useMemo(() => sanitizeSvg(trimmedCode), [trimmedCode]);

  const handleCopy = () => {
    if (!trimmedCode) return;
    void navigator.clipboard.writeText(trimmedCode);
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1500);
  };

  return (
    <div className={clsx('md-code md-svg-block', className)}>
      <div className="md-code__header">
        <div className="md-code__tabs">
          <button
            type="button"
            className={clsx('md-code__tab', mode === 'preview' && 'md-code__tab--active')}
            onClick={() => setMode('preview')}
          >
            <Eye size={12} />
            <span>矢量预览</span>
          </button>
          <button
            type="button"
            className={clsx('md-code__tab', mode === 'code' && 'md-code__tab--active')}
            onClick={() => setMode('code')}
          >
            <Code2 size={12} />
            <span>SVG 源码</span>
          </button>
        </div>
        <div className="md-code__actions">
          {mode === 'preview' && (
            <IconButton label="全屏查看矢量图" onClick={() => setModalOpen(true)}>
              <Maximize2 size={13} />
            </IconButton>
          )}
          <IconButton label={copied ? '已复制代码' : '复制代码'} onClick={handleCopy}>
            {copied ? <Check size={13} /> : <Copy size={13} />}
          </IconButton>
        </div>
      </div>

      {mode === 'preview' ? (
        <div className="md-svg-preview">
          <div
            className="md-svg-preview__canvas"
            dangerouslySetInnerHTML={{ __html: sanitizedSvg }}
            onDoubleClick={() => setModalOpen(true)}
            title="双击全屏放大查看"
          />
        </div>
      ) : (
        <pre className="md-code__pre">
          <code className="language-xml">{code}</code>
        </pre>
      )}

      <DiagramModal
        open={modalOpen}
        onOpenChange={setModalOpen}
        title="SVG 矢量图预览"
        svgContent={sanitizedSvg}
        code={code}
      />
    </div>
  );
}
