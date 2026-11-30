import { useCallback, useEffect, useState } from 'react';
import { ActivityIndicator, StyleSheet, Text, View } from 'react-native';

import type { UsageRange, UsageSnapshot } from '../../src/api/types';
import { formatTokenCount } from '../../src/chat/context-usage';
import {
  formatDurationMs,
  modelShare,
  summaryMetrics,
  toolErrorRate,
  topModels,
  topTools,
  usagePercent,
} from '../../src/settings/usage';
import {
  Segmented,
  SettingsPage,
  SettingsSection,
} from '../../src/settings/ui';
import { useAppStore } from '../../src/store/app';
import { ErrorNote, SecondaryButton } from '../../src/ui/components';
import { useTheme } from '../../src/ui/theme';

const rangeOptions: Array<{ value: UsageRange; label: string }> = [
  { value: '7d', label: '近 7 天' },
  { value: '30d', label: '近 30 天' },
  { value: 'all', label: '全部' },
];

// 使用统计：桌面端按会话逐轮落盘的用量聚合。
//
// 只读页面：范围切换即重新拉取。缓存命中率在「没有实测 usage」时显示
// 「暂无数据」而不是 0%（口径由服务端 CacheHitRateKnown 给出）。

export default function UsageScreen() {
  const theme = useTheme();
  const client = useAppStore((s) => s.client);
  const [range, setRange] = useState<UsageRange>('7d');
  const [snapshot, setSnapshot] = useState<UsageSnapshot | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');

  const load = useCallback(async () => {
    if (!client) {
      setError('还没有连接桌面');
      setLoading(false);
      return;
    }
    setLoading(true);
    setError('');
    try {
      setSnapshot(await client.getUsage(range));
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setLoading(false);
    }
  }, [client, range]);

  useEffect(() => {
    // 换范围时先清空旧快照：否则新范围加载期间会显示上一个区间的数字。
    setSnapshot(null);
    void load();
  }, [load]);

  const summary = snapshot?.summary;
  const models = topModels(snapshot?.models, 8);
  const tools = topTools(snapshot?.tools, 8);
  const hasData = Boolean(snapshot?.hasData);

  return (
    <SettingsPage title="使用统计">
      <Segmented options={rangeOptions} value={range} onChange={setRange} />

      {error ? <ErrorNote text={error} theme={theme} /> : null}
      {error ? <SecondaryButton label="重试" onPress={() => void load()} theme={theme} /> : null}

      {loading && !snapshot ? (
        <View style={styles.center}>
          <ActivityIndicator color={theme.textTertiary} />
        </View>
      ) : null}

      {snapshot && !hasData ? (
        <SettingsSection>
          <View style={styles.empty}>
            <Text style={{ color: theme.textSecondary, fontSize: 14 }}>这个时间段还没有用量记录</Text>
            <Text style={{ color: theme.textTertiary, fontSize: 12, lineHeight: 17 }}>
              在手机或电脑上完成一轮对话后，这里会出现 Token、模型与工具统计。
            </Text>
          </View>
        </SettingsSection>
      ) : null}

      {summary && hasData ? (
        <>
          <SettingsSection
            title="概览"
            description={
              snapshot?.hasEstimated
                ? '部分轮次供应商未返回 usage，已按估算值计入。'
                : undefined
            }
          >
            <View style={styles.metricGrid}>
              {summaryMetrics(summary).map((metric) => (
                <View
                  key={metric.key}
                  style={[styles.metric, { backgroundColor: theme.fillSecondary }]}
                >
                  <Text style={{ color: theme.textTertiary, fontSize: 11 }}>{metric.label}</Text>
                  <Text style={{ color: theme.text, fontSize: 20, fontWeight: '600' }}>
                    {metric.value}
                  </Text>
                </View>
              ))}
            </View>

            {summary.favoriteModel ? (
              <View style={[styles.footerRow, { borderTopColor: theme.border }]}>
                <Text style={{ color: theme.textTertiary, fontSize: 12 }}>最常用模型</Text>
                <Text
                  numberOfLines={1}
                  style={{ color: theme.text, fontSize: 13, flex: 1, textAlign: 'right' }}
                >
                  {summary.favoriteModel.modelId} · {formatTokenCount(summary.favoriteModel.tokens)}
                </Text>
              </View>
            ) : null}

            <View style={[styles.cacheNote, { borderTopColor: theme.border }]}>
              <Text style={{ color: theme.textTertiary, fontSize: 11, lineHeight: 16 }}>
                缓存命中率 = 缓存读 ÷（缓存读 + 缓存写 + 未命中输入），只统计供应商真实返回
                usage 的轮次（实测 {summary.cacheMeasuredTurns} 轮，排除{' '}
                {summary.cacheExcludedTurns} 轮）。
              </Text>
            </View>
          </SettingsSection>

          <SettingsSection title="模型用量" description="按 Token 总量排序。">
            {models.length === 0 ? (
              <EmptyRow text="这个时间段没有模型用量" />
            ) : (
              models.map((model, index) => {
                const share = modelShare(model, summary.totalTokens);
                return (
                  <View
                    key={model.modelId}
                    style={[
                      styles.usageBlock,
                      index > 0 ? { borderTopColor: theme.border, borderTopWidth: StyleSheet.hairlineWidth } : null,
                    ]}
                  >
                    <View style={styles.usageHead}>
                      <Text
                        numberOfLines={1}
                        style={{ color: theme.text, fontSize: 14, flex: 1 }}
                      >
                        {model.modelId}
                      </Text>
                      <Text style={{ color: theme.textSecondary, fontSize: 13 }}>
                        {formatTokenCount(model.tokens)}
                      </Text>
                    </View>
                    <View style={[styles.bar, { backgroundColor: theme.fillSecondary }]}>
                      <View
                        style={[
                          styles.barFill,
                          {
                            width: `${Math.max(2, share * 100)}%`,
                            backgroundColor: theme.textSecondary,
                          },
                        ]}
                      />
                    </View>
                    <Text style={{ color: theme.textTertiary, fontSize: 11 }}>
                      {model.requests} 次请求 · 入 {formatTokenCount(model.input)} · 出{' '}
                      {formatTokenCount(model.output)} · 占比 {(share * 100).toFixed(0)}%
                    </Text>
                  </View>
                );
              })
            )}
          </SettingsSection>

          <SettingsSection title="工具用量" description="按调用次数排序。">
            {tools.length === 0 ? (
              <EmptyRow text="这个时间段没有工具调用" />
            ) : (
              tools.map((tool, index) => (
                <View
                  key={tool.name}
                  style={[
                    styles.toolRow,
                    index > 0 ? { borderTopColor: theme.border, borderTopWidth: StyleSheet.hairlineWidth } : null,
                  ]}
                >
                  <Text numberOfLines={1} style={{ color: theme.text, fontSize: 13, flex: 1 }}>
                    {tool.name}
                  </Text>
                  <Text style={{ color: theme.textSecondary, fontSize: 12 }}>{tool.calls} 次</Text>
                  <Text
                    style={{
                      color: tool.errors > 0 ? theme.error : theme.textTertiary,
                      fontSize: 12,
                      minWidth: 56,
                      textAlign: 'right',
                    }}
                  >
                    {usagePercent(toolErrorRate(tool), true)} 失败
                  </Text>
                  <Text style={{ color: theme.textTertiary, fontSize: 12, minWidth: 58, textAlign: 'right' }}>
                    {formatDurationMs(tool.totalTimeMs / Math.max(1, tool.calls))}
                  </Text>
                </View>
              ))
            )}
          </SettingsSection>
        </>
      ) : null}
    </SettingsPage>
  );
}

