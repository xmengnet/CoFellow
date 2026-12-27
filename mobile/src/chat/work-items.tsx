// 过程渲染项：分组头、单条工具摘要、思考行。
//
// 对齐原版 ZCode 4.0 的三级结构（docs/ui/conversation-work-hierarchy-spec.md）：
//   - WorkGroup：组头「已执行 N 命令」，展开后组内单行摘要 + 左侧导线 + 限高滚动；
//   - ToolSummaryRow：单行「已执行 <标题>」，展开看命令/参数/输出；
//   - ReasoningRow：单行「思考」，展开看正文。
//
// 收起态不挂载详情：长历史里几十条工具的输出文本不应该参与布局。

import * as Clipboard from 'expo-clipboard';
import * as Haptics from 'expo-haptics';
import { useMemo, useState } from 'react';
import { Linking, Platform, Pressable, ScrollView, StyleSheet, Text, View } from 'react-native';
import {
  Brain,
  ChevronDown,
  Copy,
  FileText,
  ListTodo,
  Pencil,
  Search,
  Terminal,
} from 'lucide-react-native';

import { ArtifactStrip } from './artifact-strip';
import { bashInfo, bashLines, isBashTool } from '@shared/bash';
import { diffStats, isUnifiedDiffText } from '@shared/diff';
import { hasSearchCard, hostOf, parseSearchOutput } from './search-card';
import { DiffView } from './diff-view';
import type { ToolView } from '@shared/history';
import {
  formatGroupStatistics,
  groupIconCategory,
  toolActionLabel,
  toolCategory,
  toolTitle,
  type WorkCategory,
  type WorkEntry,
} from '@shared/work-groups';
import type { Theme } from '../ui/theme';
import { usePreferencesStore } from '../settings/preferences';

const MONO = Platform.select({ ios: 'Menlo', android: 'monospace', default: 'monospace' });

/**
 * 过程区字号：与正文同号（对齐桌面 workFontSize）。
 *
 * 层级靠颜色与字重表达，不靠逐级缩小字号：改造前组头 12 / 单条 12-13，
 * 和 15px 正文并排显得又小又碎。元数据（目录、计数、徽标）小一档。
 */
function useWorkFontSizes(): { main: number; meta: number } {
  const chat = usePreferencesStore((s) => s.chatFontSize);
  return { main: chat, meta: Math.max(11, chat - 2) };
}

/** 组内最大高度：约 16 行摘要，超出后组内滚动，不撑长整页。 */
const GROUP_MAX_HEIGHT = 360;

function CategoryIcon({
  category,
  color,
  size = 14,
}: {
  category: WorkCategory | 'reasoning';
  color: string;
  size?: number;
}) {
  switch (category) {
    case 'explore':
      return <Search color={color} size={size} />;
    case 'run':
      return <Terminal color={color} size={size} />;
    case 'change':
      return <Pencil color={color} size={size} />;
    case 'session':
      return <ListTodo color={color} size={size} />;
    default:
      return <Brain color={color} size={size} />;
  }
}

