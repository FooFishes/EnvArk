import { Children, type ReactNode } from 'react';
import styles from './CapText.module.css';

/**
 * The text of a control, centered by its letters instead of its line: a line
 * leaves more room below the letters than above, which sets the text too high
 * in a tag or button. Anything but plain text passes through as it is.
 */
export function CapText({ children }: { children: ReactNode }) {
  const parts = Children.toArray(children);
  const plain = parts.length > 0 && parts.every((c) => typeof c === 'string' || typeof c === 'number');
  return plain ? <span className={styles.text}>{children}</span> : children;
}
