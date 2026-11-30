import { Minus, Plus } from 'lucide-react-native';
import type { ReactNode } from 'react';
import { Platform, Pressable, StyleSheet, Text, View } from 'react-native';

import {
  CHAT_FONT_DEFAULT,
  CHAT_FONT_MAX,
  CHAT_FONT_MIN,
  CODE_FONT_DEFAULT,
  CODE_FONT_MAX,
  CODE_FONT_MIN,
  themeModeLabel,
  usePreferencesStore,
  type ThemeMode,
} from '../../src/settings/preferences';
import {
  Segmented,
  SettingsDivider,
  SettingsPage,
  SettingsSection,
} from '../../src/settings/ui';
import { SecondaryButton } from '../../src/ui/components';
import { useTheme, type Theme } from '../../src/ui/theme';

const MONO = Platform.select({ ios: 'Menlo', android: 'monospace', default: 'monospace' });

const themeOptions: Array<{ value: ThemeMode; label: string }> = [
  { value: 'system', label: themeModeLabel('system') },
  { value: 'light', label: themeModeLabel('light') },
  { value: 'dark', label: themeModeLabel('dark') },
];

// 外观：主题与字号。全部是手机本地偏好，不写桌面配置。
//
// 主题只切换本 App 的令牌（不动系统设置）；字号只作用于聊天正文与代码块，
// 设置页自身的字号保持固定，避免「越调越大最后点不到按钮」。

export default function AppearanceScreen() {
  const theme = useTheme();
  const themeMode = usePreferencesStore((s) => s.themeMode);
  const chatFontSize = usePreferencesStore((s) => s.chatFontSize);
  const codeFontSize = usePreferencesStore((s) => s.codeFontSize);
  const setThemeMode = usePreferencesStore((s) => s.setThemeMode);
  const setChatFontSize = usePreferencesStore((s) => s.setChatFontSize);
  const setCodeFontSize = usePreferencesStore((s) => s.setCodeFontSize);
  const reset = usePreferencesStore((s) => s.reset);

  return (
    <SettingsPage title="外观">
      <SettingsSection
        title="主题"
        description="只影响这台手机上的 CoFellow，不改变电脑端与系统设置。"
      >
        <View style={{ padding: 12 }}>
          <Segmented options={themeOptions} value={themeMode} onChange={setThemeMode} />
        </View>
      </SettingsSection>

      <SettingsSection title="聊天字号" description="助手回复、用户消息与列表正文的字号。">
        <FontSizeRow
          label="正文字号"
          hint={`${chatFontSize} px`}
          value={chatFontSize}
          min={CHAT_FONT_MIN}
          max={CHAT_FONT_MAX}
          step={1}
          onChange={setChatFontSize}
        />
        <SettingsDivider />
        <FontSizeRow
          label="代码字号"
          hint={`${codeFontSize} px`}
          value={codeFontSize}
          min={CODE_FONT_MIN}
          max={CODE_FONT_MAX}
          step={0.5}
          onChange={setCodeFontSize}
        />
      </SettingsSection>

      <SettingsSection title="预览">
        <View style={{ padding: 14, gap: 10 }}>
          <Text
            style={{
              color: theme.text,
              fontSize: chatFontSize,
              lineHeight: Math.round(chatFontSize * 1.55),
            }}
          >
            这是聊天正文的预览。助手回复、列表与引用都按这个字号渲染；字号越大，单屏能
            看到的内容越少。
          </Text>
          <View
            style={[
              styles.codeCard,
              { backgroundColor: theme.fillSecondary, borderColor: theme.border },
            ]}
          >
            <Text
              style={{
                color: theme.text,
                fontFamily: MONO,
                fontSize: codeFontSize,
                lineHeight: Math.round(codeFontSize * 1.45),
              }}
            >
              {'const answer = 42;\nconsole.log(answer);'}
            </Text>
          </View>
        </View>
      </SettingsSection>

      <SecondaryButton
        label="恢复默认外观"
        onPress={() => {
          reset();
        }}
        theme={theme}
      />

      <Text style={{ color: theme.textTertiary, fontSize: 12, textAlign: 'center' }}>
        默认：跟随系统 · 正文 {CHAT_FONT_DEFAULT} px · 代码 {CODE_FONT_DEFAULT} px
      </Text>
    </SettingsPage>
  );
}

function FontSizeRow({
  label,
  hint,
  value,
  min,
  max,
  step,
  onChange,
}: {
  label: string;
  hint: string;
  value: number;
  min: number;
  max: number;
  step: number;
  onChange: (value: number) => void;
}) {
  const theme = useTheme();
  return (
    <View style={styles.row}>
      <View style={{ flex: 1 }}>
        <Text style={{ color: theme.text, fontSize: 15 }}>{label}</Text>
        <Text style={{ color: theme.textTertiary, fontSize: 12, marginTop: 3 }}>{hint}</Text>
      </View>
      <View style={[styles.stepper, { borderColor: theme.border }]}>
        <StepperButton
          label="减小"
          disabled={value <= min}
          onPress={() => onChange(value - step)}
          theme={theme}
        >
          <Minus color={value <= min ? theme.textTertiary : theme.text} size={16} />
        </StepperButton>
        <Text style={{ color: theme.text, fontSize: 14, minWidth: 42, textAlign: 'center' }}>
          {value}
        </Text>
        <StepperButton
          label="增大"
          disabled={value >= max}
          onPress={() => onChange(value + step)}
          theme={theme}
        >
          <Plus color={value >= max ? theme.textTertiary : theme.text} size={16} />
        </StepperButton>
      </View>
    </View>
  );
}

function StepperButton({
  label,
  disabled,
  onPress,
  theme,
  children,
}: {
  label: string;
  disabled: boolean;
  onPress: () => void;
  theme: Theme;
  children: ReactNode;
}) {
  return (
    <Pressable
      accessibilityRole="button"
      accessibilityLabel={label}
      disabled={disabled}
      onPress={onPress}
      style={({ pressed }) => [
        styles.stepperButton,
        { opacity: disabled ? 0.4 : pressed ? 0.6 : 1 },
      ]}
    >
      {children}
    </Pressable>
  );
}

const styles = StyleSheet.create({
  row: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 12,
    paddingHorizontal: 14,
    paddingVertical: 12,
    minHeight: 56,
  },
  stepper: {
    flexDirection: 'row',
    alignItems: 'center',
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 10,
    overflow: 'hidden',
  },
  stepperButton: {
    width: 38,
    height: 34,
    alignItems: 'center',
    justifyContent: 'center',
  },
  codeCard: {
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 10,
    padding: 10,
  },
});
