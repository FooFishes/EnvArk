import type { ReactNode } from 'react';
import styles from './EmptyState.module.css';

/** Shown in place of an empty list. Title: 暂无 + object. */
export function EmptyState({
  icon,
  title,
  text,
  action,
}: {
  icon: ReactNode;
  title: string;
  text?: string;
  action?: ReactNode;
}) {
  return (
    <div className={styles.empty}>
      {/* The rows that would be here, fading out, and what they are in front. */}
      <div className={styles.stage} aria-hidden>
        <span className={styles.ghost} />
        <span className={styles.ghost} />
        <span className={styles.ghost} />
        <div className={styles.icon}>{icon}</div>
      </div>
      <h2 className={styles.title}>{title}</h2>
      {text && <p className={styles.text}>{text}</p>}
      {action && <div className={styles.action}>{action}</div>}
    </div>
  );
}
