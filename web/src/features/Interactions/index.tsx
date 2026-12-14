import { useState } from 'react';
import {
  ChevronDown,
  ChevronRight,
  Square,
  Zap,
  CornerDownLeft,
} from 'lucide-react';
import { isRecord, payloadString } from '@shared/events';
import type { PendingInteraction } from '../../types';
import { useAppStore } from '../../store/useAppStore';
import { MarkdownView } from '../../components/MarkdownView';

interface InteractionsProps {
  interactions: PendingInteraction[];
}

const RISK_LABEL: Record<string, string> = {
  normal: '普通',
  dangerous: '有副作用',
  destructive: '高危',
};

function formatToolTitle(toolName?: string): string {
  if (!toolName) return '工具调用';
  if (toolName === 'bash') return '技能 → 执行命令';
  if (toolName === 'read' || toolName === 'Read') return '技能 → 读取文件';
  if (toolName === 'write' || toolName === 'Write') return '技能 → 写入文件';
  if (toolName === 'edit' || toolName === 'Edit') return '技能 → 编辑文件';
  return `工具 → ${toolName}`;
}

function getParamCount(input: unknown): number {
  if (input == null) return 0;
  if (typeof input === 'string') {
    if (!input) return 0;
    // 服务端的 input 是已 JSON 字符串化的对象，先尝试还原再数键。
    try {
      return getParamCount(JSON.parse(input));
    } catch {
      return 1;
    }
  }
  if (typeof input === 'object') {
    return Object.keys(input).length;
  }
  return 1;
}

function prettyInput(input: unknown): string {
  if (input == null) return '';
  if (typeof input === 'string') {
    try {
      return JSON.stringify(JSON.parse(input), null, 2);
    } catch {
      return input;
    }
  }
  try {
    return JSON.stringify(input, null, 2);
  } catch {
    return String(input);
  }
}

/**
 * 审批/提问/计划停靠区（对齐 LobeHub 设计）
 *
 * 阻塞时替代输入卡，用户必须确认后方可继续推进任务。
 */
export function Interactions({ interactions }: InteractionsProps) {
  if (!interactions || interactions.length === 0) return null;

  return (
    <div className="chat-dock">
      <div className="chat-dock__panel">
        {interactions.map((interaction) => (
          <div className="chat-dock__item" key={interaction.requestId}>
            {interaction.kind === 'permission' && (
              <PermissionCard interaction={interaction} />
            )}
            {interaction.kind === 'question' && (
              <QuestionCard interaction={interaction} />
            )}
            {interaction.kind === 'plan.approval' && (
              <PlanApprovalCard interaction={interaction} />
            )}
          </div>
        ))}
      </div>
    </div>
  );
}

type PermissionChoice = 'allow-once' | 'allow-session' | 'tell-agent';

