// Markdown 渲染：marked 解析成 token，自绘成 RN 组件。
//
// 为什么不用现成的 RN markdown 库：agent 的输出里表格、代码块、嵌套列表
// 占大头，现成库要么不支持表格，要么样式不可控。自绘的成本比调库低。
// Mermaid / KaTeX 在 M2 之后单独处理（先按代码块展示）。

import * as Clipboard from 'expo-clipboard';
import * as Haptics from 'expo-haptics';
import { marked } from 'marked';
import {
  createContext,
  memo,
  useContext,
  useMemo,
  useState,
  type ReactNode,
} from 'react';
import { Linking, Platform, Pressable, ScrollView, StyleSheet, Text, View } from 'react-native';

import type { Citation } from '../api/types';
import { applyCitations, applyKnowledgeCitations } from './citations';
import { highlightCode, codeLanguage } from './highlight';
import { isHorizontallyScrollable } from './horizontal-scroll';
import { MermaidBlock } from './mermaid';
import { isMermaidLang } from './mermaid-html';
import { usePreferencesStore } from '../settings/preferences';
import type { Theme } from '../ui/theme';

const MONO = Platform.select({ ios: 'Menlo', android: 'monospace', default: 'monospace' });

/**
 * MarkdownFileLinkContext 让聊天页接管本地文件链接（工作区路径 / file://）。
 * 返回 true 表示已由页面打开文件预览，不再交给系统浏览器。
 */
export const MarkdownFileLinkContext = createContext<((href: string) => boolean) | null>(null);

// marked 的 Token 联合类型在版本间会漂移；这里用一个宽松结构 + type 分派，
// 避免为了类型体操把渲染逻辑写得难读。所有未知类型都按文本/raw 兜底。
type Tok = {
  type: string;
  raw?: string;
  text?: string;
  tokens?: Tok[];
  items?: Tok[];
  ordered?: boolean;
  start?: number;
  depth?: number;
  lang?: string;
  href?: string;
  lang2?: string;
  header?: Tok[];
  rows?: Tok[][];
  [key: string]: unknown;
};

export const Markdown = memo(function Markdown({
  text,
  theme,
  citations,
}: {
  text: string;
  theme: Theme;
  /**
   * 正文引用角标（服务端联网返回的 annotations）。
   * 在这里插而不是在上游拼字符串：正文要保持原样（复制、搜索、回放都读它），
   * 只有渲染这一层需要 [n](url)。
   */
  citations?: Citation[];
}) {
  // 字号来自本地偏好：Markdown 是聊天正文的唯一入口，在这里读一次即可，
  // 不必让每个调用方都把字号一路传下来。
  const fontSize = usePreferencesStore((s) => s.chatFontSize);
  const codeFontSize = usePreferencesStore((s) => s.codeFontSize);
  const source = useMemo(
    () => applyKnowledgeCitations(applyCitations(text ?? '', citations)),
    [text, citations],
  );
  const tokens = useMemo(() => marked.lexer(source, { gfm: true, breaks: true }) as unknown as Tok[], [source]);
  return (
    <View style={{ gap: 8 }}>
      {tokens.map((token, i) => (
        <Block
          key={i}
          token={token}
          theme={theme}
          depth={0}
          fontSize={fontSize}
          codeFontSize={codeFontSize}
        />
      ))}
    </View>
  );
});

