import React, { useState } from 'react';
import {
  ShieldAlert,
  HelpCircle,
  FileCheck,
  Check,
  X,
  Send,
} from 'lucide-react';
import { PendingInteraction } from '../../types';
import { useAppStore } from '../../store/useAppStore';
import { MarkdownView } from '../../components/MarkdownView';

interface InteractionsProps {
  interactions: PendingInteraction[];
}

export const Interactions: React.FC<InteractionsProps> = ({ interactions }) => {
  if (!interactions || interactions.length === 0) return null;

  return (
    <div
      style={{
        display: 'flex',
        flexDirection: 'column',
        gap: 12,
        margin: '16px 0',
      }}
    >
      {interactions.map((interaction) => {
        switch (interaction.type) {
          case 'permission':
            return (
              <PermissionCard
                key={interaction.requestId}
                interaction={interaction}
              />
            );
          case 'question':
            return (
              <QuestionCard
                key={interaction.requestId}
                interaction={interaction}
              />
            );
          case 'plan-approval':
            return (
              <PlanApprovalCard
                key={interaction.requestId}
                interaction={interaction}
              />
            );
          default:
            return null;
        }
      })}
    </div>
  );
};

// 1. 权限审批卡片
const PermissionCard: React.FC<{ interaction: PendingInteraction }> = ({
  interaction,
}) => {
  const respondPermission = useAppStore((s) => s.respondPermission);

  const isHighRisk = interaction.risk === 'high' || interaction.risk === 'critical';

  return (
    <div
      style={{
        border: `1px solid ${isHighRisk ? 'var(--color-error)' : 'var(--color-warning)'}`,
        borderRadius: 'var(--radius-lg)',
        backgroundColor: 'var(--color-bg-container)',
        padding: 16,
        boxShadow: 'var(--shadow-md)',
      }}
    >
      <div
        style={{
          display: 'flex',
          alignItems: 'center',
          gap: 10,
          marginBottom: 10,
        }}
      >
        <div
          style={{
            padding: 6,
            borderRadius: 'var(--radius-sm)',
            backgroundColor: isHighRisk
              ? 'var(--color-error-bg)'
              : 'var(--color-warning-bg)',
            color: isHighRisk ? 'var(--color-error)' : 'var(--color-warning)',
          }}
        >
          <ShieldAlert size={18} />
        </div>
        <div>
          <div style={{ fontWeight: 600, fontSize: 14 }}>操作权限请求</div>
          <div style={{ fontSize: 12, color: 'var(--color-text-tertiary)' }}>
            工具: <code style={{ color: 'var(--color-primary)' }}>{interaction.toolName}</code>
            {interaction.risk && ` • 风险等级: ${interaction.risk.toUpperCase()}`}
          </div>
        </div>
      </div>

      {interaction.reason && (
        <div
          style={{
            fontSize: 13,
            color: 'var(--color-text-secondary)',
            marginBottom: 10,
            lineHeight: 1.5,
          }}
        >
          {interaction.reason}
        </div>
      )}

      {interaction.input && (
        <pre
          style={{
            margin: '8px 0 14px 0',
            padding: '8px 12px',
            backgroundColor: 'var(--color-bg-container-secondary)',
            borderRadius: 'var(--radius-sm)',
            fontSize: 12,
            fontFamily: 'var(--font-mono)',
            maxHeight: 180,
            overflowY: 'auto',
          }}
        >
          {typeof interaction.input === 'string'
            ? interaction.input
            : JSON.stringify(interaction.input, null, 2)}
        </pre>
      )}

      {/* 操作按钮组 */}
      <div style={{ display: 'flex', gap: 8, justifyContent: 'flex-end' }}>
        <button
          onClick={() =>
            respondPermission(interaction.requestId, 'deny', 'once', '用户拒绝执行')
          }
          style={{
            padding: '6px 14px',
            borderRadius: 'var(--radius-md)',
            backgroundColor: 'var(--color-bg-container-secondary)',
            border: '1px solid var(--color-border)',
            color: 'var(--color-error)',
            fontSize: 13,
            fontWeight: 500,
            display: 'flex',
            alignItems: 'center',
            gap: 6,
          }}
        >
          <X size={14} />
          拒绝
        </button>

        <button
          onClick={() =>
            respondPermission(interaction.requestId, 'allow', 'once')
          }
          style={{
            padding: '6px 14px',
            borderRadius: 'var(--radius-md)',
            backgroundColor: 'var(--color-bg-container-secondary)',
            border: '1px solid var(--color-border)',
            color: 'var(--color-text)',
            fontSize: 13,
            fontWeight: 500,
            display: 'flex',
            alignItems: 'center',
            gap: 6,
          }}
        >
          仅允许单次
        </button>

        <button
          onClick={() =>
            respondPermission(interaction.requestId, 'allow', 'session')
          }
          style={{
            padding: '6px 14px',
            borderRadius: 'var(--radius-md)',
            backgroundColor: 'var(--color-primary)',
            color: '#ffffff',
            fontSize: 13,
            fontWeight: 500,
            display: 'flex',
            alignItems: 'center',
            gap: 6,
          }}
        >
          <Check size={14} />
          本会话始终允许
        </button>
      </div>
    </div>
  );
};

