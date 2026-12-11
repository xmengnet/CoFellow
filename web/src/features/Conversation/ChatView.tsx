import { useMemo } from 'react';
import { ArrowDown, Folder, Terminal as TerminalIcon, PanelRight } from 'lucide-react';
import clsx from 'clsx';
import { useAppStore } from '../../store/useAppStore';
import { ChatInput } from '../ChatInput';
import { ComposerStatusRow } from '../ChatInput/ComposerStatusRow';
import { Interactions } from '../Interactions';
import { SidePane } from '../SidePane';
import { TerminalDrawer } from '../Terminal/TerminalDrawer';
import { baseName, cleanSessionTitle } from '../../lib/format';
import { ProductAvatar } from '../../ui/ProductAvatar';
import { MessageItem } from './MessageItem';
import { SubagentDirectoryProvider } from './SubagentDirectory';
import { Welcome } from './Welcome';
import { WorkingStatusRow } from './WorkingStatusRow';
import { buildChatRows } from './model';
import { mergePending } from '@shared/stream';
import { useAutoScroll } from './useAutoScroll';
import './chat.css';

const EMPTY_MESSAGES: never[] = [];
const EMPTY_INTERACTIONS: never[] = [];

function shortWorkspace(path?: string): string {
  if (!path || path === '.' || path === './') return '';
  const parts = path.split(/[\\/]+/).filter(Boolean);
  return parts.slice(-2).join('/');
}

