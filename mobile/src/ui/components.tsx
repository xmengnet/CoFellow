// 手机端基础组件：只做这一版真正用到的几个。
//
// 不引 UI 库：lobe-mygo 是 Go 的，RN 生态的组件库要么太重（Paper），
// 要么风格不合（Material）。这三个组件都是几十行，自绘更可控。

import { ActivityIndicator, Pressable, StyleSheet, Text, TextInput, View } from 'react-native';

import type { Theme } from './theme';

export function Spinner({ label, color }: { label?: string; color: string }) {
  return (
    <View style={styles.center}>
      <ActivityIndicator color={color} />
      {label ? <Text style={[styles.dim, { color }]}>{label}</Text> : null}
    </View>
  );
}

export function PrimaryButton({
  label,
  onPress,
  disabled,
  theme,
}: {
  label: string;
  onPress: () => void;
  disabled?: boolean;
  theme: Theme;
}) {
  return (
    <Pressable
      accessibilityRole="button"
      disabled={disabled}
      onPress={onPress}
      style={({ pressed }) => [
        styles.primaryButton,
        {
          backgroundColor: theme.primary,
          opacity: disabled ? 0.4 : pressed ? 0.8 : 1,
          borderRadius: theme.radiusSmall,
        },
      ]}
    >
      <Text style={[styles.primaryLabel, { color: theme.onPrimary }]}>{label}</Text>
    </Pressable>
  );
}

export function SecondaryButton({
  label,
  onPress,
  disabled,
  theme,
}: {
  label: string;
  onPress: () => void;
  disabled?: boolean;
  theme: Theme;
}) {
  return (
    <Pressable
      accessibilityRole="button"
      disabled={disabled}
      onPress={onPress}
      style={({ pressed }) => [
        styles.secondaryButton,
        {
          borderColor: theme.border,
          opacity: disabled ? 0.4 : pressed ? 0.7 : 1,
          borderRadius: theme.radiusSmall,
        },
      ]}
    >
      <Text style={[styles.secondaryLabel, { color: theme.text }]}>{label}</Text>
    </Pressable>
  );
}

/** CardTextInput 是配对页/设置页用的输入框（带容器底色）。 */
export function CardTextInput({
  value,
  onChangeText,
  placeholder,
  theme,
  autoFocus,
  multiline,
  keyboardType,
  onSubmitEditing,
}: {
  value: string;
  onChangeText: (v: string) => void;
  placeholder: string;
  theme: Theme;
  autoFocus?: boolean;
  multiline?: boolean;
  keyboardType?: 'default' | 'url';
  onSubmitEditing?: () => void;
}) {
  return (
    <View style={{ backgroundColor: theme.fillSecondary, borderRadius: theme.radiusSmall }}>
      <TextInput
        value={value}
        onChangeText={onChangeText}
        placeholder={placeholder}
        placeholderTextColor={theme.textTertiary}
        autoFocus={autoFocus}
        multiline={multiline}
        autoCapitalize="none"
        autoCorrect={false}
        keyboardType={keyboardType}
        onSubmitEditing={onSubmitEditing}
        style={[styles.input, { color: theme.text }]}
      />
    </View>
  );
}

export function ErrorNote({ text, theme }: { text: string; theme: Theme }) {
  return (
    <View style={{ backgroundColor: theme.errorBg, borderRadius: theme.radiusSmall, padding: 12 }}>
      <Text style={{ color: theme.error, fontSize: 13, lineHeight: 19 }}>{text}</Text>
    </View>
  );
}

const styles = StyleSheet.create({
  center: { flex: 1, alignItems: 'center', justifyContent: 'center', gap: 12 },
  dim: { fontSize: 13 },
  primaryButton: {
    minHeight: 48,
    alignItems: 'center',
    justifyContent: 'center',
    paddingHorizontal: 20,
  },
  primaryLabel: { fontSize: 16, fontWeight: '600' },
  secondaryButton: {
    minHeight: 48,
    alignItems: 'center',
    justifyContent: 'center',
    borderWidth: StyleSheet.hairlineWidth,
    paddingHorizontal: 20,
  },
  secondaryLabel: { fontSize: 15, fontWeight: '500' },
  input: {
    minHeight: 48,
    paddingHorizontal: 14,
    paddingVertical: 12,
    fontSize: 16,
  },
});
