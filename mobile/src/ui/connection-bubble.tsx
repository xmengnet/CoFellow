// 全局连接气泡：桌面不可达时浮在所有页面顶部。
//
// 为什么放在根布局一份而不是各页面各写一条：
//   - 断线是整条链路的状态，列表/聊天/设置都要表达；
//   - 页面各写会自相矛盾（聊天页显示重连、列表页还绿着）；
//   - 重连是自动的，提示只该是背景信息，不该占用页面布局。
//
// 视觉：顶部居中的圆角胶囊 + 转圈，滑入淡出；pointerEvents="none"，
// 不拦触摸——用户仍然可以翻列表、看历史消息。

import { useEffect, useRef, useState } from 'react';
import { ActivityIndicator, Animated, StyleSheet, Text } from 'react-native';
import { useSafeAreaInsets } from 'react-native-safe-area-context';

import { useAppStore } from '../store/app';
import { useTheme } from './theme';

export function ConnectionBubble() {
  const theme = useTheme();
  const insets = useSafeAreaInsets();
  const status = useAppStore((s) => s.status);
  const online = useAppStore((s) => s.online);
  // 只在配对已就绪后表达「断了」；boot/connecting 有各自的整屏加载。
  const visible = status === 'ready' && !online;

  const anim = useRef(new Animated.Value(0)).current;
  const [mounted, setMounted] = useState(visible);

  useEffect(() => {
    if (visible) setMounted(true);
    Animated.timing(anim, {
      toValue: visible ? 1 : 0,
      duration: 200,
      useNativeDriver: true,
    }).start(({ finished }) => {
      if (finished && !visible) setMounted(false);
    });
  }, [visible, anim]);

  if (!mounted) return null;

  const translateY = anim.interpolate({ inputRange: [0, 1], outputRange: [-14, 0] });
  return (
    <Animated.View
      pointerEvents="none"
      accessibilityLiveRegion="polite"
      // 下移到标题栏下方：消息要显眼，但不能盖住主机名旁的在线圆点。
      style={[
        styles.wrap,
        { top: insets.top + 56, opacity: anim, transform: [{ translateY }] },
      ]}
    >
      <Animated.View
        style={[
          styles.bubble,
          {
            // 浅色用白卡片、深色用次级填充：都要能从页面底色里浮起来。
            backgroundColor: theme.dark ? theme.fillSecondary : theme.container,
            borderColor: theme.border,
            shadowColor: theme.dark ? '#000000' : '#111113',
          },
        ]}
      >
        <ActivityIndicator size="small" color={theme.textTertiary} />
        <Text style={{ color: theme.textSecondary, fontSize: 13 }}>连接中断，正在重连…</Text>
      </Animated.View>
    </Animated.View>
  );
}

const styles = StyleSheet.create({
  wrap: { position: 'absolute', left: 0, right: 0, alignItems: 'center' },
  bubble: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
    paddingHorizontal: 14,
    paddingVertical: 9,
    borderRadius: 999,
    borderWidth: StyleSheet.hairlineWidth,
    shadowOpacity: 0.14,
    shadowRadius: 10,
    shadowOffset: { width: 0, height: 3 },
    elevation: 4,
  },
});
