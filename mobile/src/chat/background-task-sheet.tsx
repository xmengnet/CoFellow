// 后台任务面板：任务列表 → 实时输出 → 停止。
//
// 打开来自输入框上方的「后台任务」胶囊。运行中的任务每秒拉一次输出尾部
// （服务端只回最近 32 KiB）；任务列表由聊天页统一轮询后传进来，面板不自己
// 再拉列表，避免两处节奏不一致。

import { useCallback, useEffect, useRef, useState } from 'react';
import {
  ActivityIndicator,
  Alert,
  Modal,
  Platform,
  Pressable,
  ScrollView,
  StyleSheet,
  Text,
  View,
} from 'react-native';
import type { ScrollViewInstance } from 'react-native';
import { useSafeAreaInsets } from 'react-native-safe-area-context';
import { ArrowLeft, ChevronRight, Square, Terminal, X } from 'lucide-react-native';

import { useAppStore } from '../store/app';
import type { BackgroundTask } from '../api/types';
import type { Theme } from '../ui/theme';
import { floatingRadiusOverrides, useSheetLayout } from '../ui/sheet-layout';
import { formatWorkDuration } from '@shared/history';
import {
  backgroundOutputText,
  backgroundTaskDurationMs,
  backgroundTaskLabel,
  backgroundTaskPreview,
  backgroundTaskStatus,
  backgroundTaskStatusLabel,
  sortBackgroundTasks,
} from './background-tasks';

const MONO = Platform.select({ ios: 'Menlo', android: 'monospace', default: 'monospace' });

/** statusColor 把四态映射到主题色。 */
function statusColor(task: BackgroundTask, theme: Theme): string {
  switch (backgroundTaskStatus(task)) {
    case 'running':
      return theme.primary;
    case 'cancelled':
      return theme.warning;
    case 'failed':
      return theme.error;
    default:
      return theme.success;
  }
}

