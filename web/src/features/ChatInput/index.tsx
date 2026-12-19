import React, { useEffect, useMemo, useRef, useState } from 'react';
import { ContextUsageRing } from './ContextUsageRing';
import { ComposerSuggest } from './ComposerSuggest';
import { QueueBadge, QueuePanel } from './QueuePanel';
import {
  ArrowUp,
  Check,
  ChevronDown,
  ChevronUp,
  Cpu,
  FileText,
  Hand,
  Image,
  Layers,
  Lightbulb,
  Loader2,
  Plus,
  Settings,
  Shield,
  ShieldCheck,
  Square,
  X,
} from 'lucide-react';
import { useAppStore } from '../../store/useAppStore';
import { AttachmentMeta, ReasoningMode } from '../../types';
import { api } from '../../services/api';
import { toast } from '../../ui/primitives';
import { composerDrafts } from '../../lib/composerDrafts';
import { draftSlot } from '@shared/composer-drafts';

const REASONING_LABELS: Record<string, string> = {
  none: '关闭',
  minimal: '极低',
  low: '低',
  medium: '中',
  high: '高',
  xhigh: '极高',
  max: '最高',
  ultra: '极高',
  enabled: '开启',
  on: '开启',
  true: '开启',
  default: '自动',
};

function reasoningLabel(level: string): string {
  return REASONING_LABELS[level?.toLowerCase?.()] || level;
}

function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

// 权限档位：与桌面 availableModes / 手机 PERMISSION_MODES 对齐。
//
// 计划模式**不是档位**：它是与档位并列的独立开关（桌面在面板首行用方框
// 勾选，手机在模式菜单首行）。旧 Web 把 plan 当第四档提交，后端虽做了
// 「plan → build + planEnabled」兼容，但切走档位时 planEnabled 不会关，
// 表现为「选了计划模式后永远在计划态」。这里按桌面语义拆开。
const PERMISSION_MODES = [
  {
    id: 'build',
    label: '变更前确认',
    icon: Hand,
    desc: '改文件前先问我。',
  },
  {
    id: 'guarded',
    label: '自主模式',
    icon: ShieldCheck,
    desc: '在有风险时询问',
  },
  {
    id: 'yolo',
    label: '完全访问',
    icon: Shield,
    desc: '减少确认次数。',
  },
] as const;

