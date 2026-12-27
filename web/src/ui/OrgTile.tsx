import styles from './OrgTile.module.css';

/** An organization as a small square with the first letter of its name; people are round. */
export function OrgTile({ name, size = 24 }: { name: string; size?: 20 | 24 | 36 }) {
  // By code point, so that a character outside the basic plane stays whole.
  const [initial = ''] = name.trim();
  return (
    <span className={styles.tile} data-size={size} aria-hidden>
      {initial.toUpperCase()}
    </span>
  );
}

/** The user, as in the top bar. */
export function UserTile({ name, size = 24 }: { name: string; size?: 20 | 24 | 36 }) {
  const [initial = '?'] = name.trim();
  return (
    <span className={`${styles.tile} ${styles.user}`} data-size={size} aria-hidden>
      {initial.toUpperCase()}
    </span>
  );
}
