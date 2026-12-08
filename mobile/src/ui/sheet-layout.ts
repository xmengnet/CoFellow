// 弹层在宽屏下的容器样式。
//
// 手机上是「贴底抽屉」：底部弹出、铺满可用宽度，符合单手操作习惯。
// 平板/横屏下铺满宽度会得到一条横贯屏幕的超宽抽屉，内容稀疏、点击目标离手很远，
// 因此改成居中的浮卡（与 cindy 的 modalLayout 同一思路：宽屏浮动、窄屏贴底）。
//
// 只提供样式，不改变任何弹层的内容与交互：各弹层把 backdrop/sheet 两段样式
// 换成这里返回的值即可。

import { StyleSheet } from 'react-native';

import { SHEET_MAX_WIDTH } from './breakpoints';
import { useViewport } from './use-viewport';

export interface SheetLayout {
  /** 是否走宽屏浮卡形态。 */
  floating: boolean;
  /** 遮罩层样式：浮卡时居中，窄屏时贴底。 */
  backdrop: object;
  /** 卡片样式：浮卡时限宽 + 圆角全包，窄屏时保持原来的底部抽屉外观。 */
  sheet: object;
}

/**
 * useSheetLayout 返回当前视口下的弹层容器样式。
 *
 * 判定只看宽高：横屏（即使手机）也算「宽屏」——横屏底部抽屉会占掉
 * 大半屏且键盘一弹就没空间，浮卡反而更好用。
 */
export function useSheetLayout(): SheetLayout {
  const { width, height } = useViewport();
  const floating = width >= 600 || width > height;

  if (!floating) {
    return {
      floating,
      backdrop: { flex: 1, justifyContent: 'flex-end', backgroundColor: 'rgba(0,0,0,0.45)' },
      sheet: {},
    };
  }

  return {
    floating,
    backdrop: {
      flex: 1,
      justifyContent: 'center',
      alignItems: 'center',
      padding: 20,
      backgroundColor: 'rgba(0,0,0,0.45)',
    },
    sheet: {
      width: '100%',
      maxWidth: SHEET_MAX_WIDTH,
      // 浮卡自带四角圆角与描边：底部抽屉只圆上面两角，浮起来后下面两角会变成直角。
      borderRadius: 16,
      // 最高不超过可用高度的 80%：留出的空白保证遮罩仍可点（点遮罩关闭）。
      maxHeight: '80%',
    },
  };
}

/** 浮卡形态下需要覆盖的圆角：底部抽屉的 borderTopLeft/RightRadius 会与 borderRadius 冲突。 */
export const floatingRadiusOverrides = StyleSheet.create({
  sheet: {
    borderTopLeftRadius: 16,
    borderTopRightRadius: 16,
    borderBottomLeftRadius: 16,
    borderBottomRightRadius: 16,
  },
});
