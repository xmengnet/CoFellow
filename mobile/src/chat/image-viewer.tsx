// 全屏图片预览：消息图片与工具产物共用一个轻量弹窗。

import { Image, Modal, Pressable, StyleSheet, Text, View } from 'react-native';
import { SafeAreaView } from 'react-native-safe-area-context';
import { X } from 'lucide-react-native';

import type { Theme } from '../ui/theme';

export function ImageViewer({
  visible,
  uri,
  title,
  theme,
  onClose,
}: {
  visible: boolean;
  uri: string;
  title?: string;
  theme: Theme;
  onClose: () => void;
}) {
  return (
    <Modal visible={visible} transparent animationType="fade" onRequestClose={onClose}>
      <View style={styles.root}>
        <SafeAreaView style={styles.safe} edges={['top', 'bottom']}>
          <View style={styles.header}>
            <Text numberOfLines={1} style={styles.title}>
              {title || '图片'}
            </Text>
            <Pressable onPress={onClose} hitSlop={12} accessibilityLabel="关闭图片">
              <X color="#ffffff" size={22} />
            </Pressable>
          </View>
          {uri ? (
            <Image source={{ uri }} style={styles.image} resizeMode="contain" />
          ) : (
            <View style={styles.empty}>
              <Text style={{ color: theme.textTertiary }}>图片不可用</Text>
            </View>
          )}
        </SafeAreaView>
      </View>
    </Modal>
  );
}

const styles = StyleSheet.create({
  root: { flex: 1, backgroundColor: '#000000' },
  safe: { flex: 1 },
  header: {
    height: 48,
    paddingHorizontal: 16,
    flexDirection: 'row',
    alignItems: 'center',
    gap: 12,
  },
  title: { color: '#ffffff', fontSize: 14, flex: 1 },
  image: { flex: 1, width: '100%' },
  empty: { flex: 1, alignItems: 'center', justifyContent: 'center' },
});
