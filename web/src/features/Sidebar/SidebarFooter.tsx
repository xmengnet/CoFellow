import { Moon, Settings, Sun } from 'lucide-react';
import type { AppView } from '../../store/useAppStore';
import { useAppStore } from '../../store/useAppStore';
import { assetUrl } from '../../lib/basePath';
import { useIsMobile } from '../../lib/useMediaQuery';
import { IconButton } from '../../ui/primitives';

interface SidebarFooterProps {
  activeView: AppView;
  onNavigate: (view: AppView) => void;
}

export function SidebarFooter({ activeView, onNavigate }: SidebarFooterProps) {
  const theme = useAppStore((state) => state.theme);
  const setTheme = useAppStore((state) => state.setTheme);
  const isMobile = useIsMobile();

  // 手机宽度：设置入口已在主机行，底部再放一条品牌栏会挤占列表高度；
  // 与手机端（RN）一致，手机形态不显示页脚。
  if (isMobile) return null;

  return (
    <div className="app-sidebar__footer">
      <div className="app-sidebar__footer-row">
        <button
          className="app-sidebar__brand"
          title="返回任务"
          type="button"
          onClick={() => onNavigate('chat')}
        >
          <img alt="" height={24} src={assetUrl('/cofellow-icon.svg')} width={24} />
          <span className="app-sidebar__brand-text">
            <span className="app-sidebar__brand-name">CoFellow</span>
            <span className="app-sidebar__brand-sub">本地工作区</span>
          </span>
        </button>
        <div className="app-sidebar__footer-actions">
          <IconButton
            active={activeView === 'settings'}
            label="设置"
            onClick={() => onNavigate('settings')}
          >
            <Settings size={16} />
          </IconButton>
          <IconButton
            label={theme === 'dark' ? '切换到浅色模式' : '切换到深色模式'}
            onClick={() => setTheme(theme === 'dark' ? 'light' : 'dark')}
          >
            {theme === 'dark' ? <Sun size={16} /> : <Moon size={16} />}
          </IconButton>
        </div>
      </div>
    </div>
  );
}
