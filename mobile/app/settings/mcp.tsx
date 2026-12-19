import { useCallback, useEffect, useState, type ReactNode } from 'react';
import {
  ActivityIndicator,
  Alert,
  Platform,
  Pressable,
  StyleSheet,
  Text,
  TextInput,
  View,
} from 'react-native';

import type { MCPServerView } from '../../src/api/types';
import {
  Badge,
  Segmented,
  SettingsDivider,
  SettingsPage,
  SettingsSection,
} from '../../src/settings/ui';
import { useAppStore } from '../../src/store/app';
import { ErrorNote, PrimaryButton, SecondaryButton } from '../../src/ui/components';
import { useTheme, type Theme } from '../../src/ui/theme';

// MCP 服务器：列表 + 新增/编辑 + 重连/删除。
//
// 手机端只做常用字段（名称/类型/命令或地址/参数）；env 与 headers 属于
// 桌面端的完整编辑器，避免在手机上输入大段 JSON。保存后服务端会热重连。

type McpType = 'stdio' | 'http' | 'sse';

const TYPE_OPTIONS: Array<{ value: McpType; label: string }> = [
  { value: 'stdio', label: 'stdio' },
  { value: 'http', label: 'HTTP' },
  { value: 'sse', label: 'SSE' },
];

interface FormState {
  name: string;
  type: McpType;
  command: string;
  url: string;
  args: string;
}

const EMPTY_FORM: FormState = { name: '', type: 'stdio', command: '', url: '', args: '' };

