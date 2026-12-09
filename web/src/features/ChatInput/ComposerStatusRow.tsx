import { useMemo, useState } from 'react';
import { ChevronRight, FileDiff, ListTodo, Users } from 'lucide-react';
import {
  currentTurnFileChanges,
  currentTurnSubagents,
  latestTodos,
} from '@shared/status';
import type { HistoryRow } from '@shared/history';
import type { SubagentView } from '@shared/status';

/**
 * ComposerStatusRow 是输入框上方的状态胶囊行：待办 / 本轮文件变更 / 子智能体。
 *
 * 数据来自 shared/status（手机端读同一份），只从渲染行里的工具卡推导，
 * 不新增接口字段。三个统计口径完全共用：
 *
 *   - 待办：最近一次 TodoWrite 类调用的列表（跨轮保留，直到被新列表覆盖）；
 *   - 文件变更：本轮（最后一条 user 之后）成功的写文件工具，按路径去重；
 *   - 子智能体：本轮 Agent/Task 调用及运行态。
 *
 * 为什么每个胶囊点开都是一张表：数字只能告诉用户「有变化」，
 * 具体哪几条待办、改了哪几个文件要他点开才看得到。
 */
export function ComposerStatusRow({ rows }: { rows: HistoryRow[] }) {
  const [open, setOpen] = useState<null | 'todos' | 'changes' | 'subagents'>(null);

  const todos = useMemo(() => latestTodos(rows), [rows]);
  const changes = useMemo(() => currentTurnFileChanges(rows), [rows]);
  const subagents = useMemo(() => currentTurnSubagents(rows), [rows]);

  const hasAny = Boolean(todos || changes || subagents);
  if (!hasAny) return null;

  return (
    <div className="composer-status">
      <div className="composer-status__chips">
        {todos && (
          <Chip
            active={open === 'todos'}
            icon={<ListTodo size={13} />}
            label="待办事项"
            onClick={() => setOpen(open === 'todos' ? null : 'todos')}
          >
            <span className="composer-status__text">
              处理中 {todos.done}/{todos.total}
            </span>
          </Chip>
        )}

        {changes && (
          <Chip
            active={open === 'changes'}
            icon={<FileDiff size={13} />}
            label="本轮文件变更"
            onClick={() => setOpen(open === 'changes' ? null : 'changes')}
          >
            <span className="composer-status__text">{changes.count} 个文件变更</span>
            <span className="composer-status__add">+{changes.added}</span>
            <span className="composer-status__del">-{changes.removed}</span>
          </Chip>
        )}

        {subagents && (
          <Chip
            active={open === 'subagents'}
            icon={<Users size={13} />}
            label="子智能体"
            onClick={() => setOpen(open === 'subagents' ? null : 'subagents')}
          >
            <span className="composer-status__text">
              子智能体 {subagents.total}
              {subagents.running > 0 && ` · ${subagents.running} 运行中`}
            </span>
          </Chip>
        )}
      </div>

      {open && (
        <div className="composer-status__panel">
          <div className="composer-status__panel-head">
            <span className="composer-status__panel-title">
              {open === 'todos' ? '待办事项' : open === 'changes' ? '本轮文件变更' : '子智能体'}
            </span>
            <button
              className="composer-status__panel-close"
              onClick={() => setOpen(null)}
              type="button"
            >
              收起
            </button>
          </div>

          {open === 'todos' && todos && <TodoTable items={todos.items} />}
          {open === 'changes' && changes && <ChangesTable files={changes.files} />}
          {open === 'subagents' && subagents && <SubagentsTable items={subagents.items} />}
        </div>
      )}
    </div>
  );
}

function Chip({
  icon,
  label,
  active,
  onClick,
  children,
}: {
  icon: React.ReactNode;
  label: string;
  active: boolean;
  onClick: () => void;
  children: React.ReactNode;
}) {
  return (
    <button
      aria-expanded={active}
      aria-label={label}
      className="composer-status__chip"
      data-active={active || undefined}
      onClick={onClick}
      title={label}
      type="button"
    >
      <span className="composer-status__icon">{icon}</span>
      {children}
      <ChevronRight
        className="composer-status__chevron"
        data-open={active || undefined}
        size={11}
      />
    </button>
  );
}

function TodoTable({ items }: { items: Array<{ content: string; status: string }> }) {
  return (
    <ul className="composer-status__list">
      {items.map((item, index) => (
        <li className="composer-status__row" data-status={item.status} key={index}>
          <span className="composer-status__dot" data-status={item.status} />
          <span className="composer-status__row-text">{item.content}</span>
          <span className="composer-status__row-meta">{todoStatusLabel(item.status)}</span>
        </li>
      ))}
    </ul>
  );
}

/** todoStatusLabel 把内核状态词折成中文（与桌面同口径）。 */
function todoStatusLabel(status: string): string {
  if (status === 'completed') return '已完成';
  if (status === 'in_progress') return '进行中';
  return '待开始';
}

function ChangesTable({ files }: { files: Array<{ path: string; added: number; removed: number }> }) {
  return (
    <ul className="composer-status__list">
      {files.map((file) => (
        <li className="composer-status__row" key={file.path}>
          <span className="composer-status__row-text" title={file.path}>
            {file.path}
          </span>
          <span className="composer-status__add">+{file.added}</span>
          <span className="composer-status__del">-{file.removed}</span>
        </li>
      ))}
    </ul>
  );
}

function SubagentsTable({ items }: { items: SubagentView[] }) {
  return (
    <ul className="composer-status__list">
      {items.map((item, index) => {
        const running = item.status === 'running';
        return (
          <li className="composer-status__row" key={`${item.name}-${index}`}>
            <span className="composer-status__dot" data-status={running ? 'in_progress' : 'completed'} />
            <span className="composer-status__row-text">{item.name}</span>
            <span className="composer-status__row-meta">{running ? '运行中' : '已完成'}</span>
          </li>
        );
      })}
    </ul>
  );
}