export function BackgroundTaskSheet({
  visible,
  sessionId,
  tasks,
  initialTaskId,
  theme,
  onClose,
  onRefresh,
}: {
  visible: boolean;
  sessionId: string;
  tasks: BackgroundTask[];
  /** 打开时直接进入的任务；为空则显示列表。 */
  initialTaskId?: string;
  theme: Theme;
  onClose: () => void;
  onRefresh: () => void;
}) {
  const insets = useSafeAreaInsets();
  const layout = useSheetLayout();
  const client = useAppStore((s) => s.client);
  const [selectedId, setSelectedId] = useState('');
  const [output, setOutput] = useState('');
  const [truncated, setTruncated] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [stopping, setStopping] = useState(false);
  const scrollRef = useRef<ScrollViewInstance | null>(null);
  // 用户上翻后不再强行拽回底部；回到底部附近自动恢复跟随。
  const followRef = useRef(true);

  const ordered = sortBackgroundTasks(tasks);
  const task = selectedId ? tasks.find((item) => item.id === selectedId) ?? null : null;

  // 每次打开重置选中：详情页停留在上一次的任务上没有意义。
  useEffect(() => {
    if (!visible) return;
    setSelectedId(initialTaskId ?? '');
    setOutput('');
    setTruncated(false);
    setError(null);
    setStopping(false);
    followRef.current = true;
  }, [visible, initialTaskId]);

  const loadOutput = useCallback(
    async (taskId: string) => {
      if (!client || !sessionId || !taskId) return;
      setLoading(true);
      try {
        const res = await client.getBackgroundTaskOutput(sessionId, taskId);
        setOutput(res.output);
        setTruncated(res.truncated);
        setError(null);
      } catch (e) {
        setError(e instanceof Error ? e.message : String(e));
      } finally {
        setLoading(false);
      }
    },
    [client, sessionId],
  );

  // 运行中每秒刷新尾部；结束后只拉最后一次。
  // 依赖里用 id 而不是整个 task：每次列表轮询都会换新对象，整个对象会让
  // 定时器反复重建、每秒多发一次请求。
  const selectedTaskId = task?.id ?? '';
  const taskRunning = Boolean(task?.running);
  useEffect(() => {
    if (!visible || !selectedTaskId) return;
    let cancelled = false;
    const run = async () => {
      if (cancelled) return;
      await loadOutput(selectedTaskId);
    };
    void run();
    if (!taskRunning) {
      return () => {
        cancelled = true;
      };
    }
    const timer = setInterval(() => void run(), 1000);
    return () => {
      cancelled = true;
      clearInterval(timer);
    };
  }, [visible, selectedTaskId, taskRunning, loadOutput]);

  const confirmStop = () => {
    if (!task || !client) return;
    Alert.alert(
      '停止后台任务',
      `确定终止「${backgroundTaskLabel(task)}」吗？已产生的输出会保留。`,
      [
        { text: '取消', style: 'cancel' },
        {
          text: '停止',
          style: 'destructive',
          onPress: () => {
            setStopping(true);
            void client
              .stopBackgroundTask(sessionId, task.id)
              .then(() => {
                onRefresh();
                return client.getBackgroundTaskOutput(sessionId, task.id);
              })
              .then((res) => {
                setOutput(res.output);
                setTruncated(res.truncated);
              })
              .catch((e: unknown) => {
                setError(e instanceof Error ? e.message : String(e));
              })
              .finally(() => {
                setStopping(false);
                onRefresh();
              });
          },
        },
      ],
    );
  };

  const duration = task ? backgroundTaskDurationMs(task) : null;
  const body = backgroundOutputText(output);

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
          <View style={[styles.header, { borderColor: theme.border }]}>
            {selectedId ? (
              <Pressable
                onPress={() => setSelectedId('')}
                accessibilityLabel="返回任务列表"
                style={styles.iconButton}
              >
                <ArrowLeft color={theme.textSecondary} size={18} />
              </Pressable>
            ) : (
              <Terminal color={theme.textSecondary} size={18} />
            )}
            <View style={styles.headerText}>
              <Text numberOfLines={1} style={{ color: theme.text, fontSize: 16, fontWeight: '600' }}>
                {task ? backgroundTaskLabel(task) : '后台任务'}
              </Text>
              <Text numberOfLines={1} style={{ color: theme.textTertiary, fontSize: 12 }}>
                {task ? backgroundTaskPreview(task) : `${tasks.length} 个任务（运行中优先）`}
              </Text>
            </View>
            <Pressable onPress={onClose} accessibilityLabel="关闭" style={styles.iconButton}>
              <X color={theme.textSecondary} size={18} />
            </Pressable>
          </View>

          {selectedId && !task ? (
            <View style={styles.center}>
              <Text style={{ color: theme.textSecondary, fontSize: 14, textAlign: 'center' }}>
                这条任务已从列表移除。
              </Text>
            </View>
          ) : task ? (
            <>
              <View style={styles.detailHead}>
                <View
                  style={[
                    styles.statusTag,
                    { borderColor: statusColor(task, theme), backgroundColor: theme.fillSecondary },
                  ]}
                >
                  <Text style={{ color: statusColor(task, theme), fontSize: 12 }}>
                    {backgroundTaskStatusLabel(task)}
                  </Text>
                </View>
                {duration !== null ? (
                  <Text style={{ color: theme.textTertiary, fontSize: 12 }}>
                    {formatWorkDuration(duration)}
                  </Text>
                ) : null}
                <View style={styles.flex} />
                {task.running ? (
                  <Pressable
                    onPress={confirmStop}
                    disabled={stopping}
                    accessibilityLabel="停止后台任务"
                    style={({ pressed }) => [
                      styles.stopButton,
                      {
                        borderColor: theme.error,
                        opacity: pressed || stopping ? 0.6 : 1,
                      },
                    ]}
                  >
                    {stopping ? (
                      <ActivityIndicator color={theme.error} size="small" />
                    ) : (
                      <Square color={theme.error} size={12} fill={theme.error} />
                    )}
                    <Text style={{ color: theme.error, fontSize: 12 }}>停止</Text>
                  </Pressable>
                ) : null}
              </View>

              <View style={styles.outputBox}>
                {loading && !body ? (
                  <View style={styles.center}>
                    <ActivityIndicator color={theme.textTertiary} />
                  </View>
                ) : error ? (
                  <View style={styles.center}>
                    <Text style={{ color: theme.textSecondary, fontSize: 13, textAlign: 'center' }}>
                      读取输出失败：{error}
                    </Text>
                  </View>
                ) : (
                  <ScrollView
                    ref={scrollRef}
                    style={styles.flex}
                    contentContainerStyle={styles.outputContent}
                    scrollEventThrottle={64}
                    onScroll={({ nativeEvent }) => {
                      const { contentOffset, contentSize, layoutMeasurement } = nativeEvent;
                      const distance =
                        contentSize.height - (contentOffset.y + layoutMeasurement.height);
                      followRef.current = distance < 32;
                    }}
                    onContentSizeChange={() => {
                      if (followRef.current) {
                        scrollRef.current?.scrollToEnd({ animated: false });
                      }
                    }}
                  >
                    <Text
                      style={{
                        color: theme.text,
                        fontFamily: MONO,
                        fontSize: 11,
                        lineHeight: 16,
                      }}
                    >
                      {body || '（暂无输出）'}
                    </Text>
                  </ScrollView>
                )}
              </View>

              {truncated ? (
                <Text style={{ color: theme.textTertiary, fontSize: 11, paddingHorizontal: 16 }}>
                  只显示最近 32 KiB；完整输出见桌面端任务面板。
                </Text>
              ) : null}
            </>
          ) : ordered.length === 0 ? (
            <View style={styles.center}>
              <Text style={{ color: theme.textSecondary, fontSize: 14 }}>暂无后台任务</Text>
              <Text
                style={{
                  color: theme.textTertiary,
                  fontSize: 12,
                  marginTop: 4,
                  textAlign: 'center',
                  paddingHorizontal: 24,
                }}
              >
                模型用 run_in_background 启动、或前台超时自动转后台的命令会出现在这里。
              </Text>
            </View>
          ) : (
            <ScrollView style={styles.flex} contentContainerStyle={{ paddingVertical: 4 }}>
              {ordered.map((item) => {
                const elapsed = backgroundTaskDurationMs(item);
                return (
                  <Pressable
                    key={item.id}
                    onPress={() => setSelectedId(item.id)}
                    style={({ pressed }) => [
                      styles.taskRow,
                      { borderColor: theme.border, opacity: pressed ? 0.7 : 1 },
                    ]}
                  >
                    <View style={styles.flex}>
                      <Text
                        numberOfLines={1}
                        style={{ color: theme.text, fontSize: 14, fontWeight: '500' }}
                      >
                        {backgroundTaskLabel(item)}
                      </Text>
                      <Text
                        numberOfLines={1}
                        style={{ color: theme.textTertiary, fontSize: 11, marginTop: 2 }}
                      >
                        {backgroundTaskPreview(item, 80)}
                      </Text>
                      <View style={styles.metaRow}>
                        <Text style={{ color: statusColor(item, theme), fontSize: 11 }}>
                          {backgroundTaskStatusLabel(item)}
                        </Text>
                        {elapsed !== null ? (
                          <Text style={{ color: theme.textTertiary, fontSize: 11 }}>
                            · {formatWorkDuration(elapsed)}
                          </Text>
                        ) : null}
                      </View>
                    </View>
                    <ChevronRight color={theme.textTertiary} size={16} />
                  </Pressable>
                );
              })}
            </ScrollView>
          )}
        </View>
      </View>
    </Modal>
  );
}

