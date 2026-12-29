import { useLayoutEffect, useRef } from 'react';
import { springTiming } from './motion';

/**
 * Rows that move glide instead of jumping: when a row is added, leaves under a
 * filter or grows by a line, the rows around it slide to their new places.
 * Rows carry `data-flip` with a stable key; a row the user just created also
 * carries `data-fresh` and arrives with a brief tint.
 *
 * When more than `most` rows arrive at once, it is another list, which just
 * appears. A list that is sorted and filtered in place passes Infinity: what
 * stays always moves, and what arrives fades in around it.
 *
 * Returns the ref for the element whose direct children are the rows.
 */
export function useFlipRows<T extends HTMLElement>(most = 3) {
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
    const animate = before.size > 0 && rows.length <= 80 && entering.length <= most;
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
        // A row still on its way goes on from where it is seen.
        const under = Number.parseFloat(getComputedStyle(row).translate?.split(' ')[1] ?? '') || 0;
        // Rows that pass each other are not read through one another; each takes its line along.
        const look = {
          backgroundColor: 'var(--surface)',
          boxShadow: row.nextElementSibling ? 'inset 0 -1px 0 var(--line)' : 'none',
        };
        row.animate(
          [
            { translate: `0 ${was + under - top}px`, ...look },
            { translate: '0 0', ...look },
          ],
          move,
        );
      }
    }
    tops.current = next;
  });
  return ref;
}

/**
 * Chips that wrap glide instead of jumping: when a chip is added or removed,
 * or the field typing a new one opens or closes, the others slide to their
 * new places, also onto the next line, and what arrives grows out from its
 * left edge. Chips carry `data-flip` with a stable key; nothing moves when
 * the list is first drawn, such as each time its dialog opens.
 *
 * Returns the ref for the element whose direct children are the chips.
 */
export function useFlipChips<T extends HTMLElement>() {
  const ref = useRef<T>(null);
  const places = useRef<Map<string, { left: number; top: number }> | null>(null);
  const drawn = useRef<T | null>(null);
  useLayoutEffect(() => {
    const list = ref.current;
    if (!list) return;
    const chips = [...list.querySelectorAll<HTMLElement>(':scope > [data-flip]')];
    const before = drawn.current === list ? places.current : null;
    drawn.current = list;
    const next = new Map<string, { left: number; top: number }>();
    const timing = springTiming('--spring-snappy');
    for (const chip of chips) {
      const key = chip.dataset.flip ?? '';
      const now = { left: chip.offsetLeft, top: chip.offsetTop };
      next.set(key, now);
      if (!before) continue;
      const was = before.get(key);
      if (!was) {
        chip.animate(
          [
            { opacity: 0, scale: '0.85', transformOrigin: 'left center' },
            { opacity: 1, scale: '1', transformOrigin: 'left center' },
          ],
          timing,
        );
        continue;
      }
      const dx = was.left - now.left;
      const dy = was.top - now.top;
      if (Math.abs(dx) > 0.5 || Math.abs(dy) > 0.5) {
        chip.animate([{ translate: `${dx}px ${dy}px` }, { translate: '0 0' }], timing);
      }
    }
    places.current = next;
  });
  return ref;
}
