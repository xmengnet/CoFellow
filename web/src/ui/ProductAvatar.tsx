import clsx from 'clsx';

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
      <img alt="CoFellow" draggable={false} src="/cofellow-icon.svg" />
    </span>
  );
}