export function ChatView() {
  const activeSessionId = useAppStore((s) => s.activeSessionId);
  const activeSnapshot = useAppStore((s) => s.activeSnapshot);
  const isDraft = useAppStore((s) => s.isDraft);
  const draftProject = useAppStore((s) => s.draftProject);
  const stream = useAppStore((s) => s.stream);
  const isGenerating = useAppStore((s) => s.isGenerating);
  const projects = useAppStore((s) => s.projects);
  const editAndResend = useAppStore((s) => s.editAndResend);
  const setComposerDraft = useAppStore((s) => s.setComposerDraft);
  const isLoadingSession = useAppStore((s) => s.isLoadingSession);
  const terminalDrawerOpen = useAppStore((s) => s.terminalDrawerOpen);
  const toggleTerminalDrawer = useAppStore((s) => s.toggleTerminalDrawer);
  const sidePaneOpen = useAppStore((s) => s.sidePaneOpen);
  const toggleSidePane = useAppStore((s) => s.toggleSidePane);

  const session = activeSnapshot?.session;
  const messages = session?.messages ?? EMPTY_MESSAGES;
  // 待处理卡片来自两处：快照的实时状态，与事件流里已收到但快照还没追上的。
  // 只取快照会让「刚弹出的新审批」等到下一次刷新才出现；只取事件会让重进页面
  // 时本该还在的卡片消失。mergePending 按 requestId 合并、快照在前（稳定顺序）。
  const pendingInteractions = useMemo(
    () => mergePending(activeSnapshot?.pendingInteractions ?? EMPTY_INTERACTIONS, stream.pending),
    [activeSnapshot?.pendingInteractions, stream.pending]
  );
  const hasPending = pendingInteractions.length > 0;

  const turns = useMemo(
    () => buildChatRows(messages, stream, activeSnapshot?.running, activeSnapshot?.lastTurnId),
    [messages, stream, activeSnapshot?.running, activeSnapshot?.lastTurnId]
  );

  const { scrollRef, atBottom, onScroll, scrollToBottom } = useAutoScroll(
    activeSessionId,
    turns
  );

  if (!isDraft && !activeSessionId) {
    return (
      <div className="chat-root">
        <div className="chat-empty">
          <ProductAvatar size={48} />
          <div className="chat-empty__title">选择一个任务开始</div>
          <div className="chat-empty__desc">
            从左侧打开已有任务，或新建一个任务。
          </div>
        </div>
      </div>
    );
  }

  if (!isDraft && !session) {
    return (
      <div className="chat-root">
        <div className="chat-empty">
          <div className="chat-empty__desc">
            {isLoadingSession ? '正在加载会话…' : '会话不可用'}
          </div>
        </div>
      </div>
    );
  }

  let projectName = '';
  let title = '新任务';
  let workspace = '';
  let fullWorkspace = '';

  if (isDraft) {
    if (draftProject) {
      projectName = draftProject.name;
      workspace = shortWorkspace(draftProject.path);
      fullWorkspace = draftProject.path;
    }
  } else if (session) {
    const project = projects.find((item) => item.id === session.projectId);
    projectName =
      project?.name ||
      (session.projectId ? baseName(session.workspacePath) || '未知项目' : '');
    title = cleanSessionTitle(session.title || '新任务', projectName);
    workspace = shortWorkspace(session.workspacePath);
    fullWorkspace = session.workspacePath;
  }

  return (
    <SubagentDirectoryProvider
      messageCount={messages.length}
      running={activeSnapshot?.running}
      sessionId={activeSessionId}
    >
    <div className="chat-root">
      <header className="chat-header">
        <div className="chat-header__inner">
          <div className="chat-title">
            {title}
            {isDraft && <span className="ui-tag" style={{ marginLeft: 8, fontSize: 11 }}>草稿</span>}
          </div>
          <div className="chat-header__meta">
            {/*
              项目名 + 工作区一起显示：手机上列表把所有项目的任务平铺在一起，
              进到内容页如果只看到工作区路径，用户分不清这是单条任务
              还是某个项目里的一条。项目名用正文色、路径用弱色，一眼能分开。
            */}
            {(projectName || workspace) && (
              <div className="chat-workspace" title={fullWorkspace}>
                <Folder size={12} strokeWidth={1.5} />
                {projectName && <span className="chat-workspace__project">{projectName}</span>}
                {projectName && workspace && <span className="chat-workspace__sep">·</span>}
                {workspace && <span className="chat-workspace__path">{workspace}</span>}
              </div>
            )}
            {isGenerating && <span className="chat-header__status">生成中…</span>}
          </div>
          <div className="chat-header__actions">
            <button
              aria-label={terminalDrawerOpen ? '收起底部终端' : '展开底部终端'}
              className="chat-header__btn"
              data-active={terminalDrawerOpen}
              onClick={() => toggleTerminalDrawer()}
              title={terminalDrawerOpen ? '收起底部终端' : '在最下方展开终端'}
              type="button"
            >
              <TerminalIcon size={14} />
              <span>终端</span>
            </button>
            <button
              aria-label={sidePaneOpen ? '收起右侧面板' : '展开右侧面板'}
              className="chat-header__btn"
              data-active={sidePaneOpen}
              onClick={() => toggleSidePane()}
              title={sidePaneOpen ? '收起右侧面板' : '打开右侧工作区面板'}
              type="button"
            >
              <PanelRight size={14} />
              <span>面板</span>
            </button>
          </div>
        </div>
      </header>

      <div className="chat-body-split">
        <div className="chat-main-area">
          <div className="chat-scroll-wrap">
            <div ref={scrollRef} className="chat-scroll" onScroll={onScroll}>
              <div
                className={clsx(
                  'chat-column',
                  turns.length === 0 && 'chat-column--welcome'
                )}
              >
                {turns.length === 0 ? (
                  <Welcome onPick={setComposerDraft} />
                ) : (
                  <>
                    {turns.map((turn) => (
                      <MessageItem
                        isGenerating={isGenerating}
                        key={turn.key}
                        onEditResend={editAndResend}
                        row={turn}
                        sessionId={activeSessionId ?? undefined}
                      />
                    ))}
                    {isGenerating && turns[turns.length - 1]?.kind === 'user' && (
                      <div style={{ padding: '4px 0 8px 4px' }}>
                        <WorkingStatusRow startedAt={turns[turns.length - 1]?.createdAt} />
                      </div>
                    )}
                  </>
                )}
              </div>
            </div>

            {!atBottom && (
              <button
                aria-label="回到底部"
                className="chat-jump"
                title="回到底部"
                type="button"
                onClick={scrollToBottom}
              >
                <ArrowDown size={14} />
              </button>
            )}
          </div>

          {hasPending ? (
            <Interactions interactions={pendingInteractions} />
          ) : (
            <>
              {/* 状态胶囊行：待办 / 本轮文件变更 / 子智能体。
                  数据来自 shared/status（手机端读同一份），
                  只从渲染行里的工具卡推导，不新增接口字段。 */}
              <ComposerStatusRow rows={turns} />
              <ChatInput />
            </>
          )}

          {/* 底部终端抽屉：在最下方展开，向上拖动调节高度 */}
          <TerminalDrawer sessionId={activeSessionId} workspaceDir={fullWorkspace} />
        </div>

        <SidePane sessionId={activeSessionId} workspaceDir={fullWorkspace} />
      </div>
    </div>
    </SubagentDirectoryProvider>
  );
}
