import React, { useState } from 'react';
import {
  Terminal,
  FileCode,
  FileEdit,
  Globe,
  ChevronDown,
  ChevronRight,
  Check,
  AlertTriangle,
  Loader2,
  Copy,
} from 'lucide-react';
import { ToolStepItem } from '../../types';
import { WebFetchCard, WebSearchCard } from './WebToolCards';

interface ToolCardProps {
  tool: ToolStepItem;
}

export const ToolCard: React.FC<ToolCardProps> = ({ tool }) => {
  const [expanded, setExpanded] = useState<boolean>(false);
  const [copied, setCopied] = useState<boolean>(false);
  const normalizedName = tool.name.toLowerCase();
  if (normalizedName === 'websearch' || normalizedName === 'web_search') {
    return <WebSearchCard tool={tool} />;
  }
  if (
    normalizedName === 'web_fetch' ||
    normalizedName === 'webfetch' ||
    normalizedName === 'fetch'
  ) {
    return <WebFetchCard tool={tool} />;
  }

  const isRunning = tool.status === 'running';
  const isError = tool.status === 'error';
  const isSuccess = tool.status === 'success';

  // 根据工具名分配图标
  const getToolIcon = (name: string) => {
    switch (name.toLowerCase()) {
      case 'bash':
        return <Terminal size={12} />;
      case 'read':
      case 'read_file':
        return <FileCode size={12} />;
      case 'edit':
      case 'write':
      case 'edit_file':
        return <FileEdit size={12} />;
      case 'fetch':
      case 'web_search':
        return <Globe size={12} />;
      default:
        return <Terminal size={12} />;
    }
  };

  // 格式化主参数预览字符串
  const getParamSummary = (input: any): string => {
    if (!input) return '';
    if (typeof input === 'string') return input.trim();
    if (typeof input === 'object') {
      if (input.command) return String(input.command);
      if (input.file_path) return String(input.file_path);
      if (input.path) return String(input.path);
      if (input.query) return String(input.query);
      if (input.url) return String(input.url);
      const firstKey = Object.keys(input)[0];
      if (firstKey) {
        return `${firstKey}: ${JSON.stringify(input[firstKey])}`;
      }
    }
    return '';
  };

  const paramSummary = getParamSummary(tool.input);

  const handleCopy = (e: React.MouseEvent, content: string) => {
    e.stopPropagation();
    navigator.clipboard.writeText(content);
    setCopied(true);
    setTimeout(() => setCopied(false), 1500);
  };

  return (
    <div
      style={{
        margin: '4px 0',
        borderRadius: 'var(--radius-sm)',
        backgroundColor: 'var(--color-bg-container)',
        border: '1px solid var(--color-border-secondary)',
        overflow: 'hidden',
        transition: 'all 0.15s ease',
      }}
    >
      {/* 紧凑单行 Header (对齐 LobeHub Tool Inspector 胶囊设计) */}
      <div
        onClick={() => setExpanded(!expanded)}
        style={{
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          padding: '6px 10px',
          cursor: 'pointer',
          userSelect: 'none',
          gap: 8,
          fontSize: 12,
        }}
      >
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: 6,
            minWidth: 0,
            flex: 1,
          }}
        >
          {/* 工具类型微型徽标 */}
          <div
            style={{
              width: 20,
              height: 20,
              borderRadius: 'var(--radius-xs)',
              backgroundColor: 'var(--color-bg-container-secondary)',
              color: 'var(--color-text-secondary)',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
              flexShrink: 0,
            }}
          >
            {getToolIcon(tool.name)}
          </div>

          {/* 工具名 */}
          <span
            style={{
              fontFamily: 'var(--font-mono)',
              fontWeight: 600,
              fontSize: 12,
              color: 'var(--color-text)',
              flexShrink: 0,
            }}
          >
            {tool.name}
          </span>

          {/* 截断参数摘要 */}
          {paramSummary && (
            <span
              style={{
                fontFamily: 'var(--font-mono)',
                fontSize: 11,
                color: 'var(--color-text-tertiary)',
                whiteSpace: 'nowrap',
                overflow: 'hidden',
                textOverflow: 'ellipsis',
              }}
            >
              {paramSummary}
            </span>
          )}
        </div>

        {/* 右侧状态与耗时 */}
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: 6,
            flexShrink: 0,
          }}
        >
          {isRunning && (
            <span
              style={{
                display: 'inline-flex',
                alignItems: 'center',
                gap: 4,
                color: 'var(--color-warning)',
                fontSize: 11,
              }}
            >
              <Loader2 size={11} className="animate-spin" />
              执行中
            </span>
          )}

          {isSuccess && (
            <span
              style={{
                display: 'inline-flex',
                alignItems: 'center',
                gap: 4,
                color: 'var(--color-success)',
                fontSize: 11,
              }}
            >
              <Check size={11} />
              {tool.durationMs !== undefined && `${tool.durationMs}ms`}
            </span>
          )}

          {isError && (
            <span
              style={{
                display: 'inline-flex',
                alignItems: 'center',
                gap: 4,
                color: 'var(--color-error)',
                fontSize: 11,
              }}
            >
              <AlertTriangle size={11} />
              失败
            </span>
          )}

          <div style={{ color: 'var(--color-text-tertiary)' }}>
            {expanded ? <ChevronDown size={13} /> : <ChevronRight size={13} />}
          </div>
        </div>
      </div>

      {/* 展开查看输入参数与输出日志 */}
      {expanded && (
        <div
          style={{
            padding: '8px 12px',
            borderTop: '1px solid var(--color-border-secondary)',
            backgroundColor: 'var(--color-bg-container-secondary)',
            display: 'flex',
            flexDirection: 'column',
            gap: 8,
          }}
        >
          {/* 输入参数 */}
          {tool.input && (
            <div>
              <div
                style={{
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'space-between',
                  marginBottom: 4,
                }}
              >
                <span
                  style={{
                    fontSize: 11,
                    fontWeight: 600,
                    color: 'var(--color-text-tertiary)',
                  }}
                >
                  调用入参
                </span>
                <button
                  onClick={(e) =>
                    handleCopy(
                      e,
                      typeof tool.input === 'string'
                        ? tool.input
                        : JSON.stringify(tool.input, null, 2)
                    )
                  }
                  style={{
                    fontSize: 11,
                    color: 'var(--color-text-tertiary)',
                    display: 'flex',
                    alignItems: 'center',
                    gap: 3,
                  }}
                >
                  <Copy size={10} />
                  {copied ? '已复制' : '复制'}
                </button>
              </div>
              <pre
                style={{
                  margin: 0,
                  padding: '6px 8px',
                  backgroundColor: 'var(--color-bg-layout)',
                  borderRadius: 'var(--radius-xs)',
                  fontSize: 11,
                  lineHeight: 1.5,
                  overflowX: 'auto',
                  fontFamily: 'var(--font-mono)',
                  color: 'var(--color-text)',
                  border: '1px solid var(--color-border-secondary)',
                }}
              >
                {typeof tool.input === 'string'
                  ? tool.input
                  : JSON.stringify(tool.input, null, 2)}
              </pre>
            </div>
          )}

          {/* 输出内容 / 报错 */}
          {(tool.output || tool.err) && (
            <div>
              <div
                style={{
                  fontSize: 11,
                  fontWeight: 600,
                  color: isError ? 'var(--color-error)' : 'var(--color-text-tertiary)',
                  marginBottom: 4,
                }}
              >
                {isError ? '错误详情' : '执行结果'}
              </div>
              <pre
                style={{
                  margin: 0,
                  padding: '6px 8px',
                  backgroundColor: 'var(--color-bg-layout)',
                  borderRadius: 'var(--radius-xs)',
                  fontSize: 11,
                  lineHeight: 1.5,
                  maxHeight: 220,
                  overflowY: 'auto',
                  fontFamily: 'var(--font-mono)',
                  color: isError ? 'var(--color-error)' : 'var(--color-text)',
                  border: '1px solid var(--color-border-secondary)',
                }}
              >
                {tool.err || tool.output}
              </pre>
            </div>
          )}
        </div>
      )}
    </div>
  );
};
