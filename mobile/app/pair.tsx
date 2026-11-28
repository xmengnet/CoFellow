import { CameraView, useCameraPermissions } from 'expo-camera';
import * as Clipboard from 'expo-clipboard';
import { Redirect, useLocalSearchParams } from 'expo-router';
import { useState } from 'react';
import { Alert, Pressable, StyleSheet, Text, View } from 'react-native';
import { SafeAreaView } from 'react-native-safe-area-context';
import { X } from 'lucide-react-native';

import { useAppStore } from '../src/store/app';
import { useTheme } from '../src/ui/theme';
import { CardTextInput, ErrorNote, PrimaryButton, SecondaryButton } from '../src/ui/components';

// 配对页：粘贴链接或扫码，然后探活。
//
// 三条现实路径都要照顾：
//   1) 桌面已批准 → 直接进列表；
//   2) 新设备未批准 → 切「等待你允许」屏（403 device-pending-approval）；
//   3) 桌面没开/网断 → 明确提示，配对不落盘（下次还能改地址）。

export default function PairScreen() {
  const theme = useTheme();
  const status = useAppStore((s) => s.status);
  const error = useAppStore((s) => s.error);
  const pair = useAppStore((s) => s.pair);

  // 支持深链带入链接：cofellow://pair?link=<URL 编码后的配对链接>
  // 用途：别的 App/相机扫码后能直接打开本页并填好，省掉粘贴。
  const params = useLocalSearchParams<{ link?: string }>();
  const [input, setInput] = useState(
    typeof params.link === 'string' ? decodeURIComponent(params.link) : '',
  );
  const [busy, setBusy] = useState(false);
  const [scanning, setScanning] = useState(false);
  const [permission, requestPermission] = useCameraPermissions();

  if (status === 'ready') return <Redirect href="/" />;

  const submit = async (raw: string) => {
    if (!raw.trim() || busy) return;
    setBusy(true);
    try {
      await pair(raw);
    } catch {
      // 错误已进 store，这里只负责收拾 busy。
    } finally {
      setBusy(false);
    }
  };

  const pasteAndFill = async () => {
    const text = await Clipboard.getStringAsync();
    if (text) setInput(text.trim());
  };

  const openScanner = async () => {
    if (!permission?.granted) {
      const res = await requestPermission();
      if (!res.granted) {
        Alert.alert('需要相机权限', '扫码配对需要相机权限；也可以直接粘贴链接。');
        return;
      }
    }
    setScanning(true);
  };

  return (
    <SafeAreaView style={[styles.root, { backgroundColor: theme.layout }]} edges={['top', 'bottom']}>
      <View style={styles.body}>
        <Text style={[styles.title, { color: theme.text }]}>连接 CoFellow</Text>
        <Text style={[styles.hint, { color: theme.textSecondary }]}>
          在桌面端「远程设备」里复制配对链接，或扫描它的二维码。
        </Text>

        <CardTextInput
          value={input}
          onChangeText={setInput}
          placeholder="https://…/c/<凭据>/"
          theme={theme}
          multiline
          autoFocus
        />

        <View style={styles.row}>
          <View style={styles.flex}>
            <SecondaryButton label="粘贴" onPress={pasteAndFill} theme={theme} />
          </View>
          <View style={styles.flex}>
            <SecondaryButton label="扫码" onPress={openScanner} theme={theme} />
          </View>
        </View>

        {error ? <ErrorNote text={error} theme={theme} /> : null}
        {status === 'pending' ? (
          <ErrorNote
            text="这台设备还没有被允许。请在电脑上打开 CoFellow →「远程设备」→ 点该设备的「允许」，然后回来重试。"
            theme={theme}
          />
        ) : null}

        <PrimaryButton
          label={busy || status === 'connecting' ? '连接中…' : '连接'}
          disabled={busy || !input.trim()}
          onPress={() => void submit(input)}
          theme={theme}
        />
      </View>

      {scanning ? (
        <View style={styles.scannerOverlay}>
          <CameraView
            style={StyleSheet.absoluteFill}
            facing="back"
            barcodeScannerSettings={{ barcodeTypes: ['qr'] }}
            onBarcodeScanned={({ data }) => {
              if (!data) return;
              setScanning(false);
              setInput(data);
              void submit(data);
            }}
          />
          <SafeAreaView style={styles.scannerChrome} edges={['top']}>
            <Pressable
              accessibilityRole="button"
              accessibilityLabel="关闭扫码"
              onPress={() => setScanning(false)}
              style={styles.scannerClose}
            >
              <X color="#fff" size={22} />
            </Pressable>
            <Text style={styles.scannerHint}>把桌面上的二维码放进取景框</Text>
          </SafeAreaView>
        </View>
      ) : null}

    </SafeAreaView>
  );
}

const styles = StyleSheet.create({
  root: { flex: 1 },
  body: { flex: 1, padding: 24, gap: 14 },
  title: { fontSize: 28, fontWeight: '700', marginTop: 12 },
  hint: { fontSize: 14, lineHeight: 20, marginBottom: 6 },
  row: { flexDirection: 'row', gap: 10 },
  flex: { flex: 1 },
  scannerOverlay: { position: 'absolute', top: 0, right: 0, bottom: 0, left: 0, backgroundColor: '#000' },
  scannerChrome: { flex: 1, justifyContent: 'space-between' },
  scannerClose: { margin: 12, width: 44, height: 44, alignItems: 'center', justifyContent: 'center' },
  scannerHint: { color: '#fff', textAlign: 'center', paddingBottom: 40, fontSize: 14 },
});
