import { useState, useRef, useCallback, useEffect, lazy, Suspense } from 'react';
import {
  Terminal as TerminalIcon,
  RotateCw,
  Trash2,
  Maximize2,
  Minimize2,
  ChevronDown,
} from 'lucide-react';
import clsx from 'clsx';
import { useAppStore } from '../../store/useAppStore';
import './terminal.css';

const WebTerminal = lazy(() =>
  import('./WebTerminal').then((m) => ({ default: m.WebTerminal }))
);

interface TerminalDrawerProps {
  sessionId?: string | null;
  workspaceDir?: string;
}

export function TerminalDrawer({ sessionId, workspaceDir }: TerminalDrawerProps) {
  const terminalDrawerOpen = useAppStore((s) => s.terminalDrawerOpen);
  const terminalDrawerHeight = useAppStore((s) => s.terminalDrawerHeight);
  const toggleTerminalDrawer = useAppStore((s) => s.toggleTerminalDrawer);
  const setTerminalDrawerHeight = useAppStore((s) => s.setTerminalDrawerHeight);

  const [isFullscreen, setIsFullscreen] = useState(false);
  const [isDragging, setIsDragging] = useState(false);
  const [localHeight, setLocalHeight] = useState(terminalDrawerHeight);
  const [terminalKey, setTerminalKey] = useState(0);
  const [clearTrigger, setClearTrigger] = useState(0);

  const dragStartRef = useRef<{ startY: number; startHeight: number }>({
    startY: 0,
    startHeight: terminalDrawerHeight,
  });

  useEffect(() => {
    setLocalHeight(terminalDrawerHeight);
  }, [terminalDrawerHeight]);

  // 向上拖拽变高，向下拖拽变矮
  const handleMouseDown = useCallback(
    (e: React.MouseEvent) => {
      e.preventDefault();
      setIsDragging(true);
      dragStartRef.current = {
        startY: e.clientY,
        startHeight: localHeight,
      };
    },
    [localHeight]
  );

  // 双击复位为默认高度 280px
  const handleDoubleClickResizer = useCallback(() => {
    setLocalHeight(280);
    setTerminalDrawerHeight(280);
  }, [setTerminalDrawerHeight]);

  useEffect(() => {
    if (!isDragging) return;

    const handleMouseMove = (e: MouseEvent) => {
      // delta = startY - clientY（向上拖 Y 减小，高度增加）
      const delta = dragStartRef.current.startY - e.clientY;
      const maxHeight = Math.max(300, window.innerHeight - 180);
      const nextHeight = Math.max(140, Math.min(maxHeight, dragStartRef.current.startHeight + delta));
      setLocalHeight(nextHeight);
    };

    const handleMouseUp = () => {
      setIsDragging(false);
      setTerminalDrawerHeight(localHeight);
    };

    window.addEventListener('mousemove', handleMouseMove);
    window.addEventListener('mouseup', handleMouseUp);

    return () => {
      window.removeEventListener('mousemove', handleMouseMove);
      window.removeEventListener('mouseup', handleMouseUp);
    };
  }, [isDragging, localHeight, setTerminalDrawerHeight]);

  if (!terminalDrawerOpen) return null;

  return (
    <div
      className={clsx(
        'terminal-drawer',
        isFullscreen && 'terminal-drawer--fullscreen'
      )}
      style={{ height: isFullscreen ? '100%' : `${localHeight}px` }}
    >
      {/* 顶部高度拖拽把手 (非全屏时生效) */}
      {!isFullscreen && (
        <div
          className={clsx(
            'terminal-drawer-resizer',
            isDragging && 'terminal-drawer-resizer--dragging'
          )}
          onDoubleClick={handleDoubleClickResizer}
          onMouseDown={handleMouseDown}
          title="按住上下拖拽调整终端高度，双击复位默认高度"
        />
      )}

      {isDragging && <div className="terminal-drag-overlay" />}

      {/* 抽屉顶栏 (TabStrip) */}
      <div className="terminal-drawer-header">
        <div className="terminal-tabs-strip">
          <div className="terminal-tab-pill">
            <TerminalIcon size={13} style={{ color: '#38bdf8' }} />
            <span className="terminal-tab-title">终端</span>
            {workspaceDir && (
              <span className="terminal-tab-cwd" title={workspaceDir}>
                {workspaceDir}
              </span>
            )}
          </div>
        </div>

        <div className="terminal-actions">
          <button
            aria-label="清空终端"
            className="terminal-tool-btn"
            onClick={() => setClearTrigger((c) => c + 1)}
            title="清空终端输出"
            type="button"
          >
            <Trash2 size={14} />
          </button>
          <button
            aria-label="重新连接"
            className="terminal-tool-btn"
            onClick={() => setTerminalKey((k) => k + 1)}
            title="重启终端会话"
            type="button"
          >
            <RotateCw size={14} />
          </button>
          <button
            aria-label={isFullscreen ? '还原大小' : '最大化终端'}
            className="terminal-tool-btn"
            onClick={() => setIsFullscreen((prev) => !prev)}
            title={isFullscreen ? '还原大小' : '最大化终端面板'}
            type="button"
          >
            {isFullscreen ? <Minimize2 size={14} /> : <Maximize2 size={14} />}
          </button>
          <button
            aria-label="收起终端抽屉"
            className="terminal-tool-btn"
            onClick={() => toggleTerminalDrawer(false)}
            title="收起终端抽屉"
            type="button"
          >
            <ChevronDown size={16} />
          </button>
        </div>
      </div>

      {/* xterm 真实终端 */}
      <div className="terminal-screen-container">
        <Suspense
          fallback={
            <div
              style={{
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'center',
                height: '100%',
                color: '#71717a',
                fontSize: 12,
              }}
            >
              正在连接终端环境…
            </div>
          }
        >
          <WebTerminal
            clearTrigger={clearTrigger}
            key={terminalKey}
            sessionId={sessionId}
            workspaceDir={workspaceDir}
          />
        </Suspense>
      </div>
    </div>
  );
}
