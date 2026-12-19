import clsx from 'clsx';
import { Plus } from 'lucide-react';
import { type InputHTMLAttributes, useState } from 'react';
import { followWidth } from '@/lib/motion';
import styles from './ChipInput.module.css';

export interface ChipInputProps extends Omit<InputHTMLAttributes<HTMLInputElement>, 'size' | 'value'> {
  value: string;
  /** What the field says while it waits, before it is chosen. */
  idleLabel?: string;
  mono?: boolean;
  invalid?: boolean;
  /** The key of the field in a list of chips that glide (lib/flip.ts). */
  'data-flip'?: string;
}

/**
 * The field at the end of a list of chips that adds the next one. Waiting, it
 * is the「+ 添加」chip; chosen, the same field takes what is typed, widening in
 * place, so adding chips is one stretch of typing: Enter adds one and leaves
 * the field ready for the next.
 */
export function ChipInput({
  value,
  idleLabel = '添加',
  placeholder,
  mono,
  invalid,
  className,
  'data-flip': flip,
  onFocus,
  onBlur,
  ...rest
}: ChipInputProps) {
  const [focused, setFocused] = useState(false);
  const idle = !focused && !value;
  return (
    <span
      ref={followWidth}
      className={clsx(
        styles.field,
        idle && styles.idle,
        invalid && styles.invalid,
        mono && styles.mono,
        className,
      )}
      data-flip={flip}
    >
      <Plus className={styles.icon} size={12} strokeWidth={2.6} aria-hidden />
      <input
        className={styles.input}
        value={value}
        placeholder={idle ? idleLabel : placeholder}
        // Chosen, the field keeps its placeholder's width: typing only widens it.
        style={idle ? undefined : { minWidth: `${Math.max(3, placeholder?.length ?? 0)}em` }}
        aria-invalid={invalid || undefined}
        onFocus={(e) => {
          setFocused(true);
          onFocus?.(e);
        }}
        onBlur={(e) => {
          setFocused(false);
          onBlur?.(e);
        }}
        {...rest}
      />
    </span>
  );
}
