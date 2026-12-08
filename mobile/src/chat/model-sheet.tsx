// 模型/思考档位选择面板（聊天页底部弹出；新建伙伴弹层内联复用）。
//
// 为什么拆成两层：ModelPicker 是纯展示（供应商筛选 + 模型列表 + 档位 chips），
// ModelSheet 只是把它包进一个底部弹层。聊天页要「点一下弹出」，新建伙伴弹层
// 要「嵌在表单里」，同一套选择逻辑不能写两份——档位能力判定（toggle/levels/
// always/none）分散两处就必然出现「聊天能选、建伙伴不能选」这类分叉。
//
// 思考控件按能力形态切换：
//   - levels/budget：档位 chips（不画假滑杆）；
//   - toggle：两态「关闭 / 开启」；
//   - always：只读说明（给控件会让用户以为能关）；
//   - none：不显示。

import { useState } from 'react';
import { FlatList, Modal, Pressable, ScrollView, StyleSheet, Text, View } from 'react-native';
import { useSafeAreaInsets } from 'react-native-safe-area-context';
import { Check, Cpu, X } from 'lucide-react-native';

import type { ModelsResponse } from '../api/types';
import {
  flattenModels,
  levelsOf,
  reasoningLabel,
  reasoningModeOf,
  toggleLevels,
  type ModelListItem,
} from './models';
import type { Theme } from '../ui/theme';
import { floatingRadiusOverrides, useSheetLayout } from '../ui/sheet-layout';

/** ModelSelectionState 是当前选择；允许全空（表示「不指定 / 跟随全局」）。 */
export interface ModelSelectionState {
  providerId: string;
  modelId: string;
  reasoningLevel: string;
}

export interface ModelPickerProps {
  theme: Theme;
  models: ModelsResponse | null;
  loading: boolean;
  error: string | null;
  current: ModelSelectionState;
  /** 禁用所有交互（切换中）。 */
  busy: boolean;
  /** 模型列表最大高度（弹层里默认 300，内嵌表单里要更矮）。 */
  listMaxHeight?: number;
  /** 列表为空时的文案：建伙伴时说「跟随全局」，聊天页说「没有可用模型」。 */
  emptyText?: string;
  onSelectModel: (model: ModelListItem) => void;
  onSelectLevel: (level: string) => void;
}

/**
 * ModelPicker 是模型 + 思考档位的完整选择区，不含弹层外壳。
 *
 * 供应商筛选放在组件内部：调用方不需要知道用户正在看哪一类模型。
 */
