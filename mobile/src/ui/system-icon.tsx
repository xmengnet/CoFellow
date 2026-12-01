import { Monitor } from 'lucide-react-native';
import { Text } from 'react-native';
import Svg, { Path } from 'react-native-svg';

import { OS_ICONS, resolveOsIconId } from '../system/os-icons';
import type { Theme } from './theme';

/**
 * SystemIcon 按桌面系统显示品牌图标。
 *
 * - osId 来自 /api/system（os-release ID 或 macos/windows）；
 * - 不认识的 Linux 发行版回落到通用 Linux 图标；
 * - 旧桌面没有 osId 时：有 fallbackText 就显示主机名首字母（保持原行为），
 *   否则显示显示器图标。
 *
 * 只画图标本身，外层的圆角框由调用方决定：首页/底栏沿用原来的方形底座，
 * 设置设备卡沿用手机图标那个大底座。
 */
export function SystemIcon({
  osId,
  platform,
  theme,
  size = 18,
  color,
  fallbackText,
}: {
  osId?: string;
  platform?: string;
  theme: Theme;
  size?: number;
  color?: string;
  fallbackText?: string;
}) {
  const key = resolveOsIconId(osId, platform);
  const data = key ? OS_ICONS[key] : undefined;

  if (!data) {
    if (fallbackText) {
      return (
        <Text
          style={{
            color: theme.textSecondary,
            fontSize: size * 0.78,
            fontWeight: '600',
          }}
        >
          {fallbackText.slice(0, 1).toUpperCase()}
        </Text>
      );
    }
    return <Monitor color={theme.textSecondary} size={size} />;
  }

  // Apple 的官方品牌色是黑色，深色主题下会看不见；用前景色兜底。
  const fill = color ?? (key === 'macos' ? theme.text : `#${data.hex}`);
  return (
    <Svg viewBox="0 0 24 24" width={size} height={size} accessibilityLabel={data.title}>
      <Path d={data.path} fill={fill} />
    </Svg>
  );
}
