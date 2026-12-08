// 会话级「知识库」选择面板（聊天页底部弹出）。
//
// 勾选哪些库，kb_search/kb_read/kb_manage 就只在哪些库里工作——语义与桌面
// 输入框「＋ → 知识库」完全一致（都写会话的 KnowledgeBaseIDs）。
//
// 一个都不勾 = 不限制：与桌面同一口径（空列表时工具可检索全部库）。
// 面板里那句提示必须说清这一点，否则用户会误以为「空 = 禁用知识库」。

import { BookOpen, Check, X } from 'lucide-react-native';
import { Modal, Pressable, ScrollView, StyleSheet, Text, View } from 'react-native';
import { useSafeAreaInsets } from 'react-native-safe-area-context';

import type { KnowledgeBaseEntry } from '../api/types';
import type { Theme } from '../ui/theme';
import { floatingRadiusOverrides, useSheetLayout } from '../ui/sheet-layout';

export interface KnowledgeSheetProps {
  visible: boolean;
  onClose: () => void;
  theme: Theme;
  bases: KnowledgeBaseEntry[];
  loading: boolean;
  error: string | null;
  /** 当前会话启用的库 ID。 */
  enabled: string[];
  /** 保存中：禁用交互，避免连点产生多次 PATCH。 */
  busy: boolean;
  onToggle: (id: string) => void;
  /** 管理入口：跳到设置里的知识库页。 */
  onManage: () => void;
}

export function KnowledgeSheet({
  visible,
  onClose,
  theme,
  bases,
  loading,
  error,
  enabled,
  busy,
  onToggle,
  onManage,
}: KnowledgeSheetProps) {
  const insets = useSafeAreaInsets();
  const layout = useSheetLayout();
  const enabledSet = new Set(enabled);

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
              // 浮卡不贴屏幕边缘，手势条压不到内容，无需额外底部留白。
              paddingBottom: layout.floating ? 12 : Math.max(insets.bottom, 12) + 8,
            },
          ]}
        >
          <View style={styles.header}>
            <View style={styles.headerTitle}>
              <BookOpen color={theme.textSecondary} size={17} />
              <Text style={{ color: theme.text, fontSize: 16, fontWeight: '600' }}>知识库</Text>
            </View>
            <Pressable onPress={onClose} style={styles.closeButton} accessibilityLabel="关闭">
              <X color={theme.textSecondary} size={18} />
            </Pressable>
          </View>

          <Text style={{ color: theme.textTertiary, fontSize: 12, lineHeight: 17 }}>
            {enabled.length === 0
              ? '未启用任何库：模型可以检索全部知识库。勾选后只在这些库里查。'
              : `已启用 ${enabled.length} 个库：模型的检索只落在这些库里。`}
          </Text>

          {loading && bases.length === 0 ? (
            <Text style={{ color: theme.textTertiary, fontSize: 13, paddingVertical: 22 }}>
              加载中…
            </Text>
          ) : error ? (
            <Text style={{ color: theme.error, fontSize: 13, paddingVertical: 18 }}>{error}</Text>
          ) : bases.length === 0 ? (
            <View style={styles.empty}>
              <Text style={{ color: theme.textSecondary, fontSize: 13 }}>这台电脑上还没有知识库</Text>
              <Pressable onPress={onManage} style={styles.manage}>
                <Text style={{ color: theme.link, fontSize: 13 }}>去创建</Text>
              </Pressable>
            </View>
          ) : (
            <ScrollView style={styles.list} contentContainerStyle={{ gap: 2 }}>
              {bases.map((base) => {
                const on = enabledSet.has(base.id);
                return (
                  <Pressable
                    key={base.id}
                    disabled={busy}
                    onPress={() => onToggle(base.id)}
                    style={({ pressed }) => [
                      styles.row,
                      {
                        backgroundColor: pressed ? theme.fillSecondary : 'transparent',
                        opacity: busy ? 0.5 : 1,
                      },
                    ]}
                  >
                    <View style={{ flex: 1, gap: 2 }}>
                      <Text numberOfLines={1} style={{ color: theme.text, fontSize: 15 }}>
                        {base.name}
                      </Text>
                      <Text style={{ color: theme.textTertiary, fontSize: 12 }}>
                        {base.stats.total > 0 ? `${base.stats.total} 条` : '空库'}
                        {base.description ? ` · ${base.description}` : ''}
                      </Text>
                    </View>
                    <View
                      style={[
                        styles.checkbox,
                        {
                          borderColor: on ? theme.link : theme.border,
                          backgroundColor: on ? theme.link : 'transparent',
                        },
                      ]}
                    >
                      {on ? <Check color={theme.onPrimary} size={13} /> : null}
                    </View>
                  </Pressable>
                );
              })}
            </ScrollView>
          )}

          <Pressable onPress={onManage} style={styles.footer}>
            <Text style={{ color: theme.textSecondary, fontSize: 13 }}>管理知识库与导入资料</Text>
          </Pressable>
        </View>
      </View>
    </Modal>
  );
}

const styles = StyleSheet.create({
  backdrop: { flex: 1, justifyContent: 'flex-end', backgroundColor: 'rgba(0,0,0,0.35)' },
  sheet: {
    borderTopLeftRadius: 18,
    borderTopRightRadius: 18,
    borderWidth: StyleSheet.hairlineWidth,
    paddingHorizontal: 16,
    paddingTop: 14,
    gap: 10,
  },
  header: { flexDirection: 'row', alignItems: 'center', justifyContent: 'space-between' },
  headerTitle: { flexDirection: 'row', alignItems: 'center', gap: 7 },
  closeButton: { padding: 4 },
  list: { maxHeight: 300 },
  row: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 12,
    paddingVertical: 11,
    paddingHorizontal: 8,
    borderRadius: 9,
  },
  checkbox: {
    width: 20,
    height: 20,
    borderRadius: 6,
    borderWidth: 1.5,
    alignItems: 'center',
    justifyContent: 'center',
  },
  empty: { paddingVertical: 18, gap: 8, alignItems: 'center' },
  manage: { paddingVertical: 4 },
  footer: { alignItems: 'center', paddingTop: 6 },
});