export default function McpScreen() {
  const theme = useTheme();
  const client = useAppStore((s) => s.client);

  const [servers, setServers] = useState<MCPServerView[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [form, setForm] = useState<FormState | null>(null);
  const [saving, setSaving] = useState(false);
  const [busy, setBusy] = useState('');

  const load = useCallback(async () => {
    if (!client) {
      setError('还没有连接桌面');
      setLoading(false);
      return;
    }
    setLoading(true);
    setError('');
    try {
      setServers(await client.getMcpServers());
    } catch (e) {
      setError(errText(e));
    } finally {
      setLoading(false);
    }
  }, [client]);

  useEffect(() => {
    void load();
  }, [load]);

  const startAdd = () => setForm({ ...EMPTY_FORM });
  const startEdit = (srv: MCPServerView) =>
    setForm({
      name: srv.name,
      type: (srv.type as McpType) || 'stdio',
      command: srv.command || '',
      url: srv.url || '',
      args: (srv.args || []).join(' '),
    });

  const save = async () => {
    if (!client || !form) return;
    const name = form.name.trim();
    if (!name) {
      setError('请填写服务器名称');
      return;
    }
    if (form.type === 'stdio' && !form.command.trim()) {
      setError('stdio 服务器需要填写命令');
      return;
    }
    if (form.type !== 'stdio' && !form.url.trim()) {
      setError('HTTP/SSE 服务器需要填写地址');
      return;
    }
    setSaving(true);
    setError('');
    try {
      const server: Record<string, unknown> =
        form.type === 'stdio'
          ? {
              type: 'stdio',
              command: form.command.trim(),
              args: form.args.split(/\s+/).filter(Boolean),
            }
          : { type: form.type, url: form.url.trim() };
      await client.saveMcpServer(name, server);
      setForm(null);
      await load();
    } catch (e) {
      setError(errText(e));
    } finally {
      setSaving(false);
    }
  };

  const reconnect = async (name: string) => {
    if (!client) return;
    setBusy(name);
    setError('');
    try {
      await client.reconnectMcpServer(name);
      // 握手在后台执行；稍后再拉一次状态。
      setTimeout(() => void load(), 1200);
    } catch (e) {
      setError(errText(e));
    } finally {
      setBusy('');
    }
  };

  const remove = (name: string) => {
    if (!client) return;
    Alert.alert('删除 MCP 服务器', `确定删除「${name}」吗？`, [
      { text: '取消', style: 'cancel' },
      {
        text: '删除',
        style: 'destructive',
        onPress: () => {
          setBusy(name);
          void client
            .deleteMcpServer(name)
            .then(() => load())
            .catch((e) => setError(errText(e)))
            .finally(() => setBusy(''));
        },
      },
    ]);
  };

  return (
    <SettingsPage title="MCP 服务器">
      <Text style={{ color: theme.textTertiary, fontSize: 12, lineHeight: 18 }}>
        接入本地 stdio 或远程 HTTP/SSE 服务。保存后服务端会热重连；
        环境变量与请求头请在电脑端设置里编辑。
      </Text>

      {error ? <ErrorNote text={error} theme={theme} /> : null}
      {error ? <SecondaryButton label="重试" onPress={() => void load()} theme={theme} /> : null}

      {loading && servers.length === 0 ? (
        <View style={styles.center}>
          <ActivityIndicator color={theme.textTertiary} />
          <Text style={{ color: theme.textTertiary, fontSize: 12 }}>正在读取 MCP 配置…</Text>
        </View>
      ) : (
        <SettingsSection title="已配置" description={`${servers.length} 个`}>
          {servers.length === 0 ? (
            <Text style={{ color: theme.textTertiary, fontSize: 12, padding: 14 }}>
              还没有配置 MCP 服务器。
            </Text>
          ) : (
            servers.map((srv, index) => (
              <View key={srv.name}>
                {index > 0 ? <SettingsDivider /> : null}
                <View style={styles.serverRow}>
                  <View style={{ flex: 1, gap: 3 }}>
                    <View style={styles.serverHead}>
                      <Text style={{ color: theme.text, fontSize: 15 }}>{srv.name}</Text>
                      <Badge text={statusLabel(srv)} />
                      {srv.type && srv.type !== 'stdio' ? (
                        <Badge muted text={srv.type.toUpperCase()} />
                      ) : null}
                    </View>
                    <Text
                      numberOfLines={2}
                      style={{ color: theme.textTertiary, fontSize: 11, fontFamily: MONO }}
                    >
                      {srv.type && srv.type !== 'stdio'
                        ? srv.url
                        : `${srv.command || ''}${
                            srv.args && srv.args.length > 0 ? ` ${srv.args.join(' ')}` : ''
                          }`}
                    </Text>
                    {srv.error ? (
                      <Text style={{ color: theme.error, fontSize: 11 }}>{srv.error}</Text>
                    ) : null}
                  </View>
                  <View style={styles.actions}>
                    <Pressable
                      accessibilityRole="button"
                      accessibilityLabel={`编辑 ${srv.name}`}
                      onPress={() => startEdit(srv)}
                      style={styles.action}
                    >
                      <Text style={{ color: theme.textSecondary, fontSize: 12 }}>编辑</Text>
                    </Pressable>
                    <Pressable
                      accessibilityRole="button"
                      accessibilityLabel={`重连 ${srv.name}`}
                      disabled={busy === srv.name}
                      onPress={() => void reconnect(srv.name)}
                      style={styles.action}
                    >
                      <Text style={{ color: theme.textSecondary, fontSize: 12 }}>
                        {busy === srv.name ? '…' : '重连'}
                      </Text>
                    </Pressable>
                    <Pressable
                      accessibilityRole="button"
                      accessibilityLabel={`删除 ${srv.name}`}
                      disabled={busy === srv.name}
                      onPress={() => remove(srv.name)}
                      style={styles.action}
                    >
                      <Text style={{ color: theme.error, fontSize: 12 }}>删除</Text>
                    </Pressable>
                  </View>
                </View>
              </View>
            ))
          )}
        </SettingsSection>
      )}

      {form ? (
        <SettingsSection title={form.name ? `编辑 ${form.name}` : '添加服务器'}>
          <View style={{ padding: 14, gap: 12 }}>
            <Field label="名称" theme={theme}>
              <TextInput
                autoCapitalize="none"
                autoCorrect={false}
                onChangeText={(name) => setForm((prev) => (prev ? { ...prev, name } : prev))}
                placeholder="例如 github"
                placeholderTextColor={theme.textTertiary}
                style={[styles.input, { borderColor: theme.border, color: theme.text }]}
                value={form.name}
              />
            </Field>
            <Field label="类型" theme={theme}>
              <Segmented
                onChange={(type) => setForm((prev) => (prev ? { ...prev, type } : prev))}
                options={TYPE_OPTIONS}
                value={form.type}
              />
            </Field>
            {form.type === 'stdio' ? (
              <>
                <Field label="命令" theme={theme}>
                  <TextInput
                    autoCapitalize="none"
                    autoCorrect={false}
                    onChangeText={(command) =>
                      setForm((prev) => (prev ? { ...prev, command } : prev))
                    }
                    placeholder="例如 npx"
                    placeholderTextColor={theme.textTertiary}
                    style={[styles.input, { borderColor: theme.border, color: theme.text }]}
                    value={form.command}
                  />
                </Field>
                <Field label="参数（空格分隔）" theme={theme}>
                  <TextInput
                    autoCapitalize="none"
                    autoCorrect={false}
                    onChangeText={(args) => setForm((prev) => (prev ? { ...prev, args } : prev))}
                    placeholder="例如 -y @modelcontextprotocol/server-github"
                    placeholderTextColor={theme.textTertiary}
                    style={[styles.input, { borderColor: theme.border, color: theme.text }]}
                    value={form.args}
                  />
                </Field>
              </>
            ) : (
              <Field label="地址" theme={theme}>
                <TextInput
                  autoCapitalize="none"
                  autoCorrect={false}
                  keyboardType="url"
                  onChangeText={(url) => setForm((prev) => (prev ? { ...prev, url } : prev))}
                  placeholder="https://example.com/mcp"
                  placeholderTextColor={theme.textTertiary}
                  style={[styles.input, { borderColor: theme.border, color: theme.text }]}
                  value={form.url}
                />
              </Field>
            )}
            <View style={{ flexDirection: 'row', gap: 10 }}>
              <View style={{ flex: 1 }}>
                <PrimaryButton
                  disabled={saving}
                  label={saving ? '保存中…' : '保存'}
                  onPress={() => void save()}
                  theme={theme}
                />
              </View>
              <View style={{ flex: 1 }}>
                <SecondaryButton label="取消" onPress={() => setForm(null)} theme={theme} />
              </View>
            </View>
          </View>
        </SettingsSection>
      ) : (
        <SecondaryButton label="添加 MCP 服务器" onPress={startAdd} theme={theme} />
      )}
    </SettingsPage>
  );
}

function Field({
  label,
  theme,
  children,
}: {
  label: string;
  theme: Theme;
  children: ReactNode;
}) {
  return (
    <View style={{ gap: 6 }}>
      <Text style={{ color: theme.textSecondary, fontSize: 12 }}>{label}</Text>
      {children}
    </View>
  );
}

function statusLabel(srv: MCPServerView): string {
  if (srv.disabled) return '已停用';
  switch (srv.state) {
    case 'connected':
      return `已连接 · ${srv.toolCount || 0} 个工具`;
    case 'connecting':
      return '连接中…';
    case 'failed':
      return '连接失败';
    case 'needs_auth':
      return '需要授权';
    case 'out_of_scope':
      return '不在当前项目';
    default:
      return '未连接';
  }
}

function errText(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}

const MONO = Platform.select({ ios: 'Menlo', android: 'monospace', default: 'monospace' });

const styles = StyleSheet.create({
  center: { alignItems: 'center', gap: 8, paddingVertical: 24 },
  serverRow: {
    flexDirection: 'row',
    alignItems: 'flex-start',
    gap: 10,
    paddingHorizontal: 14,
    paddingVertical: 12,
  },
  serverHead: { flexDirection: 'row', alignItems: 'center', gap: 6, flexWrap: 'wrap' },
  actions: { flexDirection: 'row', alignItems: 'center', gap: 4 },
  action: { paddingHorizontal: 6, paddingVertical: 4 },
  input: {
    minHeight: 42,
    borderWidth: StyleSheet.hairlineWidth,
    borderRadius: 10,
    paddingHorizontal: 12,
    fontSize: 14,
  },
});
