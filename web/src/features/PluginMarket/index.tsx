import { useEffect, useMemo, useState } from 'react';
import {
  Activity,
  AlertCircle,
  CheckCircle2,
  ChevronRight,
  Download,
  Loader2,
  Package,
  Power,
  RefreshCw,
  Search,
  Sparkles,
  Store,
  Terminal,
  Trash2,
  Wrench,
  X,
} from 'lucide-react';
import { api } from '../../services/api';
import {
  PluginDiagnosticItem,
  PluginMarketplaceItem,
} from '../../types';
import { toast } from '../../ui/primitives';
import './plugin-market.css';

export function PluginMarketView() {
  const [plugins, setPlugins] = useState<PluginMarketplaceItem[]>([]);
  const [loading, setLoading] = useState<boolean>(true);
  const [refreshing, setRefreshing] = useState<boolean>(false);
  const [operatingId, setOperatingId] = useState<string | null>(null);

  const [query, setQuery] = useState<string>('');
  const [activeTab, setActiveTab] = useState<string>('all'); // 'all' | 'installed' | 'official' | 'claude' | 'skills' | 'mcp'

  const [selectedPlugin, setSelectedPlugin] = useState<PluginMarketplaceItem | null>(null);
  const [diagnostics, setDiagnostics] = useState<PluginDiagnosticItem[] | null>(null);
  const [diagnosticsLoading, setDiagnosticsLoading] = useState<boolean>(false);

  const loadMarketplaces = async () => {
    setLoading(true);
    try {
      const data = await api.getPluginMarketplaces();
      setPlugins(data.plugins || []);
    } catch (err: any) {
      toast(err.message || '加载插件市场失败', 'error');
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    loadMarketplaces();
  }, []);

  const handleRefresh = async () => {
    if (refreshing) return;
    setRefreshing(true);
    try {
      const res = await api.refreshPluginMarketplaces();
      toast(`已从远端刷新 ${res.refreshed} 个插件源`, 'success');
      await loadMarketplaces();
    } catch (err: any) {
      toast(err.message || '刷新源失败', 'error');
    } finally {
      setRefreshing(false);
    }
  };

  const handleInstall = async (item: PluginMarketplaceItem) => {
    setOperatingId(item.id);
    try {
      await api.installPlugin({
        id: item.id,
        name: item.name,
        marketplace: item.marketplace,
      });
      toast(`插件「${item.displayName || item.name}」安装成功并已生效`, 'success');
      // 更新本地状态
      setPlugins((prev) =>
        prev.map((p) =>
          p.id === item.id ? { ...p, installed: true, enabled: true } : p
        )
      );
      if (selectedPlugin?.id === item.id) {
        setSelectedPlugin((p) => (p ? { ...p, installed: true, enabled: true } : null));
      }
    } catch (err: any) {
      toast(err.message || '安装插件失败', 'error');
    } finally {
      setOperatingId(null);
    }
  };

  const handleToggle = async (item: PluginMarketplaceItem) => {
    setOperatingId(item.id);
    try {
      const res = await api.togglePlugin(item.id);
      const nextEnabled = res.enabled;
      toast(nextEnabled ? `已启用「${item.displayName}」` : `已停用「${item.displayName}」`, 'default');
      setPlugins((prev) =>
        prev.map((p) => (p.id === item.id ? { ...p, enabled: nextEnabled } : p))
      );
      if (selectedPlugin?.id === item.id) {
        setSelectedPlugin((p) => (p ? { ...p, enabled: nextEnabled } : null));
      }
    } catch (err: any) {
      toast(err.message || '切换启停状态失败', 'error');
    } finally {
      setOperatingId(null);
    }
  };

  const handleDelete = async (item: PluginMarketplaceItem) => {
    if (item.builtin) {
      toast('内置核心插件受保护，不可卸载', 'default');
      return;
    }
    if (!confirm(`确定卸载插件「${item.displayName || item.name}」吗？`)) {
      return;
    }
    setOperatingId(item.id);
    try {
      await api.deletePlugin(item.id);
      toast(`已卸载插件「${item.displayName}」`, 'success');
      setPlugins((prev) =>
        prev.map((p) =>
          p.id === item.id ? { ...p, installed: false, enabled: false } : p
        )
      );
      if (selectedPlugin?.id === item.id) {
        setSelectedPlugin((p) =>
          p ? { ...p, installed: false, enabled: false } : null
        );
      }
    } catch (err: any) {
      toast(err.message || '卸载插件失败', 'error');
    } finally {
      setOperatingId(null);
    }
  };

  const handleOpenDiagnostics = async () => {
    setDiagnosticsLoading(true);
    try {
      const res = await api.getPluginDiagnostics();
      setDiagnostics(res.diagnostics || []);
    } catch (err: any) {
      toast(err.message || '获取运行诊断失败', 'error');
    } finally {
      setDiagnosticsLoading(false);
    }
  };

  // 过滤逻辑
  const filteredPlugins = useMemo(() => {
    const q = query.trim().toLowerCase();
    return plugins.filter((p) => {
      // 关键字搜索
      if (q) {
        const matchName = (p.displayName || p.name).toLowerCase().includes(q);
        const matchDesc = (p.description || '').toLowerCase().includes(q);
        const matchTags = (p.tags || []).some((t) => t.toLowerCase().includes(q));
        if (!matchName && !matchDesc && !matchTags) return false;
      }

      // Tab 分类过滤
      if (activeTab === 'installed') {
        return p.installed;
      }
      if (activeTab === 'official') {
        return p.marketplace.includes('official') || p.marketplace.includes('zcode');
      }
      if (activeTab === 'claude') {
        return p.marketplace.includes('claude');
      }
      if (activeTab === 'skills') {
        return (p.componentTypes || []).includes('skills') || (p.tags || []).includes('skills');
      }
      if (activeTab === 'mcp') {
        return (p.componentTypes || []).includes('mcp') || (p.tags || []).includes('mcp');
      }
      return true;
    });
  }, [plugins, query, activeTab]);

  const installedCount = useMemo(() => plugins.filter((p) => p.installed).length, [plugins]);

  return (
    <div className="page-view">
      <header className="page-header">
        <div>
          <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
            <h1 className="page-title">插件市场</h1>
            <span className="ui-tag" style={{ fontSize: 11, background: 'var(--color-primary-bg)', color: 'var(--color-primary)' }}>
              收录 {plugins.length} 款生态插件
            </span>
          </div>
          <p className="page-subtitle">
            高保真兼容 ZCode 原生与 Claude Code 生态插件，免 Git 静态安装与 MCP/Skills 投影
          </p>
        </div>

        <div style={{ display: 'flex', gap: 8 }}>
          <button
            type="button"
            className="ui-button ui-button--ghost"
            onClick={handleOpenDiagnostics}
            title="查看插件投影器运行与报错诊断"
          >
            {diagnosticsLoading ? <Loader2 size={14} className="spin" /> : <Activity size={14} />}
            运行诊断
          </button>
          <button
            type="button"
            className="ui-button ui-button--ghost"
            onClick={handleRefresh}
            disabled={refreshing}
            title="拉取最新市场目录并重构索引"
          >
            <RefreshCw size={14} className={refreshing ? 'spin' : undefined} />
            刷新目录
          </button>
        </div>
      </header>

      <div className="page-content">
        {/* 工具栏 */}
        <div className="plugin-market-toolbar">
          <div className="plugin-market-search-wrap">
            <Search className="plugin-market-search-icon" size={15} />
            <input
              type="text"
              className="plugin-market-search-input"
              placeholder="搜索插件名称、描述或标签…"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
            />
            {query && (
              <button
                type="button"
                onClick={() => setQuery('')}
                style={{
                  position: 'absolute',
                  right: 10,
                  top: '50%',
                  transform: 'translateY(-50%)',
                  background: 'transparent',
                  border: 'none',
                  cursor: 'pointer',
                  color: 'var(--color-text-tertiary)',
                }}
              >
                <X size={14} />
              </button>
            )}
          </div>

          <div className="plugin-market-filters">
            <button
              type="button"
              className="plugin-tab-chip"
              data-active={activeTab === 'all'}
              onClick={() => setActiveTab('all')}
            >
              全部 ({plugins.length})
            </button>
            <button
              type="button"
              className="plugin-tab-chip"
              data-active={activeTab === 'installed'}
              onClick={() => setActiveTab('installed')}
            >
              已安装 ({installedCount})
            </button>
            <button
              type="button"
              className="plugin-tab-chip"
              data-active={activeTab === 'official'}
              onClick={() => setActiveTab('official')}
            >
              ZCode 官方
            </button>
            <button
              type="button"
              className="plugin-tab-chip"
              data-active={activeTab === 'claude'}
              onClick={() => setActiveTab('claude')}
            >
              Claude 官方
            </button>
            <button
              type="button"
              className="plugin-tab-chip"
              data-active={activeTab === 'skills'}
              onClick={() => setActiveTab('skills')}
            >
              Skills 技能
            </button>
            <button
              type="button"
              className="plugin-tab-chip"
              data-active={activeTab === 'mcp'}
              onClick={() => setActiveTab('mcp')}
            >
              MCP 服务
            </button>
          </div>
        </div>

        {/* 内容网格 */}
        {loading ? (
          <div style={{ display: 'flex', justifyContent: 'center', padding: '60px 0' }}>
            <Loader2 size={24} className="spin" style={{ color: 'var(--color-primary)' }} />
          </div>
        ) : filteredPlugins.length === 0 ? (
          <div className="page-empty" style={{ padding: '60px 0' }}>
            <Package size={32} strokeWidth={1.5} style={{ opacity: 0.5 }} />
            <p style={{ marginTop: 8, color: 'var(--color-text-secondary)', fontSize: 13 }}>
              没有找到匹配的插件
            </p>
          </div>
        ) : (
          <div className="plugin-grid">
            {filteredPlugins.map((plugin) => {
              const isOperating = operatingId === plugin.id;
              const sourceLabel = plugin.marketplace.includes('claude')
                ? 'Claude 官方'
                : 'ZCode 官方';

              return (
                <div key={plugin.id} className="plugin-card">
                  <div>
                    <div className="plugin-card-header">
                      <div className="plugin-card-icon">
                        {plugin.icon ? (
                          <img src={plugin.icon} alt={plugin.name} />
                        ) : (
                          <Store size={20} strokeWidth={1.6} />
                        )}
                      </div>
                      <div className="plugin-card-titles">
                        <div className="plugin-card-name-row">
                          <span
                            className="plugin-card-name"
                            title={plugin.displayName || plugin.name}
                            style={{ cursor: 'pointer' }}
                            onClick={() => setSelectedPlugin(plugin)}
                          >
                            {plugin.displayName || plugin.name}
                          </span>
                          {plugin.version && (
                            <span className="plugin-card-version">v{plugin.version}</span>
                          )}
                        </div>
                        <div className="plugin-card-source">
                          {sourceLabel} · {plugin.name}
                        </div>
                      </div>
                    </div>

                    <div
                      className="plugin-card-desc"
                      title={plugin.description}
                      onClick={() => setSelectedPlugin(plugin)}
                      style={{ cursor: 'pointer' }}
                    >
                      {plugin.description || '该插件暂无详细描述信息。'}
                    </div>

                    <div className="plugin-card-tags">
                      {(plugin.componentTypes || []).map((ct) => (
                        <span
                          key={ct}
                          className="plugin-component-badge"
                          data-type={ct}
                        >
                          {ct}
                        </span>
                      ))}
                      {(plugin.tags || []).slice(0, 3).map((tag) => (
                        <span key={tag} className="plugin-component-badge">
                          #{tag}
                        </span>
                      ))}
                    </div>
                  </div>

                  <div className="plugin-card-actions">
                    <button
                      type="button"
                      className="ui-button ui-button--ghost"
                      style={{ padding: '3px 8px', fontSize: 12 }}
                      onClick={() => setSelectedPlugin(plugin)}
                    >
                      详情 <ChevronRight size={12} />
                    </button>

                    {plugin.installed ? (
                      <div className="plugin-status-group">
                        <button
                          type="button"
                          className="plugin-toggle-btn"
                          data-enabled={plugin.enabled}
                          onClick={() => handleToggle(plugin)}
                          disabled={isOperating}
                          title={plugin.enabled ? '已启用，点击停用' : '已停用，点击启用'}
                        >
                          {isOperating ? (
                            <Loader2 size={12} className="spin" />
                          ) : (
                            <Power size={12} />
                          )}
                          <span>{plugin.enabled ? '已启用' : '已停用'}</span>
                        </button>
                        {!plugin.builtin && (
                          <button
                            type="button"
                            className="plugin-uninstall-btn"
                            title="卸载该插件"
                            disabled={isOperating}
                            onClick={() => handleDelete(plugin)}
                          >
                            <Trash2 size={13} />
                          </button>
                        )}
                      </div>
                    ) : (
                      <button
                        type="button"
                        className="plugin-install-btn"
                        disabled={isOperating}
                        onClick={() => handleInstall(plugin)}
                      >
                        {isOperating ? (
                          <>
                            <Loader2 size={13} className="spin" />
                            安装中…
                          </>
                        ) : (
                          <>
                            <Download size={13} />
                            安装
                          </>
                        )}
                      </button>
                    )}
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </div>

      {/* 插件详情抽屉 */}
      {selectedPlugin && (
        <div
          className="plugin-drawer-backdrop"
          onClick={() => setSelectedPlugin(null)}
        >
          <div className="plugin-drawer" onClick={(e) => e.stopPropagation()}>
            <div className="plugin-drawer-header">
              <div style={{ display: 'flex', alignItems: 'center', gap: 10 }}>
                <Package size={18} strokeWidth={1.8} />
                <h3 style={{ fontSize: 15, fontWeight: 600, margin: 0 }}>
                  {selectedPlugin.displayName || selectedPlugin.name}
                </h3>
              </div>
              <button
                type="button"
                className="ui-button ui-button--ghost"
                style={{ padding: 4 }}
                onClick={() => setSelectedPlugin(null)}
              >
                <X size={16} />
              </button>
            </div>

            <div className="plugin-drawer-body">
              <div style={{ display: 'flex', alignItems: 'center', gap: 12, marginBottom: 16 }}>
                <div className="plugin-card-icon" style={{ width: 48, height: 48 }}>
                  <Store size={24} />
                </div>
                <div>
                  <div style={{ fontSize: 15, fontWeight: 600 }}>
                    {selectedPlugin.displayName || selectedPlugin.name}
                  </div>
                  <div style={{ fontSize: 12, color: 'var(--color-text-secondary)', marginTop: 2 }}>
                    标识符: <code>{selectedPlugin.name}</code> · 市场源: <code>{selectedPlugin.marketplace}</code>
                  </div>
                </div>
              </div>

              <div style={{ marginBottom: 20 }}>
                <h4 style={{ fontSize: 13, fontWeight: 600, marginBottom: 6 }}>插件描述</h4>
                <p style={{ fontSize: 13, lineHeight: 1.6, color: 'var(--color-text-secondary)' }}>
                  {selectedPlugin.description || '暂无描述信息'}
                </p>
              </div>

              <div style={{ marginBottom: 20 }}>
                <h4 style={{ fontSize: 13, fontWeight: 600, marginBottom: 8 }}>组件类型与能力投影</h4>
                <div style={{ display: 'flex', flexWrap: 'wrap', gap: 8 }}>
                  {(selectedPlugin.componentTypes || ['skills']).map((ct) => (
                    <div
                      key={ct}
                      style={{
                        padding: '6px 12px',
                        borderRadius: 'var(--radius-md)',
                        background: 'var(--color-bg-elevated)',
                        border: '1px solid var(--color-border)',
                        display: 'flex',
                        alignItems: 'center',
                        gap: 6,
                        fontSize: 12,
                      }}
                    >
                      {ct === 'skills' && <Sparkles size={14} style={{ color: '#10b981' }} />}
                      {ct === 'mcp' && <Wrench size={14} style={{ color: '#3b82f6' }} />}
                      {ct === 'commands' && <Terminal size={14} style={{ color: '#f59e0b' }} />}
                      <span>{ct}</span>
                    </div>
                  ))}
                </div>
              </div>

              {selectedPlugin.installed && (
                <div style={{ marginBottom: 20 }}>
                  <h4 style={{ fontSize: 13, fontWeight: 600, marginBottom: 6 }}>安装状态</h4>
                  <div
                    style={{
                      padding: 12,
                      borderRadius: 'var(--radius-md)',
                      background: 'var(--color-bg-elevated)',
                      border: '1px solid var(--color-border)',
                      fontSize: 12,
                      lineHeight: 1.6,
                    }}
                  >
                    <div>状态：{selectedPlugin.enabled ? '🟢 正在运行生效' : '⚪ 已停用'}</div>
                    {selectedPlugin.installPath && (
                      <div style={{ marginTop: 4, wordBreak: 'break-all' }}>
                        本地存储路径：<code>{selectedPlugin.installPath}</code>
                      </div>
                    )}
                  </div>
                </div>
              )}

              <div style={{ marginTop: 32, display: 'flex', gap: 10 }}>
                {selectedPlugin.installed ? (
                  <>
                    <button
                      type="button"
                      className="ui-button ui-button--primary"
                      onClick={() => handleToggle(selectedPlugin)}
                    >
                      <Power size={14} />
                      {selectedPlugin.enabled ? '停用插件' : '启用插件'}
                    </button>
                    {!selectedPlugin.builtin && (
                      <button
                        type="button"
                        className="ui-button ui-button--ghost"
                        style={{ color: 'var(--color-danger, #ef4444)' }}
                        onClick={() => handleDelete(selectedPlugin)}
                      >
                        <Trash2 size={14} />
                        卸载插件
                      </button>
                    )}
                  </>
                ) : (
                  <button
                    type="button"
                    className="ui-button ui-button--primary"
                    onClick={() => handleInstall(selectedPlugin)}
                  >
                    <Download size={14} />
                    立即安装该插件
                  </button>
                )}
              </div>
            </div>
          </div>
        </div>
      )}

      {/* 诊断弹窗 */}
      {diagnostics && (
        <div
          className="plugin-drawer-backdrop"
          onClick={() => setDiagnostics(null)}
        >
          <div
            className="plugin-drawer"
            style={{ maxWidth: 600 }}
            onClick={(e) => e.stopPropagation()}
          >
            <div className="plugin-drawer-header">
              <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                <Activity size={18} />
                <h3 style={{ fontSize: 15, fontWeight: 600, margin: 0 }}>
                  插件运行诊断报告
                </h3>
              </div>
              <button
                type="button"
                className="ui-button ui-button--ghost"
                style={{ padding: 4 }}
                onClick={() => setDiagnostics(null)}
              >
                <X size={16} />
              </button>
            </div>
            <div className="plugin-drawer-body">
              {diagnostics.length === 0 ? (
                <div style={{ textAlign: 'center', padding: '40px 0', color: 'var(--color-text-secondary)' }}>
                  <CheckCircle2 size={32} style={{ color: 'var(--color-success)', marginBottom: 8 }} />
                  <div>所有插件状态良好，未发现运行或投影异常</div>
                </div>
              ) : (
                <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
                  {diagnostics.map((diag, index) => (
                    <div
                      key={index}
                      style={{
                        padding: 12,
                        borderRadius: 'var(--radius-md)',
                        border: '1px solid var(--color-border)',
                        background: 'var(--color-bg-elevated)',
                        fontSize: 13,
                      }}
                    >
                      <div style={{ display: 'flex', alignItems: 'center', gap: 8, fontWeight: 600, marginBottom: 4 }}>
                        {diag.status === 'ok' && <CheckCircle2 size={15} style={{ color: 'var(--color-success)' }} />}
                        {diag.status === 'warning' && <AlertCircle size={15} style={{ color: 'var(--color-warning)' }} />}
                        {diag.status === 'error' && <AlertCircle size={15} style={{ color: 'var(--color-danger)' }} />}
                        <span>{diag.name}</span>
                      </div>
                      <div style={{ color: 'var(--color-text-secondary)' }}>{diag.message}</div>
                      {diag.detail && (
                        <pre style={{ marginTop: 6, padding: 8, background: 'var(--color-bg-layout)', borderRadius: 4, fontSize: 11, overflowX: 'auto' }}>
                          {diag.detail}
                        </pre>
                      )}
                    </div>
                  ))}
                </div>
              )}
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