// 2. 澄清提问卡片
const QuestionCard: React.FC<{ interaction: PendingInteraction }> = ({
  interaction,
}) => {
  const respondQuestions = useAppStore((s) => s.respondQuestions);
  const [answers, setAnswers] = useState<Record<string, string>>({});

  const questions = interaction.questions || [];

  const handleSelectOption = (questionText: string, optionLabel: string) => {
    setAnswers((prev) => ({
      ...prev,
      [questionText]: optionLabel,
    }));
  };

  const handleSubmit = () => {
    respondQuestions(interaction.requestId, answers);
  };

  return (
    <div
      style={{
        border: '1px solid var(--color-primary)',
        borderRadius: 'var(--radius-lg)',
        backgroundColor: 'var(--color-bg-container)',
        padding: 16,
        boxShadow: 'var(--shadow-md)',
      }}
    >
      <div
        style={{
          display: 'flex',
          alignItems: 'center',
          gap: 10,
          marginBottom: 12,
        }}
      >
        <div
          style={{
            padding: 6,
            borderRadius: 'var(--radius-sm)',
            backgroundColor: 'var(--color-primary-bg)',
            color: 'var(--color-primary)',
          }}
        >
          <HelpCircle size={18} />
        </div>
        <div>
          <div style={{ fontWeight: 600, fontSize: 14 }}>需要您提供确认与澄清</div>
          <div style={{ fontSize: 12, color: 'var(--color-text-tertiary)' }}>
            Agent 正在等待您的进一步指示以继续工作
          </div>
        </div>
      </div>

      {questions.map((q, idx) => (
        <div key={idx} style={{ marginBottom: 12 }}>
          <div
            style={{
              fontSize: 13,
              fontWeight: 500,
              color: 'var(--color-text)',
              marginBottom: 8,
            }}
          >
            {q.question}
          </div>

          {/* 选项按钮 */}
          {q.options && q.options.length > 0 && (
            <div style={{ display: 'flex', flexWrap: 'wrap', gap: 6, marginBottom: 8 }}>
              {q.options.map((opt, oIdx) => {
                const isSelected = answers[q.question] === opt.label;
                return (
                  <button
                    key={oIdx}
                    onClick={() => handleSelectOption(q.question, opt.label)}
                    style={{
                      padding: '5px 12px',
                      borderRadius: 'var(--radius-full)',
                      backgroundColor: isSelected
                        ? 'var(--color-primary)'
                        : 'var(--color-bg-container-secondary)',
                      color: isSelected ? '#ffffff' : 'var(--color-text)',
                      border: `1px solid ${isSelected ? 'var(--color-primary)' : 'var(--color-border)'}`,
                      fontSize: 12,
                    }}
                    title={opt.description}
                  >
                    {opt.label}
                  </button>
                );
              })}
            </div>
          )}

          {/* 自定义补充输入 */}
          <input
            type="text"
            placeholder="自定义输入或修改补充..."
            value={answers[q.question] || ''}
            onChange={(e) =>
              setAnswers((prev) => ({ ...prev, [q.question]: e.target.value }))
            }
            style={{
              width: '100%',
              padding: '6px 10px',
              backgroundColor: 'var(--color-bg-container-secondary)',
              border: '1px solid var(--color-border)',
              borderRadius: 'var(--radius-sm)',
              fontSize: 12,
            }}
          />
        </div>
      ))}

      <div style={{ display: 'flex', justifyContent: 'flex-end', marginTop: 12 }}>
        <button
          onClick={handleSubmit}
          style={{
            padding: '6px 16px',
            borderRadius: 'var(--radius-md)',
            backgroundColor: 'var(--color-primary)',
            color: '#ffffff',
            fontSize: 13,
            fontWeight: 500,
            display: 'flex',
            alignItems: 'center',
            gap: 6,
          }}
        >
          <Send size={14} />
          提交回答
        </button>
      </div>
    </div>
  );
};

