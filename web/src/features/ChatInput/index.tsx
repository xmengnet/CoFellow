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
import { AttachmentMeta } from '../../types';
import { api } from '../../services/api';
import { toast } from '../../ui/primitives';

const REASONING_LABELS: Record<string, string> = {
  none: '关闭',
  low: '低',
  medium: '中',
  high: '高',
  xhigh: '极高',
  ultra: '极高',
  default: '自动',
};

function reasoningLabel(level: string): string {
  return REASONING_LABELS[level] || level;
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

  const handleSend = () => {
    if (isGenerating) {
      void interrupt();
      return;
    }
    const trimmed = text.trim();
    if (!trimmed && attachments.length === 0) return;
    if (!activeSessionId && !isDraft) return;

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
  const availableLevels = useMemo(() => {
    const list = (
      currentModel?.reasoningLevels?.length
        ? currentModel.reasoningLevels
        : modelsData?.reasoningLevels || []
    ).filter(Boolean);
    return list.length > 0 ? list : ['none', 'low', 'medium', 'high'];
  }, [currentModel, modelsData]);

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
  }, [availableLevels, currentProvider, currentModelId, currentReasoning, switchSessionModel, isDraft, activeSessionId, setDraftExecution]);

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
                          const levels = model.reasoningLevels?.length
                            ? model.reasoningLevels
                            : modelsData.reasoningLevels;
                          const nextLevel = levels?.includes(currentReasoning)
                            ? currentReasoning
                            : levels?.[0] || 'none';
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

            {/* 思考强度滑杆（对齐图五：粗滑轨 + 准确等级刻度分割点 + 纯白大滑块） */}
            {availableLevels.length > 0 && currentProvider && currentModelId && (
              <div className="model-picker-v2__reasoning-panel">
                <div className="model-picker-v2__reasoning-head">
                  <div className="model-picker-v2__reasoning-title-group">
                    <span className="model-picker-v2__reasoning-title">思考强度</span>
                    <span className="model-picker-v2__reasoning-current">
                      {reasoningLabel(currentReasoning || availableLevels[0])}
                    </span>
                  </div>
                  <span className="model-picker-v2__reasoning-badge">Ctrl+T</span>
                </div>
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
