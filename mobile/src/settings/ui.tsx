// 设置页共用外壳：页面骨架、分组卡片、行与分段控件。
//
// 手机端的设置是「一屏一件事」：首页只放入口与概览，具体配置进子页。
// 所有页面共用这里的内边距与行高，避免每页各写一套导致视觉漂移。

import { router } from 'expo-router';
import { ArrowLeft, ChevronRight } from 'lucide-react-native';
import type { ReactNode } from 'react';
import { Pressable, RefreshControl, ScrollView, StyleSheet, Text, View } from 'react-native';
import { SafeAreaView } from 'react-native-safe-area-context';

import { centeredPadding } from '../ui/breakpoints';
import { useTheme } from '../ui/theme';
import { useViewport } from '../ui/use-viewport';

export function SettingsPage({
  title,
  children,
  onRefresh,
  refreshing,
}: {
  title: string;
  children: ReactNode;
  /** 可选下拉刷新：自动化等需要实时查看状态的页面用。 */
  onRefresh?: () => void;
  refreshing?: boolean;
}) {
  const theme = useTheme();
  const { width } = useViewport();
  // 平板横屏下设置项若铺满全宽，标签与右侧取值会隔得太远；
  // 限到可读宽度后居中，与聊天的正文栏对齐。
  const gutter = centeredPadding(width);
  return (
    <SafeAreaView style={[styles.root, { backgroundColor: theme.layout }]} edges={['top', 'bottom']}>
      <View style={[styles.header, { borderBottomColor: theme.border }]}>
        <Pressable accessibilityLabel="返回" onPress={() => router.back()} style={styles.backButton}>
          <ArrowLeft color={theme.text} size={22} />
        </Pressable>
        <Text numberOfLines={1} style={[styles.title, { color: theme.text }]}>
          {title}
        </Text>
      </View>
      <ScrollView
        contentContainerStyle={[
          styles.body,
          { paddingLeft: gutter + 2, paddingRight: gutter + 2 },
        ]}
        refreshControl={
          onRefresh ? (
            <RefreshControl
              refreshing={Boolean(refreshing)}
              onRefresh={onRefresh}
              tintColor={theme.textTertiary}
            />
          ) : undefined
        }
      >
        {children}
      </ScrollView>
    </SafeAreaView>
  );
}

export function SettingsSection({
  title,
  description,
  children,
}: {
  title?: string;
  description?: string;
  children: ReactNode;
}) {
  const theme = useTheme();
  return (
    <View style={styles.section}>
      {title ? (
        <Text style={{ color: theme.textSecondary, fontSize: 12, fontWeight: '600', paddingLeft: 4 }}>
          {title}
        </Text>
      ) : null}
      {description ? (
        <Text style={{ color: theme.textTertiary, fontSize: 12, lineHeight: 17, paddingLeft: 4 }}>
          {description}
        </Text>
      ) : null}
      <View
        style={[styles.card, { backgroundColor: theme.container, borderColor: theme.border }]}
      >
        {children}
      </View>
    </View>
  );
}

export function SettingsRow({
  label,
  description,
  value,
  right,
  onPress,
  disabled,
}: {
  label: string;
  description?: string;
  value?: string;
  right?: ReactNode;
  onPress?: () => void;
  disabled?: boolean;
}) {
  const theme = useTheme();
  const body = (
    <>
      <View style={{ flex: 1, gap: 3 }}>
        <Text style={{ color: disabled ? theme.textTertiary : theme.text, fontSize: 15 }}>
          {label}
        </Text>
        {description ? (
          <Text style={{ color: theme.textTertiary, fontSize: 12, lineHeight: 17 }}>
            {description}
          </Text>
        ) : null}
      </View>
      {value ? (
        <Text numberOfLines={1} style={{ color: theme.textTertiary, fontSize: 13, maxWidth: 140 }}>
          {value}
        </Text>
      ) : null}
      {right}
      {onPress ? <ChevronRight color={theme.textTertiary} size={16} /> : null}
    </>
  );

  if (!onPress) {
    return <View style={styles.row}>{body}</View>;
  }
  return (
    <Pressable
      accessibilityRole="button"
      accessibilityLabel={label}
      disabled={disabled}
      onPress={onPress}
      style={({ pressed }) => [
        styles.row,
        { backgroundColor: pressed && !disabled ? theme.fillSecondary : 'transparent' },
      ]}
    >
      {body}
    </Pressable>
  );
}

