import { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react';
import { Dialog } from '@base-ui/react/dialog';
import { buildHistory } from '@shared/history';
import type { HistoryRow } from '@shared/history';
import {
  subagentDirectoryFromApi,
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

interface SubagentDirectoryValue {
  apiItems: SubagentApiItem[];
  byToolCallId: Map<string, SubagentDirectoryItem>;
  openSubagent(childSessionId?: string, title?: string): void;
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
  const [target, setTarget] = useState<{ id: string; title: string } | null>(null);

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

  const openSubagent = useCallback((childSessionId?: string, title?: string) => {
    if (!childSessionId) return;
    setTarget({ id: childSessionId, title: title || '子智能体' });
  }, []);

  const value = useMemo(
    () => ({ apiItems, byToolCallId, openSubagent }),
    [apiItems, byToolCallId, openSubagent]
  );

  return (
    <SubagentDirectoryContext.Provider value={value}>
      {children}
      <SubagentDialog onClose={() => setTarget(null)} target={target} />
    </SubagentDirectoryContext.Provider>
  );
}

function SubagentDialog({
  target,
  onClose,
}: {
  target: { id: string; title: string } | null;
  onClose(): void;
}) {
  const [rows, setRows] = useState<HistoryRow[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const targetId = target?.id ?? '';

  useEffect(() => {
    if (!targetId) {
      setRows([]);
      setError('');
      setLoading(false);
      return;
    }
    let cancelled = false;
    setLoading(true);
    setError('');
    setRows([]);
    api
      .getSessionSnapshot(targetId)
      .then((snapshot) => {
        if (cancelled) return;
        setRows(buildHistory((snapshot.session?.messages ?? []) as never));
      })
      .catch((cause: unknown) => {
        if (!cancelled) setError(cause instanceof Error ? cause.message : String(cause));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [targetId]);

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
            </div>
            <Dialog.Close className="subagent-dialog__close" type="button">
              关闭
            </Dialog.Close>
          </header>
          <div className="subagent-dialog__body">
            {loading && <div className="subagent-dialog__hint">正在加载子智能体时间线…</div>}
            {!loading && error && (
              <div className="subagent-dialog__hint subagent-dialog__hint--error">
                加载失败：{error}
              </div>
            )}
            {!loading && !error && rows.length === 0 && (
              <div className="subagent-dialog__hint">这个子智能体还没有落盘的消息。</div>
            )}
            {!loading && !error && rows.length > 0 && (
              <div className="chat-column">
                {rows.map((row) => (
                  <MessageItem
                    isGenerating={false}
                    key={row.key}
                    onEditResend={async () => {}}
                    readOnly
                    row={row}
                    sessionId={targetId}
                  />
                ))}
              </div>
            )}
          </div>
        </Dialog.Popup>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