function Block({
  token,
  theme,
  depth,
  fontSize,
  codeFontSize,
}: {
  token: Tok;
  theme: Theme;
  depth: number;
  fontSize: number;
  codeFontSize: number;
}) {
  switch (token.type) {
    case 'space':
      return null;

    case 'heading': {
      const level = Number((token as { depth?: number }).depth ?? 1);
      const size =
        level <= 1
          ? fontSize + 7
          : level === 2
            ? fontSize + 5
            : level === 3
              ? fontSize + 3
              : fontSize + 1;
      return (
        <Text
          selectable
          style={{
            color: theme.text,
            fontSize: size,
            fontWeight: '700',
            marginTop: level <= 2 ? 10 : 6,
            lineHeight: Math.round(size * 1.35),
          }}
        >
          {renderInline(token.tokens, theme, codeFontSize)}
        </Text>
      );
    }

    case 'paragraph':
      // selectable：正文支持长按选中（原生选择手柄 + 系统复制菜单）。
      // 移动端做不了「选区 → 辅助对话」的浮层，但长按选中复制是基础能力。
      return (
        <Text
          selectable
          style={{ color: theme.text, fontSize, lineHeight: Math.round(fontSize * 1.53) }}
        >
          {renderInline(token.tokens, theme, codeFontSize)}
        </Text>
      );

    case 'code':
      return isMermaidLang(token.lang) ? (
        <MermaidBlock code={(token.text ?? '').replace(/\n$/, '')} theme={theme} />
      ) : (
        <CodeBlock token={token} theme={theme} codeFontSize={codeFontSize} />
      );

    case 'blockquote':
      return (
        <View style={{ borderLeftWidth: 2, borderLeftColor: theme.border, paddingLeft: 10, gap: 6 }}>
          {(token.tokens ?? []).map((child, i) => (
            <Block
              key={i}
              token={child}
              theme={theme}
              depth={depth}
              fontSize={fontSize}
              codeFontSize={codeFontSize}
            />
          ))}
        </View>
      );

    case 'list':
      return (
        <ListBlock
          token={token}
          theme={theme}
          depth={depth}
          fontSize={fontSize}
          codeFontSize={codeFontSize}
        />
      );

    case 'table':
      return <TableBlock token={token} theme={theme} fontSize={fontSize} codeFontSize={codeFontSize} />;

    case 'hr':
      return <View style={{ height: StyleSheet.hairlineWidth, backgroundColor: theme.border, marginVertical: 4 }} />;

    case 'html':
      // agent 偶尔输出 <details>/<summary> 之类的 HTML；RN 渲染不了，
      // 原样给出（等宽、次要色），保证信息不丢。
      return (
        <Text
          selectable
          style={{
            color: theme.textSecondary,
            fontSize: Math.max(10, fontSize - 3),
            fontFamily: MONO,
          }}
        >
          {(token.raw ?? '').trim()}
        </Text>
      );

    default:
      if (token.tokens) {
        return (
          <Text
            selectable
            style={{ color: theme.text, fontSize, lineHeight: Math.round(fontSize * 1.53) }}
          >
            {renderInline(token.tokens, theme, codeFontSize)}
          </Text>
        );
      }
      return token.raw ? (
        <Text
          selectable
          style={{ color: theme.text, fontSize, lineHeight: Math.round(fontSize * 1.53) }}
        >
          {token.raw}
        </Text>
      ) : null;
  }
}

function ListBlock({
  token,
  theme,
  depth,
  fontSize,
  codeFontSize,
}: {
  token: Tok;
  theme: Theme;
  depth: number;
  fontSize: number;
  codeFontSize: number;
}) {
  const items = token.items ?? [];
  const start = Number(token.start ?? 1);
  const lineHeight = Math.round(fontSize * 1.47);
  return (
    <View style={{ gap: 4, paddingLeft: depth > 0 ? 14 : 0 }}>
      {items.map((item, idx) => {
        const marker = token.ordered ? `${start + idx}.` : '•';
        const children = item.tokens ?? [];
        return (
          <View key={idx} style={{ flexDirection: 'row', gap: 6 }}>
            <Text
              style={{
                color: theme.textTertiary,
                fontSize,
                lineHeight,
                minWidth: token.ordered ? 20 : 10,
              }}
            >
              {marker}
            </Text>
            <View style={{ flex: 1, gap: 4 }}>
              {children.map((child, i) => {
                if (child.type === 'text' && child.tokens) {
                  return (
                    <Text key={i} selectable style={{ color: theme.text, fontSize, lineHeight }}>
                      {renderInline(child.tokens, theme, codeFontSize)}
                    </Text>
                  );
                }
                if (child.type === 'list') {
                  return (
                    <ListBlock
                      key={i}
                      token={child}
                      theme={theme}
                      depth={depth + 1}
                      fontSize={fontSize}
                      codeFontSize={codeFontSize}
                    />
                  );
                }
                return (
                  <Block
                    key={i}
                    token={child}
                    theme={theme}
                    depth={depth + 1}
                    fontSize={fontSize}
                    codeFontSize={codeFontSize}
                  />
                );
              })}
            </View>
          </View>
        );
      })}
    </View>
  );
}

