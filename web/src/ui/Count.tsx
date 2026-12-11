import { type CSSProperties, useRef } from 'react';
import styles from './Count.module.css';

/**
 * A number that changes in place, such as 3 项未保存的改动 or 有改动（2）:
 * only the digits that change roll, in from below when the number grows and
 * from above when it shrinks. The number as first drawn does not move.
 */
export function Count({ value }: { value: number }) {
  const text = String(value);
  // Per position from the right: the digit shown and how often it changed.
  const slots = useRef<{ ch: string; gen: number }[]>([]);
  const previous = useRef(value);
  const drawn = useRef(false);
  const dir = useRef(1);
  if (value !== previous.current) {
    dir.current = value > previous.current ? 1 : -1;
    previous.current = value;
  }
  const chars = [...text].reverse().map((ch, i) => {
    const slot = slots.current[i];
    if (!slot) slots.current[i] = { ch, gen: drawn.current ? 1 : 0 };
    else if (slot.ch !== ch) slots.current[i] = { ch, gen: slot.gen + 1 };
    return { ch, i, gen: slots.current[i]?.gen ?? 0 };
  });
  // Positions the number no longer has start over when they come back.
  for (let i = text.length; i < slots.current.length; i++) {
    const slot = slots.current[i];
    if (slot) slots.current[i] = { ch: '', gen: slot.gen + 1 };
  }
  drawn.current = true;
  return (
    <span className={styles.count} style={{ '--roll-from': `${dir.current * 0.55}em` } as CSSProperties}>
      {chars.reverse().map(({ ch, i, gen }) => (
        <span key={`${i}-${gen}`} className={gen === 0 ? undefined : styles.roll}>
          {ch}
        </span>
      ))}
    </span>
  );
}
