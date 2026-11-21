import React, { useEffect } from 'react';
import { NavPanel } from './features/NavPanel';
import { Sidebar } from './features/Sidebar';
import { Conversation } from './features/Conversation';
import { UsageView } from './features/Usage';
import { AutomationsView } from './features/Automations';
import { MemoryView } from './features/Memory';
import { SettingsView } from './features/Settings';
import { useAppStore } from './store/useAppStore';

export const App: React.FC = () => {
  const init = useAppStore((s) => s.init);
  const activeView = useAppStore((s) => s.activeView);

  useEffect(() => {
    init();
  }, [init]);

  return (
    <div
      style={{
        display: 'flex',
        width: '100vw',
        height: '100vh',
        overflow: 'hidden',
      }}
    >
      {/* 1. 左侧全局窄导航条 */}
      <NavPanel />

      {/* 2. 会话列表抽屉：仅任务会话视图需要 */}
      {activeView === 'chat' && <Sidebar />}

      {/* 3. 主舞台：按导航切换 */}
      {activeView === 'chat' && <Conversation />}
      {activeView === 'usage' && <UsageView />}
      {activeView === 'automations' && <AutomationsView />}
      {activeView === 'memory' && <MemoryView />}
      {activeView === 'settings' && <SettingsView />}
    </div>
  );
};

export default App;