function TableBlock({
  token,
  theme,
  fontSize,
  codeFontSize,
}: {
  token: Tok;
  theme: Theme;
  fontSize: number;
  codeFontSize: number;
}) {
  const header = token.header ?? [];
  const rows = token.rows ?? [];
  const cols = Math.max(header.length, ...rows.map((r) => r.length), 1);
  const cellSize = Math.max(11, fontSize - 2);

  // 固定列宽：表头与每一行必须共用同一组列宽，否则长内容会把某些行撑宽、
  // 右边框/竖线错位（旧实现的 minWidth 让每行各算各的）。按内容估算列宽
  // （CJK 记 2），限制在 72~240；整体超宽时由 HorizontalScroll 横向滚动。
  const colWidths = Array.from({ length: cols }, (_, index) => {
    let maxUnits = 0;
    for (const cell of [header[index], ...rows.map((row) => row[index])]) {
      if (!cell) continue;
      maxUnits = Math.max(maxUnits, visualWidth(inlinePlainText(cell.tokens)));
    }
    return Math.min(240, Math.max(72, maxUnits * 7 + 20));
  });
  const tableWidth = colWidths.reduce((sum, width) => sum + width, 0);

  // 外框只画上/左；每个单元格画右/下，拼成一张完整网格，避免相邻单元格
  // 各画一圈边框造成双线，也保证最右列一定有右边框。
  const cellStyle = {
    borderColor: theme.border,
    borderRightWidth: StyleSheet.hairlineWidth,
    borderBottomWidth: StyleSheet.hairlineWidth,
    paddingHorizontal: 8,
    paddingVertical: 6,
    justifyContent: 'center' as const,
  };
  const renderCell = (cell: Tok | undefined, index: number, isHeader: boolean) => (
    <View
      key={index}
      style={[
        cellStyle,
        { width: colWidths[index] },
        isHeader ? { backgroundColor: theme.fillSecondary } : null,
      ]}
    >
      <Text
        style={{
          color: theme.text,
          fontSize: cellSize,
          lineHeight: Math.round(cellSize * 1.45),
          fontWeight: isHeader ? '600' : '400',
        }}
      >
        {renderInline(cell?.tokens, theme, codeFontSize)}
      </Text>
    </View>
  );

  return (
    <HorizontalScroll>
      <View
        style={{
          width: tableWidth,
          borderTopWidth: StyleSheet.hairlineWidth,
          borderLeftWidth: StyleSheet.hairlineWidth,
          borderColor: theme.border,
          borderRadius: 8,
          overflow: 'hidden',
        }}
      >
        <View style={{ flexDirection: 'row' }}>
          {Array.from({ length: cols }, (_, index) => renderCell(header[index], index, true))}
        </View>
        {rows.map((row, rowIndex) => (
          <View key={rowIndex} style={{ flexDirection: 'row' }}>
            {Array.from({ length: cols }, (_, index) => renderCell(row[index], index, false))}
          </View>
        ))}
      </View>
    </HorizontalScroll>
  );
}

/** inlinePlainText 把行内 token 折成纯文本，只用于估算列宽。 */
function inlinePlainText(tokens: Tok[] | undefined): string {
  if (!tokens) return '';
  return tokens
    .map((token) => {
      if (token.tokens?.length) return inlinePlainText(token.tokens);
      return String(token.text ?? token.raw ?? '');
    })
    .join('');
}

