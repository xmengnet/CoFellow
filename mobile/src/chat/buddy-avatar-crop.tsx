// 自定义伙伴头像的圆形裁剪弹层（手机端）。
//
// 与桌面 internal/ui/buddy_avatar_crop.go 同一套语义：圆形视口内的内容就是
// 最终头像，拖动平移、双指或按钮缩放。确认时只回传归一化裁剪框，真正的
// 缩放与 PNG 编码由桌面完成——手机端没有位图处理能力，也不该把几 MB 的
// 原图塞进创建请求。
//
// 为什么裁剪框用「圆心 + 半径」而不是矩形：圆形头像只需要这三个数，
// 三端都能按自己的布局换算，且不会因为图片长宽比产生歧义。

import { useEffect, useMemo, useRef, useState } from 'react';
import {
  ActivityIndicator,
  Image,
  Modal,
  PanResponder,
  Pressable,
  StyleSheet,
  Text,
  useWindowDimensions,
  View,
} from 'react-native';
import { Minus, Plus, X } from 'lucide-react-native';

import type { AvatarCrop } from '../api/types';
import type { Theme } from '../ui/theme';

const ZOOM_MIN = 1;
const ZOOM_MAX = 3;
const STAGE_MAX = 300;

interface ImageSize {
  w: number;
  h: number;
}

function touchDistance(touches: readonly { pageX: number; pageY: number }[]): number {
  if (touches.length < 2) return 0;
  const dx = touches[0].pageX - touches[1].pageX;
  const dy = touches[0].pageY - touches[1].pageY;
  return Math.hypot(dx, dy);
}

function clampZoom(zoom: number): number {
  return Math.min(ZOOM_MAX, Math.max(ZOOM_MIN, zoom));
}

function clampPan(value: number, content: number, stage: number): number {
  const limit = (content - stage) / 2;
  if (limit <= 0) return 0;
  return Math.min(limit, Math.max(-limit, value));
}

