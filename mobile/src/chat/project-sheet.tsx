// 项目选择面板（新建任务草稿态用）。
//
// 只为「这个任务属于哪个项目」服务：列表顶部「新建任务」不再直接建会话，
// 先在草稿页选项目，首次发送时才真正创建。这样取消返回不会在桌面留下空会话。

import { FlatList, Modal, Pressable, StyleSheet, Text, View } from 'react-native';
import { useSafeAreaInsets } from 'react-native-safe-area-context';
import { Check, Folder, Inbox, X } from 'lucide-react-native';

import type { ProjectItem } from '../api/types';
import type { Theme } from '../ui/theme';
import { floatingRadiusOverrides, useSheetLayout } from '../ui/sheet-layout';

export interface ProjectSheetProps {
  visible: boolean;
  onClose: () => void;
  theme: Theme;
  projects: ProjectItem[];
  /** 空串表示「任务」（未归类）。 */
  selectedId: string;
  onSelect: (projectId: string) => void;
}

export function ProjectSheet({
  visible,
  onClose,
  theme,
  projects,
  selectedId,
  onSelect,
}: ProjectSheetProps) {
  const insets = useSafeAreaInsets();
  const layout = useSheetLayout();
  // 「任务」与项目同级：未归类任务不是某个项目，放在列表第一项。
  const items: { id: string; name: string; project: boolean }[] = [
    { id: '', name: '任务', project: false },
    ...projects.map((p) => ({ id: p.id, name: p.name || p.id, project: true })),
  ];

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
            <Text style={{ color: theme.text, fontSize: 16, fontWeight: '600' }}>选择项目</Text>
            <Pressable onPress={onClose} style={styles.closeButton} accessibilityLabel="关闭">
              <X color={theme.textSecondary} size={18} />
            </Pressable>
          </View>
          <FlatList
            data={items}
            keyExtractor={(item) => item.id || '__inbox__'}
            style={styles.list}
            renderItem={({ item }) => {
              const selected = item.id === selectedId;
              return (
                <Pressable
                  onPress={() => onSelect(item.id)}
                  style={({ pressed }) => [
                    styles.row,
                    {
                      borderColor: selected ? theme.primary : theme.border,
                      backgroundColor: selected ? theme.fillSecondary : 'transparent',
                      opacity: pressed ? 0.7 : 1,
                    },
                  ]}
                >
                  {item.project ? (
                    <Folder color={theme.textSecondary} size={15} />
                  ) : (
                    <Inbox color={theme.textSecondary} size={15} />
                  )}
                  <Text numberOfLines={1} style={{ color: theme.text, fontSize: 14, flex: 1 }}>
                    {item.name}
                  </Text>
                  {selected ? <Check color={theme.primary} size={16} /> : null}
                </Pressable>
              );
            }}
            ListEmptyComponent={
              <Text style={{ color: theme.textTertiary, fontSize: 13, padding: 12 }}>
                还没有项目
              </Text>
            }
          />
        </View>
      </View>
    </Modal>
  );
}

const styles = StyleSheet.create({
  backdrop: { flex: 1, justifyContent: 'flex-end', backgroundColor: 'rgba(0,0,0,0.45)' },
  sheet: {
    maxHeight: '70%',
    borderTopLeftRadius: 16,
    borderTopRightRadius: 16,
    borderWidth: StyleSheet.hairlineWidth,
    paddingHorizontal: 14,
    paddingTop: 12,
    gap: 10,
  },
  header: { flexDirection: 'row', alignItems: 'center', justifyContent: 'space-between' },
  closeButton: { width: 32, height: 32, alignItems: 'center', justifyContent: 'center' },
  list: { maxHeight: 360 },
  row: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 10,
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 10,
    paddingHorizontal: 12,
    paddingVertical: 10,
    marginBottom: 6,
  },
});
