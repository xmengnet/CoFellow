// 主题令牌：多端视觉的**唯一**事实来源。
//
// # 为什么放在 shared 而不是各端各写一份
//
// 手机端原先有一份 theme.ts，注释写着「从 web/src/styles/theme.css 挑手机
// 用得到的部分」。那份 CSS 后来被 Lobe 风格的 tokens.css 取代，而手机端
// 抄的那份没有跟着变——于是两端色值彻底分叉：页面底色一个 #0b0b0d 一个
// #000000，成功色一个标准绿 #4ac26b 一个黄绿 #c4f042。
//
// 用户的原话是「多端一致，不一致就没必要做 Web 端」。所以色值必须只有一份：
// Web 用它生成 CSS 变量，手机用它构造 Theme 对象，两边不可能再漂移。
//
// # 用什么语义命名
//
// 沿用手机端的扁平语义（layout / container / text / primary…）而不是 CSS 的
// 分层命名（bg-layout / bg-container-secondary…）：手机端的 Theme 是给自绘
// 组件直接读的，层级少一层，映射到 CSS 变量也只是多加个前缀。
//
// # 深浅两套都要给全
//
// 不给「暗色只覆盖一部分、其余回落亮色」——那会让某个没人检查过的色值在
// 暗色下突然变成亮色。两套完整定义，缺字段直接编译失败。

/** ChatThemeColors 是一套配色下的全部色值。 */
export interface ChatThemeColors {
  /** 页面底色（列表/聊天的整体背景）。 */
  layout: string;
  /** 卡片/输入框的容器色。 */
  container: string;
  /** 次级容器（比 container 略深/略浅，用于分区背景）。 */
  containerSecondary: string;
  /** 浮层（弹窗、下拉、浮层面板）。 */
  elevated: string;
  /** 强调底色（悬浮态、选中态的高亮块）。 */
  spotlight: string;

  text: string;
  textSecondary: string;
  /** 第三级文字（提示、辅助信息）。 */
  textTertiary: string;
  /** 第四级文字（极弱提示、占位符）。 */
  textQuaternary: string;

  /** 描边（主要分隔线）。 */
  border: string;
  /** 次级描边（卡片内部细线）。 */
  borderSecondary: string;
  /** 填充层级：从强到弱，用于按钮底、代码块底、悬浮底。 */
  fill: string;
  fillSecondary: string;
  fillTertiary: string;
  fillQuaternary: string;

  /** 主色（主按钮底、强调元素）。 */
  primary: string;
  primaryHover: string;
  /** 主色上的文字色。 */
  onPrimary: string;
  /** 主色的弱底（标签底、选中行背景）。 */
  primaryBg: string;

  success: string;
  successBg: string;
  warning: string;
  warningBg: string;
  error: string;
  errorBg: string;
  info: string;
  infoBg: string;

  /** 链接 / 文件提及（@）。 */
  link: string;
  /** 命令 / 技能（/、$）。 */
  purple: string;
  /** 会话引用（#）。 */
  cyan: string;
}

/** ChatThemeShapes 是与颜色无关的尺寸令牌。 */
export interface ChatThemeShapes {
  radiusSm: number;
  radiusMd: number;
  radiusLg: number;
  /** 气泡圆角：比卡片更大，视觉上更「对话」。 */
  radiusBubble: number;
}

export interface ChatTheme {
  dark: boolean;
  colors: ChatThemeColors;
  shapes: ChatThemeShapes;
}

/**
 * 圆角体系（两端共用）。
 *
 * 手机端原来 radius=14 / radiusSmall=10，Web 是 4/6/8/12 —— 同一个「小圆角」
 * 在两边差一倍。这里取手机端的视觉（用户要的是移动端效果），
 * 并补出 Web 需要的三档。
 */
const shapes: ChatThemeShapes = {
  radiusSm: 8,
  radiusMd: 10,
  radiusLg: 14,
  radiusBubble: 16,
};

/**
 * 亮色配色。
 *
 * 以手机端为基准：它是用户认可的观感。Web 原先那套（Lobe 风格）在同一批
 * 语义位置上换成了这些值——注意 Web 的 --color-* 变量名不变，
 * 只是取值来源换成了这里，所以 CSS 不需要改。
 */