export function BuddyAvatarCropSheet({
  visible,
  uri,
  theme,
  onCancel,
  onConfirm,
}: {
  visible: boolean;
  /** 已上传到桌面的原图地址（带 capability 前缀的完整 URL）。 */
  uri: string;
  theme: Theme;
  onCancel: () => void;
  onConfirm: (crop: AvatarCrop) => void;
}) {
  const { width: windowWidth } = useWindowDimensions();
  const stage = Math.min(STAGE_MAX, Math.max(200, windowWidth - 72));
  const [imageSize, setImageSize] = useState<ImageSize | null>(null);
  const [zoom, setZoom] = useState(1);
  const [pan, setPan] = useState({ x: 0, y: 0 });
  const [failed, setFailed] = useState(false);

  const panRef = useRef(pan);
  panRef.current = pan;
  const zoomRef = useRef(zoom);
  zoomRef.current = zoom;
  const gesture = useRef({ panX: 0, panY: 0, distance: 0, zoom: 1 });

  useEffect(() => {
    if (!visible || !uri) return;
    setZoom(1);
    setPan({ x: 0, y: 0 });
    setFailed(false);
    setImageSize(null);
    let stale = false;
    Image.getSize(
      uri,
      (w, h) => {
        if (!stale) setImageSize({ w, h });
      },
      () => {
        if (!stale) setFailed(true);
      },
    );
    return () => {
      stale = true;
    };
  }, [visible, uri]);

  // cover 基准：短边先铺满圆形视口，zoom 再在此基础上放大。
  const base = useMemo(() => {
    if (!imageSize || imageSize.w <= 0 || imageSize.h <= 0) return 1;
    return Math.max(stage / imageSize.w, stage / imageSize.h);
  }, [imageSize, stage]);

  const scale = base * zoom;
  const contentW = (imageSize?.w ?? stage) * scale;
  const contentH = (imageSize?.h ?? stage) * scale;

  // 缩放变化后把平移拉回合法范围（否则放大/缩小会露出边）。
  useEffect(() => {
    setPan((prev) => {
      const next = {
        x: clampPan(prev.x, contentW, stage),
        y: clampPan(prev.y, contentH, stage),
      };
      return next.x === prev.x && next.y === prev.y ? prev : next;
    });
  }, [contentW, contentH, stage]);

  const responder = useMemo(
    () =>
      PanResponder.create({
        onStartShouldSetPanResponder: () => true,
        onMoveShouldSetPanResponder: () => true,
        onPanResponderGrant: (evt) => {
          const touches = evt.nativeEvent.touches;
          gesture.current = {
            panX: panRef.current.x,
            panY: panRef.current.y,
            distance: touchDistance(touches),
            zoom: zoomRef.current,
          };
        },
        onPanResponderMove: (evt, state) => {
          const touches = evt.nativeEvent.touches;
          if (touches.length >= 2) {
            const distance = touchDistance(touches);
            if (gesture.current.distance > 0) {
              setZoom(clampZoom((gesture.current.zoom * distance) / gesture.current.distance));
            }
            return;
          }
          setPan({
            x: clampPan(gesture.current.panX + state.dx, contentW, stage),
            y: clampPan(gesture.current.panY + state.dy, contentH, stage),
          });
        },
      }),
    [contentW, contentH, stage],
  );

  const confirm = () => {
    if (!imageSize) return;
    const radius = stage / 2 / scale / Math.min(imageSize.w, imageSize.h);
    onConfirm({
      centerX: 0.5 - pan.x / (scale * imageSize.w),
      centerY: 0.5 - pan.y / (scale * imageSize.h),
      radius: Math.min(0.5, Math.max(0.01, radius)),
    });
  };

  return (
    <Modal visible={visible} transparent animationType="fade" onRequestClose={onCancel}>
      <View style={styles.backdrop}>
        <Pressable style={StyleSheet.absoluteFill} onPress={onCancel} accessibilityLabel="关闭" />
        <View
          style={[
            styles.sheet,
            { backgroundColor: theme.container, borderColor: theme.border },
          ]}
        >
          <View style={styles.header}>
            <View style={styles.flex}>
              <Text style={{ color: theme.text, fontSize: 16, fontWeight: '600' }}>裁剪头像</Text>
              <Text style={{ color: theme.textTertiary, fontSize: 12 }}>
                圆形区域内就是最终头像
              </Text>
            </View>
            <Pressable onPress={onCancel} style={styles.close} accessibilityLabel="关闭">
              <X color={theme.textSecondary} size={18} />
            </Pressable>
          </View>

          <View style={[styles.stageWrap, { height: stage }]}>
            <View
              {...responder.panHandlers}
              style={[
                styles.stage,
                { width: stage, height: stage, backgroundColor: theme.fillSecondary },
              ]}
            >
              {imageSize ? (
                <Image
                  source={{ uri }}
                  style={{
                    position: 'absolute',
                    left: (stage - contentW) / 2 + pan.x,
                    top: (stage - contentH) / 2 + pan.y,
                    width: contentW,
                    height: contentH,
                  }}
                />
              ) : failed ? (
                <Text style={{ color: theme.textSecondary, fontSize: 13 }}>图片加载失败</Text>
              ) : (
                <ActivityIndicator color={theme.textSecondary} />
              )}
              <View
                pointerEvents="none"
                style={[
                  styles.ring,
                  {
                    width: stage,
                    height: stage,
                    borderRadius: stage / 2,
                    borderColor: theme.primary,
                  },
                ]}
              />
            </View>
          </View>

          <View style={styles.zoomRow}>
            <Pressable
              accessibilityLabel="缩小"
              onPress={() => setZoom((z) => clampZoom(z / 1.25))}
              style={[styles.zoomButton, { borderColor: theme.border }]}
            >
              <Minus color={theme.textSecondary} size={16} />
            </Pressable>
            <Text style={{ color: theme.textTertiary, fontSize: 12 }}>{zoom.toFixed(1)}×</Text>
            <Pressable
              accessibilityLabel="放大"
              onPress={() => setZoom((z) => clampZoom(z * 1.25))}
              style={[styles.zoomButton, { borderColor: theme.border }]}
            >
              <Plus color={theme.textSecondary} size={16} />
            </Pressable>
          </View>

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
              onPress={confirm}
              disabled={!imageSize}
              style={({ pressed }) => [
                styles.button,
                {
                  backgroundColor: theme.primary,
                  borderColor: theme.primary,
                  opacity: !imageSize ? 0.4 : pressed ? 0.8 : 1,
                },
              ]}
            >
              <Text style={{ color: theme.onPrimary, fontSize: 15, fontWeight: '600' }}>
                使用头像
              </Text>
            </Pressable>
          </View>
        </View>
      </View>
    </Modal>
  );
}

const styles = StyleSheet.create({
  flex: { flex: 1 },
  backdrop: {
    flex: 1,
    alignItems: 'center',
    justifyContent: 'center',
    paddingHorizontal: 20,
    backgroundColor: 'rgba(0,0,0,0.55)',
  },
  sheet: {
    width: '100%',
    maxWidth: 380,
    borderRadius: 16,
    borderWidth: StyleSheet.hairlineWidth,
    padding: 14,
    gap: 12,
  },
  header: { flexDirection: 'row', alignItems: 'center', gap: 10 },
  close: { width: 32, height: 32, alignItems: 'center', justifyContent: 'center' },
  stageWrap: { alignItems: 'center', justifyContent: 'center' },
  stage: {
    alignItems: 'center',
    justifyContent: 'center',
    borderRadius: 8,
    overflow: 'hidden',
  },
  ring: { position: 'absolute', borderWidth: 2 },
  zoomRow: { flexDirection: 'row', alignItems: 'center', justifyContent: 'center', gap: 12 },
  zoomButton: {
    width: 36,
    height: 36,
    borderRadius: 18,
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
