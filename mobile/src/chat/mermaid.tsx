// Mermaid 单块渲染：WebView 内加载 mermaid，按内容高度回报给 RN。
//
// 为什么用 WebView：Mermaid 输出 SVG，RN 侧没有成熟且体积可接受的渲染器。
// 每块一个 WebView，只用于 ```mermaid 代码块；普通代码块仍走原生 CodeBlock。
//
// 离线/被墙时：脚本加载失败会在 WebView 里捕获并回传错误，组件回退成源码卡片，
// 不让一条消息卡住整页。

import { memo, useMemo, useState } from 'react';
import { Platform, Pressable, StyleSheet, Text, View } from 'react-native';
import { WebView } from 'react-native-webview';

import { mermaidHtml } from './mermaid-html';
import type { Theme } from '../ui/theme';

const MONO = Platform.select({ ios: "Menlo", android: "monospace", default: "monospace" });

/** MermaidBlock 渲染一个 ```mermaid 代码块；失败时回退成可复制的源码卡。 */
export const MermaidBlock = memo(function MermaidBlock({
  code,
  theme,
}: {
  code: string;
  theme: Theme;
}) {
  const [height, setHeight] = useState(120);
  const [failed, setFailed] = useState<string | null>(null);
  const html = useMemo(() => mermaidHtml(code, theme.dark), [code, theme.dark]);

  if (failed) {
    return (
      <View style={[styles.card, { backgroundColor: theme.fillSecondary, borderColor: theme.border }]}>
        <View style={[styles.head, { borderBottomColor: theme.border }]}>
          <Text style={{ color: theme.textTertiary, fontSize: 11, fontFamily: MONO }}>
            mermaid（渲染失败，已回退源码）
          </Text>
        </View>
        <Text selectable style={[styles.source, { color: theme.textSecondary }]}>
          {code}
        </Text>
      </View>
    );
  }

  return (
    <View style={[styles.card, { backgroundColor: theme.fillSecondary, borderColor: theme.border }]}>
      <View style={[styles.head, { borderBottomColor: theme.border }]}>
        <Text style={{ color: theme.textTertiary, fontSize: 11, fontFamily: MONO }}>mermaid</Text>
        <Pressable accessibilityLabel="查看源码" onPress={() => setFailed('手动查看源码')} hitSlop={10}>
          <Text style={{ color: theme.textSecondary, fontSize: 12 }}>源码</Text>
        </Pressable>
      </View>
      <WebView
        originWhitelist={['*']}
        source={{ html }}
        style={{ height, backgroundColor: 'transparent' }}
        containerStyle={{ backgroundColor: 'transparent' }}
        javaScriptEnabled
        domStorageEnabled
        scrollEnabled={false}
        setBuiltInZoomControls={false}
        onMessage={(event) => {
          const data = event.nativeEvent.data;
          if (data.startsWith('err:')) {
            setFailed(data.slice(4));
            return;
          }
          const next = Number(data);
          if (Number.isFinite(next) && next > 0) {
            setHeight(Math.min(Math.max(next, 80), 720));
          }
        }}
        onError={() => setFailed('WebView 加载失败')}
      />
    </View>
  );
});

const styles = StyleSheet.create({
  card: { borderRadius: 10, borderWidth: StyleSheet.hairlineWidth, overflow: 'hidden' },
  head: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    paddingHorizontal: 10,
    paddingVertical: 6,
    borderBottomWidth: StyleSheet.hairlineWidth,
  },
  source: { fontFamily: MONO, fontSize: 12, lineHeight: 17, padding: 10 },
});