/** WorkGroup 是「已执行 N 命令」组头 + 组内单行摘要。 */
export function WorkGroup({
  entries,
  theme,
  sessionId,
  onPreviewImage,
  onOpenFile,
  running = false,
}: {
  entries: WorkEntry[];
  theme: Theme;
  sessionId: string;
  onPreviewImage: (uri: string, title: string) => void;
  onOpenFile: (path: string, tab?: 'file' | 'diff') => void;
  /** 该组是整轮尾组且轮仍在运行：收起时组头显示最后一条活动项，而不是统计。 */
  running?: boolean;
}) {
  const [open, setOpen] = useState(false);
  const fs = useWorkFontSizes();
  const statistics = useMemo(() => formatGroupStatistics(entries), [entries]);
  const category = useMemo(() => groupIconCategory(entries), [entries]);
  // 运行中收起时显示「执行中 <标题>」：统计数字会随每条命令跳动，
  // 用户更关心「现在在跑什么」。结构闭合后回到统计文案（与原版一致）。
  const active = entries[entries.length - 1];
  const activeLabel =
    active?.part.kind === 'tool'
      ? `${toolActionLabel(active.part.tool)} ${toolTitle(active.part.tool)}`
      : active?.part.kind === 'reasoning'
        ? '正在思考'
        : statistics;
  const headLabel = running && !open ? activeLabel : statistics;

  return (
    <View style={styles.group}>
      <Pressable
        accessibilityLabel={headLabel}
        accessibilityRole="button"
        accessibilityState={{ expanded: open }}
        onPress={() => setOpen((value) => !value)}
        style={styles.groupHead}
      >
        <CategoryIcon category={category} color={theme.textTertiary} />
        <Text
          numberOfLines={1}
          style={[styles.groupTitle, { color: theme.textSecondary, fontSize: fs.main }]}
        >
          {headLabel}
        </Text>
        <ChevronDown
          color={theme.textTertiary}
          size={14}
          style={{ transform: [{ rotate: open ? '180deg' : '0deg' }] }}
        />
      </Pressable>
      {open ? (
        <ScrollView
          nestedScrollEnabled
          showsVerticalScrollIndicator={false}
          style={[styles.groupBody, { borderLeftColor: theme.border }]}
          contentContainerStyle={styles.groupBodyContent}
        >
          {entries.map((entry, entryIndex) =>
            entry.part.kind === 'reasoning' ? (
              <ReasoningRow
                key={`r${entry.index}`}
                text={entry.part.text}
                theme={theme}
                streaming={running && entryIndex === entries.length - 1}
                durationMs={entry.part.durationMs}
              />
            ) : entry.part.kind === 'tool' ? (
              <ToolSummaryRow
                key={`t${entry.index}`}
                tool={entry.part.tool}
                theme={theme}
                sessionId={sessionId}
                onPreviewImage={onPreviewImage}
                onOpenFile={onOpenFile}
              />
            ) : null,
          )}
        </ScrollView>
      ) : null}
    </View>
  );
}

/** ReasoningRow 是单行「思考」，展开看正文。 */
export function ReasoningRow({
  text,
  theme,
  streaming = false,
  durationMs,
}: {
  text: string;
  theme: Theme;
  streaming?: boolean;
  /** 这段思考的耗时；历史消息没有该字段，降级为「持续了几秒」。 */
  durationMs?: number;
}) {
  const [open, setOpen] = useState(false);
  const fs = useWorkFontSizes();
  const label = streaming ? '正在思考' : '思考';
  const durationLabel = streaming
    ? ''
    : durationMs == null
      ? '持续了几秒'
      : `持续了 ${Math.max(1, Math.round(durationMs / 1000))} 秒`;

  return (
    <View>
      <Pressable
        accessibilityLabel={`${label} ${durationLabel}`.trim()}
        accessibilityRole="button"
        accessibilityState={{ expanded: open }}
        onPress={() => setOpen((value) => !value)}
        style={styles.rowHead}
      >
        <Brain color={theme.textTertiary} size={13} />
        <Text style={[styles.rowLabel, { color: theme.textTertiary, fontSize: fs.main }]}>
          {label}
        </Text>
        {durationLabel ? (
          <Text style={[styles.rowDuration, { color: theme.textTertiary, fontSize: fs.main }]}>
            {durationLabel}
          </Text>
        ) : null}
        <ChevronDown
          color={theme.textTertiary}
          size={14}
          style={{ transform: [{ rotate: open ? '180deg' : '0deg' }] }}
        />
      </Pressable>
      {open ? (
        <Text
          selectable
          style={[styles.reasoningText, { color: theme.textSecondary, fontSize: fs.main }]}
        >
          {text}
        </Text>
      ) : null}
    </View>
  );
}