/** visualWidth 估算显示宽度：CJK/全角按 2 个字符位计。 */
function visualWidth(text: string): number {
  let width = 0;
  for (const ch of text) {
    width += /[\u1100-\u115f\u2e80-\ua4cf\uac00-\ud7a3\uf900-\ufaff\ufe30-\ufe4f\uff00-\uff60\uffe0-\uffe6]/.test(
      ch,
    )
      ? 2
      : 1;
  }
  return width;
}

// HorizontalScroll 只在内容真的溢出时启用横向滚动。
//
// 小屏上代码块/表格如果无条件挂可滚动容器，从块上开始的竖向手势会被它
// 抢走（聊天页就滚不动）；nestedScrollEnabled 让 Android 把嵌套滚动交给
// 父列表处理，directionalLockEnabled 避免 iOS 的对角手势误判。
function HorizontalScroll({ children }: { children: ReactNode }) {
  const [viewport, setViewport] = useState(0);
  const [content, setContent] = useState(0);
  const scrollable = isHorizontallyScrollable(content, viewport);
  return (
    <View onLayout={(e) => setViewport(e.nativeEvent.layout.width)}>
      <ScrollView
        horizontal
        nestedScrollEnabled
        directionalLockEnabled
        scrollEnabled={scrollable}
        showsHorizontalScrollIndicator={scrollable}
        onContentSizeChange={(width) => setContent(width)}
      >
        {children}
      </ScrollView>
    </View>
  );
}

function CodeBlock({
  token,
  theme,
  codeFontSize,
}: {
  token: Tok;
  theme: Theme;
  codeFontSize: number;
}) {
  const code = (token.text ?? '').replace(/\n$/, '');
  const rawLang = (token.lang ?? '').trim();
  const lang = codeLanguage(rawLang);
  const spans = useMemo(() => highlightCode(code, rawLang), [code, rawLang]);

  const copy = async () => {
    await Clipboard.setStringAsync(code);
    void Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light);
  };

  return (
    <View style={[styles.codeCard, { backgroundColor: theme.fillSecondary, borderColor: theme.border }]}>
      <View style={[styles.codeHead, { borderBottomColor: theme.border }]}>
        <Text style={{ color: theme.textTertiary, fontSize: 11, fontFamily: MONO }}>
          {rawLang || 'text'}
          {rawLang && !lang ? '（未识别，按纯文本显示）' : ''}
        </Text>
        <Pressable accessibilityLabel="复制代码" onPress={() => void copy()} hitSlop={10}>
          <Text style={{ color: theme.textSecondary, fontSize: 12 }}>复制</Text>
        </Pressable>
      </View>
      <HorizontalScroll>
        <Text
          selectable
          style={{
            ...styles.codeText,
            fontSize: codeFontSize,
            lineHeight: Math.round(codeFontSize * 1.45),
          }}
        >
          {spans.map((span, i) => (
            <Text key={i} style={{ color: colorFor(span.cls, theme) }}>
              {span.text}
            </Text>
          ))}
        </Text>
      </HorizontalScroll>
    </View>
  );
}

/** colorFor 把 highlight.js 的语义类名映射成颜色。 */
export function colorFor(cls: string, theme: Theme): string {
  const key = cls.replace(/^hljs-/, '');
  switch (key) {
    case 'keyword':
    case 'literal':
    case 'built_in':
      return theme.dark ? '#c792ea' : '#8b3fb8';
    case 'string':
    case 'regexp':
    case 'char':
      return theme.dark ? '#c3e88d' : '#2e7d32';
    case 'number':
      return theme.dark ? '#f78c6c' : '#b45309';
    case 'comment':
    case 'quote':
      return theme.textTertiary;
    case 'title':
    case 'function':
    case 'section':
      return theme.dark ? '#82aaff' : '#1d4ed8';
    case 'attr':
    case 'attribute':
    case 'type':
    case 'class':
      return theme.dark ? '#ffcb6b' : '#92400e';
    case 'variable':
    case 'template-variable':
      return theme.dark ? '#f07178' : '#b91c1c';
    case 'meta':
      return theme.dark ? '#89ddff' : '#0e7490';
    default:
      return theme.text;
  }
}