const styles = StyleSheet.create({
  flex: { flex: 1 },
  backdrop: {
    flex: 1,
    justifyContent: 'flex-end',
    backgroundColor: 'rgba(0,0,0,0.35)',
  },
  sheet: {
    height: '82%',
    borderTopLeftRadius: 16,
    borderTopRightRadius: 16,
    borderWidth: StyleSheet.hairlineWidth,
    overflow: 'hidden',
  },
  header: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 10,
    paddingHorizontal: 14,
    paddingVertical: 12,
    borderBottomWidth: StyleSheet.hairlineWidth,
  },
  headerText: { flex: 1, gap: 2 },
  iconButton: {
    width: 30,
    height: 30,
    alignItems: 'center',
    justifyContent: 'center',
  },
  center: {
    flex: 1,
    alignItems: 'center',
    justifyContent: 'center',
    gap: 4,
    padding: 20,
  },
  detailHead: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
    paddingHorizontal: 16,
    paddingTop: 10,
    paddingBottom: 8,
  },
  statusTag: {
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 999,
    paddingHorizontal: 8,
    paddingVertical: 2,
  },
  stopButton: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 4,
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 8,
    paddingHorizontal: 10,
    paddingVertical: 5,
  },
  outputBox: {
    flex: 1,
    backgroundColor: 'rgb(15,17,23)',
    marginHorizontal: 12,
    marginBottom: 8,
    borderRadius: 10,
    overflow: 'hidden',
  },
  outputContent: {
    padding: 12,
  },
  taskRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
    paddingHorizontal: 16,
    paddingVertical: 10,
    borderBottomWidth: StyleSheet.hairlineWidth,
  },
  metaRow: { flexDirection: 'row', alignItems: 'center', gap: 4, marginTop: 4 },
});
