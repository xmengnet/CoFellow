import { forwardRef } from 'react';
import type { ButtonHTMLAttributes } from 'react';
import clsx from 'clsx';

export interface IconButtonProps extends ButtonHTMLAttributes<HTMLButtonElement> {
  label: string;
  active?: boolean;
  danger?: boolean;
}

export const IconButton = forwardRef<HTMLButtonElement, IconButtonProps>(function IconButton(
  { label, active, danger, className, children, type = 'button', ...rest },
  ref
) {
  return (
    <button
      ref={ref}
      aria-label={label}
      className={clsx('ui-icon-button', className)}
      data-active={active || undefined}
      data-danger={danger || undefined}
      title={label}
      type={type}
      {...rest}
    >
      {children}
    </button>
  );
});
