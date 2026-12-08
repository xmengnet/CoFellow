// Git 图谱面板（手机端）。
//
// 对应桌面端 internal/ui/git_graph.go 的弹窗：左列自绘泳道与节点，
// 右列提交行（主题 / 时间 / 作者 / 短哈希），点击行展开详情，滚到底自动翻页。
//
// 数据来自 /api/git/graph（与桌面同一份读取代码），布局用 ../chat/graph
// 里与 Go 端等价的算法，所以两端的泳道形状一致。

import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  ActivityIndicator,
  FlatList,
  Modal,
  Pressable,
  ScrollView,
  StyleSheet,
  Text,
  View,
} from 'react-native';
import { useSafeAreaInsets } from 'react-native-safe-area-context';
import Svg, { Circle, Path } from 'react-native-svg';
import { GitGraph, RefreshCw, Tag, X } from 'lucide-react-native';

import type { Client } from '../api/client';
import type { GraphCommit } from '../chat/graph';
import { buildGraph, shortHash } from '../chat/graph';
import type { Theme } from '../ui/theme';
import { floatingRadiusOverrides, useSheetLayout } from '../ui/sheet-layout';

const PAGE_SIZE = 50;
const ROW_HEIGHT = 42;
const GRAPH_COLUMN_MIN = 56;
const LOAD_MORE_THRESHOLD = 120;

/**
 * 泳道配色。刻意不用 theme.primary：它是近黑/近白，画出来主分支会和背景糊在一起。
 * 与桌面端同一套语义色（Info / Purple / Success / Warning）。
 */
const LANE_COLORS = ['#4cb3ff', '#bd54c6', '#4ac26b', '#e3b341'];

export function laneColor(lane: number): string {
  const i = ((lane % LANE_COLORS.length) + LANE_COLORS.length) % LANE_COLORS.length;
  return LANE_COLORS[i]!;
}

export interface GitGraphSheetProps {
  visible: boolean;
  /** 连接尚未建立时为 null：此时面板不渲染请求，直接显示空态。 */
  client: Client | null;
  /** 仓库目录；空则用桌面当前工作区。 */
  workspacePath?: string;
  theme: Theme;
  onClose: () => void;
}

interface GraphState {
  commits: GraphCommit[];
  hasMore: boolean;
  loading: boolean;
  refreshing: boolean;
  loaded: boolean;
  error: string;
  selected: string;
  expanded: string;
}

function emptyState(): GraphState {
  return {
    commits: [],
    hasMore: false,
    loading: false,
    refreshing: false,
    loaded: false,
    error: '',
    selected: '',
    expanded: '',
  };
}

