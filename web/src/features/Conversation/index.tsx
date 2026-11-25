import React, { useEffect, useRef, useMemo } from 'react';
import { Bug, Check, Code2, Compass, Copy, Edit2, Folder, Terminal } from 'lucide-react';
import { useAppStore } from '../../store/useAppStore';
import { MarkdownView } from '../../components/MarkdownView';
import { ThinkingBlock } from './ThinkingBlock';
import { ToolCard } from './ToolCard';
import { Interactions } from '../Interactions';
import { ChatInput } from '../ChatInput';
import { aggregateMessagesIntoTurns, ConversationTurn } from '../../types';
import { baseName, cleanSessionTitle } from '../../lib/format';
import { ProductAvatar } from '../../ui/ProductAvatar';

export const Conversation: React.FC = () => {
  const activeSessionId = useAppStore((s) => s.activeSessionId);
  const activeSnapshot = useAppStore((s) => s.activeSnapshot);
  const streamingMessage = useAppStore((s) => s.streamingMessage);
  const isGenerating = useAppStore((s) => s.isGenerating);
  const projects = useAppStore((s) => s.projects);
  const sendMessage = useAppStore((s) => s.sendMessage);
  const editAndResend = useAppStore((s) => s.editAndResend);
  // 上下文压缩提示：只展示「这里压缩过」，不混入对话消息。
  const compactionNotices = useAppStore((s) => s.compactionNotices);

  const scrollRef = useRef<HTMLDivElement>(null);

  const session = activeSnapshot?.session;
  const messages = session?.messages || [];
  const notices = (activeSessionId ? compactionNotices[activeSessionId] : undefined) || [];
  const pendingInteractions = activeSnapshot?.pendingInteractions || [];

  // 使用 LobeHub 级回合聚合算法收敛流水消息
  const turns = useMemo(() => {
    return aggregateMessagesIntoTurns(messages, streamingMessage);
  }, [messages, streamingMessage]);

  // 自动平滑触底
  useEffect(() => {
    if (scrollRef.current) {
      scrollRef.current.scrollTop = scrollRef.current.scrollHeight;
    }
  }, [turns, pendingInteractions]);

  if (!activeSessionId) {
    return (
      <div className="conversation-root">
        <div className="empty-hero" style={{ flex: 1, justifyContent: 'center' }}>
          <div className="empty-hero__avatar">
            <ProductAvatar size={40} />
          </div>
          <div className="empty-hero__title">选择一个任务开始</div>
          <div className="empty-hero__desc">从左侧打开已有任务，或新建一个任务。</div>
        </div>
      </div>
    );
  }

  const project = projects.find((item) => item.id === session?.projectId);
  const projectName =
    project?.name ||
    (session?.projectId ? baseName(session.workspacePath) || '项目已移除' : '');
  const headerTitle = cleanSessionTitle(session?.title || '新任务', projectName);

  return (
    <div className="conversation-root">
      <div className="conversation-header">
        <div className="conversation-crumb">
          {projectName && (
            <>
              <span className="conversation-crumb__project">
                <Folder size={14} strokeWidth={1.5} />
                {projectName}
              </span>
              <span className="conversation-crumb__sep">/</span>
            </>
          )}
          <span className="conversation-crumb__title">{headerTitle}</span>
        </div>

        <div className="conversation-meta">
          {session?.workspacePath && (
            <span className="conversation-path" title={session.workspacePath}>
              {session.workspacePath.split('/').slice(-2).join('/')}
            </span>
          )}
          <span>{turns.length} 回合</span>
        </div>
      </div>

      <div ref={scrollRef} className="conversation-scroll">
        <div className="conversation-column">
          {turns.length === 0 && (
            <div className="empty-hero">
              <div className="empty-hero__avatar">
                <ProductAvatar size={40} />
              </div>
              <h2 className="empty-hero__title">探索当前项目或创建新任务</h2>
              <p className="empty-hero__desc">
                CoFellow 具备上下文理解、多步工具调用（代码检索、文件编辑、命令行执行）与自动化推理能力。
              </p>

              <div className="quick-prompts">
                <QuickPromptCard
                  icon={<Compass size={14} />}
                  title="探索当前代码库"
                  desc="梳理工作区目录架构与核心模块划分"
                  onClick={() => sendMessage('请帮我分析当前工作区的目录结构与主要模块功能')}
                />
                <QuickPromptCard
                  icon={<Code2 size={14} />}
                  title="实现新特性"
                  desc="编写组件、对接接口或重构功能"
                  onClick={() => sendMessage('我想在现有项目中新增一个功能，请指导我')}
                />
                <QuickPromptCard
                  icon={<Bug size={14} />}
                  title="诊断与排查"
                  desc="排查编译警告、单元测试失败与逻辑缺陷"
                  onClick={() => sendMessage('帮我检查代码中潜在的错误或执行测试用例')}
                />
                <QuickPromptCard
                  icon={<Terminal size={14} />}
                  title="自动化脚本"
                  desc="编写自动化任务、Makefile 或构建脚本"
                  onClick={() => sendMessage('帮我优化当前的编译与打包脚本')}
                />
              </div>
            </div>
          )}

          {turns.map((turn, index) => (
            <TurnItem
              key={turn.id || index}
              turn={turn}
              isGenerating={isGenerating}
              onEditResend={editAndResend}
            />
          ))}

          {notices.map((notice, index) => (
            <div key={`compact-notice-${index}`} className="turn-compact-notice" role="status">
              <span className="turn-compact-notice__line" />
              <span className="turn-compact-notice__text">{notice}</span>
              <span className="turn-compact-notice__line" />
            </div>
          ))}

          <Interactions interactions={pendingInteractions} />
        </div>
      </div>

      <ChatInput />
    </div>
  );
};

