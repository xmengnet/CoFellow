// 主题令牌：从 web/src/styles/theme.css 的取值里挑手机用得到的那部分。
// 不引入 UI 库（lobe-mygo 是 Go 的），这里只给颜色/圆角/间距，
// 组件自绘——M4 再按视觉稿细化。

import { useColorScheme } from 'react-native';

import { resolveDarkMode, usePreferencesStore } from '../settings/preferences';

export interface Theme {
  dark: boolean;
  /** 页面底色（列表/聊天的整体背景）。 */
  layout: string;
  /** 卡片/输入框的容器色。 */
  container: string;
  /** 次级填充（头像底、代码块底）。 */
  fillSecondary: string;
  /** 分隔线与描边。 */
  border: string;
  text: string;
  textSecondary: string;
  textTertiary: string;
  /** 主按钮底色。 */
  primary: string;
  /** 主按钮文字色。 */
  onPrimary: string;
  /** 危险/错误。 */
  error: string;
  errorBg: string;
  success: string;
  warning: string;
  /** 链接/文件提及（@）。 */
  link: string;
  /** 命令/技能（/、$）。 */
  purple: string;
  /** 会话引用（#）。 */
  cyan: string;
  /** 圆角。 */
  radius: number;
  radiusSmall: number;
}

const light: Theme = {
  dark: false,
  layout: '#f7f7f8',
  container: '#ffffff',
  fillSecondary: '#eef0f2',
  border: '#e4e6ea',
  text: '#111113',
  textSecondary: '#4b5563',
  textTertiary: '#9ca3af',
  primary: '#111113',
  onPrimary: '#ffffff',
  error: '#c4342b',
  errorBg: '#fdecea',
  success: '#1a7f45',
  warning: '#a15c00',
  link: '#1d4ed8',
  purple: '#7c3aed',
  cyan: '#0e7490',
  radius: 14,
  radiusSmall: 10,
};

const dark: Theme = {
  dark: true,
  layout: '#0b0b0d',
  container: '#151517',
  fillSecondary: '#232327',
  border: '#2a2a2f',
  text: '#f5f5f7',
  textSecondary: '#b4b4bd',
  textTertiary: '#7c7c88',
  primary: '#f5f5f7',
  onPrimary: '#111113',
  error: '#ff7b72',
  errorBg: '#3a1d1b',
  success: '#4ac26b',
  warning: '#e3b341',
  link: '#82aaff',
  purple: '#c792ea',
  cyan: '#67e8f9',
  radius: 14,
  radiusSmall: 10,
};

export function useTheme(): Theme {
  const scheme = useColorScheme();
  const mode = usePreferencesStore((s) => s.themeMode);
  return resolveDarkMode(mode, scheme) ? dark : light;
}
