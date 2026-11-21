import React, { useState, useRef, useEffect } from 'react';
import {
  ArrowUp,
  Square,
  RotateCcw,
  Sparkles,
  ChevronUp,
  Check,
} from 'lucide-react';
import { useAppStore } from '../../store/useAppStore';

export const ChatInput: React.FC = () => {
  const activeSessionId = useAppStore((s) => s.activeSessionId);
  const activeSnapshot = useAppStore((s) => s.activeSnapshot);
  const isGenerating = useAppStore((s) => s.isGenerating);
  const sendMessage = useAppStore((s) => s.sendMessage);
  const interrupt = useAppStore((s) => s.interrupt);
  const retry = useAppStore((s) => s.retry);
  const config = useAppStore((s) => s.config);
  const modelsData = useAppStore((s) => s.modelsData);
  const switchSessionModel = useAppStore((s) => s.switchSessionModel);

  const [text, setText] = useState<string>('');
  const [modelPickerOpen, setModelPickerOpen] = useState<boolean>(false);
  const textareaRef = useRef<HTMLTextAreaElement>(null);

  // 恢复草稿
  useEffect(() => {
    if (!activeSessionId) return;
    const draft = sessionStorage.getItem(`draft_${activeSessionId}`) || '';
    setText(draft);
    if (textareaRef.current) {
      textareaRef.current.style.height = 'auto';
    }
  }, [activeSessionId]);

  // 更新草稿
  const handleTextChange = (val: string) => {
    setText(val);
    if (activeSessionId) {
      sessionStorage.setItem(`draft_${activeSessionId}`, val);
    }
    // 自动高度自适应
    if (textareaRef.current) {
      textareaRef.current.style.height = 'auto';
      textareaRef.current.style.height = `${Math.min(textareaRef.current.scrollHeight, 220)}px`;
    }
  };

  const handleSend = () => {
    if (isGenerating) {
      interrupt();
      return;
    }
    if (!text.trim() || !activeSessionId) return;
    sendMessage(text);
    setText('');
    if (activeSessionId) {
      sessionStorage.removeItem(`draft_${activeSessionId}`);
    }
    if (textareaRef.current) {
      textareaRef.current.style.height = 'auto';
    }
  };

  const handleKeyDown = (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault();
      handleSend();
    }
  };

  const currentModelName =
    activeSnapshot?.session && (activeSnapshot.session as any).modelId
      ? (activeSnapshot.session as any).modelId
      : modelsData?.selection?.modelId || config?.config?.model?.modelName || '默认模型';

  const currentReasoning =
    (activeSnapshot?.session as any)?.reasoningLevel ||
    modelsData?.selection?.reasoningLevel ||
    '';

  return (
    <div
      style={{
        padding: '12px 20px 16px 20px',
        backgroundColor: 'var(--color-bg-layout)',
        maxWidth: 880,
        width: '100%',
        margin: '0 auto',
        position: 'relative',
      }}
    >
      {/* 模型选择浮层 Popover */}
      {modelPickerOpen && modelsData && (
        <div
          onClick={(e) => e.stopPropagation()}
          style={{
            position: 'absolute',
            bottom: 70,
            left: 20,
            zIndex: 60,
            width: 320,
            maxHeight: 380,
            overflowY: 'auto',
            backgroundColor: 'var(--color-bg-elevated)',
            border: '1px solid var(--color-border)',
            borderRadius: 'var(--radius-lg)',
            boxShadow: 'var(--shadow-lg)',
            padding: 8,
          }}
        >
          <div
            style={{
              padding: '6px 8px',
              fontSize: 12,
              fontWeight: 600,
              color: 'var(--color-text-tertiary)',
              borderBottom: '1px solid var(--color-border-secondary)',
              marginBottom: 6,
            }}
          >
            选择当前会话模型
          </div>

          {modelsData.providers
            .filter((p) => !p.disabled)
            .map((provider) => (
              <div key={provider.id} style={{ marginBottom: 8 }}>
                <div
                  style={{
                    fontSize: 11,
                    fontWeight: 600,
                    color: 'var(--color-primary)',
                    padding: '4px 8px',
                    textTransform: 'uppercase',
                  }}
                >
                  {provider.name}
                </div>
                {provider.models.map((m) => {
                  const isSelected = m.id === currentModelName;
                  return (
                    <button
                      key={m.id}
                      onClick={() => {
                        switchSessionModel(
                          provider.id,
                          m.id,
                          m.reasoningLevels?.[0] || 'none'
                        );
                        setModelPickerOpen(false);
                      }}
                      style={{
                        width: '100%',
                        padding: '6px 10px',
                        borderRadius: 'var(--radius-sm)',
                        display: 'flex',
                        alignItems: 'center',
                        justifyContent: 'space-between',
                        backgroundColor: isSelected
                          ? 'var(--color-bg-container-secondary)'
                          : 'transparent',
                        color: isSelected ? 'var(--color-primary)' : 'var(--color-text)',
                        fontSize: 12,
                        textAlign: 'left',
                      }}
                    >
                      <div style={{ display: 'flex', flexDirection: 'column' }}>
                        <span style={{ fontWeight: 500 }}>{m.name || m.id}</span>
                        {m.contextWindow && (
                          <span style={{ fontSize: 10, color: 'var(--color-text-tertiary)' }}>
                            上下文: {Math.round(m.contextWindow / 1000)}k
                          </span>
                        )}
                      </div>
                      {isSelected && <Check size={14} color="var(--color-primary)" />}
                    </button>
                  );
                })}
              </div>
            ))}
        </div>
      )}

      <div
        style={{
          borderRadius: 'var(--radius-lg)',
          backgroundColor: 'var(--color-bg-container)',
          border: '1px solid var(--color-border)',
          boxShadow: 'var(--shadow-md)',
          padding: '10px 14px',
          display: 'flex',
          flexDirection: 'column',
          transition: 'border-color 0.15s ease',
        }}
      >
        {/* 输入框主区域 */}
        <textarea
          ref={textareaRef}
          value={text}
          onChange={(e) => handleTextChange(e.target.value)}
          onKeyDown={handleKeyDown}
          placeholder={
            isGenerating
              ? 'Agent 正在思考与执行工具，您可以打断或等待完成...'
              : '给 CoFellow 发送指令或提问... (Enter 发送，Shift+Enter 换行)'
          }
          rows={1}
          style={{
            width: '100%',
            resize: 'none',
            fontSize: 14,
            lineHeight: 1.6,
            maxHeight: 220,
            overflowY: 'auto',
          }}
        />

        {/* 底部动作工具栏 */}
        <div
          style={{
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'space-between',
            marginTop: 8,
            paddingTop: 6,
            borderTop: '1px solid var(--color-border-secondary)',
          }}
        >
          {/* 左侧模型信息指示器 (支持点击弹出选择) */}
          <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
            <button
              onClick={() => setModelPickerOpen(!modelPickerOpen)}
              style={{
                display: 'inline-flex',
                alignItems: 'center',
                gap: 4,
                padding: '3px 8px',
                borderRadius: 'var(--radius-full)',
                backgroundColor: 'var(--color-bg-container-secondary)',
                border: '1px solid var(--color-border)',
                fontSize: 11,
                color: 'var(--color-text-secondary)',
                fontWeight: 500,
              }}
              title="切换模型与思考强度"
            >
              <Sparkles size={11} color="var(--color-primary)" />
              <span>{currentModelName}</span>
              {currentReasoning && currentReasoning !== 'none' && (
                <span
                  style={{
                    backgroundColor: 'var(--color-primary-bg)',
                    color: 'var(--color-primary)',
                    padding: '0 4px',
                    borderRadius: 'var(--radius-xs)',
                    fontSize: 10,
                  }}
                >
                  {currentReasoning}
                </span>
              )}
              <ChevronUp size={11} style={{ opacity: 0.6 }} />
            </button>

            <button
              onClick={() => retry()}
              disabled={isGenerating}
              style={{
                padding: '3px 8px',
                borderRadius: 'var(--radius-xs)',
                color: 'var(--color-text-tertiary)',
                fontSize: 12,
                display: 'inline-flex',
                alignItems: 'center',
                gap: 4,
              }}
              title="重新生成最后一轮"
            >
              <RotateCcw size={12} />
              重试
            </button>
          </div>

          {/* 右侧发送 / 打断按钮 */}
          <div>
            {isGenerating ? (
              <button
                onClick={handleSend}
                style={{
                  width: 32,
                  height: 32,
                  borderRadius: 'var(--radius-md)',
                  backgroundColor: 'var(--color-error)',
                  color: '#ffffff',
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'center',
                }}
                title="打断当前轮次 (Interrupt)"
              >
                <Square size={14} fill="#ffffff" />
              </button>
            ) : (
              <button
                onClick={handleSend}
                disabled={!text.trim() || !activeSessionId}
                style={{
                  width: 32,
                  height: 32,
                  borderRadius: 'var(--radius-md)',
                  backgroundColor: text.trim()
                    ? 'var(--color-primary)'
                    : 'var(--color-bg-container-secondary)',
                  color: text.trim() ? '#ffffff' : 'var(--color-text-quaternary)',
                  display: 'flex',
                  alignItems: 'center',
                  justifyContent: 'center',
                }}
                title="发送 (Enter)"
              >
                <ArrowUp size={16} />
              </button>
            )}
          </div>
        </div>
      </div>
    </div>
  );
};
