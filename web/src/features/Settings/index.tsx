import React, { useEffect, useMemo, useState } from 'react';
import {
  Check,
  Cpu,
  Loader2,
  Plug,
  RefreshCw,
  Save,
  ScrollText,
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

export const SettingsView: React.FC = () => {
  const skills = useAppStore((s) => s.skills);
  const loadSkillsAndTools = useAppStore((s) => s.loadSkillsAndTools);

  const [instructions, setInstructions] = useState<UserInstructions | null>(null);
  const [draft, setDraft] = useState<string>('');
  const [loadingInstructions, setLoadingInstructions] = useState<boolean>(true);
  const [saving, setSaving] = useState<boolean>(false);
  const [savedAt, setSavedAt] = useState<boolean>(false);
  const [instructionsError, setInstructionsError] = useState<string | null>(null);

  const [servers, setServers] = useState<MCPServerView[]>([]);
  const [loadingServers, setLoadingServers] = useState<boolean>(true);

  const [skillDetail, setSkillDetail] = useState<SkillDetail | null>(null);
  const [skillLoading, setSkillLoading] = useState<boolean>(false);
  const [skillError, setSkillError] = useState<string | null>(null);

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
        <div
          style={{
            width: 32,
            height: 32,
            borderRadius: 'var(--radius-sm)',
            backgroundColor: 'var(--color-fill-tertiary)',
            color: 'var(--color-text-secondary)',
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center',
          }}
        >
          <ScrollText size={17} />
        </div>
        <div>
          <div style={{ fontSize: 20, fontWeight: 600 }}>设置</div>
          <div style={{ fontSize: 12, color: 'var(--color-text-tertiary)' }}>
            个性化指令、MCP 服务器与已装载技能
          </div>
        </div>
      </div>

      <div style={{ maxWidth: 1000, margin: '0 auto', padding: '22px 28px 48px 28px' }}>
        {/* 个性化指令 */}
        <Section
          icon={<ScrollText size={14} />}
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
          title="MCP 服务器"
          desc={`${servers.length} 个已配置`}
          action={
            <button onClick={loadServers} disabled={loadingServers} title="刷新" style={iconBtnStyle}>
              <RefreshCw size={13} className={loadingServers ? 'animate-spin' : ''} />
            </button>
          }
        >
          {loadingServers && servers.length === 0 ? (
            <div style={hintStyle}>正在读取 MCP 配置...</div>
          ) : servers.length === 0 ? (
            <div style={hintStyle}>
              尚未配置 MCP 服务器。配置后可在此查看命令、参数与环境变量键名（值不会返回）。
            </div>
          ) : (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
              {servers.map((srv) => (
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
                    {srv.disabled && (
                      <span
                        style={{
                          fontSize: 11,
                          padding: '0 6px',
                          borderRadius: 'var(--radius-full)',
                          color: 'var(--color-warning)',
                          backgroundColor: 'var(--color-warning-bg)',
                        }}
                      >
                        已禁用
                      </span>
                    )}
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
                    {srv.command}
                    {srv.args && srv.args.length > 0 ? ` ${srv.args.join(' ')}` : ''}
                  </div>
                  {srv.envKeys && srv.envKeys.length > 0 && (
                    <div
                      style={{
                        marginTop: 4,
                        display: 'flex',
                        gap: 4,
                        flexWrap: 'wrap',
                      }}
                    >
                      {srv.envKeys.map((k) => (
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
                </div>
              ))}
            </div>
          )}
        </Section>

        {/* 已装载技能 */}
        <Section
          icon={<Plug size={14} />}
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
                      fontSize: 12,
                      fontWeight: 600,
                      fontFamily: 'var(--font-mono)',
                      marginBottom: 4,
                    }}
                  >
                    {sk.name}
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

const Section: React.FC<{
  icon: React.ReactNode;
  title: string;
  desc?: string;
  action?: React.ReactNode;
  children: React.ReactNode;
}> = ({ icon, title, desc, action, children }) => (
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