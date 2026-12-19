import { useCallback, useEffect, useMemo, useState } from 'react';
import { ActivityIndicator, Platform, StyleSheet, Text, TextInput, View } from 'react-native';

import type { UserInstructions } from '../../src/api/types';
import { SettingsPage, SettingsSection } from '../../src/settings/ui';
import { useAppStore } from '../../src/store/app';
import { ErrorNote, PrimaryButton, SecondaryButton } from '../../src/ui/components';
import { useTheme } from '../../src/ui/theme';

// 个性化指令：读写桌面 AGENTS.md 正文（与 Web 端同一接口）。
//
// 保存后即刻作用于后续轮次；超过服务端上限时禁止保存，避免「看起来保存了
// 但 Agent 只读到前 100 KB」的静默截断。

/** utf8Bytes 计算 UTF-8 字节数；Hermes 没有 TextEncoder，手写一遍。 */
function utf8Bytes(text: string): number {
  let bytes = 0;
  for (const ch of text) {
    const code = ch.codePointAt(0) ?? 0;
    bytes += code <= 0x7f ? 1 : code <= 0x7ff ? 2 : code <= 0xffff ? 3 : 4;
  }
  return bytes;
}

export default function InstructionsScreen() {
  const theme = useTheme();
  const client = useAppStore((s) => s.client);

  const [data, setData] = useState<UserInstructions | null>(null);
  const [draft, setDraft] = useState('');
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [saved, setSaved] = useState(false);

  const load = useCallback(async () => {
    if (!client) {
      setError('还没有连接桌面');
      setLoading(false);
      return;
    }
    setLoading(true);
    setError('');
    try {
      const next = await client.getUserInstructions();
      setData(next);
      setDraft(next.content || '');
    } catch (e) {
      setError(errText(e));
    } finally {
      setLoading(false);
    }
  }, [client]);

  useEffect(() => {
    void load();
  }, [load]);

  const bytes = useMemo(() => utf8Bytes(draft), [draft]);
  const maxBytes = data?.maxBytes || 102400;
  const overLimit = bytes > maxBytes;
  const dirty = data !== null && draft !== data.content;

  const save = async () => {
    if (!client || !dirty || overLimit) return;
    setSaving(true);
    setError('');
    try {
      const res = await client.saveUserInstructions(draft);
      setData((prev) =>
        prev ? { ...prev, content: res.content, filePath: res.filePath } : prev,
      );
      setDraft(res.content);
      setSaved(true);
      setTimeout(() => setSaved(false), 1800);
    } catch (e) {
      setError(errText(e));
    } finally {
      setSaving(false);
    }
  };

  return (
    <SettingsPage title="个性化指令">
      <Text style={{ color: theme.textTertiary, fontSize: 12, lineHeight: 18 }}>
        每轮对话注入系统提示词的 AGENTS 正文。保存后即刻作用于后续轮次；
        技术术语与代码标识保持原样。
      </Text>

      {error ? <ErrorNote text={error} theme={theme} /> : null}
      {error ? <SecondaryButton label="重试" onPress={() => void load()} theme={theme} /> : null}

      {loading && !data ? (
        <View style={styles.center}>
          <ActivityIndicator color={theme.textTertiary} />
          <Text style={{ color: theme.textTertiary, fontSize: 12 }}>正在读取指令文件…</Text>
        </View>
      ) : (
        <>
          <SettingsSection
            title="内容"
            description={data?.filePath || '保存位置由桌面端决定'}
          >
            <View style={{ padding: 12 }}>
              <TextInput
                multiline
                onChangeText={setDraft}
                placeholder="例如：始终使用中文回答；提交前必须运行 pnpm lint；不要修改 xxx 目录…"
                placeholderTextColor={theme.textTertiary}
                style={[
                  styles.editor,
                  {
                    borderColor: overLimit ? theme.error : theme.border,
                    backgroundColor: theme.fillSecondary,
                    color: theme.text,
                  },
                ]}
                textAlignVertical="top"
                value={draft}
              />
              <View style={styles.metaRow}>
                <Text
                  style={{
                    color: overLimit ? theme.error : theme.textTertiary,
                    fontSize: 11,
                    flex: 1,
                  }}
                >
                  {data?.truncated
                    ? '文件超长已截断读取，请精简后再保存'
                    : '保存后即刻作用于后续轮次'}
                </Text>
                <Text
                  style={{
                    color: overLimit ? theme.error : theme.textTertiary,
                    fontSize: 11,
                  }}
                >
                  {(bytes / 1024).toFixed(1)} / {(maxBytes / 1024).toFixed(0)} KiB
                </Text>
              </View>
            </View>
          </SettingsSection>

          <View style={{ gap: 10 }}>
            <PrimaryButton
              disabled={!dirty || saving || overLimit}
              label={saving ? '保存中…' : saved ? '已保存' : '保存'}
              onPress={() => void save()}
              theme={theme}
            />
            <SecondaryButton
              disabled={loading}
              label="重新读取"
              onPress={() => void load()}
              theme={theme}
            />
          </View>
        </>
      )}
    </SettingsPage>
  );
}

function errText(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}

const MONO = Platform.select({ ios: 'Menlo', android: 'monospace', default: 'monospace' });

const styles = StyleSheet.create({
  center: { alignItems: 'center', gap: 8, paddingVertical: 24 },
  editor: {
    minHeight: 260,
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 10,
    padding: 12,
    fontSize: 13,
    lineHeight: 20,
    fontFamily: MONO,
  },
  metaRow: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 12,
    marginTop: 8,
  },
});
