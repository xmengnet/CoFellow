import { useEffect, useState } from 'react';
import { ArrowLeft, Menu } from 'lucide-react';
import { Sidebar } from './features/Sidebar';
import { ChatView } from './features/Conversation/ChatView';
import { UsageView } from './features/Usage';
import { AutomationsView } from './features/Automations';
import { MemoryView } from './features/Memory';
import { KnowledgeView } from './features/Knowledge';
import { ArchivesView } from './features/Archives';
import { SettingsView } from './features/Settings';
import { PluginMarketView } from './features/PluginMarket';
import { useAppStore } from './store/useAppStore';
import { IconButton, ToastHost } from './ui/primitives';
import { useIsMobile } from './lib/useMediaQuery';
import { useMobilePage } from './lib/useMobilePage';
import { ConnectionBanner } from './features/Connection/ConnectionBanner';
// 手机适配层必须最后导入：它覆盖 ui.css 与各 feature 的样式，
// 而 import 顺序决定了层叠顺序（同优先级时后者胜）。
import './ui/mobile.css';

/** 各视图的标题，手机端返回栏上显示。 */
const VIEW_TITLES: Record<string, string> = {
  chat: 'CoFellow',
  usage: '使用统计',
  automations: '自动化',
  memory: '长期记忆',
  knowledge: '知识库',
  archives: '归档任务',
  settings: '设置',
  plugins: '插件市场',
};

