// 平板双栏：左栏常驻会话列表，右侧是导航栈（聊天/设置）。
//
// 为什么放在根布局而不是某个页面里：左栏要在「聊天页盖住列表」时仍然可见，
// 唯一的位置就是导航栈外层。窄屏下这个组件直接透传 children，行为与以前一致。
//
// 左栏渲染在导航屏之外，因此：
//   - 不能用 useFocusEffect 判断可见性（无 navigation 上下文），可见性由这里算；
//   - 不能自己 Redirect 整页（会把整个应用跳走），配对/连接态由导航栈内的页面处理，
//     所以双栏只在 status === 'ready' 时启用；
//   - 行点击走 router.replace，避免返回栈随点击无限增长。
//
// 安全区只由左栏自己吃：右栏里各页面本来就有自己的 SafeAreaView，
// 外层再包一层会让上下内边距叠加成两倍。

import { usePathname } from 'expo-router';
import type { ReactNode } from 'react';
import { StyleSheet, Text, View } from 'react-native';
import { useSafeAreaInsets } from 'react-native-safe-area-context';

import { SessionsPanel } from '../sessions/sessions-screen';
import { useAppStore } from '../store/app';
import { activeSessionFromPath, LIST_PANE_WIDTH } from './breakpoints';
import { useTheme } from './theme';
import { useViewport } from './use-viewport';

/**
 * useSplitLayout 是「此刻是否走双栏」的唯一判据。
 *
 * 根布局（外壳）与各页面（要不要隐藏返回键、要不要渲染占位）必须用同一份
 * 判断，否则会出现「左边有列表、右边还画了一份列表」这种错位。
 */
export function useSplitLayout(): boolean {
  const { isTablet } = useViewport();
  const status = useAppStore((s) => s.status);
  return isTablet && status === 'ready';
}

// 供测试与调用方复用的纯逻辑：路径 → 高亮会话。
export { activeSessionFromPath };

export function AdaptiveShell({ children }: { children: ReactNode }) {
  const split = useSplitLayout();
  // 窄屏、或尚未连上桌面（配对/连接/待批准由导航栈内的页面整页处理）：
  // 保持原来的全屏单页形态，零行为变化。
  if (!split) return <>{children}</>;
  return <SplitShell>{children}</SplitShell>;
}

/** 只在平板宽度且已连上时挂载：其它情况根本不会走到这里。 */
function SplitShell({ children }: { children: ReactNode }) {
  const theme = useTheme();
  const insets = useSafeAreaInsets();
  const pathname = usePathname();
  const activeSessionId = activeSessionFromPath(pathname);

  return (
    <View style={[styles.root, { backgroundColor: theme.layout }]}>
      <View
        style={[
          styles.listPane,
          {
            width: LIST_PANE_WIDTH,
            borderRightColor: theme.border,
            // 左栏自己吃安全区：上下不让状态栏/手势条压住列表，
            // 左侧避开横屏时的挖孔/圆角。
            paddingTop: insets.top,
            paddingBottom: insets.bottom,
            paddingLeft: insets.left,
          },
        ]}
      >
        {/*
          左栏常驻可见：用户随时可能扫一眼别处有没有跑完，
          因此轮询不受右栏停在哪个页面影响，focused 恒为 true。
        */}
        <SessionsPanel docked activeSessionId={activeSessionId} focused />
      </View>

      {/*
        右栏：导航栈。上下安全区由各页面自己的 SafeAreaView 承担，
        这里只补右侧——横屏时挖孔/圆角可能落在右侧，而页面统一只声明了
        上下边（左侧已由左栏吃掉），不补的话正文会被挖孔压住。
      */}
      <View style={[styles.detailPane, { paddingRight: insets.right }]}>
        {children}
      </View>
    </View>
  );
}

/**
 * 双栏下右栏停在列表路由时的占位。
 *
 * 左栏已经画了列表，右栏再画一份会让用户以为「有两份不同的列表」。
 */
export function DetailPlaceholder() {
  const theme = useTheme();
  return (
    <View style={styles.placeholder} accessibilityLabel="从左侧选择一个任务">
      <View style={[styles.placeholderTile, { borderColor: theme.border }]}>
        <View style={[styles.placeholderLine, { backgroundColor: theme.border, width: 18 }]} />
        <View style={[styles.placeholderLine, { backgroundColor: theme.border, width: 26 }]} />
        <View style={[styles.placeholderLine, { backgroundColor: theme.border, width: 14 }]} />
      </View>
      <Text style={{ color: theme.textTertiary, fontSize: 14, marginTop: 14 }}>
        从左侧选择一个任务
      </Text>
    </View>
  );
}

const styles = StyleSheet.create({
  root: { flex: 1, flexDirection: 'row' },
  listPane: { borderRightWidth: StyleSheet.hairlineWidth },
  detailPane: { flex: 1 },
  placeholder: { flex: 1, alignItems: 'center', justifyContent: 'center' },
  placeholderTile: {
    width: 64,
    height: 52,
    borderRadius: 12,
    borderWidth: StyleSheet.hairlineWidth,
    alignItems: 'center',
    justifyContent: 'center',
    gap: 5,
  },
  placeholderLine: { height: 3, borderRadius: 2 },
});