// 3. 方案实施确认卡片
const PlanApprovalCard: React.FC<{ interaction: PendingInteraction }> = ({
  interaction,
}) => {
  const respondPlanApproval = useAppStore((s) => s.respondPlanApproval);
  const [rejectReason, setRejectReason] = useState<string>('');
  const [showRejectInput, setShowRejectInput] = useState<boolean>(false);

  return (
    <div
      style={{
        border: '1px solid var(--color-primary)',
        borderRadius: 'var(--radius-lg)',
        backgroundColor: 'var(--color-bg-container)',
        padding: 16,
        boxShadow: 'var(--shadow-md)',
      }}
    >
      <div
        style={{
          display: 'flex',
          alignItems: 'center',
          gap: 10,
          marginBottom: 12,
        }}
      >
        <div
          style={{
            padding: 6,
            borderRadius: 'var(--radius-sm)',
            backgroundColor: 'var(--color-primary-bg)',
            color: 'var(--color-primary)',
          }}
        >
          <FileCheck size={18} />
        </div>
        <div>
          <div style={{ fontWeight: 600, fontSize: 14 }}>实施方案评审确认</div>
          <div style={{ fontSize: 12, color: 'var(--color-text-tertiary)' }}>
            Agent 已制定好执行计划，请确认是否批准开始实施
          </div>
        </div>
      </div>

      {interaction.plan && (
        <div
          style={{
            padding: '12px 14px',
            backgroundColor: 'var(--color-bg-container-secondary)',
            borderRadius: 'var(--radius-md)',
            border: '1px solid var(--color-border)',
            maxHeight: 280,
            overflowY: 'auto',
            marginBottom: 12,
          }}
        >
          <MarkdownView content={interaction.plan} />
        </div>
      )}

      {showRejectInput && (
        <div style={{ marginBottom: 12 }}>
          <input
            type="text"
            placeholder="请输入您的修改建议或调整要求..."
            value={rejectReason}
            onChange={(e) => setRejectReason(e.target.value)}
            style={{
              width: '100%',
              padding: '8px 12px',
              backgroundColor: 'var(--color-bg-container-secondary)',
              border: '1px solid var(--color-border)',
              borderRadius: 'var(--radius-md)',
              fontSize: 13,
            }}
          />
        </div>
      )}

      <div style={{ display: 'flex', gap: 8, justifyContent: 'flex-end' }}>
        {showRejectInput ? (
          <>
            <button
              onClick={() => setShowRejectInput(false)}
              style={{
                padding: '6px 14px',
                borderRadius: 'var(--radius-md)',
                backgroundColor: 'var(--color-bg-container-secondary)',
                border: '1px solid var(--color-border)',
                color: 'var(--color-text-secondary)',
                fontSize: 13,
              }}
            >
              取消
            </button>
            <button
              onClick={() =>
                respondPlanApproval(interaction.requestId, false, rejectReason)
              }
              style={{
                padding: '6px 14px',
                borderRadius: 'var(--radius-md)',
                backgroundColor: 'var(--color-error)',
                color: '#ffffff',
                fontSize: 13,
                fontWeight: 500,
              }}
            >
              确认驳回并反馈建议
            </button>
          </>
        ) : (
          <>
            <button
              onClick={() => setShowRejectInput(true)}
              style={{
                padding: '6px 14px',
                borderRadius: 'var(--radius-md)',
                backgroundColor: 'var(--color-bg-container-secondary)',
                border: '1px solid var(--color-border)',
                color: 'var(--color-text)',
                fontSize: 13,
                fontWeight: 500,
              }}
            >
              提出修改意见
            </button>
            <button
              onClick={() =>
                respondPlanApproval(interaction.requestId, true)
              }
              style={{
                padding: '6px 16px',
                borderRadius: 'var(--radius-md)',
                backgroundColor: 'var(--color-primary)',
                color: '#ffffff',
                fontSize: 13,
                fontWeight: 500,
                display: 'flex',
                alignItems: 'center',
                gap: 6,
              }}
            >
              <Check size={14} />
              批准执行方案
            </button>
          </>
        )}
      </div>
    </div>
  );
};
