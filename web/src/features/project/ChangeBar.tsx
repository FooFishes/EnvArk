import { Button, Count, Reveal } from '@/ui';
import styles from './ProjectPage.module.css';

interface ChangeBarProps {
  count: number;
  /** Some rows have problems that keep the changes from being saved. */
  blocked: boolean;
  /** The environment is protected: saving submits the changes for approval. */
  review?: boolean;
  onDiscard: () => void;
  onSave: () => void;
}

/** The bar at the bottom of the panel while there are unsaved changes. */
export function ChangeBar({ count, blocked, review, onDiscard, onSave }: ChangeBarProps) {
  return (
    <Reveal show={count > 0} className={styles.changeDock} fromBottom>
      <div className={styles.changebar} role="status">
        <span className={styles.changeCount}>
          <Count value={count} /> 项未保存的改动
        </span>
        <Button variant="onAccent" onClick={onDiscard}>
          放弃
        </Button>
        <Button variant="accent" disabled={blocked} onClick={onSave}>
          {review ? '提交审批' : '保存'}
        </Button>
      </div>
    </Reveal>
  );
}
