// 新建伙伴弹层（手机端）。
//
// 与桌面的创建弹窗对齐：名字必填，头像从桌面下发的预设里挑，模型可以单独
// 指定或跟随全局。三件事都必须在创建时定下来，因为头像落在 Profile、
// 模型落在 canonical 会话——创建之后再改需要 PATCH 与会话模型两个接口，
// 而这两处 UI 目前三端都还没有入口（见 docs/status/buddy-assistant-spec.md §4.11）。
//
// 为什么不用 PromptSheet（只有一个输入框）：头像要能看见、模型要能选档位，
// 都不是一行文本能表达的。身份（SOUL）等长文本不在这里编辑——那是创建后
// 的「编辑身份」弹层，只在下一轮生效，与创建是无重叠的两条路径。
//
// 预设头像清单来自 GET /api/buddies/avatar-presets（桌面真源）。旧桌面没有
// 这个接口时静默隐藏头像区：不造一份本地数组，避免与桌面造型/默认值漂移。

import { useEffect, useMemo, useState } from 'react';
import {
  ActivityIndicator,
  Keyboard,
  Modal,
  Pressable,
  ScrollView,
  StyleSheet,
  Text,
  TextInput,
  useWindowDimensions,
  View,
} from 'react-native';
import { useSafeAreaInsets } from 'react-native-safe-area-context';
import { X } from 'lucide-react-native';

import type {
  AvatarPreset,
  BuddyCreateInput,
  BuddyProfile,
  ModelsResponse,
} from '../api/types';
import { ModelPicker, type ModelSelectionState } from './model-sheet';
import { flattenModels, nextReasoningLevel, type ModelListItem } from './models';
import { buildBuddyCreateInput } from './buddies';
import { BuddyAvatar } from './buddy-avatar';
import type { Theme } from '../ui/theme';

/** 预设头像网格里用完整 BuddyProfile 形状渲染，这里只造一个最小占位。 */
function presetBuddy(token: string): BuddyProfile {
  return {
    id: 'preset',
    displayName: '',
    description: '',
    avatar: token,
    status: 'active',
  };
}