export function GitGraphSheet({
  visible,
  client,
  workspacePath,
  theme,
  onClose,
}: GitGraphSheetProps) {
  const insets = useSafeAreaInsets();
  const layout = useSheetLayout();
  const [state, setState] = useState<GraphState>(emptyState);
  // 关闭/重开、换目录都会让 generation 前进；旧请求的回包直接丢弃。
  const generation = useRef(0);

  const load = useCallback(
    async (skip: number, replace: boolean) => {
      if (!client) {
        setState((prev) => ({ ...prev, loading: false, loaded: true }));
        return;
      }
      const gen = generation.current;
      setState((prev) => ({ ...prev, loading: true, error: '' }));
      try {
        const result = await client.getGitGraph({ workspacePath, skip, max: PAGE_SIZE });
        if (gen !== generation.current) return;
        // 服务端可能回 commits: null（非仓库/无提交），统一折成空数组。
        const page = result.commits ?? [];
        setState((prev) => {
          const commits = replace ? page : [...prev.commits, ...page];
          return {
            ...prev,
            commits,
            hasMore: result.hasMore,
            loading: false,
            loaded: true,
            selected: replace ? (page[0]?.hash ?? '') : prev.selected,
            expanded: replace ? '' : prev.expanded,
          };
        });
      } catch (err) {
        if (gen !== generation.current) return;
        setState((prev) => ({
          ...prev,
          loading: false,
          loaded: true,
          error: err instanceof Error ? err.message : String(err),
        }));
      }
    },
    [client, workspacePath],
  );

  useEffect(() => {
    if (!visible) {
      // 关闭即作废在途请求，下次打开重新加载。
      generation.current += 1;
      return;
    }
    generation.current += 1;
    setState(emptyState());
    void load(0, true);
  }, [visible, load]);

  const refresh = useCallback(() => {
    generation.current += 1;
    void load(0, true);
  }, [load]);

  const graph = useMemo(
    () => buildGraph(state.commits, { rowHeight: ROW_HEIGHT, laneGap: 18, lanePadding: 16, topPadding: ROW_HEIGHT / 2 }),
    [state.commits],
  );

  const graphWidth = Math.max(graph.width + 12, GRAPH_COLUMN_MIN);

  const toggleExpanded = useCallback((hash: string) => {
    setState((prev) => ({
      ...prev,
      selected: hash,
      expanded: prev.expanded === hash ? '' : hash,
    }));
  }, []);

  const loadMoreIfNeeded = useCallback(
    (offsetY: number, contentHeight: number, layoutHeight: number) => {
      if (!state.hasMore || state.loading) return;
      const remaining = contentHeight - offsetY - layoutHeight;
      if (remaining <= LOAD_MORE_THRESHOLD) void load(state.commits.length, false);
    },
    [state.hasMore, state.loading, state.commits.length, load],
  );

  return (
    <Modal visible={visible} transparent animationType="slide" onRequestClose={onClose}>
      <View style={layout.backdrop}>
        <Pressable style={StyleSheet.absoluteFill} onPress={onClose} accessibilityLabel="关闭" />
        <View
          style={[
            styles.sheet,
            layout.sheet,
            layout.floating && floatingRadiusOverrides.sheet,
            {
              backgroundColor: theme.container,
              borderColor: theme.border,
              paddingBottom: layout.floating ? 10 : Math.max(insets.bottom, 10),
            },
          ]}
        >
          {/* 标题栏 */}
          <View style={[styles.header, { borderColor: theme.border }]}>
            <GitGraph color={theme.textSecondary} size={18} />
            <View style={styles.headerText}>
              <Text style={{ color: theme.text, fontSize: 16, fontWeight: '600' }}>Git 图谱</Text>
              <Text numberOfLines={1} style={{ color: theme.textTertiary, fontSize: 12 }}>
                {state.commits.length > 0
                  ? `${state.hasMore ? '最近 ' : ''}${state.commits.length} 个提交，${graph.laneCount} 条泳道`
                  : '查看当前仓库的提交历史'}
              </Text>
            </View>
            <Pressable
              onPress={refresh}
              disabled={state.loading}
              accessibilityLabel="刷新 Git 图谱"
              style={styles.iconButton}
            >
              <RefreshCw color={theme.textSecondary} size={16} />
            </Pressable>
            <Pressable onPress={onClose} accessibilityLabel="关闭" style={styles.iconButton}>
              <X color={theme.textSecondary} size={18} />
            </Pressable>
          </View>

          {/* 主体 */}
          {state.loading && !state.loaded ? (
            <View style={styles.center}>
              <ActivityIndicator color={theme.textTertiary} />
            </View>
          ) : state.error ? (
            <View style={styles.center}>
              <Text style={{ color: theme.textSecondary, fontSize: 14, textAlign: 'center' }}>
                {state.error}
              </Text>
              <Pressable
                onPress={refresh}
                style={[styles.retry, { borderColor: theme.border }]}
                accessibilityLabel="重试"
              >
                <Text style={{ color: theme.text, fontSize: 14 }}>重试</Text>
              </Pressable>
            </View>
          ) : state.commits.length === 0 ? (
            <View style={styles.center}>
              <Text style={{ color: theme.textSecondary, fontSize: 14 }}>暂无提交</Text>
              <Text style={{ color: theme.textTertiary, fontSize: 12, marginTop: 4 }}>
                当前仓库还没有提交历史。
              </Text>
            </View>
          ) : (
            <ScrollView
              style={styles.scroll}
              onScroll={(e) => {
                const { contentOffset, contentSize, layoutMeasurement } = e.nativeEvent;
                loadMoreIfNeeded(contentOffset.y, contentSize.height, layoutMeasurement.height);
              }}
              scrollEventThrottle={64}
            >
              {/* 表头 */}
              <View style={[styles.tableHeader, { borderColor: theme.border }]}>
                <Text style={{ color: theme.textTertiary, fontSize: 11, width: graphWidth, paddingHorizontal: 10 }}>
                  图
                </Text>
                <Text style={{ color: theme.textTertiary, fontSize: 11, flex: 1, paddingHorizontal: 10 }}>
                  描述
                </Text>
                <Text style={{ color: theme.textTertiary, fontSize: 11, width: 92, paddingHorizontal: 6 }}>
                  日期
                </Text>
              </View>

              <View style={styles.body}>
                {/* 左列：泳道与节点 */}
                <View style={{ width: graphWidth }}>
                  <Svg width={graphWidth} height={graph.height}>
                    {graph.lines.map((line, i) => {
                      const d =
                        line.x1 === line.x2
                          ? `M ${line.x1} ${line.y1} L ${line.x2} ${line.y2}`
                          : `M ${line.x1} ${line.y1} C ${line.cx1} ${line.cy1}, ${line.cx2} ${line.cy2}, ${line.x2} ${line.y2}`;
                      return (
                        <Path
                          key={`line-${i}`}
                          d={d}
                          stroke={laneColor(line.lane)}
                          strokeOpacity={0.85}
                          strokeWidth={2}
                          fill="none"
                        />
                      );
                    })}
                    {graph.rows.map((lane, row) => {
                      const { x, y } = graph.nodeAt(row);
                      return (
                        <Circle
                          key={`node-${row}`}
                          cx={x}
                          cy={y}
                          r={4}
                          fill={laneColor(lane)}
                        />
                      );
                    })}
                  </Svg>
                </View>

                {/* 右列：提交行 */}
                <View style={styles.rows}>
                  {state.commits.map((c) => {
                    const isSelected = c.hash === state.selected;
                    const isExpanded = c.hash === state.expanded;
                    return (
                      <View key={c.hash}>
                        <Pressable
                          onPress={() => toggleExpanded(c.hash)}
                          style={({ pressed }) => [
                            styles.row,
                            {
                              height: ROW_HEIGHT,
                              backgroundColor:
                                isSelected || pressed ? theme.fillSecondary : 'transparent',
                            },
                          ]}
                        >
                          <View style={styles.rowMain}>
                            {c.refs.slice(0, 2).map((ref) => (
                              <View key={`${c.hash}:${ref.name}`} style={styles.refTag}>
                                {ref.kind === 'tag' ? (
                                  <Tag color={theme.textTertiary} size={10} />
                                ) : null}
                                <Text
                                  numberOfLines={1}
                                  style={{ color: theme.textTertiary, fontSize: 11, maxWidth: 84 }}
                                >
                                  {ref.name}
                                </Text>
                              </View>
                            ))}
                            <Text
                              numberOfLines={1}
                              style={{ color: theme.text, fontSize: 13, flexShrink: 1 }}
                            >
                              {c.subject || shortHash(c.hash)}
                            </Text>
                          </View>
                          <Text style={{ color: theme.textTertiary, fontSize: 11, width: 92 }}>
                            {formatCommitTime(c.authoredAtMs)}
                          </Text>
                        </Pressable>
                        {isExpanded ? (
                          <View style={[styles.detail, { backgroundColor: theme.fillSecondary }]}>
                            <DetailLine label="提交" value={c.hash} theme={theme} mono />
                            <DetailLine
                              label="父提交"
                              value={
                                c.parents.length > 0
                                  ? c.parents.map(shortHash).join(', ')
                                  : '-'
                              }
                              theme={theme}
                              mono
                            />
                            <DetailLine label="作者" value={c.authorName || '-'} theme={theme} />
                            <DetailLine
                              label="日期"
                              value={formatCommitTime(c.authoredAtMs) || '-'}
                              theme={theme}
                            />
                          </View>
                        ) : null}
                      </View>
                    );
                  })}

                  {state.hasMore ? (
                    <Pressable
                      onPress={() => void load(state.commits.length, false)}
                      disabled={state.loading}
                      style={[styles.loadMore, { borderColor: theme.border }]}
                    >
                      <Text style={{ color: theme.textSecondary, fontSize: 13 }}>
                        {state.loading ? '正在加载...' : '加载更多提交'}
                      </Text>
                    </Pressable>
                  ) : null}
                </View>
              </View>
            </ScrollView>
          )}
        </View>
      </View>
    </Modal>
  );
}

