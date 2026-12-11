import { useLayoutEffect, useRef } from 'react';
import { springTiming } from './motion';

/**
 * Rows that move glide instead of jumping: when a row is added, leaves under a
 * filter or grows by a line, the rows around it slide to their new places.
 * Rows carry `data-flip` with a stable key; a row the user just created also
 * carries `data-fresh` and arrives with a brief tint.
 *
 * Returns the ref for the element whose direct children are the rows.
 */
export function useFlipRows<T extends HTMLElement>() {
  const ref = useRef<T>(null);
  const tops = useRef(new Map<string, number>());
  useLayoutEffect(() => {
    const list = ref.current;
    if (!list) return;
    const rows = [...list.querySelectorAll<HTMLElement>(':scope > [data-flip]')];
    const before = tops.current;
    const next = new Map<string, number>();
    // A whole new list (another folder) just appears; so does a very long one.
    const entering = rows.filter((r) => !before.has(r.dataset.flip ?? ''));
    const animate = before.size > 0 && rows.length <= 80 && entering.length <= 3;
    const move = springTiming('--spring-smooth');
    for (const row of rows) {
      const key = row.dataset.flip ?? '';
      const top = row.offsetTop;
      next.set(key, top);
      if (!animate) continue;
      const was = before.get(key);
      if (was === undefined) {
        row.animate(
          [
            { opacity: 0, translate: '0 -8px' },
            { opacity: 1, translate: '0 0' },
          ],
          move,
        );
        if ('fresh' in row.dataset) {
          const tint = getComputedStyle(document.documentElement).getPropertyValue('--accent-tint');
          row.animate(
            [
              { backgroundColor: tint },
              { backgroundColor: tint, offset: 0.4 },
              { backgroundColor: 'transparent' },
            ],
            {
              duration: 1200,
              easing: 'ease-out',
            },
          );
        }
      } else if (Math.abs(was - top) > 0.5) {
        row.animate([{ translate: `0 ${was - top}px` }, { translate: '0 0' }], move);
      }
    }
    tops.current = next;
  });
  return ref;
}
