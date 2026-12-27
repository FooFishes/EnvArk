import clsx from 'clsx';
import { ChevronDown } from 'lucide-react';
import type { Ref, SelectHTMLAttributes } from 'react';
import styles from './NativeSelect.module.css';

export interface NativeSelectProps extends SelectHTMLAttributes<HTMLSelectElement> {
  /** `md` in a toolbar, as wide as its text; `lg` in a form, as wide as the field. */
  fit?: 'md' | 'lg';
  ref?: Ref<HTMLSelectElement>;
}

/**
 * A choice from a list in a form, as the browser's own select: it works with
 * labels, forms and assistive technology as is. Where the browser lets a page
 * style the list (appearance: base-select) it looks and opens like a menu;
 * elsewhere the field looks the same and the system draws the list.
 */
export function NativeSelect({ fit = 'lg', className, children, ...rest }: NativeSelectProps) {
  return (
    <span className={clsx(styles.wrap, styles[fit], className)}>
      <select className={styles.select} {...rest}>
        {children}
      </select>
      <ChevronDown size={15} strokeWidth={2.2} className={styles.chevron} aria-hidden />
    </span>
  );
}
