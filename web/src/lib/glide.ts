import { useLayoutEffect, useRef } from 'react';
import { springTiming } from './motion';

/**
 * The highlight of the current item glides from the item that was current
 * before: the menu entry of the open page, the chosen folder, the pressed
 * filter, the current tab. The highlight is the element's ::before (see
 * `.glide` in global.css); this only plays the move.
 *
 * Items of one group share a key. The last current item's position is kept
 * per key, so the glide also runs when the group is drawn anew, as a tab bar
 * is on every tab's page.
 */
const last = new Map<unknown, DOMRect>();

export function useGlide<T extends HTMLElement>(active: boolean, group?: string) {
  const ref = useRef<T>(null);
  const was = useRef(false);
  useLayoutEffect(() => {
    const el = ref.current;
    const became = active && !was.current;
    was.current = active;
    if (!active || !el) return;
    // Without a named group, the items of one parent are a group.
    const key = group ?? el.parentElement;
    const now = el.getBoundingClientRect();
    const before = last.get(key);
    last.set(key, now);
    if (!became || !before || !now.width) return;
    const dx = before.left - now.left;
    const dy = before.top - now.top;
    if (Math.abs(dx) < 1 && Math.abs(dy) < 1 && Math.abs(before.width - now.width) < 1) return;
    el.animate(
      [
        { translate: `${dx}px ${dy}px`, width: `${before.width}px`, height: `${before.height}px` },
        { translate: '0 0', width: `${now.width}px`, height: `${now.height}px` },
      ],
      { ...springTiming('--spring-snappy'), pseudoElement: '::before' },
    );
  });
  return ref;
}
