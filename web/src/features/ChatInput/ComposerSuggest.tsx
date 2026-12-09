import { useEffect, useMemo, useRef, useState } from 'react';
import { File as FileIcon, Folder, MessageSquare, Sparkles, Terminal } from 'lucide-react';
import {
  filesToCandidates,
  filterAppCommands,
  filterPluginCommands,
  filterSkills,
  filterSessions,
} from '@shared/composer-candidates';
import { applyCandidate, tokenAt, type ComposerToken } from '@shared/composer-trigger';
import { formatRelativeTime } from '../../lib/format';
import { api } from '../../services/api';
import { useAppStore } from '../../store/useAppStore';
import type { PluginCommandItem, WorkspaceFileEntry } from '../../types';

/** 面板里的一行：各 kind 统一成渲染需要的形状。 */
interface SuggestionRow {
  key: string;
  /** 插入到输入框的文本（含触发符）。 */
  insert: string;
  /** 用于 tail 替换比对的候选名（不含触发符）。 */
  candidate: string;
  label: string;
  description: string;
  tag?: string;
  icon: 'command' | 'skill' | 'file' | 'folder' | 'session';
}

interface ComposerSuggestProps {
  /** 当前输入文本（受控）。 */
  text: string;
  /** 光标位置（UTF-16）。 */
  caret: number;
  /** 采纳候选后的新文本与光标。 */
  onPick: (text: string, caret: number) => void;
  /** 关闭面板（Esc）。 */
  onDismiss: () => void;
}

const MAX_ROWS = 8;

/**
 * ComposerSuggest 是输入框的 / @ $ # 提词器浮层。
 *
 * 触发规则与候选构建全部来自 shared（与手机端、与内核 internal/composer
 * 同一套语义）：这里只负责取数据、画列表、把选中的候选替换进文本。
 *
 * 数据源按 kind 懒加载并缓存：文件搜索要打服务端、会话列表可能很长，
 * 每次按键都请求会打满网络。缓存以「kind + query」为键，query 变化才重取。
 */
