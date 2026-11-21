import React, { useEffect, useRef, useMemo } from 'react';
import {
  Bot,
  Sparkles,
  Compass,
  Code2,
  Bug,
  Terminal,
  FolderGit2,
  Copy,
  Check,
  Edit2,
} from 'lucide-react';
import { useAppStore } from '../../store/useAppStore';
import { MarkdownView } from '../../components/MarkdownView';
import { ThinkingBlock } from './ThinkingBlock';
import { ToolCard } from './ToolCard';
import { Interactions } from '../Interactions';
import { ChatInput } from '../ChatInput';
import {
  aggregateMessagesIntoTurns,
  ConversationTurn,
} from '../../types';

export const Conversation: React.FC = () => {
  const activeSessionId = useAppStore((s) => s.activeSessionId);
  const activeSnapshot = useAppStore((s) => s.activeSnapshot);
  const streamingMessage = useAppStore((s) => s.streamingMessage);
  const isGenerating = useAppStore((s) => s.isGenerating);
  const sendMessage = useAppStore((s) => s.sendMessage);
  const editAndResend = useAppStore((s) => s.editAndResend);

  const scrollRef = useRef<HTMLDivElement>(null);

  const session = activeSnapshot?.session;
  const messages = session?.messages || [];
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
      <div
        style={{
          flex: 1,
          height: '100%',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'center',
          flexDirection: 'column',
          gap: 12,
          color: 'var(--color-text-tertiary)',
          backgroundColor: 'var(--color-bg-layout)',
        }}
      >
        <div
          style={{
            width: 56,
            height: 56,
            borderRadius: 'var(--radius-lg)',
            backgroundColor: 'var(--color-bg-container)',
            border: '1px solid var(--color-border)',
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center',
            color: 'var(--color-primary)',
          }}
        >
          <Bot size={28} />
        </div>
        <div style={{ fontSize: 14 }}>请在左侧选择一个会话或点击新建任务</div>
      </div>
    );
  }

  // 清洗展示标题
  let headerTitle = session?.title || '新对话';
  let projectTag = session?.projectId || '';
  if (headerTitle.includes(' · ')) {
    const parts = headerTitle.split(' · ');
    if (!projectTag) projectTag = parts[0];
    headerTitle = parts.slice(1).join(' · ');
  }

  return (
    <div
      style={{
        flex: 1,
        height: '100%',
        display: 'flex',
        flexDirection: 'column',
        backgroundColor: 'var(--color-bg-layout)',
        position: 'relative',
        overflow: 'hidden',
      }}
    >
      {/* 顶部标题栏 (精细留白与工作区 Tag) */}
      <div
        style={{
          height: 'var(--header-height)',
          borderBottom: '1px solid var(--color-border)',
          backgroundColor: 'var(--color-bg-container)',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          padding: '0 24px',
          flexShrink: 0,
          zIndex: 10,
        }}
      >
        <div style={{ display: 'flex', alignItems: 'center', gap: 10, minWidth: 0 }}>
          {projectTag && (
            <span
              style={{
                fontSize: 11,
                fontWeight: 600,
                color: 'var(--color-primary)',
                backgroundColor: 'var(--color-primary-bg)',
                padding: '2px 8px',
                borderRadius: 'var(--radius-xs)',
                display: 'inline-flex',
                alignItems: 'center',
                gap: 4,
                flexShrink: 0,
              }}
            >
              <FolderGit2 size={12} />
              {projectTag}
            </span>
          )}

          <span
            style={{
              fontWeight: 600,
              fontSize: 14.5,
              color: 'var(--color-text)',
              whiteSpace: 'nowrap',
              overflow: 'hidden',
              textOverflow: 'ellipsis',
            }}
          >
            {headerTitle}
          </span>
        </div>

        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: 12,
            fontSize: 12,
            color: 'var(--color-text-tertiary)',
            flexShrink: 0,
          }}
        >
          {session?.workspacePath && (
            <span
              style={{
                fontFamily: 'var(--font-mono)',
                fontSize: 11,
                padding: '2px 6px',
                borderRadius: 'var(--radius-xs)',
                backgroundColor: 'var(--color-bg-container-secondary)',
                border: '1px solid var(--color-border)',
              }}
              title={session.workspacePath}
            >
              {session.workspacePath.split('/').slice(-2).join('/')}
            </span>
          )}
          <span>{turns.length} 回合</span>
        </div>
      </div>

      {/* 消息滚动流 (强制 860px 优雅居中排版) */}
      <div
        ref={scrollRef}
        style={{
          flex: 1,
          overflowY: 'auto',
          padding: '24px 20px',
        }}
      >
        <div
          style={{
            maxWidth: 860,
            margin: '0 auto',
            width: '100%',
          }}
        >
          {/* 空状态欢迎屏 */}
          {turns.length === 0 && (
            <div
              style={{
                padding: '60px 0',
                display: 'flex',
                flexDirection: 'column',
                alignItems: 'center',
                textAlign: 'center',
              }}
            >
              <div
                style={{
                  width: 52,
                  height: 52,
                  borderRadius: 'var(--radius-lg)',
                  backgroundColor: 'var(--color-primary-bg)',
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'center',
                  marginBottom: 16,
                  color: 'var(--color-primary)',
                }}
              >
                <Sparkles size={26} />
              </div>
              <h2 style={{ fontSize: 18, fontWeight: 600, marginBottom: 8 }}>
                探索当前项目或创建新任务
              </h2>
              <p
                style={{
                  fontSize: 13,
                  color: 'var(--color-text-secondary)',
                  maxWidth: 480,
                  marginBottom: 32,
                  lineHeight: 1.5,
                }}
              >
                CoFellow 具备上下文理解、多步工具调用（代码检索、文件编辑、命令行执行）与自动化推理能力。
              </p>

              <div
                style={{
                  display: 'grid',
                  gridTemplateColumns: 'repeat(auto-fit, minmax(220px, 1fr))',
                  gap: 12,
                  width: '100%',
                }}
              >
                <QuickPromptCard
                  icon={<Compass size={15} />}
                  title="探索当前代码库"
                  desc="梳理工作区目录架构与核心模块划分"
                  onClick={() => sendMessage('请帮我分析当前工作区的目录结构与主要模块功能')}
                />
                <QuickPromptCard
                  icon={<Code2 size={15} />}
                  title="实现新特性"
                  desc="编写组件、对接接口或重构功能"
                  onClick={() => sendMessage('我想在现有项目中新增一个功能，请指导我')}
                />
                <QuickPromptCard
                  icon={<Bug size={15} />}
                  title="诊断与排查"
                  desc="排查编译警告、单元测试失败与逻辑缺陷"
                  onClick={() => sendMessage('帮我检查代码中潜在的错误或执行测试用例')}
                />
                <QuickPromptCard
                  icon={<Terminal size={15} />}
                  title="自动化脚本"
                  desc="编写自动化任务、Makefile 或构建脚本"
                  onClick={() => sendMessage('帮我优化当前的编译与打包脚本')}
                />
              </div>
            </div>
          )}

          {/* 渲染聚合后的每一个 Turn (对话回合) */}
          {turns.map((turn, index) => (
            <TurnItem
              key={turn.id || index}
              turn={turn}
              isGenerating={isGenerating}
              onEditResend={editAndResend}
            />
          ))}

          {/* 阻塞式人机交互卡片 (Permission / Questions / Plan) */}
          <Interactions interactions={pendingInteractions} />
        </div>
      </div>

      {/* 底部输入框组件 (居中悬浮) */}
      <ChatInput />
    </div>
  );
};

