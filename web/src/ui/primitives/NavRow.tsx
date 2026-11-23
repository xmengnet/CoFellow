import type { HTMLAttributes, KeyboardEvent, ReactNode } from 'react';
import clsx from 'clsx';

export interface NavRowProps extends Omit<HTMLAttributes<HTMLDivElement>, 'title'> {
  icon?: ReactNode;
  title: ReactNode;
  description?: ReactNode;
  meta?: ReactNode;
  actions?: ReactNode;
  active?: boolean;
  disabled?: boolean;
  twoLine?: boolean;
}

export function NavRow({
  icon,
  title,
  description,
  meta,
  actions,
  active,
  disabled,
  twoLine,
  className,
  onClick,
  onKeyDown,
  ...rest
}: NavRowProps) {
  const handleKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    onKeyDown?.(event);
    if (event.defaultPrevented || disabled) return;
    if (event.target !== event.currentTarget) return;
    if (event.key === 'Enter' || event.key === ' ') {
      event.preventDefault();
      event.currentTarget.click();
    }
  };

  return (
    <div
      {...rest}
      aria-current={active ? 'page' : undefined}
      aria-disabled={disabled || undefined}
      className={clsx(
        'ui-nav-row',
        twoLine && 'ui-nav-row--two-line',
        className
      )}
      data-actions={Boolean(actions) || undefined}
      data-active={active || undefined}
      data-disabled={disabled || undefined}
      role="button"
      tabIndex={disabled ? -1 : 0}
      onClick={disabled ? undefined : onClick}
      onKeyDown={handleKeyDown}
    >
      {icon && <span className="ui-nav-row__icon">{icon}</span>}
      <span className="ui-nav-row__content">
        <span className="ui-nav-row__title">{title}</span>
        {description && <span className="ui-nav-row__description">{description}</span>}
      </span>
      {(meta || actions) && (
        <span className="ui-nav-row__trailing">
          {meta && <span className="ui-nav-row__meta">{meta}</span>}
          {actions && (
            <span
              className="ui-nav-row__actions"
              onClick={(event) => event.stopPropagation()}
              onKeyDown={(event) => event.stopPropagation()}
            >
              {actions}
            </span>
          )}
        </span>
      )}
    </div>
  );
}