/** ToolSummaryRow 是单行「已执行 <标题>」，展开看详情。 */
export function ToolSummaryRow({
  tool,
  theme,
  sessionId,
  onPreviewImage,
  onOpenFile,
}: {
  tool: ToolView;
  theme: Theme;
  sessionId: string;
  onPreviewImage: (uri: string, title: string) => void;
  onOpenFile: (path: string, tab?: 'file' | 'diff') => void;
}) {
  const [open, setOpen] = useState(false);
  const fs = useWorkFontSizes();
  const category = toolCategory(tool.name) ?? 'run';
  const title = useMemo(() => toolTitle(tool), [tool]);
  const action = toolActionLabel(tool);
  const failed = tool.status === 'error' || tool.isError;
  const running = tool.status === 'running';
  const actionColor = failed ? theme.error : running ? theme.textTertiary : theme.textTertiary;

  return (
    <View>
      <Pressable
        accessibilityLabel={`${action} ${title}`}
        accessibilityRole="button"
        accessibilityState={{ expanded: open }}
        onPress={() => setOpen((value) => !value)}
        style={styles.rowHead}
      >
        <CategoryIcon category={category} color={theme.textTertiary} size={13} />
        <Text style={[styles.rowLabel, { color: actionColor, fontSize: fs.main }]}>{action}</Text>
        <Text numberOfLines={1} style={[styles.rowTitle, { color: theme.text, fontSize: fs.main }]}>
          {title}
        </Text>
        <ChevronDown
          color={theme.textTertiary}
          size={14}
          style={{ transform: [{ rotate: open ? '180deg' : '0deg' }] }}
        />
      </Pressable>
      {open ? (
        <ToolDetail
          tool={tool}
          theme={theme}
          sessionId={sessionId}
          onPreviewImage={onPreviewImage}
          onOpenFile={onOpenFile}
        />
      ) : null}
    </View>
  );
}

/** ToolDetail 是展开后的详情：Bash 走命令 + 着色输出，其余走文件/参数/输出。 */
function ToolDetail({
  tool,
  theme,
  sessionId,
  onPreviewImage,
  onOpenFile,
}: {
  tool: ToolView;
  theme: Theme;
  sessionId: string;
  onPreviewImage: (uri: string, title: string) => void;
  onOpenFile: (path: string, tab?: 'file' | 'diff') => void;
}) {
  const fs = useWorkFontSizes();
  const codeFontSize = usePreferencesStore((s) => s.codeFontSize);
  const artifacts = (
    <ArtifactStrip
      sessionId={sessionId}
      callId={tool.callId}
      artifacts={tool.artifacts}
      theme={theme}
      onPreview={onPreviewImage}
    />
  );

  if (isBashTool(tool.name, tool.output)) {
    return (
      <View style={styles.detail}>
        <BashDetail tool={tool} theme={theme} />
        {tool.artifacts?.length ? artifacts : null}
      </View>
    );
  }

  // 搜索/抓取类工具走链接卡片：手机上看来源要点得开，原始文本只能读。
  // 解析失败（第三方 MCP 的格式）时回落到下面的通用参数/输出视图。
  if (isSearchTool(tool.name)) {
    const parsed = parseSearchOutput(tool.output);
    if (hasSearchCard(parsed)) {
      return (
        <View style={styles.detail}>
          <SearchResultCard parsed={parsed} theme={theme} />
          {tool.artifacts?.length ? artifacts : null}
        </View>
      );
    }
  }

  const filePath = toolFilePath(tool.input);
  const diffOutput = isUnifiedDiffText(tool.output, tool.name) || isFileTool(tool.name);
  const stats = diffOutput ? diffStats(tool.output) : null;

  return (
    <View style={styles.detail}>
      {stats ? (
        <Text style={{ color: theme.textTertiary, fontSize: fs.meta }}>
          +{stats.added} −{stats.removed}
        </Text>
      ) : null}
      {filePath ? (
        <Pressable
          onPress={() => onOpenFile(filePath, 'file')}
          style={[styles.fileRow, { borderColor: theme.border }]}
        >
          <FileText color={theme.textTertiary} size={13} />
          <Text
            numberOfLines={1}
            style={{ color: theme.textSecondary, fontSize: fs.main, flex: 1 }}
          >
            {filePath}
          </Text>
          <Text style={{ color: theme.link, fontSize: fs.meta }}>查看文件</Text>
        </Pressable>
      ) : null}
      {tool.input ? (
        <>
          <Text style={[styles.detailLabel, { color: theme.textTertiary, fontSize: fs.meta }]}>
            参数
          </Text>
          <ScrollView style={styles.inputScroll} nestedScrollEnabled>
            <Text
              selectable
              style={[styles.monoText, { color: theme.textSecondary, fontSize: codeFontSize }]}
            >
              {tool.input}
            </Text>
          </ScrollView>
        </>
      ) : null}
      {tool.output ? (
        <>
          <Text style={[styles.detailLabel, { color: theme.textTertiary, fontSize: fs.meta }]}>
            输出
          </Text>
          {diffOutput && isUnifiedDiffText(tool.output, tool.name) ? (
            <DiffView diff={tool.output} theme={theme} maxHeight={320} fontSize={codeFontSize} />
          ) : (
            <ScrollView style={styles.outputScroll} nestedScrollEnabled>
              <Text
                selectable
                style={[
                  styles.monoText,
                  { color: tool.isError ? theme.error : theme.textSecondary, fontSize: codeFontSize },
                ]}
              >
                {tool.output}
              </Text>
            </ScrollView>
          )}
        </>
      ) : null}
      {!tool.input && !tool.output ? (
        <Text style={[styles.monoText, { color: theme.textTertiary, fontSize: fs.meta }]}>
          没有输出
        </Text>
      ) : null}
      {tool.artifacts?.length ? artifacts : null}
    </View>
  );
}

