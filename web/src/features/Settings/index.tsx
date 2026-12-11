import React, { useEffect, useMemo, useState } from 'react';
import {
  ArrowLeft,
  Bell,
  Check,
  Cpu,
  Loader2,
  Palette,
  Pencil,
  Plug,
  Plus,
  RefreshCw,
  Save,
  ScrollText,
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
    <div
      style={{
        flex: 1,
        height: '100%',
        overflowY: 'auto',
        backgroundColor: 'transparent',
      }}
    >
      <div
        style={{
          padding: '20px 24px 16px 24px',
          borderBottom: '1px solid var(--color-border-secondary)',
          backgroundColor: 'transparent',
          display: 'flex',
          alignItems: 'center',
          gap: 10,
        }}
      >
        <button
          className="settings-detail__back"
          onClick={() => setDetail(null)}
          type="button"
        >
          <ArrowLeft size={14} />
          设置
        </button>
        <div style={{ fontSize: 17, fontWeight: 600 }}>
          {DETAIL_TITLES[detail] ?? '设置'}
        </div>
      </div>

      <div style={{ maxWidth: 1000, margin: '0 auto', padding: '22px 28px 48px 28px' }}>
        <Section hidden={detail !== 'model'} icon={<Cpu size={14} />} title="默认模型" desc="新建会话使用">
          <ModelDefaultSection />
        </Section>

        {/* 外观：主题模式与字号。规则来自 shared/preferences（手机端同源）。 */}
        <Section icon={<Palette size={14} />} hidden={detail !== 'appearance'}
          title="外观" desc="主题与字号">
          <AppearanceSection />
        </Section>

        {/* 个性化指令 */}
        <Section
          icon={<ScrollText size={14} />}
          hidden={detail !== 'instructions'}
          title="个性化指令"
          desc={instructions ? instructions.filePath : '每轮对话注入系统提示词'}
          action={
            <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
              <button
                onClick={loadInstructions}
                disabled={loadingInstructions}
                title="重新读取"
                style={iconBtnStyle}
              >
                <RefreshCw size={13} className={loadingInstructions ? 'animate-spin' : ''} />
              </button>
              <button
                onClick={handleSave}
                disabled={!dirty || saving || overLimit}
                style={{
                  display: 'inline-flex',
                  alignItems: 'center',
                  gap: 5,
                  padding: '5px 12px',
                  borderRadius: 'var(--radius-sm)',
                  backgroundColor: dirty && !overLimit ? 'var(--color-primary)' : 'var(--color-bg-container-secondary)',
                  color: dirty && !overLimit ? 'var(--color-primary-foreground)' : 'var(--color-text-quaternary)',
                  fontSize: 12,
                  fontWeight: 500,
                  border: '1px solid var(--color-border-secondary)',
                }}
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
            </div>
          }
        >
          {loadingInstructions && !instructions ? (
            <div style={hintStyle}>正在读取指令文件...</div>
          ) : (
            <>
              <textarea
                value={draft}
                onChange={(e) => setDraft(e.target.value)}
                placeholder="例如：始终使用中文回答；提交前必须运行 pnpm lint；不要修改 xxx 目录..."
                rows={10}
                style={{
                  width: '100%',
                  padding: '10px 12px',
                  borderRadius: 'var(--radius-sm)',
                  border: `1px solid ${overLimit ? 'var(--color-error)' : 'var(--color-border)'}`,
                  backgroundColor: 'var(--color-bg-container-secondary)',
                  fontSize: 12,
                  lineHeight: 1.6,
                  color: 'var(--color-text)',
                  resize: 'vertical',
                  fontFamily: 'var(--font-mono)',
                }}
              />
              <div
                style={{
                  display: 'flex',
                  justifyContent: 'space-between',
                  marginTop: 6,
                  fontSize: 11,
                  color: overLimit ? 'var(--color-error)' : 'var(--color-text-tertiary)',
                }}
              >
                <span>
                  {instructions?.truncated ? '文件超长已截断读取，请精简后再保存' : '保存后即刻作用于后续轮次'}
                </span>
                <span>
                  {(bytes / 1024).toFixed(1)} KiB / {(maxBytes / 1024).toFixed(0)} KiB
                </span>
              </div>
              {instructionsError && (
                <div style={{ marginTop: 6, fontSize: 12, color: 'var(--color-error)' }}>
                  {instructionsError}
                </div>
              )}
            </>
          )}
        </Section>

        {/* MCP 服务器 */}
        <Section
          icon={<Plug size={14} />}
          hidden={detail !== 'mcp'}
          title="MCP 服务器"
          desc={`${servers.length} 个已配置`}
          action={
            <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
              <button
                type="button"
                className="ui-button ui-button--ghost"
                style={{ padding: '3px 8px', fontSize: 12 }}
                onClick={() => {
                  setMcpEditing(null);
                  setMcpDialogOpen(true);
                }}
              >
                <Plus size={13} /> 添加
              </button>
              <button onClick={loadServers} disabled={loadingServers} title="刷新" style={iconBtnStyle}>
                <RefreshCw size={13} className={loadingServers ? 'animate-spin' : ''} />
              </button>
            </div>
          }
        >
          {loadingServers && servers.length === 0 ? (
            <div style={hintStyle}>正在读取 MCP 配置...</div>
          ) : servers.length === 0 ? (
            <div style={hintStyle}>
              尚未配置 MCP 服务器。点击右上角「添加」接入本地 stdio 或远程 HTTP/SSE 服务。
            </div>
          ) : (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
              {servers.map((srv) => {
                const status = mcpStatusMeta(srv);
                return (
                  <div
                    key={srv.name}
                    style={{
                      padding: '10px 12px',
                      borderRadius: 'var(--radius-sm)',
                      backgroundColor: 'var(--color-bg-container-secondary)',
                      border: '1px solid var(--color-border-secondary)',
                    }}
                  >
                    <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
                      <Cpu size={12} color="var(--color-primary)" />
                      <span style={{ fontSize: 12, fontWeight: 600 }}>{srv.name}</span>
                      {srv.type && srv.type !== 'stdio' && (
                        <span style={{ fontSize: 11, color: 'var(--color-primary)' }}>
                          {srv.type.toUpperCase()}
                        </span>
                      )}
                      <span
                        style={{
                          fontSize: 11,
                          padding: '0 6px',
                          borderRadius: 'var(--radius-full)',
                          color: status.color,
                          backgroundColor: status.bg,
                        }}
                      >
                        {status.label}
                      </span>
                      {srv.scope === 'workspace' && (
                        <span style={{ fontSize: 11, color: 'var(--color-text-tertiary)' }}>
                          项目 · {srv.projectName || srv.projectPath || '未指定'}
                        </span>
                      )}
                      <span style={{ flex: 1 }} />
                      <button
                        type="button"
                        className="ui-button ui-button--ghost"
                        style={{ padding: '2px 6px' }}
                        title="编辑"
                        onClick={() => {
                          setMcpEditing(srv);
                          setMcpDialogOpen(true);
                        }}
                      >
                        <Pencil size={12} />
                      </button>
                      <button
                        type="button"
                        className="ui-button ui-button--ghost"
                        style={{ padding: '2px 6px' }}
                        title="重连"
                        onClick={() => void handleReconnectMcp(srv.name)}
                      >
                        <RefreshCw size={12} />
                      </button>
                      <button
                        type="button"
                        className="ui-button ui-button--ghost"
                        style={{ padding: '2px 6px', color: 'var(--color-danger, #ef4444)' }}
                        title="删除"
                        onClick={() => void handleDeleteMcp(srv.name)}
                      >
                        <Trash2 size={12} />
                      </button>
                    </div>
                    <div
                      style={{
                        marginTop: 4,
                        fontFamily: 'var(--font-mono)',
                        fontSize: 11,
                        color: 'var(--color-text-secondary)',
                        wordBreak: 'break-all',
                      }}
                    >
                      {srv.type && srv.type !== 'stdio' ? srv.url : srv.command}
                      {srv.type && srv.type !== 'stdio'
                        ? ''
                        : srv.args && srv.args.length > 0
                          ? ` ${srv.args.join(' ')}`
                          : ''}
                    </div>
                    {srv.error && (
                      <div style={{ marginTop: 4, fontSize: 11, color: 'var(--color-danger, #ef4444)' }}>
                        {srv.error}
                      </div>
                    )}
                    {((srv.envKeys && srv.envKeys.length > 0) ||
                      (srv.headerKeys && srv.headerKeys.length > 0)) && (
                      <div style={{ marginTop: 4, display: 'flex', gap: 4, flexWrap: 'wrap' }}>
                        {[...(srv.envKeys || []), ...(srv.headerKeys || [])].map((k) => (
                          <span
                            key={k}
                            style={{
                              fontSize: 11,
                              padding: '1px 5px',
                              borderRadius: 'var(--radius-xs)',
                              backgroundColor: 'var(--color-bg-container)',
                              border: '1px solid var(--color-border-secondary)',
                              color: 'var(--color-text-tertiary)',
                              fontFamily: 'var(--font-mono)',
                            }}
                          >
                            {k}
                          </span>
                        ))}
                      </div>
                    )}
                    {srv.tools && srv.tools.length > 0 && (
                      <details style={{ marginTop: 6, fontSize: 11 }}>
                        <summary style={{ cursor: 'pointer', color: 'var(--color-text-secondary)' }}>
                          工具清单（{srv.tools.length}）
                        </summary>
                        <div
                          style={{
                            marginTop: 4,
                            display: 'flex',
                            flexDirection: 'column',
                            gap: 2,
                            fontFamily: 'var(--font-mono)',
                            color: 'var(--color-text-tertiary)',
                            wordBreak: 'break-all',
                          }}
                        >
                          {srv.tools.map((toolName) => (
                            <span key={toolName}>{toolName}</span>
                          ))}
                        </div>
                      </details>
                    )}
                  </div>
                );
              })}
            </div>
          )}
        </Section>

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

        {/* 浏览器通知（Web 端 P2 能力） */}
        <Section
          icon={<Bell size={14} />}
          hidden={detail !== 'notifications'}
          title="浏览器通知"
          desc={notifyPermission === 'granted' ? '任务完成或有待办时提醒' : '需要浏览器授权'}
        >
          <div style={{ ...hintStyle, padding: '4px 0 12px' }}>
            任务完成、失败，或别的会话在等你确认 / 回复 / 批准时，发送系统通知。
            与本机开关绑定，不影响其它设备。
          </div>

          {!webNotificationsSupported() ? (
            <div style={hintStyle}>
              当前浏览器不支持桌面通知（需要 HTTPS 或 localhost 环境）。
            </div>
          ) : notifyPermission === 'denied' ? (
            <div style={hintStyle}>
              通知权限已被拒绝。请在浏览器地址栏的站点设置里重新允许通知，再回到这里开启。
            </div>
          ) : (
            <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
              <label style={{ display: 'inline-flex', alignItems: 'center', gap: 8, fontSize: 12 }}>
                <input
                  type="checkbox"
                  checked={notifyEnabled && notifyPermission === 'granted'}
                  disabled={notifyPermission !== 'granted'}
                  onChange={async (e) => {
                    const next = e.target.checked;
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
                允许桌面通知
              </label>
              {notifyPermission !== 'granted' && (
                <button
                  onClick={async () => {
                    const granted = await requestWebNotificationPermission();
                    setNotifyPermission(granted);
                    if (granted === 'granted') {
                      setNotifyEnabled(true);
                      setWebNotificationEnabled(true);
                    }
                  }}
                  style={{
                    fontSize: 12,
                    padding: '4px 10px',
                    borderRadius: 'var(--radius-sm)',
                    border: '1px solid var(--color-border-secondary)',
                    color: 'var(--color-text-secondary)',
                  }}
                >
                  请求通知权限
                </button>
              )}
            </div>
          )}
        </Section>

        {/* 已装载技能 */}
        <Section
          icon={<Plug size={14} />}
          hidden={detail !== 'skills'}
          title="已装载技能"
          desc={`${skills.length} 个`}
          action={
            <button onClick={loadSkillsAndTools} title="刷新" style={iconBtnStyle}>
              <RefreshCw size={13} />
            </button>
          }
        >
          {skills.length === 0 ? (
            <div style={hintStyle}>
              工作区与用户目录下还没有可用技能（`.agents/skills`、`.cofellow/skills`）。
            </div>
          ) : (
            <div
              style={{
                display: 'grid',
                gridTemplateColumns: 'repeat(auto-fill, minmax(260px, 1fr))',
                gap: 10,
              }}
            >
              {skills.map((sk) => (
                <div
                  key={sk.name}
                  onClick={() => openSkill(sk)}
                  style={{
                    padding: '11px 13px',
                    borderRadius: 'var(--radius-sm)',
                    backgroundColor: 'var(--color-bg-container-secondary)',
                    border: '1px solid var(--color-border-secondary)',
                    cursor: 'pointer',
                  }}
                >
                  <div
                    style={{
                      display: 'flex',
                      alignItems: 'center',
                      gap: 6,
                      marginBottom: 4,
                    }}
                  >
                    <span style={{ fontSize: 12, fontWeight: 600, fontFamily: 'var(--font-mono)' }}>
                      {sk.name}
                    </span>
                    {skillSourceLabel(sk.source) && (
                      <span
                        style={{
                          fontSize: 10,
                          padding: '0 5px',
                          borderRadius: 'var(--radius-full)',
                          color: 'var(--color-text-tertiary)',
                          backgroundColor: 'var(--color-bg-container)',
                        }}
                      >
                        {skillSourceLabel(sk.source)}
                      </span>
                    )}
                  </div>
                  <div
                    style={{
                      fontSize: 12,
                      color: 'var(--color-text-secondary)',
                      lineHeight: 1.5,
                      display: '-webkit-box',
                      WebkitLineClamp: 2,
                      WebkitBoxOrient: 'vertical',
                      overflow: 'hidden',
                    }}
                  >
                    {sk.description || '无描述'}
                  </div>
                  <div style={{ marginTop: 8, display: 'flex', alignItems: 'center', gap: 8 }}>
                    {sk.enabled === false && (
                      <span
                        style={{
                          fontSize: 10,
                          padding: '0 5px',
                          borderRadius: 'var(--radius-full)',
                          color: 'var(--color-text-tertiary)',
                          backgroundColor: 'var(--color-bg-container)',
                        }}
                      >
                        已停用
                      </span>
                    )}
                    {sk.pluginName ? (
                      <span style={{ fontSize: 11, color: 'var(--color-text-tertiary)' }}>
                        随插件 {skillPluginLabel(sk.pluginName)} 启停
                      </span>
                    ) : (
                      <>
                        <button
                          type="button"
                          className="ui-button ui-button--ghost"
                          style={{ padding: '2px 8px', fontSize: 11 }}
                          onClick={(event) => {
                            event.stopPropagation();
                            void handleToggleSkill(sk, sk.enabled === false);
                          }}
                        >
                          {sk.enabled === false ? '启用' : '停用'}
                        </button>
                        <button
                          type="button"
                          className="ui-button ui-button--ghost"
                          style={{ padding: '2px 8px', fontSize: 11, color: 'var(--color-danger, #ef4444)' }}
                          title="删除技能"
                          onClick={(event) => {
                            event.stopPropagation();
                            void handleDeleteSkill(sk);
                          }}
                        >
                          <Trash2 size={11} /> 删除
                        </button>
                      </>
                    )}
                  </div>
                </div>
              ))}
            </div>
          )}
        </Section>
      </div>

      {/* 技能详情抽屉 */}
      {(skillDetail || skillLoading || skillError) && (
        <div
          onClick={() => {
            setSkillDetail(null);
            setSkillError(null);
          }}
          style={{
            position: 'fixed',
            inset: 0,
            backgroundColor: 'rgba(2, 6, 23, 0.45)',
            zIndex: 150,
            display: 'flex',
            justifyContent: 'flex-end',
          }}
        >
          <div
            onClick={(e) => e.stopPropagation()}
            style={{
              width: 'min(600px, 100%)',
              height: '100%',
              backgroundColor: 'var(--color-bg-container)',
              borderLeft: '1px solid var(--color-border-secondary)',
              boxShadow: 'var(--shadow-lg)',
              display: 'flex',
              flexDirection: 'column',
            }}
          >
            <div
              style={{
                padding: '16px 18px',
                borderBottom: '1px solid var(--color-border-secondary)',
                display: 'flex',
                alignItems: 'flex-start',
                justifyContent: 'space-between',
                gap: 12,
              }}
            >
              <div style={{ minWidth: 0 }}>
                <div
                  style={{
                    fontSize: 14,
                    fontWeight: 600,
                    fontFamily: 'var(--font-mono)',
                    marginBottom: 4,
                  }}
                >
                  {skillDetail?.name || '技能详情'}
                </div>
                <div style={{ fontSize: 11, color: 'var(--color-text-tertiary)' }}>
                  {skillDetail?.path || ''}
                </div>
                {skillDetail?.source && skillSourceLabel(skillDetail.source) && (
                  <div style={{ marginTop: 2, fontSize: 11, color: 'var(--color-text-tertiary)' }}>
                    来源：{skillSourceLabel(skillDetail.source)}
                    {' · '}
                    {skillDetail.enabled === false ? '已停用' : '已启用'}
                  </div>
                )}
              </div>
              <button
                onClick={() => {
                  setSkillDetail(null);
                  setSkillError(null);
                }}
                style={iconBtnStyle}
                title="关闭"
              >
                <X size={14} />
              </button>
            </div>

            <div style={{ flex: 1, overflowY: 'auto', padding: '16px 18px 32px 18px' }}>
              {skillLoading && (
                <div style={{ ...hintStyle, textAlign: 'center' }}>
                  <Loader2 size={16} className="animate-spin" />
                  <div style={{ marginTop: 6 }}>正在读取 SKILL.md...</div>
                </div>
              )}
              {skillError && (
                <div style={{ fontSize: 12, color: 'var(--color-error)' }}>{skillError}</div>
              )}
              {skillDetail && (
                <>
                  <div
                    style={{
                      fontSize: 12,
                      color: 'var(--color-text-secondary)',
                      padding: '10px 12px',
                      borderRadius: 'var(--radius-sm)',
                      backgroundColor: 'var(--color-bg-container-secondary)',
                      marginBottom: 14,
                      lineHeight: 1.55,
                    }}
                  >
                    {skillDetail.description || '无描述'}
                  </div>
                  <MarkdownView content={skillDetail.content || ''} />
                </>
              )}
            </div>
          </div>
        </div>
      )}
    </div>
  );
};

/** ModelDefaultSection 读写全局默认模型（影响新建会话，不改已有会话）。 */
const ModelDefaultSection: React.FC = () => {
  const modelsData = useAppStore((s) => s.modelsData);
  const loadModels = useAppStore((s) => s.loadModels);
  const [saving, setSaving] = useState(false);
  const options = (modelsData?.providers ?? []).flatMap((provider) =>
    provider.models.map((model) => ({
      key: `${provider.id}/${model.id}`,
      label: `${provider.name} · ${model.name}`,
    }))
  );
  const current = modelsData?.selection
    ? `${modelsData.selection.providerId}/${modelsData.selection.modelId}`
    : '';
  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
      <select
        disabled={saving || options.length === 0}
        onChange={async (event) => {
          const [providerId, modelId] = event.target.value.split('/');
          if (!providerId || !modelId) return;
          setSaving(true);
          try {
            await api.switchGlobalModel({ providerId, modelId });
            await loadModels();
            toast('已更新默认模型', 'default');
          } catch (cause) {
            toast(cause instanceof Error ? cause.message : String(cause), 'error');
          } finally {
            setSaving(false);
          }
        }}
        style={{
          height: 32,
          padding: '0 10px',
          borderRadius: 'var(--radius-sm)',
          border: '1px solid var(--color-border-secondary)',
          background: 'var(--color-bg-container)',
          color: 'var(--color-text)',
          fontSize: 13,
        }}
        value={current}
      >
        {options.length === 0 && <option value="">未加载到模型</option>}
        {options.map((option) => (
          <option key={option.key} value={option.key}>
            {option.label}
          </option>
        ))}
      </select>
      <span style={{ fontSize: 12, color: 'var(--color-text-tertiary)' }}>
        影响新建会话；已有会话在输入框里单独选择模型与思考档位。
      </span>
    </div>
  );
};