function DetailLine({
  label,
  value,
  theme,
  mono,
}: {
  label: string;
  value: string;
  theme: Theme;
  mono?: boolean;
}) {
  return (
    <View style={styles.detailRow}>
      <Text style={{ color: theme.textTertiary, fontSize: 11, width: 52 }}>{label}</Text>
      <Text
        numberOfLines={2}
        style={{
          color: theme.textSecondary,
          fontSize: 11,
          flex: 1,
          fontFamily: mono ? 'monospace' : undefined,
        }}
      >
        {value}
      </Text>
    </View>
  );
}

/** 提交时间的紧凑展示（月-日 时:分），与桌面端一致。 */
export function formatCommitTime(ms: number): string {
  if (!ms) return '';
  const d = new Date(ms);
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

const styles = StyleSheet.create({
  backdrop: {
    flex: 1,
    backgroundColor: 'rgba(0,0,0,0.55)',
    justifyContent: 'flex-end',
  },
  sheet: {
    maxHeight: '88%',
    borderTopLeftRadius: 18,
    borderTopRightRadius: 18,
    borderWidth: 1,
    overflow: 'hidden',
  },
  header: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 10,
    paddingHorizontal: 14,
    paddingVertical: 12,
    borderBottomWidth: 1,
  },
  headerText: { flex: 1, gap: 2 },
  iconButton: { padding: 6 },
  scroll: { flexGrow: 0 },
  tableHeader: {
    flexDirection: 'row',
    alignItems: 'center',
    paddingVertical: 8,
    borderBottomWidth: 1,
  },
  body: { flexDirection: 'row', alignItems: 'flex-start' },
  rows: { flex: 1 },
  row: {
    flexDirection: 'row',
    alignItems: 'center',
    paddingHorizontal: 4,
  },
  rowMain: {
    flex: 1,
    flexDirection: 'row',
    alignItems: 'center',
    gap: 6,
    paddingHorizontal: 6,
  },
  refTag: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 3,
  },
  detail: {
    paddingHorizontal: 12,
    paddingVertical: 10,
    gap: 4,
  },
  detailRow: { flexDirection: 'row', gap: 8, alignItems: 'flex-start' },
  loadMore: {
    alignItems: 'center',
    paddingVertical: 14,
    borderTopWidth: 1,
  },
  center: {
    paddingVertical: 48,
    alignItems: 'center',
    justifyContent: 'center',
    gap: 8,
  },
  retry: {
    marginTop: 8,
    paddingHorizontal: 16,
    paddingVertical: 8,
    borderWidth: 1,
    borderRadius: 10,
  },
});
