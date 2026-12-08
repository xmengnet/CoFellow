// 伙伴身份编辑弹层（手机端）。
//
// 三个槽位对应桌面 Home 里的三份文本：SOUL.md（人格/关系）、
// memories/USER.md（用户画像）、overlay（追加指令）。保存后下一轮生效，
// 历史消息不重写；这里只负责编辑与增量提交，落盘由桌面 BuddyService 负责。
//
// 与 PromptSheet 的差别：单行输入装不下人格文本，而且三块内容要能切换，
// 所以单独做一个小弹层，而不是把三份内容拆成三个弹窗。

import { useEffect, useMemo, useState } from 'react';
import {
  ActivityIndicator,
  Keyboard,
  Modal,
  Pressable,
  StyleSheet,
  Text,
  TextInput,
  useWindowDimensions,
  View,
} from 'react-native';
import { useSafeAreaInsets } from 'react-native-safe-area-context';
import { X } from 'lucide-react-native';

import type { BuddyFiles } from '../api/types';
import type { Theme } from '../ui/theme';
import { buildBuddyFilesPatch } from './buddies';
import { floatingRadiusOverrides, useSheetLayout } from '../ui/sheet-layout';

type Slot = keyof BuddyFiles;

const SLOTS: { key: Slot; label: string; hint: string; placeholder: string }[] = [
  {
    key: 'soul',
    label: '身份',
    hint: '人格、角色与你们的关系（SOUL.md）',
    placeholder: '例如：你是我的长期结对伙伴，说话直接，先给结论。',
  },
  {
    key: 'userProfile',
    label: '用户画像',
    hint: '关于你的稳定事实与偏好（USER.md）',
    placeholder: '例如：我在做 Go 桌面应用，偏好最小改动。',
  },
  {
    key: 'overlay',
    label: '补充说明',
    hint: '追加在系统提示词末尾的额外要求（overlay）',
    placeholder: '例如：涉及发布时先提醒我跑测试。',
  },
];

