import { Select } from '@base-ui/react/select';
import clsx from 'clsx';
import { Check, ChevronDown } from 'lucide-react';
import type { ReactNode } from 'react';
import { trackHighlight } from '@/lib/highlight';
import { menuStyles } from '@/ui';
import styles from './Picker.module.css';

export interface PickerOption {
  value: string;
  label: ReactNode;
}

/** A button that opens a list of choices, with a placeholder until one is chosen. */
export function Picker({
  id,
  value,
  options,
  onChange,
  placeholder,
  mono,
  invalid,
  className,
  ...aria
}: {
  id?: string;
  value: string | null;
  options: PickerOption[];
  onChange: (value: string) => void;
  placeholder: string;
  mono?: boolean;
  invalid?: boolean;
  className?: string;
  'aria-label'?: string;
  'aria-labelledby'?: string;
  'aria-describedby'?: string;
}) {
  return (
    <Select.Root
      value={value}
      items={options}
      onValueChange={(v) => {
        if (typeof v === 'string') onChange(v);
      }}
    >
      <Select.Trigger
        id={id}
        className={clsx(styles.trigger, mono && styles.mono, className)}
        aria-invalid={invalid || undefined}
        aria-label={aria['aria-label']}
        aria-labelledby={aria['aria-labelledby']}
        aria-describedby={aria['aria-describedby']}
      >
        <Select.Value
          className={styles.value}
          placeholder={<span className={styles.placeholder}>{placeholder}</span>}
        />
        <Select.Icon className={clsx(styles.icon, 'popup-chevron')}>
          <ChevronDown size={14} strokeWidth={2.2} aria-hidden />
        </Select.Icon>
      </Select.Trigger>
      <Select.Portal>
        <Select.Positioner className={styles.positioner} sideOffset={6} alignItemWithTrigger={false}>
          <Select.Popup ref={trackHighlight} className={clsx(menuStyles.popup, styles.popup)}>
            <Select.List>
              {options.map((o) => (
                <Select.Item
                  key={o.value}
                  value={o.value}
                  className={clsx(menuStyles.item, mono && menuStyles.mono)}
                >
                  <Select.ItemText>{o.label}</Select.ItemText>
                  <Select.ItemIndicator className={menuStyles.current}>
                    <Check size={14} strokeWidth={2.4} aria-hidden />
                  </Select.ItemIndicator>
                </Select.Item>
              ))}
            </Select.List>
          </Select.Popup>
        </Select.Positioner>
      </Select.Portal>
    </Select.Root>
  );
}
