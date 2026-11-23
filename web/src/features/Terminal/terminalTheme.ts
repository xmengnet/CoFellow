import type { ITheme } from '@xterm/xterm';

export const darkTerminalTheme: ITheme = {
  background: '#0e1013',
  foreground: '#e4e4e7',
  cursor: '#38bdf8',
  cursorAccent: '#0e1013',
  selectionBackground: 'rgba(56, 189, 248, 0.28)',
  selectionInactiveBackground: 'rgba(255, 255, 255, 0.08)',
  black: '#18191c',
  red: '#fb7185',
  green: '#34d399',
  yellow: '#fbbf24',
  blue: '#38bdf8',
  magenta: '#c084fc',
  cyan: '#2dd4bf',
  white: '#f1f5f9',
  brightBlack: '#64748b',
  brightRed: '#f43f5e',
  brightGreen: '#10b981',
  brightYellow: '#f59e0b',
  brightBlue: '#3b82f6',
  brightMagenta: '#a855f7',
  brightCyan: '#14b8a6',
  brightWhite: '#ffffff',
};

export const lightTerminalTheme: ITheme = {
  background: '#ffffff',
  foreground: '#0f172a',
  cursor: '#0284c7',
  cursorAccent: '#ffffff',
  selectionBackground: 'rgba(2, 132, 199, 0.2)',
  selectionInactiveBackground: 'rgba(0, 0, 0, 0.06)',
  black: '#1e293b',
  red: '#e11d48',
  green: '#059669',
  yellow: '#d97706',
  blue: '#0284c7',
  magenta: '#7c3aed',
  cyan: '#0d9488',
  white: '#cbd5e1',
  brightBlack: '#94a3b8',
  brightRed: '#be123c',
  brightGreen: '#047857',
  brightYellow: '#b45309',
  brightBlue: '#1d4ed8',
  brightMagenta: '#6d28d9',
  brightCyan: '#0f766e',
  brightWhite: '#020617',
};

export function getTerminalTheme(isDark: boolean): ITheme {
  return isDark ? darkTerminalTheme : lightTerminalTheme;
}
