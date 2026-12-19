import { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react';
import { Dialog } from '@base-ui/react/dialog';
import { Loader2 } from 'lucide-react';
import { buildHistory } from '@shared/history';
import type { HistoryRow } from '@shared/history';
import {
  isRunningSubagentStatus,
  subagentDirectoryFromApi,
  subagentStatusLabel,
  type SubagentApiItem,
  type SubagentDirectoryItem,
} from '@shared/subagents';
import { api } from '../../services/api';
import { MessageItem } from './MessageItem';

/**
 * 子智能体目录的 React 上下文 + 详情对话框。
 *
 * 数据来自 GET /api/sessions/{id}/subagents（与手机端同一接口）：
 *   - byToolCallId：Agent 工具卡按父工具调用 ID 找匹配项，补终态/摘要/childSessionId；
 *   - apiItems：ComposerStatusRow 用 mergeSubagentDirectory 做本轮保留；
 *   - openSubagent：点“查看”打开只读子会话时间线。
 *
 * 为什么用 Context 而不是层层传 props：ToolCallRow 在 MessageItem →
 * WorkProcess → WorkGroup 的深处，逐层加参数会污染整条渲染链；上下文只
 * 暴露“读目录 + 打开详情”两件事。
 */

/**
 * SubagentTarget 是打开详情所需的最小数据：工具卡与状态胶囊都能提供。
 *
 * 与桌面 OpenSubagentTab 同口径：即使 childSessionId 还没落盘（记录器异步
 * 创建子会话），也要能打开详情并展示任务/报告兜底视图，而不是点了没反应。
 */
export interface SubagentTarget {
  childSessionId?: string;
  agentId?: string;
  /** 派生它的父级工具调用 ID：没有 childSessionId 时用它反查目录。 */
  toolCallId?: string;
  title: string;
  typeLabel?: string;
  statusText?: string;
  running?: boolean;
  /** 任务提示词（Agent 入参 prompt）。 */
  prompt?: string;
  /** 完整报告（工具输出）。 */
  report?: string;
  /** 结束摘要（目录条目）。 */
  summary?: string;
}

interface SubagentDirectoryValue {
  apiItems: SubagentApiItem[];
  byToolCallId: Map<string, SubagentDirectoryItem>;
  openSubagent(target: SubagentTarget): void;
}

const EMPTY_VALUE: SubagentDirectoryValue = {
  apiItems: [],
  byToolCallId: new Map(),
  openSubagent() {
    /* 没有 Provider 时（测试/孤立渲染）不打开任何东西。 */
  },
};

const SubagentDirectoryContext = createContext<SubagentDirectoryValue>(EMPTY_VALUE);

export function useSubagentDirectory(): SubagentDirectoryValue {
  return useContext(SubagentDirectoryContext);
}

interface ProviderProps {
  sessionId?: string | null;
  running?: boolean;
  /** 快照里的消息条数：轮次结束/检查点后重拉一次目录。 */
  messageCount?: number;
  children: React.ReactNode;
}

export function SubagentDirectoryProvider({
  sessionId,
  running,
  messageCount,
  children,
}: ProviderProps) {
  const [apiItems, setApiItems] = useState<SubagentApiItem[]>([]);
  const [target, setTarget] = useState<SubagentTarget | null>(null);

  // 刷新时机与手机端一致：进入会话、本轮开始/结束（running 变化）、消息条数变化。
  // 子智能体在轮次中途派发，只有轮末必然变化；running 的下降沿覆盖“刚跑完”。
  useEffect(() => {
    if (!sessionId) {
      setApiItems([]);
      return;
    }
    let cancelled = false;
    api
      .listSubagents(sessionId)
      .then((items) => {
        if (!cancelled) setApiItems(items);
      })
      .catch(() => {
        // 列表是旁路能力：拉不到保持上一次结果，不打断对话。
      });
    return () => {
      cancelled = true;
    };
  }, [sessionId, running, messageCount]);

  const byToolCallId = useMemo(() => {
    const map = new Map<string, SubagentDirectoryItem>();
    for (const item of subagentDirectoryFromApi(apiItems)) {
      if (item.toolCallId) map.set(item.toolCallId, item);
    }
    return map;
  }, [apiItems]);

  const openSubagent = useCallback((next: SubagentTarget) => {
    setTarget(next);
  }, []);

  const value = useMemo(
    () => ({ apiItems, byToolCallId, openSubagent }),
    [apiItems, byToolCallId, openSubagent]
  );

  return (
    <SubagentDirectoryContext.Provider value={value}>
      {children}
      <SubagentDialog
        onClose={() => setTarget(null)}
        parentSessionId={sessionId ?? undefined}
        target={target}
      />
    </SubagentDirectoryContext.Provider>
  );
}

function SubagentDialog({
  target,
  parentSessionId,
  onClose,
}: {
  target: SubagentTarget | null;
  parentSessionId?: string;
  onClose(): void;
}) {
  const [rows, setRows] = useState<HistoryRow[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  // live 是目录/快照回填后的最新状态：打开时先用手上的卡片数据，轮询后覆盖。
  const [live, setLive] = useState<SubagentTarget | null>(null);

  useEffect(() => {
    if (!target) {
      setRows([]);
      setError('');
      setLoading(false);
      setLive(null);
      return;
    }
    setRows([]);
    setError('');
    setLoading(true);
    setLive(target);

    let cancelled = false;
    let timer: number | undefined;
    let attempts = 0;
    let childId = target.childSessionId ?? '';
    let current = target;

    // 与桌面 retrySubagentChildLookup 同口径：记录器异步创建子会话、异步写
    // 第一批消息，打开详情那一刻可能还查不到。运行中或还没拿到子会话时
    // 每 2 秒重试一次，拿到消息后自动切到时间线，用户不用关掉重开。
    const tick = async () => {
      attempts++;

      // 1. 没有 childSessionId 时按 agentId / 父工具调用 ID 反查目录。
      if (!childId && parentSessionId && (target.agentId || target.toolCallId)) {
        try {
          const items = await api.listSubagents(parentSessionId);
          if (cancelled) return;
          const match = items.find(
            (item) =>
              (target.agentId && item.agentId === target.agentId) ||
              (target.toolCallId && item.parentToolCallId === target.toolCallId)
          );
          if (match) {
            current = {
              ...current,
              childSessionId: match.childSessionId || current.childSessionId,
              agentId: match.agentId || current.agentId,
              statusText: subagentStatusLabel(match.status),
              running: match.running ?? isRunningSubagentStatus(match.status),
              summary: (match.summary ?? '').trim() || current.summary,
            };
            setLive(current);
            if (match.childSessionId) childId = match.childSessionId;
          }
        } catch {
          // 目录是旁路能力：拉不到就继续用手上的卡片数据。
        }
      }

      // 2. 有子会话就读快照；空快照（旧数据 / 还没落盘）继续走兜底视图。
      if (childId) {
        try {
          const snapshot = await api.getSessionSnapshot(childId);
          if (cancelled) return;
          const nextRows = buildHistory((snapshot.session?.messages ?? []) as never);
          setRows(nextRows);
          setError('');
          setLoading(false);
          // 已结束且有消息：不用再轮询。
          if (nextRows.length > 0 && !current.running) return;
        } catch (cause) {
          if (cancelled) return;
          setError(cause instanceof Error ? cause.message : String(cause));
          setLoading(false);
        }
      } else {
        setLoading(false);
      }

      // 3. 运行中或还没拿到子会话时继续轮询；运行中上限约 5 分钟，
      //    已结束但目录还没回填 childSessionId 时只重试几次（10 秒）。
      const maxAttempts = current.running ? 150 : 5;
      if (attempts < maxAttempts && (current.running || !childId)) {
        timer = window.setTimeout(tick, 2000);
      }
    };

    void tick();
    return () => {
      cancelled = true;
      if (timer) window.clearTimeout(timer);
    };
  }, [target, parentSessionId]);

  const statusText = live?.statusText || target?.statusText || '';
  const running = live?.running ?? target?.running ?? false;
  const prompt = live?.prompt || target?.prompt || '';
  const report = live?.report || target?.report || '';
  const summary = live?.summary || target?.summary || '';
  const agentId = live?.agentId || target?.agentId || '';
  const typeLabel = live?.typeLabel || target?.typeLabel || '';
  const childSessionId = live?.childSessionId || target?.childSessionId || '';

  return (
    <Dialog.Root
      open={Boolean(target)}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <Dialog.Portal>
        <Dialog.Backdrop className="ui-dialog-backdrop" />
        <Dialog.Popup className="subagent-dialog">
          <header className="subagent-dialog__head">
            <div className="subagent-dialog__heading">
              <Dialog.Title className="subagent-dialog__title">
                {target?.title || '子智能体'}
              </Dialog.Title>
              <span className="subagent-dialog__badge">子智能体</span>
              {statusText && (
                <span className="subagent-dialog__status" data-status={running ? 'running' : undefined}>
                  {statusText}
                </span>
              )}
            </div>
            <Dialog.Close className="subagent-dialog__close" type="button">
              关闭
            </Dialog.Close>
          </header>
          <div className="subagent-dialog__body">
            {loading && rows.length === 0 && (
              <div className="subagent-dialog__hint">正在加载子智能体时间线…</div>
            )}
            {!loading && error && rows.length === 0 && (
              <div className="subagent-dialog__hint subagent-dialog__hint--error">
                加载失败：{error}
              </div>
            )}
            {rows.length > 0 && (
              <div className="chat-column">
                {rows.map((row) => (
                  <MessageItem
                    isGenerating={false}
                    key={row.key}
                    onEditResend={async () => {}}
                    readOnly
                    row={row}
                    sessionId={childSessionId}
                  />
                ))}
              </div>
            )}
            {rows.length === 0 && !loading && (
              <SubagentFallback
                agentId={agentId}
                prompt={prompt}
                report={report}
                running={running}
                statusText={statusText}
                summary={summary}
                typeLabel={typeLabel}
              />
            )}
          </div>
        </Dialog.Popup>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

/**
 * SubagentFallback 是「拿不到可渲染子会话」时的兜底视图。
 *
 * 与桌面 renderSubagentFallback 同构：实例 ID / 任务 / 报告（或摘要）。
 * 旧数据（子会话只剩 system prompt）与运行中的瞬时未落盘都走这里，
 * 至少让用户看到这个子代理在做什么，而不是一个空对话框。
 */
function SubagentFallback({
  agentId,
  prompt,
  report,
  running,
  statusText,
  summary,
  typeLabel,
}: {
  agentId: string;
  prompt: string;
  report: string;
  running: boolean;
  statusText: string;
  summary: string;
  typeLabel: string;
}) {
  const hasContent = Boolean(prompt || report || summary);
  return (
    <div className="subagent-dialog__fallback">
      <div className="subagent-dialog__meta">
        {typeLabel && <span className="subagent-dialog__badge">{typeLabel}</span>}
        {statusText && (
          <span className="subagent-dialog__status" data-status={running ? 'running' : undefined}>
            {statusText}
          </span>
        )}
        {running && <Loader2 className="animate-spin" size={12} />}
      </div>
      {agentId && (
        <section className="subagent-dialog__section">
          <h4>实例 ID</h4>
          <code>{agentId}</code>
        </section>
      )}
      {prompt && (
        <section className="subagent-dialog__section">
          <h4>任务</h4>
          <p>{prompt}</p>
        </section>
      )}
      {report ? (
        <section className="subagent-dialog__section">
          <h4>报告</h4>
          <pre>{report}</pre>
        </section>
      ) : summary ? (
        <section className="subagent-dialog__section">
          <h4>摘要</h4>
          <p>{summary}</p>
        </section>
      ) : null}
      {running && (
        <div className="subagent-dialog__hint">
          子智能体正在运行，时间线会在落盘后自动出现。
        </div>
      )}
      {!running && !hasContent && <div className="subagent-dialog__hint">暂无内容</div>}
      {!running && hasContent && !report && !summary && (
        <div className="subagent-dialog__hint">
          这个子智能体没有落盘的时间线，下面是它的任务。
        </div>
      )}
    </div>
  );
}
