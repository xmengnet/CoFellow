import React, { Fragment, useEffect, useMemo, useState } from 'react';
import {
  Check,
  Cpu,
  Loader2,
  Pencil,
  Plus,
  RefreshCw,
  Save,
  Trash2,
  X,
} from 'lucide-react';
import { api } from '../../services/api';
import {
  MCPServerView,
  SkillDetail,
  SkillInfo,
  UserInstructions,
} from '../../types';
import { MarkdownView } from '../../components/MarkdownView';
import { useAppStore } from '../../store/useAppStore';
import { toast } from '../../ui/primitives';
import { McpServerDialog } from './McpServerDialog';
import { AppearanceSection } from './AppearanceSection';
import { SettingsHome } from './SettingsHome';
import {
  Badge,
  Segmented,
  SettingsDivider,
  SettingsPage,
  SettingsRow,
  SettingsSection,
  SettingsSwitch,
} from './ui';
import type { SettingsTarget } from '@shared/navigation';
import {
  isWebNotificationEnabled,
  requestWebNotificationPermission,
  setWebNotificationEnabled,
  webNotificationPermission,
  webNotificationsSupported,
} from '../../lib/webNotifications';

// mcpStatusMeta 把运行态映射成列表标签。disabled 优先于 state：
// 配置已经停用时，即使旧快照还是 connected 也应显示「已停用」。
function mcpStatusMeta(server: MCPServerView): { label: string; color: string; bg: string } {
  if (server.disabled) {
    return {
      label: '已停用',
      color: 'var(--color-text-tertiary)',
      bg: 'var(--color-bg-container)',
    };
  }
  switch (server.state) {
    case 'connected':
      return {
        label: `已连接 · ${server.toolCount || 0} 个工具`,
        color: 'var(--color-success)',
        bg: 'var(--color-success-bg)',
      };
    case 'connecting':
      return {
        label: '连接中…',
        color: 'var(--color-primary)',
        bg: 'var(--color-primary-bg)',
      };
    case 'failed':
      return {
        label: '连接失败',
        color: 'var(--color-danger, #ef4444)',
        bg: 'var(--color-danger-bg, rgba(239, 68, 68, 0.1))',
      };
    case 'needs_auth':
      // 401/403：动作是「补 Token」，与命令/地址写错的 failed 分开提示。
      return {
        label: '需要授权',
        color: 'var(--color-warning, #f59e0b)',
        bg: 'var(--color-warning-bg, rgba(245, 158, 11, 0.12))',
      };
    case 'out_of_scope':
      return {
        label: '不在当前项目',
        color: 'var(--color-text-tertiary)',
        bg: 'var(--color-bg-container)',
      };
    default:
      return {
        label: '未连接',
        color: 'var(--color-text-tertiary)',
        bg: 'var(--color-bg-container)',
      };
  }
}

// skillSourceLabel 与桌面端技能页的来源标签保持同一口径。
function skillPluginLabel(pluginName?: string): string {
  return pluginName === 'cofellow-guide' ? 'CoFellow 使用指南' : pluginName || '';
}

function skillSourceLabel(source?: string): string {
  switch (source) {
    case 'project-cofellow':
      return '项目 · .cofellow';
    case 'project-agents':
      return '项目 · .agents';
    case 'user-cofellow':
      return '用户 · .cofellow';
    case 'user-agents':
      return '用户 · .agents';
    case 'plugin':
      return '插件';
    case 'builtin':
      return '内置';
    default:
      return '';
  }
}

// 思考档位展示名：与输入框模型菜单同一套中文标签，避免设置页出现裸 key。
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

/** 设置子页标题（与 shared/navigation 的 label 对齐）。 */
const DETAIL_TITLES: Record<string, string> = {
  appearance: '外观',
  notifications: '通知',
  model: '默认模型',
  skills: '技能',
  instructions: '个性化指令',
  mcp: 'MCP 服务器',
};

/** 设置行 → 现有 AppView 的映射；没有映射的走设置子页。 */
const VIEW_TARGETS: Partial<
  Record<SettingsTarget, 'usage' | 'automations' | 'memory' | 'knowledge' | 'archives' | 'plugins'>
> = {
  usage: 'usage',
  automations: 'automations',
  memory: 'memory',
  knowledge: 'knowledge',
  archives: 'archives',
  plugins: 'plugins',
  market: 'plugins',
};