/** isSearchTool 判断工具是否属于搜索/抓取（与 work-groups 的分类口径一致）。 */
function isSearchTool(name: string): boolean {
  const key = name.toLowerCase().replace(/[^a-z0-9]/g, '');
  return key === 'websearch' || key === 'webfetch' || key === 'fetch';
}

/**
 * SearchResultCard 渲染搜索结果：标题可点、副标题是域名、摘要最多两行。
 *
 * 不画「第 N 条」编号：桌面卡片也没有编号，编号只在正文角标里出现，
 * 两边一致用户才不会对不上。
 */
function SearchResultCard({
  parsed,
  theme,
}: {
  parsed: ReturnType<typeof parseSearchOutput>;
  theme: Theme;
}) {
  const fs = useWorkFontSizes();
  const open = (url: string) => {
    if (!url) return;
    void Linking.openURL(url).catch(() => {});
  };

  return (
    <View style={{ gap: 8 }}>
      {parsed.query ? (
        <Text numberOfLines={2} style={{ color: theme.textSecondary, fontSize: fs.main }}>
          {parsed.query}
          {parsed.source ? ` · ${parsed.source}` : ''}
        </Text>
      ) : null}

      {parsed.pageURL ? (
        <Pressable
          onPress={() => open(parsed.pageURL)}
          style={[styles.searchRow, { borderColor: theme.border }]}
        >
          <Text numberOfLines={2} style={{ color: theme.link, fontSize: fs.main }}>
            {parsed.pageTitle || parsed.pageURL}
          </Text>
          <Text numberOfLines={1} style={{ color: theme.textTertiary, fontSize: fs.meta }}>
            {hostOf(parsed.pageURL)}
          </Text>
        </Pressable>
      ) : null}

      {parsed.items.map((item) => (
        <Pressable
          key={item.url}
          onPress={() => open(item.url)}
          style={[styles.searchRow, { borderColor: theme.border }]}
        >
          <Text numberOfLines={2} style={{ color: theme.link, fontSize: fs.main }}>
            {item.title || item.url}
          </Text>
          <Text numberOfLines={1} style={{ color: theme.textTertiary, fontSize: fs.meta }}>
            {hostOf(item.url)}
          </Text>
          {item.snippet ? (
            <Text numberOfLines={2} style={{ color: theme.textSecondary, fontSize: fs.meta }}>
              {item.snippet}
            </Text>
          ) : null}
        </Pressable>
      ))}

      {parsed.notice ? (
        <Text style={{ color: theme.textTertiary, fontSize: fs.meta }}>{parsed.notice}</Text>
      ) : null}
    </View>
  );
}

