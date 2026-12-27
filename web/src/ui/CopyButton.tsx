import { Check, Copy } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import { tr } from '@/i18n';
import { Button, type ButtonProps } from './Button';
import styles from './CopyButton.module.css';

interface CopyButtonProps extends Omit<ButtonProps, 'icon' | 'children' | 'onClick'> {
  /** Copies, and says whether it worked; the button answers with 已复制. */
  onCopy: () => Promise<boolean>;
  label?: string;
}

/**
 * Copies and says so itself, where the user is looking: the two sheets turn
 * into a check that draws itself, and back after a moment. The button keeps
 * its width.
 */
export function CopyButton({ onCopy, label = tr('复制'), ...rest }: CopyButtonProps) {
  const [done, setDone] = useState(0);
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(timer.current), []);
  return (
    <Button
      {...rest}
      icon={
        <span className={styles.icon} data-done={done > 0 || undefined}>
          <Copy size={13} strokeWidth={2.2} aria-hidden />
          <Check key={done} size={14} strokeWidth={2.6} aria-hidden />
        </span>
      }
      onClick={async () => {
        if (!(await onCopy())) return;
        setDone((n) => n + 1);
        clearTimeout(timer.current);
        timer.current = setTimeout(() => setDone(0), 1800);
      }}
    >
      <span className={styles.label} data-widest={tr('已复制')} aria-live="polite">
        <span key={done > 0 ? 'done' : 'idle'} className={done > 0 ? styles.turn : undefined}>
          {done > 0 ? tr('已复制') : label}
        </span>
      </span>
    </Button>
  );
}

/** Writes text to the clipboard; false when the browser refuses. */
export async function copyText(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    return false;
  }
}
