import { useId } from 'react';
import styles from './Mark.module.css';

/**
 * The EnvArk mark at small sizes, the same as the tab icon: an ark moored
 * inside nested arches. Pointing at the brand rocks it on the water.
 */
export function Mark({ size = 24 }: { size?: number }) {
  const id = useId();
  return (
    <svg viewBox="0 0 32 32" width={size} height={size} className={styles.mark} aria-hidden>
      <defs>
        <linearGradient id={`${id}sky`} x2="0" y2="1">
          <stop stopColor="var(--mark-sky)" />
          <stop offset="1" stopColor="var(--mark-sky-low)" />
        </linearGradient>
        <clipPath id={`${id}tile`}>
          <rect width="32" height="32" rx="9" />
        </clipPath>
      </defs>
      <g clipPath={`url(#${id}tile)`}>
        <path d="M0 0h32v32H0z" fill={`url(#${id}sky)`} />
        <path d="M4.5 26V15.3a11.5 11.5 0 0 1 23 0v10.7z" fill="var(--mark-arch)" />
        <path d="M6.8 26V15.3a9.2 9.2 0 0 1 18.4 0v10.7z" fill="var(--mark-arch-inner)" />
        <path d="M9 26V15.3a7 7 0 0 1 14 0v10.7z" fill="var(--mark-glow)" />
        <g
          className={styles.ark}
          fill="var(--mark-ark)"
          stroke="var(--mark-ark)"
          strokeLinecap="round"
          strokeLinejoin="round"
        >
          <path d="M12.6 15.7 16 12.7l3.4 3" fill="none" strokeWidth="1.9" />
          <path d="M10.9 17.9c3.4.8 6.8.8 10.2 0-.2 3.3-2 5-5.1 5s-4.9-1.7-5.1-5z" strokeWidth="0.8" />
        </g>
        <path d="M0 22.6c5.5-2 10.5-1.4 16 0s10.5 1.4 16 0V32H0z" fill="var(--mark-water)" />
        <path d="M0 25.6c5.5 1.4 10.5 1.4 16 0s10.5-1.4 16 0V32H0z" fill="var(--mark-water-near)" />
      </g>
    </svg>
  );
}

/** The name beside the mark. Its A is the ark: a peaked roof with the hull as crossbar. */
export function Wordmark() {
  return (
    <span className={styles.wordmark}>
      <span className="sr-only">EnvArk</span>
      <span aria-hidden>
        Env
        <svg viewBox="0 0 104 100" className={styles.letter} fill="none" aria-hidden>
          <path d="M28 60q24 7 48 0" stroke="var(--mark-hull)" strokeWidth="13" />
          <path
            d="M10.5 91 52 9.5 93.5 91"
            stroke="currentColor"
            strokeWidth="18"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </svg>
        rk
      </span>
    </span>
  );
}
