/**
 * Shared-element morphs between a list and the page one of its items opens:
 * the item's name grows into the page title on the way in, and the title
 * shrinks back into the item on the way back. Both sides carry the path of
 * the opened page; lib/pageTransition.ts pairs them for one transition.
 */

/** Path of the page an item opens, in the form the address bar shows. */
export function morphPath(org: string, ...segments: string[]) {
  return `/o/${org}/${segments.join('/')}`;
}

/** Spread on the name of a list item that opens the page at `path`. */
export const morphSource = (path: string) => ({ 'data-morph': path });

/** Spread on the title of the page at `path`. */
export const morphTitle = (path: string) => ({ 'data-morph-title': path });

let rule: HTMLStyleElement | null = null;
let clear: ReturnType<typeof setTimeout> | undefined;

/**
 * Names the two ends of the morph for `path` in the old and the new page; an
 * element only takes part in a view transition when it is named at the moment
 * the browser captures it. The name is dropped once the transition is over.
 */
export function pairMorph(path: string | null) {
  rule?.remove();
  rule = null;
  clearTimeout(clear);
  if (!path) return;
  const v = path.replace(/["\\]/g, '\\$&');
  rule = document.createElement('style');
  rule.textContent = `[data-morph="${v}"],[data-morph-title="${v}"]{view-transition-name:morph}`;
  document.head.append(rule);
  const mine = rule;
  clear = setTimeout(() => {
    if (rule === mine) pairMorph(null);
  }, 1500);
}

const inView = (el: Element) => {
  const r = el.getBoundingClientRect();
  return r.width > 0 && r.bottom > 0 && r.top < window.innerHeight;
};

const under = (path: string, page: string) => path === page || path.startsWith(`${page}/`);

/**
 * The morph for a push from the page on screen to `to`: the visible list item
 * whose page `to` is or lies under. For a pop from `from`: the title on screen,
 * when `from` is its page; the list item on the new page finds it by path.
 */
export function findMorph(kind: 'push' | 'pop', from: string, to: string): string | null {
  if (kind === 'push') {
    let best: string | null = null;
    for (const el of document.querySelectorAll('[data-morph]')) {
      const path = el.getAttribute('data-morph') ?? '';
      if (under(to, path) && inView(el) && path.length > (best?.length ?? 0)) best = path;
    }
    return best;
  }
  const title = document.querySelector('[data-morph-title]');
  const path = title?.getAttribute('data-morph-title');
  return path && under(from, path) ? path : null;
}
