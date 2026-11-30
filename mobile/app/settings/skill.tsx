import { useLocalSearchParams } from 'expo-router';
import { useCallback, useEffect, useState } from 'react';
import { ActivityIndicator, StyleSheet, Switch, Text, View } from 'react-native';

import type { SkillDetail } from '../../src/api/types';
import { Markdown } from '../../src/chat/markdown';
import { isPluginSkill, skillSourceLabel } from '../../src/settings/skills';
import {
  Badge,
  SettingsDivider,
  SettingsPage,
  SettingsSection,
} from '../../src/settings/ui';
import { useAppStore } from '../../src/store/app';
import { ErrorNote } from '../../src/ui/components';
import { useTheme } from '../../src/ui/theme';

// 技能详情：来源、启停与 SKILL.md 正文。
//
// 正文是模型真正读到的提示词，用户需要能看到原文；用聊天同一个 Markdown
// 渲染器，代码块/列表/表格都能正确显示。

export default function SkillDetailScreen() {
  const theme = useTheme();
  const params = useLocalSearchParams<{ name?: string }>();
  const name = typeof params.name === 'string' ? params.name : '';
  const client = useAppStore((s) => s.client);

  const [skill, setSkill] = useState<SkillDetail | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [toggling, setToggling] = useState(false);

  const load = useCallback(async () => {
    if (!client || !name) {
      setError(!name ? '缺少技能名称' : '还没有连接桌面');
      setLoading(false);
      return;
    }
    setLoading(true);
    setError('');
    try {
      setSkill(await client.getSkill(name));
    } catch (e) {
      setError(errText(e));
    } finally {
      setLoading(false);
    }
  }, [client, name]);

  useEffect(() => {
    void load();
  }, [load]);

  const toggle = async (enabled: boolean) => {
    if (!client || !skill || isPluginSkill(skill)) return;
    setToggling(true);
    setError('');
    setSkill({ ...skill, enabled });
    try {
      await client.setSkillEnabled(skill.name, enabled);
    } catch (e) {
      setSkill({ ...skill, enabled: !enabled });
      setError(errText(e));
    } finally {
      setToggling(false);
    }
  };

  return (
    <SettingsPage title={skill?.name || '技能'}>
      {loading ? (
        <View style={styles.center}>
          <ActivityIndicator color={theme.textTertiary} />
        </View>
      ) : null}

      {error ? <ErrorNote text={error} theme={theme} /> : null}

      {skill ? (
        <>
          <SettingsSection>
            <View style={styles.header}>
              <View style={{ flex: 1, gap: 6 }}>
                <Text style={{ color: theme.text, fontSize: 18, fontWeight: '600' }}>
                  {skill.name}
                </Text>
                <Text style={{ color: theme.textTertiary, fontSize: 12, lineHeight: 17 }}>
                  {skill.description || '没有描述'}
                </Text>
                <View style={styles.badges}>
                  <Badge text={skillSourceLabel(skill.source)} />
                  {isPluginSkill(skill) ? <Badge text="随插件启停" /> : null}
                  {!skill.enabled && !isPluginSkill(skill) ? <Badge text="已停用" muted /> : null}
                </View>
              </View>
              <Switch
                value={skill.enabled}
                disabled={isPluginSkill(skill) || toggling}
                onValueChange={(value) => void toggle(value)}
                trackColor={{ true: theme.success, false: theme.border }}
                thumbColor={theme.container}
              />
            </View>

            <SettingsDivider />

            <View style={{ paddingHorizontal: 14, paddingVertical: 12, gap: 4 }}>
              <Text style={{ color: theme.textTertiary, fontSize: 12 }}>位置</Text>
              <Text
                selectable
                style={{ color: theme.textSecondary, fontSize: 12, lineHeight: 17 }}
              >
                {skill.path || skill.dir || '—'}
              </Text>
            </View>
          </SettingsSection>

          <SettingsSection
            title="SKILL.md"
            description={
              isPluginSkill(skill)
                ? '插件技能的启停跟随插件；正文为模型实际读到的内容。'
                : '正文为模型实际读到的内容；修改请到电脑上的技能文件。'
            }
          >
            <View style={{ padding: 14 }}>
              {skill.content?.trim() ? (
                <Markdown text={skill.content} theme={theme} />
              ) : (
                <Text style={{ color: theme.textTertiary, fontSize: 13 }}>没有正文内容</Text>
              )}
            </View>
          </SettingsSection>
        </>
      ) : null}
    </SettingsPage>
  );
}

function errText(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}

const styles = StyleSheet.create({
  center: { padding: 24, alignItems: 'center' },
  header: {
    flexDirection: 'row',
    alignItems: 'flex-start',
    gap: 12,
    padding: 14,
  },
  badges: { flexDirection: 'row', flexWrap: 'wrap', gap: 6, marginTop: 2 },
});
