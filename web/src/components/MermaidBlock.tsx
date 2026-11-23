import { useEffect, useId, useRef, useState } from 'react';
import { Check, Code2, Copy, Eye, Maximize2 } from 'lucide-react';
import clsx from 'clsx';
import { useAppStore } from '../store/useAppStore';
import { IconButton } from '../ui/primitives';
import { DiagramModal } from './DiagramModal';

interface MermaidBlockProps {
  code: string;
  className?: string;
}

let mermaidModulePromise: Promise<typeof import('mermaid')> | null = null;
function loadMermaid() {
  if (!mermaidModulePromise) {
    mermaidModulePromise = import('mermaid');
  }
  return mermaidModulePromise;
}

export function MermaidBlock({ code, className }: MermaidBlockProps) {
  const theme = useAppStore((state) => state.theme);
  const [mode, setMode] = useState<'diagram' | 'code'>('diagram');
  const [status, setStatus] = useState<'rendering' | 'ready' | 'error'>('rendering');
  const [svg, setSvg] = useState<string>('');
  const [errorMsg, setErrorMsg] = useState<string>('');
  const [modalOpen, setModalOpen] = useState(false);
  const [copied, setCopied] = useState(false);
  const renderSeqRef = useRef(0);
  const uniquePrefix = useId().replace(/[^a-zA-Z0-9_-]/g, '');

  const trimmedCode = code.trim();

  useEffect(() => {
    let cancelled = false;
    const currentSeq = ++renderSeqRef.current;

    if (!trimmedCode) {
      setStatus('ready');
      setSvg('');
      return;
    }

    setStatus('rendering');
    setErrorMsg('');

    void loadMermaid()
      .then(async ({ default: mermaid }) => {
        if (cancelled || currentSeq !== renderSeqRef.current) return;

        mermaid.initialize({
          startOnLoad: false,
          theme: theme === 'dark' ? 'dark' : 'default',
          securityLevel: 'loose',
          fontFamily: 'var(--font-sans, system-ui, sans-serif)',
          flowchart: {
            useMaxWidth: true,
            htmlLabels: true,
            curve: 'basis',
          },
        });

        const renderId = `mermaid-${uniquePrefix}-${currentSeq}`;
        const { svg: renderedSvg } = await mermaid.render(renderId, trimmedCode);

        if (!cancelled && currentSeq === renderSeqRef.current) {
          setSvg(renderedSvg);
          setStatus('ready');
        }
      })
      .catch((err: unknown) => {
        if (cancelled || currentSeq !== renderSeqRef.current) return;
        const message = err instanceof Error ? err.message : String(err);
        setErrorMsg(message);
        setStatus('error');
        // 语法不完整或流式生成中，保留内容可读并自动允许查看代码
        setMode('code');
      });

    return () => {
      cancelled = true;
    };
  }, [trimmedCode, theme, uniquePrefix]);

  const handleCopy = () => {
    if (!trimmedCode) return;
    void navigator.clipboard.writeText(trimmedCode);
    setCopied(true);
    window.setTimeout(() => setCopied(false), 1500);
  };

  return (
    <div className={clsx('md-code md-mermaid', className)}>
      <div className="md-code__header">
        <div className="md-code__tabs">
          <button
            type="button"
            className={clsx('md-code__tab', mode === 'diagram' && 'md-code__tab--active')}
            onClick={() => setMode('diagram')}
          >
            <Eye size={12} />
            <span>图表</span>
          </button>
          <button
            type="button"
            className={clsx('md-code__tab', mode === 'code' && 'md-code__tab--active')}
            onClick={() => setMode('code')}
          >
            <Code2 size={12} />
            <span>代码</span>
          </button>
        </div>
        <div className="md-code__actions">
          {mode === 'diagram' && status === 'ready' && svg && (
            <IconButton label="全屏查看图表" onClick={() => setModalOpen(true)}>
              <Maximize2 size={13} />
            </IconButton>
          )}
          <IconButton label={copied ? '已复制代码' : '复制代码'} onClick={handleCopy}>
            {copied ? <Check size={13} /> : <Copy size={13} />}
          </IconButton>
        </div>
      </div>

      {mode === 'diagram' ? (
        <div className="md-mermaid__content">
          {status === 'rendering' && (
            <div className="md-mermaid__loading">
              <span className="md-mermaid__spinner" />
              <span>渲染 Mermaid 图表中…</span>
            </div>
          )}
          {status === 'error' && (
            <div className="md-mermaid__error">
              <span>Mermaid 语法解析失败，已切换至代码视图查看源码。</span>
              {errorMsg && <div className="md-mermaid__error-detail">{errorMsg}</div>}
            </div>
          )}
          {status === 'ready' && svg && (
            <div
              className="md-mermaid__svg"
              dangerouslySetInnerHTML={{ __html: svg }}
              onDoubleClick={() => setModalOpen(true)}
              title="双击全屏放大查看"
            />
          )}
        </div>
      ) : (
        <pre className="md-code__pre">
          <code className="language-mermaid">{code}</code>
        </pre>
      )}

      <DiagramModal
        open={modalOpen}
        onOpenChange={setModalOpen}
        title="Mermaid 架构流程图"
        svgContent={svg}
        code={code}
      />
    </div>
  );
}