export const SettingsView: React.FC = () => {
  const skills = useAppStore((s) => s.skills);
  const loadSkillsAndTools = useAppStore((s) => s.loadSkillsAndTools);
  const setActiveView = useAppStore((s) => s.setActiveView);
  // 设置首页 → 子页（结构化编辑器）或现有 AppView（数据/自动化/记忆/知识库/归档/插件）。
  const [detail, setDetail] = useState<SettingsTarget | null>(null);
  const openSetting = (target: SettingsTarget) => {
    const view = VIEW_TARGETS[target];
    if (view) {
      setActiveView(view);
      return;
    }
    setDetail(target);
  };

  // 返回设置首页时一并关掉子页里的浮层：否则技能详情/MCP 编辑框会
  // 继续盖在首页上，用户以为「返回没生效」。
  const closeDetail = () => {
    setDetail(null);
    setSkillDetail(null);
    setSkillError(null);
    setMcpDialogOpen(false);
  };

  const [instructions, setInstructions] = useState<UserInstructions | null>(null);
  const [draft, setDraft] = useState<string>('');
  const [loadingInstructions, setLoadingInstructions] = useState<boolean>(true);
  const [saving, setSaving] = useState<boolean>(false);
  const [savedAt, setSavedAt] = useState<boolean>(false);
  const [instructionsError, setInstructionsError] = useState<string | null>(null);

  const [servers, setServers] = useState<MCPServerView[]>([]);
  const [loadingServers, setLoadingServers] = useState<boolean>(true);
  const [mcpDialogOpen, setMcpDialogOpen] = useState<boolean>(false);
  const [mcpEditing, setMcpEditing] = useState<MCPServerView | null>(null);

  const [skillDetail, setSkillDetail] = useState<SkillDetail | null>(null);
  const [skillLoading, setSkillLoading] = useState<boolean>(false);
  const [skillError, setSkillError] = useState<string | null>(null);

  // 浏览器通知开关本轮状态：权限与本地偏好分开，
  // 权限被拒时开关显示为不可用并给出解释（浏览器不允许我们自行弹）。
  const [notifyEnabled, setNotifyEnabled] = useState<boolean>(isWebNotificationEnabled());
  const [notifyPermission, setNotifyPermission] = useState<NotificationPermission>(
    webNotificationsSupported() ? webNotificationPermission() : 'denied'
  );

  const dirty = instructions !== null && draft !== instructions.content;

  const loadInstructions = async () => {
    setLoadingInstructions(true);
    setInstructionsError(null);
    try {
      const data = await api.getUserInstructions();
      setInstructions(data);
      setDraft(data.content || '');
    } catch (err: any) {
      setInstructionsError(err.message || '读取个性化指令失败');
    } finally {
      setLoadingInstructions(false);
    }
  };

  const loadServers = async () => {
    setLoadingServers(true);
    try {
      const list = await api.getMcpServers();
      setServers(list);
    } catch {
      setServers([]);
    } finally {
      setLoadingServers(false);
    }
  };

  const handleReconnectMcp = async (name: string) => {
    try {
      await api.reconnectMcpServer(name);
      toast(`正在重连「${name}」`, 'default');
      // 握手在后台执行；稍后再拉一次状态，让用户看到 connected/failed。
      window.setTimeout(() => {
        void loadServers();
      }, 1200);
    } catch (err: any) {
      toast(err.message || '重连失败', 'error');
    }
  };

  const handleDeleteMcp = async (name: string) => {
    if (!window.confirm(`确定删除 MCP 服务器「${name}」吗？`)) return;
    try {
      await api.deleteMcpServer(name);
      toast(`已删除「${name}」`, 'success');
      await loadServers();
    } catch (err: any) {
      toast(err.message || '删除失败', 'error');
    }
  };

  const handleToggleSkill = async (skill: SkillInfo, enabled: boolean) => {
    if (skill.pluginName) {
      toast(`「${skill.name}」随插件 ${skillPluginLabel(skill.pluginName)} 启停`, 'default');
      return;
    }
    try {
      await api.setSkillEnabled(skill.name, enabled);
      toast(enabled ? `已启用「${skill.name}」` : `已停用「${skill.name}」`, enabled ? 'success' : 'default');
      await loadSkillsAndTools();
    } catch (err: any) {
      toast(err.message || '切换技能开关失败', 'error');
    }
  };

  const handleDeleteSkill = async (skill: SkillInfo) => {
    if (skill.pluginName) {
      toast(`「${skill.name}」随插件 ${skillPluginLabel(skill.pluginName)} 管理`, 'default');
      return;
    }
    const path = skill.path ? `将删除目录 ${skill.path}。` : '';
    if (!window.confirm(`确定删除技能「${skill.name}」吗？${path}此操作不可恢复。`)) return;
    try {
      await api.deleteSkill(skill.name);
      toast(`已删除「${skill.name}」`, 'success');
      await loadSkillsAndTools();
    } catch (err: any) {
      toast(err.message || '删除技能失败', 'error');
    }
  };

  useEffect(() => {
    loadInstructions();
    loadServers();
    loadSkillsAndTools();
  }, [loadSkillsAndTools]);

  const handleSave = async () => {
    setSaving(true);
    setInstructionsError(null);
    try {
      const res = await api.saveUserInstructions(draft);
      setInstructions((prev) =>
        prev ? { ...prev, content: res.content, filePath: res.filePath } : prev
      );
      setDraft(res.content);
      setSavedAt(true);
      setTimeout(() => setSavedAt(false), 1800);
    } catch (err: any) {
      setInstructionsError(err.message || '保存失败');
    } finally {
      setSaving(false);
    }
  };

  const openSkill = async (skill: SkillInfo) => {
    setSkillLoading(true);
    setSkillError(null);
    setSkillDetail(null);
    try {
      const detail = await api.getSkillDetail(skill.name);
      setSkillDetail(detail);
    } catch (err: any) {
      setSkillError(err.message || '读取技能详情失败');
    } finally {
      setSkillLoading(false);
    }
  };

  const bytes = useMemo(() => new Blob([draft]).size, [draft]);
  const maxBytes = instructions?.maxBytes || 102400;
  const overLimit = bytes > maxBytes;

  if (detail === null) {
    return <SettingsHome onOpen={openSetting} />;
  }

  return (
    <SettingsPage title={DETAIL_TITLES[detail] ?? '设置'} onBack={closeDetail}>
      {detail === 'model' && <ModelDefaultSection />}

      {detail === 'appearance' && (
        <SettingsSection title="外观" description="主题与字号">
          <div className="settings-padded">
            <AppearanceSection />
          </div>
        </SettingsSection>
      )}

      {detail === 'instructions' && (
        <SettingsSection
          title="个性化指令"
          description={instructions?.filePath || '每轮对话注入系统提示词'}
          action={
            <>
              <button
                className="settings-icon-btn"
                disabled={loadingInstructions}
                onClick={loadInstructions}
                title="重新读取"
                type="button"
              >
                <RefreshCw size={13} className={loadingInstructions ? 'animate-spin' : ''} />
              </button>
              <button
                className="settings-primary-btn"
                disabled={!dirty || saving || overLimit}
                onClick={handleSave}
                type="button"
              >
                {saving ? (
                  <Loader2 size={12} className="animate-spin" />
                ) : savedAt ? (
                  <Check size={12} />
                ) : (
                  <Save size={12} />
                )}
                {saving ? '保存中' : savedAt ? '已保存' : '保存'}
              </button>
            </>
          }
        >
          {loadingInstructions && !instructions ? (
            <div className="settings-hint">正在读取指令文件...</div>
          ) : (
            <div className="settings-padded settings-stack">
              <textarea
                className="settings-textarea"
                data-error={overLimit || undefined}
                onChange={(e) => setDraft(e.target.value)}
                placeholder="例如：始终使用中文回答；提交前必须运行 pnpm lint；不要修改 xxx 目录..."
                rows={12}
                value={draft}
              />
              <div className="settings-meta" data-error={overLimit || undefined}>
                <span>
                  {instructions?.truncated
                    ? '文件超长已截断读取，请精简后再保存'
                    : '保存后即刻作用于后续轮次'}
                </span>
                <span>
                  {(bytes / 1024).toFixed(1)} KiB / {(maxBytes / 1024).toFixed(0)} KiB
                </span>
              </div>
              {instructionsError && <div className="settings-error">{instructionsError}</div>}
            </div>
          )}
        </SettingsSection>
      )}

      {detail === 'mcp' && (
        <SettingsSection
          title="MCP 服务器"
          description={`${servers.length} 个已配置`}
          action={
            <>
              <button
                className="settings-secondary-btn"
                onClick={() => {
                  setMcpEditing(null);
                  setMcpDialogOpen(true);
                }}
                type="button"
              >
                <Plus size={13} /> 添加
              </button>
              <button
                className="settings-icon-btn"
                disabled={loadingServers}
                onClick={loadServers}
                title="刷新"
                type="button"
              >
                <RefreshCw size={13} className={loadingServers ? 'animate-spin' : ''} />
              </button>
            </>
          }
        >
          {loadingServers && servers.length === 0 ? (
            <div className="settings-hint">正在读取 MCP 配置...</div>
          ) : servers.length === 0 ? (
            <div className="settings-hint">
              尚未配置 MCP 服务器。点击右上角「添加」接入本地 stdio 或远程 HTTP/SSE 服务。
            </div>
          ) : (
            servers.map((srv, index) => {
              const status = mcpStatusMeta(srv);
              return (
                <Fragment key={srv.name}>
                  {index > 0 && <SettingsDivider />}
                  <div className="settings-mcp">
                    <div className="settings-mcp__head">
                      <Cpu size={13} className="settings-mcp__icon" />
                      <span className="settings-mcp__name">{srv.name}</span>
                      {srv.type && srv.type !== 'stdio' && (
                        <Badge text={srv.type.toUpperCase()} />
                      )}
                      <span
                        className="settings-mcp__status"
                        style={{ color: status.color, backgroundColor: status.bg }}
                      >
                        {status.label}
                      </span>
                      {srv.scope === 'workspace' && (
                        <Badge
                          muted
                          text={`项目 · ${srv.projectName || srv.projectPath || '未指定'}`}
                        />
                      )}
                      <span className="settings-mcp__spacer" />
                      <button
                        className="settings-icon-btn"
                        onClick={() => {
                          setMcpEditing(srv);
                          setMcpDialogOpen(true);
                        }}
                        title="编辑"
                        type="button"
                      >
                        <Pencil size={12} />
                      </button>
                      <button
                        className="settings-icon-btn"
                        onClick={() => void handleReconnectMcp(srv.name)}
                        title="重连"
                        type="button"
                      >
                        <RefreshCw size={12} />
                      </button>
                      <button
                        className="settings-icon-btn settings-icon-btn--danger"
                        onClick={() => void handleDeleteMcp(srv.name)}
                        title="删除"
                        type="button"
                      >
                        <Trash2 size={12} />
                      </button>
                    </div>
                    <div className="settings-mcp__addr">
                      {srv.type && srv.type !== 'stdio'
                        ? srv.url
                        : `${srv.command || ''}${
                            srv.args && srv.args.length > 0 ? ` ${srv.args.join(' ')}` : ''
                          }`}
                    </div>
                    {srv.error && <div className="settings-error">{srv.error}</div>}
                    {((srv.envKeys && srv.envKeys.length > 0) ||
                      (srv.headerKeys && srv.headerKeys.length > 0)) && (
                      <div className="settings-mcp__keys">
                        {[...(srv.envKeys || []), ...(srv.headerKeys || [])].map((key) => (
                          <Badge key={key} muted text={key} />
                        ))}
                      </div>
                    )}
                    {srv.tools && srv.tools.length > 0 && (
                      <details className="settings-mcp__tools">
                        <summary>工具清单（{srv.tools.length}）</summary>
                        <div>
                          {srv.tools.map((toolName) => (
                            <span key={toolName}>{toolName}</span>
                          ))}
                        </div>
                      </details>
                    )}
                  </div>
                </Fragment>
              );
            })
          )}
        </SettingsSection>
      )}

      {detail === 'notifications' && (
        <SettingsSection
          title="浏览器通知"
          description={
            notifyPermission === 'granted' ? '任务完成或有待办时提醒' : '需要浏览器授权'
          }
        >
          {!webNotificationsSupported() ? (
            <div className="settings-hint">
              当前浏览器不支持桌面通知（需要 HTTPS 或 localhost 环境）。
            </div>
          ) : (
            <>
              <SettingsRow
                label="允许桌面通知"
                description="任务完成、失败，或别的会话在等你确认 / 回复 / 批准时，发送系统通知。与本机开关绑定，不影响其它设备。"
                right={
                  <SettingsSwitch
                    checked={notifyEnabled && notifyPermission === 'granted'}
                    disabled={notifyPermission !== 'granted'}
                    label="允许桌面通知"
                    onChange={async (next) => {
                      // 首次开启时才请求权限：权限请求必须发生在用户手势里，
                      // 提前请求会被浏览器直接拒绝且不再提示。
                      if (next && webNotificationPermission() !== 'granted') {
                        const granted = await requestWebNotificationPermission();
                        setNotifyPermission(granted);
                        if (granted !== 'granted') return;
                      }
                      setNotifyEnabled(next);
                      setWebNotificationEnabled(next);
                    }}
                  />
                }
              />
              {notifyPermission === 'denied' && (
                <>
                  <SettingsDivider />
                  <div className="settings-hint">
                    通知权限已被拒绝。请在浏览器地址栏的站点设置里重新允许通知，再回到这里开启。
                  </div>
                </>
              )}
              {notifyPermission === 'default' && (
                <>
                  <SettingsDivider />
                  <SettingsRow
                    label="请求通知权限"
                    description="浏览器要求通知权限必须在点击中申请。"
                    onPress={async () => {
                      const granted = await requestWebNotificationPermission();
                      setNotifyPermission(granted);
                      if (granted === 'granted') {
                        setNotifyEnabled(true);
                        setWebNotificationEnabled(true);
                      }
                    }}
                  />
                </>
              )}
            </>
          )}
        </SettingsSection>
      )}

      {detail === 'skills' && (
        <SettingsSection
          title="已装载技能"
          description={`${skills.length} 个`}
          action={
            <button
              className="settings-icon-btn"
              onClick={loadSkillsAndTools}
              title="刷新"
              type="button"
            >
              <RefreshCw size={13} />
            </button>
          }
        >
          {skills.length === 0 ? (
            <div className="settings-hint">
              工作区与用户目录下还没有可用技能（`.agents/skills`、`.cofellow/skills`）。
            </div>
          ) : (
            skills.map((sk, index) => (
              <Fragment key={sk.name}>
                {index > 0 && <SettingsDivider />}
                <SettingsRow
                  label={sk.name}
                  description={sk.description || '无描述'}
                  right={
                    <div className="settings-skill__actions">
                      {skillSourceLabel(sk.source) && (
                        <Badge muted text={skillSourceLabel(sk.source)} />
                      )}
                      {sk.enabled === false && <Badge muted text="已停用" />}
                      <button
                        className="settings-secondary-btn"
                        onClick={() => void openSkill(sk)}
                        type="button"
                      >
                        查看
                      </button>
                      {sk.pluginName ? (
                        <span className="settings-skill__plugin">
                          随插件 {skillPluginLabel(sk.pluginName)} 启停
                        </span>
                      ) : (
                        <>
                          <button
                            className="settings-secondary-btn"
                            onClick={() => void handleToggleSkill(sk, sk.enabled === false)}
                            type="button"
                          >
                            {sk.enabled === false ? '启用' : '停用'}
                          </button>
                          <button
                            className="settings-icon-btn settings-icon-btn--danger"
                            onClick={() => void handleDeleteSkill(sk)}
                            title="删除技能"
                            type="button"
                          >
                            <Trash2 size={12} />
                          </button>
                        </>
                      )}
                    </div>
                  }
                />
              </Fragment>
            ))
          )}
        </SettingsSection>
      )}

      <McpServerDialog
        open={mcpDialogOpen}
        server={mcpEditing}
        onOpenChange={setMcpDialogOpen}
        onSaved={async () => {
          await loadServers();
          // 配置文件监听器约 1 秒后才重连；再拉一次状态让用户看到 connected/failed。
          window.setTimeout(() => {
            void loadServers();
          }, 1500);
        }}
      />

      {(skillDetail || skillLoading || skillError) && (
        <div className="settings-skill-dialog-backdrop" onClick={() => setSkillDetail(null)}>
          <div className="settings-skill-dialog" onClick={(e) => e.stopPropagation()}>
            <header className="settings-skill-dialog__head">
              <div className="settings-skill-dialog__heading">
                <div className="settings-skill-dialog__title">
                  {skillDetail?.name || '技能详情'}
                </div>
                <div className="settings-skill-dialog__path">{skillDetail?.path || ''}</div>
                {skillDetail?.source && skillSourceLabel(skillDetail.source) && (
                  <div className="settings-skill-dialog__meta">
                    来源：{skillSourceLabel(skillDetail.source)}
                    {' · '}
                    {skillDetail.enabled === false ? '已停用' : '已启用'}
                  </div>
                )}
              </div>
              <button
                className="settings-icon-btn"
                onClick={() => {
                  setSkillDetail(null);
                  setSkillError(null);
                }}
                title="关闭"
                type="button"
              >
                <X size={14} />
              </button>
            </header>
            <div className="settings-skill-dialog__body">
              {skillLoading && (
                <div className="settings-hint">
                  <Loader2 size={16} className="animate-spin" />
                  <div>正在读取 SKILL.md...</div>
                </div>
              )}
              {skillError && <div className="settings-error">{skillError}</div>}
              {skillDetail && (
                <>
                  <div className="settings-skill-dialog__desc">
                    {skillDetail.description || '无描述'}
                  </div>
                  <MarkdownView content={skillDetail.content || ''} />
                </>
              )}
            </div>
          </div>
        </div>
      )}
    </SettingsPage>
  );
};

