import clsx from 'clsx';
import {
  type InputHTMLAttributes,
  type ReactNode,
  type Ref,
  type TextareaHTMLAttributes,
  useId,
} from 'react';
import styles from './Field.module.css';
import { Reveal } from './Reveal';

interface FieldProps {
  label: ReactNode;
  /** States a constraint, e.g. 仅限小写字母、数字与连字符（-）. */
  hint?: ReactNode;
  /** States the cause of the error. */
  error?: ReactNode;
  /** Hides the label visually; it stays for screen readers. */
  hideLabel?: boolean;
  className?: string;
  children: (ids: { id: string; describedBy?: string; invalid: boolean }) => ReactNode;
}

/** A labelled form field with a hint or an error below it. */
export function Field({ label, hint, error, hideLabel, className, children }: FieldProps) {
  const id = useId();
  const hintId = `${id}-hint`;
  const errorId = `${id}-error`;
  const describedBy = error ? errorId : hint ? hintId : undefined;
  return (
    <div className={clsx(styles.field, className)}>
      <label htmlFor={id} className={clsx(styles.label, hideLabel && 'sr-only')}>
        {label}
      </label>
      {children({ id, describedBy, invalid: Boolean(error) })}
      <Reveal show={Boolean(error || hint)} gap={6}>
        {error ? (
          <p id={errorId} className={styles.error}>
            {error}
          </p>
        ) : (
          <p id={hintId} className={styles.hint}>
            {hint}
          </p>
        )}
      </Reveal>
    </div>
  );
}

export interface InputProps extends Omit<InputHTMLAttributes<HTMLInputElement>, 'size'> {
  /** inline: in a table row; chip: typing a new chip at the end of a list of chips. */
  size?: 'md' | 'lg' | 'inline' | 'chip';
  /** For machine-read values: keys, names, paths. */
  mono?: boolean;
  invalid?: boolean;
  ref?: Ref<HTMLInputElement>;
}

export function Input({ size = 'md', mono, invalid, className, ...rest }: InputProps) {
  return (
    <input
      className={clsx(styles.input, size !== 'md' && styles[size], mono && styles.mono, className)}
      aria-invalid={invalid || undefined}
      spellCheck={mono ? false : undefined}
      autoCapitalize={mono ? 'off' : undefined}
      autoCorrect={mono ? 'off' : undefined}
      {...rest}
    />
  );
}

export interface TextareaProps extends TextareaHTMLAttributes<HTMLTextAreaElement> {
  mono?: boolean;
  invalid?: boolean;
  ref?: Ref<HTMLTextAreaElement>;
}

export function Textarea({ mono, invalid, className, ...rest }: TextareaProps) {
  return (
    <textarea
      className={clsx(styles.input, styles.textarea, mono && styles.mono, className)}
      aria-invalid={invalid || undefined}
      spellCheck={mono ? false : undefined}
      {...rest}
    />
  );
}

export const fieldStyles = styles;
