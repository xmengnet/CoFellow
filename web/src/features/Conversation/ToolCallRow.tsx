import { useState } from 'react';
import {
  AlertTriangle,
  Check,
  ChevronRight,
  Copy,
  Loader2,
} from 'lucide-react';
import clsx from 'clsx';
import type { ToolStepItem } from '../../types';
import { baseName } from '../../lib/format';
import { IconButton } from '../../ui/primitives';
import { WebFetchCard, WebSearchCard } from './WebToolCards';
import { isSearchTool } from '@shared/tool-search-card';

interface ToolCallRowProps {
  tool: ToolStepItem;
}

interface ToolDisplay {
  label: string;
  paramKey?: string;
  expandable: boolean;
}

const TOOL_DISPLAY: Record<string, ToolDisplay> = {
  bash: { label: '执行命令', paramKey: 'command', expandable: true },
  read: { label: '查阅', paramKey: 'file_path', expandable: false },
  read_file: { label: '查阅', paramKey: 'file_path', expandable: false },
  write: { label: '写入文件', paramKey: 'file_path', expandable: true },
  write_file: { label: '写入文件', paramKey: 'file_path', expandable: true },
  edit: { label: '编辑文件', paramKey: 'file_path', expandable: true },
  edit_file: { label: '编辑文件', paramKey: 'file_path', expandable: true },
  glob: { label: '查找文件', paramKey: 'pattern', expandable: false },
  grep: { label: '搜索内容', paramKey: 'query', expandable: false },
  search: { label: '搜索内容', paramKey: 'query', expandable: false },
  webfetch: { label: '读取网页', paramKey: 'url', expandable: false },
  web_fetch: { label: '读取网页', paramKey: 'url', expandable: false },
  fetch: { label: '读取网页', paramKey: 'url', expandable: false },
  web_search: { label: '联网搜索', paramKey: 'query', expandable: false },
  task: { label: '子任务', paramKey: 'description', expandable: true },
  todo_write: { label: '更新任务', expandable: false },
  todowrite: { label: '更新任务', expandable: false },
  enter_plan_mode: { label: '进入计划模式', expandable: false },
  exit_plan_mode: { label: '提交计划', expandable: false },
  ask_user_question: { label: '提问', expandable: false },
};

const FILE_KEYS = new Set(['file_path', 'path']);

function humanize(name: string): string {
  return name.replace(/[_-]+/g, ' ').trim() || name;
}

function readParam(input: unknown, key?: string): string {
  if (key && input && typeof input === 'object') {
    const value = (input as Record<string, unknown>)[key];
    if (typeof value === 'string') return value;
    if (value != null) return JSON.stringify(value);
  }
  if (typeof input === 'string') return input;
  if (input && typeof input === 'object') {
    const record = input as Record<string, unknown>;
    for (const candidate of ['command', 'file_path', 'path', 'query', 'pattern', 'url', 'description', 'prompt']) {
      const value = record[candidate];
      if (typeof value === 'string' && value) return value;
    }
  }
  return '';
}

function truncate(value: string, max: number): string {
  if (value.length <= max) return value;
  return `${value.slice(0, max)}…`;
}

function formatDuration(ms?: number): string {
  if (ms == null) return '';
  if (ms < 1000) return `${Math.max(1, Math.round(ms))}ms`;
  return `${(ms / 1000).toFixed(1)}s`;
}

function inputText(tool: ToolStepItem): string {
  if (tool.input == null) return '';
  if (typeof tool.input === 'string') return truncate(tool.input, 6000);
  const record = tool.input as Record<string, unknown>;
  if (typeof record.command === 'string') return truncate(record.command, 6000);
  try {
    return truncate(JSON.stringify(record, null, 2), 6000);
  } catch {
    return '';
  }
}

function outputText(tool: ToolStepItem): string {
  const value = tool.err || tool.output || '';
  return truncate(value, 8000);
}

export function ToolCallRow({ tool }: ToolCallRowProps) {
  const [expanded, setExpanded] = useState(false);
  // 联网类工具走专用卡片。分类规则来自 shared：此前这里写死了几个名字，
  // 手机端另有一套，两边漏改就会让同一个工具在两端口径不同。
  if (isSearchTool(tool.name)) {
    const key = tool.name.toLowerCase().replace(/[^a-z0-9]/g, '');
    if (key === 'websearch') return <WebSearchCard tool={tool} />;
    return <WebFetchCard tool={tool} />;
  }
  const display = TOOL_DISPLAY[tool.name] || {
    label: humanize(tool.name),
    expandable: true,
  };
  const rawParam = readParam(tool.input, display.paramKey);
  const param = truncate(rawParam, 72);
  const isFile = display.paramKey ? FILE_KEYS.has(display.paramKey) : false;
  const file = isFile ? baseName(rawParam) : '';
  const dir = isFile && rawParam ? rawParam.slice(0, rawParam.length - file.length).replace(/[\\/]+$/, '') : '';
  const canExpand = display.expandable;
  const duration = formatDuration(tool.durationMs);
  const input = canExpand ? inputText(tool) : '';
  const output = canExpand ? outputText(tool) : '';

  const statusIcon =
    tool.status === 'running' ? (
      <Loader2 className="animate-spin" size={14} />
    ) : tool.status === 'error' ? (
      <AlertTriangle size={14} />
    ) : (
      <Check size={14} />
    );

  const content = (
    <>
      <span className="chat-tool__status" data-status={tool.status}>
        {statusIcon}
      </span>
      <span className="chat-tool__label">{display.label}</span>
      {file && <span className="chat-tool__param">{file}</span>}
      {!file && param && <span className="chat-tool__param">{param}</span>}
      {dir && <span className="chat-tool__dir">{dir}</span>}
      {duration && <span className="chat-tool__time">{duration}</span>}
      {canExpand && (
        <ChevronRight
          className={clsx('chat-tool__chevron')}
          data-open={expanded}
          size={12}
        />
      )}
    </>
  );

  return (
    <div className="chat-tool">
      {canExpand ? (
        <button
          aria-expanded={expanded}
          className="chat-tool__toggle"
          title={tool.name}
          type="button"
          onClick={() => setExpanded((open) => !open)}
        >
          {content}
        </button>
      ) : (
        <div className="chat-tool__toggle" title={tool.name}>
          {content}
        </div>
      )}

      {canExpand && expanded && (
        <div className="chat-tool__detail">
          {input && (
            <div>
              <div className="chat-tool__detail-head">
                <span className="chat-tool__detail-label">输入</span>
                <CopyButton text={input} />
              </div>
              <pre className="chat-tool__pre">{input}</pre>
            </div>
          )}
          {output && (
            <div>
              <div className="chat-tool__detail-head">
                <span className="chat-tool__detail-label">
                  {tool.err ? '错误' : '输出'}
                </span>
                <CopyButton text={output} />
              </div>
              <pre
                className="chat-tool__pre"
                data-error={tool.err ? 'true' : undefined}
              >
                {output}
              </pre>
            </div>
          )}
          {!input && !output && (
            <span className="chat-tool__detail-label">暂无输出</span>
          )}
        </div>
      )}
    </div>
  );
}

function CopyButton({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);

  return (
    <IconButton
      label={copied ? '已复制' : '复制'}
      onClick={() => {
        void navigator.clipboard.writeText(text);
        setCopied(true);
        window.setTimeout(() => setCopied(false), 1500);
      }}
    >
      {copied ? <Check size={13} /> : <Copy size={13} />}
    </IconButton>
  );
}
