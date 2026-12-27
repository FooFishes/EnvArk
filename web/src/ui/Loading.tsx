import { tr } from '@/i18n';
import styles from './Loading.module.css';

/** The line along the top of the window while something is on its way; quick answers never show it. */
export function LoadingLine({ active }: { active: boolean }) {
  return <div className={styles.line} data-active={active || undefined} aria-hidden />;
}

const widths = [38, 30, 44, 26, 34, 40, 29, 36];

/** Rows in the shape of the list that is loading; they appear only if it takes a moment. */
export function ListSkeleton({ rows = 6 }: { rows?: number }) {
  return (
    <div className={styles.rows} role="status" aria-label={tr('正在加载')}>
      {Array.from({ length: rows }, (_, i) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: the rows are all alike
        <span key={i} className={styles.row}>
          <i style={{ width: `${widths[i % widths.length]}%` }} />
          <i style={{ width: '14%' }} />
          <i style={{ width: '10%' }} />
        </span>
      ))}
    </div>
  );
}
