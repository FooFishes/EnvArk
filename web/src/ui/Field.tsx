import clsx from 'clsx';
import { Search, X } from 'lucide-react';
import {
  type InputHTMLAttributes,
  type KeyboardEvent,
  type ReactNode,
  type Ref,
  type TextareaHTMLAttributes,
  useEffect,
  useId,
  useRef,
  useState,
} from 'react';
import { tr } from '@/i18n';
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
  size?: 'md' | 'lg' | 'inline';
  /** For machine-read values: keys, names, paths. */
  mono?: boolean;
  invalid?: boolean;
  ref?: Ref<HTMLInputElement>;
}

export function Input({ size = 'md', mono, invalid, className, ...rest }: InputProps) {
  if (rest.type === 'password')
    return <PasswordInput size={size} mono={mono} invalid={invalid} className={className} {...rest} />;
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

/** A password field: an eye shows what was typed, and a mark says that Caps Lock is on. */
function PasswordInput({ size = 'md', mono, invalid, className, ...rest }: InputProps) {
  const [shown, setShown] = useState(false);
  const [caps, setCaps] = useState(false);
  const readCaps = (e: KeyboardEvent<HTMLInputElement>) => setCaps(e.getModifierState?.('CapsLock') ?? false);
  return (
    <span className={clsx(styles.password, className)}>
      <input
        {...rest}
        type={shown ? 'text' : 'password'}
        className={clsx(styles.input, size !== 'md' && styles[size], mono && styles.mono)}
        aria-invalid={invalid || undefined}
        spellCheck={false}
        autoCapitalize="off"
        autoCorrect="off"
        onKeyDown={(e) => {
          readCaps(e);
          rest.onKeyDown?.(e);
        }}
        onKeyUp={(e) => {
          readCaps(e);
          rest.onKeyUp?.(e);
        }}
        onBlur={(e) => {
          setCaps(false);
          rest.onBlur?.(e);
        }}
      />
      {caps && (
        <span className={styles.caps} role="status">
          {tr('大写锁定')}
        </span>
      )}
      <button
        type="button"
        className={styles.eye}
        aria-label={tr('显示明文')}
        aria-pressed={shown}
        // Kept out of the way of Tab: from the password to the next field is one step.
        tabIndex={-1}
        disabled={rest.disabled}
        onMouseDown={(e) => e.preventDefault()}
        onClick={() => setShown(!shown)}
      >
        <svg
          viewBox="0 0 24 24"
          width="16"
          height="16"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.9"
          strokeLinecap="round"
          strokeLinejoin="round"
          aria-hidden
        >
          <path d="M2.1 12.3a1 1 0 0 1 0-.7 10.8 10.8 0 0 1 19.8 0 1 1 0 0 1 0 .7 10.8 10.8 0 0 1-19.8 0" />
          <circle cx="12" cy="12" r="3" />
          <path className={styles.slash} pathLength="24" d="M3.5 3.500l17 17" />
        </svg>
      </button>
    </span>
  );
}

const typing = (el: Element | null) =>
  el instanceof HTMLElement && (el.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName));

/**
 * The filter above a list: 「/」 puts the cursor in it from anywhere on the
 * page, Escape or the cross empties it.
 */
export function SearchInput({ className, size = 'md', ...rest }: Omit<InputProps, 'type' | 'ref'>) {
  const ref = useRef<HTMLInputElement>(null);
  const filled = rest.value !== undefined && rest.value !== '';
  useEffect(() => {
    const onKey = (e: globalThis.KeyboardEvent) => {
      const el = ref.current;
      if (e.key !== '/' || e.ctrlKey || e.metaKey || e.altKey || e.defaultPrevented || !el) return;
      if (typing(document.activeElement) || document.querySelector('[role="dialog"], [role="alertdialog"]'))
        return;
      e.preventDefault();
      el.focus();
      el.select();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);
  const clear = () => {
    const el = ref.current;
    if (!el) return;
    // As if the user had deleted the text, so that onChange hears of it.
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')?.set?.call(el, '');
    el.dispatchEvent(new Event('input', { bubbles: true }));
    el.focus();
  };
  return (
    <span className={clsx(styles.search, size === 'lg' && styles.searchLg, className)}>
      <Search className={styles.searchIcon} size={size === 'lg' ? 17 : 14} strokeWidth={2.2} aria-hidden />
      <Input
        {...rest}
        ref={ref}
        size={size}
        onKeyDown={(e) => {
          rest.onKeyDown?.(e);
          if (e.key === 'Escape' && filled && !e.defaultPrevented) {
            e.preventDefault();
            e.stopPropagation();
            clear();
          }
        }}
      />
      {filled ? (
        <button type="button" className={styles.clear} aria-label={tr('清空')} tabIndex={-1} onClick={clear}>
          <X size={12} strokeWidth={2.6} aria-hidden />
        </button>
      ) : (
        <kbd className={styles.slashKey} aria-hidden>
          /
        </kbd>
      )}
    </span>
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
