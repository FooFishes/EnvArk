import { Menu as BaseMenu } from '@base-ui/react/menu';
import clsx from 'clsx';
import { Check, ChevronRight } from 'lucide-react';
import { type ReactElement, type ReactNode, useLayoutEffect, useRef } from 'react';
import { trackHighlight } from '@/lib/highlight';
import styles from './Menu.module.css';

interface MenuProps {
  /** The element that opens the menu. */
  trigger: ReactElement;
  align?: 'start' | 'center' | 'end';
  /** Opened and closed by the caller; without it, by the trigger and the items alone. */
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  /** Keeps this width whatever the items say, so that they are cut short instead. */
  width?: number;
  children: ReactNode;
}

/** A dropdown opened from the org name, the project name or a select button. */
export function Menu({ trigger, align = 'start', open, onOpenChange, width, children }: MenuProps) {
  return (
    <BaseMenu.Root open={open} onOpenChange={onOpenChange}>
      <BaseMenu.Trigger render={trigger} />
      <BaseMenu.Portal>
        <BaseMenu.Positioner sideOffset={6} align={align} style={{ zIndex: 50 }}>
          <BaseMenu.Popup ref={trackHighlight} className={styles.popup} style={width ? { width } : undefined}>
            {children}
          </BaseMenu.Popup>
        </BaseMenu.Positioner>
      </BaseMenu.Portal>
    </BaseMenu.Root>
  );
}

/** Items that scroll on their own between those above and below; opens at the current one. */
export function MenuList({ children }: { children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const list = ref.current;
    const current = list?.querySelector<HTMLElement>('[aria-current]');
    if (list && current) list.scrollTop = current.offsetTop - (list.clientHeight - current.offsetHeight) / 2;
  }, []);
  return (
    <div ref={ref} className={styles.list}>
      {children}
    </div>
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

interface ChoicesProps<T extends string> {
  label: string;
  value: T;
  options: { id: T; name: string }[];
  onChange: (value: T) => void;
}

/** Items of which exactly one is chosen, such as the language; each option is named in its own language. */
export function MenuChoices<T extends string>({ label, value, options, onChange }: ChoicesProps<T>) {
  return (
    <BaseMenu.RadioGroup value={value} onValueChange={(v) => onChange(v as T)} aria-label={label}>
      {options.map((o) => (
        <BaseMenu.RadioItem key={o.id} value={o.id} className={styles.item} lang={o.id} closeOnClick>
          {o.name}
          {o.id === value && <Check size={14} strokeWidth={2.4} className={styles.current} aria-hidden />}
        </BaseMenu.RadioItem>
      ))}
    </BaseMenu.RadioGroup>
  );
}

/** One line of a menu that names a setting and its current choice; the choices open beside it. */
export function MenuChoiceItem<T extends string>(props: ChoicesProps<T>) {
  return (
    <BaseMenu.SubmenuRoot>
      <BaseMenu.SubmenuTrigger className={styles.item}>
        {props.label}
        <span className={styles.value}>{props.options.find((o) => o.id === props.value)?.name}</span>
        <ChevronRight size={14} strokeWidth={2.2} className={styles.more} aria-hidden />
      </BaseMenu.SubmenuTrigger>
      <BaseMenu.Portal>
        <BaseMenu.Positioner sideOffset={8} alignOffset={-6} style={{ zIndex: 50 }}>
          <BaseMenu.Popup ref={trackHighlight} className={clsx(styles.popup, styles.submenu)}>
            <MenuChoices {...props} />
          </BaseMenu.Popup>
        </BaseMenu.Positioner>
      </BaseMenu.Portal>
    </BaseMenu.SubmenuRoot>
  );
}

/** One line of a menu that names a group of items and what is chosen there; the items open beside it. */
export function MenuSub({ label, value, children }: { label: string; value: string; children: ReactNode }) {
  return (
    <BaseMenu.SubmenuRoot>
      <BaseMenu.SubmenuTrigger className={styles.item}>
        {label}
        <span className={styles.value}>{value}</span>
        <ChevronRight size={14} strokeWidth={2.2} className={styles.more} aria-hidden />
      </BaseMenu.SubmenuTrigger>
      <BaseMenu.Portal>
        <BaseMenu.Positioner sideOffset={8} alignOffset={-6} style={{ zIndex: 50 }}>
          <BaseMenu.Popup ref={trackHighlight} className={clsx(styles.popup, styles.submenu)}>
            {children}
          </BaseMenu.Popup>
        </BaseMenu.Positioner>
      </BaseMenu.Portal>
    </BaseMenu.SubmenuRoot>
  );
}

export function MenuSeparator() {
  return <BaseMenu.Separator className={styles.sep} />;
}

/** Names the items under it. */
export function MenuLabel({ children }: { children: ReactNode }) {
  return <div className={styles.label}>{children}</div>;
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
