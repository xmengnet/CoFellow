import React, { useEffect, useMemo, useRef, useState } from 'react';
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
  Sparkles,
  Square,
  X,
} from 'lucide-react';
import { useAppStore } from '../../store/useAppStore';
import { AttachmentMeta, ReasoningMode } from '../../types';
import { api } from '../../services/api';
import { toast } from '../../ui/primitives';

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

// 严格对齐图一：4 个执行模式及其规范命名与副标题
const PERMISSION_MODES = [
  {
    id: 'plan',
    label: '计划模式',
    icon: Lightbulb,
    desc: '编辑前先出计划。',
  },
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
  // /clear 与 /compact 之后要重拉快照：投影变了，圆环与历史都得跟着换。
  const selectSession = useAppStore((s) => s.selectSession);
  const config = useAppStore((s) => s.config);
  const modelsData = useAppStore((s) => s.modelsData);
  const skills = useAppStore((s) => s.skills);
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
  const [slashMenuOpen, setSlashMenuOpen] = useState<boolean>(false);
  const [slashSelectedIndex, setSlashSelectedIndex] = useState<number>(0);

  const textareaRef = useRef<HTMLTextAreaElement>(null);
  const pickerRef = useRef<HTMLDivElement>(null);
  const permRef = useRef<HTMLDivElement>(null);
  const slashRef = useRef<HTMLDivElement>(null);
  const sliderTrackRef = useRef<HTMLDivElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);

  // 恢复会话草稿
  useEffect(() => {
    if (!activeSessionId) return;
    const draft = sessionStorage.getItem(`draft_${activeSessionId}`) || '';
    setText(draft);
    if (textareaRef.current) {
      textareaRef.current.style.height = 'auto';
    }
  }, [activeSessionId]);

  // 欢迎页建议提示词注入
  useEffect(() => {
    if (!composerDraft) return;
    setText(composerDraft);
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
    if (!modelPickerOpen && !permissionPickerOpen && !slashMenuOpen) return;
    const handlePointerDown = (event: PointerEvent) => {
      const target = event.target as Node;
      if (modelPickerOpen && pickerRef.current && !pickerRef.current.contains(target)) {
        setModelPickerOpen(false);
      }
      if (permissionPickerOpen && permRef.current && !permRef.current.contains(target)) {
        setPermissionPickerOpen(false);
      }
      if (slashMenuOpen && slashRef.current && !slashRef.current.contains(target)) {
        setSlashMenuOpen(false);
      }
    };
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        setModelPickerOpen(false);
        setPermissionPickerOpen(false);
        setSlashMenuOpen(false);
      }
    };
    document.addEventListener('pointerdown', handlePointerDown);
    document.addEventListener('keydown', handleKeyDown);
    return () => {
      document.removeEventListener('pointerdown', handlePointerDown);
      document.removeEventListener('keydown', handleKeyDown);
    };
  }, [modelPickerOpen, permissionPickerOpen, slashMenuOpen]);

  // 斜杠命令匹配
  const slashMatch = text.match(/^\/([a-zA-Z0-9_-]*)$/);
  const isSlashActive = Boolean(slashMatch);
  const slashQuery = slashMatch ? slashMatch[1].toLowerCase() : '';

  const matchedSkills = useMemo(() => {
    if (!isSlashActive) return [];
    if (!slashQuery) return skills;
    return skills.filter(
      (s) =>
        s.name.toLowerCase().includes(slashQuery) ||
        (s.description && s.description.toLowerCase().includes(slashQuery))
    );
  }, [isSlashActive, slashQuery, skills]);

  useEffect(() => {
    if (isSlashActive && matchedSkills.length > 0) {
      setSlashMenuOpen(true);
      setSlashSelectedIndex(0);
    } else {
      setSlashMenuOpen(false);
    }
  }, [isSlashActive, matchedSkills.length]);

  const selectSkill = (skillName: string) => {
    setText(`/${skillName} `);
    setSlashMenuOpen(false);
    if (textareaRef.current) {
      textareaRef.current.focus();
    }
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

  // 更新输入内容
  const handleTextChange = (value: string) => {
    setText(value);
    if (activeSessionId) {
      sessionStorage.setItem(`draft_${activeSessionId}`, value);
    }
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

  const handleSend = () => {
    if (isGenerating) {
      void interrupt();
      return;
    }
    const trimmed = text.trim();
    if (!trimmed && attachments.length === 0) return;
    if (!activeSessionId && !isDraft) return;

    // 命令要先于普通消息处理：纯命令既不创建会话，也不发模型请求。
    if (trimmed && runLocalCommand(trimmed)) {
      setText('');
      if (activeSessionId) {
        sessionStorage.removeItem(`draft_${activeSessionId}`);
      }
      if (textareaRef.current) {
        textareaRef.current.style.height = 'auto';
      }
      return;
    }

    void sendMessage(trimmed, attachments);
    setText('');
    setAttachments([]);
    if (activeSessionId) {
      sessionStorage.removeItem(`draft_${activeSessionId}`);
    }
    if (textareaRef.current) {
      textareaRef.current.style.height = 'auto';
    }
  };

  const handleKeyDown = (event: React.KeyboardEvent<HTMLTextAreaElement>) => {
    if (slashMenuOpen && matchedSkills.length > 0) {
      if (event.key === 'ArrowDown') {
        event.preventDefault();
        setSlashSelectedIndex((i) => (i + 1) % matchedSkills.length);
        return;
      }
      if (event.key === 'ArrowUp') {
        event.preventDefault();
        setSlashSelectedIndex((i) => (i - 1 + matchedSkills.length) % matchedSkills.length);
        return;
      }
      if (event.key === 'Enter' || event.key === 'Tab') {
        event.preventDefault();
        selectSkill(matchedSkills[slashSelectedIndex].name);
        return;
      }
      if (event.key === 'Escape') {
        event.preventDefault();
        setSlashMenuOpen(false);
        return;
      }
    }

    if (event.key === 'Enter' && !event.shiftKey) {
      event.preventDefault();
      handleSend();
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

  // 当前权限模式
  const currentPermissionMode =
    (isDraft ? draftExecution?.permissionMode : activeSnapshot?.session?.permissionMode) ||
    'guarded';
  const activePermModeConfig =
    PERMISSION_MODES.find((m) => m.id === currentPermissionMode) || PERMISSION_MODES[2];
  const PermIcon = activePermModeConfig.icon;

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
        {/* 斜杠命令菜单 (/ )，覆盖在输入框内上方，紧贴底栏 */}
        {slashMenuOpen && matchedSkills.length > 0 && (
          <div ref={slashRef} className="slash-menu" onClick={(e) => e.stopPropagation()}>
            <div className="slash-menu__title">技能与命令 (/ )</div>
            <div className="slash-menu__list">
              {matchedSkills.map((skill, index) => (
                <button
                  key={skill.name}
                  type="button"
                  className="slash-menu__item"
                  data-selected={index === slashSelectedIndex || undefined}
                  onClick={() => selectSkill(skill.name)}
                  onMouseEnter={() => setSlashSelectedIndex(index)}
                >
                  <Sparkles size={14} className="slash-menu__icon" />
                  <div className="slash-menu__info">
                    <span className="slash-menu__name">/{skill.name}</span>
                    {skill.description && (
                      <span className="slash-menu__desc">{skill.description}</span>
                    )}
                  </div>
                </button>
              ))}
            </div>
          </div>
        )}

        {/* 权限模式选择下拉浮层，覆盖在输入框内上方，紧贴底栏，对齐图三图四 */}
        {permissionPickerOpen && (
          <div ref={permRef} className="perm-picker" onClick={(e) => e.stopPropagation()}>
            <div className="perm-picker__list">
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
          onChange={(event) => handleTextChange(event.target.value)}
          onKeyDown={handleKeyDown}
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

            <button
              className="composer__perm-badge-btn"
              title="切换当前会话模式（计划模式 / 变更前确认 / 自主模式 / 完全访问）"
              type="button"
              onClick={() => setPermissionPickerOpen((v) => !v)}
            >
              <PermIcon size={14} />
              <span>{activePermModeConfig.label}</span>
              <ChevronDown size={12} />
            </button>
          </div>

          {/* 右侧控制区：模型选择与圆形向上箭头发送按钮（去掉了重试按钮，对齐图七） */}
          <div className="composer__right-tools">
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

            {/* 发送 / 打断 按钮（对齐图七圆形箭头） */}
            {isGenerating ? (
              <button
                className="composer__send-btn composer__send-btn--stop"
                title="打断当前轮次"
                type="button"
                onClick={handleSend}
              >
                <Square size={12} fill="currentColor" />
              </button>
            ) : (
              <button
                className="composer__send-btn"
                disabled={!canSend}
                data-active={canSend || undefined}
                title="发送（Enter）"
                type="button"
                onClick={handleSend}
              >
                <ArrowUp size={16} strokeWidth={2.4} />
              </button>
            )}
          </div>
        </div>
      </div>
    </div>
  );
};
