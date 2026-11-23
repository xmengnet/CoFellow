import { useEffect, useState } from 'react';
import { Menu } from 'lucide-react';
import { Sidebar } from './features/Sidebar';
import { ChatView } from './features/Conversation/ChatView';
import { UsageView } from './features/Usage';
import { AutomationsView } from './features/Automations';
import { MemoryView } from './features/Memory';
import { SettingsView } from './features/Settings';
import { PluginMarketView } from './features/PluginMarket';
import { useAppStore } from './store/useAppStore';
import { IconButton, ToastHost } from './ui/primitives';

export const App: React.FC = () => {
  const init = useAppStore((s) => s.init);
  const activeView = useAppStore((s) => s.activeView);
  const [sidebarOpen, setSidebarOpen] = useState(false);

  useEffect(() => {
    void init();
  }, [init]);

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

        {activeView === 'chat' && <ChatView />}
        {activeView === 'usage' && <UsageView />}
        {activeView === 'automations' && <AutomationsView />}
        {activeView === 'memory' && <MemoryView />}
        {activeView === 'settings' && <SettingsView />}
        {activeView === 'plugins' && <PluginMarketView />}
      </div>

      <ToastHost />
    </div>
  );
};

export default App;
