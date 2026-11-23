import type { ReactNode } from 'react';
import { Menu } from '@base-ui/react/menu';
import clsx from 'clsx';
import { Check, ChevronRight } from 'lucide-react';

export type MenuEntry =
  | {
      type: 'item';
      key: string;
      label: ReactNode;
      icon?: ReactNode;
      checked?: boolean;
      danger?: boolean;
      disabled?: boolean;
      onClick?: () => void;
    }
  | {
      type: 'submenu';
      key: string;
      label: ReactNode;
      icon?: ReactNode;
      disabled?: boolean;
      items: MenuEntry[];
    }
  | { type: 'separator'; key: string }
  | { type: 'label'; key: string; label: ReactNode };

export interface DropdownMenuProps {
  label: string;
  trigger: ReactNode;
  triggerClassName?: string;
  items: MenuEntry[];
  side?: 'top' | 'bottom' | 'left' | 'right';
  align?: 'start' | 'center' | 'end';
  sideOffset?: number;
}

function renderEntries(entries: MenuEntry[]): ReactNode {
  return entries.map((entry) => {
    if (entry.type === 'separator') {
      return <Menu.Separator className="ui-menu-separator" key={entry.key} />;
    }

    if (entry.type === 'label') {
      return (
        <Menu.GroupLabel className="ui-menu-label" key={entry.key}>
          {entry.label}
        </Menu.GroupLabel>
      );
    }

    if (entry.type === 'submenu') {
      return (
        <Menu.SubmenuRoot key={entry.key}>
          <Menu.SubmenuTrigger className="ui-menu-item" disabled={entry.disabled}>
            <span className="ui-menu-item__icon">{entry.icon}</span>
            <span className="ui-menu-item__label">{entry.label}</span>
            <ChevronRight className="ui-menu-item__chevron" size={14} />
          </Menu.SubmenuTrigger>
          <Menu.Portal>
            <Menu.Positioner className="ui-menu-positioner" sideOffset={6}>
              <Menu.Popup className="ui-menu-popup">{renderEntries(entry.items)}</Menu.Popup>
            </Menu.Positioner>
          </Menu.Portal>
        </Menu.SubmenuRoot>
      );
    }

    return (
      <Menu.Item
        className="ui-menu-item"
        data-danger={entry.danger || undefined}
        disabled={entry.disabled}
        key={entry.key}
        onClick={entry.onClick}
      >
        <span className="ui-menu-item__icon">
          {entry.checked ? <Check size={14} /> : entry.icon}
        </span>
        <span className="ui-menu-item__label">{entry.label}</span>
      </Menu.Item>
    );
  });
}

export function DropdownMenu({
  label,
  trigger,
  triggerClassName,
  items,
  side = 'bottom',
  align = 'end',
  sideOffset = 6,
}: DropdownMenuProps) {
  return (
    <Menu.Root modal={false}>
      <Menu.Trigger
        aria-label={label}
        className={clsx(triggerClassName ?? 'ui-icon-button')}
        title={label}
      >
        {trigger}
      </Menu.Trigger>
      <Menu.Portal>
        <Menu.Positioner
          align={align}
          className="ui-menu-positioner"
          side={side}
          sideOffset={sideOffset}
        >
          <Menu.Popup className="ui-menu-popup">{renderEntries(items)}</Menu.Popup>
        </Menu.Positioner>
      </Menu.Portal>
    </Menu.Root>
  );
}
