import clsx from 'clsx';
import { LoaderCircle } from 'lucide-react';
import type { ButtonHTMLAttributes, ReactNode } from 'react';
import styles from './Button.module.css';

export type ButtonVariant =
  | 'ghost'
  | 'primary'
  | 'secondary'
  | 'accent'
  | 'onAccent'
  | 'danger'
  | 'dangerText'
  | 'link';

export interface ButtonProps extends ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: ButtonVariant;
  size?: 'sm' | 'md' | 'lg';
  /** Icon before the label. */
  icon?: ReactNode;
  /** Shows a spinner and disables the button. */
  pending?: boolean;
}

/** Class names that give another element, such as a router link, the look of a button. */
export function buttonClass({
  variant = 'ghost',
  size = 'md',
  className,
}: Pick<ButtonProps, 'variant' | 'size' | 'className'> = {}) {
  return clsx(
    styles.button,
    variant !== 'ghost' && styles[variant],
    size !== 'md' && styles[size],
    className,
  );
}

/** A button whose label is a verb or a verb and its object. */
export function Button({
  variant = 'ghost',
  size = 'md',
  icon,
  pending,
  disabled,
  className,
  children,
  type = 'button',
  ...rest
}: ButtonProps) {
  return (
    <button
      type={type}
      className={buttonClass({ variant, size, className })}
      disabled={disabled || pending}
      aria-busy={pending || undefined}
      {...rest}
    >
      {pending ? <LoaderCircle size={14} strokeWidth={2.4} className={styles.spin} aria-hidden /> : icon}
      {children}
    </button>
  );
}

export interface IconButtonProps extends Omit<ButtonProps, 'icon' | 'children'> {
  /** Accessible name; icon-only buttons always need one. */
  label: string;
  children: ReactNode;
}

/** A button with only an icon. */
export function IconButton({ label, size = 'md', className, children, ...rest }: IconButtonProps) {
  return (
    <Button
      aria-label={label}
      title={label}
      size={size}
      className={clsx(styles.icon, size !== 'md' && styles[size], className)}
      {...rest}
    >
      {children}
    </Button>
  );
}
