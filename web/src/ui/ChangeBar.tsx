import clsx from 'clsx';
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
  return (
    <Reveal show={count > 0} className={clsx(styles.dock, className)} fromBottom>
      <div className={styles.bar} role="status">
        <span className={styles.count}>
          <Count value={count} /> 项未保存的改动
        </span>
        <Button variant="onAccent" disabled={pending} onClick={onDiscard}>
          放弃
        </Button>
        <Button variant="accent" disabled={blocked} pending={pending} onClick={onSave}>
          {review ? '提交审批' : '保存'}
        </Button>
      </div>
    </Reveal>
  );
}