export function SettingsDivider({ inset = true }: { inset?: boolean }) {
  const theme = useTheme();
  return (
    <View
      style={{
        height: StyleSheet.hairlineWidth,
        backgroundColor: theme.border,
        marginLeft: inset ? 14 : 0,
      }}
    />
  );
}

/** Badge 是设置页里的小标签（来源、随插件启停等）。 */
export function Badge({
  text,
  muted,
}: {
  text: string;
  muted?: boolean;
}) {
  const theme = useTheme();
  return (
    <View
      style={[
        styles.badge,
        {
          borderColor: theme.border,
          backgroundColor: muted ? 'transparent' : theme.fillSecondary,
        },
      ]}
    >
      <Text style={{ color: muted ? theme.textTertiary : theme.textSecondary, fontSize: 10 }}>
        {text}
      </Text>
    </View>
  );
}

export function SecondaryRowButton({
  label,
  onPress,
  disabled,
  danger,
}: {
  label: string;
  onPress: () => void;
  disabled?: boolean;
  danger?: boolean;
}) {
  const theme = useTheme();
  return (
    <Pressable
      accessibilityRole="button"
      accessibilityLabel={label}
      disabled={disabled}
      onPress={onPress}
      style={({ pressed }) => [
        styles.rowButton,
        {
          borderColor: danger ? theme.error : theme.border,
          opacity: disabled ? 0.4 : pressed ? 0.7 : 1,
        },
      ]}
    >
      <Text style={{ color: danger ? theme.error : theme.text, fontSize: 15, fontWeight: '500' }}>
        {label}
      </Text>
    </Pressable>
  );
}

export function Segmented<T extends string>({
  options,
  value,
  onChange,
}: {
  options: Array<{ value: T; label: string }>;
  value: T;
  onChange: (value: T) => void;
}) {
  const theme = useTheme();
  return (
    <View style={[styles.segmented, { backgroundColor: theme.fillSecondary }]}>
      {options.map((option) => {
        const active = option.value === value;
        return (
          <Pressable
            key={option.value}
            accessibilityRole="button"
            accessibilityState={{ selected: active }}
            onPress={() => onChange(option.value)}
            style={[
              styles.segment,
              active
                ? {
                    backgroundColor: theme.container,
                    borderColor: theme.border,
                    borderWidth: StyleSheet.hairlineWidth,
                  }
                : null,
            ]}
          >
            <Text
              style={{
                color: active ? theme.text : theme.textSecondary,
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
  );
}

const styles = StyleSheet.create({
  root: { flex: 1 },
  header: {
    flexDirection: 'row',
    alignItems: 'center',
    paddingHorizontal: 4,
    height: 52,
    borderBottomWidth: StyleSheet.hairlineWidth,
  },
  backButton: { width: 44, height: 44, alignItems: 'center', justifyContent: 'center' },
  title: { flex: 1, fontSize: 16, fontWeight: '600' },
  body: { padding: 18, gap: 18 },
  section: { gap: 8 },
  card: {
    borderRadius: 14,
    borderWidth: StyleSheet.hairlineWidth,
    overflow: 'hidden',
  },
  row: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 12,
    paddingHorizontal: 14,
    paddingVertical: 13,
    minHeight: 52,
  },
  segmented: {
    flexDirection: 'row',
    borderRadius: 10,
    padding: 3,
    gap: 3,
  },
  rowButton: {
    minHeight: 44,
    borderRadius: 10,
    borderWidth: StyleSheet.hairlineWidth,
    alignItems: 'center',
    justifyContent: 'center',
    paddingHorizontal: 16,
  },
  segment: {
    flex: 1,
    minHeight: 32,
    borderRadius: 8,
    alignItems: 'center',
    justifyContent: 'center',
  },
  badge: {
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 6,
    paddingHorizontal: 6,
    paddingVertical: 2,
  },
});