function EmptyRow({ text }: { text: string }) {
  const theme = useTheme();
  return (
    <View style={styles.empty}>
      <Text style={{ color: theme.textTertiary, fontSize: 13 }}>{text}</Text>
    </View>
  );
}

const styles = StyleSheet.create({
  center: { padding: 24, alignItems: 'center' },
  empty: { padding: 20, alignItems: 'center', gap: 6 },
  metricGrid: {
    flexDirection: 'row',
    flexWrap: 'wrap',
    gap: 8,
    padding: 14,
  },
  metric: {
    width: '47%',
    borderRadius: 10,
    padding: 10,
    gap: 4,
  },
  footerRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 12,
    paddingHorizontal: 14,
    paddingVertical: 11,
    borderTopWidth: StyleSheet.hairlineWidth,
  },
  cacheNote: {
    paddingHorizontal: 14,
    paddingVertical: 10,
    borderTopWidth: StyleSheet.hairlineWidth,
  },
  usageBlock: { paddingHorizontal: 14, paddingVertical: 10, gap: 6 },
  usageHead: { flexDirection: 'row', alignItems: 'center', gap: 10 },
  bar: { height: 4, borderRadius: 2, overflow: 'hidden' },
  barFill: { height: 4, borderRadius: 2 },
  toolRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 10,
    paddingHorizontal: 14,
    paddingVertical: 11,
  },
});
