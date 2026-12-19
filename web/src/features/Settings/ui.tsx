import { ArrowLeft, ChevronRight } from 'lucide-react';
import type { ReactNode } from 'react';

/**
 * 设置页共用外壳：与手机端 mobile/src/settings/ui.tsx 同 API、同视觉。
 *
 * 为什么两端各写一份实现而不是直接复用组件：手机端是 React Native，
 * Web 是 React DOM，组件不能跨运行时 import。能共用的是设计令牌
 * （shared/theme.ts）、导航清单（shared/navigation.ts）与这里的组件契约：
 * 页面骨架、分组卡片、行、分隔线、徽标、分段控件在两端的尺寸与层级一致。
 *
 * 新增设置页时优先用这里的组件，不要再写内联样式——内联样式是上一版
 * 设置页「每页一套观感」的根因。
 */

export function SettingsPage({
  title,
  onBack,
  action,
  children,
}: {
  title: string;
  /** 子页返回入口；首页不传。 */
  onBack?: () => void;
  /** 标题右侧的页面级操作（刷新、保存等）。 */
  action?: ReactNode;
  children: ReactNode;
}) {
  return (
    <div className="settings-page">
      <header className="settings-page__header">
        {onBack && (
          <button className="settings-page__back" onClick={onBack} type="button">
            <ArrowLeft size={14} />
            <span>设置</span>
          </button>
        )}
        <div className="settings-page__title">{title}</div>
        {action && <div className="settings-page__action">{action}</div>}
      </header>
      <div className="settings-page__body">{children}</div>
    </div>
  );
}

export function SettingsSection({
  title,
  description,
  action,
  children,
}: {
  title?: string;
  description?: string;
  action?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section className="settings-section">
      {(title || description || action) && (
        <div className="settings-section__head">
          <div className="settings-section__head-main">
            {title && <div className="settings-section__title">{title}</div>}
            {description && <div className="settings-section__desc">{description}</div>}
          </div>
          {action && <div className="settings-section__action">{action}</div>}
        </div>
      )}
      <div className="settings-section__card">{children}</div>
    </section>
  );
}

export function SettingsRow({
  icon,
  label,
  description,
  value,
  right,
  onPress,
  disabled,
}: {
  /** 行首图标（设置首页的入口行用）。 */
  icon?: ReactNode;
  label: string;
  description?: string;
  value?: string;
  right?: ReactNode;
  onPress?: () => void;
  disabled?: boolean;
}) {
  const body = (
    <>
      {icon && <span className="settings-row__icon">{icon}</span>}
      <div className="settings-row__main">
        <div className="settings-row__label">{label}</div>
        {description && <div className="settings-row__desc">{description}</div>}
      </div>
      {value && (
        <div className="settings-row__value" title={value}>
          {value}
        </div>
      )}
      {right}
      {onPress && <ChevronRight className="settings-row__chevron" size={16} />}
    </>
  );

  if (!onPress) {
    return <div className="settings-row">{body}</div>;
  }
  return (
    <button
      className="settings-row settings-row--button"
      disabled={disabled}
      onClick={onPress}
      type="button"
    >
      {body}
    </button>
  );
}

export function SettingsDivider({ inset = true }: { inset?: boolean }) {
  return <div className={inset ? 'settings-divider settings-divider--inset' : 'settings-divider'} />;
}

/** Badge 是设置页里的小标签（来源、随插件启停等）。 */
export function Badge({ text, muted }: { text: string; muted?: boolean }) {
  return (
    <span className={muted ? 'settings-badge settings-badge--muted' : 'settings-badge'}>
      {text}
    </span>
  );
}

export function SecondaryRowButton({
  label,
  onPress,
  disabled,
  danger,
}: {
  label: string;
  onPress: () => void;
  disabled?: boolean;
  danger?: boolean;
}) {
  return (
    <button
      className="settings-row-button"
      data-danger={danger || undefined}
      disabled={disabled}
      onClick={onPress}
      type="button"
    >
      {label}
    </button>
  );
}

export function Segmented<T extends string>({
  options,
  value,
  onChange,
}: {
  options: Array<{ value: T; label: string }>;
  value: T;
  onChange: (value: T) => void;
}) {
  return (
    <div className="settings-segmented">
      {options.map((option) => (
        <button
          key={option.value}
          aria-pressed={option.value === value}
          className="settings-segment"
          data-active={option.value === value || undefined}
          onClick={() => onChange(option.value)}
          type="button"
        >
          {option.label}
        </button>
      ))}
    </div>
  );
}

/** SettingsSwitch 是设置行右侧的开关；与手机端 RN Switch 同尺寸语义。 */
export function SettingsSwitch({
  checked,
  onChange,
  disabled,
  label,
}: {
  checked: boolean;
  onChange: (next: boolean) => void;
  disabled?: boolean;
  label: string;
}) {
  return (
    <button
      aria-checked={checked}
      aria-label={label}
      className="settings-switch"
      data-checked={checked || undefined}
      disabled={disabled}
      onClick={() => onChange(!checked)}
      role="switch"
      type="button"
    >
      <span className="settings-switch__thumb" />
    </button>
  );
}
