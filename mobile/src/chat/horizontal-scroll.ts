// 新建任务草稿页的横向滚动判定（纯函数，可单测）。
//
// 代码块/表格只在内容真的超出可视宽度时才横向滚动：短内容如果也挂一个
// 可滚动容器，会白白劫持从小屏窄块上开始的竖向手势，聊天列表就很难滚。

/** 1px 容差：布局宽度是浮点，别让舍入误差把手势劫持回来。 */
export const HORIZONTAL_SCROLL_TOLERANCE = 1;

/** isHorizontallyScrollable 报告内容是否超出可视宽度。 */
export function isHorizontallyScrollable(
  contentWidth: number,
  viewportWidth: number,
): boolean {
  if (!Number.isFinite(contentWidth) || !Number.isFinite(viewportWidth)) {
    return false;
  }
  return contentWidth > viewportWidth + HORIZONTAL_SCROLL_TOLERANCE;
}
