import { router } from 'expo-router';
import { Search } from 'lucide-react-native';
import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  ActivityIndicator,
  Pressable,
  StyleSheet,
  Switch,
  Text,
  TextInput,
  View,
} from 'react-native';

import type { SkillItem } from '../../src/api/types';
import {
  filterSkills,
  isPluginSkill,
  skillSourceLabel,
} from '../../src/settings/skills';
import { SettingsPage, SettingsSection, Badge } from '../../src/settings/ui';
import { useAppStore } from '../../src/store/app';
import { ErrorNote, SecondaryButton } from '../../src/ui/components';
import { useTheme } from '../../src/ui/theme';

// 技能：桌面端已加载技能列表 + 启停。
//
// 插件技能不能单独开关（服务端会 400），列表里直接禁用开关并标注
// 「随插件启停」，避免用户点了没反应。

export default function SkillsScreen() {
  const theme = useTheme();
  const client = useAppStore((s) => s.client);
  const [skills, setSkills] = useState<SkillItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [query, setQuery] = useState('');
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
      setSkills(await client.listSkills());
    } catch (e) {
      setError(errText(e));
    } finally {
      setLoading(false);
    }
  }, [client]);

  useEffect(() => {
    void load();
  }, [load]);

  const shown = useMemo(() => filterSkills(skills, query), [skills, query]);

  const toggle = useCallback(
    async (skill: SkillItem, enabled: boolean) => {
      if (!client || isPluginSkill(skill)) return;
      setToggling(skill.name);
      setError('');
      // 先翻转 UI：开关立即响应；失败时回滚并显示服务端原因。
      setSkills((prev) =>
        prev.map((item) => (item.name === skill.name ? { ...item, enabled } : item)),
      );
      try {
        await client.setSkillEnabled(skill.name, enabled);
      } catch (e) {
        setSkills((prev) =>
          prev.map((item) =>
            item.name === skill.name ? { ...item, enabled: !enabled } : item,
          ),
        );
        setError(errText(e));
      } finally {
        setToggling(null);
      }
    },
    [client],
  );

  return (
    <SettingsPage title="技能">
      <View style={[styles.search, { backgroundColor: theme.fillSecondary }]}>
        <Search color={theme.textTertiary} size={16} />
        <TextInput
          value={query}
          onChangeText={setQuery}
          placeholder="搜索名称、描述或来源"
          placeholderTextColor={theme.textTertiary}
          autoCapitalize="none"
          autoCorrect={false}
          style={{ color: theme.text, fontSize: 14, flex: 1, paddingVertical: 10 }}
        />
      </View>

      {error ? <ErrorNote text={error} theme={theme} /> : null}
      {error ? (
        <SecondaryButton label="重试加载" onPress={() => void load()} theme={theme} />
      ) : null}

      {error && skills.length === 0 ? null : (
        <SettingsSection
          title={loading ? '技能' : `已加载 ${skills.length} 个技能`}
          description="启停对后续轮次生效；插件技能随插件启停。"
        >
        {loading ? (
          <View style={styles.loading}>
            <ActivityIndicator color={theme.textTertiary} />
          </View>
        ) : shown.length === 0 ? (
          <View style={styles.loading}>
            <Text style={{ color: theme.textTertiary, fontSize: 13 }}>
              {skills.length === 0 ? '桌面端还没有加载任何技能' : '没有匹配的技能'}
            </Text>
          </View>
        ) : (
          shown.map((skill, index) => (
            <View key={skill.name}>
              {index > 0 ? <View style={[styles.divider, { backgroundColor: theme.border }]} /> : null}
              {/* 开关放在 Pressable 外面：点开关只启停，不跳详情页。 */}
              <View style={styles.row}>
                <Pressable
                  accessibilityRole="button"
                  accessibilityLabel={`查看技能 ${skill.name}`}
                  onPress={() =>
                    router.push({ pathname: '/settings/skill', params: { name: skill.name } })
                  }
                  style={({ pressed }) => [
                    styles.rowMain,
                    { backgroundColor: pressed ? theme.fillSecondary : 'transparent' },
                  ]}
                >
                  <View style={{ flex: 1, gap: 4 }}>
                    <Text style={{ color: theme.text, fontSize: 15 }}>{skill.name}</Text>
                    <Text
                      numberOfLines={2}
                      style={{ color: theme.textTertiary, fontSize: 12, lineHeight: 17 }}
                    >
                      {skill.description || '没有描述'}
                    </Text>
                    <View style={styles.badges}>
                      <Badge text={skillSourceLabel(skill.source)} />
                      {isPluginSkill(skill) ? <Badge text="随插件启停" /> : null}
                      {!skill.enabled && !isPluginSkill(skill) ? (
                        <Badge text="已停用" muted />
                      ) : null}
                    </View>
                  </View>
                </Pressable>
                <Switch
                  value={skill.enabled}
                  disabled={isPluginSkill(skill) || toggling === skill.name}
                  onValueChange={(value) => void toggle(skill, value)}
                  trackColor={{ true: theme.success, false: theme.border }}
                  thumbColor={theme.container}
                />
              </View>
            </View>
          ))
        )}
        </SettingsSection>
      )}
    </SettingsPage>
  );
}

function errText(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}

const styles = StyleSheet.create({
  search: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 8,
    paddingHorizontal: 12,
    borderRadius: 10,
  },
  loading: { padding: 24, alignItems: 'center' },
  row: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 12,
    paddingHorizontal: 14,
    paddingVertical: 12,
  },
  rowMain: {
    flex: 1,
    flexDirection: 'row',
    alignItems: 'center',
    gap: 12,
  },
  divider: { height: StyleSheet.hairlineWidth, marginLeft: 14 },
  badges: { flexDirection: 'row', flexWrap: 'wrap', gap: 6, marginTop: 2 },
});
