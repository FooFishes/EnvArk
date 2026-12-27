import { useRef } from 'react';
import { BlurText } from './BlurText';
import styles from './Count.module.css';

/**
 * A number that changes in place, such as 3 项未保存的改动 or 有改动（2）:
 * only the digits that change move, in from below when the number grows and
 * from above when it shrinks. The number as first drawn does not move.
 */
export function Count({ value }: { value: number }) {
  const previous = useRef(value);
  const direction = useRef<1 | -1>(1);
  if (value !== previous.current) {
    direction.current = value > previous.current ? 1 : -1;
    previous.current = value;
  }
  return (
    <BlurText className={styles.count} direction={direction.current}>
      {String(value)}
    </BlurText>
  );
}
