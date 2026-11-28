/**
 * ConnectionBanner —— 顶部连接状态横幅。
 *
 * 为什么需要它：断线是**无声**的。SSE 一断，屏幕上的内容就停住不动了，
 * 用户分不清「Agent 还在思考」和「连接已经断了」。等他们发现时，
 * 往往已经盯着一个静止的界面等了好几分钟。
 *
 * 设计取舍：
 *   - 只在 reconnecting / offline 时出现，正常状态下完全不占空间；
 *   - 用 `position: absolute` 叠在内容上方而不是挤占布局：
 *     它一出现就推开内容会让整页文字跳一下，比断线本身更烦人；
 *   - reconnecting 带旋转图标（说明「在动」，不用用户管），
 *     offline 不带（说明「停了」，需要用户处理）。
 */
import { Loader2, WifiOff } from 'lucide-react';
import type { ConnectionState } from '../../store/useAppStore';

interface ConnectionBannerProps {
  state: ConnectionState;
}

export function ConnectionBanner({ state }: ConnectionBannerProps) {
  // online 时不渲染任何东西——正常状态不该有存在感。
  if (state === 'online') return null;

  const reconnecting = state === 'reconnecting';

  return (
    <div
      aria-live="polite"
      className="connection-banner"
      data-state={state}
      role="status"
    >
      {reconnecting ? (
        <Loader2 aria-hidden="true" className="connection-banner__spin" size={14} strokeWidth={2} />
      ) : (
        <WifiOff aria-hidden="true" size={14} strokeWidth={2} />
      )}
      <span>{reconnecting ? '正在自动重连…' : '连接已断开，内容可能不是最新的'}</span>
    </div>
  );
}
