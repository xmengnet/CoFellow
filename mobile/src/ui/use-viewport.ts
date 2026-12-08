// 视口尺寸 hook：把 useWindowDimensions 收敛成布局需要的几个布尔量。
//
// 只做「订阅 + 派生」，不含任何样式：组件按 isTablet 选择布局分支，
// 具体的宽度上限、栏宽等常量放在 breakpoints.ts。

import { useWindowDimensions } from 'react-native';

import { isTabletSize } from './breakpoints';

export interface Viewport {
  width: number;
  height: number;
  /** 短边 >= 600dp：平板/折叠屏展开。 */
  isTablet: boolean;
  /** 宽 > 高：平板横屏时正文限宽最明显。 */
  isLandscape: boolean;
}

export function useViewport(): Viewport {
  const { width, height } = useWindowDimensions();
  return {
    width,
    height,
    isTablet: isTabletSize(width, height),
    isLandscape: width > height,
  };
}