export function ComposerSuggest({ text, caret, onPick, onDismiss }: ComposerSuggestProps) {
  const activeSessionId = useAppStore((s) => s.activeSessionId);
  const activeSnapshot = useAppStore((s) => s.activeSnapshot);
  const sessions = useAppStore((s) => s.sessions);
  const skills = useAppStore((s) => s.skills);

  const [index, setIndex] = useState(0);
  const [commands, setCommands] = useState<PluginCommandItem[]>([]);
  const [files, setFiles] = useState<WorkspaceFileEntry[]>([]);
  const rootRef = useRef<HTMLDivElement>(null);

  const token: ComposerToken | null = useMemo(() => tokenAt(text, caret), [text, caret]);
  const kind = token?.kind ?? null;
  const query = token?.query ?? '';

  // 命令清单与当前轮无关，只在首次打开 / 面板时取一次。
  useEffect(() => {
    if (kind !== 'slash' && kind !== 'skill') return;
    if (commands.length > 0) return;
    let cancelled = false;
    void api
      .getCommands()
      .then((list) => {
        if (!cancelled) setCommands(list);
      })
      .catch(() => {
        // 取不到就只展示本地 app 命令：提词器不该因为一个接口失败而整个消失。
      });
    return () => {
      cancelled = true;
    };
  }, [kind, commands.length]);

  // 文件搜索按 query 变化重新请求（服务端已按匹配度排序并限量）。
  useEffect(() => {
    if (kind !== 'mention') return;
    let cancelled = false;
    const timer = window.setTimeout(() => {
      void api
        .searchWorkspaceFiles(query, {
          workspace: activeSnapshot?.session?.workspacePath,
          limit: 50,
        })
        .then((list) => {
          if (!cancelled) setFiles(list);
        })
        .catch(() => {
          if (!cancelled) setFiles([]);
        });
    }, 120); // 防抖：连续输入只在停顿后发一次
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [kind, query, activeSnapshot?.session?.workspacePath]);

  const rows: SuggestionRow[] = useMemo(() => {
    if (!token) return [];
    switch (token.kind) {
      case 'slash':
        return [
          ...filterAppCommands(query).map((item) => ({
            key: `app:${item.name}`,
            insert: `/${item.name} `,
            candidate: item.name,
            label: `/${item.name}`,
            description: item.description,
            tag: item.tag,
            icon: 'command' as const,
          })),
          ...filterPluginCommands(commands, query).map((item) => ({
            key: `cmd:${item.name}`,
            insert: `/${item.name} `,
            candidate: item.name,
            label: `/${item.name}`,
            description: item.description,
            tag: item.tag,
            icon: 'command' as const,
          })),
        ];
      case 'skill':
        return filterSkills(skills, query).map((item) => ({
          key: `skill:${item.name}`,
          insert: `${text[token.start] ?? '$'}${item.name} `,
          candidate: item.name,
          label: item.name,
          description: item.description,
          tag: item.source || undefined,
          icon: 'skill' as const,
        }));
      case 'mention':
        return filesToCandidates(files).map((item) => ({
          key: `file:${item.path}`,
          insert: `@${item.path}${item.isDir ? '/' : ''} `,
          candidate: item.path,
          label: item.path,
          description: item.isDir ? '文件夹' : '',
          icon: item.isDir ? ('folder' as const) : ('file' as const),
        }));
      case 'session':
        return filterSessions(sessions, query, activeSessionId ?? undefined, formatRelativeTime).map(
          (item) => ({
            key: `session:${item.id}`,
            insert: `#${item.id} `,
            candidate: item.id,
            label: item.title,
            description: item.description,
            icon: 'session' as const,
          })
        );
      default:
        return [];
    }
  }, [token, query, commands, files, skills, sessions, activeSessionId, text]);

  // query 变化后旧下标可能越界：回到第一行，避免回车选到不存在的项。
  useEffect(() => {
    setIndex(0);
  }, [kind, query]);

  if (!token || rows.length === 0) return null;

  const visible = rows.slice(0, MAX_ROWS);
  const active = Math.min(index, visible.length - 1);

  const pick = (row: SuggestionRow) => {
    const result = applyCandidate(text, token, row.insert, row.candidate);
    onPick(result.text, result.caret);
  };

  return (
    <div
      className="composer-suggest"
      onKeyDown={(event) => {
        // 键盘事件在输入框上：这里只处理面板自己的导航，
        // 其余（输入、提交）必须继续冒泡给输入框。
        if (event.key === 'ArrowDown') {
          event.preventDefault();
          setIndex((value) => (value + 1) % visible.length);
        } else if (event.key === 'ArrowUp') {
          event.preventDefault();
          setIndex((value) => (value - 1 + visible.length) % visible.length);
        } else if (event.key === 'Enter' || event.key === 'Tab') {
          event.preventDefault();
          pick(visible[active]);
        } else if (event.key === 'Escape') {
          event.preventDefault();
          onDismiss();
        }
      }}
      ref={rootRef}
      role="listbox"
    >
      {visible.map((row, rowIndex) => (
        <button
          aria-selected={rowIndex === active}
          className="composer-suggest__row"
          data-active={rowIndex === active || undefined}
          key={row.key}
          onMouseDown={(event) => {
            // 用 mousedown 而不是 click：click 会先让输入框失焦，
            // 光标的 UTF-16 位置在替换时已经不可靠。
            event.preventDefault();
            pick(row);
          }}
          role="option"
          type="button"
        >
          <span className="composer-suggest__icon">
            <SuggestionIcon kind={row.icon} />
          </span>
          <span className="composer-suggest__label">{row.label}</span>
          {row.description && (
            <span className="composer-suggest__desc">{row.description}</span>
          )}
          {row.tag && <span className="composer-suggest__tag">{row.tag}</span>}
        </button>
      ))}
    </div>
  );
}

function SuggestionIcon({ kind }: { kind: SuggestionRow['icon'] }) {
  switch (kind) {
    case 'folder':
      return <Folder size={13} />;
    case 'file':
      return <FileIcon size={13} />;
    case 'skill':
      return <Sparkles size={13} />;
    case 'session':
      return <MessageSquare size={13} />;
    default:
      return <Terminal size={13} />;
  }
}
