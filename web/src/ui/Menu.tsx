import { Menu as BaseMenu } from '@base-ui/react/menu';
import clsx from 'clsx';
import { Check } from 'lucide-react';
import type { ReactElement, ReactNode } from 'react';
import styles from './Menu.module.css';

interface MenuProps {
  /** The element that opens the menu. */
  trigger: ReactElement;
  align?: 'start' | 'center' | 'end';
  children: ReactNode;
}

/** A dropdown opened from the org name, the project name or a select button. */
export function Menu({ trigger, align = 'start', children }: MenuProps) {
  return (
    <BaseMenu.Root>
      <BaseMenu.Trigger render={trigger} />
      <BaseMenu.Portal>
        <BaseMenu.Positioner sideOffset={6} align={align} style={{ zIndex: 50 }}>
          <BaseMenu.Popup className={styles.popup}>{children}</BaseMenu.Popup>
        </BaseMenu.Positioner>
      </BaseMenu.Portal>
    </BaseMenu.Root>
  );
}

interface MenuItemProps {
  onClick?: () => void;
  /** Marks the current choice with a check. */
  current?: boolean;
  mono?: boolean;
  tone?: 'default' | 'quiet' | 'danger';
  disabled?: boolean;
  icon?: ReactNode;
  children: ReactNode;
  /** Render as another element, e.g. a router Link. */
  render?: ReactElement;
}

export function MenuItem({
  onClick,
  current,
  mono,
  tone = 'default',
  disabled,
  icon,
  children,
  render,
}: MenuItemProps) {
  return (
    <BaseMenu.Item
      className={clsx(styles.item, mono && styles.mono, tone !== 'default' && styles[tone])}
      onClick={onClick}
      disabled={disabled}
      aria-current={current || undefined}
      render={render}
    >
      {icon}
      {children}
      {current && <Check size={14} strokeWidth={2.4} className={styles.current} aria-hidden />}
    </BaseMenu.Item>
  );
}

/** An item that ticks on and off; the menu stays open so several can be ticked. */
export function MenuCheckboxItem({
  checked,
  onCheckedChange,
  mono,
  children,
}: {
  checked: boolean;
  onCheckedChange: (checked: boolean) => void;
  mono?: boolean;
  children: ReactNode;
}) {
  return (
    <BaseMenu.CheckboxItem
      className={clsx(styles.item, mono && styles.mono)}
      checked={checked}
      onCheckedChange={onCheckedChange}
      closeOnClick={false}
    >
      <span className={styles.box} aria-hidden>
        <BaseMenu.CheckboxItemIndicator className={styles.tick}>
          <Check size={12} strokeWidth={3} />
        </BaseMenu.CheckboxItemIndicator>
      </span>
      {children}
    </BaseMenu.CheckboxItem>
  );
}

/** A labelled group of which exactly one item is chosen, such as the language. */
export function MenuChoices<T extends string>({
  label,
  value,
  options,
  onChange,
}: {
  label: string;
  value: T;
  options: { id: T; name: string }[];
  onChange: (value: T) => void;
}) {
  return (
    <BaseMenu.RadioGroup value={value} onValueChange={(v) => onChange(v as T)} aria-label={label}>
      <div className={styles.label} aria-hidden>
        {label}
      </div>
      {options.map((o) => (
        <BaseMenu.RadioItem key={o.id} value={o.id} className={styles.item} lang={o.id} closeOnClick>
          {o.name}
          {o.id === value && <Check size={14} strokeWidth={2.4} className={styles.current} aria-hidden />}
        </BaseMenu.RadioItem>
      ))}
    </BaseMenu.RadioGroup>
  );
}

export function MenuSeparator() {
  return <BaseMenu.Separator className={styles.sep} />;
}

/** A non-interactive header block, e.g. the user's name and email. */
export function MenuHeader({ title, sub }: { title: ReactNode; sub?: ReactNode }) {
  return (
    <div className={styles.header}>
      <span className={styles.headerName}>{title}</span>
      {sub && <span className={styles.headerSub}>{sub}</span>}
    </div>
  );
}

export const menuStyles = styles;