// 单个 Turn (回合) 渲染组件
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
    navigator.clipboard.writeText(turn.text);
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
      <div
        style={{
          display: 'flex',
          justifyContent: 'flex-end',
          marginBottom: 20,
        }}
      >
        <div style={{ maxWidth: '82%', display: 'flex', flexDirection: 'column', alignItems: 'flex-end', gap: 6 }}>
          {editing ? (
            <div
              style={{
                width: '100%',
                minWidth: 320,
                padding: '10px 12px',
                borderRadius: 'var(--radius-lg)',
                borderTopRightRadius: 4,
                backgroundColor: 'var(--color-bg-container)',
                border: '1px solid var(--color-primary)',
                boxShadow: 'var(--shadow-sm)',
              }}
            >
              <textarea
                autoFocus
                value={draft}
                onChange={(e) => setDraft(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' && !e.shiftKey) {
                    e.preventDefault();
                    submitEdit();
                  }
                  if (e.key === 'Escape') {
                    setEditing(false);
                  }
                }}
                rows={Math.min(Math.max(draft.split('\n').length, 2), 10)}
                style={{
                  width: '100%',
                  resize: 'vertical',
                  fontSize: 14,
                  lineHeight: 1.6,
                  color: 'var(--color-text)',
                }}
              />
              <div
                style={{
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'space-between',
                  marginTop: 8,
                  gap: 8,
                }}
              >
                <span style={{ fontSize: 11, color: 'var(--color-text-tertiary)' }}>
                  保存后将截断此条之后的历史并重新发送
                </span>
                <div style={{ display: 'flex', gap: 6 }}>
                  <button
                    onClick={() => {
                      setDraft(turn.text);
                      setEditing(false);
                    }}
                    style={{
                      padding: '4px 10px',
                      borderRadius: 'var(--radius-xs)',
                      border: '1px solid var(--color-border)',
                      fontSize: 11.5,
                      color: 'var(--color-text-secondary)',
                    }}
                  >
                    取消
                  </button>
                  <button
                    onClick={submitEdit}
                    disabled={!draft.trim()}
                    style={{
                      padding: '4px 12px',
                      borderRadius: 'var(--radius-xs)',
                      backgroundColor: 'var(--color-primary)',
                      color: '#fff',
                      fontSize: 11.5,
                      fontWeight: 500,
                    }}
                  >
                    截断并重发
                  </button>
                </div>
              </div>
            </div>
          ) : (
            <div
              style={{
                padding: '11px 16px',
                borderRadius: 'var(--radius-lg)',
                borderTopRightRadius: 4,
                backgroundColor: 'var(--color-primary-bg)',
                border: '1px solid rgba(59, 130, 246, 0.2)',
                color: 'var(--color-text)',
                fontSize: 14,
                lineHeight: 1.6,
                whiteSpace: 'pre-wrap',
                wordBreak: 'break-word',
                boxShadow: 'var(--shadow-sm)',
              }}
            >
              {turn.text}
            </div>
          )}

          {/* 用户消息操作条（hover 揭示） */}
          {canEdit && !editing && (
            <div style={{ display: 'flex', gap: 4, opacity: 0.62 }}>
              <button
                onClick={() => {
                  setDraft(turn.text);
                  setEditing(true);
                }}
                title="编辑并截断重发"
                style={{
                  display: 'inline-flex',
                  alignItems: 'center',
                  gap: 3,
                  padding: '2px 6px',
                  borderRadius: 'var(--radius-xs)',
                  fontSize: 10.5,
                  color: 'var(--color-text-tertiary)',
                }}
              >
                <Edit2 size={10} />
                编辑重发
              </button>
              <button
                onClick={handleCopy}
                title="复制"
                style={{
                  display: 'inline-flex',
                  alignItems: 'center',
                  gap: 3,
                  padding: '2px 6px',
                  borderRadius: 'var(--radius-xs)',
                  fontSize: 10.5,
                  color: 'var(--color-text-tertiary)',
                }}
              >
                <Copy size={10} />
                {copied ? '已复制' : '复制'}
              </button>
            </div>
          )}
        </div>
      </div>
    );
  }

  // Assistant 回合组 (一个头像 + 思考 + 多步工具流 + 最终回复)
  return (
    <div
      style={{
        display: 'flex',
        gap: 14,
        marginBottom: 28,
        alignItems: 'flex-start',
      }}
    >
      {/* 唯一的 Assistant 头像 */}
      <div
        style={{
          width: 34,
          height: 34,
          borderRadius: 'var(--radius-md)',
          backgroundColor: 'var(--color-primary-bg)',
          color: 'var(--color-primary)',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'center',
          flexShrink: 0,
          marginTop: 2,
          boxShadow: '0 2px 6px rgba(0,0,0,0.06)',
        }}
      >
        <Bot size={19} />
      </div>

      {/* 回合内容主体 */}
      <div style={{ flex: 1, minWidth: 0 }}>
        {/* 角色与状态行 */}
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            gap: 8,
            marginBottom: 6,
          }}
        >
          <span style={{ fontWeight: 600, fontSize: 13, color: 'var(--color-text)' }}>
            CoFellow
          </span>
          <span
            style={{
              fontSize: 10,
              padding: '1px 5px',
              borderRadius: 'var(--radius-xs)',
              backgroundColor: 'var(--color-bg-container-secondary)',
              color: 'var(--color-text-tertiary)',
            }}
          >
            Assistant
          </span>
        </div>

        {/* 1. 思考链 (如果有) */}
        {turn.reasoning && (
          <ThinkingBlock
            content={turn.reasoning}
            isStreaming={turn.isStreaming && !turn.text}
          />
        )}

        {/* 2. 多步工具调用流 (紧凑单行胶囊化) */}
        {turn.toolSteps && turn.toolSteps.length > 0 && (
          <div
            style={{
              margin: '6px 0 10px 0',
              display: 'flex',
              flexDirection: 'column',
              gap: 4,
            }}
          >
            {turn.toolSteps.map((tool, idx) => (
              <ToolCard key={tool.id || idx} tool={tool} />
            ))}
          </div>
        )}

        {/* 3. 最终回复 Markdown 正文 */}
        {turn.text ? (
          <div
            style={{
              borderRadius: 'var(--radius-lg)',
              borderTopLeftRadius: 4,
              backgroundColor: 'var(--color-bg-container)',
              border: '1px solid var(--color-border)',
              padding: '14px 18px',
              boxShadow: 'var(--shadow-sm)',
              position: 'relative',
            }}
          >
            <MarkdownView content={turn.text} />

            {/* 底部悬浮快捷操作 */}
            <div
              style={{
                display: 'flex',
                justifyContent: 'flex-end',
                marginTop: 8,
                paddingTop: 6,
                borderTop: '1px solid var(--color-border-secondary)',
              }}
            >
              <button
                onClick={handleCopy}
                style={{
                  display: 'flex',
                  alignItems: 'center',
                  gap: 4,
                  fontSize: 11,
                  color: 'var(--color-text-tertiary)',
                  padding: '2px 6px',
                  borderRadius: 'var(--radius-xs)',
                }}
                title="复制全文"
              >
                {copied ? <Check size={11} color="var(--color-success)" /> : <Copy size={11} />}
                <span>{copied ? '已复制' : '复制'}</span>
              </button>
            </div>
          </div>
        ) : turn.isStreaming && !turn.reasoning && turn.toolSteps.length === 0 ? (
          <div
            style={{
              padding: '10px 14px',
              color: 'var(--color-text-tertiary)',
              fontSize: 13,
            }}
            className="animate-pulse"
          >
            正在思考与准备响应...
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
  <div
    onClick={onClick}
    style={{
      padding: '12px 14px',
      borderRadius: 'var(--radius-md)',
      backgroundColor: 'var(--color-bg-container)',
      border: '1px solid var(--color-border)',
      cursor: 'pointer',
      textAlign: 'left',
      transition: 'all 0.15s ease',
    }}
  >
    <div
      style={{
        display: 'flex',
        alignItems: 'center',
        gap: 6,
        color: 'var(--color-primary)',
        fontWeight: 600,
        fontSize: 13,
        marginBottom: 4,
      }}
    >
      {icon}
      <span>{title}</span>
    </div>
    <div style={{ fontSize: 12, color: 'var(--color-text-secondary)', lineHeight: 1.4 }}>
      {desc}
    </div>
  </div>
);
