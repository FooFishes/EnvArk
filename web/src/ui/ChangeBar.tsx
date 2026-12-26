import clsx from 'clsx';
import { useEffect, useRef } from 'react';
import { tr, trNode } from '@/i18n';
import { Button } from './Button';
import styles from './ChangeBar.module.css';
import { Count } from './Count';
import { Reveal } from './Reveal';

interface ChangeBarProps {
  count: number;
  /** Some changes have problems that keep them from being saved. */
  blocked: boolean;
  /** Saving submits the changes for approval (a protected environment). */
  review?: boolean;
  /** The save is under way. */
  pending?: boolean;
  /** Sets where the bar sits, such as its width. */
  className?: string;
  onDiscard: () => void;
  onSave: () => void;
}

/**
 * The bar at the bottom of a form while it has unsaved changes: how many, and
 * discarding or saving them. It rises into place with the first change and
 * leaves once nothing is left to save; it stays in view while the page scrolls.
 */
export function ChangeBar({ count, blocked, review, pending, className, onDiscard, onSave }: ChangeBarProps) {
  const bar = useRef<HTMLDivElement>(null);
  const save = useRef(() => {});
  save.current = () => {
    // A dialog that is open has its own way to confirm.
    if (count > 0 && !blocked && !pending && !document.querySelector('[role="dialog"], [role="alertdialog"]'))
      onSave();
  };
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!(e.ctrlKey || e.metaKey) || e.shiftKey || e.altKey || e.key.toLowerCase() !== 's') return;
      if (!bar.current) return;
      e.preventDefault();
      save.current();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);
  return (
    <Reveal show={count > 0} className={clsx(styles.dock, className)} fromBottom>
      <div ref={bar} className={styles.bar} role="status">
        <span className={styles.count}>
          {trNode('{shown} 项未保存的改动', { shown: <Count value={count} />, plural: count })}
        </span>
        <Button variant="onAccent" disabled={pending} onClick={onDiscard}>
          {tr('放弃')}
        </Button>
        <Button variant="accent" disabled={blocked} pending={pending} onClick={onSave}>
          {review ? tr('提交审批') : tr('保存')}
          <kbd className={styles.keys} aria-hidden>
            Ctrl S
          </kbd>
        </Button>
      </div>
    </Reveal>
  );
}
