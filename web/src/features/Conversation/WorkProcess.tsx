import { useMemo, useState } from 'react';
import {
  ChevronRight,
  FileEdit,
  Search as SearchIcon,
  Terminal,
  Brain,
} from 'lucide-react';
import clsx from 'clsx';
import {
  formatGroupStatistics,
  groupIconCategory,
  groupWorkParts,
  toolActionLabel,
  toolTitle,
  type WorkCategory,
  type WorkEntry,
} from '@shared/work-groups';
import type { RowPart } from '@shared/history';
import { ReasoningBlock } from './ReasoningBlock';
import { ToolCallRow } from './ToolCallRow';
import { toolStepOf } from './model';

/**
 * WorkProcess 是「已工作」三级折叠的中间层：把一轮里的片段折成
 * 「单条」或「分组」，分组头上写统计（已探索 N 项，已执行 M 命令）。
 *
 * 结构与手机端完全一致（docs/ui/conversation-work-hierarchy-spec.md）：
 *
 *   轮级「已工作 N 秒」 → 分组级「已执行 M 命令」 → 单条「已执行 <标题>」
 *
 * 分组规则来自 shared/work-groups：思考与可归类工具（explore/run/change/
 * session）参与合并；正文、子智能体、未归类工具是硬边界。连续不足 2 条时
 * 退化为单条、不画组头——否则每条命令都套一个组，比不折叠还长。
 */
export function WorkProcess({
  parts,
  running,
}: {
  parts: RowPart[];
  /** 本轮仍在运行：尾组收起时显示当前活动项而不是统计。 */
  running?: boolean;
}) {
  const items = useMemo(() => groupWorkParts(parts), [parts]);
  if (items.length === 0) return null;

  return (
    <div className="chat-work-process">
      {items.map((item, index) => {
        // 最后一项是哪一组由「是否运行中」决定组头文案。
        const isTail = index === items.length - 1;
        if (item.kind === 'single') {
          const part = item.entry.part;
          if (part.kind === 'reasoning') {
            return (
              <ReasoningBlock
                hasTextOrTools
                key={item.key}
                streaming={Boolean(running && isTail)}
                text={part.text}
              />
            );
          }
          if (part.kind === 'tool') {
            return <ToolCallRow key={item.key} tool={toolStepOf(part.tool)} />;
          }
          // 正文不该走到这里（它是硬边界，groupWorkParts 会单独成项），
          // 真出现了就交回外层渲染，不在折叠区里重复画。
          return null;
        }
        return (
          <WorkGroup
            entries={item.entries}
            key={item.key}
            running={Boolean(running && isTail)}
          />
        );
      })}
    </div>
  );
}

/** groupIcon 按代表类别选图标，与手机端一致（修改 > 执行 > 探索 > 思考）。 */
function groupIcon(category: WorkCategory | 'reasoning') {
  switch (category) {
    case 'change':
      return <FileEdit size={13} />;
    case 'run':
      return <Terminal size={13} />;
    case 'explore':
      return <SearchIcon size={13} />;
    default:
      return <Brain size={13} />;
  }
}

function WorkGroup({ entries, running }: { entries: WorkEntry[]; running: boolean }) {
  const [open, setOpen] = useState(false);
  const statistics = useMemo(() => formatGroupStatistics(entries), [entries]);
  const category = useMemo(() => groupIconCategory(entries), [entries]);

  // 运行中收起时显示「执行中 <标题>」：统计数字会随每条命令跳动，
  // 用户更关心「现在在跑什么」。结构闭合后回到统计文案（与原版一致）。
  const active = entries[entries.length - 1];
  const activeLabel =
    active?.part.kind === 'tool'
      ? `${toolActionLabel(active.part.tool)} ${toolTitle(active.part.tool)}`
      : active?.part.kind === 'reasoning'
        ? '正在思考'
        : statistics;
  const headLabel = running && !open ? activeLabel : statistics;

  return (
    <div className="chat-work-group">
      <button
        aria-expanded={open}
        className="chat-work-group__head"
        onClick={() => setOpen((value) => !value)}
        title={open ? '收起这组过程' : '展开这组过程'}
        type="button"
      >
        <span className="chat-work-group__icon">{groupIcon(category)}</span>
        <span className="chat-work-group__label">{headLabel}</span>
        <ChevronRight
          className={clsx('chat-work-group__chevron')}
          data-open={open}
          size={12}
        />
      </button>

      {open && (
        <div className="chat-work-group__body">
          {entries.map((entry) =>
            entry.part.kind === 'reasoning' ? (
              <ReasoningBlock
                hasTextOrTools
                key={`r${entry.index}`}
                streaming={false}
                text={entry.part.text}
              />
            ) : entry.part.kind === 'tool' ? (
              <ToolCallRow key={`t${entry.index}`} tool={toolStepOf(entry.part.tool)} />
            ) : null
          )}
        </div>
      )}
    </div>
  );
}
