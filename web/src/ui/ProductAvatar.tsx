import clsx from 'clsx';

import { assetUrl } from '../lib/basePath';

export interface ProductAvatarProps {
  size?: number;
  className?: string;
}

/**
 * 产品身份头像。会话头像和欢迎页统一使用产品图标，替代 lucide Bot 图标，
 * 避免“机器人脸”带来的模板感。
 */
export function ProductAvatar({ size = 28, className }: ProductAvatarProps) {
  return (
    <span
      className={clsx('product-avatar', className)}
      style={{ width: size, height: size, borderRadius: size >= 48 ? 12 : 8 }}
    >
      {/* 用 assetUrl 而不是写死 `/cofellow-icon.svg`：远程模式下页面在
          `/c/<cap>/`，单斜杠路径会被解析成站点根，图片 404。 */}
      <img alt="CoFellow" draggable={false} src={assetUrl('/cofellow-icon.svg')} />
    </span>
  );
}