export function ModelPicker({
  theme,
  models,
  loading,
  error,
  current,
  busy,
  listMaxHeight = 300,
  emptyText = '没有可用模型',
  onSelectModel,
  onSelectLevel,
}: ModelPickerProps) {
  const [filter, setFilter] = useState('all');
  const all = flattenModels(models?.providers);
  const providers = (models?.providers ?? []).filter(
    (p) => !p.disabled && (p.models ?? []).some((m) => !m.disabled && m.id),
  );
  const shown = filter === 'all' ? all : all.filter((m) => m.providerId === filter);

  const currentModel =
    all.find((m) => m.providerId === current.providerId && m.id === current.modelId) ??
    all.find((m) => m.id === current.modelId);
  const mode = reasoningModeOf(currentModel);
  const levels = levelsOf(currentModel);
  const toggle = toggleLevels(currentModel);
  // 没有显式选择时按模型自身第一档展示：与 Go 侧下发前端的档位语义一致。
  const level = current.reasoningLevel || (levels.length ? levels[0] : '');
  const levelOn =
    Boolean(level) && !['none', 'off', 'disabled', 'false'].includes(level.toLowerCase());

  if (loading && !models) {
    return (
      <Text style={{ color: theme.textTertiary, fontSize: 13, paddingVertical: 20 }}>
        正在加载模型…
      </Text>
    );
  }

  return (
    <>
      <ScrollView
        horizontal
        showsHorizontalScrollIndicator={false}
        contentContainerStyle={styles.providerRow}
      >
        <ProviderChip
          label="全部"
          active={filter === 'all'}
          theme={theme}
          onPress={() => setFilter('all')}
        />
        {providers.map((provider) => (
          <ProviderChip
            key={provider.id}
            label={provider.name || provider.id}
            active={filter === provider.id}
            theme={theme}
            onPress={() => setFilter(provider.id)}
          />
        ))}
      </ScrollView>

      <FlatList
        data={shown}
        keyExtractor={(item) => `${item.providerId}:${item.id}`}
        style={{ maxHeight: listMaxHeight }}
        keyboardShouldPersistTaps="handled"
        renderItem={({ item }) => {
          const selected =
            item.id === current.modelId &&
            (!current.providerId || item.providerId === current.providerId);
          return (
            <Pressable
              onPress={() => onSelectModel(item)}
              disabled={busy}
              style={({ pressed }) => [
                styles.modelRow,
                {
                  borderColor: selected ? theme.primary : theme.border,
                  backgroundColor: selected ? theme.fillSecondary : 'transparent',
                  opacity: busy ? 0.5 : pressed ? 0.7 : 1,
                },
              ]}
            >
              <Cpu color={theme.textSecondary} size={14} />
              <View style={styles.flex}>
                <Text numberOfLines={1} style={{ color: theme.text, fontSize: 14 }}>
                  {item.name || item.id}
                </Text>
                <Text numberOfLines={1} style={{ color: theme.textTertiary, fontSize: 11 }}>
                  {item.providerName} · {item.id}
                  {item.contextWindow ? ` · ${Math.round(item.contextWindow / 1000)}k` : ''}
                </Text>
              </View>
              {selected ? <Check color={theme.primary} size={16} /> : null}
            </Pressable>
          );
        }}
        ListEmptyComponent={
          <Text style={{ color: theme.textTertiary, fontSize: 13, padding: 12 }}>{emptyText}</Text>
        }
      />

      {currentModel && levels.length > 0 ? (
        <View style={[styles.reasoningPanel, { borderTopColor: theme.border }]}>
          <View style={styles.reasoningHead}>
            <Text style={{ color: theme.text, fontSize: 13, fontWeight: '600' }}>
              {mode === 'toggle' ? '思考' : '思考强度'}
            </Text>
            <Text style={{ color: theme.textTertiary, fontSize: 12 }}>
              {mode === 'toggle'
                ? levelOn
                  ? '开启'
                  : '关闭'
                : level
                  ? reasoningLabel(level)
                  : '默认'}
            </Text>
          </View>

          {mode === 'always' ? (
            <Text style={{ color: theme.textTertiary, fontSize: 12 }}>
              该模型始终思考，无法关闭或调节强度
            </Text>
          ) : mode === 'toggle' && toggle ? (
            <View style={styles.levelRow}>
              <LevelChip
                label="关闭"
                active={!levelOn}
                theme={theme}
                disabled={busy}
                onPress={() => onSelectLevel(toggle.off)}
              />
              <LevelChip
                label="开启"
                active={levelOn}
                theme={theme}
                disabled={busy}
                onPress={() => onSelectLevel(toggle.on)}
              />
            </View>
          ) : (
            <View style={styles.levelRow}>
              {levels.map((item) => (
                <LevelChip
                  key={item}
                  label={reasoningLabel(item)}
                  active={level === item}
                  theme={theme}
                  disabled={busy}
                  onPress={() => onSelectLevel(item)}
                />
              ))}
            </View>
          )}
        </View>
      ) : null}

      {error ? (
        <Text style={{ color: theme.error, fontSize: 12, paddingTop: 6 }}>{error}</Text>
      ) : null}
    </>
  );
}

export interface ModelSheetProps {
  visible: boolean;
  onClose: () => void;
  theme: Theme;
  models: ModelsResponse | null;
  loading: boolean;
  error: string | null;
  current: ModelSelectionState;
  /** 当前轮正在跑时切换只影响下一轮，面板里给出说明。 */
  running: boolean;
  busy: boolean;
  onSelectModel: (model: ModelListItem) => void;
  onSelectLevel: (level: string) => void;
}