function PermissionCard({ interaction }: { interaction: PendingInteraction }) {
  const activeSessionId = useAppStore((s) => s.activeSessionId);
  const respondPermission = useAppStore((s) => s.respondPermission);
  const updateSessionMeta = useAppStore((s) => s.updateSessionMeta);
  const interrupt = useAppStore((s) => s.interrupt);

  const [choice, setChoice] = useState<PermissionChoice>('allow-once');
  const [feedback, setFeedback] = useState('');
  const [showParams, setShowParams] = useState(false);

  // payload 是服务端事件的原文（Go 侧 json.RawMessage 原样透传），字段名对齐
  // PermissionAskedPayload 的 json tag。注意 input 在服务端已是 JSON 字符串，
  // 不是对象——按字符串取，交给 prettyInput 再美化。
  const risk = payloadString(interaction.payload, 'risk') || 'normal';
  const toolName = payloadString(interaction.payload, 'toolName');
  const reason = payloadString(interaction.payload, 'reason');
  const rawInput = payloadString(interaction.payload, 'input');
  const paramCount = getParamCount(rawInput);
  const inputStr = prettyInput(rawInput);

  const handleSubmit = async () => {
    if (choice === 'allow-once') {
      await respondPermission(interaction.requestId, 'allow', 'once');
    } else if (choice === 'allow-session') {
      await respondPermission(interaction.requestId, 'allow', 'session');
    } else if (choice === 'tell-agent') {
      await respondPermission(
        interaction.requestId,
        'deny',
        'once',
        feedback.trim() || '用户拒绝执行该操作'
      );
    }
  };

  const handleSwitchToAuto = async () => {
    if (activeSessionId) {
      await updateSessionMeta(activeSessionId, { permissionMode: 'yolo' });
    }
    await respondPermission(interaction.requestId, 'allow', 'session');
  };

  return (
    <div className="lobe-approval">
      {/* 头部标题与风险标识 */}
      <div className="lobe-approval__head">
        <div className="lobe-approval__title-row">
          <span className="lobe-approval__title">
            {formatToolTitle(toolName)}
          </span>
          {risk !== 'normal' && (
            <span className="lobe-approval__risk-badge" data-risk={risk}>
              {RISK_LABEL[risk] || risk}
            </span>
          )}
        </div>
        {reason && <div className="lobe-approval__reason">{reason}</div>}
      </div>

      {/* 参数折叠栏 */}
      {inputStr && (
        <div className="lobe-approval__params-toggle">
          <button
            type="button"
            className="lobe-approval__params-btn"
            onClick={() => setShowParams((v) => !v)}
          >
            {showParams ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
            <span>查看参数 {paramCount > 0 ? `(${paramCount})` : ''}</span>
          </button>
          {showParams && (
            <pre className="lobe-approval__code-block">{inputStr}</pre>
          )}
        </div>
      )}

      {/* 选项列表（对齐 LobeHub 单选交互） */}
      <div className="lobe-approval__choices">
        <button
          type="button"
          className="lobe-approval__choice-item"
          data-selected={choice === 'allow-once' || undefined}
          onClick={() => setChoice('allow-once')}
        >
          <span className="lobe-approval__choice-num">1.</span>
          <span className="lobe-approval__choice-label">批准</span>
        </button>

        <button
          type="button"
          className="lobe-approval__choice-item"
          data-selected={choice === 'allow-session' || undefined}
          onClick={() => setChoice('allow-session')}
        >
          <span className="lobe-approval__choice-num">2.</span>
          <span className="lobe-approval__choice-label">
            批准，且类似操作不再询问
          </span>
        </button>

        <button
          type="button"
          className="lobe-approval__choice-item"
          data-selected={choice === 'tell-agent' || undefined}
          onClick={() => setChoice('tell-agent')}
        >
          <span className="lobe-approval__choice-num">3.</span>
          <span className="lobe-approval__choice-label">
            告诉 Agent 你希望它怎么做
          </span>
        </button>

        {choice === 'tell-agent' && (
          <div className="lobe-approval__feedback-wrap">
            <input
              autoFocus
              className="lobe-approval__feedback-input"
              placeholder="说明希望 Agent 如何调整或拒绝原因（Enter 提交）…"
              type="text"
              value={feedback}
              onChange={(e) => setFeedback(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault();
                  void handleSubmit();
                }
              }}
            />
          </div>
        )}
      </div>

      {/* 底部动作栏（对齐 LobeHub：停止 / 切换到自动批准 / 提交） */}
      <div className="lobe-approval__footer">
        <div className="lobe-approval__footer-left">
          <button
            type="button"
            className="lobe-approval__action-btn lobe-approval__action-btn--ghost"
            title="打断当前轮次"
            onClick={() => void interrupt()}
          >
            <Square size={13} />
            <span>停止</span>
          </button>
          <button
            type="button"
            className="lobe-approval__action-btn lobe-approval__action-btn--ghost"
            title="切换至自主模式并批准"
            onClick={() => void handleSwitchToAuto()}
          >
            <Zap size={13} />
            <span>切换到自动批准</span>
          </button>
        </div>

        <div className="lobe-approval__footer-right">
          <button
            type="button"
            className="lobe-approval__submit-btn"
            onClick={() => void handleSubmit()}
          >
            <span>提交</span>
            <CornerDownLeft size={13} />
          </button>
        </div>
      </div>
    </div>
  );
}

/**
 * 从 QuestionAskedPayload 里取出问题列表。
 *
 * payload.questions 的形状是 `[{header?, question, options?, multiSelect?}]`，
 * answers 的键就是 question 原文（Go 侧 SubmitAnswersByID 按题面文本匹配），
 * 所以这里不能改用下标。
 */
interface QuestionItem {
  header: string;
  question: string;
  options: { label: string; description: string }[];
  multiSelect: boolean;
}

function parseQuestions(payload: unknown): QuestionItem[] {
  if (!isRecord(payload) || !Array.isArray(payload.questions)) return [];
  return payload.questions.map((raw) => {
    const q = isRecord(raw) ? raw : {};
    const options = Array.isArray(q.options)
      ? q.options.map((opt) => {
          const o = isRecord(opt) ? opt : {};
          return {
            label: typeof o.label === 'string' ? o.label : '',
            description: typeof o.description === 'string' ? o.description : '',
          };
        })
      : [];
    return {
      header: typeof q.header === 'string' ? q.header : '',
      question: typeof q.question === 'string' ? q.question : '',
      options,
      multiSelect: q.multiSelect === true,
    };
  });
}