export function BuddyCreateSheet({
  visible,
  theme,
  submitting,
  presets,
  presetsLoading,
  presetsError,
  defaultAvatar,
  models,
  modelsLoading,
  modelsError,
  onCancel,
  onSubmit,
}: {
  visible: boolean;
  theme: Theme;
  /** 创建中：按钮转圈并禁用，避免重复提交建出两个伙伴。 */
  submitting: boolean;
  presets: AvatarPreset[] | null;
  presetsLoading: boolean;
  presetsError: string | null;
  /** 桌面默认头像 token（接口返回的 default；没有时用空串表示「由桌面兜底」）。 */
  defaultAvatar: string;
  models: ModelsResponse | null;
  modelsLoading: boolean;
  modelsError: string | null;
  onCancel: () => void;
  onSubmit: (input: BuddyCreateInput) => void;
}) {
  const insets = useSafeAreaInsets();
  const { height: windowHeight } = useWindowDimensions();
  const [name, setName] = useState('');
  // 空串表示「跟随桌面默认头像」：不在手机端写死 agent:12:1。
  const [avatar, setAvatar] = useState('');
  const [selection, setSelection] = useState<ModelSelectionState>({
    providerId: '',
    modelId: '',
    reasoningLevel: '',
  });
  const [keyboardHeight, setKeyboardHeight] = useState(0);

  // 每次打开都从干净草稿开始（上一个伙伴的名字/头像不能漏到下一次）。
  useEffect(() => {
    if (!visible) {
      setKeyboardHeight(0);
      return;
    }
    setName('');
    setAvatar('');
    setSelection({ providerId: '', modelId: '', reasoningLevel: '' });
    const show = Keyboard.addListener('keyboardDidShow', (e) => {
      setKeyboardHeight(e.endCoordinates.height);
    });
    const hide = Keyboard.addListener('keyboardDidHide', () => setKeyboardHeight(0));
    return () => {
      show.remove();
      hide.remove();
    };
  }, [visible]);

  const modelItems = useMemo(() => flattenModels(models?.providers), [models]);
  const currentModel = useMemo(
    () =>
      modelItems.find(
        (m) => m.providerId === selection.providerId && m.id === selection.modelId,
      ) ?? modelItems.find((m) => m.id === selection.modelId),
    [modelItems, selection.providerId, selection.modelId],
  );
  const modelLabel = currentModel
    ? `${currentModel.providerName} · ${currentModel.name || currentModel.id}`
    : '跟随全局默认模型';

  const trimmedName = name.trim();
  const canSubmit = Boolean(trimmedName) && !submitting;

  // 入参折算是纯函数（buildBuddyCreateInput）：头像/模型各有「一起发或都不发」
  // 的契约约束，只在该文件里定义一次。
  const submit = () => {
    if (!canSubmit) return;
    onSubmit(
      buildBuddyCreateInput({
        name: trimmedName,
        avatar,
        model: currentModel
          ? {
              providerId: currentModel.providerId,
              modelId: currentModel.id,
              reasoningLevel: selection.reasoningLevel,
            }
          : null,
      }),
    );
  };

  const selectModel = (item: ModelListItem) => {
    setSelection((prev) => ({
      providerId: item.providerId,
      modelId: item.id,
      // 切模型时档位只取新模型自己声明的第一档；旧模型的档位在新模型上可能非法。
      reasoningLevel: nextReasoningLevel(item, prev.reasoningLevel),
    }));
  };

  const sheetMaxHeight = Math.min(
    windowHeight * 0.9,
    Math.max(320, windowHeight - keyboardHeight - 40),
  );

  return (
    <Modal visible={visible} transparent animationType="slide" onRequestClose={onCancel}>
      <View style={styles.backdrop}>
        <Pressable style={StyleSheet.absoluteFill} onPress={onCancel} accessibilityLabel="关闭" />
        <View
          style={[
            styles.sheet,
            {
              backgroundColor: theme.container,
              borderColor: theme.border,
              paddingBottom: Math.max(insets.bottom, 12) + 8,
              maxHeight: sheetMaxHeight,
              marginBottom: keyboardHeight,
            },
          ]}
        >
          <View style={styles.header}>
            <View style={styles.flex}>
              <Text style={{ color: theme.text, fontSize: 16, fontWeight: '600' }}>新建伙伴</Text>
              <Text numberOfLines={1} style={{ color: theme.textTertiary, fontSize: 12 }}>
                会同时建好它自己的项目与长期会话
              </Text>
            </View>
            <Pressable onPress={onCancel} style={styles.closeButton} accessibilityLabel="关闭">
              <X color={theme.textSecondary} size={18} />
            </Pressable>
          </View>

          <ScrollView
            style={styles.flex}
            contentContainerStyle={styles.body}
            keyboardShouldPersistTaps="handled"
          >
            <TextInput
              value={name}
              onChangeText={setName}
              placeholder="伙伴名字（例如 小满）"
              placeholderTextColor={theme.textTertiary}
              autoFocus
              returnKeyType="done"
              style={[
                styles.nameInput,
                { color: theme.text, backgroundColor: theme.fillSecondary, borderColor: theme.border },
              ]}
            />

            {/* 头像：桌面下发的预设，点一次就选中；默认项由 desktop 标出。 */}
            {presetsLoading && !presets ? (
              <View style={styles.center}>
                <ActivityIndicator color={theme.textSecondary} />
              </View>
            ) : presets && presets.length > 0 ? (
              <View style={styles.section}>
                <Text style={{ color: theme.textSecondary, fontSize: 13 }}>头像</Text>
                <View style={styles.avatarRow}>
                  {presets.map((preset) => {
                    const selected = avatar
                      ? avatar === preset.token
                      : preset.token === defaultAvatar;
                    return (
                      <Pressable
                        key={preset.token}
                        accessibilityRole="button"
                        accessibilityLabel={`选择头像 ${preset.token}`}
                        onPress={() => setAvatar(preset.token)}
                        style={[
                          styles.avatarCell,
                          { borderColor: selected ? theme.primary : theme.border },
                        ]}
                      >
                        <BuddyAvatar
                          buddy={presetBuddy(preset.token)}
                          size={32}
                          theme={theme}
                          // 网格里 12 个头像都不做动效：它们只是选项，不是状态。
                          animated={false}
                          accessible={false}
                        />
                      </Pressable>
                    );
                  })}
                </View>
              </View>
            ) : presetsError ? (
              <Text style={{ color: theme.textTertiary, fontSize: 12 }}>
                头像列表读取失败，将由桌面使用默认头像（{presetsError}）
              </Text>
            ) : null}

            <View style={styles.section}>
              <View style={styles.sectionHead}>
                <Text style={{ color: theme.textSecondary, fontSize: 13 }}>模型</Text>
                <Text numberOfLines={1} style={{ color: theme.textTertiary, fontSize: 12, flex: 1 }}>
                  {modelLabel}
                </Text>
                {currentModel ? (
                  <Pressable
                    onPress={() => setSelection({ providerId: '', modelId: '', reasoningLevel: '' })}
                    accessibilityLabel="改为跟随全局默认模型"
                  >
                    <Text style={{ color: theme.primary, fontSize: 12 }}>跟随全局</Text>
                  </Pressable>
                ) : null}
              </View>
              {modelsError ? (
                <Text style={{ color: theme.textTertiary, fontSize: 12 }}>{modelsError}</Text>
              ) : null}
              <ModelPicker
                theme={theme}
                models={models}
                loading={modelsLoading}
                error={null}
                current={selection}
                busy={submitting}
                listMaxHeight={220}
                emptyText="桌面还没有可用模型；创建后可在会话里再选"
                onSelectModel={selectModel}
                onSelectLevel={(level) => setSelection((prev) => ({ ...prev, reasoningLevel: level }))}
              />
              <Text style={{ color: theme.textTertiary, fontSize: 12 }}>
                {currentModel
                  ? '该模型只用于这位伙伴的主会话'
                  : '跟随全局默认模型；之后也可以按会话单独切换'}
              </Text>
            </View>
          </ScrollView>

          <View style={styles.buttons}>
            <Pressable
              onPress={onCancel}
              disabled={submitting}
              style={({ pressed }) => [
                styles.button,
                { borderColor: theme.border, opacity: submitting ? 0.5 : pressed ? 0.7 : 1 },
              ]}
            >
              <Text style={{ color: theme.textSecondary, fontSize: 15 }}>取消</Text>
            </Pressable>
            <Pressable
              onPress={submit}
              disabled={!canSubmit}
              style={({ pressed }) => [
                styles.button,
                {
                  backgroundColor: theme.primary,
                  borderColor: theme.primary,
                  opacity: !canSubmit ? 0.4 : pressed ? 0.8 : 1,
                },
              ]}
            >
              {submitting ? (
                <ActivityIndicator color={theme.onPrimary} />
              ) : (
                <Text style={{ color: theme.onPrimary, fontSize: 15, fontWeight: '600' }}>
                  创建伙伴
                </Text>
              )}
            </Pressable>
          </View>
        </View>
      </View>
    </Modal>
  );
}

