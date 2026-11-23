import { useEffect, useRef } from 'react';
import { Terminal } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import '@xterm/xterm/css/xterm.css';
import './terminal.css';
import { getTerminalTheme } from './terminalTheme';
import { useAppStore } from '../../store/useAppStore';

interface WebTerminalProps {
  sessionId?: string | null;
  workspaceDir?: string;
  clearTrigger?: number;
}

export function WebTerminal({ sessionId, workspaceDir, clearTrigger }: WebTerminalProps) {
  const theme = useAppStore((s) => s.theme);
  const containerRef = useRef<HTMLDivElement>(null);
  const termRef = useRef<Terminal | null>(null);
  const fitAddonRef = useRef<FitAddon | null>(null);
  const wsRef = useRef<WebSocket | null>(null);
  const lastSizeRef = useRef<{ cols: number; rows: number }>({ cols: 80, rows: 24 });

  // 清屏
  useEffect(() => {
    if (clearTrigger && termRef.current) {
      termRef.current.clear();
      termRef.current.focus();
    }
  }, [clearTrigger]);

  // 动态更新主题
  useEffect(() => {
    if (termRef.current) {
      termRef.current.options.theme = getTerminalTheme(theme === 'dark');
    }
  }, [theme]);

  // 初始化终端并连接 WebSocket
  useEffect(() => {
    if (!containerRef.current) return;

    // 1. 创建 Terminal 实例
    const term = new Terminal({
      cursorBlink: true,
      cursorStyle: 'block',
      fontSize: 13,
      fontFamily: 'var(--font-mono), "Geist Mono", "JetBrains Mono", Consolas, monospace',
      lineHeight: 1.35,
      letterSpacing: 0,
      scrollback: 5000,
      theme: getTerminalTheme(theme === 'dark'),
      allowTransparency: true,
      minimumContrastRatio: 4.5,
    });
    termRef.current = term;

    const fitAddon = new FitAddon();
    term.loadAddon(fitAddon);
    fitAddonRef.current = fitAddon;

    // 打开到 DOM
    term.open(containerRef.current);
    try {
      fitAddon.fit();
    } catch {}

    const cols = term.cols || 80;
    const rows = term.rows || 24;
    lastSizeRef.current = { cols, rows };

    // 2. 建立 WebSocket 连接
    const loc = window.location;
    const proto = loc.protocol === 'https:' ? 'wss:' : 'ws:';
    let wsUrl = '';

    if (sessionId) {
      wsUrl = `${proto}//${loc.host}/api/sessions/${encodeURIComponent(sessionId)}/terminal?cols=${cols}&rows=${rows}`;
    } else if (workspaceDir) {
      wsUrl = `${proto}//${loc.host}/api/terminal/ws?dir=${encodeURIComponent(workspaceDir)}&cols=${cols}&rows=${rows}`;
    } else {
      wsUrl = `${proto}//${loc.host}/api/terminal/ws?cols=${cols}&rows=${rows}`;
    }

    const ws = new WebSocket(wsUrl);
    wsRef.current = ws;

    // 3. 用户键盘与输入同步至 WebSocket
    const onDataDisposable = term.onData((data) => {
      if (ws.readyState === WebSocket.OPEN) {
        ws.send(JSON.stringify({ type: 'stdin', data }));
      }
    });

    // 4. WebSocket 消息监听
    ws.onopen = () => {
      // 发送一次尺寸校准
      try {
        fitAddon.fit();
        if (term.cols && term.rows) {
          ws.send(JSON.stringify({ type: 'resize', cols: term.cols, rows: term.rows }));
        }
      } catch {}
    };

    ws.onmessage = (event) => {
      try {
        const msg = JSON.parse(event.data);
        if (msg.type === 'connected') {
          term.focus();
        } else if (msg.type === 'stdout') {
          term.write(msg.data || '');
        } else if (msg.type === 'exit') {
          term.write('\r\n\x1b[90m────────────────────────────────────────\x1b[0m\r\n\x1b[33m[终端会话已退出]\x1b[0m\r\n');
        } else if (msg.type === 'error') {
          term.write(`\r\n\x1b[31m[终端连接异常: ${msg.error || '未知错误'}]\x1b[0m\r\n`);
        }
      } catch {
        // 非结构化字符串直接输出
        term.write(event.data);
      }
    };

    ws.onclose = () => {
    };

    ws.onerror = () => {
      term.write('\r\n\x1b[31m[无法连接到本地 PTY 终端服务]\x1b[0m\r\n');
    };

    // 5. 监听容器尺寸调整 (ResizeObserver)
    let resizeTimer: ReturnType<typeof setTimeout> | null = null;
    const ro = new ResizeObserver(() => {
      if (resizeTimer) clearTimeout(resizeTimer);
      resizeTimer = setTimeout(() => {
        if (!containerRef.current || !termRef.current || !fitAddonRef.current) return;
        try {
          fitAddonRef.current.fit();
          const nextCols = termRef.current.cols;
          const nextRows = termRef.current.rows;
          if (
            nextCols > 0 &&
            nextRows > 0 &&
            (nextCols !== lastSizeRef.current.cols || nextRows !== lastSizeRef.current.rows)
          ) {
            lastSizeRef.current = { cols: nextCols, rows: nextRows };
            if (wsRef.current && wsRef.current.readyState === WebSocket.OPEN) {
              wsRef.current.send(
                JSON.stringify({
                  type: 'resize',
                  cols: nextCols,
                  rows: nextRows,
                })
              );
            }
          }
        } catch {}
      }, 60);
    });

    ro.observe(containerRef.current);

    // 清理
    return () => {
      if (resizeTimer) clearTimeout(resizeTimer);
      ro.disconnect();
      onDataDisposable.dispose();
      ws.close();
      term.dispose();
      termRef.current = null;
      fitAddonRef.current = null;
      wsRef.current = null;
    };
  }, [sessionId, workspaceDir]);

  return (
    <div
      ref={containerRef}
      style={{
        width: '100%',
        height: '100%',
        position: 'relative',
        overflow: 'hidden',
      }}
    />
  );
}
