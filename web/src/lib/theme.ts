import { CHAT_THEME_DARK, CHAT_THEME_LIGHT, themeCssVariables } from '@shared/theme';

/**
 * applyChatTheme 把 shared/theme.ts 的配色写成 CSS 变量。
 *
 * # 为什么在运行时注入而不是写进 tokens.css
 *
 * 色值的唯一事实来源是 shared/theme.ts —— 手机端读同一份。如果 tokens.css
 * 里也手写一套，就又回到「两端各存一份、慢慢漂移」的老路（此前正是因此
 * 出现了 #0b0b0d 与 #000000、#4ac26b 与 #c4f042 两套）。
 *
 * 变量名沿用既有的 `--color-*` / `--radius-*`，因此 21 个依赖它们的 CSS
 * 文件一行都不用改，只是取值换成了同一份来源。
 *
 * 注入位置是 :root 的行内样式，优先级高于 tokens.css 的规则，
 * 所以深浅两套都能直接覆盖，不需要 data-theme 选择器。
 */
export function applyChatTheme(dark: boolean): void {
  const root = document.documentElement;
  const vars = themeCssVariables(dark ? CHAT_THEME_DARK : CHAT_THEME_LIGHT);
  for (const [name, value] of Object.entries(vars)) {
    root.style.setProperty(name, value);
  }
  // color-scheme 影响浏览器原生控件（滚动条、输入框光标）的配色，
  // 必须和自绘配色一起切，否则暗色下滚动条还是亮的。
  root.style.colorScheme = dark ? 'dark' : 'light';
}