export const App: React.FC = () => {
  const init = useAppStore((s) => s.init);
  const startNotableEvents = useAppStore((s) => s.startNotableEvents);
  const stopNotableEvents = useAppStore((s) => s.stopNotableEvents);
  const recoverSession = useAppStore((s) => s.recoverSession);
  const connection = useAppStore((s) => s.connection);
  const activeView = useAppStore((s) => s.activeView);
  const setActiveView = useAppStore((s) => s.setActiveView);
  const [sidebarOpen, setSidebarOpen] = useState(false);

  const isMobile = useIsMobile();
  // 手机端两页壳：列表页（home）/ 内容页（content）。页面身份进 history，
  // 系统返回键因此可以从内容页回到列表页，而不是直接退出 App。
  const { page, openContent, backToHome } = useMobilePage(isMobile);

  // 设置子页：以手机端为准后，这些页面只从「设置」进入；返回应回设置而不是任务列表。
  const SETTINGS_SUBVIEWS = new Set(['usage', 'automations', 'memory', 'knowledge', 'archives', 'plugins']);
  const isSettingsSubview = SETTINGS_SUBVIEWS.has(activeView);
  const backFromView = () => {
    if (activeView === 'settings' || activeView === 'chat') {
      backToHome();
      return;
    }
    setActiveView('settings');
  };

  useEffect(() => {
    void init();
  }, [init]);

  // 跨会话关注流：浏览器通知的事实来源。
  // 独立于 init：它不随会话切换重建（通知要覆盖所有会话，包括后台跑完的）。
  useEffect(() => {
    startNotableEvents();
    return () => stopNotableEvents();
  }, [startNotableEvents, stopNotableEvents]);

  // 从内容页切回桌面宽度时，抽屉状态要清掉：
  // 否则缩回手机宽度会突然弹出一个抽屉。
  useEffect(() => {
    if (!isMobile) setSidebarOpen(false);
  }, [isMobile]);

  // 生命周期恢复：手机切后台再回来时，SSE 已被系统杀掉且不会自己恢复。
  //
  // 三处必须一起听，缺一个就会在某些真实路径上失效：
  //   - visibilitychange：切 App / 锁屏 / 切标签页（手机主路径）
  //   - pageshow：从 bfcache 恢复（浏览器后退回到本页时整个 JS 状态是旧的）
  //   - online：飞行模式开关、地铁里断网后恢复
  //
  // 用 resume 节流合并「同时发生的多个事件」：从后台回来时 visibilitychange
  // 与 focus 常一起触发，不合并就会连发两次快照请求。
  useEffect(() => {
    let timer: number | null = null;
    const resume = () => {
      // 只在页面真正可见时才恢复：切到后台的那次事件不该发请求。
      if (document.visibilityState !== 'visible') return;
      if (timer !== null) window.clearTimeout(timer);
      // 250ms 足够合并同一轮事件，又不会让用户感到延迟。
      timer = window.setTimeout(() => {
        timer = null;
        void recoverSession();
      }, 250);
    };

    document.addEventListener('visibilitychange', resume);
    window.addEventListener('pageshow', resume);
    window.addEventListener('online', resume);
    return () => {
      if (timer !== null) window.clearTimeout(timer);
      document.removeEventListener('visibilitychange', resume);
      window.removeEventListener('pageshow', resume);
      window.removeEventListener('online', resume);
    };
  }, [recoverSession]);

  const content = (
    <>
      {activeView === 'chat' && <ChatView />}
      {activeView === 'usage' && <UsageView />}
      {activeView === 'automations' && <AutomationsView />}
      {activeView === 'memory' && <MemoryView />}
      {activeView === 'knowledge' && <KnowledgeView />}
      {activeView === 'archives' && <ArchivesView />}
      {activeView === 'settings' && <SettingsView />}
      {activeView === 'plugins' && <PluginMarketView />}
    </>
  );

  // ---- 手机形态：两页壳 ----
  if (isMobile) {
    return (
      <div className="app-shell" data-mobile-page={page}>
        {/*
          列表页：抽屉变成整页，常显。Sidebar 的 onClose 在手机上就是
          「进入内容页」——它在选中会话/新建任务/切换视图后都会调用，
          正好与「点了一项就走」的原生心智一致，所以 Sidebar 零改动。
        */}
        <div className="mobile-page mobile-page--home">
          <Sidebar open onClose={openContent} />
        </div>

        {/* 内容页：全屏。聊天视图自带 header，返回按钮浮在它左侧同一行；
            其他视图没有自己的标题栏，才用下面这条 mobile-nav。 */}
        <div className="mobile-page mobile-page--content">
          {activeView === 'chat' ? (
            <div className="mobile-content">
              {/* 浮层返回按钮：绝对定位到 chat-header 的左侧，
                  避免为它多占 45px 的垂直空间（手机上每一像素都紧张）。 */}
              <button
                aria-label="返回任务列表"
                className="mobile-back-floating"
                onClick={backToHome}
                type="button"
              >
                <ArrowLeft size={20} />
              </button>
              {content}
            </div>
          ) : (
            <>
              <header className="mobile-nav">
                <IconButton
                  label={isSettingsSubview ? '返回设置' : '返回任务列表'}
                  onClick={backFromView}
                >
                  <ArrowLeft size={20} />
                </IconButton>
                <span className="mobile-nav__title">{VIEW_TITLES[activeView] ?? ''}</span>
              </header>
              <div className="mobile-content">{content}</div>
            </>
          )}
        </div>

        {/* 连接状态横幅：只在断线/重连时出现，叠在最上层不占布局。 */}
        <ConnectionBanner state={connection} />

        <ToastHost />
      </div>
    );
  }

  // ---- 桌面形态：保持原样（单栏 + 可收起侧栏）----
  return (
    <div className="app-shell">
      <Sidebar open={sidebarOpen} onClose={() => setSidebarOpen(false)} />
      {sidebarOpen && (
        <div
          aria-hidden="true"
          className="sidebar-backdrop"
          onClick={() => setSidebarOpen(false)}
        />
      )}

      <div className="main-shell">
        <div className="mobile-header">
          <IconButton label="打开侧栏" onClick={() => setSidebarOpen(true)}>
            <Menu size={18} />
          </IconButton>
        </div>

        {isSettingsSubview && (
          <div
            style={{
              display: 'flex',
              alignItems: 'center',
              gap: 8,
              padding: '10px 16px',
              borderBottom: '1px solid var(--color-border-secondary)',
            }}
          >
            <IconButton label="返回设置" onClick={() => setActiveView('settings')}>
              <ArrowLeft size={18} />
            </IconButton>
            <span style={{ fontSize: 14, fontWeight: 600 }}>{VIEW_TITLES[activeView] ?? ''}</span>
          </div>
        )}
        {content}
      </div>

      <ToastHost />
    </div>
  );
};

export default App;
