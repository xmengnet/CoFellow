import { useCallback, useEffect, useMemo, useState } from 'react';
import { ActivityIndicator, StyleSheet, Switch, Text, View } from 'react-native';

import type { PluginItem } from '../../src/api/types';
import { pluginMeta, splitPlugins } from '../../src/settings/plugins';
import {
  Badge,
  SettingsDivider,
  SettingsPage,
  SettingsSection,
} from '../../src/settings/ui';
import { useAppStore } from '../../src/store/app';
import { ErrorNote, SecondaryButton } from '../../src/ui/components';
import { useTheme } from '../../src/ui/theme';

// 插件：已安装列表 + 全局启停。
//
// 手机只做用户级（全局）开关；项目级覆盖属于桌面工作区设置，避免手机上
// 选错作用域。启停后服务端会重新投影技能与 MCP，下一轮生效。

export default function PluginsScreen() {
  const theme = useTheme();
  const client = useAppStore((s) => s.client);

  const [plugins, setPlugins] = useState<PluginItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [toggling, setToggling] = useState<string | null>(null);

  const load = useCallback(async () => {
    if (!client) {
      setError('还没有连接桌面');
      setLoading(false);
      return;
    }
    setLoading(true);
    setError('');
    try {
      setPlugins(await client.listPlugins());
    } catch (e) {
      setError(errText(e));
    } finally {
      setLoading(false);
    }
  }, [client]);

  useEffect(() => {
    void load();
  }, [load]);

  const groups = useMemo(() => splitPlugins(plugins), [plugins]);

  const toggle = async (plugin: PluginItem, enabled: boolean) => {
    if (!client) return;
    setToggling(plugin.id);
    setError('');
    setPlugins((prev) =>
      prev.map((item) => (item.id === plugin.id ? { ...item, enabled } : item)),
    );
    try {
      await client.togglePlugin(plugin.id, enabled);
    } catch (e) {
      setPlugins((prev) =>
        prev.map((item) => (item.id === plugin.id ? { ...item, enabled: !enabled } : item)),
      );
      setError(errText(e));
    } finally {
      setToggling(null);
    }
  };

  return (
    <SettingsPage title="插件">
      <Text style={{ color: theme.textTertiary, fontSize: 12, lineHeight: 18 }}>
        启停立即作用于电脑端，相关技能与 MCP 会一起重新加载。这里是本机用户级开关；
        项目级覆盖请在电脑的设置里调整。
      </Text>

      {error ? <ErrorNote text={error} theme={theme} /> : null}
      {error ? <SecondaryButton label="重试" onPress={() => void load()} theme={theme} /> : null}

      {error && plugins.length === 0 ? null : loading ? (
        <View style={styles.center}>
          <ActivityIndicator color={theme.textTertiary} />
        </View>
      ) : plugins.length === 0 ? (
        <SettingsSection>
          <View style={styles.center}>
            <Text style={{ color: theme.textTertiary, fontSize: 13 }}>还没有安装任何插件</Text>
          </View>
        </SettingsSection>
      ) : (
        <>
          <PluginGroup
            title="已安装"
            plugins={groups.installed}
            toggling={toggling}
            onToggle={(plugin, enabled) => void toggle(plugin, enabled)}
          />
          <PluginGroup
            title="随应用分发"
            description="内置插件随应用分发，停用后不会删除文件。"
            plugins={groups.builtin}
            toggling={toggling}
            onToggle={(plugin, enabled) => void toggle(plugin, enabled)}
          />
        </>
      )}
    </SettingsPage>
  );
}

function PluginGroup({
  title,
  description,
  plugins,
  toggling,
  onToggle,
}: {
  title: string;
  description?: string;
  plugins: PluginItem[];
  toggling: string | null;
  onToggle: (plugin: PluginItem, enabled: boolean) => void;
}) {
  const theme = useTheme();
  if (plugins.length === 0) return null;
  return (
    <SettingsSection title={title} description={description}>
      {plugins.map((plugin, index) => (
        <View key={plugin.id}>
          {index > 0 ? <SettingsDivider /> : null}
          <View style={styles.row}>
            <View style={{ flex: 1, gap: 4 }}>
              <Text style={{ color: theme.text, fontSize: 15 }}>{plugin.name}</Text>
              <Text style={{ color: theme.textTertiary, fontSize: 12 }}>
                {pluginMeta(plugin) || plugin.id}
              </Text>
              <View style={styles.badges}>
                {plugin.builtin ? <Badge text="内置" /> : null}
                {plugin.enabledSource === 'workspace' ? <Badge text="项目覆盖" /> : null}
                {!plugin.enabled ? <Badge text="已停用" muted /> : null}
              </View>
            </View>
            <Switch
              value={plugin.enabled}
              disabled={toggling === plugin.id}
              onValueChange={(value) => onToggle(plugin, value)}
              trackColor={{ true: theme.success, false: theme.border }}
              thumbColor={theme.container}
            />
          </View>
        </View>
      ))}
    </SettingsSection>
  );
}

function errText(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}

const styles = StyleSheet.create({
  center: { padding: 24, alignItems: 'center' },
  row: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 12,
    paddingHorizontal: 14,
    paddingVertical: 12,
  },
  badges: { flexDirection: 'row', flexWrap: 'wrap', gap: 6, marginTop: 2 },
});