export function BuddyIdentitySheet({
  visible,
  buddyName,
  files,
  theme,
  onCancel,
  onSave,
}: {
  visible: boolean;
  buddyName: string;
  /** null 表示还在读取；父组件每次打开时重新拉取。 */
  files: BuddyFiles | null;
  theme: Theme;
  onCancel: () => void;
  onSave: (patch: Partial<BuddyFiles>) => void;
}) {
  const insets = useSafeAreaInsets();
  const layout = useSheetLayout();
  const { height: windowHeight } = useWindowDimensions();
  const [slot, setSlot] = useState<Slot>('soul');
  const [draft, setDraft] = useState<BuddyFiles | null>(null);
  // edge-to-edge 下 Android 的 adjustResize 不缩窗口（手机端 M1 遗留），
  // Modal 也不吃键盘避让：自己量高度把弹层抬到键盘上方。
  const [keyboardHeight, setKeyboardHeight] = useState(0);

  useEffect(() => {
    if (!visible) {
      setKeyboardHeight(0);
      return;
    }
    const show = Keyboard.addListener('keyboardDidShow', (e) => {
      setKeyboardHeight(e.endCoordinates.height);
    });
    const hide = Keyboard.addListener('keyboardDidHide', () => setKeyboardHeight(0));
    return () => {
      show.remove();
      hide.remove();
    };
  }, [visible]);

  // 每次打开用最新的服务端内容；切换伙伴时也不能沿用上一个的草稿。
  // files 还没到时清空草稿，避免瞬间闪现上一个伙伴的内容。
  useEffect(() => {
    if (!visible) {
      setDraft(null);
      return;
    }
    if (files) {
      setDraft(files);
      setSlot('soul');
    } else {
      setDraft(null);
    }
  }, [visible, files]);

  const patch = useMemo(
    () => (draft && files ? buildBuddyFilesPatch(files, draft) : {}),
    [draft, files],
  );
  const dirty = Object.keys(patch).length > 0;
  const current = SLOTS.find((item) => item.key === slot) ?? SLOTS[0];
  // 键盘弹起时把弹层整体抬上去，并压缩到剩余空间内（否则顶部会溢出屏幕）。
  const sheetMaxHeight = Math.min(
    windowHeight * 0.85,
    Math.max(260, windowHeight - keyboardHeight - 60),
  );

  return (
    <Modal visible={visible} transparent animationType="slide" onRequestClose={onCancel}>
      <View style={layout.backdrop}>
        <Pressable style={StyleSheet.absoluteFill} onPress={onCancel} accessibilityLabel="关闭" />
        <View
          style={[
            styles.sheet,
            layout.sheet,
            layout.floating && floatingRadiusOverrides.sheet,
            {
              backgroundColor: theme.container,
              borderColor: theme.border,
              paddingBottom: layout.floating ? 12 : Math.max(insets.bottom, 12) + 8,
              maxHeight: sheetMaxHeight,
              marginBottom: keyboardHeight,
            },
          ]}
        >
          <View style={styles.header}>
            <View style={styles.flex}>
              <Text style={{ color: theme.text, fontSize: 16, fontWeight: '600' }}>编辑身份</Text>
              <Text numberOfLines={1} style={{ color: theme.textTertiary, fontSize: 12 }}>
                {buddyName} · 保存后下一轮生效
              </Text>
            </View>
            <Pressable onPress={onCancel} style={styles.closeButton} accessibilityLabel="关闭">
              <X color={theme.textSecondary} size={18} />
            </Pressable>
          </View>

          {!draft ? (
            <View style={styles.loading}>
              <ActivityIndicator color={theme.textSecondary} />
              <Text style={{ color: theme.textTertiary, fontSize: 13 }}>正在读取身份…</Text>
            </View>
          ) : (
            <>
              <View style={styles.tabs}>
                {SLOTS.map((item) => {
                  const active = item.key === slot;
                  return (
                    <Pressable
                      key={item.key}
                      onPress={() => setSlot(item.key)}
                      style={[
                        styles.tab,
                        {
                          borderColor: active ? theme.primary : theme.border,
                          backgroundColor: active ? theme.fillSecondary : 'transparent',
                        },
                      ]}
                    >
                      <Text style={{ color: active ? theme.text : theme.textSecondary, fontSize: 13 }}>
                        {item.label}
                      </Text>
                    </Pressable>
                  );
                })}
              </View>

              <Text style={{ color: theme.textTertiary, fontSize: 12 }}>{current.hint}</Text>

              <TextInput
                value={draft[slot]}
                onChangeText={(text) => setDraft({ ...draft, [slot]: text })}
                placeholder={current.placeholder}
                placeholderTextColor={theme.textTertiary}
                multiline
                textAlignVertical="top"
                style={[
                  styles.input,
                  { color: theme.text, backgroundColor: theme.fillSecondary, borderColor: theme.border },
                ]}
              />

              <View style={styles.buttons}>
                <Pressable
                  onPress={onCancel}
                  style={({ pressed }) => [
                    styles.button,
                    { borderColor: theme.border, opacity: pressed ? 0.7 : 1 },
                  ]}
                >
                  <Text style={{ color: theme.textSecondary, fontSize: 15 }}>取消</Text>
                </Pressable>
                <Pressable
                  onPress={() => onSave(patch)}
                  disabled={!dirty}
                  style={({ pressed }) => [
                    styles.button,
                    {
                      backgroundColor: theme.primary,
                      borderColor: theme.primary,
                      opacity: !dirty ? 0.4 : pressed ? 0.8 : 1,
                    },
                  ]}
                >
                  <Text style={{ color: theme.onPrimary, fontSize: 15, fontWeight: '600' }}>保存</Text>
                </Pressable>
              </View>
            </>
          )}
        </View>
      </View>
    </Modal>
  );
}

const styles = StyleSheet.create({
  flex: { flex: 1 },
  backdrop: { flex: 1, justifyContent: 'flex-end', backgroundColor: 'rgba(0,0,0,0.45)' },
  sheet: {
    maxHeight: '85%',
    borderTopLeftRadius: 16,
    borderTopRightRadius: 16,
    borderWidth: StyleSheet.hairlineWidth,
    paddingHorizontal: 14,
    paddingTop: 12,
    gap: 10,
  },
  header: { flexDirection: 'row', alignItems: 'center', gap: 10 },
  closeButton: { width: 32, height: 32, alignItems: 'center', justifyContent: 'center' },
  loading: { minHeight: 160, alignItems: 'center', justifyContent: 'center', gap: 10 },
  tabs: { flexDirection: 'row', gap: 8 },
  tab: {
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 999,
    paddingHorizontal: 12,
    paddingVertical: 6,
  },
  input: {
    flex: 1,
    minHeight: 180,
    maxHeight: 360,
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 10,
    paddingHorizontal: 12,
    paddingVertical: 10,
    fontSize: 14,
    lineHeight: 20,
  },
  buttons: { flexDirection: 'row', gap: 10 },
  button: {
    flex: 1,
    minHeight: 44,
    borderRadius: 10,
    borderWidth: StyleSheet.hairlineWidth,
    alignItems: 'center',
    justifyContent: 'center',
  },
});