function QuestionCard({ interaction }: { interaction: PendingInteraction }) {
  const respondQuestions = useAppStore((s) => s.respondQuestions);
  const interrupt = useAppStore((s) => s.interrupt);
  const [answers, setAnswers] = useState<Record<string, string>>({});
  const questions = parseQuestions(interaction.payload);

  const submit = () => {
    void respondQuestions(interaction.requestId, answers);
  };

  const hasAnyAnswer = Object.values(answers).some((a) => a.trim());

  return (
    <div className="lobe-approval">
      <div className="lobe-approval__head">
        <div className="lobe-approval__title-row">
          <span className="lobe-approval__title">需要你的回答</span>
        </div>
        <div className="lobe-approval__reason">
          Agent 遇到了不确定的分支，等待你的指示
        </div>
      </div>

      <div className="lobe-approval__questions-list">
        {questions.map((question, index) => {
          const value = answers[question.question] || '';
          return (
            <div className="lobe-approval__question-row" key={`${question.question}_${index}`}>
              <div className="lobe-approval__question-title">{question.question}</div>
              {question.options && question.options.length > 0 && (
                <div className="lobe-approval__options-row">
                  {question.options.map((option, optIdx) => (
                    <button
                      className="lobe-approval__choice-item"
                      data-selected={value === option.label || undefined}
                      key={`${option.label}_${optIdx}`}
                      title={option.description}
                      type="button"
                      onClick={() =>
                        setAnswers((prev) => ({
                          ...prev,
                          [question.question]: option.label,
                        }))
                      }
                    >
                      <span className="lobe-approval__choice-label">{option.label}</span>
                    </button>
                  ))}
                </div>
              )}
              <input
                className="lobe-approval__feedback-input"
                placeholder="或者输入自定义回答…"
                type="text"
                value={value}
                onChange={(event) =>
                  setAnswers((prev) => ({
                    ...prev,
                    [question.question]: event.target.value,
                  }))
                }
                onKeyDown={(e) => {
                  if (e.key === 'Enter') {
                    e.preventDefault();
                    if (hasAnyAnswer) submit();
                  }
                }}
              />
            </div>
          );
        })}
      </div>

      <div className="lobe-approval__footer">
        <div className="lobe-approval__footer-left">
          <button
            type="button"
            className="lobe-approval__action-btn lobe-approval__action-btn--ghost"
            onClick={() => void interrupt()}
          >
            <Square size={13} />
            <span>停止</span>
          </button>
        </div>

        <div className="lobe-approval__footer-right">
          <button
            type="button"
            className="lobe-approval__submit-btn"
            disabled={!hasAnyAnswer}
            onClick={submit}
          >
            <span>提交</span>
            <CornerDownLeft size={13} />
          </button>
        </div>
      </div>
    </div>
  );
}

function PlanApprovalCard({ interaction }: { interaction: PendingInteraction }) {
  const respondPlanApproval = useAppStore((s) => s.respondPlanApproval);
  const interrupt = useAppStore((s) => s.interrupt);
  const [rejectReason, setRejectReason] = useState('');
  const [showReject, setShowReject] = useState(false);
  const plan = payloadString(interaction.payload, 'plan');
  const canSubmitReject = rejectReason.trim().length > 0;

  return (
    <div className="lobe-approval">
      <div className="lobe-approval__head">
        <div className="lobe-approval__title-row">
          <span className="lobe-approval__title">计划待确认</span>
        </div>
        <div className="lobe-approval__reason">
          Agent 已制定执行步骤，请确认是否准许开始执行
        </div>
      </div>

      {plan && (
        <div className="lobe-approval__plan-content">
          <MarkdownView content={plan} />
        </div>
      )}

      {showReject && (
        <div className="lobe-approval__feedback-wrap">
          <input
            autoFocus
            className="lobe-approval__feedback-input"
            placeholder="说明需要调整的地方（Enter 提交）…"
            type="text"
            value={rejectReason}
            onChange={(e) => setRejectReason(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && canSubmitReject) {
                e.preventDefault();
                void respondPlanApproval(interaction.requestId, false, rejectReason);
              }
            }}
          />
        </div>
      )}

      <div className="lobe-approval__footer">
        <div className="lobe-approval__footer-left">
          <button
            type="button"
            className="lobe-approval__action-btn lobe-approval__action-btn--ghost"
            onClick={() => void interrupt()}
          >
            <Square size={13} />
            <span>停止</span>
          </button>
          <button
            type="button"
            className="lobe-approval__action-btn lobe-approval__action-btn--ghost"
            onClick={() =>
              void respondPlanApproval(interaction.requestId, false, undefined, true)
            }
          >
            <span>忽略</span>
          </button>
          {!showReject && (
            <button
              type="button"
              className="lobe-approval__action-btn lobe-approval__action-btn--ghost"
              onClick={() => setShowReject(true)}
            >
              <span>提出修改意见</span>
            </button>
          )}
        </div>

        <div className="lobe-approval__footer-right">
          {showReject ? (
            <button
              type="button"
              className="lobe-approval__submit-btn"
              disabled={!canSubmitReject}
              onClick={() =>
                void respondPlanApproval(interaction.requestId, false, rejectReason)
              }
            >
              <span>提交修改意见</span>
              <CornerDownLeft size={13} />
            </button>
          ) : (
            <button
              type="button"
              className="lobe-approval__submit-btn"
              onClick={() => void respondPlanApproval(interaction.requestId, true)}
            >
              <span>批准执行</span>
              <CornerDownLeft size={13} />
            </button>
          )}
        </div>
      </div>
    </div>
  );
}