export function ModelSheet({
  visible,
  onClose,
  theme,
  models,
  loading,
  error,
  current,
  running,
  busy,
  onSelectModel,
  onSelectLevel,
}: ModelSheetProps) {
  const insets = useSafeAreaInsets();
  const layout = useSheetLayout();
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
              // Modal 不在 SafeAreaView 里，手势条会压到档位 chips 上。
              // 浮卡不贴屏幕边缘，手势条压不到内容，无需额外底部留白。
              paddingBottom: layout.floating ? 12 : Math.max(insets.bottom, 12) + 8,
            },
          ]}
        >
          <View style={styles.header}>
            <Text style={{ color: theme.text, fontSize: 16, fontWeight: '600' }}>选择模型</Text>
            <Pressable onPress={onClose} style={styles.closeButton} accessibilityLabel="关闭">
              <X color={theme.textSecondary} size={18} />
            </Pressable>
          </View>

          {running ? (
            <Text style={{ color: theme.textTertiary, fontSize: 12 }}>
              当前轮仍在使用原模型，切换从下一轮生效
            </Text>
          ) : null}

          <ModelPicker
            theme={theme}
            models={models}
            loading={loading}
            error={error}
            current={current}
            busy={busy}
            onSelectModel={onSelectModel}
            onSelectLevel={onSelectLevel}
          />
        </View>
      </View>
    </Modal>
  );
}

function ProviderChip({
  label,
  active,
  theme,
  onPress,
}: {
  label: string;
  active: boolean;
  theme: Theme;
  onPress: () => void;
}) {
  return (
    <Pressable
      onPress={onPress}
      style={[
        styles.providerChip,
        {
          borderColor: active ? theme.primary : theme.border,
          backgroundColor: active ? theme.fillSecondary : 'transparent',
        },
      ]}
    >
      <Text style={{ color: active ? theme.text : theme.textSecondary, fontSize: 12 }}>{label}</Text>
    </Pressable>
  );
}

function LevelChip({
  label,
  active,
  theme,
  disabled,
  onPress,
}: {
  label: string;
  active: boolean;
  theme: Theme;
  disabled?: boolean;
  onPress: () => void;
}) {
  return (
    <Pressable
      onPress={onPress}
      disabled={disabled}
      style={[
        styles.levelChip,
        {
          borderColor: active ? theme.primary : theme.border,
          backgroundColor: active ? theme.primary : 'transparent',
        },
      ]}
    >
      <Text style={{ color: active ? theme.onPrimary : theme.textSecondary, fontSize: 12 }}>
        {label}
      </Text>
    </Pressable>
  );
}

const styles = StyleSheet.create({
  backdrop: { flex: 1, justifyContent: 'flex-end', backgroundColor: 'rgba(0,0,0,0.45)' },
  sheet: {
    maxHeight: '78%',
    borderTopLeftRadius: 16,
    borderTopRightRadius: 16,
    borderWidth: StyleSheet.hairlineWidth,
    paddingHorizontal: 14,
    paddingTop: 12,
    paddingBottom: 20,
    gap: 10,
  },
  header: { flexDirection: 'row', alignItems: 'center', justifyContent: 'space-between' },
  closeButton: { width: 32, height: 32, alignItems: 'center', justifyContent: 'center' },
  flex: { flex: 1, gap: 2 },
  providerRow: { gap: 8, paddingVertical: 2 },
  providerChip: {
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 999,
    paddingHorizontal: 12,
    paddingVertical: 6,
  },
  modelRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 10,
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 10,
    paddingHorizontal: 10,
    paddingVertical: 8,
    marginBottom: 6,
  },
  reasoningPanel: { borderTopWidth: StyleSheet.hairlineWidth, paddingTop: 10, gap: 8 },
  reasoningHead: { flexDirection: 'row', alignItems: 'center', justifyContent: 'space-between' },
  levelRow: { flexDirection: 'row', flexWrap: 'wrap', gap: 8 },
  levelChip: {
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 999,
    paddingHorizontal: 14,
    paddingVertical: 6,
  },
});
