import { useMemo, useState } from 'react';
import {
  AlertTriangle,
  Bot,
  Check,
  ChevronRight,
  Copy,
  FileEdit,
  FilePlus,
  FileText,
  Loader2,
  Terminal,
} from 'lucide-react';
import clsx from 'clsx';
import type { ToolStepItem } from '../../types';
import { IconButton } from '../../ui/primitives';
import {
  buildToolCard,
  type AgentCard,
  type BashCard,
  type FileCard,
  type GenericCard,
} from '@shared/tool-cards';
import type { ToolView } from '@shared/history';
import { WebFetchCard, WebSearchCard } from './WebToolCards';
import { useSubagentDirectory } from './SubagentDirectory';

interface ToolCallRowProps {
  tool: ToolStepItem;
}

/**
 * asToolView 把渲染层的 ToolStepItem 折回 shared 的 ToolView。
 *
 * ToolStepItem.input 是解析后的对象（给搜索卡取 query/url 用），
 * 而 shared 的卡片模型吃 JSON 字符串。这里统一序列化回去，
 * 让「卡片模型」只有一份输入形态。
 */
function asToolView(tool: ToolStepItem): ToolView {
  let input = '';
  if (tool.input != null) {
    if (typeof tool.input === 'string') input = tool.input;
    else {
      try {
        input = JSON.stringify(tool.input);
      } catch {
        input = '';
      }
    }
  }
  return {
    callId: tool.id,
    name: tool.name,
    input,
    output: tool.err || tool.output || '',
    isError: tool.status === 'error' || Boolean(tool.err),
    status:
      tool.status === 'running' ? 'running' : tool.status === 'error' ? 'error' : 'done',
    durationMs: tool.durationMs,
  };
}

function truncate(value: string, max: number): string {
  if (value.length <= max) return value;
  return `${value.slice(0, max)}…`;
}

function statusIcon(status: 'running' | 'error' | 'done') {
  if (status === 'running') return <Loader2 className="animate-spin" size={14} />;
  if (status === 'error') return <AlertTriangle size={14} />;
  return <Check size={14} />;
}

/**
 * ToolCallRow 是 Web 端单条工具卡。
 *
 * 分派与文案全部来自 shared/tool-cards（手机端读同一份）：哪个工具归哪类、
 * 标题取哪个字段、状态怎么措辞都只有一处定义。这里只负责把它画成 HTML。
 */
export function ToolCallRow({ tool }: ToolCallRowProps) {
  const { byToolCallId, openSubagent } = useSubagentDirectory();
  // Agent/Task 卡片用持久化目录匹配项补终态/摘要——后台子代理的父级工具
  // 早就 done（只回了一句 launched in background），只看工具状态会误报“已完成”。
  const card = useMemo(
    () => buildToolCard(asToolView(tool), byToolCallId.get(tool.id)),
    [tool, byToolCallId]
  );

  // 联网类走专用卡片：它们有独立的信息结构（结果列表 / 页面信息），
  // 与「一行摘要 + 展开详情」不同形。
  if (card.kind === 'search') {
    return <WebSearchCard tool={tool} />;
  }
  if (card.kind === 'fetch') {
    return <WebFetchCard tool={tool} />;
  }
  if (card.kind === 'bash') {
    return <BashRow card={card} />;
  }
  if (card.kind === 'file') {
    return <FileRow card={card} />;
  }
  if (card.kind === 'agent') {
    return (
      <AgentRow
        card={card}
        onOpen={() =>
          openSubagent({
            childSessionId: card.childSessionId,
            title: card.title,
            typeLabel: card.typeLabel,
            statusText: card.statusText,
            running: card.running,
            prompt: card.prompt,
            report: card.report,
            summary: card.summary,
          })
        }
      />
    );
  }
  return <GenericRow card={card} />;
}

/** rowShell 是三种单行卡共用的外壳：状态图标 + 内容 + 展开箭头。 */
function rowShell(
  status: 'running' | 'error' | 'done',
  expandable: boolean,
  expanded: boolean,
  title: string,
  onToggle: () => void,
  content: React.ReactNode
) {
  const body = (
    <>
      <span className="chat-tool__status" data-status={status}>
        {statusIcon(status)}
      </span>
      {content}
      {expandable && (
        <ChevronRight className={clsx('chat-tool__chevron')} data-open={expanded} size={12} />
      )}
    </>
  );
  if (!expandable) {
    return (
      <div className="chat-tool__toggle" title={title}>
        {body}
      </div>
    );
  }
  return (
    <button
      aria-expanded={expanded}
      className="chat-tool__toggle"
      onClick={onToggle}
      title={title}
      type="button"
    >
      {body}
    </button>
  );
}