const Section: React.FC<{
  icon: React.ReactNode;
  title: string;
  desc?: string;
  action?: React.ReactNode;
  children: React.ReactNode;
  /** 设置子页：只渲染当前选中的 Section，其余保持挂载但不显示。 */
  hidden?: boolean;
}> = ({ icon, title, desc, action, children, hidden }) => {
  if (hidden) return null;
  return (
  <div
    style={{
      padding: '16px 18px',
      borderRadius: 'var(--radius-md)',
      backgroundColor: 'var(--color-bg-container)',
      border: '1px solid var(--color-border-secondary)',
      boxShadow: 'none',
      marginBottom: 16,
    }}
  >
    <div
      style={{
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'space-between',
        gap: 12,
        marginBottom: 12,
      }}
    >
      <div style={{ display: 'flex', alignItems: 'center', gap: 8, minWidth: 0 }}>
        <span style={{ color: 'var(--color-primary)', display: 'inline-flex' }}>{icon}</span>
        <span style={{ fontSize: 14, fontWeight: 600 }}>{title}</span>
        {desc && (
          <span
            style={{
              fontSize: 11,
              color: 'var(--color-text-tertiary)',
              whiteSpace: 'nowrap',
              overflow: 'hidden',
              textOverflow: 'ellipsis',
            }}
          >
            · {desc}
          </span>
        )}
      </div>
      {action}
    </div>
    {children}
  </div>
  );
};

const iconBtnStyle: React.CSSProperties = {
  width: 28,
  height: 28,
  borderRadius: 'var(--radius-sm)',
  border: '1px solid var(--color-border-secondary)',
  color: 'var(--color-text-secondary)',
  display: 'inline-flex',
  alignItems: 'center',
  justifyContent: 'center',
};

const hintStyle: React.CSSProperties = {
  padding: '18px 0',
  fontSize: 12,
  color: 'var(--color-text-tertiary)',
  lineHeight: 1.6,
};