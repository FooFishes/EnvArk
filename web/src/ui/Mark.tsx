import styles from './Mark.module.css';

/** The EnvArk mark, the same as the tab icon. Pointing at the brand redraws its strokes. */
export function Mark({ size = 24 }: { size?: number }) {
  return (
    <svg viewBox="0 0 32 32" width={size} height={size} className={styles.mark} aria-hidden>
      <rect width="32" height="32" rx="9" fill="var(--ink)" />
      <g stroke="var(--on-ink)" strokeWidth="2.8" strokeLinecap="round" fill="none">
        <path pathLength="1" d="M11 9v14" />
        <path pathLength="1" d="M11 9h10" />
        <path pathLength="1" d="M11 16h8" />
        <path pathLength="1" d="M11 23h10" />
      </g>
    </svg>
  );
}
