// 工具产物条：截图缩略图 + 文件 chips。
//
// 图片通过 /api/artifacts 读取（capability 已拼在 URL 前缀里），点击进全屏预览；
// 非图片只展示名字/大小，不做「在手机打开主机文件」的危险动作。

import { Image, Pressable, StyleSheet, Text, View } from 'react-native';
import { FileText } from 'lucide-react-native';

import type { ToolArtifact } from '../api/types';
import { useAppStore } from '../store/app';
import type { Theme } from '../ui/theme';

export function ArtifactStrip({
  sessionId,
  callId,
  artifacts,
  theme,
  onPreview,
}: {
  sessionId: string;
  callId: string;
  artifacts?: ToolArtifact[];
  theme: Theme;
  onPreview: (uri: string, title: string) => void;
}) {
  const client = useAppStore((s) => s.client);
  if (!client || !artifacts?.length) return null;

  return (
    <View style={styles.root}>
      {artifacts.map((artifact) => {
        const name = artifact.name || artifact.label || artifact.id;
        if (artifact.kind === 'image') {
          const uri = client.artifactUrl(sessionId, callId, artifact.id);
          return (
            <Pressable
              key={artifact.id}
              accessibilityLabel={`预览图片 ${name}`}
              onPress={() => onPreview(uri, name)}
              style={[styles.thumb, { borderColor: theme.border, backgroundColor: theme.fillSecondary }]}
            >
              <Image source={{ uri }} style={styles.thumbImage} resizeMode="cover" />
            </Pressable>
          );
        }
        return (
          <View
            key={artifact.id}
            style={[styles.fileChip, { borderColor: theme.border, backgroundColor: theme.fillSecondary }]}
          >
            <FileText color={theme.textTertiary} size={13} />
            <Text numberOfLines={1} style={{ color: theme.textSecondary, fontSize: 11, maxWidth: 170 }}>
              {name}
            </Text>
            {artifact.bytes ? (
              <Text style={{ color: theme.textTertiary, fontSize: 10 }}>{formatBytes(artifact.bytes)}</Text>
            ) : null}
          </View>
        );
      })}
    </View>
  );
}

function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

const styles = StyleSheet.create({
  root: { flexDirection: 'row', flexWrap: 'wrap', gap: 8, marginTop: 8 },
  thumb: {
    width: 88,
    height: 88,
    borderRadius: 8,
    borderWidth: StyleSheet.hairlineWidth,
    overflow: 'hidden',
  },
  thumbImage: { width: '100%', height: '100%' },
  fileChip: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 6,
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 8,
    paddingHorizontal: 8,
    paddingVertical: 6,
    maxWidth: '100%',
  },
});