/** BashDetail 是 Bash 展开后的命令与着色输出。 */
function BashDetail({ tool, theme }: { tool: ToolView; theme: Theme }) {
  const fs = useWorkFontSizes();
  const codeFontSize = usePreferencesStore((s) => s.codeFontSize);
  const info = useMemo(() => bashInfo(tool.input), [tool.input]);
  const lines = useMemo(() => bashLines(tool.output), [tool.output]);

  const copy = () => {
    if (!tool.output) return;
    void Clipboard.setStringAsync(tool.output).then(() =>
      Haptics.impactAsync(Haptics.ImpactFeedbackStyle.Light),
    );
  };

  return (
    <View style={styles.bashDetail}>
      {info.command ? (
        <Text selectable style={[styles.monoText, { color: theme.text, fontSize: codeFontSize }]}>
          $ {info.command}
        </Text>
      ) : null}
      {info.cwd ? (
        <Text
          numberOfLines={1}
          style={{ color: theme.textTertiary, fontSize: fs.meta, fontFamily: MONO }}
        >
          cwd: {info.cwd}
        </Text>
      ) : null}
      <View style={styles.outputHead}>
        <Text style={{ color: theme.textTertiary, fontSize: fs.meta }}>输出</Text>
        <Pressable onPress={copy} hitSlop={8} style={styles.copy}>
          <Copy color={theme.textTertiary} size={12} />
          <Text style={{ color: theme.textSecondary, fontSize: fs.meta }}>复制</Text>
        </Pressable>
      </View>
      {isUnifiedDiffText(tool.output, tool.name) ? (
        <DiffView diff={tool.output} theme={theme} maxHeight={320} fontSize={codeFontSize} />
      ) : lines.length ? (
        <ScrollView style={styles.outputScroll} nestedScrollEnabled showsVerticalScrollIndicator={false}>
          {lines.map((line, index) => (
            <Text
              key={`${index}:${line.kind}`}
              selectable
              style={{
                fontFamily: MONO,
                fontSize: codeFontSize,
                lineHeight: Math.round(codeFontSize * 1.45),
                color:
                  line.kind === 'error'
                    ? theme.error
                    : line.kind === 'warning'
                      ? theme.warning
                      : line.kind === 'command'
                        ? theme.link
                        : theme.textSecondary,
              }}
            >
              {line.text || ' '}
            </Text>
          ))}
        </ScrollView>
      ) : (
        <Text style={{ color: theme.textTertiary, fontSize: fs.meta }}>没有输出</Text>
      )}
    </View>
  );
}

/** isFileTool 判断工具是否以文件为操作对象（用于 diff 展示）。 */
function isFileTool(name: string): boolean {
  const key = name.toLowerCase().replace(/[^a-z0-9]/g, '');
  return ['read', 'readfile', 'write', 'writefile', 'edit', 'editfile', 'applypatch'].includes(key);
}

/** toolFilePath 从工具输入里取文件路径。 */
function toolFilePath(input: string): string {
  if (!input) return '';
  try {
    const value = JSON.parse(input);
    if (value && typeof value === 'object') {
      const record = value as Record<string, unknown>;
      for (const key of ['file_path', 'path']) {
        const candidate = record[key];
        if (typeof candidate === 'string' && candidate.trim()) return candidate.trim();
      }
    }
  } catch {
    // 非 JSON 输入没有可靠路径，交给详情里的参数区展示。
  }
  return '';
}

const styles = StyleSheet.create({
  searchRow: {
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 8,
    paddingHorizontal: 10,
    paddingVertical: 8,
    gap: 2,
  },
  group: { gap: 2 },
  groupHead: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 6,
    paddingVertical: 4,
  },
  groupTitle: { fontSize: 12, flexShrink: 1 },
  groupBody: {
    borderLeftWidth: StyleSheet.hairlineWidth,
    marginLeft: 6,
    paddingLeft: 10,
    maxHeight: GROUP_MAX_HEIGHT,
  },
  groupBodyContent: { gap: 2, paddingVertical: 2 },
  rowHead: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 6,
    paddingVertical: 4,
  },
  rowLabel: { fontSize: 12 },
  rowDuration: { fontSize: 12, opacity: 0.8 },
  rowTitle: { fontSize: 13, flex: 1 },
  reasoningText: { fontSize: 13, lineHeight: 20, paddingVertical: 4, paddingLeft: 19 },
  detail: {
    gap: 6,
    paddingLeft: 19,
    paddingBottom: 6,
  },
  bashDetail: { gap: 6 },
  detailLabel: { fontSize: 11 },
  fileRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 6,
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 8,
    paddingHorizontal: 8,
    paddingVertical: 6,
  },
  inputScroll: { maxHeight: 140 },
  outputScroll: { maxHeight: 320 },
  monoText: { fontFamily: MONO, fontSize: 12, lineHeight: 17 },
  outputHead: { flexDirection: 'row', alignItems: 'center', justifyContent: 'space-between' },
  copy: { flexDirection: 'row', alignItems: 'center', gap: 4 },
});