/** ModelDefaultSection 读写全局默认模型（影响新建会话，不改已有会话）。 */
const ModelDefaultSection: React.FC = () => {
  const modelsData = useAppStore((s) => s.modelsData);
  const loadModels = useAppStore((s) => s.loadModels);
  const [saving, setSaving] = useState(false);

  const providers = modelsData?.providers ?? [];
  const selection = modelsData?.selection;
  const currentProvider = providers.find((p) => p.id === selection?.providerId);
  const currentModel = currentProvider?.models.find((m) => m.id === selection?.modelId);
  const levels = currentModel?.reasoningLevels ?? [];
  // 会话/全局选择可能来自上一个模型；不在当前模型档位里时回落到第一个可用档位，
  // 否则分段控件没有任何选中项。
  const currentLevel =
    selection?.reasoningLevel && levels.includes(selection.reasoningLevel)
      ? selection.reasoningLevel
      : levels[0] || '';
  const options = providers.flatMap((provider) =>
    provider.models.map((model) => ({
      key: `${provider.id}/${model.id}`,
      label: `${provider.name} · ${model.name}`,
    }))
  );
  const currentKey = selection ? `${selection.providerId}/${selection.modelId}` : '';

  const apply = async (providerId: string, modelId: string, reasoningLevel?: string) => {
    setSaving(true);
    try {
      await api.switchGlobalModel({
        providerId,
        modelId,
        ...(reasoningLevel !== undefined ? { reasoningLevel } : {}),
      });
      await loadModels();
      toast('已更新默认模型', 'default');
    } catch (cause) {
      toast(cause instanceof Error ? cause.message : String(cause), 'error');
    } finally {
      setSaving(false);
    }
  };

  return (
    <>
      <SettingsSection
        title="当前默认"
        description="影响新建会话；已有会话在输入框里单独选择模型与思考档位。"
      >
        <SettingsRow
          label={currentModel?.name || '未选择模型'}
          description={currentProvider?.name || '还没有可用的模型供应商'}
          value={currentKey || undefined}
        />
        <SettingsDivider />
        <div className="settings-row">
          <div className="settings-row__main">
            <div className="settings-row__label">切换默认模型</div>
            <div className="settings-row__desc">选择后立即写入全局配置。</div>
          </div>
          <select
            className="settings-select"
            disabled={saving || options.length === 0}
            onChange={(event) => {
              const [providerId, modelId] = event.target.value.split('/');
              if (!providerId || !modelId) return;
              void apply(providerId, modelId);
            }}
            value={currentKey}
          >
            {options.length === 0 && <option value="">未加载到模型</option>}
            {options.map((option) => (
              <option key={option.key} value={option.key}>
                {option.label}
              </option>
            ))}
          </select>
        </div>
      </SettingsSection>

      {levels.length > 0 && selection && (
        <SettingsSection
          title="思考档位"
          description="该模型自己的档位；切换模型时会自动选一个可用的初始档位。"
        >
          <div className="settings-row">
            <div className="settings-row__main">
              <div className="settings-row__label">默认档位</div>
              <div className="settings-row__desc">
                新建会话使用；已有会话在输入框里单独切换。
              </div>
            </div>
            <Segmented
              onChange={(level) => void apply(selection.providerId, selection.modelId, level)}
              options={levels.map((level) => ({ value: level, label: reasoningLabel(level) }))}
              value={currentLevel}
            />
          </div>
        </SettingsSection>
      )}
    </>
  );
};