const styles = StyleSheet.create({
  flex: { flex: 1 },
  backdrop: { flex: 1, justifyContent: 'flex-end', backgroundColor: 'rgba(0,0,0,0.45)' },
  sheet: {
    borderTopLeftRadius: 16,
    borderTopRightRadius: 16,
    borderWidth: StyleSheet.hairlineWidth,
    paddingHorizontal: 14,
    paddingTop: 12,
    gap: 10,
  },
  header: { flexDirection: 'row', alignItems: 'center', gap: 10 },
  closeButton: { width: 32, height: 32, alignItems: 'center', justifyContent: 'center' },
  body: { gap: 12, paddingVertical: 4 },
  nameInput: {
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 10,
    paddingHorizontal: 12,
    paddingVertical: 10,
    fontSize: 15,
    minHeight: 44,
  },
  center: { paddingVertical: 16, alignItems: 'center' },
  section: { gap: 8 },
  sectionHead: { flexDirection: 'row', alignItems: 'center', gap: 8 },
  avatarRow: { flexDirection: 'row', flexWrap: 'wrap', gap: 8 },
  avatarCell: {
    width: 44,
    height: 44,
    borderRadius: 12,
    borderWidth: StyleSheet.hairlineWidth,
    alignItems: 'center',
    justifyContent: 'center',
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