const TurnItem: React.FC<{
  turn: ConversationTurn;
  isGenerating: boolean;
  onEditResend: (messageIndex: number, newText: string) => Promise<void>;
}> = ({ turn, isGenerating, onEditResend }) => {
  const isUser = turn.role === 'user';
  const [copied, setCopied] = React.useState(false);
  const [editing, setEditing] = React.useState(false);
  const [draft, setDraft] = React.useState(turn.text);

  const handleCopy = () => {
    void navigator.clipboard.writeText(turn.text);
    setCopied(true);
    setTimeout(() => setCopied(false), 1500);
  };

  if (isUser) {
    const canEdit = typeof turn.messageIndex === 'number' && !isGenerating;

    const submitEdit = async () => {
      const text = draft.trim();
      if (!text || turn.messageIndex === undefined) return;
      setEditing(false);
      await onEditResend(turn.messageIndex, text);
    };

    return (
      <div className="turn-user">
        <div className="turn-user__content">
          {editing ? (
            <div className="turn-user__editor">
              <textarea
                autoFocus
                rows={Math.min(Math.max(draft.split('\n').length, 2), 10)}
                value={draft}
                onChange={(event) => setDraft(event.target.value)}
                onKeyDown={(event) => {
                  if (event.key === 'Enter' && !event.shiftKey) {
                    event.preventDefault();
                    void submitEdit();
                  }
                  if (event.key === 'Escape') setEditing(false);
                }}
              />
              <div className="turn-editor__footer">
                <span className="turn-editor__hint">
                  保存后将截断此条之后的历史并重新发送
                </span>
                <div style={{ display: 'flex', gap: 6 }}>
                  <button
                    className="ui-button ui-button--ghost ui-button--sm"
                    type="button"
                    onClick={() => {
                      setDraft(turn.text);
                      setEditing(false);
                    }}
                  >
                    取消
                  </button>
                  <button
                    className="ui-button ui-button--primary ui-button--sm"
                    disabled={!draft.trim()}
                    type="button"
                    onClick={() => void submitEdit()}
                  >
                    截断并重发
                  </button>
                </div>
              </div>
            </div>
          ) : (
            <div className="turn-user__bubble">{turn.text}</div>
          )}

          {canEdit && !editing && (
            <div className="turn-actions">
              <button
                className="turn-text-button"
                title="编辑并截断重发"
                type="button"
                onClick={() => {
                  setDraft(turn.text);
                  setEditing(true);
                }}
              >
                <Edit2 size={11} />
                编辑重发
              </button>
              <button className="turn-text-button" title="复制" type="button" onClick={handleCopy}>
                <Copy size={11} />
                {copied ? '已复制' : '复制'}
              </button>
            </div>
          )}
        </div>
      </div>
    );
  }

  return (
    <div className="turn-assistant">
      <div className="turn-avatar">
        <ProductAvatar size={28} />
      </div>

      <div className="turn-body">
        <div className="turn-meta">CoFellow</div>

        {turn.reasoning && (
          <ThinkingBlock content={turn.reasoning} isStreaming={turn.isStreaming && !turn.text} />
        )}

        {turn.toolSteps && turn.toolSteps.length > 0 && (
          <div style={{ margin: '6px 0 10px 0', display: 'flex', flexDirection: 'column', gap: 4 }}>
            {turn.toolSteps.map((tool, index) => (
              <ToolCard key={tool.id || index} tool={tool} />
            ))}
          </div>
        )}

        {turn.text ? (
          <div className="turn-markdown">
            <MarkdownView content={turn.text} />
            <div className="turn-markdown__actions">
              <button className="turn-text-button" title="复制全文" type="button" onClick={handleCopy}>
                {copied ? <Check size={11} color="var(--color-success)" /> : <Copy size={11} />}
                <span>{copied ? '已复制' : '复制'}</span>
              </button>
            </div>
          </div>
        ) : turn.isStreaming && !turn.reasoning && turn.toolSteps.length === 0 ? (
          <div className="animate-pulse" style={{ padding: '4px 0', fontSize: 14, color: 'var(--color-text-tertiary)' }}>
            正在思考与准备响应…
          </div>
        ) : null}
      </div>
    </div>
  );
};

const QuickPromptCard: React.FC<{
  icon: React.ReactNode;
  title: string;
  desc: string;
  onClick: () => void;
}> = ({ icon, title, desc, onClick }) => (
  <button className="quick-prompt" type="button" onClick={onClick}>
    <div className="quick-prompt__title">
      {icon}
      <span>{title}</span>
    </div>
    <div className="quick-prompt__desc">{desc}</div>
  </button>
);