/** MarkdownLink 先交给页面处理本地文件，再回落到系统浏览器。 */
function MarkdownLink({
  href,
  theme,
  children,
}: {
  href: string;
  theme: Theme;
  children: ReactNode;
}) {
  const openFile = useContext(MarkdownFileLinkContext);
  return (
    <Text
      style={{ color: theme.dark ? '#82aaff' : '#1d4ed8', textDecorationLine: 'underline' }}
      onPress={() => {
        if (!href) return;
        if (openFile?.(href)) return;
        void Linking.openURL(href);
      }}
    >
      {children}
    </Text>
  );
}

/** renderInline 把行内 token 渲染成可嵌套的 Text 片段。 */
function renderInline(tokens: Tok[] | undefined, theme: Theme, codeFontSize = 13): ReactNode[] {
  if (!tokens) return [];
  return tokens.map((token, i) => {
    switch (token.type) {
      case 'text':
        if (token.tokens?.length) {
          return (
            <InlineFragment key={i} tokens={token.tokens} theme={theme} codeFontSize={codeFontSize} />
          );
        }
        return <Text key={i}>{token.text ?? ''}</Text>;
      case 'escape':
        return <Text key={i}>{token.text ?? ''}</Text>;
      case 'strong':
        return (
          <InlineFragment
            key={i}
            tokens={token.tokens}
            theme={theme}
            codeFontSize={codeFontSize}
            style={{ fontWeight: '700' }}
          />
        );
      case 'em':
        return (
          <InlineFragment
            key={i}
            tokens={token.tokens}
            theme={theme}
            codeFontSize={codeFontSize}
            style={{ fontStyle: 'italic' }}
          />
        );
      case 'del':
        return (
          <InlineFragment
            key={i}
            tokens={token.tokens}
            theme={theme}
            codeFontSize={codeFontSize}
            style={{ textDecorationLine: 'line-through' }}
          />
        );
      case 'codespan':
        return (
          <Text
            key={i}
            style={{
              fontFamily: MONO,
              fontSize: Math.max(11, codeFontSize),
              color: theme.text,
              backgroundColor: theme.fillSecondary,
            }}
          >
            {` ${String(token.text ?? '')} `}
          </Text>
        );
      case 'link':
        return (
          <MarkdownLink key={i} href={String(token.href ?? '')} theme={theme}>
            {token.tokens ? renderInline(token.tokens, theme, codeFontSize) : String(token.text ?? '')}
          </MarkdownLink>
        );
      case 'image':
        // 图片不直接加载：agent 输出里的图片链接多为临时地址，失败时白框更难看。
        return (
          <Text key={i} style={{ color: theme.textSecondary }}>
            [图片] {String(token.href ?? '')}
          </Text>
        );
      case 'br':
        return <Text key={i}>{'\n'}</Text>;
      default:
        return token.raw ? <Text key={i}>{token.raw}</Text> : null;
    }
  });
}

function InlineFragment({
  tokens,
  theme,
  style,
  codeFontSize,
}: {
  tokens: Tok[] | undefined;
  theme: Theme;
  style?: object;
  codeFontSize: number;
}) {
  return <Text style={style}>{renderInline(tokens, theme, codeFontSize)}</Text>;
}

const styles = StyleSheet.create({
  codeCard: { borderWidth: StyleSheet.hairlineWidth, borderRadius: 10, overflow: 'hidden' },
  codeHead: {
    flexDirection: 'row',
    alignItems: 'center',
    justifyContent: 'space-between',
    paddingHorizontal: 10,
    paddingVertical: 6,
    borderBottomWidth: StyleSheet.hairlineWidth,
  },
  codeText: {
    fontFamily: MONO,
    padding: 10,
  },
});
