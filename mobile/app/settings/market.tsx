import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  ActivityIndicator,
  Alert,
  Platform,
  Pressable,
  StyleSheet,
  Text,
  View,
} from 'react-native';

import type {
  MarketplaceSource,
  PluginMarketplaceItem,
} from '../../src/api/types';
import {
  Badge,
  Segmented,
  SettingsDivider,
  SettingsPage,
  SettingsSection,
} from '../../src/settings/ui';
import { useAppStore } from '../../src/store/app';
import { ErrorNote, SecondaryButton } from '../../src/ui/components';
import { useTheme } from '../../src/ui/theme';

// 插件市场：市场源 + 市场插件 + 安装/启停/卸载。
//
// 与 Web 端同一组接口（/api/plugins/marketplaces、/install、/{id}/toggle、
// /{id}）。手机端只做用户级（全局）安装与启停；项目级覆盖留在桌面。

type Filter = 'all' | 'installed' | 'available';

const FILTER_OPTIONS: Array<{ value: Filter; label: string }> = [
  { value: 'all', label: '全部' },
  { value: 'installed', label: '已安装' },
  { value: 'available', label: '未安装' },
];

export default function MarketScreen() {
  const theme = useTheme();
  const client = useAppStore((s) => s.client);

  const [plugins, setPlugins] = useState<PluginMarketplaceItem[]>([]);
  const [marketplaces, setMarketplaces] = useState<MarketplaceSource[]>([]);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState('');
  const [filter, setFilter] = useState<Filter>('all');
  const [busy, setBusy] = useState('');

  const load = useCallback(async () => {
    if (!client) {
      setError('还没有连接桌面');
      setLoading(false);
      return;
    }
    setLoading(true);
    setError('');
    try {
      const res = await client.getPluginMarketplaces();
      setPlugins(res.plugins ?? []);
      setMarketplaces(res.marketplaces ?? []);
    } catch (e) {
      setError(errText(e));
    } finally {
      setLoading(false);
    }
  }, [client]);

  useEffect(() => {
    void load();
  }, [load]);

  const refresh = async () => {
    if (!client) return;
    setRefreshing(true);
    setError('');
    try {
      await client.refreshPluginMarketplaces();
      await load();
    } catch (e) {
      setError(errText(e));
    } finally {
      setRefreshing(false);
    }
  };

  const visible = useMemo(() => {
    if (filter === 'installed') return plugins.filter((p) => p.installed);
    if (filter === 'available') return plugins.filter((p) => !p.installed);
    return plugins;
  }, [plugins, filter]);

  const install = async (plugin: PluginMarketplaceItem) => {
    if (!client) return;
    setBusy(plugin.id);
    setError('');
    try {
      await client.installPlugin({
        id: plugin.id,
        name: plugin.name,
        marketplace: plugin.marketplace,
      });
      await load();
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy('');
    }
  };

  const toggle = async (plugin: PluginMarketplaceItem) => {
    if (!client) return;
    setBusy(plugin.id);
    setError('');
    try {
      await client.togglePlugin(plugin.id, !plugin.enabled);
      await load();
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy('');
    }
  };

  const uninstall = (plugin: PluginMarketplaceItem) => {
    if (!client) return;
    Alert.alert('卸载插件', `确定卸载「${plugin.displayName || plugin.name}」吗？`, [
      { text: '取消', style: 'cancel' },
      {
        text: '卸载',
        style: 'destructive',
        onPress: () => {
          setBusy(plugin.id);
          void client
            .deletePlugin(plugin.id)
            .then(() => load())
            .catch((e) => setError(errText(e)))
            .finally(() => setBusy(''));
        },
      },
    ]);
  };

  return (
    <SettingsPage title="插件市场">
      <Text style={{ color: theme.textTertiary, fontSize: 12, lineHeight: 18 }}>
        浏览市场、安装与管理插件。安装与启停立即作用于电脑端，相关技能与 MCP
        会一起重新加载。
      </Text>

      {error ? <ErrorNote text={error} theme={theme} /> : null}
      {error ? <SecondaryButton label="重试" onPress={() => void load()} theme={theme} /> : null}

      {marketplaces.length > 0 ? (
        <SettingsSection title="市场源" description={`${marketplaces.length} 个`}>
          {marketplaces.map((source, index) => (
            <View key={source.id}>
              {index > 0 ? <SettingsDivider /> : null}
              <View style={styles.sourceRow}>
                <View style={{ flex: 1, gap: 2 }}>
                  <Text style={{ color: theme.text, fontSize: 15 }}>{source.name}</Text>
                  <Text
                    numberOfLines={1}
                    style={{ color: theme.textTertiary, fontSize: 11, fontFamily: MONO }}
                  >
                    {source.url || source.type}
                  </Text>
                </View>
                <Badge muted text={source.type} />
              </View>
            </View>
          ))}
        </SettingsSection>
      ) : null}

      <Segmented onChange={setFilter} options={FILTER_OPTIONS} value={filter} />

      {loading && plugins.length === 0 ? (
        <View style={styles.center}>
          <ActivityIndicator color={theme.textTertiary} />
          <Text style={{ color: theme.textTertiary, fontSize: 12 }}>正在读取市场…</Text>
        </View>
      ) : (
        <SettingsSection title="插件" description={`${visible.length} 个`}>
          {visible.length === 0 ? (
            <Text style={{ color: theme.textTertiary, fontSize: 12, padding: 14 }}>
              没有匹配的插件。
            </Text>
          ) : (
            visible.map((plugin, index) => (
              <View key={plugin.id}>
                {index > 0 ? <SettingsDivider /> : null}
                <View style={styles.pluginRow}>
                  <View style={{ flex: 1, gap: 3 }}>
                    <View style={styles.pluginHead}>
                      <Text style={{ color: theme.text, fontSize: 15 }}>
                        {plugin.displayName || plugin.name}
                      </Text>
                      {plugin.installed ? (
                        <Badge text={plugin.enabled ? '已启用' : '已停用'} />
                      ) : null}
                      {plugin.builtin ? <Badge muted text="随应用分发" /> : null}
                    </View>
                    <Text
                      numberOfLines={2}
                      style={{ color: theme.textTertiary, fontSize: 12, lineHeight: 17 }}
                    >
                      {plugin.description || '没有描述'}
                    </Text>
                    <Text style={{ color: theme.textTertiary, fontSize: 11 }}>
                      {[plugin.marketplace, plugin.version].filter(Boolean).join(' · ')}
                    </Text>
                  </View>
                  <View style={styles.actions}>
                    {!plugin.installed ? (
                      <Pressable
                        accessibilityRole="button"
                        accessibilityLabel={`安装 ${plugin.displayName || plugin.name}`}
                        disabled={busy === plugin.id}
                        onPress={() => void install(plugin)}
                        style={styles.action}
                      >
                        <Text style={{ color: theme.primary, fontSize: 12 }}>
                          {busy === plugin.id ? '…' : '安装'}
                        </Text>
                      </Pressable>
                    ) : (
                      <>
                        <Pressable
                          accessibilityRole="button"
                          accessibilityLabel={`${plugin.enabled ? '停用' : '启用'} ${
                            plugin.displayName || plugin.name
                          }`}
                          disabled={busy === plugin.id}
                          onPress={() => void toggle(plugin)}
                          style={styles.action}
                        >
                          <Text style={{ color: theme.textSecondary, fontSize: 12 }}>
                            {busy === plugin.id ? '…' : plugin.enabled ? '停用' : '启用'}
                          </Text>
                        </Pressable>
                        {!plugin.builtin ? (
                          <Pressable
                            accessibilityRole="button"
                            accessibilityLabel={`卸载 ${plugin.displayName || plugin.name}`}
                            disabled={busy === plugin.id}
                            onPress={() => uninstall(plugin)}
                            style={styles.action}
                          >
                            <Text style={{ color: theme.error, fontSize: 12 }}>卸载</Text>
                          </Pressable>
                        ) : null}
                      </>
                    )}
                  </View>
                </View>
              </View>
            ))
          )}
        </SettingsSection>
      )}

      <SecondaryButton
        disabled={refreshing}
        label={refreshing ? '正在刷新市场…' : '刷新市场'}
        onPress={() => void refresh()}
        theme={theme}
      />
    </SettingsPage>
  );
}

function errText(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}

const MONO = Platform.select({ ios: 'Menlo', android: 'monospace', default: 'monospace' });

const styles = StyleSheet.create({
  center: { alignItems: 'center', gap: 8, paddingVertical: 24 },
  sourceRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 10,
    paddingHorizontal: 14,
    paddingVertical: 12,
  },
  pluginRow: {
    flexDirection: 'row',
    alignItems: 'flex-start',
    gap: 10,
    paddingHorizontal: 14,
    paddingVertical: 12,
  },
  pluginHead: { flexDirection: 'row', alignItems: 'center', gap: 6, flexWrap: 'wrap' },
  actions: { flexDirection: 'row', alignItems: 'center', gap: 4 },
  action: { paddingHorizontal: 6, paddingVertical: 4 },
});
