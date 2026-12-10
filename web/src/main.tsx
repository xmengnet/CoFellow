import React from 'react';
import ReactDOM from 'react-dom/client';
import '@fontsource-variable/geist';
import '@fontsource-variable/geist-mono';
import './ui/tokens.css';
import { applyChatTheme } from './lib/theme';
import { applyTypography, loadPreferences } from './lib/prefs';
import './styles/theme.css';
import './ui/ui.css';
import App from './App';
import { initDeviceIdentity } from './lib/deviceIdentity';

// 设备身份必须在任何请求前落定（写 cookie + 供请求头用）：
// 桌面按设备 ID 维护白名单，缺设备身份的 /api 请求会被判为未授权。
// 放在 ReactDOM 挂载之前，SSE/请求都发生在挂载之后。
initDeviceIdentity();

// 在 React 挂载前把完整配色写进 CSS 变量。
//
// index.html 的内联脚本只写了首帧需要的两个变量（避免白闪），
// 其余几十个变量在这里补齐——否则首帧之后到 init() 之间，
// 卡片、描边、强调色都会是透明/默认值。
applyChatTheme(document.documentElement.dataset.theme === 'dark');
// 字号同样在挂载前生效：否则首帧会用 CSS 里的兜底值，看起来跳一下。
applyTypography(loadPreferences());

ReactDOM.createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    <App />
  </React.StrictMode>
);