const lightColors: ChatThemeColors = {
  layout: '#f7f7f8',
  container: '#ffffff',
  containerSecondary: '#fbfbfc',
  elevated: '#ffffff',
  spotlight: '#e9ebef',

  text: '#111113',
  textSecondary: '#4b5563',
  textTertiary: '#9ca3af',
  textQuaternary: '#c0c4cc',

  border: '#e4e6ea',
  borderSecondary: '#eef0f2',
  fill: 'rgba(17, 17, 19, 0.12)',
  fillSecondary: 'rgba(17, 17, 19, 0.06)',
  fillTertiary: 'rgba(17, 17, 19, 0.03)',
  fillQuaternary: 'rgba(17, 17, 19, 0.015)',

  primary: '#111113',
  primaryHover: '#000000',
  onPrimary: '#ffffff',
  primaryBg: 'rgba(17, 17, 19, 0.06)',

  success: '#1a7f45',
  successBg: 'rgba(26, 127, 69, 0.1)',
  warning: '#a15c00',
  warningBg: 'rgba(161, 92, 0, 0.12)',
  error: '#c4342b',
  errorBg: 'rgba(196, 52, 43, 0.1)',
  info: '#1d4ed8',
  infoBg: 'rgba(29, 78, 216, 0.1)',

  link: '#1d4ed8',
  purple: '#7c3aed',
  cyan: '#0e7490',
};

/** 暗色配色：与手机端逐值一致。 */
const darkColors: ChatThemeColors = {
  layout: '#0b0b0d',
  container: '#151517',
  containerSecondary: '#101012',
  elevated: '#1c1c20',
  spotlight: '#2a2a30',

  text: '#f5f5f7',
  textSecondary: '#b4b4bd',
  textTertiary: '#7c7c88',
  textQuaternary: '#585864',

  border: '#2a2a2f',
  borderSecondary: '#212125',
  fill: 'rgba(245, 245, 247, 0.16)',
  fillSecondary: 'rgba(245, 245, 247, 0.1)',
  fillTertiary: 'rgba(245, 245, 247, 0.06)',
  fillQuaternary: 'rgba(245, 245, 247, 0.02)',

  primary: '#f5f5f7',
  primaryHover: '#ffffff',
  onPrimary: '#111113',
  primaryBg: 'rgba(245, 245, 247, 0.06)',

  success: '#4ac26b',
  successBg: 'rgba(74, 194, 107, 0.12)',
  warning: '#e3b341',
  warningBg: 'rgba(227, 179, 65, 0.14)',
  error: '#ff7b72',
  errorBg: 'rgba(255, 123, 114, 0.14)',
  info: '#82aaff',
  infoBg: 'rgba(130, 170, 255, 0.12)',

  link: '#82aaff',
  purple: '#c792ea',
  cyan: '#67e8f9',
};

export const CHAT_THEME_LIGHT: ChatTheme = { dark: false, colors: lightColors, shapes };
export const CHAT_THEME_DARK: ChatTheme = { dark: true, colors: darkColors, shapes };

/** chatThemeFor 按是否为暗色取主题。 */
export function chatThemeFor(dark: boolean): ChatTheme {
  return dark ? CHAT_THEME_DARK : CHAT_THEME_LIGHT;
}

/**
 * themeCssVariables 把主题展开成 CSS 变量表。
 *
 * Web 端用它覆盖 tokens.css：变量名沿用既有 `--color-*` / `--radius-*`，
 * 这样几十个 CSS 文件不需要改一行——只换取值来源。
 *
 * 键与值的对应关系写成显式映射而不是字符串拼装：拼错了不会报错，
 * 只会让某个地方悄悄用默认值。
 */
export function themeCssVariables(theme: ChatTheme): Record<string, string> {
  const c = theme.colors;
  const s = theme.shapes;
  return {
    '--color-bg-layout': c.layout,
    '--color-bg-container': c.container,
    '--color-bg-container-secondary': c.containerSecondary,
    '--color-bg-elevated': c.elevated,
    '--color-bg-spotlight': c.spotlight,

    '--color-text': c.text,
    '--color-text-secondary': c.textSecondary,
    '--color-text-tertiary': c.textTertiary,
    '--color-text-quaternary': c.textQuaternary,

    '--color-border': c.border,
    '--color-border-secondary': c.borderSecondary,
    '--color-fill': c.fill,
    '--color-fill-secondary': c.fillSecondary,
    '--color-fill-tertiary': c.fillTertiary,
    '--color-fill-quaternary': c.fillQuaternary,

    '--color-primary': c.primary,
    '--color-primary-hover': c.primaryHover,
    '--color-primary-foreground': c.onPrimary,
    '--color-primary-bg': c.primaryBg,

    '--color-success': c.success,
    '--color-success-bg': c.successBg,
    '--color-warning': c.warning,
    '--color-warning-bg': c.warningBg,
    '--color-error': c.error,
    '--color-error-bg': c.errorBg,
    '--color-info': c.info,
    '--color-info-bg': c.infoBg,

    '--color-link': c.link,
    '--color-purple': c.purple,
    '--color-cyan': c.cyan,

    '--radius-sm': `${s.radiusSm}px`,
    '--radius-md': `${s.radiusMd}px`,
    '--radius-lg': `${s.radiusLg}px`,
    '--radius-bubble': `${s.radiusBubble}px`,
  };
}
