import { Select as BaseSelect } from '@base-ui/react/select';
import clsx from 'clsx';
import { Check, ChevronDown } from 'lucide-react';
import type { ReactNode } from 'react';
import { trackHighlight } from '@/lib/highlight';
import { menuStyles } from '@/ui';
import styles from './Select.module.css';

export interface SelectOption<T extends string> {
  value: T;
  label: ReactNode;
}

interface SelectProps<T extends string> {
  value: T;
  options: SelectOption<T>[];
  onChange: (value: T) => void;
  'aria-label'?: string;
  'aria-labelledby'?: string;
  id?: string;
  size?: 'inline' | 'md';
  mono?: boolean;
  disabled?: boolean;
  className?: string;
}

/** A button that opens a list of choices: parent folder, source project, value type. */
export function Select<T extends string>({
  value,
  options,
  onChange,
  size = 'md',
  mono,
  disabled,
  className,
  id,
  ...aria
}: SelectProps<T>) {
  return (
    <BaseSelect.Root
      value={value}
      items={options}
      disabled={disabled}
      onValueChange={(v) => {
        if (v !== null) onChange(v as T);
      }}
    >
      <BaseSelect.Trigger
        id={id}
        className={clsx(styles.trigger, size === 'inline' && styles.inline, mono && styles.mono, className)}
        aria-label={aria['aria-label']}
        aria-labelledby={aria['aria-labelledby']}
      >
        <BaseSelect.Value className={styles.value} />
        <BaseSelect.Icon className={clsx(styles.icon, 'popup-chevron')}>
          <ChevronDown size={14} strokeWidth={2.2} aria-hidden />
        </BaseSelect.Icon>
      </BaseSelect.Trigger>
      <BaseSelect.Portal>
        <BaseSelect.Positioner sideOffset={6} alignItemWithTrigger={false} className={styles.positioner}>
          <BaseSelect.Popup ref={trackHighlight} className={clsx(menuStyles.popup, styles.popup)}>
            <BaseSelect.List>
              {options.map((o) => (
                <BaseSelect.Item
                  key={o.value}
                  value={o.value}
                  className={clsx(menuStyles.item, mono && menuStyles.mono)}
                >
                  <BaseSelect.ItemText>{o.label}</BaseSelect.ItemText>
                  <BaseSelect.ItemIndicator className={menuStyles.current}>
                    <Check size={14} strokeWidth={2.4} aria-hidden />
                  </BaseSelect.ItemIndicator>
                </BaseSelect.Item>
              ))}
            </BaseSelect.List>
          </BaseSelect.Popup>
        </BaseSelect.Positioner>
      </BaseSelect.Portal>
    </BaseSelect.Root>
  );
}