export const ChatInput: React.FC = () => {
  const activeSessionId = useAppStore((s) => s.activeSessionId);
  const activeSnapshot = useAppStore((s) => s.activeSnapshot);
  const isDraft = useAppStore((s) => s.isDraft);
  const draftExecution = useAppStore((s) => s.draftExecution);
  const setDraftExecution = useAppStore((s) => s.setDraftExecution);
  const isGenerating = useAppStore((s) => s.isGenerating);
  const sendMessage = useAppStore((s) => s.sendMessage);
  const interrupt = useAppStore((s) => s.interrupt);
  const steer = useAppStore((s) => s.steer);
  // /clear 与 /compact 之后要重拉快照：投影变了，圆环与历史都得跟着换。
  const selectSession = useAppStore((s) => s.selectSession);
  const config = useAppStore((s) => s.config);
  const modelsData = useAppStore((s) => s.modelsData);
  const switchSessionModel = useAppStore((s) => s.switchSessionModel);
  const updateSessionMeta = useAppStore((s) => s.updateSessionMeta);
  const setActiveView = useAppStore((s) => s.setActiveView);
  const composerDraft = useAppStore((s) => s.composerDraft);
  const setComposerDraft = useAppStore((s) => s.setComposerDraft);

  const [text, setText] = useState<string>('');
  const [modelPickerOpen, setModelPickerOpen] = useState<boolean>(false);
  const [permissionPickerOpen, setPermissionPickerOpen] = useState<boolean>(false);
  const [selectedProviderFilter, setSelectedProviderFilter] = useState<string>('all');

  // 附件与拖拽状态
  const [attachments, setAttachments] = useState<AttachmentMeta[]>([]);
  const [uploading, setUploading] = useState<boolean>(false);
  const [isDragging, setIsDragging] = useState<boolean>(false);

  // 斜杠技能菜单状态
  // 提词器（/ @ $ #）的开关与光标位置：面板自己管选中项。
  const [suggestCaret, setSuggestCaret] = useState<number | null>(null);
  const [queueOpen, setQueueOpen] = useState(false);

  const textareaRef = useRef<HTMLTextAreaElement>(null);
  const pickerRef = useRef<HTMLDivElement>(null);
  const permRef = useRef<HTMLDivElement>(null);
  const sliderTrackRef = useRef<HTMLDivElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);

  // 恢复会话草稿。
  //
  // 槽键统一由 shared 的 draftSlot 决定：新任务态（activeSessionId 为空）
  // 落到 __new_task__ 槽，因此新建任务页输一半刷新/切走再回来也不会丢
  // （以前这里 `if (!activeSessionId) return` 直接跳过，属于缺口）。
  // 异步读：sessionStorage 同步，但共用同一个 store 接口，将来换存储不用改这里。
  useEffect(() => {
    const slot = draftSlot(activeSessionId);
    let cancelled = false;
    void composerDrafts.load(slot).then((draft) => {
      if (cancelled) return;
      setText(draft);
      if (textareaRef.current) {
        textareaRef.current.style.height = 'auto';
      }
    });
    return () => {
      cancelled = true;
    };
  }, [activeSessionId]);

  // 页面卸下（切会话会重建输入框/关闭标签页）前把去抖中的写落掉，
  // 否则最后 300ms 里敲的字可能只留在内存。
  useEffect(() => {
    const flush = () => {
      void composerDrafts.flush();
    };
    window.addEventListener('pagehide', flush);
    return () => {
      window.removeEventListener('pagehide', flush);
      flush();
    };
  }, []);

  // 欢迎页建议提示词注入
  useEffect(() => {
    if (!composerDraft) return;
    setText(composerDraft);
    composerDrafts.save(draftSlot(activeSessionId), composerDraft);
    setComposerDraft('');
    window.requestAnimationFrame(() => {
      const textarea = textareaRef.current;
      if (!textarea) return;
      textarea.focus();
      textarea.style.height = 'auto';
      textarea.style.height = `${Math.min(textarea.scrollHeight, 220)}px`;
    });
  }, [composerDraft, setComposerDraft]);

  // 点击外部或 Esc 关闭浮层
  useEffect(() => {
    if (!modelPickerOpen && !permissionPickerOpen) return;
    const handlePointerDown = (event: PointerEvent) => {
      const target = event.target as Node;
      if (modelPickerOpen && pickerRef.current && !pickerRef.current.contains(target)) {
        setModelPickerOpen(false);
      }
      if (permissionPickerOpen && permRef.current && !permRef.current.contains(target)) {
        setPermissionPickerOpen(false);
      }
      // 提词器由输入框自身的 blur / Esc 处理：它贴着光标，点面板外即失焦。
    };
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        setModelPickerOpen(false);
        setPermissionPickerOpen(false);
      }
    };
    document.addEventListener('pointerdown', handlePointerDown);
    document.addEventListener('keydown', handleKeyDown);
    return () => {
      document.removeEventListener('pointerdown', handlePointerDown);
      document.removeEventListener('keydown', handleKeyDown);
    };
  }, [modelPickerOpen, permissionPickerOpen]);

  // 光标位置：提词器要按光标前的 token 判定，不能只看整段文本。
  // compositionend 也要更新——中文输入法组字期间 selectionStart 不可靠。
  const syncCaret = () => {
    const caret = textareaRef.current?.selectionStart;
    setSuggestCaret(typeof caret === 'number' ? caret : null);
  };

  // 采纳候选：写回文本并恢复光标到替换末尾。
  const applySuggestion = (next: string, caret: number) => {
    handleTextChange(next);
    setSuggestCaret(caret);
    window.requestAnimationFrame(() => {
      const textarea = textareaRef.current;
      if (!textarea) return;
      textarea.focus();
      textarea.setSelectionRange(caret, caret);
    });
  };

  // 附件上传处理
  const handleFiles = async (files: FileList | File[]) => {
    const fileArray = Array.from(files);
    if (fileArray.length === 0) return;
    setUploading(true);
    try {
      const uploaded = await api.uploadAttachments(fileArray);
      setAttachments((prev) => [...prev, ...uploaded]);
    } catch (err: any) {
      toast(err.message || '上传附件失败', 'error');
    } finally {
      setUploading(false);
    }
  };

  // 更新输入内容。
  //
  // 草稿写入统一走 shared 的 ComposerDraftStore（去抖）：新任务态也存
  // （槽键由 draftSlot 决定），与手机端同一份规则、同一个行为。
  const handleTextChange = (value: string) => {
    setText(value);
    composerDrafts.save(draftSlot(activeSessionId), value);
    if (textareaRef.current) {
      textareaRef.current.style.height = 'auto';
      textareaRef.current.style.height = `${Math.min(textareaRef.current.scrollHeight, 220)}px`;
    }
  };

  const handlePaste = (e: React.ClipboardEvent<HTMLTextAreaElement>) => {
    if (e.clipboardData.files && e.clipboardData.files.length > 0) {
      e.preventDefault();
      void handleFiles(e.clipboardData.files);
    }
  };

  // 本地会话命令：不发给模型，直接调服务端维护接口。
  //
  // 服务端把 /clear、/compact 视为「客户端 app 命令」（composer_submit.go 的
  // composerAppCommands），原样提交会被 400 拒绝；因此 Web 端必须自己处理，
  // 与桌面 resolveSlashPrompt、手机 executeAppCommand 保持同一语义。
  const runLocalCommand = (trimmed: string): boolean => {
    const match = trimmed.match(/^\/(clear|compact)\b([\s\S]*)$/i);
    if (!match) return false;
    if (!activeSessionId) {
      toast(isDraft ? '先发送一条消息创建任务，再操作上下文' : '当前没有会话', 'error');
      return true;
    }
    const name = match[1].toLowerCase();
    const args = match[2].trim();
    if (isGenerating) {
      toast('请先停止当前响应', 'error');
      return true;
    }
    if (name === 'clear') {
      void (async () => {
        try {
          await api.clearSessionContext(activeSessionId);
          await selectSession(activeSessionId);
          toast('已清空当前会话上下文');
        } catch (err: any) {
          toast(err?.message || '清空失败', 'error');
        }
      })();
      return true;
    }
    // /compact：POST 启动 + GET 轮询（摘要可能跑几十秒）。
    void (async () => {
      try {
        await api.compactSession(activeSessionId, args);
        toast('正在压缩上下文…');
        for (let i = 0; i < 120; i += 1) {
          await new Promise((r) => setTimeout(r, 1000));
          const st = await api.getCompactStatus(activeSessionId);
          if (st.running) continue;
          if (st.error) {
            toast(st.error, 'error');
            return;
          }
          await selectSession(activeSessionId);
          toast(`上下文已压缩（${st.preTokens ?? 0} → ${st.postTokens ?? 0} tokens）`);
          return;
        }
        toast('压缩仍在进行，稍后刷新查看', 'error');
      } catch (err: any) {
        toast(err?.message || '压缩失败', 'error');
      }
    })();
    return true;
  };

  /**
   * handleSend 发送当前输入。
   *
   * 运行中不再一律打断：以前点发送就是 interrupt，用户想「先说完这轮再说」
   * 只能等。现在按内容分两路——
   *   - 有附件 → 正常提交，由服务端排队（附件不能走 steer，接口只收文本）；
   *   - 纯文本 + Ctrl/Cmd+Enter → 插话（注入当前轮，不打断）；
   *   - 其余 → 正常提交，服务端判定 running 时进队列。
   * 真正的打断仍然有：输入框右侧的停止按钮。
   */
  const handleSend = (mode: 'default' | 'steer' = 'default') => {
    const trimmed = text.trim();
    if (!trimmed && attachments.length === 0) return;
    if (!activeSessionId && !isDraft) return;

    if (mode === 'steer' && isGenerating && !isDraft && activeSessionId) {
      if (!trimmed) return;
      void steer(trimmed).then(() => {
        setText('');
        composerDrafts.clear(draftSlot(activeSessionId));
        if (textareaRef.current) textareaRef.current.style.height = 'auto';
        toast('已插入当前轮次');
      });
      return;
    }

    // 命令要先于普通消息处理：纯命令既不创建会话，也不发模型请求。
    if (trimmed && runLocalCommand(trimmed)) {
      setText('');
      composerDrafts.clear(draftSlot(activeSessionId));
      if (textareaRef.current) {
        textareaRef.current.style.height = 'auto';
      }
      return;
    }

    void sendMessage(trimmed, attachments);
    setText('');
    setAttachments([]);
    // 发送即消费草稿：草稿槽按当前 activeSessionId 取，新任务态自然清的是
    // __new_task__ 槽（会话创出来后 activeSessionId 才变，此处时机正确）。
    composerDrafts.clear(draftSlot(activeSessionId));
    if (textareaRef.current) {
      textareaRef.current.style.height = 'auto';
    }
  };

  const handleKeyDown = (event: React.KeyboardEvent<HTMLTextAreaElement>) => {
    if (event.key === 'Enter' && !event.shiftKey) {
      event.preventDefault();
      // Ctrl/Cmd+Enter = 插话（只在运行中有意义）。
      handleSend(event.ctrlKey || event.metaKey ? 'steer' : 'default');
    }
  };

  // 当前模型与推理配置
  const currentModelId =
    (isDraft ? draftExecution?.modelId : activeSnapshot?.session?.modelId) ||
    modelsData?.selection?.modelId ||
    config?.config?.model?.modelName ||
    '';
  const currentProviderId =
    (isDraft ? draftExecution?.providerId : activeSnapshot?.session?.providerId) ||
    modelsData?.selection?.providerId ||
    '';
  const currentModel = modelsData?.providers
    .flatMap((provider) => provider.models)
    .find((model) => model.id === currentModelId);
  const currentModelName = currentModel?.name || currentModelId || '选择模型';
  const currentReasoning =
    (isDraft ? draftExecution?.reasoningLevel : activeSnapshot?.session?.reasoningLevel) ||
    modelsData?.selection?.reasoningLevel ||
    '';
  // 档位列表只认当前模型自己声明的：模型没声明档位就是「不支持推理强度」，
  // 不能退回全局枚举（那是一份通用候选表，不是这个模型的能力）。
  // 旧实现这样做会给不可调档的模型造出可点档位，并让请求真的带上档位参数。
  const availableLevels = useMemo(() => {
    const list = (currentModel?.reasoningLevels || []).filter(Boolean);
    return list;
  }, [currentModel]);

  // 能力形态：优先用后端给的值；缺省时按档位回推，保证旧数据也能正确渲染。
  // 这个回推与 Go 侧 config.EffectiveReasoningMode 判定一致，两端口径必须相同，
  // 否则同一模型会在桌面端显示滑杆、在手机上显示开关。
  const reasoningMode = useMemo<ReasoningMode>(() => {
    const explicit = currentModel?.reasoningMode;
    if (explicit) return explicit;
    if (availableLevels.length === 0) return 'none';
    const has = (v: string) => availableLevels.some((l) => l.toLowerCase() === v);
    if (availableLevels.length === 2 && has('none') && (has('enabled') || has('on') || has('true'))) {
      return 'toggle';
    }
    if (availableLevels.length === 1 && (has('enabled') || has('on') || has('true'))) {
      return 'always';
    }
    return 'levels';
  }, [currentModel, availableLevels]);

  // toggle 形态没有可调强度：滑杆换两态开关，Ctrl+T 只切换开/关。
  const isToggle = reasoningMode === 'toggle';
  const isReadOnlyMode = reasoningMode === 'always' || reasoningMode === 'none';
  const canAdjustReasoning = availableLevels.length > 0 && !isReadOnlyMode;
  // toggle 的「开启」值：不同后端写法不一，统一按 none 之外的第一个值取。
  const toggleOffLevel = useMemo(
    () => availableLevels.find((l) => l.toLowerCase() === 'none') || availableLevels[0] || '',
    [availableLevels]
  );
  const toggleOnLevel = useMemo(
    () =>
      availableLevels.find((l) => !['none', 'off', 'disabled'].includes(l.toLowerCase())) ||
      availableLevels[availableLevels.length - 1] ||
      '',
    [availableLevels]
  );
  const reasoningEnabled =
    currentReasoning !== '' && !['none', 'off', 'disabled'].includes(currentReasoning.toLowerCase());

  const currentProvider =
    modelsData?.providers.find((provider) => provider.id === currentProviderId) ||
    modelsData?.providers.find((provider) =>
      provider.models.some((model) => model.id === currentModelId)
    );

  // 全局快捷键：Ctrl+M 打开模型面板；Ctrl+T 循环切换思考强度
  useEffect(() => {
    const handleGlobalShortcuts = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && (e.key === 'm' || e.key === 'M')) {
        e.preventDefault();
        setModelPickerOpen((v) => !v);
      }
      if ((e.ctrlKey || e.metaKey) && (e.key === 't' || e.key === 'T')) {
        e.preventDefault();
        // toggle 形态只切换开/关，不做循环：在「关闭/开启」两态之间轮转
        // 与「循环到下一个档位」在当前只有两个值时的效果一样，
        // 但语义上更明确——用户按 Ctrl+T 期待的是翻开关，不是换档。
        if (isToggle && currentProvider && currentModelId) {
          const nextLevel = reasoningEnabled ? toggleOffLevel : toggleOnLevel;
          if (isDraft) {
            setDraftExecution({ reasoningLevel: nextLevel });
          } else if (activeSessionId) {
            void switchSessionModel(currentProvider.id, currentModelId, nextLevel);
          }
          return;
        }
        if (availableLevels.length > 0 && currentProvider && currentModelId) {
          const curIdx = availableLevels.indexOf(currentReasoning);
          const nextIdx = (curIdx + 1) % availableLevels.length;
          const nextLevel = availableLevels[nextIdx];
          if (isDraft) {
            setDraftExecution({ reasoningLevel: nextLevel });
          } else if (activeSessionId) {
            void switchSessionModel(currentProvider.id, currentModelId, nextLevel);
          }
        }
      }
    };
    window.addEventListener('keydown', handleGlobalShortcuts);
    return () => window.removeEventListener('keydown', handleGlobalShortcuts);
  }, [
    availableLevels, currentProvider, currentModelId, currentReasoning, switchSessionModel,
    isDraft, activeSessionId, setDraftExecution,
    isToggle, reasoningEnabled, toggleOffLevel, toggleOnLevel,
  ]);

  // 当前权限模式：草稿本地选择优先，会话读快照；都没有时跟随桌面默认配置
  // （再兜底到 config.DefaultPermissionMode = build）。
  const configPermissionMode = config?.config?.permission?.mode;
  const currentPermissionMode =
    (isDraft ? draftExecution?.permissionMode : activeSnapshot?.session?.permissionMode) ||
    (typeof configPermissionMode === 'string' ? configPermissionMode : '') ||
    'build';
  const activePermModeConfig =
    PERMISSION_MODES.find((m) => m.id === currentPermissionMode) || PERMISSION_MODES[0];
  const PermIcon = activePermModeConfig.icon;

  // 计划模式：独立开关，与权限档位互不兼职；缺省跟随桌面配置（默认 true）。
  const configPlanEnabled = config?.config?.permission?.planEnabled;
  const planEnabled =
    (isDraft ? draftExecution?.planEnabled : activeSnapshot?.session?.planEnabled) ??
    (typeof configPlanEnabled === 'boolean' ? configPlanEnabled : true);

  // 计划开关的唯一写入口：草稿写本地，会话写后端（PATCH planEnabled）。
  const setPlanEnabled = (enabled: boolean) => {
    if (isDraft) {
      setDraftExecution({ planEnabled: enabled });
    } else if (activeSessionId) {
      void updateSessionMeta(activeSessionId, { planEnabled: enabled });
    }
  };

  // 过滤显示的模型列表
  const displayedModels = useMemo(() => {
    if (!modelsData) return [];
    if (selectedProviderFilter === 'all') {
      return modelsData.providers
        .filter((p) => !p.disabled)
        .flatMap((p) => p.models.map((m) => ({ ...m, providerId: p.id, providerName: p.name })));
    }
    const provider = modelsData.providers.find((p) => p.id === selectedProviderFilter);
    if (!provider) return [];
    return provider.models.map((m) => ({ ...m, providerId: provider.id, providerName: provider.name }));
  }, [modelsData, selectedProviderFilter]);

  // 思考强度滑杆定位
  const curLevelIndex = Math.max(0, availableLevels.indexOf(currentReasoning));
  const thumbPercentage =
    availableLevels.length > 1
      ? (curLevelIndex / (availableLevels.length - 1)) * 100
      : 100;

  // 点击轨道调节档位
  const handleSliderClick = (e: React.MouseEvent<HTMLDivElement>) => {
    if (!currentProvider || !currentModelId || availableLevels.length <= 1) return;
    const rect = e.currentTarget.getBoundingClientRect();
    const clickX = e.clientX - rect.left;
    const ratio = Math.max(0, Math.min(1, clickX / rect.width));
    const targetIdx = Math.round(ratio * (availableLevels.length - 1));
    const targetLevel = availableLevels[targetIdx];
    if (isDraft) {
      setDraftExecution({ reasoningLevel: targetLevel });
    } else if (activeSessionId) {
      void switchSessionModel(currentProvider.id, currentModelId, targetLevel);
    }
  };

  const canSend =
    Boolean(text.trim() || attachments.length > 0) &&
    Boolean(activeSessionId || isDraft) &&
    !uploading;

  return (
    <div className="composer-dock">
      {/* 隐藏的附件选择 input */}
      <input
        ref={fileInputRef}
        type="file"
        multiple
        style={{ display: 'none' }}
        onChange={(e) => {
          if (e.target.files) {
            void handleFiles(e.target.files);
            e.target.value = '';
          }
        }}
      />

      {/* Composer 表面 */}
      <div
        className="composer"
        data-dragging={isDragging || undefined}
        onDragOver={(e) => {
          e.preventDefault();
          setIsDragging(true);
        }}
        onDragLeave={() => setIsDragging(false)}
        onDrop={(e) => {
          e.preventDefault();
          setIsDragging(false);
          if (e.dataTransfer.files) {
            void handleFiles(e.dataTransfer.files);
          }
        }}
      >
        {/* 已排队面板：轮次运行中提交的消息排在这里，可删除或抢先发送。 */}
        {queueOpen && <QueuePanel onClose={() => setQueueOpen(false)} />}

        {/* 提词器（/ @ $ #）：触发规则与候选构建来自 shared，与手机端同源。
            覆盖在输入框内上方，紧贴底栏。 */}
        {suggestCaret !== null && (
          <ComposerSuggest
            caret={suggestCaret}
            onDismiss={() => setSuggestCaret(null)}
            onPick={applySuggestion}
            text={text}
          />
        )}

        {/* 权限模式选择下拉浮层，覆盖在输入框内上方，紧贴底栏，对齐图三图四 */}
        {permissionPickerOpen && (
          <div ref={permRef} className="perm-picker" onClick={(e) => e.stopPropagation()}>
            <div className="perm-picker__list">
              {/* 首行：计划模式独立开关（与桌面面板首行勾选项、手机模式菜单首行同构）。
                  它不关闭面板：用户可以先勾计划，再选档位。 */}
              <button
                type="button"
                className="perm-picker__item"
                data-selected={planEnabled || undefined}
                onClick={() => setPlanEnabled(!planEnabled)}
              >
                <Lightbulb size={18} className="perm-picker__item-icon" />
                <div className="perm-picker__item-info">
                  <span className="perm-picker__item-name">计划模式</span>
                  <span className="perm-picker__item-desc">编辑前先出计划。</span>
                </div>
                {planEnabled && <Check size={16} className="perm-picker__item-check" />}
              </button>
              <div className="perm-picker__divider" />
              {PERMISSION_MODES.map((mode) => {
                const IconComp = mode.icon;
                const isSelected = mode.id === currentPermissionMode;
                return (
                  <button
                    key={mode.id}
                    type="button"
                    className="perm-picker__item"
                    data-selected={isSelected || undefined}
                    onClick={() => {
                      if (isDraft) {
                        setDraftExecution({ permissionMode: mode.id });
                      } else if (activeSessionId) {
                        void updateSessionMeta(activeSessionId, { permissionMode: mode.id });
                      }
                      setPermissionPickerOpen(false);
                    }}
                  >
                    <IconComp size={18} className="perm-picker__item-icon" />
                    <div className="perm-picker__item-info">
                      <span className="perm-picker__item-name">{mode.label}</span>
                      <span className="perm-picker__item-desc">{mode.desc}</span>
                    </div>
                    {isSelected && <Check size={16} className="perm-picker__item-check" />}
                  </button>
                );
              })}
            </div>
          </div>
        )}

        {/* 模型选择弹出层，覆盖在输入框内上方，紧贴底栏 */}
        {modelPickerOpen && modelsData && (
          <div ref={pickerRef} className="model-picker-v2" onClick={(e) => e.stopPropagation()}>
            <div className="model-picker-v2__columns">
              {/* 左侧：供应商列表 */}
              <div className="model-picker-v2__providers">
                <div className="model-picker-v2__column-title">供应商</div>
                <button
                  type="button"
                  className="model-picker-v2__provider-item"
                  data-selected={selectedProviderFilter === 'all' || undefined}
                  onClick={() => setSelectedProviderFilter('all')}
                >
                  <Layers size={13} />
                  <span>全部</span>
                </button>
                {modelsData.providers
                  .filter((p) => !p.disabled)
                  .map((provider) => (
                    <button
                      key={provider.id}
                      type="button"
                      className="model-picker-v2__provider-item"
                      data-selected={selectedProviderFilter === provider.id || undefined}
                      onClick={() => setSelectedProviderFilter(provider.id)}
                    >
                      <Cpu size={13} />
                      <span>{provider.name}</span>
                    </button>
                  ))}
              </div>

              {/* 右侧：模型列表 */}
              <div className="model-picker-v2__models">
                <div className="model-picker-v2__column-title">模型</div>
                <div className="model-picker-v2__models-list">
                  {displayedModels.map((model) => {
                    const isSelected = model.id === currentModelId;
                    return (
                      <button
                        key={`${model.providerId}_${model.id}`}
                        type="button"
                        className="model-picker-v2__model-item"
                        data-selected={isSelected || undefined}
                        onClick={() => {
                          // 目标模型的档位只取它自己声明的列表：没有声明就留空，
                          // 表示该模型不支持推理强度（请求层也不会下发档位参数）。
                          const levels = model.reasoningLevels || [];
                          const nextLevel = levels.includes(currentReasoning)
                            ? currentReasoning
                            : levels[0] || '';
                          if (isDraft) {
                            setDraftExecution({
                              providerId: model.providerId,
                              modelId: model.id,
                              reasoningLevel: nextLevel,
                            });
                          } else if (activeSessionId) {
                            void switchSessionModel(model.providerId, model.id, nextLevel);
                          }
                        }}
                      >
                        <Cpu size={14} className="model-picker-v2__model-icon" />
                        <div className="model-picker-v2__model-main">
                          <span className="model-picker-v2__model-id">{model.id}</span>
                          <span className="model-picker-v2__model-name">{model.name || model.id}</span>
                        </div>
                        {model.contextWindow && (
                          <span className="model-picker-v2__model-ctx">
                            {Math.round(model.contextWindow / 1000)}k
                          </span>
                        )}
                        {isSelected && <Check size={14} className="model-picker-v2__model-check" />}
                      </button>
                    );
                  })}
                </div>
              </div>
            </div>

            {/* 思考控制面板：按能力形态换控件。
                levels / budget → 滑杆；toggle → 两态开关；always → 只读说明。
                统一用滑杆会让只能开关的模型看起来「可调强度」，
                用户切到最高档却只是把它打开而已。 */}
            {availableLevels.length > 0 && currentProvider && currentModelId && (
              <div className="model-picker-v2__reasoning-panel">
                <div className="model-picker-v2__reasoning-head">
                  <div className="model-picker-v2__reasoning-title-group">
                    <span className="model-picker-v2__reasoning-title">
                      {isToggle ? '思考' : '思考强度'}
                    </span>
                    <span className="model-picker-v2__reasoning-current">
                      {isToggle
                        ? reasoningEnabled
                          ? '开启'
                          : '关闭'
                        : reasoningLabel(currentReasoning || availableLevels[0])}
                    </span>
                  </div>
                  {canAdjustReasoning && (
                    <span className="model-picker-v2__reasoning-badge">Ctrl+T</span>
                  )}
                </div>

                {/* always：只读，不给控件。给控件会让用户以为能关掉。 */}
                {reasoningMode === 'always' && (
                  <div className="model-picker-v2__reasoning-note">
                    该模型始终思考，无法关闭或调节强度
                  </div>
                )}

                {/* toggle：两态开关（复用滑杆的配色体系，不引入第二套视觉语言）。 */}
                {isToggle && availableLevels.length > 0 && (
                  <div className="model-picker-v2__toggle-wrap">
                    {[toggleOffLevel, toggleOnLevel].map((lvl) => {
                      if (!lvl) return null;
                      const on =
                        reasoningEnabled
                          ? lvl !== toggleOffLevel
                          : lvl === toggleOffLevel;
                      return (
                        <button
                          key={lvl}
                          type="button"
                          className="model-picker-v2__toggle-segment"
                          data-active={on || undefined}
                          onClick={() => {
                            if (on) return;
                            if (isDraft) {
                              setDraftExecution({ reasoningLevel: lvl });
                            } else if (activeSessionId) {
                              void switchSessionModel(currentProvider.id, currentModelId, lvl);
                            }
                          }}
                        >
                          {lvl === toggleOffLevel ? '关闭' : '开启'}
                        </button>
                      );
                    })}
                  </div>
                )}

                {/* levels / budget：滑杆。单档没有可调范围，不画（避免假装可调）。 */}
                {!isToggle && reasoningMode !== 'always' && availableLevels.length > 1 && (
                  <div className="model-picker-v2__slider-wrap">
                    <div
                      ref={sliderTrackRef}
                      className="model-picker-v2__slider-track"
                      onClick={handleSliderClick}
                      title="点击或拖动调整思考强度（Ctrl+T 循环切换）"
                    >
                      <div
                        className="model-picker-v2__slider-progress"
                        style={{
                          width: `${thumbPercentage}%`,
                          background:
                            thumbPercentage <= 0
                              ? 'transparent'
                              : thumbPercentage <= 50
                              ? '#22c55e'
                              : 'linear-gradient(90deg, #22c55e 0%, #06b6d4 50%, #3b82f6 100%)',
                        }}
                      />
                      {availableLevels.map((lvl, idx) => {
                        const pct =
                          availableLevels.length > 1
                            ? (idx / (availableLevels.length - 1)) * 100
                            : 100;
                        return (
                          <div
                            key={lvl}
                            className="model-picker-v2__slider-tick"
                            style={{ left: `${pct}%` }}
                          />
                        );
                      })}
                      <div
                        className="model-picker-v2__slider-thumb"
                        style={{ left: `${thumbPercentage}%` }}
                      />
                    </div>
                  </div>
                )}
              </div>
            )}

            {/* 底部管理模型入口 */}
            <div className="model-picker-v2__footer">
              <button
                type="button"
                className="model-picker-v2__settings-btn"
                onClick={() => {
                  setModelPickerOpen(false);
                  setActiveView('settings');
                }}
              >
                <Settings size={13} />
                <span>管理模型</span>
              </button>
            </div>
          </div>
        )}

        {/* 已上传附件胶囊展示 */}
        {(attachments.length > 0 || uploading) && (
          <div className="composer__attachments">
            {attachments.map((att) => (
              <div
                key={att.id}
                className="composer__attachment-chip"
                title={`${att.name} (${formatBytes(att.size)})`}
              >
                {att.mimeType.startsWith('image/') ? (
                  <Image size={13} className="composer__attachment-icon" />
                ) : (
                  <FileText size={13} className="composer__attachment-icon" />
                )}
                <span className="composer__attachment-name">{att.name}</span>
                <button
                  type="button"
                  className="composer__attachment-del"
                  title="移除附件"
                  onClick={() => setAttachments((prev) => prev.filter((a) => a.id !== att.id))}
                >
                  <X size={12} />
                </button>
              </div>
            ))}
            {uploading && (
              <div className="composer__attachment-chip composer__attachment-chip--loading">
                <Loader2 size={13} className="ui-spin" />
                <span>上传中…</span>
              </div>
            )}
          </div>
        )}

        <textarea
          ref={textareaRef}
          className="composer__textarea"
          placeholder={
            isGenerating
              ? 'Agent 正在思考并执行工具，发送将打断当前轮次…'
              : '提出任何问题，键入 / 唤起技能与工作流，可拖拽上传图片与文档…'
          }
          rows={1}
          value={text}
          onChange={(event) => {
            handleTextChange(event.target.value);
            // 打字时光标必然在末尾：直接同步，省一次 selectionStart 读出。
            setSuggestCaret(event.target.selectionStart);
          }}
          onClick={syncCaret}
          onKeyDown={handleKeyDown}
          onKeyUp={syncCaret}
          onPaste={handlePaste}
        />

        <div className="composer__footer">
          {/* 左侧控制区：+ 按钮 与 权限模式选择 */}
          <div className="composer__left-tools">
            <button
              className="composer__tool-icon-btn"
              title="添加附件或图片（支持图片与代码/文档）"
              type="button"
              onClick={() => fileInputRef.current?.click()}
            >
              <Plus size={15} />
            </button>

            <QueueBadge onOpen={() => setQueueOpen(true)} />

            <button
              className="composer__perm-badge-btn"
              title="切换当前会话权限档位（变更前确认 / 自主模式 / 完全访问）"
              type="button"
              onClick={() => setPermissionPickerOpen((v) => !v)}
            >
              <PermIcon size={14} />
              <span>{activePermModeConfig.label}</span>
              <ChevronDown size={12} />
            </button>

            {/* 计划模式是独立开关：开启时在档位胶囊右侧给出可取消入口
                （与桌面 composer 的「取消计划模式」pill 同语义）。 */}
            {planEnabled && (
              <button
                className="composer__plan-pill"
                title="取消计划模式"
                type="button"
                onClick={() => setPlanEnabled(false)}
              >
                <Lightbulb size={12} />
                <span>计划模式</span>
                <X size={11} />
              </button>
            )}
          </div>

          {/* 右侧控制区：上下文水位 / 模型选择 / 发送按钮（对齐图七） */}
          <div className="composer__right-tools">
            <ContextUsageRing />

            {/* 模型切换按钮 */}
            <button
              className="composer__model-btn"
              title="切换模型与推理配置 (Ctrl+M)"
              type="button"
              onClick={() => setModelPickerOpen((open) => !open)}
            >
              <span className="composer__model-btn-name">{currentModelName}</span>
              {currentReasoning && currentReasoning !== 'none' && (
                <span className="composer__reasoning-tag">
                  {reasoningLabel(currentReasoning)}
                </span>
              )}
              <ChevronUp size={12} />
            </button>

            {/*
              运行中：停止与发送是两个独立动作，不能合并成一个按钮。
              以前运行中点发送等于打断，用户想说「再补一句」只能等这轮结束。
              现在停止单独放左边（方形），发送照常可用（轮次在跑时服务端排队）。
            */}
            {isGenerating && (
              <button
                className="composer__send-btn composer__send-btn--stop"
                onClick={() => void interrupt()}
                title="停止当前轮次（已排队的消息会一并暂停）"
                type="button"
              >
                <Square size={12} fill="currentColor" />
              </button>
            )}
            <button
              className="composer__send-btn"
              disabled={!canSend}
              data-active={canSend || undefined}
              onClick={() => handleSend()}
              title={
                isGenerating
                  ? '排队发送（Enter）· 插话到当前轮（Ctrl+Enter）'
                  : '发送（Enter）'
              }
              type="button"
            >
              <ArrowUp size={16} strokeWidth={2.4} />
            </button>
          </div>
        </div>
      </div>
    </div>
  );
};
