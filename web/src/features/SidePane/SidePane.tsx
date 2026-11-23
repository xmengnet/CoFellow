import { useState, useRef, useCallback, useEffect } from 'react';
import {
  Maximize2,
  Minimize2,
  X,
  FileCode,
  GitCompare,
} from 'lucide-react';
import clsx from 'clsx';
import { useAppStore } from '../../store/useAppStore';
import './sidepane.css';

interface SidePaneProps {
  sessionId?: string | null;
  workspaceDir?: string;
}

export function SidePane({ workspaceDir }: SidePaneProps) {
  const sidePaneOpen = useAppStore((s) => s.sidePaneOpen);
  const sidePaneTab = useAppStore((s) => s.sidePaneTab);
  const sidePaneWidth = useAppStore((s) => s.sidePaneWidth);
  const toggleSidePane = useAppStore((s) => s.toggleSidePane);
  const setSidePaneTab = useAppStore((s) => s.setSidePaneTab);
  const setSidePaneWidth = useAppStore((s) => s.setSidePaneWidth);

  const [isFullscreen, setIsFullscreen] = useState(false);
  const [isDragging, setIsDragging] = useState(false);
  const [localWidth, setLocalWidth] = useState(sidePaneWidth);

  const dragStartRef = useRef<{ startX: number; startWidth: number }>({
    startX: 0,
    startWidth: sidePaneWidth,
  });

  useEffect(() => {
    setLocalWidth(sidePaneWidth);
  }, [sidePaneWidth]);

  // 拖拽宽度调整逻辑
  const handleMouseDown = useCallback(
    (e: React.MouseEvent) => {
      e.preventDefault();
      setIsDragging(true);
      dragStartRef.current = {
        startX: e.clientX,
        startWidth: localWidth,
      };
    },
    [localWidth]
  );

  useEffect(() => {
    if (!isDragging) return;

    const handleMouseMove = (e: MouseEvent) => {
      // 从右往左拉大，所以 delta = startX - clientX
      const delta = dragStartRef.current.startX - e.clientX;
      const maxLimit = Math.max(400, window.innerWidth - 320);
      const nextWidth = Math.max(320, Math.min(maxLimit, dragStartRef.current.startWidth + delta));
      setLocalWidth(nextWidth);
    };

    const handleMouseUp = () => {
      setIsDragging(false);
      setSidePaneWidth(localWidth);
    };

    window.addEventListener('mousemove', handleMouseMove);
    window.addEventListener('mouseup', handleMouseUp);

    return () => {
      window.removeEventListener('mousemove', handleMouseMove);
      window.removeEventListener('mouseup', handleMouseUp);
    };
  }, [isDragging, localWidth, setSidePaneWidth]);

  if (!sidePaneOpen) return null;

  return (
    <aside
      className={clsx(
        'side-pane-root',
        isFullscreen && 'side-pane-root--fullscreen'
      )}
      style={{ width: isFullscreen ? '100%' : `${localWidth}px` }}
    >
      {/* 拖拽把手 (非全屏时显示) */}
      {!isFullscreen && (
        <div
          className={clsx(
            'side-pane-resizer',
            isDragging && 'side-pane-resizer--dragging'
          )}
          onMouseDown={handleMouseDown}
          title="拖拽调节侧栏宽度"
        />
      )}

      {/* 拖拽时的全局透明遮罩 */}
      {isDragging && <div className="side-pane-drag-overlay" />}

      {/* 顶栏 TabStrip */}
      <div className="side-pane-header">
        <div className="side-pane-tabs">
          <button
            className="side-pane-tab-btn"
            data-active={sidePaneTab === 'files'}
            onClick={() => setSidePaneTab('files')}
            type="button"
          >
            <FileCode size={14} />
            <span>工作区</span>
          </button>
          <button
            className="side-pane-tab-btn"
            data-active={sidePaneTab === 'changes'}
            onClick={() => setSidePaneTab('changes')}
            type="button"
          >
            <GitCompare size={14} />
            <span>代码变更</span>
          </button>
        </div>

        <div className="side-pane-header-actions">
          <button
            aria-label={isFullscreen ? '还原大小' : '最大化面板'}
            className="side-pane-action-btn"
            onClick={() => setIsFullscreen((prev) => !prev)}
            title={isFullscreen ? '还原大小' : '最大化面板'}
            type="button"
          >
            {isFullscreen ? <Minimize2 size={15} /> : <Maximize2 size={15} />}
          </button>
          <button
            aria-label="收起面板"
            className="side-pane-action-btn"
            onClick={() => toggleSidePane(false)}
            title="收起侧栏面板"
            type="button"
          >
            <X size={16} />
          </button>
        </div>
      </div>

      {/* 内容区域 */}
      <div className="side-pane-body">
        {sidePaneTab === 'files' && (
          <div
            style={{
              padding: 24,
              display: 'flex',
              flexDirection: 'column',
              alignItems: 'center',
              justifyContent: 'center',
              height: '100%',
              color: 'var(--color-text-secondary)',
              gap: 8,
            }}
          >
            <FileCode size={32} strokeWidth={1.5} />
            <div style={{ fontSize: 13, fontWeight: 600 }}>
              {workspaceDir || '当前工作区'}
            </div>
            <div style={{ fontSize: 12, color: 'var(--color-text-tertiary)', textAlign: 'center', maxWidth: 280 }}>
              工作区文件目录与上下文浏览器，支持快速查看项目文件树与内容预览
            </div>
          </div>
        )}

        {sidePaneTab === 'changes' && (
          <div
            style={{
              padding: 24,
              display: 'flex',
              flexDirection: 'column',
              alignItems: 'center',
              justifyContent: 'center',
              height: '100%',
              color: 'var(--color-text-secondary)',
              gap: 8,
            }}
          >
            <GitCompare size={32} strokeWidth={1.5} />
            <div style={{ fontSize: 13, fontWeight: 600 }}>
              代码变更检查 (Git Diff)
            </div>
            <div style={{ fontSize: 12, color: 'var(--color-text-tertiary)', textAlign: 'center', maxWidth: 280 }}>
              会话执行产生的本地修改与文件 Diff 审查
            </div>
          </div>
        )}
      </div>
    </aside>
  );
}
