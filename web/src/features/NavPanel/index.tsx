import React from 'react';
import {
  BarChart3,
  Brain,
  CalendarClock,
  MessageSquare,
  Moon,
  Settings,
  Sun,
} from 'lucide-react';
import { AppView, useAppStore } from '../../store/useAppStore';

interface NavTab {
  key: AppView;
  icon: React.ReactNode;
  label: string;
}

const TABS: NavTab[] = [
  { key: 'chat', icon: <MessageSquare size={18} />, label: '任务会话' },
  { key: 'usage', icon: <BarChart3 size={18} />, label: '使用统计' },
  { key: 'automations', icon: <CalendarClock size={18} />, label: '计划与自动化' },
  { key: 'memory', icon: <Brain size={18} />, label: '长期记忆' },
  { key: 'settings', icon: <Settings size={18} />, label: '设置' },
];

export const NavPanel: React.FC = () => {
  const theme = useAppStore((s) => s.theme);
  const setTheme = useAppStore((s) => s.setTheme);
  const activeView = useAppStore((s) => s.activeView);
  const setActiveView = useAppStore((s) => s.setActiveView);

  return (
    <div
      style={{
        width: 'var(--nav-width)',
        height: '100%',
        backgroundColor: 'var(--color-bg-container)',
        borderRight: '1px solid var(--color-border)',
        display: 'flex',
        flexDirection: 'column',
        alignItems: 'center',
        padding: '14px 0',
        flexShrink: 0,
        zIndex: 20,
      }}
    >
      {/* Brand */}
      <div
        style={{
          width: 34,
          height: 34,
          borderRadius: 'var(--radius-sm)',
          backgroundColor: 'var(--color-primary-bg)',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'center',
          marginBottom: 18,
          cursor: 'pointer',
          boxShadow: 'var(--shadow-sm)',
        }}
        title="CoFellow Web"
        onClick={() => setActiveView('chat')}
      >
        <span style={{ fontSize: 18 }}>🚀</span>
      </div>

      {/* 主导航 */}
      <div style={{ display: 'flex', flexDirection: 'column', gap: 6, flex: 1 }}>
        {TABS.map((tab) => {
          const active = activeView === tab.key;
          return (
            <button
              key={tab.key}
              onClick={() => setActiveView(tab.key)}
              title={tab.label}
              aria-label={tab.label}
              aria-pressed={active}
              style={{
                width: 38,
                height: 38,
                borderRadius: 'var(--radius-sm)',
                backgroundColor: active ? 'var(--color-bg-container-secondary)' : 'transparent',
                color: active ? 'var(--color-primary)' : 'var(--color-text-tertiary)',
                border: `1px solid ${active ? 'var(--color-border)' : 'transparent'}`,
                boxShadow: active ? 'var(--shadow-sm)' : 'none',
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'center',
              }}
            >
              {tab.icon}
            </button>
          );
        })}
      </div>

      {/* 底部功能区 */}
      <div style={{ display: 'flex', flexDirection: 'column', gap: 8, alignItems: 'center' }}>
        <div
          title="后端服务运行正常 (端口 5735)"
          style={{
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center',
            width: 28,
            height: 24,
            cursor: 'default',
          }}
        >
          <span
            style={{
              width: 7,
              height: 7,
              borderRadius: '50%',
              backgroundColor: 'var(--color-success)',
              boxShadow: '0 0 8px var(--color-success)',
            }}
          />
        </div>

        <button
          onClick={() => setTheme(theme === 'dark' ? 'light' : 'dark')}
          title={theme === 'dark' ? '切换到浅色模式' : '切换到深色模式'}
          style={{
            width: 34,
            height: 34,
            borderRadius: 'var(--radius-sm)',
            color: 'var(--color-text-secondary)',
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center',
          }}
        >
          {theme === 'dark' ? <Sun size={17} /> : <Moon size={17} />}
        </button>
      </div>
    </div>
  );
};