/** DetailBlock 是展开后的「输入 / 输出」两块。 */
function DetailBlock({ input, output, isError }: { input: string; output: string; isError: boolean }) {
  return (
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
            <span className="chat-tool__detail-label">{isError ? '错误' : '输出'}</span>
            <CopyButton text={output} />
          </div>
          <pre className="chat-tool__pre" data-error={isError ? 'true' : undefined}>
            {output}
          </pre>
        </div>
      )}
      {!input && !output && <span className="chat-tool__detail-label">暂无输出</span>}
    </div>
  );
}

function AgentRow({ card, onOpen }: { card: AgentCard; onOpen: () => void }) {
  const status: 'running' | 'error' | 'done' = card.running
    ? 'running'
    : card.statusText === '失败'
      ? 'error'
      : 'done';
  const content = (
    <>
      <span className="chat-tool__status" data-status={status}>
        {statusIcon(status)}
      </span>
      <Bot className="chat-tool__icon" size={13} />
      <span className="chat-tool__label chat-tool__label--agent">{card.title}</span>
      <span className="chat-tool__tag">{card.typeLabel}</span>
      <span className="chat-tool__agent-status" data-status={status}>
        {card.statusText}
      </span>
      {/* 与桌面一致：整行始终可点。childSessionId 还没落盘时打开兜底视图
          （任务/报告），而不是把卡片做成不可点的死行。 */}
      <span className="chat-tool__open">查看</span>
    </>
  );
  return (
    <div className="chat-tool chat-tool--agent">
      <button
        className="chat-tool__toggle"
        onClick={onOpen}
        title="查看子智能体时间线"
        type="button"
      >
        {content}
      </button>
      {card.summary && <div className="chat-tool__agent-summary">{card.summary}</div>}
    </div>
  );
}

function BashRow({ card }: { card: BashCard }) {
  const [expanded, setExpanded] = useState(false);
  return (
    <div className="chat-tool">
      {rowShell(card.status, true, expanded, card.name, () => setExpanded((open) => !open), (
        <>
          <Terminal className="chat-tool__icon" size={13} />
          <span className="chat-tool__label">{card.statusText}</span>
          {card.command && <span className="chat-tool__param">{truncate(card.command, 72)}</span>}
          {card.durationText && <span className="chat-tool__time">{card.durationText}</span>}
        </>
      ))}
      {expanded && (
        <DetailBlock
          input={card.command}
          output={card.output}
          isError={card.status === 'error'}
        />
      )}
    </div>
  );
}

function FileRow({ card }: { card: FileCard }) {
  const [expanded, setExpanded] = useState(false);
  const Icon =
    card.action === '写入' ? FilePlus : card.action === '查阅' ? FileText : FileEdit;
  return (
    <div className="chat-tool">
      {rowShell(card.status, true, expanded, card.path, () => setExpanded((open) => !open), (
        <>
          <Icon className="chat-tool__icon" size={13} />
          <span className="chat-tool__label">{card.action}</span>
          <span className="chat-tool__param">{card.fileName}</span>
          {card.dir && <span className="chat-tool__dir">{card.dir}</span>}
          {card.durationText && <span className="chat-tool__time">{card.durationText}</span>}
        </>
      ))}
      {expanded && (
        <DetailBlock input={card.path} output={card.output} isError={card.status === 'error'} />
      )}
    </div>
  );
}

function GenericRow({ card }: { card: GenericCard }) {
  const [expanded, setExpanded] = useState(false);
  const expandable = card.expandable && Boolean(card.output);
  return (
    <div className="chat-tool">
      {rowShell(card.status, expandable, expanded, card.name, () => setExpanded((open) => !open), (
        <>
          <span className="chat-tool__label">{card.action}</span>
          <span className="chat-tool__param">{card.title}</span>
          {card.param && <span className="chat-tool__dir">{card.param}</span>}
          {card.durationText && <span className="chat-tool__time">{card.durationText}</span>}
        </>
      ))}
      {expanded && expandable && (
        <DetailBlock input="" output={card.output} isError={card.status === 'error'} />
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
