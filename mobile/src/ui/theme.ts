// 主题：颜色与圆角的唯一事实来源在 shared/theme.ts（Web 端读同一份）。
//
// 这里只做两件事：
//   1. 把 shared 的主题结构摊平成组件直接读的扁平 Theme（字段名沿用历史命名，
//      几十个组件的 theme.xxx 因此不用改一行）；
//   2. 接上系统/用户偏好（useColorScheme + themeMode），决定取哪一套。
//
// 为什么不再在这里写死色值：此前两种端各存一份，#0b0b0d 与 #000000、
// #4ac26b 与 #c4f042 就是这样分叉的。用户的诉求是「多端一致」，
// 那么色值必须只有一处可改。

import { useColorScheme } from 'react-native';

import {
  CHAT_THEME_DARK,
  CHAT_THEME_LIGHT,
  type ChatTheme,
} from '@shared/theme';

import { resolveDarkMode, usePreferencesStore } from '../settings/preferences';

/** Theme 是组件直接读的扁平令牌。 */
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

/** flatten 把 shared 的嵌套主题摊平成组件读的扁平结构。 */
function flatten(theme: ChatTheme): Theme {
  const c = theme.colors;
  return {
    dark: theme.dark,
    layout: c.layout,
    container: c.container,
    fillSecondary: c.fillSecondary,
    border: c.border,
    text: c.text,
    textSecondary: c.textSecondary,
    textTertiary: c.textTertiary,
    primary: c.primary,
    onPrimary: c.onPrimary,
    error: c.error,
    errorBg: c.errorBg,
    success: c.success,
    warning: c.warning,
    link: c.link,
    purple: c.purple,
    cyan: c.cyan,
    // 组件里的 radius 是「大圆角」（卡片/气泡），radiusSmall 是小圆角。
    // 与 shared 的命名对应：radiusLg → radius，radiusSm → radiusSmall。
    radius: theme.shapes.radiusLg,
    radiusSmall: theme.shapes.radiusSm,
  };
}

const light = flatten(CHAT_THEME_LIGHT);
const dark = flatten(CHAT_THEME_DARK);

export function useTheme(): Theme {
  const scheme = useColorScheme();
  const mode = usePreferencesStore((s) => s.themeMode);
  return resolveDarkMode(mode, scheme) ? dark : light;
}
