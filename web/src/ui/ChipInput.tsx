import clsx from 'clsx';
import { Plus } from 'lucide-react';
import { type CSSProperties, type InputHTMLAttributes, useState } from 'react';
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

const sizesToContent =
  typeof CSS !== 'undefined' && typeof CSS.supports === 'function' && CSS.supports('field-sizing', 'content');

/**
 * The field is at least as wide as what it says while empty (a Han character
 * is 1em wide), so the words are never cut, whether or not the browser counts
 * the placeholder; typing only widens it. Without field-sizing the width
 * follows what is typed here instead.
 */
function fieldWidth(value: string, shown: string): CSSProperties {
  const least = `${Math.max(2, shown.length)}em`;
  if (sizesToContent) return { minWidth: least };
  return { minWidth: least, width: `calc(${value.length}ch + 2px)` };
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
        style={fieldWidth(value, idle ? idleLabel : (placeholder ?? ''))}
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
