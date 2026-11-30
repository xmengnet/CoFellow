import { Check } from 'lucide-react-native';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { ActivityIndicator, Pressable, StyleSheet, Text, View } from 'react-native';

import type { ModelSelection, ModelsResponse } from '../../src/api/types';
import {
  flattenModels,
  levelsOf,
  reasoningLabel,
  reasoningModeOf,
  toggleLevels,
  type ModelListItem,
} from '../../src/chat/models';
import {
  defaultReasoningLevel,
  findSelectedModel,
  modelDisplayName,
} from '../../src/settings/model-default';
import {
  Badge,
  SettingsDivider,
  SettingsPage,
  SettingsSection,
} from '../../src/settings/ui';
import { useAppStore } from '../../src/store/app';
import { ErrorNote, SecondaryButton } from '../../src/ui/components';
import { useTheme } from '../../src/ui/theme';

// 全局默认模型：影响电脑上新建的会话。
//
// 已有会话保留自己的模型（与桌面「模型设置」一致），所以这里刻意不显示
// 当前聊天用的是什么。点模型立即保存；思考档位按模型能力形态渲染，
// toggle 形态给「关闭/开启」，没有档位的模型不画假控件。

export default function DefaultModelScreen() {
  const theme = useTheme();
  const client = useAppStore((s) => s.client);

  const [models, setModels] = useState<ModelsResponse | null>(null);
  const [selection, setSelection] = useState<ModelSelection>({});
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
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
      const res = await client.listModels();
      setModels(res);
      setSelection(res.selection ?? {});
    } catch (e) {
      setError(errText(e));
    } finally {
      setLoading(false);
    }
  }, [client]);

  useEffect(() => {
    void load();
  }, [load]);

  const all = useMemo(() => flattenModels(models?.providers), [models]);
  const current = useMemo(
    () =>
      findSelectedModel(
        models?.providers,
        selection.providerId ?? '',
        selection.modelId ?? '',
      ),
    [models, selection.providerId, selection.modelId],
  );

  const mode = reasoningModeOf(current?.model);
  const levels = levelsOf(current?.model);
  const toggle = toggleLevels(current?.model);

  const reasoningOptions = useMemo(() => {
    if (!current) return [] as Array<{ value: string; label: string }>;
    if (mode === 'toggle' && toggle) {
      return [
        { value: toggle.off, label: '关闭' },
        { value: toggle.on, label: '开启' },
      ];
    }
    return levels.map((level) => ({ value: level, label: reasoningLabel(level) }));
  }, [current, mode, toggle, levels]);

  const save = async (next: ModelSelection) => {
    if (!client) return;
    setSaving(true);
    setError('');
    try {
      const saved = await client.setGlobalModel(next);
      setSelection({
        providerId: saved.providerId ?? next.providerId ?? '',
        modelId: saved.modelId ?? next.modelId ?? '',
        reasoningLevel: saved.reasoningLevel ?? next.reasoningLevel ?? '',
      });
    } catch (e) {
      setError(errText(e));
    } finally {
      setSaving(false);
    }
  };

  const chooseModel = (item: ModelListItem) => {
    if (saving) return;
    void save({
      providerId: item.providerId,
      modelId: item.id,
      reasoningLevel: defaultReasoningLevel(item),
    });
  };

  const chooseLevel = (level: string) => {
    if (saving || !current) return;
    void save({
      providerId: current.provider.id,
      modelId: current.model.id,
      reasoningLevel: level,
    });
  };

  return (
    <SettingsPage title="默认模型">
      {error ? <ErrorNote text={error} theme={theme} /> : null}
      {error ? <SecondaryButton label="重试" onPress={() => void load()} theme={theme} /> : null}

      {error && !models ? null : (
      <>
      <SettingsSection
        title="当前默认"
        description="电脑上的全局选择，只影响新建会话；已有会话保留自己的模型。"
      >
        <View style={styles.currentRow}>
          <View style={{ flex: 1, gap: 4 }}>
            <Text style={{ color: theme.text, fontSize: 17, fontWeight: '600' }}>
              {modelDisplayName(current?.model, '尚未选择模型')}
            </Text>
            <Text style={{ color: theme.textTertiary, fontSize: 12 }}>
              {current
                ? current.provider.name || current.provider.id
                : selection.modelId || '请选择一个模型'}
            </Text>
            {selection.reasoningLevel ? (
              <View style={{ marginTop: 2 }}>
                <Badge text={`思考 ${reasoningLabel(selection.reasoningLevel)}`} />
              </View>
            ) : null}
          </View>
          {saving ? <ActivityIndicator color={theme.textTertiary} /> : null}
        </View>
      </SettingsSection>

      {current ? (
        <SettingsSection
          title="思考档位"
          description="该模型自己的档位；切换模型时会自动选一个可用的初始档位。"
        >
          {mode === 'always' ? (
            <View style={styles.note}>
              <Text style={{ color: theme.textSecondary, fontSize: 13 }}>
                该模型始终开启思考，没有可调档位。
              </Text>
            </View>
          ) : mode === 'none' || reasoningOptions.length === 0 ? (
            <View style={styles.note}>
              <Text style={{ color: theme.textSecondary, fontSize: 13 }}>
                该模型不支持思考档位。
              </Text>
            </View>
          ) : (
            <View style={styles.chips}>
              {reasoningOptions.map((option) => {
                const active = option.value === (selection.reasoningLevel ?? '');
                return (
                  <Pressable
                    key={option.value}
                    accessibilityRole="button"
                    accessibilityLabel={`思考档位 ${option.label}`}
                    disabled={saving}
                    onPress={() => chooseLevel(option.value)}
                    style={[
                      styles.chip,
                      {
                        borderColor: active ? theme.text : theme.border,
                        backgroundColor: active ? theme.primary : 'transparent',
                        opacity: saving ? 0.6 : 1,
                      },
                    ]}
                  >
                    <Text
                      style={{
                        color: active ? theme.onPrimary : theme.textSecondary,
                        fontSize: 13,
                        fontWeight: active ? '600' : '400',
                      }}
                    >
                      {option.label}
                    </Text>
                  </Pressable>
                );
              })}
            </View>
          )}
        </SettingsSection>
      ) : null}

      <SettingsSection
        title={loading ? '选择模型' : `选择模型（${all.length}）`}
        description="点击立即保存为桌面默认模型。"
      >
        {loading ? (
          <View style={styles.center}>
            <ActivityIndicator color={theme.textTertiary} />
          </View>
        ) : all.length === 0 ? (
          <View style={styles.center}>
            <Text style={{ color: theme.textTertiary, fontSize: 13 }}>
              桌面还没有可用模型，请先在电脑上配置供应商与 Key
            </Text>
          </View>
        ) : (
          all.map((item, index) => {
            const selected =
              item.id === selection.modelId &&
              (!selection.providerId || item.providerId === selection.providerId);
            const itemLevels = levelsOf(item);
            return (
              <View key={`${item.providerId}:${item.id}`}>
                {index > 0 ? <SettingsDivider /> : null}
                <Pressable
                  accessibilityRole="button"
                  accessibilityLabel={`选择模型 ${modelDisplayName(item)}`}
                  disabled={saving}
                  onPress={() => chooseModel(item)}
                  style={({ pressed }) => [
                    styles.modelRow,
                    {
                      backgroundColor: pressed ? theme.fillSecondary : 'transparent',
                      opacity: saving ? 0.6 : 1,
                    },
                  ]}
                >
                  <View style={{ flex: 1, gap: 3 }}>
                    <Text style={{ color: theme.text, fontSize: 15 }}>
                      {modelDisplayName(item)}
                    </Text>
                    <Text
                      numberOfLines={1}
                      style={{ color: theme.textTertiary, fontSize: 12 }}
                    >
                      {[item.providerName, itemLevels.map(reasoningLabel).join(' / ')]
                        .filter(Boolean)
                        .join(' · ')}
                    </Text>
                  </View>
                  {selected ? <Check color={theme.success} size={18} /> : null}
                </Pressable>
              </View>
            );
          })
        )}
      </SettingsSection>
      </>
      )}
    </SettingsPage>
  );
}

function errText(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}

const styles = StyleSheet.create({
  currentRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 12,
    padding: 14,
  },
  center: { padding: 24, alignItems: 'center' },
  note: { padding: 14 },
  chips: {
    flexDirection: 'row',
    flexWrap: 'wrap',
    gap: 8,
    padding: 14,
  },
  chip: {
    minHeight: 32,
    borderRadius: 8,
    borderWidth: StyleSheet.hairlineWidth,
    paddingHorizontal: 14,
    alignItems: 'center',
    justifyContent: 'center',
  },
  modelRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 12,
    paddingHorizontal: 14,
    paddingVertical: 12,
  },
});
