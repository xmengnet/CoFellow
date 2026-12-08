// 会话列表页（路由入口）。
//
// 两种形态共用同一个会话列表面板（src/sessions/sessions-screen.tsx）：
//   - 手机（短边 < 600dp）：整页就是列表，点会话 push 进聊天页；
//   - 平板（短边 >= 600dp）：左栏列表由根布局的 AdaptiveShell 常驻渲染，
//     这里是右栏——再画一份列表会让用户以为有两份不同的列表，所以画占位。

import { useFocusEffect } from 'expo-router';
import { useCallback, useState } from 'react';
import { SafeAreaView } from 'react-native-safe-area-context';

import { useTheme } from '../src/ui/theme';
import { DetailPlaceholder, useSplitLayout } from '../src/ui/adaptive-shell';
import { SessionsPanel } from '../src/sessions/sessions-screen';

export default function SessionsScreen() {
  const theme = useTheme();
  const split = useSplitLayout();
  // 被聊天页盖住时停止秒级轮询：面板的可见性现在由调用方告知。
  const [focused, setFocused] = useState(true);
  useFocusEffect(
    useCallback(() => {
      setFocused(true);
      return () => setFocused(false);
    }, []),
  );

  if (split) {
    return (
      <SafeAreaView
        style={{ flex: 1, backgroundColor: theme.layout }}
        // 右侧安全区由 AdaptiveShell 的右栏统一补，这里不重复声明。
        edges={['top', 'bottom']}
      >
        <DetailPlaceholder />
      </SafeAreaView>
    );
  }

  return (
    <SafeAreaView
      style={{ flex: 1, backgroundColor: theme.layout }}
      edges={['top', 'bottom']}
    >
      <SessionsPanel standalone focused={focused} />
    </SafeAreaView>
  );
}
