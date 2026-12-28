import { Checkbox as BaseCheckbox } from '@base-ui/react/checkbox';
import { Switch as BaseSwitch } from '@base-ui/react/switch';
import { Check, Minus } from 'lucide-react';
import type { ButtonHTMLAttributes, ReactNode } from 'react';
import { useGlide } from '@/lib/glide';
import styles from './Controls.module.css';

/** A range filter: 全部（5）. Only one in a group is pressed. */
export function FilterChip({
  pressed,
  children,
  ...rest
}: { pressed: boolean } & ButtonHTMLAttributes<HTMLButtonElement>) {
  // The pressed chip's background glides over from the chip pressed before.
  const ref = useGlide<HTMLButtonElement>(pressed);
  return (
    <button ref={ref} type="button" className={styles.filter} aria-pressed={pressed} {...rest}>
      {children}
    </button>
  );
}

interface CheckboxProps {
  checked: boolean;
  /** Some but not all children are selected. */
  indeterminate?: boolean;
  disabled?: boolean;
  onCheckedChange: (checked: boolean) => void;
  /** Visible label; when absent, pass aria-label. */
  label?: ReactNode;
  'aria-label'?: string;
}

/** A checkbox for batch selection. */
export function Checkbox({
  checked,
  indeterminate,
  disabled,
  onCheckedChange,
  label,
  ...aria
}: CheckboxProps) {
  const box = (
    <BaseCheckbox.Root
      className={styles.check}
      checked={checked}
      indeterminate={indeterminate}
      disabled={disabled}
      onCheckedChange={(c) => onCheckedChange(c)}
      aria-label={label ? undefined : aria['aria-label']}
    >
      <BaseCheckbox.Indicator className={styles.indicator}>
        {indeterminate ? <Minus size={12} strokeWidth={3} /> : <Check size={12} strokeWidth={3} />}
      </BaseCheckbox.Indicator>
    </BaseCheckbox.Root>
  );
  if (!label) return box;
  return (
    // biome-ignore lint/a11y/noLabelWithoutControl: Base UI renders the control inside
    <label className={styles.checkLabel}>
      {box}
      {label}
    </label>
  );
}

/** A switch that takes effect immediately. */
export function Switch({
  checked,
  onCheckedChange,
  disabled,
  label,
  hideLabel,
}: {
  checked: boolean;
  onCheckedChange: (checked: boolean) => void;
  disabled?: boolean;
  label: ReactNode;
  /** The label shows elsewhere; here it is only read out. */
  hideLabel?: boolean;
}) {
  return (
    // biome-ignore lint/a11y/noLabelWithoutControl: Base UI renders the control inside
    <label className={styles.switchLabel}>
      <BaseSwitch.Root
        className={styles.switch}
        checked={checked}
        disabled={disabled}
        onCheckedChange={(c) => onCheckedChange(c)}
      >
        <BaseSwitch.Thumb className={styles.thumb} />
      </BaseSwitch.Root>
      {hideLabel ? <span className="sr-only">{label}</span> : label}
    </label>
  );
}
